package bridge

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"sync"
	"time"
)

// MaxPacketSize matches the Django bridge limit (8 MiB).
const MaxPacketSize = 8 * 1024 * 1024

var ErrPacketTooLarge = errors.New("bridge: packet exceeds maximum allowed size")

// Packet names, judge → server.
const (
	PacketHandshake              = "handshake"
	PacketPingResponse           = "ping-response"
	PacketSupportedProblems      = "supported-problems"
	PacketExecutors              = "executors"
	PacketGradingBegin           = "grading-begin"
	PacketGradingEnd             = "grading-end"
	PacketCompileError           = "compile-error"
	PacketCompileMessage         = "compile-message"
	PacketBatchBegin             = "batch-begin"
	PacketBatchEnd               = "batch-end"
	PacketTestCaseStatus         = "test-case-status"
	PacketInternalError          = "internal-error"
	PacketSubmissionTerminated   = "submission-terminated"
	PacketSubmissionAcknowledged = "submission-acknowledged"
)

// Packet names, server → judge.
const (
	PacketHandshakeSuccess    = "handshake-success"
	PacketPing                = "ping"
	PacketSubmissionRequest   = "submission-request"
	PacketTerminateSubmission = "terminate-submission"
	PacketDisconnect          = "disconnect"
)

// Submission status codes, ordered by severity — index into this slice is the
// comparison key, so a later entry overrides an earlier one for the overall
// verdict. Must stay in this exact order (ported from DMOJ judge_handler.py).
var StatusCodes = []string{"SC", "AC", "PAC", "WA", "MLE", "TLE", "IR", "RTE", "OLE"}

// StatusFromFlags maps the judge's status bitmask to a verdict string. The
// order of these checks is significant: the judge can set several bits at once
// and DMOJ reports the first match in this precedence.
func StatusFromFlags(flags int, points, totalPoints float64) string {
	switch {
	case flags&4 != 0:
		return "TLE"
	case flags&8 != 0:
		return "MLE"
	case flags&64 != 0:
		return "OLE"
	case flags&2 != 0:
		return "RTE"
	case flags&16 != 0:
		return "IR"
	case flags&1 != 0:
		return "WA"
	case flags&32 != 0:
		return "SC"
	case points < totalPoints:
		return "PAC"
	default:
		return "AC"
	}
}

// severityIndex returns the position of a status in StatusCodes, or -1.
func severityIndex(status string) int {
	for i, s := range StatusCodes {
		if s == status {
			return i
		}
	}
	return -1
}

// PacketConn frames JSON packets over TCP as [4-byte big-endian length][zlib payload].
// Writes are serialized and emitted as a single Write so concurrent senders
// (dispatch, ping, abort) can never interleave a header with another payload.
type PacketConn struct {
	conn net.Conn
	mu   sync.Mutex
}

func NewPacketConn(conn net.Conn) *PacketConn {
	return &PacketConn{conn: conn}
}

func (p *PacketConn) Conn() net.Conn { return p.conn }

func (p *PacketConn) RemoteAddr() net.Addr { return p.conn.RemoteAddr() }

func (p *PacketConn) SetReadDeadline(t time.Time) error { return p.conn.SetReadDeadline(t) }

func (p *PacketConn) Close() error { return p.conn.Close() }

// Send marshals, compresses, and writes a packet atomically.
func (p *PacketConn) Send(packet any) error {
	data, err := json.Marshal(packet)
	if err != nil {
		return err
	}

	var buf bytes.Buffer
	buf.Write(make([]byte, 4)) // reserve space for the length header
	zw := zlib.NewWriter(&buf)
	if _, err := zw.Write(data); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}

	out := buf.Bytes()
	binary.BigEndian.PutUint32(out[:4], uint32(len(out)-4))

	p.mu.Lock()
	defer p.mu.Unlock()
	_, err = p.conn.Write(out)
	return err
}

// Receive reads one framed packet and decodes it.
func (p *PacketConn) Receive() (map[string]any, error) {
	var header [4]byte
	if _, err := io.ReadFull(p.conn, header[:]); err != nil {
		return nil, err
	}
	size := binary.BigEndian.Uint32(header[:])
	if size > MaxPacketSize {
		return nil, ErrPacketTooLarge
	}

	compressed := make([]byte, size)
	if _, err := io.ReadFull(p.conn, compressed); err != nil {
		return nil, err
	}

	zr, err := zlib.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return nil, err
	}
	defer zr.Close()

	decompressed, err := io.ReadAll(io.LimitReader(zr, MaxPacketSize))
	if err != nil {
		return nil, err
	}

	var packet map[string]any
	if err := json.Unmarshal(decompressed, &packet); err != nil {
		return nil, err
	}
	return packet, nil
}

// Helpers for reading loosely-typed JSON packet fields.

func packetInt(packet map[string]any, key string) (int, bool) {
	v, ok := packet[key].(float64)
	return int(v), ok
}

func packetFloat(packet map[string]any, key string) float64 {
	v, _ := packet[key].(float64)
	return v
}

func packetString(packet map[string]any, key string) string {
	v, _ := packet[key].(string)
	return v
}

use anyhow::{bail, Context, Result};
use flate2::read::ZlibDecoder;
use flate2::write::ZlibEncoder;
use flate2::Compression;
use serde_json::{json, Value};
use std::collections::BTreeMap;
use std::io::{Read, Write};
use std::net::TcpStream;
use std::sync::{Arc, Mutex};
use std::time::{SystemTime, UNIX_EPOCH};

/// Maximum framed packet size (8 MiB, matching Go bridge MaxPacketSize).
pub const MAX_PACKET_SIZE: usize = 8 * 1024 * 1024;

/// Status bitmasks matching refresh/internal/bridge/protocol.go StatusFromFlags.
pub const FLAG_WA: i32 = 1;
pub const FLAG_RTE: i32 = 2;
pub const FLAG_TLE: i32 = 4;
pub const FLAG_MLE: i32 = 8;
pub const FLAG_IR: i32 = 16;
pub const FLAG_SC: i32 = 32;
pub const FLAG_OLE: i32 = 64;

/// Sink abstraction so grader can be unit-tested without a live TCP socket.
pub trait PacketSink: Send + Sync {
    fn send(&self, packet: &Value) -> Result<()>;
}

/// Framed TCP connection: `[4-byte big-endian u32 length][zlib(JSON)]`.
#[derive(Clone)]
pub struct PacketWriter {
    inner: Arc<Mutex<TcpStream>>,
}

pub struct PacketReader {
    inner: TcpStream,
}

pub fn split_stream(stream: TcpStream) -> Result<(PacketReader, PacketWriter)> {
    let writer_stream = stream.try_clone().context("clone tcp stream")?;
    Ok((
        PacketReader { inner: stream },
        PacketWriter {
            inner: Arc::new(Mutex::new(writer_stream)),
        },
    ))
}

impl PacketWriter {
    pub fn send(&self, packet: &Value) -> Result<()> {
        let frame = encode_packet(packet)?;
        let mut guard = self
            .inner
            .lock()
            .map_err(|_| anyhow::anyhow!("packet writer mutex poisoned"))?;
        guard.write_all(&frame).context("write framed packet")?;
        guard.flush().ok();
        Ok(())
    }
}

impl PacketSink for PacketWriter {
    fn send(&self, packet: &Value) -> Result<()> {
        PacketWriter::send(self, packet)
    }
}

impl PacketReader {
    pub fn recv(&mut self) -> Result<Value> {
        read_packet(&mut self.inner)
    }

    pub fn set_read_timeout(&self, dur: Option<std::time::Duration>) -> std::io::Result<()> {
        self.inner.set_read_timeout(dur)
    }

    /// Reads one framed packet, returning `Ok(None)` if the read times out
    /// before the first byte arrives. Once the first byte of a frame is read,
    /// the remaining bytes are read completely so framing never desyncs.
    pub fn recv_or_timeout(&mut self) -> Result<Option<Value>> {
        let mut first = [0u8; 1];
        match self.inner.read(&mut first) {
            Ok(0) => bail!("read packet header: unexpected EOF"),
            Ok(1) => {}
            Ok(_) => unreachable!(),
            Err(err)
                if err.kind() == std::io::ErrorKind::WouldBlock
                    || err.kind() == std::io::ErrorKind::TimedOut =>
            {
                return Ok(None);
            }
            Err(err) => return Err(err).context("read packet header"),
        }

        let prev_timeout = self.inner.read_timeout().ok().flatten();
        let _ = self.inner.set_read_timeout(None);
        let res = (|| -> Result<Value> {
            let mut rest = [0u8; 3];
            self.inner
                .read_exact(&mut rest)
                .context("read packet header")?;
            let header = [first[0], rest[0], rest[1], rest[2]];
            let size = u32::from_be_bytes(header) as usize;
            if size > MAX_PACKET_SIZE {
                bail!("packet size {} exceeds max {}", size, MAX_PACKET_SIZE);
            }
            let mut buf = vec![0u8; size];
            self.inner
                .read_exact(&mut buf)
                .context("read packet body")?;
            decode_packet_body(&buf)
        })();
        let _ = self.inner.set_read_timeout(prev_timeout);
        res.map(Some)
    }
}

pub fn encode_packet(packet: &Value) -> Result<Vec<u8>> {
    let json_bytes = serde_json::to_vec(packet).context("marshal packet json")?;
    let mut encoder = ZlibEncoder::new(Vec::new(), Compression::default());
    encoder.write_all(&json_bytes).context("zlib write")?;
    let compressed = encoder.finish().context("zlib finish")?;
    if compressed.len() > MAX_PACKET_SIZE {
        bail!("encoded packet exceeds {} bytes", MAX_PACKET_SIZE);
    }

    let len_u32 = u32::try_from(compressed.len()).context("packet length overflow")?;
    let mut out = Vec::with_capacity(4 + compressed.len());
    out.extend_from_slice(&len_u32.to_be_bytes());
    out.extend_from_slice(&compressed);
    Ok(out)
}

pub fn decode_packet_body(compressed: &[u8]) -> Result<Value> {
    if compressed.len() > MAX_PACKET_SIZE {
        bail!("packet exceeds max size {}", MAX_PACKET_SIZE);
    }
    let decoder = ZlibDecoder::new(compressed);
    let mut limited = decoder.take((MAX_PACKET_SIZE + 1) as u64);
    let mut decompressed = Vec::new();
    limited
        .read_to_end(&mut decompressed)
        .context("zlib decompress")?;
    if decompressed.len() > MAX_PACKET_SIZE {
        bail!("decompressed packet exceeds max size {}", MAX_PACKET_SIZE);
    }
    serde_json::from_slice(&decompressed).context("parse packet json")
}

pub fn read_packet<R: Read>(reader: &mut R) -> Result<Value> {
    let mut header = [0u8; 4];
    reader.read_exact(&mut header).context("read packet header")?;
    let size = u32::from_be_bytes(header) as usize;
    if size > MAX_PACKET_SIZE {
        bail!("packet size {} exceeds max {}", size, MAX_PACKET_SIZE);
    }
    let mut buf = vec![0u8; size];
    reader.read_exact(&mut buf).context("read packet body")?;
    decode_packet_body(&buf)
}

pub fn unix_timestamp_secs() -> f64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_secs_f64())
        .unwrap_or(0.0)
}

pub fn packet_handshake(
    id: &str,
    key: &str,
    problems: &[(String, f64)],
    executors: &BTreeMap<String, Vec<Value>>,
) -> Value {
    let problem_list: Vec<Value> = problems
        .iter()
        .map(|(code, mtime)| json!([code, mtime]))
        .collect();
    json!({
        "name": "handshake",
        "id": id,
        "key": key,
        "problems": problem_list,
        "executors": executors,
    })
}

pub fn packet_handshake_with_flags(
    id: &str,
    key: &str,
    problems: &[(String, f64)],
    executors: &BTreeMap<String, Vec<Value>>,
    executor_flags: &BTreeMap<String, String>,
) -> Value {
    let mut pkt = packet_handshake(id, key, problems, executors);
    pkt["executor-flags"] = json!(executor_flags);
    pkt
}

pub fn packet_supported_problems(problems: &[(String, f64)]) -> Value {
    let problem_list: Vec<Value> = problems
        .iter()
        .map(|(code, mtime)| json!([code, mtime]))
        .collect();
    json!({
        "name": "supported-problems",
        "problems": problem_list,
    })
}

pub fn packet_ping_response(when: f64, load: f64) -> Value {
    json!({
        "name": "ping-response",
        "when": when,
        "time": unix_timestamp_secs(),
        "load": load,
    })
}

pub fn packet_submission_acknowledged(submission_id: i64) -> Value {
    json!({
        "name": "submission-acknowledged",
        "submission-id": submission_id,
    })
}

pub fn packet_grading_begin(submission_id: i64, pretested: bool) -> Value {
    json!({
        "name": "grading-begin",
        "submission-id": submission_id,
        "pretested": pretested,
    })
}

pub fn packet_compile_error(submission_id: i64, log: &str) -> Value {
    json!({
        "name": "compile-error",
        "submission-id": submission_id,
        "log": log,
    })
}

pub fn packet_compile_message(submission_id: i64, log: &str) -> Value {
    json!({
        "name": "compile-message",
        "submission-id": submission_id,
        "log": log,
    })
}

pub fn packet_batch_begin(submission_id: i64) -> Value {
    json!({
        "name": "batch-begin",
        "submission-id": submission_id,
    })
}

pub fn packet_batch_end(submission_id: i64) -> Value {
    json!({
        "name": "batch-end",
        "submission-id": submission_id,
    })
}

#[allow(clippy::too_many_arguments)]
pub fn packet_test_case_status(
    submission_id: i64,
    position: usize,
    status: i32,
    time_sec: f64,
    memory_kb: f64,
    points: f64,
    total_points: f64,
    feedback: &str,
    extended_feedback: &str,
    output: &str,
) -> Value {
    json!({
        "name": "test-case-status",
        "submission-id": submission_id,
        "cases": [{
            "position": position,
            "status": status,
            "time": time_sec,
            "memory": memory_kb,
            "points": points,
            "total-points": total_points,
            "feedback": feedback,
            "extended-feedback": extended_feedback,
            "output": output,
        }]
    })
}

pub fn packet_grading_end(submission_id: i64) -> Value {
    json!({
        "name": "grading-end",
        "submission-id": submission_id,
    })
}

pub fn packet_internal_error(submission_id: i64, message: &str) -> Value {
    json!({
        "name": "internal-error",
        "submission-id": submission_id,
        "message": message,
    })
}

pub fn packet_submission_terminated(submission_id: i64) -> Value {
    json!({
        "name": "submission-terminated",
        "submission-id": submission_id,
    })
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::io::Cursor;

    #[test]
    fn roundtrip_packet_framing() {
        let pkt = packet_test_case_status(
            42, 1, 0, 0.012, 2048.0, 10.0, 10.0, "ok", "", "3\n",
        );
        let framed = encode_packet(&pkt).expect("encode");
        let mut cur = Cursor::new(framed);
        let decoded = read_packet(&mut cur).expect("decode");
        assert_eq!(decoded["name"], "test-case-status");
        assert_eq!(decoded["submission-id"], 42);
        assert_eq!(decoded["cases"][0]["points"], 10.0);
    }

    #[test]
    fn reject_oversized_packet_header() {
        let huge_len = ((MAX_PACKET_SIZE + 1) as u32).to_be_bytes();
        let mut cur = Cursor::new(huge_len.to_vec());
        let err = read_packet(&mut cur).expect_err("must reject > 8MiB");
        assert!(err.to_string().contains("exceeds max"));
    }

    #[test]
    fn recv_or_timeout_handles_idle_and_next_packet() {
        use std::net::{TcpListener, TcpStream};
        use std::time::Duration;

        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let addr = listener.local_addr().unwrap();
        let client = TcpStream::connect(addr).unwrap();
        let (server, _) = listener.accept().unwrap();

        let (mut reader, _) = split_stream(server).unwrap();
        let (_, writer) = split_stream(client).unwrap();
        reader.set_read_timeout(Some(Duration::from_millis(80))).unwrap();

        assert!(reader.recv_or_timeout().unwrap().is_none());

        writer.send(&json!({"name": "ping", "when": 123.0})).unwrap();
        let pkt = reader.recv_or_timeout().unwrap().expect("expected packet");
        assert_eq!(pkt["name"], "ping");
        assert_eq!(pkt["when"], 123.0);
    }
}

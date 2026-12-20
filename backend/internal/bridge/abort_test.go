package bridge

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"vnoj-refresh/internal/queue"
	"vnoj-refresh/internal/repositories"
)

type spyAcknowledger struct {
	mu     sync.Mutex
	acked  []uint64
	nacked []struct {
		tag     uint64
		requeue bool
	}
}

func (s *spyAcknowledger) Ack(tag uint64, _ bool) error {
	s.mu.Lock()
	s.acked = append(s.acked, tag)
	s.mu.Unlock()
	return nil
}

func (s *spyAcknowledger) Nack(tag uint64, _ bool, requeue bool) error {
	s.mu.Lock()
	s.nacked = append(s.nacked, struct {
		tag     uint64
		requeue bool
	}{tag: tag, requeue: requeue})
	s.mu.Unlock()
	return nil
}

func (s *spyAcknowledger) Reject(_ uint64, _ bool) error { return nil }

func (s *spyAcknowledger) counts() (acked int, nacked int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.acked), len(s.nacked)
}

type abortStubConn struct {
	mu       sync.Mutex
	statuses map[int32]string
}

func (d *abortStubConn) openSQLDB() *sql.DB {
	return sql.OpenDB(&abortConnector{s: d})
}

type abortConnector struct{ s *abortStubConn }

func (c *abortConnector) Connect(_ context.Context) (driver.Conn, error) { return c.s, nil }
func (c *abortConnector) Driver() driver.Driver                        { return gradingDriver{} }

func (d *abortStubConn) Prepare(_ string) (driver.Stmt, error) { return nil, errors.New("unused") }
func (d *abortStubConn) Close() error                        { return nil }
func (d *abortStubConn) Begin() (driver.Tx, error)           { return nil, errors.New("unused") }

func (d *abortStubConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if len(args) == 0 {
		return driver.RowsAffected(0), nil
	}
	subID := toInt32(args[0].Value)
	d.mu.Lock()
	defer d.mu.Unlock()
	st := d.statuses[subID]

	switch {
	case strings.Contains(query, "UpdateSubmissionProcessing"),
		strings.Contains(query, "UpdateSubmissionGradingBegin"),
		strings.Contains(query, "UpdateSubmissionResult"):
		if st == "" || st == "AB" || st == "D" || st == "CE" {
			return driver.RowsAffected(0), nil
		}
		return driver.RowsAffected(1), nil
	case strings.Contains(query, "DeleteSubmissionTestCases"):
		return driver.RowsAffected(1), nil
	}
	return driver.RowsAffected(0), nil
}

func (d *abortStubConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if len(args) == 0 {
		return &sliceRows{}, nil
	}
	subID := toInt32(args[0].Value)
	d.mu.Lock()
	st, ok := d.statuses[subID]
	d.mu.Unlock()

	switch {
	case strings.Contains(query, "GetSubmissionStatus"):
		if !ok {
			return &sliceRows{cols: []string{"status"}, rows: nil}, nil
		}
		return &sliceRows{
			cols: []string{"status"},
			rows: [][]driver.Value{{st}},
		}, nil

	case strings.Contains(query, "GetSubmissionDataForJudge"):
		if !ok {
			return &sliceRows{}, nil
		}
		now := time.Now()
		return &sliceRows{
			cols: []string{
				"id", "problem_id", "language_id", "user_id", "date", "is_pretested", "status",
				"problem_code", "time_limit", "memory_limit", "short_circuit",
				"language_key", "file_only", "file_size_limit", "source",
				"contest_participation_id", "contest_virtual", "lang_time_limit", "lang_memory_limit",
			},
			rows: [][]driver.Value{{
				int64(subID), int64(1), int64(1), int64(1), now, false, st,
				"aplusb", 1.0, int64(256), false,
				"CPP17", false, int64(65536), "int main(){}",
				nil, nil, nil, nil,
			}},
		}, nil

	case strings.Contains(query, "CountUserProblemAttempts"):
		return &sliceRows{
			cols: []string{"count"},
			rows: [][]driver.Value{{int64(0)}},
		}, nil
	}
	return &sliceRows{}, nil
}

func TestTCPServerConsumeTasksDiscardsAbortedAndTerminalDeliveries(t *testing.T) {
	stub := &abortStubConn{
		statuses: map[int32]string{
			1: "AB",
			2: "D",
			3: "CE",
			4: "QU", // valid active/rejudge submission
			// 5 intentionally missing
		},
	}
	db := stub.openSQLDB()
	defer db.Close()

	repo := repositories.New(db)
	grader := NewGrader(repo, &recordingBroadcaster{}, discardLogger(), nil)
	tasksCh := make(chan amqp.Delivery, 8)
	srv := NewTCPServer(":0", discardLogger(), repo, grader, tasksCh)

	acks := make(map[int]*spyAcknowledger)
	sendTask := func(id int, rejudge bool) {
		ack := &spyAcknowledger{}
		acks[id] = ack
		body, _ := json.Marshal(queue.SubmissionTask{
			SubmissionID: id,
			ProblemCode:  "aplusb",
			LanguageKey:  "CPP17",
			Source:       "int main(){}",
			IsRejudge:    rejudge,
		})
		tasksCh <- amqp.Delivery{
			Acknowledger: ack,
			DeliveryTag:  uint64(id),
			Body:         body,
		}
	}

	sendTask(1, false) // AB -> discarded & acked
	sendTask(2, false) // D -> discarded & acked
	sendTask(3, false) // CE -> discarded & acked
	sendTask(5, false) // missing -> discarded & acked
	sendTask(4, true)  // QU (valid rejudge) -> tracked & queued
	close(tasksCh)

	srv.consumeTasks()

	for _, id := range []int{1, 2, 3, 5} {
		a, n := acks[id].counts()
		if a != 1 || n != 0 {
			t.Fatalf("submission %d: ack=%d nack=%d, want 1/0", id, a, n)
		}
		if srv.JudgeList().HasSubmission(id) {
			t.Fatalf("submission %d should not be queued in JudgeList", id)
		}
	}

	// Submission 4 (QU rejudge) must remain queued & pending ack until graded or aborted.
	if !srv.JudgeList().HasSubmission(4) {
		t.Fatal("valid QU rejudge submission 4 should be queued in JudgeList")
	}
	a4, _ := acks[4].counts()
	if a4 != 0 {
		t.Fatalf("submission 4 should not be acked yet, got %d", a4)
	}

	// TCPServer.AckSubmission should ack pending delivery 4 (used by AbortSubmission).
	srv.AckSubmission(4)
	a4, _ = acks[4].counts()
	if a4 != 1 {
		t.Fatalf("expected AckSubmission(4) to ack delivery, got %d", a4)
	}
}

func TestDeliverTaskErrSubmissionAbortedAcksWithoutEvictingJudge(t *testing.T) {
	stub := &abortStubConn{
		statuses: map[int32]string{
			10: "AB",
			11: "QU",
		},
	}
	db := stub.openSQLDB()
	defer db.Close()

	repo := repositories.New(db)
	grader := NewGrader(repo, &recordingBroadcaster{}, discardLogger(), nil)
	jl := NewJudgeList(discardLogger())
	acker := &recordingAcker{}

	serverPipe, clientPipe := net.Pipe()
	defer serverPipe.Close()
	defer clientPipe.Close()

	// Drain clientPipe so jc.send(submission-request) for #11 does not block.
	receivedCh := make(chan map[string]any, 4)
	go func() {
		pc := NewPacketConn(clientPipe)
		for {
			pkt, err := pc.Receive()
			if err != nil {
				return
			}
			receivedCh <- pkt
		}
	}()

	jc := NewJudgeClient(serverPipe, discardLogger(), repo, jl, grader, acker)
	jc.mu.Lock()
	jc.name = "j1"
	jc.tier = 1
	jc.problems = map[string]struct{}{"aplusb": {}}
	jc.executors = map[string][]any{"CPP17": nil}
	jc.mu.Unlock()
	jl.Register(jc)

	// Queue #11 behind #10 by calling Judge(#10) while #10 turns AB before dispatch.
	// When #10 hits ErrSubmissionAborted, #10 must be acked and judge must remain registered.
	if jl.Judge(task(10, 0)) {
		t.Fatal("aborted submission #10 must not be dispatched")
	}
	if jl.JudgeCount() != 1 {
		t.Fatalf("JudgeCount = %d, want 1 (aborted submission must not evict judge)", jl.JudgeCount())
	}
	if jl.HasSubmission(10) {
		t.Fatal("aborted submission #10 must not stay in JudgeList")
	}
	if len(acker.acked) != 1 || acker.acked[0] != 10 {
		t.Fatalf("expected AckSubmission(10), got %v", acker.acked)
	}

	// Verify judge immediately accepts #11 afterward.
	if !jl.Judge(task(11, 0)) {
		t.Fatal("judge should accept #11 after #10 aborted")
	}
	jc.cancelNoResponseTimer()

	select {
	case pkt := <-receivedCh:
		if pkt["name"] != PacketSubmissionRequest {
			t.Fatalf("expected submission-request packet, got %v", pkt["name"])
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for submission-request for #11")
	}
}

func TestGraderGuardsTerminalAndAbortedUpdates(t *testing.T) {
	st := newGradingStubState(301, 100, false)
	st.mu.Lock()
	st.status = "AB"
	st.result = "AB"
	st.mu.Unlock()

	db := newGradingStubDB(st).openSQLDB()
	defer db.Close()

	repo := repositories.New(db)
	bc := &recordingBroadcaster{}
	acker := &recordingAcker{}
	grader := NewGrader(repo, bc, discardLogger(), nil)

	serverPipe, clientPipe := net.Pipe()
	defer serverPipe.Close()
	defer clientPipe.Close()
	go func() {
		_, _ = io.Copy(io.Discard, clientPipe)
	}()

	jc := NewJudgeClient(serverPipe, discardLogger(), repo, nil, grader, acker)

	grader.OnSubmissionProcessing(jc, 301)
	if bc.hasEvent("processing") {
		t.Fatal("must not broadcast processing when submission is already AB")
	}

	grader.OnGradingBegin(jc, map[string]any{"submission-id": float64(301)})
	st.mu.Lock()
	if st.deleteCasesCalls != 0 {
		t.Fatalf("DeleteSubmissionTestCases called %d times on AB submission, want 0", st.deleteCasesCalls)
	}
	st.mu.Unlock()
	if bc.hasEvent("grading-begin") {
		t.Fatal("must not broadcast grading-begin on AB submission")
	}

	grader.OnGradingEnd(jc, map[string]any{"submission-id": float64(301)})
	if bc.hasEvent("grading-end") {
		t.Fatal("must not broadcast grading-end on AB submission")
	}
	if len(acker.acked) < 1 {
		t.Fatal("expected aborted submission delivery to be acked")
	}
}

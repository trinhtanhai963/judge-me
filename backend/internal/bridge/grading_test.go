package bridge

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"

	amqp "github.com/rabbitmq/amqp091-go"

	"vnoj-refresh/internal/repositories"
)

type gradingStubState struct {
	mu sync.Mutex

	submissionID    int32
	status          string
	result          string
	points          float64
	casePoints      float64
	caseTotal       float64
	problemPoints   float64
	problemPartial  bool
	failBegin       bool
	failDeleteCases bool
	failCaseNumber  map[int32]bool // 1-based case numbers that fail CreateSubmissionTestCase
	cases           map[int32]repositories.SubmissionTestCase

	beginCalls        int
	deleteCasesCalls  int
	resetIncompCalls  int
	updateResultCalls int
	ieCalls           int
	lastIEError       string
}

func newGradingStubState(subID int32, problemPoints float64, partial bool) *gradingStubState {
	return &gradingStubState{
		submissionID:   subID,
		status:         "QU",
		problemPoints:  problemPoints,
		problemPartial: partial,
		failCaseNumber: make(map[int32]bool),
		cases:          make(map[int32]repositories.SubmissionTestCase),
	}
}

type gradingStubDB struct {
	mu     sync.Mutex
	states map[int32]*gradingStubState
}

func newGradingStubDB(states ...*gradingStubState) *gradingStubDB {
	m := make(map[int32]*gradingStubState, len(states))
	for _, s := range states {
		m[s.submissionID] = s
	}
	return &gradingStubDB{states: m}
}

func (d *gradingStubDB) stateFor(id int32) *gradingStubState {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.states[id]
}

func (d *gradingStubDB) openSQLDB() *sql.DB {
	return sql.OpenDB(&gradingConnector{db: d})
}

type gradingConnector struct{ db *gradingStubDB }

func (c *gradingConnector) Connect(_ context.Context) (driver.Conn, error) {
	return &gradingConn{db: c.db}, nil
}
func (c *gradingConnector) Driver() driver.Driver { return gradingDriver{} }

type gradingDriver struct{}

func (gradingDriver) Open(_ string) (driver.Conn, error) { return nil, errors.New("unused") }

type gradingConn struct{ db *gradingStubDB }

func (c *gradingConn) Prepare(_ string) (driver.Stmt, error) { return nil, errors.New("unused") }
func (c *gradingConn) Close() error                        { return nil }
func (c *gradingConn) Begin() (driver.Tx, error)           { return nil, errors.New("unused") }

func toInt32(v any) int32 {
	switch x := v.(type) {
	case int64:
		return int32(x)
	case int32:
		return x
	case int:
		return int32(x)
	default:
		return 0
	}
}

func toFloat64(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int64:
		return float64(x)
	default:
		return 0
	}
}

func toString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func (c *gradingConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if len(args) == 0 {
		return driver.RowsAffected(0), nil
	}
	subID := toInt32(args[0].Value)
	st := c.db.stateFor(subID)
	if st == nil {
		return driver.RowsAffected(0), nil
	}

	st.mu.Lock()
	defer st.mu.Unlock()

	switch {
	case strings.Contains(query, "UpdateSubmissionProcessing"):
		if st.status == "AB" || st.status == "D" || st.status == "CE" {
			return driver.RowsAffected(0), nil
		}
		st.status = "P"
		return driver.RowsAffected(1), nil

	case strings.Contains(query, "UpdateSubmissionGradingBegin"):
		st.beginCalls++
		if st.failBegin {
			return nil, errors.New("simulated begin failure")
		}
		if st.status == "AB" || st.status == "D" || st.status == "CE" {
			return driver.RowsAffected(0), nil
		}
		st.status = "G"
		return driver.RowsAffected(1), nil

	case strings.Contains(query, "DeleteSubmissionTestCases"):
		st.deleteCasesCalls++
		if st.failDeleteCases {
			return nil, errors.New("simulated delete test cases failure")
		}
		st.cases = make(map[int32]repositories.SubmissionTestCase)
		return driver.RowsAffected(1), nil

	case strings.Contains(query, "CreateSubmissionTestCase"):
		caseNum := toInt32(args[1].Value)
		if st.failCaseNumber[caseNum] {
			return nil, errors.New("simulated insert test case failure")
		}
		status := toString(args[2].Value)
		tVal := toFloat64(args[3].Value)
		mVal := toFloat64(args[4].Value)
		pts := toFloat64(args[5].Value)
		tot := toFloat64(args[6].Value)
		var batchPtr *int32
		if args[7].Value != nil {
			b := toInt32(args[7].Value)
			batchPtr = &b
		}
		st.cases[caseNum] = repositories.SubmissionTestCase{
			SubmissionID: subID,
			Case:         caseNum,
			Status:       status,
			Time:         ptrFloat64(tVal),
			Memory:       ptrFloat64(mVal),
			Points:       ptrFloat64(pts),
			Total:        ptrFloat64(tot),
			Batch:        batchPtr,
		}
		return driver.RowsAffected(1), nil

	case strings.Contains(query, "UpdateSubmissionCurrentTestcase"):
		return driver.RowsAffected(1), nil

	case strings.Contains(query, "ResetSubmissionForIncompleteRun"):
		st.resetIncompCalls++
		if st.status == "AB" || st.status == "D" || st.status == "CE" {
			return driver.RowsAffected(0), nil
		}
		st.status = "QU"
		st.result = ""
		st.points = 0
		st.casePoints = 0
		st.caseTotal = 0
		return driver.RowsAffected(1), nil

	case strings.Contains(query, "UpdateSubmissionResult"):
		st.updateResultCalls++
		if st.status == "AB" || st.status == "D" || st.status == "CE" {
			return driver.RowsAffected(0), nil
		}
		st.status = "D"
		st.points = toFloat64(args[3].Value)
		st.casePoints = toFloat64(args[4].Value)
		st.caseTotal = toFloat64(args[5].Value)
		st.result = toString(args[6].Value)
		return driver.RowsAffected(1), nil

	case strings.Contains(query, "UpdateSubmissionInternalError"):
		st.ieCalls++
		if st.status == "AB" || st.status == "D" || st.status == "CE" {
			return driver.RowsAffected(0), nil
		}
		st.status = "IE"
		st.result = "IE"
		st.points = 0
		st.casePoints = 0
		st.caseTotal = 0
		st.lastIEError = toString(args[1].Value)
		return driver.RowsAffected(1), nil

	case strings.Contains(query, "UpdateSubmissionAborted"):
		if st.status == "D" || st.status == "CE" {
			return driver.RowsAffected(0), nil
		}
		st.status = "AB"
		st.result = "AB"
		st.points = 0
		return driver.RowsAffected(1), nil
	}
	return driver.RowsAffected(0), nil
}

func (c *gradingConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if len(args) == 0 {
		return &sliceRows{}, nil
	}
	subID := toInt32(args[0].Value)
	st := c.db.stateFor(subID)
	if st == nil {
		return &sliceRows{}, nil
	}
	st.mu.Lock()
	defer st.mu.Unlock()

	switch {
	case strings.Contains(query, "GetSubmissionStatus"):
		return &sliceRows{
			cols: []string{"status"},
			rows: [][]driver.Value{{st.status}},
		}, nil

	case strings.Contains(query, "GetSubmissionGradingInfo"):
		return &sliceRows{
			cols: []string{
				"id", "user_id", "contest_object_id", "case_points", "case_total",
				"problem_id", "problem_code", "problem_points", "problem_partial",
				"problem_is_public", "problem_is_org_private", "testcase_visibility", "language_key",
			},
			rows: [][]driver.Value{{
				int64(st.submissionID), int64(1), nil, st.casePoints, st.caseTotal,
				int64(10), "aplusb", st.problemPoints, st.problemPartial,
				true, false, "A", "CPP17",
			}},
		}, nil

	case strings.Contains(query, "GetSubmissionTestCases"):
		var rows [][]driver.Value
		for i := int32(1); i <= 20; i++ {
			tc, ok := st.cases[i]
			if !ok {
				continue
			}
			var batchVal driver.Value
			if tc.Batch != nil {
				batchVal = int64(*tc.Batch)
			}
			rows = append(rows, []driver.Value{
				int64(i), int64(tc.SubmissionID), int64(tc.Case), tc.Status,
				derefFloat64(tc.Time), derefFloat64(tc.Memory),
				derefFloat64(tc.Points), derefFloat64(tc.Total),
				batchVal, "", "", "",
			})
		}
		return &sliceRows{
			cols: []string{
				"id", "submission_id", "case", "status", "time", "memory",
				"points", "total", "batch", "feedback", "extended_feedback", "output",
			},
			rows: rows,
		}, nil
	}
	return &sliceRows{}, nil
}

type sliceRows struct {
	cols []string
	rows [][]driver.Value
	idx  int
}

func (r *sliceRows) Columns() []string { return r.cols }
func (r *sliceRows) Close() error      { return nil }
func (r *sliceRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}

type recordingBroadcaster struct {
	mu     sync.Mutex
	events []string
}

func (b *recordingBroadcaster) BroadcastJudgeUpdate(_ int, payload any) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if m, ok := payload.(map[string]any); ok {
		if typ, ok := m["type"].(string); ok {
			b.events = append(b.events, typ)
		}
	}
}

func (b *recordingBroadcaster) hasEvent(typ string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, e := range b.events {
		if e == typ {
			return true
		}
	}
	return false
}

type recordingAcker struct {
	mu     sync.Mutex
	acked  []int
	nacked []struct {
		id      int
		requeue bool
	}
}

func (a *recordingAcker) AckSubmission(id int) {
	a.mu.Lock()
	a.acked = append(a.acked, id)
	a.mu.Unlock()
}

func (a *recordingAcker) NackSubmission(id int, requeue bool) {
	a.mu.Lock()
	a.nacked = append(a.nacked, struct {
		id      int
		requeue bool
	}{id: id, requeue: requeue})
	a.mu.Unlock()
}

func testCasePacket(subID int, pos int, flags int, pts, tot float64) map[string]any {
	return map[string]any{
		"name":          PacketTestCaseStatus,
		"submission-id": float64(subID),
		"cases": []any{
			map[string]any{
				"position":     float64(pos),
				"status":       float64(flags),
				"points":       pts,
				"total-points": tot,
				"time":         0.05,
				"memory":       1024.0,
				"feedback":     "",
			},
		},
	}
}

func newTestJudgeClient(name string, acker TaskAcker) *JudgeClient {
	return &JudgeClient{
		logger:    discardLogger(),
		name:      name,
		stopPing:  make(chan struct{}),
		acker:     acker,
		problems:  map[string]struct{}{},
		executors: map[string][]any{},
	}
}

func TestIncompleteRunWithholdsACAndCleansUpOnCaseWriteFailure(t *testing.T) {
	st := newGradingStubState(101, 100, false)
	st.failCaseNumber[2] = true // AC case 1 succeeds, WA case 2 fails persistence.
	db := newGradingStubDB(st).openSQLDB()
	defer db.Close()

	repo := repositories.New(db)
	bc := &recordingBroadcaster{}
	acker := &recordingAcker{}

	hookCh := make(chan repositories.GetSubmissionGradingInfoRow, 1)
	grader := NewGrader(repo, bc, discardLogger(), func(_ int, info repositories.GetSubmissionGradingInfoRow, _ float64) {
		hookCh <- info
	})
	jc := newTestJudgeClient("j1", acker)

	grader.OnGradingBegin(jc, map[string]any{"submission-id": float64(101), "pretested": false})
	grader.OnTestCase(jc, testCasePacket(101, 1, 0, 10, 10)) // AC
	grader.OnTestCase(jc, testCasePacket(101, 2, 1, 0, 10))  // WA -> fails write
	grader.OnGradingEnd(jc, map[string]any{"submission-id": float64(101)})

	st.mu.Lock()
	defer st.mu.Unlock()
	if st.updateResultCalls != 0 {
		t.Fatalf("UpdateSubmissionResult called %d times, want 0", st.updateResultCalls)
	}
	if st.result == "AC" || st.status == "D" {
		t.Fatalf("incomplete run produced status=%q result=%q; must withhold AC", st.status, st.result)
	}
	if st.status != "QU" {
		t.Fatalf("status = %q, want QU after incomplete reset", st.status)
	}
	if st.resetIncompCalls != 1 {
		t.Fatalf("ResetSubmissionForIncompleteRun calls = %d, want 1", st.resetIncompCalls)
	}
	if len(st.cases) != 0 {
		t.Fatalf("expected partial testcases deleted, found %d", len(st.cases))
	}
	if len(acker.acked) != 0 {
		t.Fatalf("expected no AckSubmission, got %v", acker.acked)
	}
	if len(acker.nacked) != 1 || acker.nacked[0].id != 101 || !acker.nacked[0].requeue {
		t.Fatalf("expected NackSubmission(101, true), got %+v", acker.nacked)
	}
	if bc.hasEvent("grading-end") {
		t.Fatal("must not broadcast grading-end for incomplete run")
	}
	select {
	case <-hookCh:
		t.Fatal("onGraded must not be called for incomplete run")
	default:
	}
}

func TestIncompleteRunBoundedRegradeSucceedsOnRetry(t *testing.T) {
	st := newGradingStubState(102, 100, false)
	st.failCaseNumber[2] = true
	db := newGradingStubDB(st).openSQLDB()
	defer db.Close()

	repo := repositories.New(db)
	bc := &recordingBroadcaster{}
	acker := &recordingAcker{}
	hookDone := make(chan struct{}, 1)
	grader := NewGrader(repo, bc, discardLogger(), func(_ int, _ repositories.GetSubmissionGradingInfoRow, _ float64) {
		hookDone <- struct{}{}
	})
	jc := newTestJudgeClient("j1", acker)

	// Attempt 1 fails on case 2 (WA) -> requeues.
	grader.OnGradingBegin(jc, map[string]any{"submission-id": float64(102)})
	grader.OnTestCase(jc, testCasePacket(102, 1, 0, 10, 10))
	grader.OnTestCase(jc, testCasePacket(102, 2, 1, 0, 10))
	grader.OnGradingEnd(jc, map[string]any{"submission-id": float64(102)})

	// Attempt 2 succeeds on all cases -> persists WA with 0 points (non-partial).
	st.mu.Lock()
	st.failCaseNumber[2] = false
	st.mu.Unlock()

	grader.OnGradingBegin(jc, map[string]any{"submission-id": float64(102)})
	grader.OnTestCase(jc, testCasePacket(102, 1, 0, 10, 10))
	grader.OnTestCase(jc, testCasePacket(102, 2, 1, 0, 10))
	grader.OnGradingEnd(jc, map[string]any{"submission-id": float64(102)})

	st.mu.Lock()
	if st.status != "D" || st.result != "WA" || st.points != 0 {
		t.Fatalf("after retry: status=%q result=%q points=%v, want D/WA/0", st.status, st.result, st.points)
	}
	if len(st.cases) != 2 {
		t.Fatalf("expected 2 cases persisted on retry, got %d", len(st.cases))
	}
	st.mu.Unlock()

	if len(acker.acked) != 1 || acker.acked[0] != 102 {
		t.Fatalf("expected AckSubmission(102), got %v", acker.acked)
	}
	<-hookDone
}

func TestIncompleteRunExhaustedRetriesMarksIEWithZeroScore(t *testing.T) {
	for _, partial := range []bool{false, true} {
		st := newGradingStubState(103, 100, partial)
		st.failCaseNumber[2] = true
		db := newGradingStubDB(st).openSQLDB()

		repo := repositories.New(db)
		bc := &recordingBroadcaster{}
		acker := &recordingAcker{}
		hookCh := make(chan repositories.GetSubmissionGradingInfoRow, 1)
		grader := NewGrader(repo, bc, discardLogger(), func(_ int, info repositories.GetSubmissionGradingInfoRow, _ float64) {
			hookCh <- info
		})
		jc := newTestJudgeClient("j1", acker)

		// 1 initial + 2 retries = 3 total attempts before exhaustion.
		for attempt := 0; attempt < 3; attempt++ {
			grader.OnGradingBegin(jc, map[string]any{"submission-id": float64(103)})
			grader.OnTestCase(jc, testCasePacket(103, 1, 0, 10, 10))
			grader.OnTestCase(jc, testCasePacket(103, 2, 1, 0, 10))
			grader.OnGradingEnd(jc, map[string]any{"submission-id": float64(103)})
		}

		st.mu.Lock()
		if st.status != "IE" || st.result != "IE" || st.points != 0 {
			t.Fatalf("partial=%v: status=%q result=%q points=%v, want IE/IE/0", partial, st.status, st.result, st.points)
		}
		if len(st.cases) != 0 {
			t.Fatalf("partial=%v: expected partial cases cleared on IE, got %d", partial, len(st.cases))
		}
		if st.ieCalls != 1 {
			t.Fatalf("partial=%v: ieCalls=%d, want 1", partial, st.ieCalls)
		}
		st.mu.Unlock()

		if len(acker.nacked) != 2 {
			t.Fatalf("partial=%v: expected 2 nacks before IE, got %d", partial, len(acker.nacked))
		}
		if len(acker.acked) != 1 || acker.acked[0] != 103 {
			t.Fatalf("partial=%v: expected AckSubmission(103) on IE exhaustion, got %v", partial, acker.acked)
		}
		if !bc.hasEvent("internal-error") {
			t.Fatalf("partial=%v: expected internal-error broadcast", partial)
		}
		info := <-hookCh
		if derefFloat64(info.CasePoints) != 0 || derefFloat64(info.CaseTotal) != 0 {
			t.Fatalf("partial=%v: terminal hook case points/total = %v/%v, want 0/0", partial, derefFloat64(info.CasePoints), derefFloat64(info.CaseTotal))
		}
		_ = db.Close()
	}
}

func TestIncompleteRunOnGradingBeginDeleteFailure(t *testing.T) {
	st := newGradingStubState(104, 100, false)
	st.failDeleteCases = true
	st.cases[99] = testCase(99, "AC", 0.1, 100, 10, 10, 0) // stale row from earlier run
	db := newGradingStubDB(st).openSQLDB()
	defer db.Close()

	repo := repositories.New(db)
	acker := &recordingAcker{}
	grader := NewGrader(repo, &recordingBroadcaster{}, discardLogger(), nil)
	jc := newTestJudgeClient("j1", acker)

	grader.OnGradingBegin(jc, map[string]any{"submission-id": float64(104)})
	grader.OnTestCase(jc, testCasePacket(104, 1, 0, 10, 10))
	grader.OnGradingEnd(jc, map[string]any{"submission-id": float64(104)})

	st.mu.Lock()
	if st.updateResultCalls != 0 {
		t.Fatalf("UpdateSubmissionResult called %d times despite DeleteSubmissionTestCases failure", st.updateResultCalls)
	}
	st.mu.Unlock()
	if len(acker.nacked) != 1 {
		t.Fatalf("expected NackSubmission on DeleteSubmissionTestCases failure, got %+v", acker.nacked)
	}
}

func TestShortCircuitAndPretestsOnlyDoNotFalseTriggerIncomplete(t *testing.T) {
	st := newGradingStubState(105, 100, false)
	db := newGradingStubDB(st).openSQLDB()
	defer db.Close()

	repo := repositories.New(db)
	acker := &recordingAcker{}
	grader := NewGrader(repo, &recordingBroadcaster{}, discardLogger(), nil)
	jc := newTestJudgeClient("j1", acker)

	// Only 1 case emitted (short-circuit or pretests-only), 0 write errors.
	grader.OnGradingBegin(jc, map[string]any{"submission-id": float64(105), "pretested": true})
	grader.OnTestCase(jc, testCasePacket(105, 1, 1, 0, 10))
	grader.OnGradingEnd(jc, map[string]any{"submission-id": float64(105)})

	st.mu.Lock()
	if st.status != "D" || st.result != "WA" {
		t.Fatalf("status=%q result=%q, want D/WA", st.status, st.result)
	}
	st.mu.Unlock()
	if len(acker.acked) != 1 || acker.acked[0] != 105 {
		t.Fatalf("expected AckSubmission(105), got %v", acker.acked)
	}
}

func TestConcurrentIncompleteAndHealthyRunsUnderRace(t *testing.T) {
	stBad := newGradingStubState(201, 100, false)
	stBad.failCaseNumber[2] = true
	stGood := newGradingStubState(202, 100, false)

	db := newGradingStubDB(stBad, stGood).openSQLDB()
	defer db.Close()

	repo := repositories.New(db)
	acker := &recordingAcker{}
	grader := NewGrader(repo, &recordingBroadcaster{}, discardLogger(), nil)

	jc1 := newTestJudgeClient("j1", acker)
	jc2 := newTestJudgeClient("j2", acker)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		grader.OnGradingBegin(jc1, map[string]any{"submission-id": float64(201)})
		grader.OnTestCase(jc1, testCasePacket(201, 1, 0, 10, 10))
		grader.OnTestCase(jc1, testCasePacket(201, 2, 1, 0, 10))
		grader.OnGradingEnd(jc1, map[string]any{"submission-id": float64(201)})
	}()
	go func() {
		defer wg.Done()
		grader.OnGradingBegin(jc2, map[string]any{"submission-id": float64(202)})
		grader.OnTestCase(jc2, testCasePacket(202, 1, 0, 10, 10))
		grader.OnTestCase(jc2, testCasePacket(202, 2, 0, 10, 10))
		grader.OnGradingEnd(jc2, map[string]any{"submission-id": float64(202)})
	}()
	wg.Wait()

	stBad.mu.Lock()
	if stBad.status != "QU" || stBad.updateResultCalls != 0 {
		t.Fatalf("bad run corrupted: status=%q updateResultCalls=%d", stBad.status, stBad.updateResultCalls)
	}
	stBad.mu.Unlock()

	stGood.mu.Lock()
	if stGood.status != "D" || stGood.result != "AC" || stGood.points != 100 {
		t.Fatalf("good run affected: status=%q result=%q points=%v", stGood.status, stGood.result, stGood.points)
	}
	stGood.mu.Unlock()
}

func TestIncompleteRunAbortedMidGradeDoesNotRequeueOrOverwriteAB(t *testing.T) {
	st := newGradingStubState(203, 100, false)
	st.failCaseNumber[2] = true
	db := newGradingStubDB(st).openSQLDB()
	defer db.Close()

	repo := repositories.New(db)
	acker := &recordingAcker{}
	grader := NewGrader(repo, &recordingBroadcaster{}, discardLogger(), nil)
	jc := newTestJudgeClient("j1", acker)

	grader.OnGradingBegin(jc, map[string]any{"submission-id": float64(203)})
	grader.OnTestCase(jc, testCasePacket(203, 1, 0, 10, 10))
	grader.OnTestCase(jc, testCasePacket(203, 2, 1, 0, 10))

	// Simulate user cancelling submission mid-grade.
	st.mu.Lock()
	st.status = "AB"
	st.result = "AB"
	st.mu.Unlock()

	grader.OnGradingEnd(jc, map[string]any{"submission-id": float64(203)})

	st.mu.Lock()
	if st.status != "AB" || st.resetIncompCalls != 0 || st.ieCalls != 0 {
		t.Fatalf("AB overwritten or mutated: status=%q resets=%d ie=%d", st.status, st.resetIncompCalls, st.ieCalls)
	}
	st.mu.Unlock()

	if len(acker.nacked) != 0 {
		t.Fatalf("AB submission must not be nacked/requeued: %+v", acker.nacked)
	}
	if len(acker.acked) != 1 || acker.acked[0] != 203 {
		t.Fatalf("AB submission must be acked: %v", acker.acked)
	}
}

// Keep amqp import referenced cleanly if needed by shared helpers.
var _ amqp.Delivery

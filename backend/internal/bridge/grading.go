package bridge

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"math"
	"sync"
	"time"

	"vnoj-refresh/internal/repositories"
	"vnoj-refresh/pkg/scoring"
)

// WebSocket update throttling: at most updateRateLimit test-case broadcasts
// per updateRateWindow per submission, so a fast judge cannot flood clients.
const (
	updateRateLimit             = 5
	updateRateWindow            = 500 * time.Millisecond
	feedbackMaxLen              = 50
	defaultMaxIncompleteRetries = 2
)

// Nil-safe dereference helpers for sqlc's pointer-typed nullable columns.
func derefBool(p *bool) bool {
	return p != nil && *p
}

func derefInt32(p *int32) int32 {
	if p == nil {
		return 0
	}
	return *p
}

func derefFloat64(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

// Broadcaster pushes realtime updates to subscribed websocket clients.
type Broadcaster interface {
	BroadcastJudgeUpdate(submissionID int, payload any)
}

// PostGradingHook runs after a submission is fully graded, for the slow work
// (user points, problem stats, contest scores) that must not block the bridge.
type PostGradingHook func(submissionID int, info repositories.GetSubmissionGradingInfoRow, totalTime float64)

// Grader owns all database writes triggered by judge packets.
type Grader struct {
	repo        *repositories.Queries
	broadcaster Broadcaster
	logger      *slog.Logger
	onGraded    PostGradingHook

	rateMu  sync.Mutex
	rates   map[int]*rateCounter
	timeout time.Duration

	runMu                sync.Mutex
	runs                 map[int]*gradingRunState
	incompleteRetries    map[int]int
	maxIncompleteRetries int
}

type gradingRunState struct {
	client       *JudgeClient
	incomplete   bool
	failedWrites int
	lastErr      string
}

type rateCounter struct {
	count int
	reset time.Time
}

func NewGrader(repo *repositories.Queries, broadcaster Broadcaster, logger *slog.Logger, onGraded PostGradingHook) *Grader {
	return &Grader{
		repo:                 repo,
		broadcaster:          broadcaster,
		logger:               logger,
		onGraded:             onGraded,
		rates:                make(map[int]*rateCounter),
		runs:                 make(map[int]*gradingRunState),
		incompleteRetries:    make(map[int]int),
		maxIncompleteRetries: defaultMaxIncompleteRetries,
		timeout:              10 * time.Second,
	}
}

func isTerminalOrAbortedStatus(status string) bool {
	return status == "AB" || status == "D" || status == "CE"
}

func judgeName(jc *JudgeClient) string {
	if jc == nil {
		return ""
	}
	return jc.Name()
}

func (g *Grader) beginRun(submissionID int, jc *JudgeClient) {
	g.runMu.Lock()
	defer g.runMu.Unlock()
	if g.runs == nil {
		g.runs = make(map[int]*gradingRunState)
	}
	g.runs[submissionID] = &gradingRunState{client: jc}
}

func (g *Grader) markRunIncomplete(submissionID int, jc *JudgeClient, err error) {
	g.runMu.Lock()
	defer g.runMu.Unlock()
	if g.runs == nil {
		g.runs = make(map[int]*gradingRunState)
	}
	st := g.runs[submissionID]
	if st == nil {
		st = &gradingRunState{client: jc}
		g.runs[submissionID] = st
	} else if jc != nil && st.client != nil && st.client != jc {
		return
	}
	st.incomplete = true
	st.failedWrites++
	if err != nil {
		st.lastErr = err.Error()
	}
}

func (g *Grader) finishRun(submissionID int, jc *JudgeClient) (bool, string) {
	g.runMu.Lock()
	defer g.runMu.Unlock()
	st := g.runs[submissionID]
	if st == nil {
		return false, ""
	}
	if jc != nil && st.client != nil && st.client != jc {
		return false, ""
	}
	delete(g.runs, submissionID)
	return st.incomplete, st.lastErr
}

// ClearRun discards active incomplete-run tracking for submissionID.
func (g *Grader) ClearRun(submissionID int) {
	g.runMu.Lock()
	delete(g.runs, submissionID)
	g.runMu.Unlock()
}

func (g *Grader) clearRetries(submissionID int) {
	g.runMu.Lock()
	delete(g.incompleteRetries, submissionID)
	g.runMu.Unlock()
}

func (g *Grader) nextIncompleteRetry(submissionID int) bool {
	g.runMu.Lock()
	defer g.runMu.Unlock()
	if g.incompleteRetries == nil {
		g.incompleteRetries = make(map[int]int)
	}
	attempt := g.incompleteRetries[submissionID] + 1
	if attempt <= g.maxIncompleteRetries {
		g.incompleteRetries[submissionID] = attempt
		return true
	}
	delete(g.incompleteRetries, submissionID)
	return false
}

func (g *Grader) ctx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), g.timeout)
}

// SetPostGradingHook installs the callback run after each completed grading.
// It is set once during startup, before any judge connects.
func (g *Grader) SetPostGradingHook(hook PostGradingHook) { g.onGraded = hook }

// BroadcastState pushes a bare state change to websocket subscribers.
func (g *Grader) BroadcastState(submissionID int, state string) {
	if g.broadcaster == nil {
		return
	}
	g.broadcaster.BroadcastJudgeUpdate(submissionID, map[string]any{
		"type":          state,
		"submission_id": submissionID,
	})
}

// SubmissionRequestData builds the submission-request packet, applying any
// per-language time/memory limit override.
func (g *Grader) SubmissionRequestData(submissionID int, problemCode, language, source string) (map[string]any, error) {
	ctx, cancel := g.ctx()
	defer cancel()

	data, err := g.repo.GetSubmissionDataForJudge(ctx, int32(submissionID))
	if err != nil {
		return nil, err
	}
	if isTerminalOrAbortedStatus(data.Status) {
		return nil, ErrSubmissionAborted
	}

	timeLimit, memoryLimit := data.TimeLimit, float64(data.MemoryLimit)
	if data.LangTimeLimit != nil {
		timeLimit = *data.LangTimeLimit
	}
	if data.LangMemoryLimit != nil {
		memoryLimit = float64(*data.LangMemoryLimit)
	}

	// Attempt number within the contest participation (1-based).
	attempts, err := g.repo.CountUserProblemAttempts(ctx, repositories.CountUserProblemAttemptsParams{
		ProblemID: data.ProblemID,
		UserID:    data.UserID,
		Date:      data.Date,
	})
	if err != nil {
		g.logger.Warn("Failed to count prior attempts", "submission_id", submissionID, "error", err)
	}

	contestNo := -1
	if data.ContestVirtual != nil {
		contestNo = int(*data.ContestVirtual)
	}

	return map[string]any{
		"name":          PacketSubmissionRequest,
		"submission-id": submissionID,
		"problem-id":    problemCode,
		"language":      language,
		"source":        source,
		"time-limit":    timeLimit,
		"memory-limit":  memoryLimit,
		"short-circuit": derefBool(data.ShortCircuit),
		"meta": map[string]any{
			"pretests-only":   derefBool(data.IsPretested),
			"in-contest":      contestNo,
			"attempt-no":      attempts + 1,
			"user":            data.UserID,
			"file-only":       derefBool(data.FileOnly),
			"file-size-limit": derefInt32(data.FileSizeLimit),
		},
	}, nil
}

// OnSubmissionProcessing marks the submission as picked up by a judge.
func (g *Grader) OnSubmissionProcessing(jc *JudgeClient, submissionID int) {
	ctx, cancel := g.ctx()
	defer cancel()

	var judgeID int32
	if jc != nil {
		jc.mu.RLock()
		judgeID = jc.judgeID
		jc.mu.RUnlock()
	}

	affected, err := g.repo.UpdateSubmissionProcessing(ctx, repositories.UpdateSubmissionProcessingParams{
		ID:         int32(submissionID),
		JudgedOnID: ptrInt32(judgeID),
	})
	if err != nil {
		g.logger.Error("Failed to mark submission processing", "submission_id", submissionID, "error", err)
		return
	}
	if affected == 0 {
		if jc != nil {
			jc.Abort()
			jc.ackSubmission(submissionID)
		}
		g.logger.Info("Ignoring processing update for terminal/aborted submission", "submission_id", submissionID)
		return
	}
	g.BroadcastState(submissionID, "processing")
}

func (g *Grader) OnGradingBegin(jc *JudgeClient, packet map[string]any) {
	submissionID, ok := packetInt(packet, "submission-id")
	if !ok {
		return
	}
	if jc != nil {
		jc.resetBatch()
	}
	g.beginRun(submissionID, jc)

	ctx, cancel := g.ctx()
	defer cancel()

	pretested, _ := packet["pretested"].(bool)
	affected, err := g.repo.UpdateSubmissionGradingBegin(ctx, repositories.UpdateSubmissionGradingBeginParams{
		ID:          int32(submissionID),
		IsPretested: ptrBool(pretested),
	})
	if err != nil {
		g.markRunIncomplete(submissionID, jc, err)
		g.logger.Error("Failed to begin grading", "submission_id", submissionID, "error", err)
		return
	}
	if affected == 0 {
		g.ClearRun(submissionID)
		g.clearRetries(submissionID)
		if jc != nil {
			jc.Abort()
			jc.ackSubmission(submissionID)
		}
		g.logger.Info("Ignoring grading-begin for terminal/aborted submission", "submission_id", submissionID)
		return
	}
	// A rejudge reuses the submission row, so stale cases must go.
	if err := g.repo.DeleteSubmissionTestCases(ctx, int32(submissionID)); err != nil {
		g.markRunIncomplete(submissionID, jc, err)
		g.logger.Error("Failed to clear old test cases", "submission_id", submissionID, "error", err)
		return
	}

	g.logger.Info("Grading began", "judge", judgeName(jc), "submission_id", submissionID)
	g.BroadcastState(submissionID, "grading-begin")
}

func (g *Grader) OnTestCase(jc *JudgeClient, packet map[string]any) {
	submissionID, ok := packetInt(packet, "submission-id")
	if !ok {
		return
	}
	cases, ok := packet["cases"].([]any)
	if !ok {
		g.markRunIncomplete(submissionID, jc, errors.New("malformed test-case packet: cases not a slice"))
		g.logger.Error("Malformed test-case packet: cases not a slice", "submission_id", submissionID)
		return
	}

	ctx, cancel := g.ctx()
	defer cancel()

	batch := 0
	if jc != nil {
		batch = jc.currentBatch()
	}
	maxPosition := 0

	for _, raw := range cases {
		result, ok := raw.(map[string]any)
		if !ok {
			g.markRunIncomplete(submissionID, jc, errors.New("malformed test-case entry"))
			g.logger.Error("Malformed test-case entry", "submission_id", submissionID)
			continue
		}
		position, _ := packetInt(result, "position")
		if position > maxPosition {
			maxPosition = position
		}

		points := packetFloat(result, "points")
		total := packetFloat(result, "total-points")
		status, _ := packetInt(result, "status")

		params := repositories.CreateSubmissionTestCaseParams{
			SubmissionID:     int32(submissionID),
			Case:             int32(position),
			Status:           StatusFromFlags(status, points, total),
			Time:             ptrFloat64(packetFloat(result, "time")),
			Memory:           ptrFloat64(packetFloat(result, "memory")),
			Points:           ptrFloat64(points),
			Total:            ptrFloat64(total),
			Feedback:         ptrString(truncate(packetString(result, "feedback"), feedbackMaxLen)),
			ExtendedFeedback: ptrString(packetString(result, "extended-feedback")),
			Output:           ptrString(packetString(result, "output")),
		}
		if batch != 0 {
			params.Batch = ptrInt32(int32(batch))
		}

		if err := g.repo.CreateSubmissionTestCase(ctx, params); err != nil {
			g.markRunIncomplete(submissionID, jc, err)
			g.logger.Error("Failed to insert test case",
				"submission_id", submissionID, "case", position, "error", err)
		}
	}

	if maxPosition > 0 {
		if err := g.repo.UpdateSubmissionCurrentTestcase(ctx, repositories.UpdateSubmissionCurrentTestcaseParams{
			ID:              int32(submissionID),
			CurrentTestcase: ptrInt32(int32(maxPosition + 1)),
		}); err != nil {
			g.logger.Error("Failed to update current testcase", "submission_id", submissionID, "error", err)
		}
	}

	if g.allowBroadcast(submissionID) {
		g.BroadcastState(submissionID, "test-case")
	}
}

// allowBroadcast implements the per-submission rate limit.
func (g *Grader) allowBroadcast(submissionID int) bool {
	g.rateMu.Lock()
	defer g.rateMu.Unlock()

	now := time.Now()
	counter, ok := g.rates[submissionID]
	if !ok || now.Sub(counter.reset) > updateRateWindow {
		g.rates[submissionID] = &rateCounter{count: 1, reset: now}
		return true
	}
	counter.count++
	return counter.count <= updateRateLimit
}

func (g *Grader) clearRate(submissionID int) {
	g.rateMu.Lock()
	delete(g.rates, submissionID)
	g.rateMu.Unlock()
}

// ClearRate releases per-submission broadcast throttle state (safe on disconnect).
func (g *Grader) ClearRate(submissionID int) {
	g.clearRate(submissionID)
}

// gradingSummary is the aggregate computed from all test cases.
type gradingSummary struct {
	Time       float64
	TotalTime  float64
	Memory     float64
	CasePoints float64
	CaseTotal  float64
	Result     string
}

// summarize aggregates test cases using shared pkg/scoring semantics so live
// grading and bulk rescoring always produce identical scores.
func summarize(cases []repositories.SubmissionTestCase) gradingSummary {
	inputs := make([]scoring.CaseResult, len(cases))
	worst := 0
	for i, c := range cases {
		inputs[i] = scoring.CaseResult{
			Points: derefFloat64(c.Points),
			Total:  derefFloat64(c.Total),
			Batch:  derefInt32(c.Batch),
			Time:   derefFloat64(c.Time),
			Memory: derefFloat64(c.Memory),
			Status: c.Status,
		}
		if idx := severityIndex(c.Status); idx > worst {
			worst = idx
		}
	}
	cs := scoring.SummarizeCases(inputs)
	return gradingSummary{
		Time:       cs.Time,
		TotalTime:  cs.TotalTime,
		Memory:     cs.Memory,
		CasePoints: cs.CasePoints,
		CaseTotal:  cs.CaseTotal,
		Result:     StatusCodes[worst],
	}
}

func (g *Grader) OnGradingEnd(jc *JudgeClient, packet map[string]any) {
	submissionID, ok := packetInt(packet, "submission-id")
	if !ok {
		return
	}
	defer g.clearRate(submissionID)
	g.freeJudge(jc, submissionID)
	if jc != nil {
		jc.resetBatch()
	}

	incomplete, lastErr := g.finishRun(submissionID, jc)

	ctx, cancel := g.ctx()
	defer cancel()

	info, err := g.repo.GetSubmissionGradingInfo(ctx, int32(submissionID))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			g.clearRetries(submissionID)
			g.logger.Warn("Grading ended for unknown submission", "submission_id", submissionID)
			jc.nackSubmission(submissionID, false)
		} else {
			g.logger.Error("Failed to load submission info", "submission_id", submissionID, "error", err)
			jc.nackSubmission(submissionID, true)
		}
		return
	}

	if incomplete {
		if status, stErr := g.repo.GetSubmissionStatus(ctx, int32(submissionID)); stErr == nil && isTerminalOrAbortedStatus(status) {
			g.clearRetries(submissionID)
			jc.ackSubmission(submissionID)
			g.logger.Info("Ignoring incomplete grading-end for terminal/aborted submission", "submission_id", submissionID, "status", status)
			return
		}

		if delErr := g.repo.DeleteSubmissionTestCases(ctx, int32(submissionID)); delErr != nil {
			g.logger.Error("Failed to clean up partial test cases after incomplete run",
				"submission_id", submissionID, "error", delErr)
		}

		if g.nextIncompleteRetry(submissionID) {
			if resetErr := g.repo.ResetSubmissionForIncompleteRun(ctx, int32(submissionID)); resetErr != nil {
				g.logger.Error("Failed to reset submission for incomplete run retry",
					"submission_id", submissionID, "error", resetErr)
			}
			g.logger.Warn("Incomplete grading run; requeuing submission",
				"judge", judgeName(jc), "submission_id", submissionID, "cause", lastErr)
			jc.nackSubmission(submissionID, true)
			g.BroadcastState(submissionID, "processing")
			return
		}

		errMsg := "incomplete grading run: testcase persistence failed"
		if lastErr != "" {
			errMsg = truncate(errMsg+": "+lastErr, 255)
		}
		g.logger.Error("Incomplete grading run exhausted retries; marking IE",
			"judge", judgeName(jc), "submission_id", submissionID, "error", lastErr)
		if ieErr := g.repo.UpdateSubmissionInternalError(ctx, repositories.UpdateSubmissionInternalErrorParams{
			ID:    int32(submissionID),
			Error: ptrString(errMsg),
		}); ieErr != nil {
			g.logger.Error("Failed to persist incomplete-run IE", "submission_id", submissionID, "error", ieErr)
			jc.nackSubmission(submissionID, true)
			return
		}
		jc.ackSubmission(submissionID)
		g.BroadcastState(submissionID, "internal-error")
		g.triggerTerminalHook(ctx, submissionID)
		return
	}

	g.clearRetries(submissionID)

	cases, err := g.repo.GetSubmissionTestCases(ctx, int32(submissionID))
	if err != nil {
		g.logger.Error("Failed to load test cases", "submission_id", submissionID, "error", err)
		jc.nackSubmission(submissionID, true)
		return
	}
	summary := summarize(cases)

	// Scale case points onto the problem's point value; a non-partial problem
	// awards all or nothing.
	subPoints := scoring.ScaleProblemPoints(summary.CasePoints, summary.CaseTotal, info.ProblemPoints, derefBool(info.ProblemPartial))

	affected, err := g.repo.UpdateSubmissionResult(ctx, repositories.UpdateSubmissionResultParams{
		ID:         int32(submissionID),
		Time:       ptrFloat64(summary.Time),
		Memory:     ptrFloat64(summary.Memory),
		Points:     ptrFloat64(subPoints),
		CasePoints: ptrFloat64(summary.CasePoints),
		CaseTotal:  ptrFloat64(summary.CaseTotal),
		Result:     ptrString(summary.Result),
	})
	if err != nil {
		g.logger.Error("Failed to persist grading result", "submission_id", submissionID, "error", err)
		jc.nackSubmission(submissionID, true)
		return
	}
	if affected == 0 {
		jc.ackSubmission(submissionID)
		g.logger.Info("Ignoring grading result for terminal/aborted submission", "submission_id", submissionID)
		return
	}

	jc.ackSubmission(submissionID)

	g.logger.Info("Grading ended", "judge", judgeName(jc), "submission_id", submissionID,
		"result", summary.Result, "points", subPoints, "time", summary.Time, "memory", summary.Memory)

	g.BroadcastState(submissionID, "grading-end")

	if g.onGraded != nil {
		info.CasePoints = ptrFloat64(summary.CasePoints)
		info.CaseTotal = ptrFloat64(summary.CaseTotal)
		go g.onGraded(submissionID, info, summary.TotalTime)
	}
}

func (g *Grader) OnCompileError(jc *JudgeClient, packet map[string]any) {
	submissionID, ok := packetInt(packet, "submission-id")
	if !ok {
		return
	}
	g.ClearRun(submissionID)
	g.clearRetries(submissionID)
	g.freeJudge(jc, submissionID)

	ctx, cancel := g.ctx()
	defer cancel()

	if err := g.repo.UpdateSubmissionCompileError(ctx, repositories.UpdateSubmissionCompileErrorParams{
		ID:    int32(submissionID),
		Error: ptrString(packetString(packet, "log")),
	}); err != nil {
		g.logger.Error("Failed to persist compile error", "submission_id", submissionID, "error", err)
		jc.nackSubmission(submissionID, true)
	} else {
		jc.ackSubmission(submissionID)
	}

	g.logger.Info("Submission failed to compile", "judge", judgeName(jc), "submission_id", submissionID)
	g.clearRate(submissionID)
	g.BroadcastState(submissionID, "compile-error")
	g.triggerTerminalHook(ctx, submissionID)
}

func (g *Grader) OnCompileMessage(jc *JudgeClient, packet map[string]any) {
	submissionID, ok := packetInt(packet, "submission-id")
	if !ok {
		return
	}
	ctx, cancel := g.ctx()
	defer cancel()

	if err := g.repo.UpdateSubmissionCompileMessage(ctx, repositories.UpdateSubmissionCompileMessageParams{
		ID:    int32(submissionID),
		Error: ptrString(packetString(packet, "log")),
	}); err != nil {
		g.logger.Error("Failed to persist compile message", "submission_id", submissionID, "error", err)
	}
	g.BroadcastState(submissionID, "compile-message")
}

func (g *Grader) OnInternalError(jc *JudgeClient, packet map[string]any) {
	submissionID, ok := packetInt(packet, "submission-id")
	if !ok {
		return
	}
	g.ClearRun(submissionID)
	g.clearRetries(submissionID)
	g.freeJudge(jc, submissionID)

	ctx, cancel := g.ctx()
	defer cancel()

	message := packetString(packet, "message")
	if err := g.repo.UpdateSubmissionInternalError(ctx, repositories.UpdateSubmissionInternalErrorParams{
		ID:    int32(submissionID),
		Error: ptrString(message),
	}); err != nil {
		g.logger.Error("Failed to persist internal error", "submission_id", submissionID, "error", err)
		jc.nackSubmission(submissionID, true)
	} else {
		jc.ackSubmission(submissionID)
	}

	g.logger.Error("Judge reported internal error", "judge", judgeName(jc),
		"submission_id", submissionID, "message", message)
	g.clearRate(submissionID)
	g.BroadcastState(submissionID, "internal-error")
	g.triggerTerminalHook(ctx, submissionID)
}

func (g *Grader) OnSubmissionTerminated(jc *JudgeClient, packet map[string]any) {
	submissionID, ok := packetInt(packet, "submission-id")
	if !ok {
		return
	}
	g.ClearRun(submissionID)
	g.clearRetries(submissionID)
	g.freeJudge(jc, submissionID)

	ctx, cancel := g.ctx()
	defer cancel()

	if err := g.repo.UpdateSubmissionAborted(ctx, int32(submissionID)); err != nil {
		g.logger.Error("Failed to persist abort", "submission_id", submissionID, "error", err)
		jc.nackSubmission(submissionID, true)
	} else {
		jc.ackSubmission(submissionID)
	}

	g.logger.Info("Submission terminated", "judge", judgeName(jc), "submission_id", submissionID)
	g.clearRate(submissionID)
	g.BroadcastState(submissionID, "terminated")
	g.triggerTerminalHook(ctx, submissionID)
}

func (g *Grader) triggerTerminalHook(ctx context.Context, submissionID int) {
	if g.onGraded == nil {
		return
	}
	info, err := g.repo.GetSubmissionGradingInfo(ctx, int32(submissionID))
	if err != nil {
		return
	}
	zero := 0.0
	info.CasePoints = &zero
	info.CaseTotal = &zero
	go g.onGraded(submissionID, info, 0)
}

// freeJudge releases the judge back to the pool so it can take the next task.
func (g *Grader) freeJudge(jc *JudgeClient, submissionID int) {
	if jc != nil && jc.list != nil {
		jc.list.OnJudgeFree(jc, submissionID)
	}
}

func round3(v float64) float64 { return math.Round(v*1000) / 1000 }

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen]
}

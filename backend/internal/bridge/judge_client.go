package bridge

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/sqlc-dev/pqtype"

	"vnoj-refresh/internal/repositories"
)

// Timeouts, matching the Django bridge.
const (
	handshakeTimeout  = 15 * time.Second
	activeTimeout     = 60 * time.Second
	noResponseTimeout = 20 * time.Second
	pingInterval      = 10 * time.Second
	pingWindow        = 6 // moving-average sample count
)

// ErrSubmissionDataFetch indicates a DB/metadata failure before any judge contact.
var ErrSubmissionDataFetch = errors.New("fetch submission data")

// ErrSubmissionAborted indicates a submission is already aborted or terminal in DB.
var ErrSubmissionAborted = errors.New("submission aborted or already terminal")

// TaskAcker lets the client acknowledge the queue message that produced a
// submission, only once the judge confirms it started work.
type TaskAcker interface {
	AckSubmission(submissionID int)
	NackSubmission(submissionID int, requeue bool)
}

type JudgeClient struct {
	conn   *PacketConn
	logger *slog.Logger
	repo   *repositories.Queries
	list   *JudgeList
	grader *Grader
	acker  TaskAcker

	mu            sync.RWMutex
	name          string
	judgeID       int32
	tier          int
	isDisabled    bool
	load          float64
	latency       float64
	timeDelta     float64
	working       int // submission ID currently being graded, 0 = idle
	problems      map[string]struct{}
	executors     map[string][]any
	executorFlags map[string]string

	batchID int
	inBatch bool

	pingSamples  []float64
	deltaSamples []float64

	noResponseTimer *time.Timer
	stopPing        chan struct{}
	pingOnce        sync.Once
	closeOnce       sync.Once

	// submitHook replaces the real dispatch path in tests.
	submitHook func(submissionID int, problemCode, language, source string) error
}

func NewJudgeClient(conn net.Conn, logger *slog.Logger, repo *repositories.Queries, list *JudgeList, grader *Grader, acker TaskAcker) *JudgeClient {
	return &JudgeClient{
		conn:          NewPacketConn(conn),
		logger:        logger,
		repo:          repo,
		list:          list,
		grader:        grader,
		acker:         acker,
		load:          1e100, // unknown load sorts last until the first ping response
		problems:      make(map[string]struct{}),
		executors:     make(map[string][]any),
		executorFlags: make(map[string]string),
		stopPing:      make(chan struct{}),
	}
}

// --- accessors used by JudgeList (all lock-protected) ---

func (jc *JudgeClient) Name() string {
	jc.mu.RLock()
	defer jc.mu.RUnlock()
	return jc.name
}

func (jc *JudgeClient) Tier() int {
	jc.mu.RLock()
	defer jc.mu.RUnlock()
	return jc.tier
}

// ExecutorFlagsSnapshot returns a copy of reported compiler/runtime flags per language.
func (jc *JudgeClient) ExecutorFlagsSnapshot() map[string]string {
	jc.mu.RLock()
	defer jc.mu.RUnlock()
	out := make(map[string]string, len(jc.executorFlags))
	for k, v := range jc.executorFlags {
		out[k] = v
	}
	return out
}

// ExecutorsSnapshot returns a copy of reported runtime versions formatted for display.
func (jc *JudgeClient) ExecutorsSnapshot() map[string]string {
	jc.mu.RLock()
	defer jc.mu.RUnlock()
	out := make(map[string]string, len(jc.executors))
	for lang, entries := range jc.executors {
		if len(entries) == 0 {
			out[lang] = "ok"
			continue
		}
		name, ver := parseRuntimeVersion(entries[0])
		if name != "" && ver != "" {
			out[lang] = name + " " + ver
		} else if ver != "" {
			out[lang] = ver
		} else if name != "" {
			out[lang] = name
		} else {
			out[lang] = "ok"
		}
	}
	return out
}

func (jc *JudgeClient) Load() float64 {
	jc.mu.RLock()
	defer jc.mu.RUnlock()
	return jc.load
}

func (jc *JudgeClient) IsDisabled() bool {
	jc.mu.RLock()
	defer jc.mu.RUnlock()
	return jc.isDisabled
}

func (jc *JudgeClient) setDisabled(v bool) {
	jc.mu.Lock()
	jc.isDisabled = v
	jc.mu.Unlock()
}

func (jc *JudgeClient) Working() bool {
	jc.mu.RLock()
	defer jc.mu.RUnlock()
	return jc.working != 0
}

func (jc *JudgeClient) CurrentSubmission() int {
	jc.mu.RLock()
	defer jc.mu.RUnlock()
	return jc.working
}

func (jc *JudgeClient) setWorking(submissionID int) {
	jc.mu.Lock()
	jc.working = submissionID
	jc.mu.Unlock()
}

// CanJudge reports whether this judge supports the problem and language. A
// pinned judge_id bypasses the is_disabled check, matching DMOJ semantics.
func (jc *JudgeClient) CanJudge(problem, executor, judgeID string) bool {
	jc.mu.RLock()
	defer jc.mu.RUnlock()

	if _, ok := jc.problems[problem]; !ok {
		return false
	}
	if _, ok := jc.executors[executor]; !ok {
		return false
	}
	if judgeID != "" {
		return jc.name == judgeID
	}
	return !jc.isDisabled
}

// --- lifecycle ---

func (jc *JudgeClient) Handle() {
	defer jc.onDisconnect()

	jc.logger.Info("Judge connected", "address", jc.conn.RemoteAddr().String())
	_ = jc.conn.SetReadDeadline(time.Now().Add(handshakeTimeout))

	for {
		packet, err := jc.conn.Receive()
		if err != nil {
			if !errors.Is(err, net.ErrClosed) {
				jc.logger.Info("Judge connection closed", "judge", jc.Name(), "error", err)
			}
			return
		}
		// The read deadline doubles as a liveness check; ping responses keep it fresh.
		if jc.Name() != "" {
			_ = jc.conn.SetReadDeadline(time.Now().Add(activeTimeout))
		}
		jc.handlePacket(packet)
	}
}

func (jc *JudgeClient) onDisconnect() {
	jc.closeOnce.Do(func() { close(jc.stopPing) })
	jc.cancelNoResponseTimer()
	_ = jc.conn.Close()

	working := jc.CurrentSubmission()
	name := jc.Name()

	jc.list.Remove(jc)

	if working != 0 {
		jc.logger.Error("Judge disconnected while grading", "judge", name, "submission_id", working)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := jc.repo.MarkSubmissionInternalErrorOnDisconnect(ctx, int32(working)); err != nil {
			jc.logger.Error("Failed to mark submission as IE", "submission_id", working, "error", err)
		}
		cancel()
		if jc.grader != nil {
			jc.grader.ClearRate(working)
			jc.grader.ClearRun(working)
			jc.grader.BroadcastState(working, "internal-error")
		}
		// The queue message is still pending until grading commits, so requeue it.
		jc.nackSubmission(working, true)
	}

	if name != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		jc.mu.RLock()
		id := jc.judgeID
		jc.mu.RUnlock()
		if err := jc.repo.SetJudgeOffline(ctx, id); err != nil {
			jc.logger.Error("Failed to mark judge offline", "judge", name, "error", err)
		}
		if err := jc.repo.DeleteRuntimeVersionsByJudge(ctx, id); err != nil {
			jc.logger.Error("Failed to delete runtime versions", "judge", name, "error", err)
		}
	}

	jc.logger.Info("Judge disconnected", "judge", name, "address", jc.conn.RemoteAddr().String())
}

// ForceDisconnect drops the socket immediately.
func (jc *JudgeClient) ForceDisconnect() { _ = jc.conn.Close() }

// RequestDisconnect asks the judge to finish and disconnect gracefully.
func (jc *JudgeClient) RequestDisconnect() {
	if err := jc.send(map[string]any{"name": PacketDisconnect}); err != nil {
		jc.ForceDisconnect()
	}
}

func (jc *JudgeClient) send(packet map[string]any) error {
	return jc.conn.Send(packet)
}

// --- packet dispatch ---

func (jc *JudgeClient) handlePacket(packet map[string]any) {
	name, ok := packet["name"].(string)
	if !ok {
		jc.logger.Error("Malformed packet: missing name", "judge", jc.Name())
		return
	}

	// Everything except the handshake requires an authenticated judge.
	if jc.Name() == "" && name != PacketHandshake {
		jc.logger.Warn("Packet before handshake, disconnecting", "name", name)
		jc.ForceDisconnect()
		return
	}

	switch name {
	case PacketHandshake:
		jc.onHandshake(packet)
	case PacketPingResponse:
		jc.onPingResponse(packet)
	case PacketSupportedProblems:
		jc.onSupportedProblems(packet)
	case PacketExecutors:
		jc.onExecutors(packet)
	case PacketSubmissionAcknowledged:
		jc.onSubmissionAcknowledged(packet)
	case PacketGradingBegin:
		jc.grader.OnGradingBegin(jc, packet)
	case PacketGradingEnd:
		jc.grader.OnGradingEnd(jc, packet)
	case PacketCompileError:
		jc.grader.OnCompileError(jc, packet)
	case PacketCompileMessage:
		jc.grader.OnCompileMessage(jc, packet)
	case PacketBatchBegin:
		jc.onBatchBegin(packet)
	case PacketBatchEnd:
		jc.onBatchEnd(packet)
	case PacketTestCaseStatus:
		jc.grader.OnTestCase(jc, packet)
	case PacketInternalError:
		jc.grader.OnInternalError(jc, packet)
	case PacketSubmissionTerminated:
		jc.grader.OnSubmissionTerminated(jc, packet)
	default:
		jc.logger.Warn("Unknown packet", "name", name, "judge", jc.Name())
	}
}

// --- handshake & auth ---

func (jc *JudgeClient) onHandshake(packet map[string]any) {
	id := packetString(packet, "id")
	key := packetString(packet, "key")
	if id == "" || key == "" {
		jc.logger.Warn("Malformed handshake", "address", jc.conn.RemoteAddr().String())
		jc.ForceDisconnect()
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	judge, err := jc.repo.GetJudgeByName(ctx, id)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			jc.logger.Error("Judge lookup failed", "judge", id, "error", err)
		} else {
			jc.logger.Warn("Handshake for unknown judge", "judge", id)
		}
		jc.ForceDisconnect()
		return
	}
	// Constant-time compare so a wrong key leaks nothing through timing.
	if !hmac.Equal([]byte(judge.AuthKey), []byte(key)) {
		jc.logger.Warn("Judge authentication failure", "judge", id, "address", jc.conn.RemoteAddr().String())
		jc.ForceDisconnect()
		return
	}
	if derefBool(judge.IsBlocked) {
		jc.logger.Warn("Blocked judge attempted to connect", "judge", id)
		jc.ForceDisconnect()
		return
	}

	problems := parseProblemList(packet["problems"])
	executors := parseExecutors(packet["executors"])
	execFlags := parseExecutorFlags(packet["executor-flags"])

	jc.mu.Lock()
	jc.name = id
	jc.judgeID = judge.ID
	jc.tier = int(derefInt32(judge.Tier))
	jc.isDisabled = derefBool(judge.IsDisabled)
	jc.problems = problems
	jc.executors = executors
	jc.executorFlags = execFlags
	jc.mu.Unlock()

	if err := jc.send(map[string]any{"name": PacketHandshakeSuccess}); err != nil {
		jc.logger.Error("Failed to send handshake-success", "judge", id, "error", err)
		jc.ForceDisconnect()
		return
	}
	_ = jc.conn.SetReadDeadline(time.Now().Add(activeTimeout))

	jc.logger.Info("Judge authenticated", "judge", id, "address", jc.conn.RemoteAddr().String(),
		"problems", len(problems), "executors", len(executors))

	jc.persistConnected(judge.ID)
	jc.list.Register(jc)
	jc.pingOnce.Do(func() { go jc.pingLoop() })
}

// persistConnected records the judge as online and syncs its problem/runtime lists.
func (jc *JudgeClient) persistConnected(judgeID int32) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	host, _, err := net.SplitHostPort(jc.conn.RemoteAddr().String())
	if err != nil {
		host = jc.conn.RemoteAddr().String()
	}

	if err := jc.repo.UpdateJudgeOnline(ctx, repositories.UpdateJudgeOnlineParams{
		ID:        judgeID,
		Online:    ptrBool(true),
		StartTime: ptrTime(time.Now()),
		LastIp:    inetFromHost(host),
	}); err != nil {
		jc.logger.Error("Failed to mark judge online", "error", err)
	}

	jc.syncProblems(ctx, judgeID)
	jc.syncRuntimes(ctx, judgeID)
}

func (jc *JudgeClient) syncProblems(ctx context.Context, judgeID int32) {
	jc.mu.RLock()
	codes := make([]string, 0, len(jc.problems))
	for code := range jc.problems {
		codes = append(codes, code)
	}
	jc.mu.RUnlock()

	if err := jc.repo.ClearJudgeProblems(ctx, judgeID); err != nil {
		jc.logger.Error("Failed to clear judge problems", "error", err)
		return
	}
	if len(codes) == 0 {
		return
	}
	rows, err := jc.repo.GetProblemIDsByCodes(ctx, codes)
	if err != nil {
		jc.logger.Error("Failed to resolve problem codes", "error", err)
		return
	}
	for _, row := range rows {
		if err := jc.repo.AddJudgeProblem(ctx, repositories.AddJudgeProblemParams{
			JudgeID: judgeID, ProblemID: row.ID,
		}); err != nil {
			jc.logger.Error("Failed to link judge problem", "problem_id", row.ID, "error", err)
		}
	}
}

func (jc *JudgeClient) syncRuntimes(ctx context.Context, judgeID int32) {
	jc.mu.RLock()
	executors := make(map[string][]any, len(jc.executors))
	keys := make([]string, 0, len(jc.executors))
	for key, versions := range jc.executors {
		executors[key] = versions
		keys = append(keys, key)
	}
	jc.mu.RUnlock()

	if err := jc.repo.ClearJudgeRuntimes(ctx, judgeID); err != nil {
		jc.logger.Error("Failed to clear judge runtimes", "error", err)
		return
	}
	if err := jc.repo.DeleteRuntimeVersionsByJudge(ctx, judgeID); err != nil {
		jc.logger.Error("Failed to clear runtime versions", "error", err)
		return
	}
	if len(keys) == 0 {
		return
	}

	langs, err := jc.repo.GetLanguageIDsByKeys(ctx, keys)
	if err != nil {
		jc.logger.Error("Failed to resolve language keys", "error", err)
		return
	}
	for _, lang := range langs {
		if err := jc.repo.AddJudgeRuntime(ctx, repositories.AddJudgeRuntimeParams{
			JudgeID: judgeID, LanguageID: lang.ID,
		}); err != nil {
			jc.logger.Error("Failed to link judge runtime", "language_id", lang.ID, "error", err)
			continue
		}
		for idx, entry := range executors[lang.Key] {
			name, version := parseRuntimeVersion(entry)
			if name == "" {
				continue
			}
			if err := jc.repo.CreateRuntimeVersion(ctx, repositories.CreateRuntimeVersionParams{
				LanguageID: lang.ID,
				JudgeID:    judgeID,
				Name:       ptrString(name),
				Version:    ptrString(version),
				Priority:   ptrInt32(int32(idx)),
			}); err != nil {
				jc.logger.Error("Failed to create runtime version", "language", lang.Key, "error", err)
			}
		}
	}
}

// --- submission dispatch ---

// Submit sends a submission to this judge and arms the no-response timer.
func (jc *JudgeClient) Submit(submissionID int, problemCode, language, source string) error {
	// submitHook is a test seam; nil in production.
	if jc.submitHook != nil {
		jc.setWorking(submissionID)
		return jc.submitHook(submissionID, problemCode, language, source)
	}

	data, err := jc.grader.SubmissionRequestData(submissionID, problemCode, language, source)
	if err != nil {
		if errors.Is(err, ErrSubmissionAborted) {
			return err
		}
		return fmt.Errorf("%w: %v", ErrSubmissionDataFetch, err)
	}

	jc.setWorking(submissionID)
	jc.armNoResponseTimer(submissionID)

	if err := jc.send(data); err != nil {
		jc.cancelNoResponseTimer()
		jc.setWorking(0)
		return err
	}
	return nil
}

func (jc *JudgeClient) armNoResponseTimer(submissionID int) {
	jc.mu.Lock()
	defer jc.mu.Unlock()
	if jc.noResponseTimer != nil {
		jc.noResponseTimer.Stop()
	}
	jc.noResponseTimer = time.AfterFunc(noResponseTimeout, func() {
		jc.logger.Error("Judge failed to acknowledge submission",
			"judge", jc.Name(), "submission_id", submissionID)
		jc.ForceDisconnect()
	})
}

func (jc *JudgeClient) cancelNoResponseTimer() {
	jc.mu.Lock()
	defer jc.mu.Unlock()
	if jc.noResponseTimer != nil {
		jc.noResponseTimer.Stop()
		jc.noResponseTimer = nil
	}
}

// Abort asks the judge to terminate the submission it is grading.
func (jc *JudgeClient) Abort() {
	if err := jc.send(map[string]any{"name": PacketTerminateSubmission}); err != nil {
		jc.logger.Error("Failed to send terminate-submission", "judge", jc.Name(), "error", err)
	}
}

func (jc *JudgeClient) onSubmissionAcknowledged(packet map[string]any) {
	got, _ := packetInt(packet, "submission-id")
	expected := jc.CurrentSubmission()

	if got != expected {
		jc.logger.Error("Wrong submission acknowledgement",
			"judge", jc.Name(), "got", got, "expected", expected)
		// Both submissions are now in an unknown state on this judge.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if expected != 0 {
			_ = jc.repo.MarkSubmissionInternalErrorOnDisconnect(ctx, int32(expected))
		}
		if got != 0 {
			_ = jc.repo.MarkSubmissionInternalErrorOnDisconnect(ctx, int32(got))
		}
		cancel()
		jc.ForceDisconnect()
		return
	}

	jc.cancelNoResponseTimer()
	jc.logger.Info("Submission acknowledged", "judge", jc.Name(), "submission_id", got)

	// Keep the delivery pending until a terminal packet persists to PostgreSQL.
	jc.grader.OnSubmissionProcessing(jc, got)
}

func (jc *JudgeClient) ackSubmission(submissionID int) {
	if jc != nil && jc.acker != nil {
		jc.acker.AckSubmission(submissionID)
	}
}

func (jc *JudgeClient) nackSubmission(submissionID int, requeue bool) {
	if jc != nil && jc.acker != nil {
		jc.acker.NackSubmission(submissionID, requeue)
	}
}

// --- batch tracking ---

func (jc *JudgeClient) onBatchBegin(packet map[string]any) {
	submissionID, _ := packetInt(packet, "submission-id")

	jc.mu.Lock()
	first := jc.batchID == 0
	jc.inBatch = true
	jc.batchID++
	batchID := jc.batchID
	jc.mu.Unlock()

	if first {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := jc.repo.SetSubmissionBatch(ctx, int32(submissionID)); err != nil {
			jc.logger.Error("Failed to flag submission as batched", "submission_id", submissionID, "error", err)
		}
		cancel()
	}
	jc.logger.Debug("Batch began", "judge", jc.Name(), "submission_id", submissionID, "batch", batchID)
}

func (jc *JudgeClient) onBatchEnd(packet map[string]any) {
	jc.mu.Lock()
	jc.inBatch = false
	jc.mu.Unlock()
	jc.logger.Debug("Batch ended", "judge", jc.Name(), "submission_id", packetString(packet, "submission-id"))
}

// currentBatch returns the batch number to tag test cases with, or 0 if the
// judge is not inside a batch.
func (jc *JudgeClient) currentBatch() int {
	jc.mu.RLock()
	defer jc.mu.RUnlock()
	if !jc.inBatch {
		return 0
	}
	return jc.batchID
}

func (jc *JudgeClient) resetBatch() {
	jc.mu.Lock()
	jc.batchID = 0
	jc.inBatch = false
	jc.mu.Unlock()
}

// --- ping & runtime updates ---

func (jc *JudgeClient) pingLoop() {
	ticker := time.NewTicker(pingInterval)
	defer ticker.Stop()

	for {
		if err := jc.send(map[string]any{"name": PacketPing, "when": float64(time.Now().UnixNano()) / 1e9}); err != nil {
			jc.logger.Error("Ping failed", "judge", jc.Name(), "error", err)
			jc.ForceDisconnect()
			return
		}
		select {
		case <-jc.stopPing:
			return
		case <-ticker.C:
		}
	}
}

func (jc *JudgeClient) onPingResponse(packet map[string]any) {
	end := float64(time.Now().UnixNano()) / 1e9
	when := packetFloat(packet, "when")
	judgeTime := packetFloat(packet, "time")

	jc.mu.Lock()
	jc.pingSamples = appendSample(jc.pingSamples, end-when, pingWindow)
	jc.deltaSamples = appendSample(jc.deltaSamples, (end+when)/2-judgeTime, pingWindow)
	jc.latency = average(jc.pingSamples)
	jc.timeDelta = average(jc.deltaSamples)
	jc.load = packetFloat(packet, "load")
	name, latency, load := jc.name, jc.latency, jc.load
	jc.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := jc.repo.UpdateJudgePingLoad(ctx, repositories.UpdateJudgePingLoadParams{
		Name: name,
		Ping: ptrFloat64(latency),
		Load: ptrFloat64(load),
	}); err != nil {
		jc.logger.Error("Failed to update judge ping/load", "judge", name, "error", err)
	}
}

func (jc *JudgeClient) onSupportedProblems(packet map[string]any) {
	problems := parseProblemList(packet["problems"])

	jc.mu.Lock()
	jc.problems = problems
	judgeID := jc.judgeID
	jc.mu.Unlock()

	jc.logger.Info("Judge updated supported problems", "judge", jc.Name(), "count", len(problems))

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	jc.syncProblems(ctx, judgeID)
	cancel()

	jc.list.OnProblemsUpdated(jc)
}

func (jc *JudgeClient) onExecutors(packet map[string]any) {
	executors := parseExecutors(packet["executors"])
	execFlags := parseExecutorFlags(packet["executor-flags"])

	jc.mu.Lock()
	jc.executors = executors
	if execFlags != nil {
		jc.executorFlags = execFlags
	}
	judgeID := jc.judgeID
	jc.mu.Unlock()

	jc.logger.Info("Judge updated executors", "judge", jc.Name(), "count", len(executors))

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	jc.syncRuntimes(ctx, judgeID)
	cancel()
}

// --- parsing helpers ---

// parseProblemList accepts DMOJ's [[code, mtime], ...] shape and a plain
// list of codes.
func parseProblemList(raw any) map[string]struct{} {
	out := make(map[string]struct{})
	items, ok := raw.([]any)
	if !ok {
		return out
	}
	for _, item := range items {
		switch v := item.(type) {
		case string:
			out[v] = struct{}{}
		case []any:
			if len(v) > 0 {
				if code, ok := v[0].(string); ok {
					out[code] = struct{}{}
				}
			}
		}
	}
	return out
}

// parseExecutorFlags maps language key -> compiler/runtime flag summary.
func parseExecutorFlags(raw any) map[string]string {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		switch tv := v.(type) {
		case string:
			out[k] = tv
		case []any:
			parts := make([]string, 0, len(tv))
			for _, item := range tv {
				if s, ok := item.(string); ok {
					parts = append(parts, s)
				}
			}
			out[k] = strings.Join(parts, " ")
		}
	}
	return out
}

// parseExecutors maps language key -> list of [name, version] pairs.
func parseExecutors(raw any) map[string][]any {
	out := make(map[string][]any)
	m, ok := raw.(map[string]any)
	if !ok {
		return out
	}
	for key, value := range m {
		if versions, ok := value.([]any); ok {
			out[key] = versions
		} else {
			out[key] = nil
		}
	}
	return out
}

// parseRuntimeVersion turns ["python", [3, 11, 2]] into ("python", "3.11.2").
func parseRuntimeVersion(entry any) (string, string) {
	pair, ok := entry.([]any)
	if !ok || len(pair) == 0 {
		return "", ""
	}
	name, _ := pair[0].(string)
	if len(pair) < 2 {
		return name, ""
	}
	parts, ok := pair[1].([]any)
	if !ok {
		return name, ""
	}
	segments := make([]string, 0, len(parts))
	for _, p := range parts {
		if n, ok := p.(float64); ok {
			segments = append(segments, fmt.Sprintf("%d", int(n)))
		}
	}
	return name, strings.Join(segments, ".")
}

// inetFromHost builds a pqtype.Inet host address (/32 or /128) for storage.
func inetFromHost(host string) pqtype.Inet {
	ip := net.ParseIP(host)
	if ip == nil {
		return pqtype.Inet{}
	}
	bits := 32
	if ip.To4() == nil {
		bits = 128
	} else {
		ip = ip.To4()
	}
	return pqtype.Inet{
		IPNet: net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)},
		Valid: true,
	}
}

func appendSample(samples []float64, value float64, maxLen int) []float64 {
	samples = append(samples, value)
	if len(samples) > maxLen {
		samples = samples[len(samples)-maxLen:]
	}
	return samples
}

func average(samples []float64) float64 {
	if len(samples) == 0 {
		return 0
	}
	var sum float64
	for _, s := range samples {
		sum += s
	}
	return sum / float64(len(samples))
}

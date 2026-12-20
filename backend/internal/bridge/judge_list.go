package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"sort"
	"sync"
	"time"

	"vnoj-refresh/internal/cache"
)

// Priority levels, lowest number dispatched first. RejudgePriority and above
// are held back when only one judge is free, so interactive submissions are
// not starved by a batch rejudge.
const (
	PriorityCount   = 4
	RejudgePriority = 2
)

// queuedTask is a submission waiting for a judge.
type queuedTask struct {
	SubmissionID int
	ProblemCode  string
	Language     string
	Source       string
	JudgeID      string   // pin to a specific judge, empty = any
	BannedJudges []string // judges that already failed this submission
	Priority     int
}

// JudgeList owns judge registration and submission dispatch. It is the single
// place that decides which judge grades what — judges never consume from the
// task queue themselves.
type JudgeList struct {
	mu sync.Mutex

	judges  map[*JudgeClient]struct{}
	queue   []*queuedTask        // ordered by priority, then insertion
	subMap  map[int]*JudgeClient // submission ID -> judge currently grading it
	queued  map[int]*queuedTask  // submission ID -> pending task
	minTier int
	hasTier bool

	logger *slog.Logger

	runtimeStore cache.Store
	runtimeTTL   time.Duration
}

// SetRuntimeStore enables publishing online judge executor snapshots to Redis
// with TTL heartbeats so multi-instance API nodes serve a unified Runtime Matrix.
func (jl *JudgeList) SetRuntimeStore(store cache.Store, ttl time.Duration) {
	if ttl <= 0 {
		ttl = 90 * time.Second
	}
	jl.mu.Lock()
	jl.runtimeStore = store
	jl.runtimeTTL = ttl
	jl.mu.Unlock()
}

func NewJudgeList(logger *slog.Logger) *JudgeList {
	return &JudgeList{
		judges: make(map[*JudgeClient]struct{}),
		subMap: make(map[int]*JudgeClient),
		queued: make(map[int]*queuedTask),
		logger: logger,
	}
}

// HasSubmission reports whether submissionID is currently queued or grading.
func (jl *JudgeList) HasSubmission(submissionID int) bool {
	jl.mu.Lock()
	defer jl.mu.Unlock()
	if _, ok := jl.subMap[submissionID]; ok {
		return true
	}
	_, ok := jl.queued[submissionID]
	return ok
}

// Judge dispatches a submission, queueing it if no judge is available.
// Returns false if the submission was queued rather than dispatched.
func (jl *JudgeList) Judge(task *queuedTask) bool {
	jl.mu.Lock()

	// Rejudges must be idempotent: a submission already in flight is ignored.
	if _, ok := jl.subMap[task.SubmissionID]; ok {
		jl.mu.Unlock()
		return true
	}
	if _, ok := jl.queued[task.SubmissionID]; ok {
		jl.mu.Unlock()
		return true
	}

	judge, ok := jl.reserveOrQueueLocked(task)
	jl.mu.Unlock()
	if !ok {
		return false
	}
	return jl.deliverTask(judge, task)
}

type dispatchAssignment struct {
	judge *JudgeClient
	task  *queuedTask
}

func (jl *JudgeList) reserveOrQueueLocked(task *queuedTask) (*JudgeClient, bool) {
	candidates := jl.candidatesLocked(task)

	available := make([]*JudgeClient, 0, len(candidates))
	for _, judge := range candidates {
		if !judge.Working() && !judge.IsDisabled() {
			available = append(available, judge)
		}
	}

	// Reserve the last free judge for normal-priority work.
	if len(candidates) > 1 && len(available) == 1 && task.Priority >= RejudgePriority {
		available = nil
	}

	if len(available) > 0 {
		judge := leastLoaded(available)
		jl.subMap[task.SubmissionID] = judge
		judge.setWorking(task.SubmissionID)
		return judge, true
	}

	jl.enqueueLocked(task)
	jl.logger.Info("Queued submission", "submission_id", task.SubmissionID,
		"priority", task.Priority, "queue_size", len(jl.queue))
	return nil, false
}

func (jl *JudgeList) deliverTask(judge *JudgeClient, task *queuedTask) bool {
	for {
		err := judge.Submit(task.SubmissionID, task.ProblemCode, task.Language, task.Source)
		if err == nil {
			jl.logger.Info("Dispatched submission", "submission_id", task.SubmissionID, "judge", judge.Name())
			return true
		}

		jl.logger.Error("Failed to dispatch submission",
			"submission_id", task.SubmissionID, "judge", judge.Name(), "error", err)

		jl.mu.Lock()
		delete(jl.subMap, task.SubmissionID)
		judge.setWorking(0)

		if errors.Is(err, ErrSubmissionAborted) {
			abortedID := task.SubmissionID
			nextTask, ok := jl.reserveFreeJudgeLocked(judge)
			jl.mu.Unlock()
			judge.ackSubmission(abortedID)
			if !ok {
				return false
			}
			task = nextTask
			continue
		}
		if errors.Is(err, ErrSubmissionDataFetch) {
			// Metadata/DB error happened before any judge write: preserve judge.
			jl.enqueueLocked(task)
			jl.mu.Unlock()
			return false
		}

		delete(jl.judges, judge)
		promoted := jl.updateMinTierLocked()
		task.BannedJudges = append(task.BannedJudges, judge.Name())
		nextJudge, ok := jl.reserveOrQueueLocked(task)
		jl.mu.Unlock()

		if len(promoted) > 0 {
			jl.deliverBatch(promoted)
		}
		if !ok {
			return false
		}
		judge = nextJudge
	}
}

func (jl *JudgeList) deliverBatch(assignments []dispatchAssignment) {
	for _, a := range assignments {
		jl.deliverTask(a.judge, a.task)
	}
}

// candidatesLocked returns judges in the current tier that can grade this task.
func (jl *JudgeList) candidatesLocked(task *queuedTask) []*JudgeClient {
	var out []*JudgeClient
	for judge := range jl.judges {
		if !jl.inCurrentTierLocked(judge) {
			continue
		}
		if contains(task.BannedJudges, judge.Name()) {
			continue
		}
		if judge.CanJudge(task.ProblemCode, task.Language, task.JudgeID) {
			out = append(out, judge)
		}
	}
	return out
}

// enqueueLocked inserts the task after all tasks of equal or higher priority,
// preserving FIFO order within a priority level.
func (jl *JudgeList) enqueueLocked(task *queuedTask) {
	pos := len(jl.queue)
	for i, t := range jl.queue {
		if t.Priority > task.Priority {
			pos = i
			break
		}
	}
	jl.queue = append(jl.queue, nil)
	copy(jl.queue[pos+1:], jl.queue[pos:])
	jl.queue[pos] = task
	jl.queued[task.SubmissionID] = task
}

// reserveFreeJudgeLocked assigns the highest-priority runnable task to a free judge.
func (jl *JudgeList) reserveFreeJudgeLocked(judge *JudgeClient) (*queuedTask, bool) {
	if !jl.inCurrentTierLocked(judge) || judge.Working() || judge.IsDisabled() {
		return nil, false
	}

	for i, task := range jl.queue {
		// Hold back rejudges when this is the last free judge in the tier.
		if task.Priority >= RejudgePriority && jl.shouldReserveJudgeLocked() {
			return nil, false
		}
		if contains(task.BannedJudges, judge.Name()) {
			continue
		}
		if !judge.CanJudge(task.ProblemCode, task.Language, task.JudgeID) {
			jl.logger.Warn("Judge cannot handle task", "submission_id", task.SubmissionID, "judge", judge.Name(), "problem", task.ProblemCode, "language", task.Language, "judgeID", task.JudgeID)
			continue
		}

		jl.queue = append(jl.queue[:i], jl.queue[i+1:]...)
		delete(jl.queued, task.SubmissionID)

		jl.subMap[task.SubmissionID] = judge
		judge.setWorking(task.SubmissionID)
		return task, true
	}
	return nil, false
}

// shouldReserveJudgeLocked is true when at most one judge in the tier is free
// and there is more than one judge, so we keep it for normal submissions.
func (jl *JudgeList) shouldReserveJudgeLocked() bool {
	tier := jl.currentTierJudgesLocked()
	if len(tier) <= 1 {
		return false
	}
	free := 0
	for _, judge := range tier {
		if !judge.Working() {
			free++
		}
	}
	return free <= 1
}

func (jl *JudgeList) currentTierJudgesLocked() []*JudgeClient {
	var out []*JudgeClient
	for judge := range jl.judges {
		if jl.inCurrentTierLocked(judge) {
			out = append(out, judge)
		}
	}
	return out
}

func (jl *JudgeList) inCurrentTierLocked(judge *JudgeClient) bool {
	return jl.hasTier && judge.Tier() == jl.minTier && !judge.IsDisabled()
}

// updateMinTierLocked recomputes the active tier. When the tier rises (because
// a low-tier judge left), the newly-active judges must be offered queued work.
func (jl *JudgeList) updateMinTierLocked() []dispatchAssignment {
	oldTier, hadTier := jl.minTier, jl.hasTier

	jl.hasTier = false
	for judge := range jl.judges {
		if judge.IsDisabled() {
			continue
		}
		if !jl.hasTier || judge.Tier() < jl.minTier {
			jl.minTier = judge.Tier()
			jl.hasTier = true
		}
	}

	if hadTier != jl.hasTier || oldTier != jl.minTier {
		jl.logger.Info("Minimum judge tier changed", "old", oldTier, "new", jl.minTier, "has_judges", jl.hasTier)
	}

	// Registration path: Register reserves work for the new judge itself.
	if !hadTier {
		return nil
	}
	var assignments []dispatchAssignment
	if jl.hasTier && jl.minTier > oldTier {
		for _, judge := range jl.currentTierJudgesLocked() {
			if !judge.Working() {
				if task, ok := jl.reserveFreeJudgeLocked(judge); ok {
					assignments = append(assignments, dispatchAssignment{judge: judge, task: task})
				}
			}
		}
	}
	return assignments
}

// Register adds an authenticated judge and immediately offers it queued work.
// Any existing judge with the same name is forcibly disconnected first.
func (jl *JudgeList) Register(judge *JudgeClient) {
	jl.mu.Lock()
	var stale []*JudgeClient
	for existing := range jl.judges {
		if existing != judge && existing.Name() == judge.Name() {
			stale = append(stale, existing)
		}
	}
	for _, existing := range stale {
		delete(jl.judges, existing)
	}
	jl.judges[judge] = struct{}{}
	promoted := jl.updateMinTierLocked()
	var assignments []dispatchAssignment
	assignments = append(assignments, promoted...)
	if task, ok := jl.reserveFreeJudgeLocked(judge); ok {
		assignments = append(assignments, dispatchAssignment{judge: judge, task: task})
	}
	jl.mu.Unlock()

	jl.deliverBatch(assignments)
	go jl.publishRuntimeForJudge(judge)

	// Close outside the lock: Close triggers the judge's disconnect path.
	for _, existing := range stale {
		jl.logger.Warn("Disconnecting duplicate judge", "judge", existing.Name())
		existing.ForceDisconnect()
	}
}

// Remove drops a judge. If it was mid-grading, that submission is released so
// the caller can mark it as an internal error.
func (jl *JudgeList) Remove(judge *JudgeClient) {
	jl.mu.Lock()
	if sub := judge.CurrentSubmission(); sub != 0 {
		delete(jl.subMap, sub)
	}
	delete(jl.judges, judge)
	assignments := jl.updateMinTierLocked()

	// With exactly one judge left in the tier there is no one to reserve for,
	// so it may now pick up work it was previously held back from.
	if tier := jl.currentTierJudgesLocked(); len(tier) == 1 && !tier[0].Working() {
		if task, ok := jl.reserveFreeJudgeLocked(tier[0]); ok {
			assignments = append(assignments, dispatchAssignment{judge: tier[0], task: task})
		}
	}
	jl.mu.Unlock()

	jl.deliverBatch(assignments)
	go jl.deleteRuntimeForJudge(judge)
}

// OnJudgeFree is called when a judge finishes grading.
func (jl *JudgeList) OnJudgeFree(judge *JudgeClient, submissionID int) {
	jl.mu.Lock()
	jl.logger.Info("Judge available after grading", "submission_id", submissionID, "judge", judge.Name())
	delete(jl.subMap, submissionID)
	judge.setWorking(0)
	task, ok := jl.reserveFreeJudgeLocked(judge)
	jl.mu.Unlock()

	if ok {
		jl.deliverTask(judge, task)
	}
}

// Abort cancels a submission. Returns true if it was being graded (an abort
// packet was sent), false if it was merely dequeued or unknown.
func (jl *JudgeList) Abort(submissionID int) bool {
	jl.mu.Lock()
	defer jl.mu.Unlock()

	if judge, ok := jl.subMap[submissionID]; ok {
		judge.Abort()
		return true
	}
	if task, ok := jl.queued[submissionID]; ok {
		for i, t := range jl.queue {
			if t == task {
				jl.queue = append(jl.queue[:i], jl.queue[i+1:]...)
				break
			}
		}
		delete(jl.queued, submissionID)
	}
	return false
}

// Disconnect closes judges matching a name.
func (jl *JudgeList) Disconnect(judgeName string, force bool) {
	jl.mu.Lock()
	var targets []*JudgeClient
	for judge := range jl.judges {
		if judge.Name() == judgeName {
			targets = append(targets, judge)
		}
	}
	jl.mu.Unlock()

	for _, judge := range targets {
		if force {
			judge.ForceDisconnect()
		} else {
			judge.RequestDisconnect()
		}
	}
}

// UpdateDisableJudge enables or disables a judge without disconnecting it.
func (jl *JudgeList) UpdateDisableJudge(judgeName string, isDisabled bool) {
	jl.mu.Lock()
	for judge := range jl.judges {
		if judge.Name() == judgeName {
			judge.setDisabled(isDisabled)
		}
	}
	assignments := jl.updateMinTierLocked()
	jl.mu.Unlock()

	jl.deliverBatch(assignments)
}

// OnProblemsUpdated re-offers queued work after a judge's problem list changes.
func (jl *JudgeList) OnProblemsUpdated(judge *JudgeClient) {
	jl.mu.Lock()
	var task *queuedTask
	var ok bool
	if !judge.Working() {
		task, ok = jl.reserveFreeJudgeLocked(judge)
	}
	jl.mu.Unlock()

	if ok {
		jl.deliverTask(judge, task)
	}
}

// QueueSize reports the number of submissions waiting for a judge.
func (jl *JudgeList) QueueSize() int {
	jl.mu.Lock()
	defer jl.mu.Unlock()
	return len(jl.queue)
}

// JudgeCount reports how many judges are connected.
func (jl *JudgeList) JudgeCount() int {
	jl.mu.Lock()
	defer jl.mu.Unlock()
	return len(jl.judges)
}

// JudgeRuntimeRow describes one connected judge, its executor versions, and flags.
type JudgeRuntimeRow struct {
	Name          string            `json:"name"`
	Tier          int               `json:"tier"`
	Disabled      bool              `json:"disabled"`
	Executors     map[string]string `json:"executors"`
	ExecutorFlags map[string]string `json:"executor_flags,omitempty"`
}

const runtimeMatrixHashKey = "runtime:matrix:hash"

type runtimeMatrixEntry struct {
	JudgeRuntimeRow
	InstanceID string `json:"instance_id"`
	ExpiresAt  int64  `json:"expires_at"`
}

func judgeInstanceID(j *JudgeClient) string {
	return fmt.Sprintf("%p", j)
}

// RuntimeMatrix returns a sorted snapshot of online judges and their runtimes,
// reading from a single atomic Redis Hash with per-entry expiry timestamps
// (zero sequential GETs, zero index RMW race) and falling back to local state.
func (jl *JudgeList) RuntimeMatrix() []JudgeRuntimeRow {
	jl.mu.Lock()
	store := jl.runtimeStore
	judges := make([]*JudgeClient, 0, len(jl.judges))
	for j := range jl.judges {
		judges = append(judges, j)
	}
	jl.mu.Unlock()

	byName := make(map[string]JudgeRuntimeRow, len(judges))
	for _, j := range judges {
		byName[j.Name()] = JudgeRuntimeRow{
			Name:          j.Name(),
			Tier:          j.Tier(),
			Disabled:      j.IsDisabled(),
			Executors:     j.ExecutorsSnapshot(),
			ExecutorFlags: j.ExecutorFlagsSnapshot(),
		}
	}

	if hs, ok := store.(cache.HashStore); ok {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		nowUnix := time.Now().Unix()
		if entries, err := hs.HGetAll(ctx, runtimeMatrixHashKey); err == nil {
			for name, raw := range entries {
				var e runtimeMatrixEntry
				if json.Unmarshal([]byte(raw), &e) != nil || e.ExpiresAt <= nowUnix {
					continue
				}
				if _, local := byName[name]; !local {
					byName[name] = e.JudgeRuntimeRow
				}
			}
		}
	}

	rows := make([]JudgeRuntimeRow, 0, len(byName))
	for _, row := range byName {
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Tier != rows[j].Tier {
			return rows[i].Tier < rows[j].Tier
		}
		return rows[i].Name < rows[j].Name
	})
	return rows
}

// PublishRuntimeMatrix refreshes per-judge hash fields with expiring timestamps.
func (jl *JudgeList) PublishRuntimeMatrix(ctx context.Context) {
	jl.mu.Lock()
	store := jl.runtimeStore
	ttl := jl.runtimeTTL
	judges := make([]*JudgeClient, 0, len(jl.judges))
	for j := range jl.judges {
		judges = append(judges, j)
	}
	jl.mu.Unlock()
	hs, ok := store.(cache.HashStore)
	if !ok {
		return
	}
	if ttl <= 0 {
		ttl = 90 * time.Second
	}
	exp := time.Now().Add(ttl).Unix()
	for _, j := range judges {
		entry := runtimeMatrixEntry{
			JudgeRuntimeRow: JudgeRuntimeRow{
				Name:          j.Name(),
				Tier:          j.Tier(),
				Disabled:      j.IsDisabled(),
				Executors:     j.ExecutorsSnapshot(),
				ExecutorFlags: j.ExecutorFlagsSnapshot(),
			},
			InstanceID: judgeInstanceID(j),
			ExpiresAt:  exp,
		}
		if payload, err := json.Marshal(entry); err == nil {
			_ = hs.HSet(ctx, runtimeMatrixHashKey, entry.Name, string(payload), ttl*2)
		}
	}
}

func (jl *JudgeList) publishRuntimeForJudge(judge *JudgeClient) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	jl.PublishRuntimeMatrix(ctx)
}

func (jl *JudgeList) deleteRuntimeForJudge(judge *JudgeClient) {
	jl.mu.Lock()
	store := jl.runtimeStore
	jl.mu.Unlock()
	hs, ok := store.(cache.HashStore)
	if !ok {
		return
	}
	name := judge.Name()
	inst := judgeInstanceID(judge)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// Only remove the hash entry if it still belongs to this exact judge connection
	// so disconnecting a duplicate never erases its replacement.
	if entries, err := hs.HGetAll(ctx, runtimeMatrixHashKey); err == nil {
		if raw, exists := entries[name]; exists {
			var e runtimeMatrixEntry
			if json.Unmarshal([]byte(raw), &e) == nil && e.InstanceID == inst {
				_ = hs.HDel(ctx, runtimeMatrixHashKey, name)
			}
		}
	}
}

// leastLoaded picks the judge reporting the lowest load, breaking ties randomly
// so a burst of submissions does not all land on the same judge.
func leastLoaded(judges []*JudgeClient) *JudgeClient {
	best := judges[0]
	bestLoad := best.Load()
	for _, judge := range judges[1:] {
		load := judge.Load()
		if load < bestLoad || (load == bestLoad && rand.Intn(2) == 0) {
			best, bestLoad = judge, load
		}
	}
	return best
}

func contains(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}

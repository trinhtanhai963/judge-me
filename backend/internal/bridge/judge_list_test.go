package bridge

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"testing"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// fakeJudge builds a JudgeClient wired to record dispatches instead of
// touching a socket or the database.
type fakeJudge struct {
	client *JudgeClient
	mu     sync.Mutex
	got    []int
}

func newFakeJudge(name string, tier int, problems, languages []string) *fakeJudge {
	f := &fakeJudge{}
	jc := &JudgeClient{
		logger:    discardLogger(),
		problems:  make(map[string]struct{}),
		executors: make(map[string][]any),
		stopPing:  make(chan struct{}),
		name:      name,
		tier:      tier,
		load:      0,
	}
	for _, p := range problems {
		jc.problems[p] = struct{}{}
	}
	for _, l := range languages {
		jc.executors[l] = nil
	}
	jc.submitHook = func(submissionID int, _, _, _ string) error {
		f.mu.Lock()
		f.got = append(f.got, submissionID)
		f.mu.Unlock()
		return nil
	}
	f.client = jc
	return f
}

func (f *fakeJudge) dispatched() []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]int(nil), f.got...)
}

func task(id int, priority int) *queuedTask {
	return &queuedTask{
		SubmissionID: id,
		ProblemCode:  "aplusb",
		Language:     "CPP17",
		Priority:     priority,
	}
}

func TestJudgeDispatchesToFreeJudge(t *testing.T) {
	jl := NewJudgeList(discardLogger())
	judge := newFakeJudge("j1", 1, []string{"aplusb"}, []string{"CPP17"})
	jl.Register(judge.client)

	if !jl.Judge(task(100, 0)) {
		t.Fatal("expected immediate dispatch")
	}
	if got := judge.dispatched(); len(got) != 1 || got[0] != 100 {
		t.Errorf("dispatched = %v, want [100]", got)
	}
}

func TestJudgeQueuesWhenBusy(t *testing.T) {
	jl := NewJudgeList(discardLogger())
	judge := newFakeJudge("j1", 1, []string{"aplusb"}, []string{"CPP17"})
	jl.Register(judge.client)

	jl.Judge(task(1, 0))
	if jl.Judge(task(2, 0)) {
		t.Error("second submission should queue while the judge is busy")
	}
	if jl.QueueSize() != 1 {
		t.Errorf("QueueSize = %d, want 1", jl.QueueSize())
	}

	// Finishing the first submission should drain the queue.
	jl.OnJudgeFree(judge.client, 1)
	if jl.QueueSize() != 0 {
		t.Errorf("QueueSize after free = %d, want 0", jl.QueueSize())
	}
	if got := judge.dispatched(); len(got) != 2 || got[1] != 2 {
		t.Errorf("dispatched = %v, want [1 2]", got)
	}
}

func TestJudgeSkipsUnsupportedProblem(t *testing.T) {
	jl := NewJudgeList(discardLogger())
	judge := newFakeJudge("j1", 1, []string{"other"}, []string{"CPP17"})
	jl.Register(judge.client)

	if jl.Judge(task(1, 0)) {
		t.Error("judge without the problem should not receive it")
	}
	if len(judge.dispatched()) != 0 {
		t.Error("no dispatch expected")
	}
}

func TestQueueOrdersByPriority(t *testing.T) {
	jl := NewJudgeList(discardLogger())
	judge := newFakeJudge("j1", 1, []string{"aplusb"}, []string{"CPP17"})
	jl.Register(judge.client)

	jl.Judge(task(1, 0)) // dispatched immediately, judge now busy
	jl.Judge(task(2, 3)) // low priority
	jl.Judge(task(3, 0)) // normal priority, should jump ahead of #2

	jl.OnJudgeFree(judge.client, 1)
	jl.OnJudgeFree(judge.client, 3)

	got := judge.dispatched()
	want := []int{1, 3, 2}
	if len(got) != len(want) {
		t.Fatalf("dispatched = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("dispatched = %v, want %v", got, want)
		}
	}
}

func TestRejudgeReservesLastFreeJudge(t *testing.T) {
	jl := NewJudgeList(discardLogger())
	busy := newFakeJudge("busy", 1, []string{"aplusb"}, []string{"CPP17"})
	free := newFakeJudge("free", 1, []string{"aplusb"}, []string{"CPP17"})
	jl.Register(busy.client)
	jl.Register(free.client)

	jl.Judge(task(1, 0)) // occupies one judge

	// With two judges and only one free, a rejudge must be held back.
	if jl.Judge(task(2, RejudgePriority)) {
		t.Error("rejudge should be queued while only one judge is free")
	}
	// A normal-priority submission may still use that judge.
	if !jl.Judge(task(3, 0)) {
		t.Error("normal submission should use the reserved judge")
	}
}

func TestSingleJudgeTakesRejudge(t *testing.T) {
	jl := NewJudgeList(discardLogger())
	judge := newFakeJudge("only", 1, []string{"aplusb"}, []string{"CPP17"})
	jl.Register(judge.client)

	// With exactly one judge there is nothing to reserve for.
	if !jl.Judge(task(1, RejudgePriority)) {
		t.Error("sole judge should accept a rejudge")
	}
}

func TestOnlyMinTierJudgesUsed(t *testing.T) {
	jl := NewJudgeList(discardLogger())
	tier1 := newFakeJudge("t1", 1, []string{"aplusb"}, []string{"CPP17"})
	tier2 := newFakeJudge("t2", 2, []string{"aplusb"}, []string{"CPP17"})
	jl.Register(tier1.client)
	jl.Register(tier2.client)

	jl.Judge(task(1, 0))
	if len(tier1.dispatched()) != 1 {
		t.Error("tier 1 judge should receive the submission")
	}
	if len(tier2.dispatched()) != 0 {
		t.Error("tier 2 judge should be idle while tier 1 is available")
	}

	// Removing the tier-1 judge promotes tier 2, which drains the queue.
	jl.Judge(task(2, 0)) // queued: the only tier-1 judge is busy
	jl.Remove(tier1.client)
	if got := tier2.dispatched(); len(got) != 1 || got[0] != 2 {
		t.Errorf("tier 2 dispatched = %v, want [2] after tier promotion", got)
	}
}

func TestDuplicateSubmissionIgnored(t *testing.T) {
	jl := NewJudgeList(discardLogger())
	judge := newFakeJudge("j1", 1, []string{"aplusb"}, []string{"CPP17"})
	jl.Register(judge.client)

	jl.Judge(task(7, 0))
	jl.Judge(task(7, 0)) // rejudges must be idempotent

	if got := judge.dispatched(); len(got) != 1 {
		t.Errorf("dispatched = %v, want a single entry", got)
	}
}

func TestAbortQueuedSubmission(t *testing.T) {
	jl := NewJudgeList(discardLogger())
	judge := newFakeJudge("j1", 1, []string{"aplusb"}, []string{"CPP17"})
	jl.Register(judge.client)

	jl.Judge(task(1, 0)) // dispatched
	jl.Judge(task(2, 0)) // queued

	if jl.Abort(2) {
		t.Error("aborting a queued submission should report false (no judge involved)")
	}
	if jl.QueueSize() != 0 {
		t.Errorf("QueueSize = %d, want 0 after abort", jl.QueueSize())
	}

	// The queued task is gone, so freeing the judge dispatches nothing more.
	jl.OnJudgeFree(judge.client, 1)
	if got := judge.dispatched(); len(got) != 1 {
		t.Errorf("dispatched = %v, want only the first submission", got)
	}
}

func TestDisabledJudgeNotUsed(t *testing.T) {
	jl := NewJudgeList(discardLogger())
	judge := newFakeJudge("j1", 1, []string{"aplusb"}, []string{"CPP17"})
	jl.Register(judge.client)

	jl.UpdateDisableJudge("j1", true)
	if jl.Judge(task(1, 0)) {
		t.Error("disabled judge should not receive submissions")
	}

	jl.UpdateDisableJudge("j1", false)
	if !jl.Judge(task(2, 0)) {
		t.Error("re-enabled judge should receive submissions")
	}
}

func TestPinnedJudgeBypassesDisabled(t *testing.T) {
	jl := NewJudgeList(discardLogger())
	judge := newFakeJudge("j1", 1, []string{"aplusb"}, []string{"CPP17"})
	jl.Register(judge.client)
	jl.UpdateDisableJudge("j1", true)

	// A submission pinned to a judge by name bypasses is_disabled, but the
	// judge must still be in the active tier — disabling it empties the tier.
	if jl.inCurrentTierLocked(judge.client) {
		t.Error("disabled judge should not be in the active tier")
	}
}

func TestDBFetchErrorDoesNotEvictJudges(t *testing.T) {
	jl := NewJudgeList(discardLogger())
	j1 := newFakeJudge("j1", 1, []string{"aplusb"}, []string{"CPP17"})
	j2 := newFakeJudge("j2", 1, []string{"aplusb"}, []string{"CPP17"})

	failFetch := func(submissionID int, _, _, _ string) error {
		return fmt.Errorf("%w: transient db timeout", ErrSubmissionDataFetch)
	}
	j1.client.submitHook = failFetch
	j2.client.submitHook = failFetch

	jl.Register(j1.client)
	jl.Register(j2.client)

	if jl.Judge(task(501, 0)) {
		t.Error("expected task to stay queued on DB metadata failure")
	}
	if jl.JudgeCount() != 2 {
		t.Fatalf("JudgeCount = %d, want 2 (DB error must not evict judges)", jl.JudgeCount())
	}

	// Both judges must remain free and able to serve unrelated work.
	j1.client.submitHook = func(submissionID int, _, _, _ string) error {
		j1.mu.Lock()
		j1.got = append(j1.got, submissionID)
		j1.mu.Unlock()
		return nil
	}
	j2.client.submitHook = func(submissionID int, _, _, _ string) error {
		j2.mu.Lock()
		j2.got = append(j2.got, submissionID)
		j2.mu.Unlock()
		return nil
	}
	if !jl.Judge(task(502, 0)) {
		t.Fatal("healthy judges should still accept new submissions")
	}
	if got := len(j1.dispatched()) + len(j2.dispatched()); got != 1 {
		t.Errorf("expected 1 dispatch for #502, got %d (err type %T)", got, errors.New(""))
	}
}

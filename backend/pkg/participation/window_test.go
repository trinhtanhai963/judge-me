package participation

import (
	"testing"
	"time"
)

var (
	start = time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	end   = time.Date(2026, 1, 1, 15, 0, 0, 0, time.UTC) // 5-hour contest
)

func micros(d time.Duration) *int64 {
	v := int64(d / time.Microsecond)
	return &v
}

func TestLiveNoTimeLimitUsesContestWindow(t *testing.T) {
	w := Window{ContestStart: start, ContestEnd: end, RealStart: start.Add(time.Hour), Virtual: Live}

	if got := w.Start(); !got.Equal(start) {
		t.Errorf("Start() = %v, want contest start %v", got, start)
	}
	if got := w.End(); !got.Equal(end) {
		t.Errorf("End() = %v, want contest end %v", got, end)
	}
	if !w.Open(start.Add(2 * time.Hour)) {
		t.Error("should be open mid-contest")
	}
	if w.Open(start.Add(-time.Minute)) {
		t.Error("must not be open before the contest starts")
	}
	if w.Open(end.Add(time.Minute)) {
		t.Error("must not be open after the contest ends")
	}
}

func TestLiveWithTimeLimitIsCappedByContestEnd(t *testing.T) {
	// Joined 30 min in with a 2h personal window ⇒ ends at 12:30.
	w := Window{
		ContestStart:    start,
		ContestEnd:      end,
		TimeLimitMicros: micros(2 * time.Hour),
		RealStart:       start.Add(30 * time.Minute),
		Virtual:         Live,
	}
	want := start.Add(150 * time.Minute)
	if got := w.End(); !got.Equal(want) {
		t.Errorf("End() = %v, want %v", got, want)
	}

	// Joining near the end must not extend past the contest.
	late := Window{
		ContestStart:    start,
		ContestEnd:      end,
		TimeLimitMicros: micros(2 * time.Hour),
		RealStart:       end.Add(-30 * time.Minute),
		Virtual:         Live,
	}
	if got := late.End(); !got.Equal(end) {
		t.Errorf("late join End() = %v, want capped at %v", got, end)
	}
}

func TestVirtualRunIsItsOwnWindow(t *testing.T) {
	// Started long after the contest ended: window = contest length from then.
	realStart := end.Add(48 * time.Hour)
	w := Window{ContestStart: start, ContestEnd: end, RealStart: realStart, Virtual: 1}

	want := realStart.Add(end.Sub(start))
	if got := w.End(); !got.Equal(want) {
		t.Errorf("End() = %v, want %v", got, want)
	}
	if !w.Open(realStart.Add(time.Hour)) {
		t.Error("virtual run should be open an hour in, even though the contest is over")
	}
	if w.Open(want.Add(time.Minute)) {
		t.Error("virtual run must close after its own window")
	}
	// Unlike a live run, it is not capped by the contest end.
	if w.End().Before(end) {
		t.Error("virtual window must not be capped by contest end")
	}
}

func TestVirtualRespectsTimeLimit(t *testing.T) {
	realStart := end.Add(time.Hour)
	w := Window{
		ContestStart:    start,
		ContestEnd:      end,
		TimeLimitMicros: micros(90 * time.Minute),
		RealStart:       realStart,
		Virtual:         2,
	}
	want := realStart.Add(90 * time.Minute)
	if got := w.End(); !got.Equal(want) {
		t.Errorf("End() = %v, want %v", got, want)
	}
}

func TestSpectateFollowsContest(t *testing.T) {
	w := Window{ContestStart: start, ContestEnd: end, RealStart: start.Add(time.Hour), Virtual: Spectate}
	if got := w.End(); !got.Equal(end) {
		t.Errorf("spectate End() = %v, want %v", got, end)
	}
}

func TestPreRegisteredGetsFullContest(t *testing.T) {
	// real_start at the epoch marks a pre-registration; the personal time limit
	// must not start counting from 1970.
	w := Window{
		ContestStart:    start,
		ContestEnd:      end,
		TimeLimitMicros: micros(time.Hour),
		RealStart:       time.Unix(0, 0).UTC(),
		Virtual:         Live,
	}
	if !w.PreRegistered() {
		t.Fatal("epoch real_start should be detected as pre-registered")
	}
	if got := w.End(); !got.Equal(end) {
		t.Errorf("End() = %v, want contest end %v", got, end)
	}
}

func TestRemainingClampsAtZero(t *testing.T) {
	w := Window{ContestStart: start, ContestEnd: end, RealStart: start, Virtual: Live}
	if got := w.Remaining(start.Add(time.Hour)); got != 4*time.Hour {
		t.Errorf("Remaining() = %v, want 4h", got)
	}
	if got := w.Remaining(end.Add(time.Hour)); got != 0 {
		t.Errorf("Remaining() after end = %v, want 0", got)
	}
}

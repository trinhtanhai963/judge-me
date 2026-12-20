// Package participation ports the timing rules of Django's ContestParticipation
// (vnoj/judge/models/contest.py:695-740). Several places need the same answer —
// the middleware that clears a finished contest, submission attribution, and
// the scoreboard — so the rules live in one place rather than being re-derived.
package participation

import "time"

// Virtual sentinel values, matching ContestParticipation.LIVE / SPECTATE.
const (
	Live     int32 = 0
	Spectate int32 = -1
)

// Window describes the fields the timing rules need, so callers can pass either
// a repositories row or a hand-built value without an import cycle.
type Window struct {
	ContestStart time.Time
	ContestEnd   time.Time
	// TimeLimit is the per-participant window, nil when the contest runs as one
	// block. Microseconds, as INTERVAL arrives from the driver.
	TimeLimitMicros *int64
	RealStart       time.Time
	Virtual         int32
}

func (w Window) timeLimit() (time.Duration, bool) {
	if w.TimeLimitMicros == nil {
		return 0, false
	}
	return time.Duration(*w.TimeLimitMicros) * time.Microsecond, true
}

// PreRegistered mirrors the `real_start == epoch` marker Django uses for people
// who registered before the contest opened.
func (w Window) PreRegistered() bool {
	return w.RealStart.UTC().Year() == 1970 && w.RealStart.UTC().YearDay() == 1
}

// Start is when the clock started for this participant.
func (w Window) Start() time.Time {
	if _, ok := w.timeLimit(); !ok && (w.Virtual == Live || w.Virtual == Spectate) {
		return w.ContestStart
	}
	return w.RealStart
}

// End is when this participant's window closes. Ported 1-1 from
// ContestParticipation.end_time.
func (w Window) End() time.Time {
	if w.Virtual == Spectate {
		return w.ContestEnd
	}
	if w.Virtual != Live {
		// A virtual run is its own window, starting whenever it began.
		if limit, ok := w.timeLimit(); ok {
			return w.RealStart.Add(limit)
		}
		return w.RealStart.Add(w.ContestEnd.Sub(w.ContestStart))
	}
	if w.PreRegistered() {
		return w.ContestEnd
	}
	if limit, ok := w.timeLimit(); ok {
		// Personal window, but never past the contest's own end.
		if personal := w.RealStart.Add(limit); personal.Before(w.ContestEnd) {
			return personal
		}
	}
	return w.ContestEnd
}

// Ended reports whether the window has closed.
func (w Window) Ended(now time.Time) bool {
	return w.End().Before(now)
}

// Remaining is the time left, zero once the window has closed.
func (w Window) Remaining(now time.Time) time.Duration {
	if d := w.End().Sub(now); d > 0 {
		return d
	}
	return 0
}

// Started reports whether submissions are allowed yet. A live run cannot begin
// before the contest does; a virtual run starts the moment it is created.
func (w Window) Started(now time.Time) bool {
	if w.Virtual == Live || w.Virtual == Spectate {
		return !now.Before(w.ContestStart)
	}
	return !now.Before(w.RealStart)
}

// Open reports whether a submission made now counts for this participation.
func (w Window) Open(now time.Time) bool {
	return w.Started(now) && !w.Ended(now)
}

package cache

import (
	"context"
	"testing"
	"time"
)

func TestGetSetJSON(t *testing.T) {
	ctx := context.Background()
	s := NewFakeStore()

	type payload struct {
		Name  string `json:"name"`
		Score int    `json:"score"`
	}

	if _, ok := GetJSON[payload](ctx, s, "missing"); ok {
		t.Error("a missing key must report a miss")
	}

	SetJSON(ctx, s, "k", payload{Name: "abc", Score: 42}, time.Minute)

	got, ok := GetJSON[payload](ctx, s, "k")
	if !ok {
		t.Fatal("expected a hit after Set")
	}
	if got.Name != "abc" || got.Score != 42 {
		t.Errorf("got %+v, want {abc 42}", got)
	}
}

// A dead cache must look like a permanent miss, never an error the caller has
// to handle — otherwise Redis going down takes the site with it.
func TestDeadCacheDegradesToMiss(t *testing.T) {
	ctx := context.Background()
	s := NewFakeStore()
	s.FailAll = true

	SetJSON(ctx, s, "k", map[string]int{"a": 1}, time.Minute)
	if _, ok := GetJSON[map[string]int](ctx, s, "k"); ok {
		t.Error("a failing cache must report a miss")
	}

	// These must not panic or block.
	Invalidate(ctx, s, "k")
	InvalidatePrefix(ctx, s, "k")
}

// A nil Store is the "caching disabled" configuration.
func TestNilStoreIsSafe(t *testing.T) {
	ctx := context.Background()
	var s Store

	SetJSON(ctx, s, "k", 1, time.Minute)
	if _, ok := GetJSON[int](ctx, s, "k"); ok {
		t.Error("nil store must always miss")
	}
	Invalidate(ctx, s, "k")
	InvalidatePrefix(ctx, s, "k")
}

func TestExpiry(t *testing.T) {
	ctx := context.Background()
	s := NewFakeStore()

	base := time.Now()
	s.Now = func() time.Time { return base }

	SetJSON(ctx, s, "k", 7, 5*time.Second)
	if _, ok := GetJSON[int](ctx, s, "k"); !ok {
		t.Fatal("value should be live immediately after Set")
	}

	s.Now = func() time.Time { return base.Add(6 * time.Second) }
	if _, ok := GetJSON[int](ctx, s, "k"); ok {
		t.Error("value should be gone after its TTL")
	}
}

func TestDelByPrefix(t *testing.T) {
	ctx := context.Background()
	s := NewFakeStore()

	SetJSON(ctx, s, "scoreboard:abc:1:50", 1, time.Minute)
	SetJSON(ctx, s, "scoreboard:abc:2:50", 2, time.Minute)
	SetJSON(ctx, s, "scoreboard:xyz:1:50", 3, time.Minute)

	if err := s.DelByPrefix(ctx, ScoreboardPrefix("abc")); err != nil {
		t.Fatal(err)
	}

	if _, ok := GetJSON[int](ctx, s, "scoreboard:abc:1:50"); ok {
		t.Error("abc page 1 should be gone")
	}
	if _, ok := GetJSON[int](ctx, s, "scoreboard:abc:2:50"); ok {
		t.Error("abc page 2 should be gone")
	}
	if _, ok := GetJSON[int](ctx, s, "scoreboard:xyz:1:50"); !ok {
		t.Error("a different contest must not be touched")
	}
}

// The window has to slide, not reset on a boundary: a fixed window would let a
// user land 2x the limit by straddling the edge.
func TestSlidingWindow(t *testing.T) {
	ctx := context.Background()
	s := NewFakeStore()

	base := time.Now()
	s.Now = func() time.Time { return base }

	const limit = 3
	window := 60 * time.Second

	for i := 1; i <= limit; i++ {
		allowed, count, err := s.SlidingWindow(ctx, "rate:submit:1", limit, window)
		if err != nil {
			t.Fatal(err)
		}
		if !allowed {
			t.Fatalf("event %d should be allowed", i)
		}
		if count != int64(i) {
			t.Errorf("event %d: count = %d, want %d", i, count, i)
		}
	}

	allowed, count, _ := s.SlidingWindow(ctx, "rate:submit:1", limit, window)
	if allowed {
		t.Error("the event past the limit must be rejected")
	}
	if count != limit {
		t.Errorf("rejected count = %d, want %d", count, limit)
	}

	// Half a window later the oldest events are still inside it.
	s.Now = func() time.Time { return base.Add(30 * time.Second) }
	if allowed, _, _ := s.SlidingWindow(ctx, "rate:submit:1", limit, window); allowed {
		t.Error("still inside the window — must stay rejected")
	}

	// Past the window, the slots free up.
	s.Now = func() time.Time { return base.Add(61 * time.Second) }
	if allowed, _, _ := s.SlidingWindow(ctx, "rate:submit:1", limit, window); !allowed {
		t.Error("after the window has passed the event must be allowed")
	}
}

// Separate users must not share a budget.
func TestSlidingWindowIsolatesKeys(t *testing.T) {
	ctx := context.Background()
	s := NewFakeStore()

	for i := 0; i < 3; i++ {
		s.SlidingWindow(ctx, KeySubmitRate(1), 3, time.Minute)
	}
	if allowed, _, _ := s.SlidingWindow(ctx, KeySubmitRate(1), 3, time.Minute); allowed {
		t.Error("user 1 should be limited")
	}
	if allowed, _, _ := s.SlidingWindow(ctx, KeySubmitRate(2), 3, time.Minute); !allowed {
		t.Error("user 2 must have its own budget")
	}
}

func TestKeyBuildersAreDistinct(t *testing.T) {
	if KeyScoreboard("a", 1, 50) == KeyScoreboard("a", 2, 50) {
		t.Error("different pages must produce different keys")
	}
	if KeyProblemDetail("abc", "vi") == KeyProblemDetail("abc", "en") {
		t.Error("different languages must produce different keys")
	}
	// The prefix must actually cover the keys it is meant to clear.
	if got, prefix := KeyScoreboard("abc", 3, 50), ScoreboardPrefix("abc"); len(got) <= len(prefix) || got[:len(prefix)] != prefix {
		t.Errorf("%q must start with %q", got, prefix)
	}
	if got, prefix := KeyProblemDetail("abc", "vi"), ProblemDetailPrefix("abc"); got[:len(prefix)] != prefix {
		t.Errorf("%q must start with %q", got, prefix)
	}
}

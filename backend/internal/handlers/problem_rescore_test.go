package handlers

import (
	"testing"

	"vnoj-refresh/pkg/scoring"
)

func TestComputeRescoreUpdatesBatchAndUnbatched(t *testing.T) {
	cases := map[int32][]scoring.CaseResult{
		// Batch 1 has 10/10 and 0/10 -> MUST be 0/10 -> 0 points (not 50).
		101: {
			{Points: 10, Total: 10, Batch: 1},
			{Points: 0, Total: 10, Batch: 1},
		},
		// Unbatched 5/5 + Batch 2 (4/10, 6/10 -> 4/10) -> 9/15 = 60 partial.
		102: {
			{Points: 5, Total: 5, Batch: 0},
			{Points: 4, Total: 10, Batch: 2},
			{Points: 6, Total: 10, Batch: 2},
		},
		// Empty case slice must be skipped (never corrupt existing submission row).
		103: {},
	}

	partial := ComputeRescoreUpdates(cases, 100, true)
	if len(partial) != 2 {
		t.Fatalf("expected 2 updates (skipping empty), got %d", len(partial))
	}
	if u := partial[101]; u.CasePoints != 0 || u.CaseTotal != 10 || u.Points != 0 {
		t.Fatalf("sub 101 partial batch wrong: %+v", u)
	}
	if u := partial[102]; u.CasePoints != 9 || u.CaseTotal != 15 || u.Points != 60 {
		t.Fatalf("sub 102 partial mixed wrong: %+v", u)
	}
	if _, exists := partial[103]; exists {
		t.Fatalf("sub 103 without cases must not be modified")
	}

	nonPartial := ComputeRescoreUpdates(cases, 100, false)
	if u := nonPartial[102]; u.Points != 0 {
		t.Fatalf("sub 102 non-partial expected 0, got %v", u.Points)
	}
}

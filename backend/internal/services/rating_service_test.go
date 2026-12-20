package services

import (
	"testing"

	"vnoj-refresh/internal/repositories"
	"vnoj-refresh/pkg/rating"
)

// tieFlags reproduces the grouping RateContest does before calling TieRanker,
// so the rule can be checked without a database.
func tieFlags(cands []repositories.GetRatingCandidatesRow) []bool {
	equal := make([]bool, len(cands))
	for i := 1; i < len(cands); i++ {
		p, c := cands[i-1], cands[i]
		equal[i] = derefF(p.Score) == derefF(c.Score) &&
			derefF(p.Cumtime) == derefF(c.Cumtime) &&
			derefF(p.Tiebreaker) == derefF(c.Tiebreaker)
	}
	return equal
}

func cand(score, cumtime, tiebreak float64) repositories.GetRatingCandidatesRow {
	return repositories.GetRatingCandidatesRow{
		Score:      &score,
		Cumtime:    &cumtime,
		Tiebreaker: &tiebreak,
	}
}

func TestRatingTieGrouping(t *testing.T) {
	// Rows arrive pre-sorted by (score DESC, cumtime, tiebreaker). Only rows
	// equal on all three keys may share a rank.
	rows := []repositories.GetRatingCandidatesRow{
		cand(100, 500, 0), // rank 0
		cand(80, 300, 0),  // tied pair
		cand(80, 300, 0),
		cand(80, 900, 0), // same score, slower ⇒ separate rank
		cand(0, 0, 0),
	}

	got := rating.TieRanker(tieFlags(rows))
	want := []float64{0, 1.5, 1.5, 3, 4}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("rank[%d] = %v, want %v (full %v)", i, got[i], want[i], got)
		}
	}
}

func TestRatingTieGroupingNilColumns(t *testing.T) {
	// score/cumtime/tiebreaker are nullable; NULL must read as 0 and still tie
	// with an explicit 0 rather than panicking.
	zero := 0.0
	rows := []repositories.GetRatingCandidatesRow{
		{Score: nil, Cumtime: nil, Tiebreaker: nil},
		{Score: &zero, Cumtime: &zero, Tiebreaker: &zero},
	}

	got := rating.TieRanker(tieFlags(rows))
	if got[0] != 0.5 || got[1] != 0.5 {
		t.Fatalf("NULL and 0 should tie, got %v", got)
	}
}

package rating

import (
	"math"
	"testing"
)

func TestTieRanker(t *testing.T) {
	// tie_ranker(['a','a','b','c','c','c']) in Python yields
	// [0.5, 0.5, 2, 4, 4, 4].
	got := TieRanker([]bool{false, true, false, false, true, true})
	want := []float64{0.5, 0.5, 2, 4, 4, 4}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("TieRanker[%d] = %v, want %v (full: %v)", i, got[i], want[i], got)
		}
	}

	// No ties: ranks are simply 0..n-1.
	got = TieRanker([]bool{false, false, false})
	for i, v := range got {
		if v != float64(i) {
			t.Fatalf("no-tie TieRanker = %v, want [0 1 2]", got)
		}
	}

	// All tied: everyone shares the average rank (n-1)/2.
	got = TieRanker([]bool{false, true, true, true})
	for _, v := range got {
		if v != 1.5 {
			t.Fatalf("all-tie TieRanker = %v, want all 1.5", got)
		}
	}
}

func TestTierMatchesBisect(t *testing.T) {
	// bisect(RATING_VALUES, rating) — boundary values land in the upper tier
	// because bisect_right is used.
	cases := map[int]int{0: 0, 1199: 0, 1200: 1, 1399: 1, 1400: 2, 2899: 8, 2900: 9, 5000: 9}
	for rating, want := range cases {
		if got := Tier(rating); got != want {
			t.Errorf("Tier(%d) = %d, want %d", rating, got, want)
		}
	}
	if len(RatingLevels) != len(RatingValues)+1 {
		t.Fatalf("RatingLevels has %d entries, want %d", len(RatingLevels), len(RatingValues)+1)
	}
}

func TestRecalculateSingleParticipant(t *testing.T) {
	// n < 2 short-circuits: mean and performance stay at the old mean.
	res := Recalculate([]float64{0}, []float64{1500}, []int{0}, [][]float64{{}})
	if res.Mean[0] != 1500 || res.Performance[0] != 1500 {
		t.Fatalf("single participant should keep old mean, got mean=%v perf=%v", res.Mean[0], res.Performance[0])
	}
	// Displayed rating is discounted by sqrt(var)-sdLim, so it sits below mean.
	if res.Rating[0] >= 1500 || res.Rating[0] < 1 {
		t.Fatalf("rating %d should be in [1, 1500)", res.Rating[0])
	}
}

func TestRecalculateOrdering(t *testing.T) {
	// Four newcomers with identical priors: performance must be monotonically
	// non-increasing with rank, and so must the resulting rating.
	n := 4
	ranking := []float64{0, 1, 2, 3}
	oldMean := make([]float64, n)
	times := make([]int, n)
	hist := make([][]float64, n)
	for i := range oldMean {
		oldMean[i] = meanInit
		hist[i] = []float64{}
	}

	res := Recalculate(ranking, oldMean, times, hist)

	for i := 1; i < n; i++ {
		if res.Performance[i] > res.Performance[i-1]+1e-9 {
			t.Fatalf("performance not non-increasing: %v", res.Performance)
		}
		if res.Rating[i] > res.Rating[i-1] {
			t.Fatalf("rating not non-increasing: %v", res.Rating)
		}
	}
	// The winner beats the field, the loser trails it.
	if res.Performance[0] <= meanInit || res.Performance[n-1] >= meanInit {
		t.Fatalf("expected winner above and last below %v, got %v", meanInit, res.Performance)
	}
	// Symmetric field ⇒ performances mirror around the initial mean.
	if d := math.Abs((res.Performance[0] - meanInit) - (meanInit - res.Performance[n-1])); d > 1e-6 {
		t.Fatalf("performances should be symmetric around %v, got %v", meanInit, res.Performance)
	}
}

func TestRecalculateAllTied(t *testing.T) {
	// Everyone ties ⇒ y_tg is 0 for all, so performance equals the shared mean.
	n := 3
	ranking := []float64{1, 1, 1}
	oldMean := []float64{meanInit, meanInit, meanInit}
	res := Recalculate(ranking, oldMean, make([]int, n), [][]float64{{}, {}, {}})
	for i, p := range res.Performance {
		if math.Abs(p-meanInit) > 1.0 {
			t.Fatalf("tied participant %d performance %v, want ~%v", i, p, meanInit)
		}
	}
}

// TestRecalculateGoldenValues pins the Go port against numbers produced by
// running the original judge/ratings.py:recalculate_ratings() on the same
// inputs. If these drift, the two systems would rate the same contest
// differently — regenerate deliberately, never by loosening the tolerance.
func TestRecalculateGoldenValues(t *testing.T) {
	cases := []struct {
		name        string
		ranking     []float64
		oldMean     []float64
		times       []int
		historical  [][]float64
		wantRating  []int
		wantMean    []float64
		wantPerform []float64
	}{
		{
			name:        "four_newcomers",
			ranking:     []float64{0, 1, 2, 3},
			oldMean:     []float64{1500, 1500, 1500, 1500},
			times:       []int{0, 0, 0, 0},
			historical:  [][]float64{{}, {}, {}, {}},
			wantRating:  []int{1682, 1478, 1324, 1119},
			wantMean:    []float64{1781.412539503593, 1576.7907834766863, 1423.20935979583, 1218.587460496407},
			wantPerform: []float64{1987.7188366818957, 1628.032332315539, 1371.967907796963, 1012.2811633181043},
		},
		{
			// Ties (1.5, 1.5) plus non-empty performance histories and unequal
			// times_ranked — exercises the mean solver's weighting loop.
			name:    "mixed_history",
			ranking: []float64{0, 1.5, 1.5, 3},
			oldMean: []float64{1500, 1600, 1400, 1800},
			times:   []int{0, 3, 1, 10},
			historical: [][]float64{
				{},
				{1620, 1580, 1550},
				{1390},
				{1810, 1790, 1830},
			},
			wantRating:  []int{1728, 1577, 1422, 1711},
			wantMean:    []float64{1827.3219014604595, 1605.174856526602, 1484.60914196915, 1713.889590335494},
			wantPerform: []float64{2077.8747845209746, 1620.1968243065799, 1620.1967861023559, 1146.5768630897028},
		},
		{
			name:        "two_players",
			ranking:     []float64{0, 1},
			oldMean:     []float64{1500, 1500},
			times:       []int{0, 5},
			historical:  [][]float64{{}, {1500, 1500, 1500, 1500, 1500}},
			wantRating:  []int{1565, 1444},
			wantMean:    []float64{1664.4037861359539, 1457.5474041875318},
			wantPerform: []float64{1776.8646017766946, 1288.887684551048},
		},
	}

	const tol = 1e-6
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Recalculate(tc.ranking, tc.oldMean, tc.times, tc.historical)
			for i := range tc.wantRating {
				if got.Rating[i] != tc.wantRating[i] {
					t.Errorf("rating[%d] = %d, want %d", i, got.Rating[i], tc.wantRating[i])
				}
				if math.Abs(got.Mean[i]-tc.wantMean[i]) > tol {
					t.Errorf("mean[%d] = %.12f, want %.12f", i, got.Mean[i], tc.wantMean[i])
				}
				if math.Abs(got.Performance[i]-tc.wantPerform[i]) > tol {
					t.Errorf("performance[%d] = %.12f, want %.12f", i, got.Performance[i], tc.wantPerform[i])
				}
			}
		})
	}
}

func TestGetVarDecreasing(t *testing.T) {
	// Variance never grows with contests rated, and converges down to varLim
	// (it saturates there once float64 can no longer represent the step).
	prev := getVar(0)
	for i := 1; i < 200; i++ {
		cur := getVar(i)
		if cur > prev {
			t.Fatalf("getVar(%d)=%v above getVar(%d)=%v", i, cur, i-1, prev)
		}
		prev = cur
	}
	if math.Abs(prev-varLim) > 1.0 {
		t.Fatalf("getVar converged to %v, want just above varLim=%v", prev, varLim)
	}
	// It must actually move over the first few contests, not be constant.
	if getVar(5) >= getVar(0) {
		t.Fatalf("getVar flat over early contests: %v vs %v", getVar(5), getVar(0))
	}
}

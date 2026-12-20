// Package rating ports the Elo-MMR rating algorithm from the Django
// implementation at vnoj/judge/ratings.py. Every constant, loop and rounding
// step mirrors the original so both systems produce identical ratings for the
// same input — do not "clean up" the maths without a matching change there.
package rating

import (
	"math"
	"sort"
	"sync"
)

const (
	beta2         = 328.33 * 328.33
	RatingInit    = 1200  // newcomer rating, used by the floor/ceiling filters
	meanInit      = 1500.0
	varInit       = 200.0 * 200.0 * (beta2 / (212.0 * 212.0))
	varPerContest = 1219.047619 * (beta2 / (212.0 * 212.0))
)

var (
	sdInit = math.Sqrt(varInit)
	// varLim solves var^2 + varPerContest*var - beta2*varPerContest = 0.
	varLim = (math.Sqrt(varPerContest*varPerContest+4*beta2*varPerContest) - varPerContest) / 2
	sdLim  = math.Sqrt(varLim)
	tanhC  = math.Sqrt(3) / math.Pi

	validLow  = meanInit - 20*sdInit
	validHigh = meanInit + 20*sdInit
)

// tanhTerm is one (mu, sd, weight) triple of the tanh sum.
type tanhTerm struct {
	mu, sd, wt float64
}

// TieRanker assigns ranks with ties averaged, matching tie_ranker(). The input
// must already be sorted best-first; equal[i] reports whether item i ties with
// item i-1 (equal[0] is ignored).
func TieRanker(equal []bool) []float64 {
	out := make([]float64, len(equal))
	rank, delta := 0.0, 0.0
	var buf []int

	for i := range equal {
		if i > 0 && !equal[i] {
			for _, idx := range buf {
				out[idx] = rank + (delta-1)/2.0
			}
			rank += delta
			delta = 0
			buf = buf[:0]
		}
		delta++
		buf = append(buf, i)
	}
	for _, idx := range buf {
		out[idx] = rank + (delta-1)/2.0
	}
	return out
}

func evalTanhs(terms []tanhTerm, x float64) float64 {
	var sum float64
	for _, t := range terms {
		sum += (t.wt / t.sd) * math.Tanh((x-t.mu)/(2*t.sd))
	}
	return sum
}

// solve finds x such that linFactor*x + evalTanhs(terms, x) == yTarget by
// bisection, then refines with linear interpolation (as the Python does).
func solve(terms []tanhTerm, yTarget, linFactor, low, high float64) float64 {
	l, r := low, high
	var ly, ry float64
	haveLy, haveRy := false, false

	for r-l > 2 {
		x := (l + r) / 2
		y := linFactor*x + evalTanhs(terms, x)
		switch {
		case y > yTarget:
			r, ry, haveRy = x, y, true
		case y < yTarget:
			l, ly, haveLy = x, y, true
		default:
			return x
		}
	}

	if !haveLy {
		ly = linFactor*l + evalTanhs(terms, l)
	}
	if yTarget <= ly {
		return l
	}
	if !haveRy {
		ry = linFactor*r + evalTanhs(terms, r)
	}
	if yTarget >= ry {
		return r
	}
	ratio := (yTarget - ly) / (ry - ly)
	return l*(1-ratio) + r*ratio
}

// varCache grows on demand exactly like get_var()'s default-argument cache.
// Guarded because rating runs can overlap (worker + manual staff trigger).
var (
	varCacheMu sync.Mutex
	varCache   = []float64{varInit}
)

func getVar(timesRanked int) float64 {
	varCacheMu.Lock()
	defer varCacheMu.Unlock()
	for timesRanked >= len(varCache) {
		last := varCache[len(varCache)-1]
		varCache = append(varCache, 1.0/(1.0/(last+varPerContest)+1.0/beta2))
	}
	return varCache[timesRanked]
}

// Result holds the outcome of a rating recalculation, index-aligned with the
// ranking passed in.
type Result struct {
	Rating      []int
	Mean        []float64
	Performance []float64
}

// Recalculate ports recalculate_ratings(). ranking[i] is participant i's rank
// (lower is better, ties share a fractional rank), oldMean[i] their previous
// mean, timesRanked[i] how many contests they have been rated in, and
// historicalP[i] their past performances most-recent-first.
func Recalculate(ranking, oldMean []float64, timesRanked []int, historicalP [][]float64) Result {
	n := len(ranking)
	newP := make([]float64, n)
	newMean := make([]float64, n)

	delta := make([]float64, n)
	pTanhTerms := make([]tanhTerm, n)
	for i, t := range timesRanked {
		delta[i] = tanhC * math.Sqrt(getVar(t)+varPerContest+beta2)
		pTanhTerms[i] = tanhTerm{mu: oldMean[i], sd: delta[i], wt: 1}
	}

	if n < 2 {
		copy(newP, oldMean)
		copy(newMean, oldMean)
	} else {
		solveIdx := func(i int, low, high float64) {
			r := ranking[i]
			var yTarget float64
			for j, s := range ranking {
				if s > r { // s loses to r
					yTarget += 1.0 / delta[j]
				} else if s < r { // s beats r
					yTarget -= 1.0 / delta[j]
				}
				// A tie counts as half a win, per Elo-MMR, so it contributes 0.
			}
			newP[i] = solve(pTanhTerms, yTarget, 0, low, high)
		}

		// newP is non-increasing, so each recursion can bound its search.
		var divconq func(i, j int)
		divconq = func(i, j int) {
			if j-i > 1 {
				k := (i + j) / 2
				solveIdx(k, newP[j], newP[i])
				divconq(i, k)
				divconq(k, j)
			}
		}

		solveIdx(0, validLow, validHigh)
		solveIdx(n-1, validLow, validHigh)
		divconq(0, n-1)

		for i := range ranking {
			history := append([]float64{newP[i]}, historicalP[i]...)
			terms := make([]tanhTerm, 0, len(history))
			wPrev, wSum := 1.0, 0.0
			for j, h := range history {
				gamma2 := varPerContest
				if j == 0 {
					gamma2 = 0
				}
				hVar := getVar(timesRanked[i] + 1 - j)
				k := hVar / (hVar + gamma2)
				w := wPrev * k * k
				terms = append(terms, tanhTerm{mu: h, sd: math.Sqrt(beta2) * tanhC, wt: w})
				wPrev = w
				wSum += w / beta2
			}
			w0 := 1.0/getVar(timesRanked[i]+1) - wSum
			p0 := evalTanhs(terms[1:], oldMean[i])/w0 + oldMean[i]
			newMean[i] = solve(terms, w0*p0, w0, validLow, validHigh)
		}
	}

	// Displayed rating lags the mean to reward participation; it converges to
	// the mean as timesRanked grows.
	newRating := make([]int, n)
	for i := range newMean {
		r := math.Round(newMean[i] - (math.Sqrt(getVar(timesRanked[i]+1)) - sdLim))
		newRating[i] = int(math.Max(1, r))
	}

	return Result{Rating: newRating, Mean: newMean, Performance: newP}
}

// RatingValues are the tier thresholds from ratings.py:195.
var RatingValues = []int{1200, 1400, 1600, 1900, 2200, 2300, 2400, 2600, 2900}

// RatingLevels are the tier names, index-aligned with Tier()'s output.
var RatingLevels = []string{
	"Newbie", "Pupil", "Specialist", "Expert", "Candidate Master",
	"Master", "International Master", "Grandmaster",
	"International Grandmaster", "Legendary Grandmaster",
}

// Tier returns bisect(RATING_VALUES, rating) — the index into RatingLevels.
func Tier(rating int) int {
	return sort.SearchInts(RatingValues, rating+1)
}

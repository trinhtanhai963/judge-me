package scoring

import (
	"math"
	"sort"
)

const (
	// TopProblemsLimit matches DMOJ's cap on weighted top problems.
	TopProblemsLimit = 100
	// DecayFactor is applied per rank i (0.95^i).
	DecayFactor = 0.95
	// VolumeBonusMax is the asymptotic bonus as solved count grows: B * (1 - 0.99^M).
	VolumeBonusMax = 150.0
	// VolumeDecay is 0.99^M.
	VolumeDecay = 0.99
)

// CalculatePerformancePoints computes DMOJ/VNOJ weighted performance points
// from the set of solved problem point values:
//
//	PP = sum_{i=0..min(M,100)-1} p_i * 0.95^i + 150 * (1 - 0.99^M)
//
// where p_i are sorted descending and M is the number of solved problems.
// Negative inputs are clamped to 0.
func CalculatePerformancePoints(points []float64) float64 {
	if len(points) == 0 {
		return 0
	}

	sorted := make([]float64, len(points))
	for i, p := range points {
		if p > 0 {
			sorted[i] = p
		}
	}
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i] > sorted[j]
	})

	limit := len(sorted)
	if limit > TopProblemsLimit {
		limit = TopProblemsLimit
	}

	var weighted float64
	weight := 1.0
	for i := 0; i < limit; i++ {
		weighted += sorted[i] * weight
		weight *= DecayFactor
	}

	bonus := VolumeBonusMax * (1.0 - math.Pow(VolumeDecay, float64(len(points))))
	return weighted + bonus
}

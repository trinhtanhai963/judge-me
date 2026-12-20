package scoring

import "math"

// CaseResult is the minimal per-test-case input needed to compute DMOJ/VNOJ
// submission totals identically across live grading and bulk rescoring.
type CaseResult struct {
	Points float64
	Total  float64
	Batch  int32
	Time   float64
	Memory float64
	Status string
}

// CaseSummary holds the aggregated case points/total and max time/memory.
type CaseSummary struct {
	Time       float64
	TotalTime  float64
	Memory     float64
	CasePoints float64
	CaseTotal  float64
}

// Round3 rounds a floating point value to 3 decimal places.
func Round3(v float64) float64 {
	return math.Round(v*1000) / 1000
}

// SummarizeCases aggregates test cases using exact DMOJ/VNOJ semantics:
// non-batched cases (Batch == 0) sum directly, while each batch contributes
// its minimum Points and maximum Total.
func SummarizeCases(cases []CaseResult) CaseSummary {
	var s CaseSummary
	type batchAgg struct{ points, total float64 }
	batches := make(map[int32]*batchAgg)

	for _, c := range cases {
		s.Time = math.Max(s.Time, c.Time)
		s.TotalTime += c.Time
		s.Memory = math.Max(s.Memory, c.Memory)

		if c.Batch == 0 {
			s.CasePoints += c.Points
			s.CaseTotal += c.Total
		} else if agg, ok := batches[c.Batch]; ok {
			agg.points = math.Min(agg.points, c.Points)
			agg.total = math.Max(agg.total, c.Total)
		} else {
			batches[c.Batch] = &batchAgg{points: c.Points, total: c.Total}
		}
	}

	for _, agg := range batches {
		s.CasePoints += agg.points
		s.CaseTotal += agg.total
	}

	s.CasePoints = Round3(s.CasePoints)
	s.CaseTotal = Round3(s.CaseTotal)
	return s
}

// ScaleProblemPoints converts aggregated case points into problem/contest points.
// A non-partial problem awards all or nothing.
func ScaleProblemPoints(casePoints, caseTotal, problemPoints float64, partial bool) float64 {
	if caseTotal <= 0 {
		return 0
	}
	subPoints := Round3(casePoints / caseTotal * problemPoints)
	if !partial && subPoints != problemPoints {
		return 0
	}
	return subPoints
}

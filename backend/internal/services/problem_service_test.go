package services

import (
	"math"
	"testing"
)

func TestScaleSubmissionPoints(t *testing.T) {
	tests := []struct {
		name          string
		casePoints    float64
		caseTotal     float64
		problemPoints float64
		partial       bool
		want          float64
	}{
		{"full score partial", 10, 10, 100, true, 100},
		{"full score non-partial", 10, 10, 100, false, 100},
		{"half score partial", 5, 10, 100, true, 50},
		// Non-partial problems are all-or-nothing.
		{"half score non-partial", 5, 10, 100, false, 0},
		{"zero score partial", 0, 10, 100, true, 0},
		// No test cases graded yet: avoid dividing by zero.
		{"no cases", 0, 0, 100, true, 0},
		{"rounds to 3 decimals", 1, 3, 100, true, 33.333},
	}

	for _, tt := range tests {
		got := ScaleSubmissionPoints(tt.casePoints, tt.caseTotal, tt.problemPoints, tt.partial)
		if math.Abs(got-tt.want) > 1e-6 {
			t.Errorf("%s: got %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestAcRateCalculation(t *testing.T) {
	// Mirrors the arithmetic in ProblemService.UpdateStats.
	acRate := func(ac, total int64) float64 {
		if total == 0 {
			return 0
		}
		return 100.0 * float64(ac) / float64(total)
	}

	if got := acRate(0, 0); got != 0 {
		t.Errorf("no submissions: got %v, want 0", got)
	}
	if got := acRate(5, 10); got != 50 {
		t.Errorf("half accepted: got %v, want 50", got)
	}
	if got := acRate(10, 10); got != 100 {
		t.Errorf("all accepted: got %v, want 100", got)
	}
}

func TestNullHelpers(t *testing.T) {
	if nullString("") != nil {
		t.Error("empty string should map to NULL")
	}
	if got := nullString("abc"); got == nil || *got != "abc" {
		t.Errorf("nullString(abc) = %v, want pointer to abc", got)
	}

	if derefF(nil) != 0 {
		t.Error("derefF(nil) should be 0")
	}
	f := 1.5
	if got := derefF(&f); got != 1.5 {
		t.Errorf("derefF(&1.5) = %v, want 1.5", got)
	}

	if derefB(nil) {
		t.Error("derefB(nil) should be false")
	}
	b := true
	if !derefB(&b) {
		t.Error("derefB(&true) should be true")
	}
}

func TestScaleSubmissionPointsMatchesSharedScoring(t *testing.T) {
	if got := ScaleSubmissionPoints(2, 3, 100, true); got != 66.667 {
		t.Errorf("ScaleSubmissionPoints = %v, want 66.667", got)
	}
	if got := ScaleSubmissionPoints(2, 3, 100, false); got != 0 {
		t.Errorf("non-partial ScaleSubmissionPoints = %v, want 0", got)
	}
}

package scoring

import (
	"math"
	"testing"
)

func almostEqual(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

func TestCalculatePerformancePoints_Empty(t *testing.T) {
	if got := CalculatePerformancePoints(nil); got != 0 {
		t.Fatalf("empty = %v, want 0", got)
	}
	if got := CalculatePerformancePoints([]float64{}); got != 0 {
		t.Fatalf("empty slice = %v, want 0", got)
	}
}

func TestCalculatePerformancePoints_SingleAndOrdering(t *testing.T) {
	// 1 problem worth 10 pts => 10 * 1 + 150 * (1 - 0.99) = 11.5
	got := CalculatePerformancePoints([]float64{10})
	if !almostEqual(got, 11.5, 1e-9) {
		t.Fatalf("single 10pt = %v, want 11.5", got)
	}

	// Unsorted vs sorted input must yield identical PP and not mutate input.
	in := []float64{5, 20, 10}
	inCopy := append([]float64(nil), in...)
	gotUnsorted := CalculatePerformancePoints(in)
	for i := range in {
		if in[i] != inCopy[i] {
			t.Fatalf("input slice mutated at %d", i)
		}
	}
	want := 20.0 + 10.0*0.95 + 5.0*0.95*0.95 + 150.0*(1.0-math.Pow(0.99, 3))
	if !almostEqual(gotUnsorted, want, 1e-9) {
		t.Fatalf("unsorted = %v, want %v", gotUnsorted, want)
	}
}

func TestCalculatePerformancePoints_Top100CapWithVolumeBonus(t *testing.T) {
	// 120 solved problems: 100 of 10 pts + 20 of 1 pt.
	pts := make([]float64, 0, 120)
	for i := 0; i < 20; i++ {
		pts = append(pts, 1)
	}
	for i := 0; i < 100; i++ {
		pts = append(pts, 10)
	}

	got := CalculatePerformancePoints(pts)
	// Weighted sum only includes the 100 x 10pt problems, while M=120 boosts bonus.
	weighted := 10.0 * (1.0 - math.Pow(0.95, 100)) / (1.0 - 0.95)
	bonus := 150.0 * (1.0 - math.Pow(0.99, 120))
	want := weighted + bonus
	if !almostEqual(got, want, 1e-6) {
		t.Fatalf("120 problems = %v, want %v", got, want)
	}
}

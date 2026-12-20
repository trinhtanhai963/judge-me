package auth

import (
	"math"
	"testing"
)

func TestPPDecayFormula(t *testing.T) {
	decay := 0.95
	points := []float64{100.0, 100.0, 100.0}
	var pp float64
	for i, p := range points {
		pp += math.Pow(decay, float64(i)) * p
	}
	// 100 * (1 + 0.95 + 0.95^2) = 100 * (1 + 0.95 + 0.9025) = 285.25
	expected := 285.25
	if math.Abs(pp-expected) > 1e-4 {
		t.Errorf("pp calculation = %f, want %f", pp, expected)
	}
}

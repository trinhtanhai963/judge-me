package scoring

import "testing"

func TestSummarizeCasesAndScale(t *testing.T) {
	// Batch with 10/10 and 0/10 MUST contribute min(10,0)=0 and max(10,10)=10 -> 0 points (not 50).
	cases := []CaseResult{
		{Points: 10, Total: 10, Batch: 1, Time: 0.1, Memory: 1024},
		{Points: 0, Total: 10, Batch: 1, Time: 0.2, Memory: 2048},
	}
	s := SummarizeCases(cases)
	if s.CasePoints != 0 || s.CaseTotal != 10 {
		t.Fatalf("batch summary got %v/%v, want 0/10", s.CasePoints, s.CaseTotal)
	}
	if pts := ScaleProblemPoints(s.CasePoints, s.CaseTotal, 100, true); pts != 0 {
		t.Fatalf("partial batch score got %v, want 0", pts)
	}
	if s.Time != 0.2 || Round3(s.TotalTime) != 0.3 || s.Memory != 2048 {
		t.Fatalf("unexpected time/mem summary: %+v", s)
	}

	// Mixed unbatched + batch: unbatched 5/5 + batch1 min(4,6)/max(10,10)=4/10 -> 9/15 = 60/100 partial, 0 non-partial.
	mixed := []CaseResult{
		{Points: 5, Total: 5, Batch: 0},
		{Points: 4, Total: 10, Batch: 2},
		{Points: 6, Total: 10, Batch: 2},
	}
	ms := SummarizeCases(mixed)
	if ms.CasePoints != 9 || ms.CaseTotal != 15 {
		t.Fatalf("mixed summary got %v/%v, want 9/15", ms.CasePoints, ms.CaseTotal)
	}
	if got := ScaleProblemPoints(ms.CasePoints, ms.CaseTotal, 100, true); got != 60 {
		t.Fatalf("partial mixed got %v, want 60", got)
	}
	if got := ScaleProblemPoints(ms.CasePoints, ms.CaseTotal, 100, false); got != 0 {
		t.Fatalf("non-partial mixed got %v, want 0", got)
	}

	// No cases -> 0/0 -> 0 points.
	empty := SummarizeCases(nil)
	if empty.CasePoints != 0 || empty.CaseTotal != 0 || ScaleProblemPoints(0, 0, 100, true) != 0 {
		t.Fatalf("empty summary failed: %+v", empty)
	}
}

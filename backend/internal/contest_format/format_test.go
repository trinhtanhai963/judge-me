package contest_format

import (
	"testing"
	"time"
)

func TestDefaultFormatCalculate(t *testing.T) {
	startTime := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	fmt := NewDefaultFormat()

	items := []ContestSubmissionItem{
		{ContestProblemID: 10, ProblemID: 1, SubmissionID: 101, Points: 50.0, Date: startTime.Add(10 * time.Minute), Status: "D", Result: "PAC"},
		{ContestProblemID: 10, ProblemID: 1, SubmissionID: 102, Points: 100.0, Date: startTime.Add(20 * time.Minute), Status: "D", Result: "AC"},
		{ContestProblemID: 20, ProblemID: 2, SubmissionID: 103, Points: 0.0, Date: startTime.Add(5 * time.Minute), Status: "D", Result: "WA"},
		{ContestProblemID: 20, ProblemID: 2, SubmissionID: 104, Points: 30.0, Date: startTime.Add(15 * time.Minute), Status: "D", Result: "PAC"},
	}

	summary := fmt.Calculate(CalcOptions{StartTime: startTime, Precision: 3}, items)

	if summary.Score != 130.0 {
		t.Errorf("Score = %v, want 130.0", summary.Score)
	}
	if summary.Cumtime != 2100.0 {
		t.Errorf("Cumtime = %v, want 2100.0", summary.Cumtime)
	}
	p1Res := summary.FormatData[10]
	if p1Res.Points != 100.0 || p1Res.Time != 1200.0 || p1Res.SubmissionID != 102 {
		t.Errorf("FormatData[10] = %+v", p1Res)
	}
	if _, wrong := summary.FormatData[1]; wrong {
		t.Error("FormatData must not be keyed by ProblemID")
	}
}

func TestRoundToPrecisionZero(t *testing.T) {
	if got := roundToPrecision(12.6, 0); got != 13 {
		t.Fatalf("roundToPrecision(12.6, 0) = %v, want 13", got)
	}
	if got := roundToPrecision(1.2345, -1); got != 1.235 {
		t.Fatalf("roundToPrecision(1.2345, -1) = %v, want 1.235", got)
	}
}

func TestVNOJFormatPenaltyAndFrozen(t *testing.T) {
	start := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	frozenAt := start.Add(60 * time.Minute)
	fmt := GetFormat("vnoj")

	items := []ContestSubmissionItem{
		// CE should NOT add penalty
		{ContestProblemID: 1, SubmissionID: 1, Points: 0, Date: start.Add(5 * time.Minute), Status: "CE", Result: "CE"},
		// WA adds 1 wrong try -> +300s when solved
		{ContestProblemID: 1, SubmissionID: 2, Points: 0, Date: start.Add(10 * time.Minute), Status: "D", Result: "WA"},
		// AC at +20m (1200s) -> cumtime = 1200 + 300 = 1500
		{ContestProblemID: 1, SubmissionID: 3, Points: 100, Date: start.Add(20 * time.Minute), Status: "D", Result: "AC"},
		// Problem 2 solved after freeze at +70m
		{ContestProblemID: 2, SubmissionID: 4, Points: 100, Date: start.Add(70 * time.Minute), Status: "D", Result: "AC"},
	}

	s := fmt.Calculate(CalcOptions{
		StartTime: start,
		FrozenAt:  &frozenAt,
		Precision: 2,
		Config:    map[string]any{"penalty": 5, "LSO": false},
		MaxPoints: map[int32]float64{1: 100, 2: 100},
	}, items)

	if s.Score != 200 || s.Cumtime != 5700 || s.Tiebreaker != 4200 {
		t.Fatalf("live summary = %+v", s)
	}
	if !s.HasFrozen || s.FrozenScore != 100 || s.FrozenCumtime != 1500 {
		t.Fatalf("frozen summary = %+v", s)
	}
	if s.FormatData[1].IsFrozen || !s.FormatData[2].IsFrozen || s.FormatData[2].Pending != 1 {
		t.Fatalf("freeze flags mismatch: p1=%+v p2=%+v", s.FormatData[1], s.FormatData[2])
	}
}

func TestICPCFormatCalculate(t *testing.T) {
	start := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	fmt := GetFormat("icpc")
	items := []ContestSubmissionItem{
		{ContestProblemID: 1, SubmissionID: 10, Points: 0, Date: start.Add(12 * time.Minute), Status: "D", Result: "WA"},
		{ContestProblemID: 1, SubmissionID: 11, Points: 1, Date: start.Add(25*time.Minute + 40*time.Second), Status: "D", Result: "AC"},
	}

	s := fmt.Calculate(CalcOptions{
		StartTime: start,
		Precision: 0,
		Config:    map[string]any{"penalty": 20},
	}, items)

	// 25 min + 20 penalty = 45 min; tries = 2
	if s.Score != 1 || s.Cumtime != 45 || s.Tiebreaker != 25 {
		t.Fatalf("ICPC summary = %+v", s)
	}
	if s.FormatData[1].Tries != 2 {
		t.Fatalf("ICPC tries = %d, want 2", s.FormatData[1].Tries)
	}
}

func TestICPCPrecisionAndFreeze(t *testing.T) {
	start := time.Unix(0, 0)
	freeze := start.Add(time.Minute)
	s := GetFormat("icpc").Calculate(CalcOptions{StartTime: start, FrozenAt: &freeze, MaxPoints: map[int32]float64{1: 100, 2: 100, 3: 100}}, []ContestSubmissionItem{
		{ContestProblemID: 1, SubmissionID: 1, Date: start, Points: 33.33, Result: "PAC"},
		{ContestProblemID: 2, SubmissionID: 2, Date: start, Points: 33.33, Result: "PAC"},
		{ContestProblemID: 3, SubmissionID: 3, Date: start.Add(59900 * time.Millisecond), Points: 99.6, Result: "PAC"},
		{ContestProblemID: 3, SubmissionID: 4, Date: freeze, Points: 100, Result: "AC"},
	})
	if s.Score != 167 || s.FrozenScore != 166 || s.FormatData[1].Points != 33.33 {
		t.Errorf("round only totals: live %v, frozen %v, cell %v", s.Score, s.FrozenScore, s.FormatData[1].Points)
	}
	cell := s.FormatData[3]
	if !cell.IsFrozen || cell.FrozenPoints != 99.6 || cell.FrozenTime != 59.9 || cell.FrozenSubmissionID != 3 || s.FrozenCumtime != 0 {
		t.Errorf("wrong pre-freeze result: %+v", cell)
	}
}

func TestICPCIdenticalTimestamps(t *testing.T) {
	start := time.Unix(0, 0)
	at := start.Add(59900 * time.Millisecond)
	s := GetFormat("icpc").Calculate(CalcOptions{StartTime: start}, []ContestSubmissionItem{
		{ContestProblemID: 1, SubmissionID: 3, Date: at, Points: 100, Result: "AC"},
		{ContestProblemID: 1, SubmissionID: 2, Date: at, Points: 100, Result: "AC"},
		{ContestProblemID: 1, SubmissionID: 1, Date: at, Result: "WA"},
	})
	if c := s.FormatData[1]; c.Time != 59.9 || c.SubmissionID != 2 || c.Tries != 2 || s.Cumtime != 20 || s.Tiebreaker != 0 {
		t.Fatalf("wrong first solve or penalty: %+v", s)
	}
}

func TestICPCZeroPointLinksLatestCountedAttempt(t *testing.T) {
	start := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	s := GetFormat("icpc").Calculate(CalcOptions{
		StartTime: start,
		Precision: 0,
		Config:    map[string]any{"penalty": 20},
	}, []ContestSubmissionItem{
		{ContestProblemID: 1, SubmissionID: 10, Points: 0, Date: start.Add(5 * time.Minute), Status: "CE", Result: "CE"},
		{ContestProblemID: 1, SubmissionID: 11, Points: 0, Date: start.Add(10 * time.Minute), Status: "D", Result: "WA"},
		{ContestProblemID: 1, SubmissionID: 12, Points: 0, Date: start.Add(15 * time.Minute), Status: "D", Result: "WA"},
	})
	cell := s.FormatData[1]
	if cell.Tries != 2 || cell.SubmissionID != 12 || cell.Time != 15*60 {
		t.Fatalf("got %+v, want tries=2 submission_id=12 time=900", cell)
	}
}

func TestIOI16FormatSubtaskMaxing(t *testing.T) {
	start := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	fmt := GetFormat("ioi16")
	items := []ContestSubmissionItem{
		{
			ContestProblemID: 1,
			SubmissionID:     1,
			Points:           40,
			Date:             start.Add(10 * time.Minute),
			Status:           "D",
			Result:           "PAC",
			BatchPoints:      map[int32]float64{1: 40, 2: 0},
		},
		{
			ContestProblemID: 1,
			SubmissionID:     2,
			Points:           60,
			Date:             start.Add(30 * time.Minute),
			Status:           "D",
			Result:           "PAC",
			BatchPoints:      map[int32]float64{1: 0, 2: 60},
		},
	}

	s := fmt.Calculate(CalcOptions{
		StartTime: start,
		Precision: 2,
		Config:    map[string]any{"cumtime": true},
	}, items)

	if s.Score != 100 {
		t.Fatalf("IOI Score = %v, want 100", s.Score)
	}
	if s.Cumtime != 1800 {
		t.Fatalf("IOI Cumtime = %v, want 1800", s.Cumtime)
	}
}

func TestAtCoderFormatCalculate(t *testing.T) {
	start := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	fmt := GetFormat("atcoder")
	items := []ContestSubmissionItem{
		{ContestProblemID: 1, SubmissionID: 1, Points: 100, Date: start.Add(10 * time.Minute), Status: "D", Result: "AC"},
		{ContestProblemID: 2, SubmissionID: 2, Points: 0, Date: start.Add(15 * time.Minute), Status: "D", Result: "WA"},
		{ContestProblemID: 2, SubmissionID: 3, Points: 200, Date: start.Add(25 * time.Minute), Status: "D", Result: "AC"},
	}

	s := fmt.Calculate(CalcOptions{
		StartTime: start,
		Precision: 0,
		Config:    map[string]any{"penalty": 5},
	}, items)

	// Score = 300, max AC = 25m (1500s) + 1 wrong * 5m (300s) = 1800s
	if s.Score != 300 || s.Cumtime != 1800 {
		t.Fatalf("AtCoder summary = %+v", s)
	}
}

func TestECOOAndLegacyIOIFormats(t *testing.T) {
	start := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	items := []ContestSubmissionItem{
		{ContestProblemID: 1, SubmissionID: 1, Points: 40, Date: start.Add(5 * time.Minute), Status: "D", Result: "PAC"},
		{ContestProblemID: 1, SubmissionID: 2, Points: 100, Date: start.Add(12 * time.Minute), Status: "D", Result: "AC"},
	}

	for _, name := range []string{"ecoo", "legacy_ioi"} {
		if !IsValidFormat(name) {
			t.Fatalf("%s must be registered", name)
		}
		f := GetFormat(name)
		s := f.Calculate(CalcOptions{StartTime: start, Precision: 0}, items)
		if s.Score != 100 || s.Cumtime != 0 {
			t.Errorf("%s summary = %+v, want score=100 cumtime=0", name, s)
		}
	}
}

func TestECOOEdgeCasesAndFreeze(t *testing.T) {
	start := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	end := start.Add(120 * time.Minute)
	frozenAt := start.Add(60 * time.Minute)
	f := GetFormat("ecoo")

	items := []ContestSubmissionItem{
		// Problem 1: CE ignored, first valid non-CE submission is AC -> gets first_ac_bonus (+10)
		// Remaining minutes = 120 - 20 = 100, time_bonus = 5 -> +20
		{ContestProblemID: 1, SubmissionID: 1, Points: 0, Date: start.Add(5 * time.Minute), Status: "CE", Result: "CE"},
		{ContestProblemID: 1, SubmissionID: 2, Points: 100, Date: start.Add(20 * time.Minute), Status: "D", Result: "AC"},
		// Problem 2: earlier 80 overwritten by later 50 (ECOO takes LAST non-CE submission)
		{ContestProblemID: 2, SubmissionID: 3, Points: 80, Date: start.Add(30 * time.Minute), Status: "D", Result: "PAC"},
		{ContestProblemID: 2, SubmissionID: 4, Points: 50, Date: start.Add(90 * time.Minute), Status: "D", Result: "PAC"},
	}

	s := f.Calculate(CalcOptions{
		StartTime: start,
		EndTime:   end,
		FrozenAt:  &frozenAt,
		Precision: 0,
		Config:    map[string]any{"cumtime": true, "first_ac_bonus": 10, "time_bonus": 5},
		MaxPoints: map[int32]float64{1: 100, 2: 100},
	}, items)

	// P1: 100 + 10 (first AC) + 20 (100/5) = 130
	// P2: 50 + 0 + 6 (30/5) = 56
	// Total live = 186, cumtime = (20 + 90) * 60 = 6600
	if s.Score != 186 {
		t.Fatalf("ECOO live score = %v, want 186 (fd=%+v)", s.Score, s.FormatData)
	}
	if s.Cumtime != 6600 {
		t.Fatalf("ECOO live cumtime = %v, want 6600", s.Cumtime)
	}
	if s.FormatData[1].Bonus != 30 || s.FormatData[2].Points != 50 || s.FormatData[2].Bonus != 6 {
		t.Fatalf("ECOO FormatData mismatch: %+v", s.FormatData)
	}
	// Frozen snapshot excludes P2 sub #4 (+90m), keeps P2 sub #3 (80 pts at +30m -> rem 90m -> +18)
	// Frozen score = 130 + 98 = 228, frozen cumtime = (20 + 30) * 60 = 3000
	if !s.HasFrozen || s.FrozenScore != 228 || s.FrozenCumtime != 3000 {
		t.Fatalf("ECOO frozen mismatch: score=%v cum=%v", s.FrozenScore, s.FrozenCumtime)
	}
	if s.FrozenFormatData[2].Points != 80 || s.FrozenFormatData[2].SubmissionID != 3 {
		t.Fatalf("ECOO FrozenFormatData must be separate from liveFD: %+v", s.FrozenFormatData)
	}
	if !s.FormatData[2].IsFrozen || s.FormatData[2].Pending != 1 || s.FormatData[1].IsFrozen {
		t.Fatalf("ECOO freeze flags wrong: p1=%+v p2=%+v", s.FormatData[1], s.FormatData[2])
	}
}

func TestLegacyIOIEdgeCasesAndFreeze(t *testing.T) {
	start := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	frozenAt := start.Add(60 * time.Minute)
	f := GetFormat("legacy_ioi")

	items := []ContestSubmissionItem{
		// Problem 1: best is 60 at +15m (tie at +25m should keep earlier +15m)
		{ContestProblemID: 1, SubmissionID: 1, Points: 60, Date: start.Add(15 * time.Minute), Status: "D", Result: "PAC"},
		{ContestProblemID: 1, SubmissionID: 2, Points: 60, Date: start.Add(25 * time.Minute), Status: "D", Result: "PAC"},
		{ContestProblemID: 1, SubmissionID: 3, Points: 20, Date: start.Add(40 * time.Minute), Status: "D", Result: "PAC"},
		// Problem 2: 0 before freeze, 100 after freeze at +80m
		{ContestProblemID: 2, SubmissionID: 4, Points: 0, Date: start.Add(30 * time.Minute), Status: "D", Result: "WA"},
		{ContestProblemID: 2, SubmissionID: 5, Points: 100, Date: start.Add(80 * time.Minute), Status: "D", Result: "AC"},
	}

	s := f.Calculate(CalcOptions{
		StartTime: start,
		FrozenAt:  &frozenAt,
		Precision: 2,
		Config:    map[string]any{"cumtime": false, "last_score_altering": true},
		MaxPoints: map[int32]float64{1: 100, 2: 100},
	}, items)

	// Live: score = 160, last_score_altering = max(900, 4800) = 4800, cumtime=false -> cumtime = tiebreaker = 4800
	if s.Score != 160 || s.Tiebreaker != 4800 || s.Cumtime != 4800 {
		t.Fatalf("LegacyIOI live mismatch: %+v", s)
	}
	if s.FormatData[1].SubmissionID != 1 || s.FormatData[1].Time != 900 || s.FormatData[1].Tries != 3 {
		t.Fatalf("LegacyIOI P1 mismatch: %+v", s.FormatData[1])
	}
	// Frozen: P1=60 (+15m=900s), P2=0 (0s)
	if !s.HasFrozen || s.FrozenScore != 60 || s.FrozenTiebreaker != 900 || s.FrozenCumtime != 900 {
		t.Fatalf("LegacyIOI frozen mismatch: score=%v tie=%v cum=%v", s.FrozenScore, s.FrozenTiebreaker, s.FrozenCumtime)
	}
	if s.FrozenFormatData[2].Points != 0 || s.FormatData[2].Points != 100 {
		t.Fatalf("LegacyIOI FrozenFormatData must not alias liveFD: frozen=%+v live=%+v", s.FrozenFormatData[2], s.FormatData[2])
	}
	if !s.FormatData[2].IsFrozen || s.FormatData[2].Pending != 1 {
		t.Fatalf("LegacyIOI freeze flags mismatch: p2=%+v", s.FormatData[2])
	}

	// With cumtime=true, sums non-zero problem times: 900 + 4800 = 5700
	s2 := f.Calculate(CalcOptions{
		StartTime: start,
		Precision: 2,
		Config:    map[string]any{"cumtime": true, "last_score_altering": true},
	}, items)
	if s2.Cumtime != 5700 || s2.Tiebreaker != 4800 {
		t.Fatalf("LegacyIOI cumtime=true mismatch: cum=%v tie=%v", s2.Cumtime, s2.Tiebreaker)
	}
}

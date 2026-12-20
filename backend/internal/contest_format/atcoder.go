package contest_format

import (
	"math"
	"time"
)

// AtCoderFormat ports vnoj/judge/contest_format/atcoder.py:
//   - Best submission per problem (earliest date on tie)
//   - Config: penalty (minutes per wrong try before best, default 5)
//   - cumtime = max(dt of scored problems) + total_penalty_seconds
//   - Tiebreaker = 0
type AtCoderFormat struct{}

func NewAtCoderFormat() ContestFormat { return &AtCoderFormat{} }

func (f *AtCoderFormat) Name() string { return "atcoder" }

func (f *AtCoderFormat) Calculate(opts CalcOptions, items []ContestSubmissionItem) Summary {
	penaltyMin := max(0, configInt(opts.Config, "penalty", 5))

	liveFD, liveScore, liveCum := computeAtCoderWindow(opts.StartTime, opts.Precision, penaltyMin, items, nil)
	summary := Summary{
		Score:      liveScore,
		Cumtime:    liveCum,
		Tiebreaker: 0,
		FormatData: liveFD,
	}

	if opts.FrozenAt != nil {
		frozenFD, frozenScore, frozenCum := computeAtCoderWindow(opts.StartTime, opts.Precision, penaltyMin, items, opts.FrozenAt)
		for cpID, liveRes := range liveFD {
			pending := countPendingAfter(items, cpID, *opts.FrozenAt)
			liveRes.Pending = pending
			if fr, ok := frozenFD[cpID]; ok {
				liveRes.FrozenPoints = fr.Points
				liveRes.FrozenTime = fr.Time
				liveRes.FrozenTries = fr.Tries
				liveRes.FrozenSubmissionID = fr.SubmissionID
				liveRes.FrozenIsPretest = fr.IsPretest
			}
			maxPts := opts.MaxPoints[cpID]
			if pending > 0 && !(maxPts > 0 && liveRes.FrozenPoints >= maxPts) {
				liveRes.IsFrozen = true
			}
			liveFD[cpID] = liveRes
		}
		summary.HasFrozen = true
		summary.FrozenScore = frozenScore
		summary.FrozenCumtime = frozenCum
		summary.FrozenTiebreaker = 0
		summary.FrozenFormatData = frozenFD
	}

	return summary
}

func computeAtCoderWindow(startTime time.Time, precision, penaltyMin int, items []ContestSubmissionItem, before *time.Time) (FormatData, float64, float64) {
	byProb := make(map[int32][]ContestSubmissionItem)
	for _, item := range items {
		if before != nil && !item.Date.Before(*before) {
			continue
		}
		byProb[item.ContestProblemID] = append(byProb[item.ContestProblemID], item)
	}

	var score, maxACSec, penaltySec float64
	formatData := make(FormatData)

	for cpID, subs := range byProb {
		best := subs[0]
		for _, s := range subs[1:] {
			if s.Points > best.Points || (s.Points == best.Points && s.Date.Before(best.Date)) {
				best = s
			}
		}

		dt := elapsedSeconds(startTime, best.Date)
		prev := 0
		if penaltyMin > 0 {
			for _, s := range subs {
				if !countsTowardPenalty(s) {
					continue
				}
				if best.Points > 0 {
					if !s.Date.After(best.Date) {
						prev++
					}
				} else {
					prev++
				}
			}
			if best.Points > 0 && prev > 0 {
				prev--
				penaltySec += float64(prev * penaltyMin * 60)
			}
		}

		if best.Points > 0 && dt > maxACSec {
			maxACSec = dt
		}

		rounded := roundToPrecision(best.Points, precision)
		score += rounded
		formatData[cpID] = ProblemResult{
			Points:       rounded,
			Time:         math.Round(dt),
			Tries:        prev,
			SubmissionID: best.SubmissionID,
			IsPretest:    best.IsPretested,
		}
	}

	totalCum := math.Max(0, maxACSec+penaltySec)
	return formatData, roundToPrecision(score, precision), math.Round(totalCum)
}

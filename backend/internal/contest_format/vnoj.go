package contest_format

import (
	"math"
	"time"
)

// VNOJFormat ports vnoj/judge/contest_format/vnoj.py:
//   - Best submission per problem (earliest date on tie)
//   - Config: penalty (minutes per wrong try before best, default 5), LSO (bool, default false)
//   - Tiebreaker = time of last score-altering submission
//   - Supports frozen scoreboard and pending submission counts
type VNOJFormat struct{}

func NewVNOJFormat() ContestFormat { return &VNOJFormat{} }

func (f *VNOJFormat) Name() string { return "vnoj" }

func (f *VNOJFormat) Calculate(opts CalcOptions, items []ContestSubmissionItem) Summary {
	penaltyMin := max(0, configInt(opts.Config, "penalty", 5))
	lso := configBool(opts.Config, "LSO", false)

	liveFD, liveScore, liveCum, liveTie := computeVNOJWindow(opts.StartTime, opts.Precision, penaltyMin, lso, items, nil)
	summary := Summary{
		Score:      liveScore,
		Cumtime:    liveCum,
		Tiebreaker: liveTie,
		FormatData: liveFD,
	}

	if opts.FrozenAt != nil {
		frozenFD, frozenScore, frozenCum, frozenTie := computeVNOJWindow(opts.StartTime, opts.Precision, penaltyMin, lso, items, opts.FrozenAt)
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
		summary.FrozenTiebreaker = frozenTie
		summary.FrozenFormatData = frozenFD
	}

	return summary
}

func computeVNOJWindow(startTime time.Time, precision, penaltyMin int, lso bool, items []ContestSubmissionItem, before *time.Time) (FormatData, float64, float64, float64) {
	byProb := make(map[int32][]ContestSubmissionItem)
	for _, item := range items {
		if before != nil && !item.Date.Before(*before) {
			continue
		}
		byProb[item.ContestProblemID] = append(byProb[item.ContestProblemID], item)
	}

	var score, cumtime, last, penaltySec float64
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

		if best.Points > 0 {
			cumtime += dt
			if dt > last {
				last = dt
			}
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

	baseCum := cumtime
	if lso {
		baseCum = last
	}
	totalCum := math.Max(0, baseCum+penaltySec)

	return formatData, roundToPrecision(score, precision), math.Round(totalCum), math.Round(last)
}

package contest_format

import (
	"math"
	"time"
)

// ICPCFormat ports vnoj/judge/contest_format/icpc.py:
//   - Config: penalty (minutes per wrong submission before first max score, default 20)
//   - Time is measured in whole minutes (floor(dt / 60)) for cumtime & tiebreaker
//   - Stores both tries and frozen_* fields
type ICPCFormat struct{}

func NewICPCFormat() ContestFormat { return &ICPCFormat{} }

func (f *ICPCFormat) Name() string { return "icpc" }

func (f *ICPCFormat) Calculate(opts CalcOptions, items []ContestSubmissionItem) Summary {
	penaltyMin := max(0, configInt(opts.Config, "penalty", 20))

	liveFD, liveScore, liveCum, liveTie := computeICPCWindow(opts.StartTime, opts.Precision, penaltyMin, items, nil)
	summary := Summary{
		Score:      liveScore,
		Cumtime:    liveCum,
		Tiebreaker: liveTie,
		FormatData: liveFD,
	}

	if opts.FrozenAt != nil {
		frozenFD, frozenScore, frozenCum, frozenTie := computeICPCWindow(opts.StartTime, opts.Precision, penaltyMin, items, opts.FrozenAt)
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
			// In ICPC, a problem freezes if any submission (scoring or pending)
			// occurred at/after frozenAt and it was not already solved before freeze.
			maxPts := opts.MaxPoints[cpID]
			solvedBeforeFreeze := maxPts > 0 && liveRes.FrozenPoints >= maxPts
			if !solvedBeforeFreeze && hasActivityAtOrAfter(items, cpID, *opts.FrozenAt) {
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

func hasActivityAtOrAfter(items []ContestSubmissionItem, cpID int32, frozenAt time.Time) bool {
	for _, item := range items {
		if item.ContestProblemID == cpID && !item.Date.Before(frozenAt) {
			return true
		}
	}
	return false
}

func submittedBefore(a, b ContestSubmissionItem) bool {
	return a.Date.Before(b.Date) || (a.Date.Equal(b.Date) && a.SubmissionID < b.SubmissionID)
}

func computeICPCWindow(startTime time.Time, precision, penaltyMin int, items []ContestSubmissionItem, before *time.Time) (FormatData, float64, float64, float64) {
	byProb := make(map[int32][]ContestSubmissionItem)
	for _, item := range items {
		if before != nil && !item.Date.Before(*before) {
			continue
		}
		byProb[item.ContestProblemID] = append(byProb[item.ContestProblemID], item)
	}

	var score float64
	var cumMinutes, lastMinute, penaltyMinutes int
	formatData := make(FormatData)

	for cpID, subs := range byProb {
		best := subs[0]
		for _, s := range subs[1:] {
			if s.Points > best.Points || (s.Points == best.Points && submittedBefore(s, best)) {
				best = s
			}
		}
		if best.Points <= 0 {
			// Match VNOJ icpc.py: for a 0-point cell, point to the latest counted
			// failed submission rather than an earlier CE/IE.
			found := false
			for _, s := range subs {
				if !countsTowardPenalty(s) {
					continue
				}
				if !found || submittedBefore(best, s) {
					best = s
					found = true
				}
			}
		}

		dtSec := elapsedSeconds(startTime, best.Date)
		dtMin := int(math.Floor(dtSec / 60.0))

		tries := 0
		if penaltyMin > 0 {
			for _, s := range subs {
				if !countsTowardPenalty(s) {
					continue
				}
				if best.Points <= 0 || !submittedBefore(best, s) {
					tries++
				}
			}
			if best.Points > 0 && tries > 0 {
				penaltyMinutes += (tries - 1) * penaltyMin
			}
		}

		if best.Points > 0 {
			cumMinutes += dtMin
			if dtMin > lastMinute {
				lastMinute = dtMin
			}
		}

		score += best.Points
		formatData[cpID] = ProblemResult{
			Points:       best.Points,
			Time:         dtSec,
			Tries:        tries,
			SubmissionID: best.SubmissionID,
			IsPretest:    best.IsPretested,
		}
	}

	totalCum := max(0, cumMinutes+penaltyMinutes)
	return formatData, roundToPrecision(score, precision), float64(totalCum), float64(lastMinute)
}

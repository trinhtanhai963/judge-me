package contest_format

import (
	"math"
	"time"
)

// LegacyIOIFormat ports vnoj/judge/contest_format/legacy_ioi.py:
//   - Takes the maximum total score across submissions per problem (earliest
//     submission achieving that score wins ties), rather than subtask-by-subtask
//     maxing used in ioi16.
//   - Config:
//   - cumtime (bool, default false): sum elapsed time across problems with score > 0.
//   - last_score_altering (bool, default false): track max elapsed time across
//     best submissions with score > 0 as tiebreaker (and as cumtime when cumtime=false).
type LegacyIOIFormat struct{}

func NewLegacyIOIFormat() ContestFormat { return &LegacyIOIFormat{} }

func (f *LegacyIOIFormat) Name() string { return "legacy_ioi" }

func (f *LegacyIOIFormat) Calculate(opts CalcOptions, items []ContestSubmissionItem) Summary {
	liveFD, liveScore, liveCum, liveTie := computeLegacyIOIWindow(opts, items, nil)
	summary := Summary{
		Score:      liveScore,
		Cumtime:    liveCum,
		Tiebreaker: liveTie,
		FormatData: liveFD,
	}
	if opts.FrozenAt != nil {
		frozenFD, frozenScore, frozenCum, frozenTie := computeLegacyIOIWindow(opts, items, opts.FrozenAt)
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

func computeLegacyIOIWindow(opts CalcOptions, items []ContestSubmissionItem, before *time.Time) (FormatData, float64, float64, float64) {
	useCumtime := configBool(opts.Config, "cumtime", false)
	lastScoreAltering := configBool(opts.Config, "last_score_altering", false)

	type bestSub struct {
		points    float64
		date      time.Time
		subID     int32
		isPretest bool
	}
	bests := make(map[int32]bestSub)
	tries := make(map[int32]int)

	for _, item := range items {
		if before != nil && !item.Date.Before(*before) {
			continue
		}
		if countsTowardPenalty(item) {
			tries[item.ContestProblemID]++
		}
		curr, exists := bests[item.ContestProblemID]
		if !exists || item.Points > curr.points ||
			(item.Points == curr.points && (item.Date.Before(curr.date) || (item.Date.Equal(curr.date) && item.SubmissionID < curr.subID))) {
			bests[item.ContestProblemID] = bestSub{
				points:    item.Points,
				date:      item.Date,
				subID:     item.SubmissionID,
				isPretest: item.IsPretested,
			}
		}
	}

	var totalScore, cumtime, lastSubTime float64
	fd := make(FormatData, len(bests))
	for cpID, b := range bests {
		dt := 0.0
		if b.points > 0 {
			dt = elapsedSeconds(opts.StartTime, b.date)
			if lastScoreAltering && dt > lastSubTime {
				lastSubTime = dt
			}
			if useCumtime {
				cumtime += dt
			}
		}
		totalScore += b.points
		fd[cpID] = ProblemResult{
			Points:       roundToPrecision(b.points, opts.Precision),
			Time:         math.Round(dt),
			Tries:        tries[cpID],
			SubmissionID: b.subID,
			IsPretest:    b.isPretest,
		}
	}

	finalCum := lastSubTime
	if useCumtime {
		if cumtime < 0 {
			cumtime = 0
		}
		finalCum = cumtime
	}
	return fd, roundToPrecision(totalScore, opts.Precision), math.Round(finalCum), math.Round(lastSubTime)
}

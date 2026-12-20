package contest_format

import (
	"math"
	"time"
)

// ECOOFormat ports vnoj/judge/contest_format/ecoo.py:
//   - Uses the LAST non-IE/CE submission per problem (if multiple share the exact
//     same timestamp, keeps the highest points among them).
//   - Config:
//   - cumtime (bool, default false): sum elapsed time across all attempted problems.
//   - first_ac_bonus (int, default 10): bonus for full score on the first non-IE/CE submission.
//   - time_bonus (int, default 5): 1 bonus point per N minutes remaining before EndTime (0 disables).
type ECOOFormat struct{}

func NewECOOFormat() ContestFormat { return &ECOOFormat{} }

func (f *ECOOFormat) Name() string { return "ecoo" }

func (f *ECOOFormat) Calculate(opts CalcOptions, items []ContestSubmissionItem) Summary {
	liveFD, liveScore, liveCum := computeECOOWindow(opts, items, nil)
	summary := Summary{
		Score:      liveScore,
		Cumtime:    liveCum,
		Tiebreaker: 0,
		FormatData: liveFD,
	}
	if opts.FrozenAt != nil {
		frozenFD, frozenScore, frozenCum := computeECOOWindow(opts, items, opts.FrozenAt)
		for cpID, liveRes := range liveFD {
			pending := countPendingAfter(items, cpID, *opts.FrozenAt)
			liveRes.Pending = pending
			if fr, ok := frozenFD[cpID]; ok {
				liveRes.FrozenPoints = fr.Points + fr.Bonus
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

func computeECOOWindow(opts CalcOptions, items []ContestSubmissionItem, before *time.Time) (FormatData, float64, float64) {
	useCumtime := configBool(opts.Config, "cumtime", false)
	firstACBonus := configInt(opts.Config, "first_ac_bonus", 10)
	if firstACBonus < 0 {
		firstACBonus = 0
	}
	timeBonus := configInt(opts.Config, "time_bonus", 5)
	if timeBonus < 0 {
		timeBonus = 0
	}

	type lastSub struct {
		points    float64
		date      time.Time
		subID     int32
		isPretest bool
	}
	counts := make(map[int32]int)
	lasts := make(map[int32]lastSub)

	for _, item := range items {
		if before != nil && !item.Date.Before(*before) {
			continue
		}
		if !countsTowardPenalty(item) {
			continue
		}
		counts[item.ContestProblemID]++
		curr, exists := lasts[item.ContestProblemID]
		if !exists || item.Date.After(curr.date) ||
			(item.Date.Equal(curr.date) && (item.Points > curr.points || (item.Points == curr.points && item.SubmissionID > curr.subID))) {
			lasts[item.ContestProblemID] = lastSub{
				points:    item.Points,
				date:      item.Date,
				subID:     item.SubmissionID,
				isPretest: item.IsPretested,
			}
		}
	}

	var totalScore, cumtime float64
	fd := make(FormatData, len(lasts))
	for cpID, last := range lasts {
		dt := elapsedSeconds(opts.StartTime, last.date)
		subCnt := counts[cpID]
		bonus := 0.0
		if last.points > 0 {
			maxPts := opts.MaxPoints[cpID]
			if subCnt == 1 && maxPts > 0 && last.points >= maxPts {
				bonus += float64(firstACBonus)
			}
			if timeBonus > 0 && !opts.EndTime.IsZero() && last.date.Before(opts.EndTime) {
				remMin := math.Floor(opts.EndTime.Sub(last.date).Seconds() / 60.0)
				bonus += math.Floor(remMin / float64(timeBonus))
			}
		}
		roundedPts := roundToPrecision(last.points, opts.Precision)
		roundedBonus := roundToPrecision(bonus, opts.Precision)
		totalScore += last.points + bonus
		if useCumtime {
			cumtime += dt
		}
		fd[cpID] = ProblemResult{
			Points:       roundedPts,
			Bonus:        roundedBonus,
			Time:         math.Round(dt),
			Tries:        subCnt,
			SubmissionID: last.subID,
			IsPretest:    last.isPretest,
		}
	}

	if cumtime < 0 {
		cumtime = 0
	}
	return fd, roundToPrecision(totalScore, opts.Precision), math.Round(cumtime)
}

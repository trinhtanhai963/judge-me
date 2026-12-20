package contest_format

import (
	"math"
	"time"
)

// IOIFormat ports vnoj/judge/contest_format/ioi.py (ioi16):
//   - Takes the maximum score achieved per batch/subtask across all completed
//     (status == 'D') submissions and sums them per problem.
//   - Config: cumtime (bool, default false).
type IOIFormat struct{}

func NewIOIFormat() ContestFormat { return &IOIFormat{} }

func (f *IOIFormat) Name() string { return "ioi16" }

func (f *IOIFormat) Calculate(opts CalcOptions, items []ContestSubmissionItem) Summary {
	useCumtime := configBool(opts.Config, "cumtime", false)

	liveFD, liveScore, liveCum := computeIOIWindow(opts.StartTime, opts.Precision, useCumtime, items, nil)
	summary := Summary{
		Score:      liveScore,
		Cumtime:    liveCum,
		Tiebreaker: 0,
		FormatData: liveFD,
	}

	if opts.FrozenAt != nil {
		frozenFD, frozenScore, frozenCum := computeIOIWindow(opts.StartTime, opts.Precision, useCumtime, items, opts.FrozenAt)
		for cpID, liveRes := range liveFD {
			pending := countPendingAfter(items, cpID, *opts.FrozenAt)
			liveRes.Pending = pending
			if fr, ok := frozenFD[cpID]; ok {
				liveRes.FrozenPoints = fr.Points
				liveRes.FrozenTime = fr.Time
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

func computeIOIWindow(startTime time.Time, precision int, useCumtime bool, items []ContestSubmissionItem, before *time.Time) (FormatData, float64, float64) {
	type batchBest struct {
		points    float64
		date      time.Time
		subID     int32
		isPretest bool
	}
	// prob -> batch -> best
	probBatches := make(map[int32]map[int32]batchBest)
	latestSub := make(map[int32]ContestSubmissionItem)

	for _, item := range items {
		if before != nil && !item.Date.Before(*before) {
			continue
		}
		if item.Status != "" && item.Status != "D" {
			continue
		}

		batches, ok := probBatches[item.ContestProblemID]
		if !ok {
			batches = make(map[int32]batchBest)
			probBatches[item.ContestProblemID] = batches
		}

		subBatches := item.BatchPoints
		if len(subBatches) == 0 {
			subBatches = map[int32]float64{0: item.Points}
		}

		for batchID, pts := range subBatches {
			curr, exists := batches[batchID]
			if !exists || pts > curr.points || (pts == curr.points && item.Date.Before(curr.date)) {
				batches[batchID] = batchBest{
					points:    pts,
					date:      item.Date,
					subID:     item.SubmissionID,
					isPretest: item.IsPretested,
				}
			}
		}

		prevLatest, hasLatest := latestSub[item.ContestProblemID]
		if !hasLatest || item.Points > prevLatest.Points || (item.Points == prevLatest.Points && item.Date.After(prevLatest.Date)) {
			latestSub[item.ContestProblemID] = item
		}
	}

	var totalScore, totalCumtime float64
	formatData := make(FormatData)

	for cpID, batches := range probBatches {
		var probPoints, maxDT float64
		var refSubID int32
		var refPretest bool
		for _, b := range batches {
			probPoints += b.points
			if useCumtime {
				dt := elapsedSeconds(startTime, b.date)
				if dt > maxDT {
					maxDT = dt
				}
			}
		}
		if ls, ok := latestSub[cpID]; ok {
			refSubID = ls.SubmissionID
			refPretest = ls.IsPretested
		}
		rounded := roundToPrecision(probPoints, precision)
		totalScore += rounded
		if useCumtime && rounded > 0 {
			totalCumtime += maxDT
		}
		formatData[cpID] = ProblemResult{
			Points:       rounded,
			Time:         math.Round(maxDT),
			SubmissionID: refSubID,
			IsPretest:    refPretest,
		}
	}

	return formatData, roundToPrecision(totalScore, precision), math.Round(totalCumtime)
}

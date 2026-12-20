package contest_format

import (
	"encoding/json"
	"math"
	"time"
)

// ProblemResult holds calculated points, elapsed time, tries, and freeze metadata
// for one problem in a participation's format_data JSONB.
type ProblemResult struct {
	Points       float64 `json:"points"`
	Bonus        float64 `json:"bonus,omitempty"`
	Time         float64 `json:"time"`
	Tries        int     `json:"tries,omitempty"`
	Pending      int     `json:"pending,omitempty"`
	SubmissionID int32   `json:"submission_id,omitempty"`
	IsPretest    bool    `json:"is_pretest,omitempty"`
	IsFrozen     bool    `json:"is_frozen,omitempty"`

	// Frozen snapshot fields stored inside format_data when frozen_last_minutes > 0.
	FrozenPoints       float64 `json:"frozen_points,omitempty"`
	FrozenTime         float64 `json:"frozen_time,omitempty"`
	FrozenTries        int     `json:"frozen_tries,omitempty"`
	FrozenSubmissionID int32   `json:"frozen_submission_id,omitempty"`
	FrozenIsPretest    bool    `json:"frozen_is_pretest,omitempty"`
}

// FormatData maps contest_problem_id to its result.
type FormatData map[int32]ProblemResult

// Summary contains calculated totals (both live and frozen) for a participation.
type Summary struct {
	Score      float64
	Cumtime    float64
	Tiebreaker float64
	FormatData FormatData

	HasFrozen        bool
	FrozenScore      float64
	FrozenCumtime    float64
	FrozenTiebreaker float64
	FrozenFormatData FormatData
}

// ContestSubmissionItem abstracts submission data for format processing.
type ContestSubmissionItem struct {
	ContestProblemID int32
	ProblemID        int32
	SubmissionID     int32
	Points           float64
	Date             time.Time
	Status           string
	Result           string
	IsPretested      bool
	// BatchPoints maps batch number -> scaled points for IOI subtask scoring.
	BatchPoints map[int32]float64
}

// CalcOptions configures a ContestFormat calculation pass.
type CalcOptions struct {
	StartTime time.Time
	EndTime   time.Time
	FrozenAt  *time.Time
	Precision int
	Config    map[string]any
	// MaxPoints maps contest_problem_id -> full contest points.
	MaxPoints map[int32]float64
}

// ContestFormat defines the contract for contest scoring format calculators.
type ContestFormat interface {
	Name() string
	Calculate(opts CalcOptions, items []ContestSubmissionItem) Summary
}

// DefaultFormat implements the standard DMOJ/VNOJ default contest format:
//   - Best points per problem
//   - Cumulative time = sum of (submission.date - start_time) for all problems with points > 0
//   - Tiebreaker = 0
type DefaultFormat struct{}

func NewDefaultFormat() ContestFormat {
	return &DefaultFormat{}
}

func (f *DefaultFormat) Name() string { return "default" }

func (f *DefaultFormat) Calculate(opts CalcOptions, items []ContestSubmissionItem) Summary {
	liveFD, liveScore, liveCum := computeDefaultWindow(opts.StartTime, opts.Precision, items, nil)
	summary := Summary{
		Score:      liveScore,
		Cumtime:    liveCum,
		Tiebreaker: 0,
		FormatData: liveFD,
	}

	if opts.FrozenAt != nil {
		frozenFD, frozenScore, frozenCum := computeDefaultWindow(opts.StartTime, opts.Precision, items, opts.FrozenAt)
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

func computeDefaultWindow(startTime time.Time, precision int, items []ContestSubmissionItem, before *time.Time) (FormatData, float64, float64) {
	type bestSub struct {
		points    float64
		date      time.Time
		subID     int32
		isPretest bool
	}
	bests := make(map[int32]bestSub)

	for _, item := range items {
		if before != nil && !item.Date.Before(*before) {
			continue
		}
		curr, exists := bests[item.ContestProblemID]
		if !exists || item.Points > curr.points || (item.Points == curr.points && item.Date.Before(curr.date)) {
			bests[item.ContestProblemID] = bestSub{
				points:    item.Points,
				date:      item.Date,
				subID:     item.SubmissionID,
				isPretest: item.IsPretested,
			}
		}
	}

	var totalScore, cumtime float64
	formatData := make(FormatData)
	for contestProblemID, b := range bests {
		dt := elapsedSeconds(startTime, b.date)
		if b.points > 0 {
			cumtime += dt
		}
		roundedPoints := roundToPrecision(b.points, precision)
		totalScore += roundedPoints
		formatData[contestProblemID] = ProblemResult{
			Points:       roundedPoints,
			Time:         math.Round(dt),
			SubmissionID: b.subID,
			IsPretest:    b.isPretest,
		}
	}

	return formatData, roundToPrecision(totalScore, precision), math.Round(cumtime)
}

func elapsedSeconds(startTime, at time.Time) float64 {
	if at.IsZero() || !at.After(startTime) {
		return 0
	}
	return at.Sub(startTime).Seconds()
}

func countsTowardPenalty(item ContestSubmissionItem) bool {
	if item.Result == "" {
		return false
	}
	return item.Result != "IE" && item.Result != "CE"
}

func countPendingAfter(items []ContestSubmissionItem, contestProblemID int32, frozenAt time.Time) int {
	n := 0
	for _, item := range items {
		if item.ContestProblemID == contestProblemID && !item.Date.Before(frozenAt) && countsTowardPenalty(item) {
			n++
		}
	}
	return n
}

func configInt(cfg map[string]any, key string, def int) int {
	if cfg == nil {
		return def
	}
	v, ok := cfg[key]
	if !ok || v == nil {
		return def
	}
	switch n := v.(type) {
	case int:
		return n
	case int32:
		return int(n)
	case int64:
		return int(n)
	case float64:
		return int(n)
	default:
		return def
	}
}

func configBool(cfg map[string]any, key string, def bool) bool {
	if cfg == nil {
		return def
	}
	v, ok := cfg[key]
	if !ok || v == nil {
		return def
	}
	b, ok := v.(bool)
	if !ok {
		return def
	}
	return b
}

func roundToPrecision(val float64, precision int) float64 {
	if precision < 0 {
		precision = 3
	}
	scale := math.Pow(10, float64(precision))
	return math.Round(val*scale) / scale
}

// ParseFormatData unmarshals JSONB format_data from DB.
func ParseFormatData(raw []byte) FormatData {
	if len(raw) == 0 {
		return make(FormatData)
	}
	var res FormatData
	if err := json.Unmarshal(raw, &res); err != nil {
		return make(FormatData)
	}
	return res
}

// FormatDataToJSON marshals FormatData to JSON bytes.
func FormatDataToJSON(fd FormatData) ([]byte, error) {
	if fd == nil {
		fd = make(FormatData)
	}
	return json.Marshal(fd)
}

var registry = map[string]ContestFormat{
	"default":    NewDefaultFormat(),
	"vnoj":       NewVNOJFormat(),
	"icpc":       NewICPCFormat(),
	"ioi":        NewIOIFormat(),
	"ioi16":      NewIOIFormat(),
	"legacy_ioi": NewLegacyIOIFormat(),
	"ecoo":       NewECOOFormat(),
	"atcoder":    NewAtCoderFormat(),
}

// GetFormat returns the registered format or falls back to "default".
func GetFormat(name string) ContestFormat {
	if fmt, ok := registry[name]; ok {
		return fmt
	}
	return registry["default"]
}

// IsValidFormat reports whether name is a supported contest format.
func IsValidFormat(name string) bool {
	_, ok := registry[name]
	return ok
}

package services

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"sort"

	"vnoj-refresh/internal/repositories"
	"vnoj-refresh/pkg/scoring"
)

type ProblemService struct {
	repo   *repositories.Queries
	logger *slog.Logger
}

func NewProblemService(repo *repositories.Queries, logger *slog.Logger) *ProblemService {
	return &ProblemService{repo: repo, logger: logger}
}

// ProblemFilter narrows a problem listing. Zero values mean "no filter".
type ProblemFilter struct {
	GroupID   *int32
	TypeID    *int32
	Search    string
	IsPublic  *bool
	MinPoints  *float64
	MaxPoints  *float64
	HideSolved bool
	Limit      int32
	Offset     int32
}

// GetVisibleProblems lists problems the user may see. Visibility mirrors
// Django's Problem.get_visible_problems(): public non-org problems, org-private
// problems for members, plus anything the user authors, curates, or tests.
// Staff see everything.
func (s *ProblemService) GetVisibleProblems(ctx context.Context, userID int32, isStaff bool, f ProblemFilter) ([]repositories.ListVisibleProblemsRow, int64, error) {
	isPublic := sql.NullBool{}
	if f.IsPublic != nil {
		isPublic = sql.NullBool{Bool: *f.IsPublic, Valid: true}
	}

	params := repositories.ListVisibleProblemsParams{
		IsStaff:    isStaff,
		UserID:     userID,
		GroupID:    f.GroupID,
		TypeID:     f.TypeID,
		Search:     nullString(f.Search),
		IsPublic:   isPublic,
		MinPoints:  f.MinPoints,
		MaxPoints:  f.MaxPoints,
		HideSolved: f.HideSolved,
		Lim:        f.Limit,
		Off:        f.Offset,
	}

	problems, err := s.repo.ListVisibleProblems(ctx, params)
	if err != nil {
		return nil, 0, fmt.Errorf("list visible problems: %w", err)
	}

	total, err := s.repo.CountVisibleProblems(ctx, repositories.CountVisibleProblemsParams{
		IsStaff:    params.IsStaff,
		UserID:     params.UserID,
		GroupID:    params.GroupID,
		TypeID:     params.TypeID,
		Search:     params.Search,
		IsPublic:   params.IsPublic,
		MinPoints:  params.MinPoints,
		MaxPoints:  params.MaxPoints,
		HideSolved: params.HideSolved,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("count visible problems: %w", err)
	}

	return problems, total, nil
}

// UpdateStats recomputes user_count (distinct users with an AC) and ac_rate.
// Unlisted users are excluded so bot/test accounts don't skew the numbers.
func (s *ProblemService) UpdateStats(ctx context.Context, problemID int32) error {
	stats, err := s.repo.ComputeProblemStats(ctx, problemID)
	if err != nil {
		return fmt.Errorf("compute problem stats: %w", err)
	}

	acRate := 0.0
	if stats.TotalSubmissions > 0 {
		acRate = 100.0 * float64(stats.AcSubmissions) / float64(stats.TotalSubmissions)
	}

	if err := s.repo.UpdateProblemStats(ctx, repositories.UpdateProblemStatsParams{
		ID:        problemID,
		UserCount: ptrInt32(int32(stats.AcUsers)),
		AcRate:    ptrFloat64(acRate),
	}); err != nil {
		return fmt.Errorf("update problem stats: %w", err)
	}

	s.logger.Info("Updated problem stats",
		"problem_id", problemID, "ac_users", stats.AcUsers, "ac_rate", acRate)
	return nil
}

// DefaultRescoreBatchSize bounds memory and lock duration per rescore batch.
const DefaultRescoreBatchSize = 500

// RescoreResult summarizes a single batched rescore run and exposes LastID so
// interrupted callers can resume from afterID = LastID.
type RescoreResult struct {
	Updated int
	Failed  int
	LastID  int32
	Done    bool
}

// RescoreBatch recomputes points for up to batchSize graded submissions with
// ID > afterID, sorted ascending by ID. Per-row errors are counted and logged
// without stopping the rest of the batch.
func (s *ProblemService) RescoreBatch(ctx context.Context, problemID int32, afterID int32, batchSize int) (RescoreResult, error) {
	if batchSize <= 0 {
		batchSize = DefaultRescoreBatchSize
	}
	problem, err := s.repo.GetProblemByID(ctx, problemID)
	if err != nil {
		return RescoreResult{}, fmt.Errorf("load problem: %w", err)
	}

	subs, err := s.repo.ListProblemSubmissionsForRescore(ctx, problemID)
	if err != nil {
		return RescoreResult{}, fmt.Errorf("list submissions: %w", err)
	}

	sort.Slice(subs, func(i, j int) bool { return subs[i].ID < subs[j].ID })

	var pending []repositories.ListProblemSubmissionsForRescoreRow
	for _, sub := range subs {
		if sub.ID > afterID {
			pending = append(pending, sub)
		}
	}

	res := RescoreResult{LastID: afterID, Done: len(pending) <= batchSize}
	if len(pending) > batchSize {
		pending = pending[:batchSize]
	}

	for _, sub := range pending {
		res.LastID = sub.ID
		points := ScaleSubmissionPoints(
			derefF(sub.CasePoints), derefF(sub.CaseTotal),
			problem.Points, derefB(problem.Partial),
		)
		if err := s.repo.RescoreSubmission(ctx, repositories.RescoreSubmissionParams{
			ID:     sub.ID,
			Points: ptrFloat64(points),
		}); err != nil {
			res.Failed++
			if s.logger != nil {
				s.logger.Error("Failed to rescore submission", "submission_id", sub.ID, "error", err)
			}
			continue
		}
		res.Updated++
	}
	return res, nil
}

// Rescore recomputes every graded submission's points in batches after the
// problem's point value or partial flag changed. Case points are kept as-is;
// only the scaled submission points are rewritten.
func (s *ProblemService) Rescore(ctx context.Context, problemID int32) (int, error) {
	updated := 0
	failed := 0
	var afterID int32
	for {
		batch, err := s.RescoreBatch(ctx, problemID, afterID, DefaultRescoreBatchSize)
		if err != nil {
			return updated, err
		}
		updated += batch.Updated
		failed += batch.Failed
		afterID = batch.LastID
		if batch.Done || batch.LastID == 0 {
			break
		}
	}

	if s.logger != nil {
		s.logger.Info("Rescored problem", "problem_id", problemID, "submissions", updated, "failed", failed)
	}
	if failed > 0 {
		return updated, fmt.Errorf("rescore completed with %d failed submissions", failed)
	}
	return updated, nil
}

// ScaleSubmissionPoints converts case points into submission points using the
// shared scoring logic. A non-partial problem is all-or-nothing.
func ScaleSubmissionPoints(casePoints, caseTotal, problemPoints float64, partial bool) float64 {
	return scoring.ScaleProblemPoints(casePoints, caseTotal, problemPoints, partial)
}

// nullString maps an empty string to NULL (empty search filter means "no filter").
func nullString(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

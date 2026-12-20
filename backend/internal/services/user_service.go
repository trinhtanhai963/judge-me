package services

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"time"

	"vnoj-refresh/internal/repositories"
	"vnoj-refresh/pkg/scoring"
)

type UserService struct {
	repo   *repositories.Queries
	db     *sql.DB
	logger *slog.Logger
}

func NewUserService(repo *repositories.Queries, logger *slog.Logger) *UserService {
	return &UserService{repo: repo, logger: logger}
}

// SetDB attaches a *sql.DB handle used to refresh organization performance points.
func (s *UserService) SetDB(db *sql.DB) {
	s.db = db
}

// CalculatePoints recalculates a user's performance points using the DMOJ/VNOJ
// weighted formula via scoring.CalculatePerformancePoints.
func (s *UserService) CalculatePoints(ctx context.Context, userID int32) error {
	// Get the user's best score per problem
	bests, err := s.repo.GetUserBestSubmissionsPerProblem(ctx, userID)
	if err != nil {
		return fmt.Errorf("get best submissions: %w", err)
	}

	// Extract non-nil, positive point values
	points := make([]float64, 0, len(bests))
	for _, b := range bests {
		if b.Points != nil && *b.Points > 0 {
			points = append(points, *b.Points)
		}
	}

	pp := scoring.CalculatePerformancePoints(points)
	problemCount := int32(len(points))

	// Total raw points (sum of best scores)
	var totalPoints float64
	for _, p := range points {
		totalPoints += p
	}

	err = s.repo.UpdateUserPoints(ctx, repositories.UpdateUserPointsParams{
		ID:                userID,
		Points:            ptrFloat64(totalPoints),
		PerformancePoints: ptrFloat64(pp),
		ProblemCount:      ptrInt32(problemCount),
	})
	if err != nil {
		return fmt.Errorf("update user points: %w", err)
	}

	if s.db != nil {
		s.recalculateUserOrganizationsPP(ctx, userID)
	}

	s.logger.Info("Recalculated user points",
		"user_id", userID,
		"pp", pp,
		"problem_count", problemCount,
		"total_points", totalPoints,
	)
	return nil
}

func (s *UserService) recalculateUserOrganizationsPP(ctx context.Context, userID int32) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT organization_id FROM organization_members WHERE user_id = $1`, userID)
	if err != nil {
		return
	}
	var orgIDs []int32
	for rows.Next() {
		var id int32
		if rows.Scan(&id) == nil {
			orgIDs = append(orgIDs, id)
		}
	}
	rows.Close()

	for _, orgID := range orgIDs {
		mRows, err := s.db.QueryContext(ctx, `
			SELECT COALESCE(u.performance_points, 0)
			FROM organization_members om
			JOIN users u ON u.id = om.user_id
			WHERE om.organization_id = $1`, orgID)
		if err != nil {
			continue
		}
		var memberPPs []float64
		for mRows.Next() {
			var v float64
			if mRows.Scan(&v) == nil && v > 0 {
				memberPPs = append(memberPPs, v)
			}
		}
		mRows.Close()

		orgPP := scoring.CalculatePerformancePoints(memberPPs)
		_, _ = s.db.ExecContext(ctx,
			`UPDATE organizations SET performance_points = $2 WHERE id = $1`,
			orgID, orgPP,
		)
	}
}

// HeatmapEntry represents a single day in the submission heatmap.
type HeatmapEntry struct {
	Day   time.Time `json:"day"`
	Count int64     `json:"count"`
}

// GetSubmissionHeatmap returns daily submission counts for the past `days` days.
func (s *UserService) GetSubmissionHeatmap(ctx context.Context, userID int32, days int) ([]HeatmapEntry, error) {
	since := time.Now().UTC().AddDate(0, 0, -days)
	rows, err := s.repo.GetSubmissionHeatmap(ctx, repositories.GetSubmissionHeatmapParams{
		UserID: userID,
		Date:   ptrTime(since),
	})
	if err != nil {
		return nil, fmt.Errorf("get heatmap: %w", err)
	}

	entries := make([]HeatmapEntry, len(rows))
	for i, r := range rows {
		entries[i] = HeatmapEntry{
			Day:   r.Day,
			Count: r.Count,
		}
	}
	return entries, nil
}

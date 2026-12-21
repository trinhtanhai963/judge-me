package services

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"regexp"
	"strings"
	"time"

	"github.com/lib/pq"
	"github.com/sqlc-dev/pqtype"

	"vnoj-refresh/internal/cache"
	"vnoj-refresh/internal/contest_format"
	"vnoj-refresh/internal/repositories"
	"vnoj-refresh/pkg/participation"
)

var (
	ErrContestNotFound      = errors.New("contest not found")
	ErrContestInaccessible  = errors.New("you do not have access to this contest")
	ErrContestNotStarted    = errors.New("contest has not started yet")
	ErrContestEnded         = errors.New("contest has ended")
	ErrAlreadyJoined        = errors.New("already registered for this contest")
	ErrContestKeyTaken      = errors.New("a contest with this key already exists")
	ErrVirtualBeforeEnd     = errors.New("virtual participation is only available after the contest ends")
	ErrInvalidAccessCode    = errors.New("invalid contest access code")
	ErrDisqualified         = errors.New("your participation in this contest has been disqualified")
	ErrScoreboardHidden     = errors.New("scoreboard is not visible")
	ErrRegistrationClosed   = errors.New("contest registration is closed")
	ErrAnnouncementMissing  = errors.New("announcement not found")
	ErrParticipationMissing = errors.New("participation not found")
)

// ValidationError reports a bad contest payload; handlers map it to 400.
type ValidationError struct{ Msg string }

func (e ValidationError) Error() string { return e.Msg }

var contestKeyRe = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,32}$`)

type ContestProblemInput struct {
	ProblemCode string  `json:"problem_code"`
	Points      float64 `json:"points"`
	Partial     *bool   `json:"partial"`
	Order       *int32  `json:"order"`
	ShortName   *string `json:"short_name"`
}

type ContestInput struct {
	Key                   string                `json:"key"`
	Name                  string                `json:"name"`
	Description           *string               `json:"description"`
	StartTime             time.Time             `json:"start_time"`
	EndTime               time.Time             `json:"end_time"`
	IsVisible             *bool                 `json:"is_visible"`
	IsRated               *bool                 `json:"is_rated"`
	FormatName            *string               `json:"format_name"`
	FormatConfig          map[string]any        `json:"format_config"`
	OrganizationID        *int32                `json:"organization_id"`
	TimeLimitSeconds      *int64                `json:"time_limit_seconds"`
	FrozenLastMinutes     *int32                `json:"frozen_last_minutes"`
	IsOrganizationPrivate *bool                 `json:"is_organization_private"`
	HideProblemTags       *bool                 `json:"hide_problem_tags"`
	ScoreboardVisibility  *string               `json:"scoreboard_visibility"`
	RunPretestsOnly       *bool                 `json:"run_pretests_only"`
	UseClarifications     *bool                 `json:"use_clarifications"`
	PointsPrecision       *int32                `json:"points_precision"`
	RateAll               *bool                 `json:"rate_all"`
	RateDisqualified      *bool                 `json:"rate_disqualified"`
	RatingFloor           *int32                `json:"rating_floor"`
	RatingCeiling         *int32                `json:"rating_ceiling"`
	AccessCode            *string               `json:"access_code"`
	Summary               *string               `json:"summary"`
	Problems              []ContestProblemInput `json:"problems"`
}

type ContestListFilter struct {
	Limit         int32
	Offset        int32
	Search        string
	IncludeHidden bool
}

type ContestAnnouncementItem struct {
	ID          int32      `json:"id"`
	ContestID   int32      `json:"contest_id"`
	Title       string     `json:"title"`
	Description string     `json:"description"`
	CreatedAt   *time.Time `json:"created_at"`
}

type ContestParticipationAdminItem struct {
	ID             int32     `json:"id"`
	UserID         int32     `json:"user_id"`
	Username       string    `json:"username"`
	DisplayName    *string   `json:"display_name"`
	Virtual        int32     `json:"virtual"`
	RealStart      time.Time `json:"real_start"`
	Score          float64   `json:"score"`
	Cumtime        float64   `json:"cumtime"`
	IsDisqualified bool      `json:"is_disqualified"`
}

type ContestDetail struct {
	repositories.Contest
	IsUserJoined       bool                      `json:"is_user_joined"`
	HasJoined          bool                      `json:"has_joined"`
	IsVirtual          bool                      `json:"is_virtual"`
	RequiresAccessCode bool                      `json:"requires_access_code"`
	UserCount          int64                     `json:"user_count"`
	Authors            []string                  `json:"authors"`
	Announcements      []ContestAnnouncementItem `json:"announcements"`
}

// RankingSolution is one scoreboard cell.
type RankingSolution struct {
	Points       float64 `json:"points"`
	Time         float64 `json:"time"`
	Tries        int     `json:"tries,omitempty"`
	Pending      int     `json:"pending,omitempty"`
	SubmissionID int32   `json:"submission_id,omitempty"`
	IsFirstSolve bool    `json:"is_first_solve"`
	IsFull       bool    `json:"is_full"`
	IsPartial    bool    `json:"is_partial"`
	IsFailed     bool    `json:"is_failed"`
	IsPretest    bool    `json:"is_pretest,omitempty"`
	IsFrozen     bool    `json:"is_frozen,omitempty"`
	Bonus        float64 `json:"bonus,omitempty"`
}

// RankingEntry is one scoreboard row, keyed by problem code for the cells.
type RankingEntry struct {
	UserID         int32                      `json:"user_id"`
	Username       string                     `json:"username"`
	FullName       *string                    `json:"full_name"`
	Rating         *int32                     `json:"rating"`
	Organization   string                     `json:"organization"`
	Rank           int                        `json:"rank"`
	Score          float64                    `json:"score"`
	TimeTaken      float64                    `json:"time_taken"`
	Tiebreaker     float64                    `json:"-"`
	IsVirtual      bool                       `json:"is_virtual"`
	Virtual        int32                      `json:"virtual"`
	IsDisqualified bool                       `json:"is_disqualified"`
	Solutions      map[string]RankingSolution `json:"solutions"`
}

// RankingContest is the sanitized contest metadata embedded in RankingResult.
type RankingContest struct {
	ID                    int32                 `json:"id"`
	Key                   string                `json:"key"`
	Name                  string                `json:"name"`
	StartTime             time.Time             `json:"start_time"`
	EndTime               time.Time             `json:"end_time"`
	TimeLimit             *int64                `json:"time_limit"`
	FrozenLastMinutes     *int32                `json:"frozen_last_minutes"`
	IsVisible             *bool                 `json:"is_visible"`
	IsRated               *bool                 `json:"is_rated"`
	IsOrganizationPrivate *bool                 `json:"is_organization_private"`
	ScoreboardVisibility  *string               `json:"scoreboard_visibility"`
	RunPretestsOnly       *bool                 `json:"run_pretests_only"`
	FormatName            *string               `json:"format_name"`
	FormatConfig          pqtype.NullRawMessage `json:"format_config"`
	PointsPrecision       *int32                `json:"points_precision"`
}

// RankingResult is the full scoreboard payload.
type RankingResult struct {
	Contest                RankingContest                       `json:"contest"`
	Problems               []repositories.GetContestProblemsRow `json:"problems"`
	Rankings               []RankingEntry                       `json:"rankings"`
	AvailableOrganizations []string                             `json:"available_organizations"`
	TotalAC                map[string]int64                     `json:"total_ac"`
	Total                  int64                                `json:"total"`
	Page                   int32                                `json:"page"`
	PerPage                int32                                `json:"per_page"`
	IsFrozen               bool                                 `json:"is_frozen"`
	FrozenTime             *time.Time                           `json:"frozen_time,omitempty"`
}

type RankingCachePayload struct {
	Result RankingResult `json:"result"`
}

type ContestService interface {
	GetContest(ctx context.Context, key string, userID int32, isStaff bool) (ContestDetail, error)
	ListContests(ctx context.Context, filter ContestListFilter) ([]repositories.ListContestsRow, int64, error)
	ListCurrentContests(ctx context.Context) ([]repositories.ListCurrentContestsRow, error)
	ListUpcomingContests(ctx context.Context, limit int32) ([]repositories.ListUpcomingContestsRow, error)
	ListPastContests(ctx context.Context, filter ContestListFilter) ([]repositories.ListPastContestsRow, int64, error)

	GetContestProblems(ctx context.Context, contestID int32, userID int32, isStaff bool) ([]repositories.GetContestProblemsRow, error)
	Join(ctx context.Context, contestKey string, userID int32, isStaff bool, accessCode string) (*repositories.ContestParticipation, error)
	JoinVirtual(ctx context.Context, contestKey string, userID int32, isStaff bool, accessCode string) (*repositories.ContestParticipation, error)
	Leave(ctx context.Context, contestKey string, userID int32) error

	CreateContest(ctx context.Context, in ContestInput, authorID int32) (repositories.Contest, error)
	UpdateContest(ctx context.Context, key string, in ContestInput) (repositories.Contest, error)
	DeleteContest(ctx context.Context, key string) error
	CloneContest(ctx context.Context, sourceKey, newKey, newName string, authorID int32) (repositories.Contest, error)

	RecomputeParticipation(ctx context.Context, participationID int32) error
	RecordContestSubmissionAndRecompute(ctx context.Context, contestSubID, participationID int32, scaledPoints float64) error
	RecomputeContest(ctx context.Context, contestKey string) (int, error)
	GetRanking(ctx context.Context, contestKey string, viewerID int32, isStaff, forceUnfrozen bool, page, perPage int32, filter RankingFilter) (RankingResult, error)

	ListAnnouncements(ctx context.Context, contestKey string, viewerID int32, isStaff bool) ([]ContestAnnouncementItem, error)
	CreateAnnouncement(ctx context.Context, contestKey, title, description string) (ContestAnnouncementItem, int32, error)
	DeleteAnnouncement(ctx context.Context, contestKey string, announcementID int32) error

	ListParticipations(ctx context.Context, contestKey string) ([]ContestParticipationAdminItem, error)
	SetDisqualified(ctx context.Context, contestKey string, participationID int32, disqualified bool) error
}

type contestService struct {
	repo   *repositories.Queries
	db     *sql.DB
	perms  *PermissionService
	cache  cache.Store
	logger *slog.Logger
}

func NewContestService(repo *repositories.Queries, db *sql.DB, perms *PermissionService, cacheStore cache.Store, logger *slog.Logger) ContestService {
	return &contestService{
		repo:   repo,
		db:     db,
		perms:  perms,
		cache:  cacheStore,
		logger: logger,
	}
}

func sanitizeContestForViewer(c *repositories.Contest, isStaff bool) bool {
	requiresCode := derefS(c.AccessCode) != ""
	if !isStaff {
		c.AccessCode = nil
		c.BannedUsersReason = nil
	}
	return requiresCode
}

func (s *contestService) GetContest(ctx context.Context, key string, userID int32, isStaff bool) (ContestDetail, error) {
	contest, err := s.repo.GetContestByKey(ctx, key)
	if err != nil {
		return ContestDetail{}, ErrContestNotFound
	}
	accessible, err := s.perms.IsContestAccessible(ctx, contest.ID, userID, isStaff)
	if err != nil || !accessible {
		return ContestDetail{}, ErrContestInaccessible
	}

	requiresCode := sanitizeContestForViewer(&contest, isStaff)

	detail := ContestDetail{
		Contest:            contest,
		RequiresAccessCode: requiresCode,
		Authors:            []string{},
		Announcements:      []ContestAnnouncementItem{},
	}

	if userID > 0 {
		var joined int
		if err := s.db.QueryRowContext(ctx,
			"SELECT COUNT(*) FROM contest_participations WHERE contest_id = $1 AND user_id = $2 AND virtual = 0",
			contest.ID, userID,
		).Scan(&joined); err == nil {
			detail.HasJoined = joined > 0
		}
	}

	var userCount int64
	if err := s.db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM contest_participations WHERE contest_id = $1 AND virtual = 0 AND is_disqualified = FALSE",
		contest.ID,
	).Scan(&userCount); err == nil {
		detail.UserCount = userCount
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT u.username
		FROM contest_authors ca
		JOIN users u ON ca.user_id = u.id
		WHERE ca.contest_id = $1
		ORDER BY u.username
	`, contest.ID)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var username string
			if err := rows.Scan(&username); err == nil {
				detail.Authors = append(detail.Authors, username)
			}
		}
	}

	if anns, err := s.loadAnnouncementsByContestID(ctx, contest.ID); err == nil {
		detail.Announcements = anns
	}

	return detail, nil
}

func (s *contestService) ListContests(ctx context.Context, filter ContestListFilter) ([]repositories.ListContestsRow, int64, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = 20
	}
	search := strings.TrimSpace(filter.Search)
	pattern := "%" + search + "%"

	var total int64
	if err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM contests
		WHERE ($1 OR (is_visible = TRUE AND COALESCE(is_organization_private, FALSE) = FALSE))
		  AND ($2 = '' OR key ILIKE $3 OR name ILIKE $3)
	`, filter.IncludeHidden, search, pattern).Scan(&total); err != nil {
		return nil, 0, err
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT id, key, name, start_time, end_time, is_visible, is_rated, is_organization_private, format_name
		FROM contests
		WHERE ($1 OR (is_visible = TRUE AND COALESCE(is_organization_private, FALSE) = FALSE))
		  AND ($2 = '' OR key ILIKE $3 OR name ILIKE $3)
		ORDER BY start_time DESC
		LIMIT $4 OFFSET $5
	`, filter.IncludeHidden, search, pattern, limit, filter.Offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	list := []repositories.ListContestsRow{}
	for rows.Next() {
		var r repositories.ListContestsRow
		if err := rows.Scan(
			&r.ID, &r.Key, &r.Name, &r.StartTime, &r.EndTime,
			&r.IsVisible, &r.IsRated, &r.IsOrganizationPrivate, &r.FormatName,
		); err != nil {
			return nil, 0, err
		}
		list = append(list, r)
	}
	return list, total, rows.Err()
}

func (s *contestService) ListCurrentContests(ctx context.Context) ([]repositories.ListCurrentContestsRow, error) {
	return s.repo.ListCurrentContests(ctx)
}

func (s *contestService) ListUpcomingContests(ctx context.Context, limit int32) ([]repositories.ListUpcomingContestsRow, error) {
	if limit <= 0 {
		limit = 10
	}
	return s.repo.ListUpcomingContests(ctx, limit)
}

func (s *contestService) ListPastContests(ctx context.Context, filter ContestListFilter) ([]repositories.ListPastContestsRow, int64, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = 20
	}
	search := strings.TrimSpace(filter.Search)
	pattern := "%" + search + "%"

	var total int64
	if err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM contests
		WHERE is_visible = TRUE
		  AND COALESCE(is_organization_private, FALSE) = FALSE
		  AND end_time <= NOW()
		  AND ($1 = '' OR key ILIKE $2 OR name ILIKE $2)
	`, search, pattern).Scan(&total); err != nil {
		return nil, 0, err
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT id, key, name, start_time, end_time, format_name, is_rated
		FROM contests
		WHERE is_visible = TRUE
		  AND COALESCE(is_organization_private, FALSE) = FALSE
		  AND end_time <= NOW()
		  AND ($1 = '' OR key ILIKE $2 OR name ILIKE $2)
		ORDER BY end_time DESC
		LIMIT $3 OFFSET $4
	`, search, pattern, limit, filter.Offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	list := []repositories.ListPastContestsRow{}
	for rows.Next() {
		var r repositories.ListPastContestsRow
		if err := rows.Scan(&r.ID, &r.Key, &r.Name, &r.StartTime, &r.EndTime, &r.FormatName, &r.IsRated); err != nil {
			return nil, 0, err
		}
		list = append(list, r)
	}
	return list, total, rows.Err()
}

func (s *contestService) GetContestProblems(ctx context.Context, contestID int32, userID int32, isStaff bool) ([]repositories.GetContestProblemsRow, error) {
	accessible, err := s.perms.IsContestAccessible(ctx, contestID, userID, isStaff)
	if err != nil || !accessible {
		return nil, ErrContestInaccessible
	}

	contest, err := s.repo.GetContestByID(ctx, contestID)
	if err != nil {
		return nil, ErrContestNotFound
	}

	now := time.Now()
	if !isStaff {
		if now.Before(contest.StartTime) {
			return []repositories.GetContestProblemsRow{}, nil
		}
		if now.Before(contest.EndTime) {
			if userID == 0 {
				return []repositories.GetContestProblemsRow{}, nil
			}
			var inOrJoined bool
			err := s.db.QueryRowContext(ctx, `
				SELECT EXISTS(
					SELECT 1 FROM contest_participations
					WHERE contest_id = $1 AND user_id = $2 AND virtual = 0 AND is_disqualified = FALSE
				)
			`, contestID, userID).Scan(&inOrJoined)
			if err != nil || !inOrJoined {
				return []repositories.GetContestProblemsRow{}, nil
			}
		}
	}

	// Scope solved/attempted to the user's current active participation (if in this contest)
	// or otherwise their live participation (virtual = 0).
	var targetPartID int32
	if userID > 0 {
		_ = s.db.QueryRowContext(ctx, `
			SELECT cp.id
			FROM users u
			JOIN contest_participations cp ON cp.id = u.current_contest_id
			WHERE u.id = $1 AND cp.contest_id = $2
		`, userID, contestID).Scan(&targetPartID)

		if targetPartID == 0 {
			_ = s.db.QueryRowContext(ctx, `
				SELECT id FROM contest_participations
				WHERE contest_id = $1 AND user_id = $2 AND virtual = 0
			`, contestID, userID).Scan(&targetPartID)
		}
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT cp.id, cp.problem_id, cp.points, cp.partial, cp."order", cp.short_name,
		       p.code AS problem_code, p.name AS problem_name,
		       COALESCE(us.solved, FALSE)::bool AS solved,
		       COALESCE(us.attempted, FALSE)::bool AS attempted
		FROM contest_problems cp
		JOIN problems p ON cp.problem_id = p.id
		LEFT JOIN (
		    SELECT cs.problem_id,
		           bool_or(cs.points >= cpi.points AND cpi.points > 0) AS solved,
		           TRUE AS attempted
		    FROM contest_submissions cs
		    JOIN contest_problems cpi ON cs.problem_id = cpi.id
		    WHERE cs.participation_id = $2 AND $2 > 0
		    GROUP BY cs.problem_id
		) us ON us.problem_id = cp.id
		WHERE cp.contest_id = $1
		ORDER BY cp."order", cp.id
	`, contestID, targetPartID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := []repositories.GetContestProblemsRow{}
	for rows.Next() {
		var r repositories.GetContestProblemsRow
		if err := rows.Scan(
			&r.ID, &r.ProblemID, &r.Points, &r.Partial, &r.Order, &r.ShortName,
			&r.ProblemCode, &r.ProblemName, &r.Solved, &r.Attempted,
		); err != nil {
			return nil, err
		}
		items = append(items, r)
	}
	return items, rows.Err()
}

func checkAccessCode(contest repositories.Contest, isStaff bool, accessCode string) error {
	if isStaff {
		return nil
	}
	expected := derefS(contest.AccessCode)
	if expected == "" {
		return nil
	}
	if strings.TrimSpace(accessCode) != expected {
		return ErrInvalidAccessCode
	}
	return nil
}

// Join registers the user for the live run of a contest.
func (s *contestService) Join(ctx context.Context, contestKey string, userID int32, isStaff bool, accessCode string) (*repositories.ContestParticipation, error) {
	contest, err := s.repo.GetContestByKey(ctx, contestKey)
	if err != nil {
		return nil, ErrContestNotFound
	}
	accessible, err := s.perms.IsContestAccessible(ctx, contest.ID, userID, isStaff)
	if err != nil || !accessible {
		return nil, ErrContestInaccessible
	}

	now := time.Now()
	if now.Before(contest.StartTime) {
		return nil, ErrContestNotStarted
	}
	if now.After(contest.EndTime) {
		return nil, ErrContestEnded
	}

	existing, err := s.repo.GetContestParticipation(ctx, repositories.GetContestParticipationParams{
		ContestID: contest.ID,
		UserID:    userID,
		Virtual:   ptrInt32(0),
	})
	if err == nil {
		if derefB(existing.IsDisqualified) {
			return nil, ErrDisqualified
		}
		w := participation.Window{
			ContestStart:    contest.StartTime,
			ContestEnd:      contest.EndTime,
			TimeLimitMicros: contest.TimeLimit,
			RealStart:       existing.RealStart,
			Virtual:         0,
		}
		if w.Ended(now) {
			return nil, ErrContestEnded
		}
		s.setCurrentContest(ctx, userID, existing.ID)
		return &existing, nil
	}

	if err := checkAccessCode(contest, isStaff, accessCode); err != nil {
		return nil, err
	}
	if contest.RegistrationStart != nil && now.Before(*contest.RegistrationStart) {
		return nil, ErrRegistrationClosed
	}
	if contest.RegistrationEnd != nil && now.After(*contest.RegistrationEnd) {
		return nil, ErrRegistrationClosed
	}

	part, err := s.repo.CreateContestParticipation(ctx, repositories.CreateContestParticipationParams{
		ContestID: contest.ID,
		UserID:    userID,
		Virtual:   ptrInt32(0),
		RealStart: now,
	})
	if err != nil {
		return nil, fmt.Errorf("create participation: %w", err)
	}

	s.setCurrentContest(ctx, userID, part.ID)
	s.invalidateContestCaches(ctx, contest.Key)
	return &part, nil
}

// JoinVirtual starts a fresh virtual run of a finished contest.
func (s *contestService) JoinVirtual(ctx context.Context, contestKey string, userID int32, isStaff bool, accessCode string) (*repositories.ContestParticipation, error) {
	contest, err := s.repo.GetContestByKey(ctx, contestKey)
	if err != nil {
		return nil, ErrContestNotFound
	}
	accessible, err := s.perms.IsContestAccessible(ctx, contest.ID, userID, isStaff)
	if err != nil || !accessible {
		return nil, ErrContestInaccessible
	}
	if err := checkAccessCode(contest, isStaff, accessCode); err != nil {
		return nil, err
	}
	if time.Now().Before(contest.EndTime) {
		return nil, ErrVirtualBeforeEnd
	}

	next, err := s.repo.NextVirtualNumber(ctx, repositories.NextVirtualNumberParams{
		ContestID: contest.ID,
		UserID:    userID,
	})
	if err != nil {
		return nil, err
	}

	part, err := s.repo.CreateContestParticipation(ctx, repositories.CreateContestParticipationParams{
		ContestID: contest.ID,
		UserID:    userID,
		Virtual:   &next,
		RealStart: time.Now(),
	})
	if err != nil {
		return nil, fmt.Errorf("create virtual participation: %w", err)
	}

	s.setCurrentContest(ctx, userID, part.ID)
	s.invalidateContestCaches(ctx, contest.Key)
	return &part, nil
}

func (s *contestService) setCurrentContest(ctx context.Context, userID, participationID int32) {
	if err := s.repo.SetUserCurrentContest(ctx, repositories.SetUserCurrentContestParams{
		ID:               userID,
		CurrentContestID: &participationID,
	}); err != nil {
		s.logger.Warn("set current contest failed", "user_id", userID, "participation_id", participationID, "err", err)
	}
}

func (s *contestService) Leave(ctx context.Context, contestKey string, userID int32) error {
	contest, err := s.repo.GetContestByKey(ctx, contestKey)
	if err != nil {
		return ErrContestNotFound
	}

	user, err := s.repo.GetUserByID(ctx, userID)
	if err != nil {
		return err
	}
	if user.CurrentContestID == nil {
		return nil
	}

	part, err := s.repo.GetContestParticipationByID(ctx, *user.CurrentContestID)
	if err != nil || part.ContestID != contest.ID {
		return nil
	}

	return s.repo.SetUserCurrentContest(ctx, repositories.SetUserCurrentContestParams{
		ID:               userID,
		CurrentContestID: nil,
	})
}

func parseFormatConfig(raw pqtype.NullRawMessage) map[string]any {
	if !raw.Valid || len(raw.RawMessage) == 0 {
		return nil
	}
	var cfg map[string]any
	if err := json.Unmarshal(raw.RawMessage, &cfg); err != nil {
		return nil
	}
	return cfg
}

func computeFrozenAt(contest repositories.Contest) *time.Time {
	mins := derefI32(contest.FrozenLastMinutes)
	if mins <= 0 {
		return nil
	}
	t := contest.EndTime.Add(-time.Duration(mins) * time.Minute)
	return &t
}

func (s *contestService) RecomputeParticipation(ctx context.Context, participationID int32) error {
	contestKey, err := s.recomputeParticipationNoCache(ctx, participationID)
	if err != nil {
		return err
	}
	s.invalidateContestCaches(ctx, contestKey)
	return nil
}

func (s *contestService) RecordContestSubmissionAndRecompute(ctx context.Context, contestSubID, participationID int32, scaledPoints float64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin recompute tx: %w", err)
	}
	defer tx.Rollback()

	var lockedID int32
	if err := tx.QueryRowContext(ctx, `SELECT id FROM contest_participations WHERE id = $1 FOR UPDATE`, participationID).Scan(&lockedID); err != nil {
		return fmt.Errorf("lock participation: %w", err)
	}

	qtx := s.repo.WithTx(tx)
	if err := qtx.UpdateContestSubmissionPoints(ctx, repositories.UpdateContestSubmissionPointsParams{
		ID:     contestSubID,
		Points: &scaledPoints,
	}); err != nil {
		return fmt.Errorf("update contest submission points: %w", err)
	}

	contestKey, err := s.recomputeParticipationInTx(ctx, tx, qtx, participationID)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit recompute tx: %w", err)
	}
	s.invalidateContestCaches(ctx, contestKey)
	return nil
}

func (s *contestService) recomputeParticipationNoCache(ctx context.Context, participationID int32) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("begin recompute tx: %w", err)
	}
	defer tx.Rollback()

	var lockedID int32
	if err := tx.QueryRowContext(ctx, `SELECT id FROM contest_participations WHERE id = $1 FOR UPDATE`, participationID).Scan(&lockedID); err != nil {
		return "", fmt.Errorf("lock participation: %w", err)
	}

	contestKey, err := s.recomputeParticipationInTx(ctx, tx, s.repo.WithTx(tx), participationID)
	if err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("commit recompute tx: %w", err)
	}
	return contestKey, nil
}

func (s *contestService) recomputeParticipationInTx(ctx context.Context, tx *sql.Tx, qtx *repositories.Queries, participationID int32) (string, error) {
	part, err := qtx.GetContestParticipationByID(ctx, participationID)
	if err != nil {
		return "", fmt.Errorf("load participation: %w", err)
	}
	contest, err := qtx.GetContestByID(ctx, part.ContestID)
	if err != nil {
		return "", fmt.Errorf("load contest: %w", err)
	}

	maxPoints := make(map[int32]float64)
	probMeta := make(map[int32]struct {
		points  float64
		partial bool
	})

	rows, err := tx.QueryContext(ctx, `
		SELECT cs.problem_id AS contest_problem_id,
		       cp.problem_id,
		       COALESCE(cs.points, 0) AS contest_points,
		       s.id AS submission_id,
		       s.date AS submission_date,
		       s.status,
		       COALESCE(s.result, '') AS result,
		       COALESCE(s.is_pretested, FALSE) AS is_pretested,
		       cs.id, s.case_points, s.case_total, cp.points, cp.partial, p.partial
		FROM contest_submissions cs
		JOIN submissions s ON cs.submission_id = s.id
		JOIN contest_problems cp ON cs.problem_id = cp.id
		JOIN problems p ON cp.problem_id = p.id
		WHERE cs.participation_id = $1 AND cp.contest_id = $2
		ORDER BY s.date ASC, s.id ASC
	`, participationID, contest.ID)
	if err != nil {
		return "", fmt.Errorf("load contest submissions: %w", err)
	}
	defer rows.Close()

	items := []contest_format.ContestSubmissionItem{}
	var changedIDs []int32
	var changedPoints []float64
	for rows.Next() {
		var item contest_format.ContestSubmissionItem
		var csID int32
		var earned, total *float64
		var points float64
		var contestPartial, problemPartial *bool
		var subDate *time.Time
		if err := rows.Scan(
			&item.ContestProblemID,
			&item.ProblemID,
			&item.Points,
			&item.SubmissionID,
			&subDate,
			&item.Status,
			&item.Result,
			&item.IsPretested,
			&csID, &earned, &total, &points, &contestPartial, &problemPartial,
		); err != nil {
			return "", err
		}
		if subDate != nil {
			item.Date = *subDate
		}
		maxPoints[item.ContestProblemID] = points
		probMeta[item.ContestProblemID] = struct {
			points  float64
			partial bool
		}{points, contestPartial == nil || *contestPartial}
		// Only replace a stored score when a completed judge result can reproduce it.
		if item.Status == "D" && earned != nil && total != nil && *total > 0 {
			scaled := ScaleSubmissionPoints(*earned, *total, points, derefB(contestPartial) && derefB(problemPartial))
			if item.Points != scaled {
				item.Points = scaled
				changedIDs = append(changedIDs, csID)
				changedPoints = append(changedPoints, scaled)
			}
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if len(changedIDs) > 0 {
		if _, err := tx.ExecContext(ctx, `
			UPDATE contest_submissions cs SET points = scores.points
			FROM unnest($1::int[], $2::float8[]) AS scores(id, points)
			WHERE cs.id = scores.id AND cs.participation_id = $3
		`, pq.Array(changedIDs), pq.Array(changedPoints), participationID); err != nil {
			return "", fmt.Errorf("rescale contest submissions: %w", err)
		}
	}

	formatName := derefS(contest.FormatName)
	if formatName == "ioi" || formatName == "ioi16" {
		if err := s.attachIOIBatchPoints(ctx, tx, items, probMeta); err != nil {
			return "", err
		}
	}

	win := participation.Window{
		ContestStart:    contest.StartTime,
		ContestEnd:      contest.EndTime,
		TimeLimitMicros: contest.TimeLimit,
		RealStart:       part.RealStart,
		Virtual:         derefI32(part.Virtual),
	}
	startTime := win.Start()
	endTime := win.End()
	precision := int(derefI32(contest.PointsPrecision))
	format := contest_format.GetFormat(formatName)

	var frozenAt *time.Time
	// Only freeze live runs (virtual == 0) when frozen_last_minutes > 0.
	if derefI32(part.Virtual) == 0 {
		frozenAt = computeFrozenAt(contest)
	}

	summary := format.Calculate(contest_format.CalcOptions{
		StartTime: startTime,
		EndTime:   endTime,
		FrozenAt:  frozenAt,
		Precision: precision,
		Config:    parseFormatConfig(contest.FormatConfig),
		MaxPoints: maxPoints,
	}, items)

	formatDataJSON, err := contest_format.FormatDataToJSON(summary.FormatData)
	if err != nil {
		return "", fmt.Errorf("marshal format_data: %w", err)
	}

	if summary.HasFrozen {
		frozenDataJSON, err := contest_format.FormatDataToJSON(summary.FrozenFormatData)
		if err != nil {
			return "", fmt.Errorf("marshal frozen_format_data: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE contest_participations
			SET score = $2, cumtime = $3, tiebreaker = $4, format_data = $5,
			    frozen_score = $6, frozen_cumtime = $7, frozen_tiebreaker = $8, frozen_format_data = $9
			WHERE id = $1
		`, participationID,
			summary.Score, summary.Cumtime, summary.Tiebreaker, formatDataJSON,
			summary.FrozenScore, summary.FrozenCumtime, summary.FrozenTiebreaker, frozenDataJSON,
		); err != nil {
			return "", err
		}
	} else {
		if err := qtx.UpdateContestParticipationScore(ctx, repositories.UpdateContestParticipationScoreParams{
			ID:         participationID,
			Score:      &summary.Score,
			Cumtime:    &summary.Cumtime,
			Tiebreaker: &summary.Tiebreaker,
			FormatData: pqtype.NullRawMessage{RawMessage: formatDataJSON, Valid: true},
		}); err != nil {
			return "", err
		}
	}

	return contest.Key, nil
}

func (s *contestService) attachIOIBatchPoints(
	ctx context.Context,
	tx *sql.Tx,
	items []contest_format.ContestSubmissionItem,
	probMeta map[int32]struct {
		points  float64
		partial bool
	},
) error {
	subIDSet := make(map[int32]struct{})
	subIDs := make([]int32, 0, len(items))
	for i := range items {
		if items[i].Status != "D" {
			continue
		}
		if _, seen := subIDSet[items[i].SubmissionID]; !seen {
			subIDSet[items[i].SubmissionID] = struct{}{}
			subIDs = append(subIDs, items[i].SubmissionID)
		}
	}
	if len(subIDs) == 0 {
		return nil
	}

	rows, err := tx.QueryContext(ctx, `
		SELECT submission_id,
		       COALESCE(batch, 0) AS batch,
		       MIN(COALESCE(points, 0)) AS min_pts,
		       MAX(COALESCE(total, 0)) AS max_tot,
		       SUM(COALESCE(points, 0)) AS sum_pts,
		       SUM(COALESCE(total, 0)) AS sum_tot
		FROM submission_test_cases
		WHERE submission_id = ANY($1)
		GROUP BY submission_id, COALESCE(batch, 0)
	`, pq.Array(subIDs))
	if err != nil {
		return err
	}
	defer rows.Close()

	type batchRaw struct {
		batchID int32
		pts     float64
		tot     float64
	}
	bySub := make(map[int32][]batchRaw, len(subIDs))
	denomBySub := make(map[int32]float64, len(subIDs))
	for rows.Next() {
		var subID, bID int32
		var minPts, maxTot, sumPts, sumTot float64
		if err := rows.Scan(&subID, &bID, &minPts, &maxTot, &sumPts, &sumTot); err != nil {
			return err
		}
		if bID == 0 {
			bySub[subID] = append(bySub[subID], batchRaw{batchID: 0, pts: sumPts, tot: sumTot})
			denomBySub[subID] += sumTot
		} else {
			bySub[subID] = append(bySub[subID], batchRaw{batchID: bID, pts: minPts, tot: maxTot})
			denomBySub[subID] += maxTot
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for i := range items {
		if items[i].Status != "D" {
			continue
		}
		raws := bySub[items[i].SubmissionID]
		totalDenom := denomBySub[items[i].SubmissionID]
		if len(raws) > 0 && totalDenom > 0 {
			meta := probMeta[items[i].ContestProblemID]
			bp := make(map[int32]float64, len(raws))
			for _, br := range raws {
				scaled := br.pts / totalDenom * meta.points
				if !meta.partial && br.pts < br.tot {
					scaled = 0
				}
				bp[br.batchID] = scaled
			}
			items[i].BatchPoints = bp
		}
	}
	return nil
}

func (s *contestService) RecomputeContest(ctx context.Context, contestKey string) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	contestID, err := lockContest(ctx, tx, contestKey)
	if err != nil {
		return 0, err
	}
	count, err := s.recomputeContestInTx(ctx, tx, contestID)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	s.invalidateContestCaches(ctx, contestKey)
	return count, nil
}

func lockContest(ctx context.Context, tx *sql.Tx, key string) (int32, error) {
	var id int32
	err := tx.QueryRowContext(ctx, `SELECT id FROM contests WHERE key = $1 FOR UPDATE`, key).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrContestNotFound
	}
	return id, err
}

func (s *contestService) recomputeContestInTx(ctx context.Context, tx *sql.Tx, contestID int32) (int, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM contest_participations WHERE contest_id = $1 ORDER BY id FOR UPDATE`, contestID)
	if err != nil {
		return 0, err
	}
	var ids []int32
	for rows.Next() {
		var id int32
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	rows.Close()

	if err := rows.Err(); err != nil {
		return 0, err
	}
	q := s.repo.WithTx(tx)
	for _, id := range ids {
		if _, err := s.recomputeParticipationInTx(ctx, tx, q, id); err != nil {
			return 0, err
		}
	}
	return len(ids), nil
}

func (s *contestService) canViewScoreboard(ctx context.Context, contest repositories.Contest, viewerID int32, isStaff bool) (bool, error) {
	if isStaff {
		return true, nil
	}
	vis := derefS(contest.ScoreboardVisibility)
	if vis == "" || vis == "V" {
		return true, nil
	}
	if vis == "H" {
		return false, nil
	}

	now := time.Now()
	if now.After(contest.EndTime) {
		return true, nil
	}
	if viewerID <= 0 {
		return false, nil
	}

	if vis == "C" {
		var joined bool
		err := s.db.QueryRowContext(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM contest_participations
				WHERE contest_id = $1 AND user_id = $2 AND is_disqualified = FALSE
			)
		`, contest.ID, viewerID).Scan(&joined)
		return joined, err
	}

	if vis == "P" {
		var realStart time.Time
		var virtual *int32
		err := s.db.QueryRowContext(ctx, `
			SELECT real_start, virtual FROM contest_participations
			WHERE contest_id = $1 AND user_id = $2 AND virtual = 0
		`, contest.ID, viewerID).Scan(&realStart, &virtual)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return false, nil
			}
			return false, err
		}
		w := participation.Window{
			ContestStart:    contest.StartTime,
			ContestEnd:      contest.EndTime,
			TimeLimitMicros: contest.TimeLimit,
			RealStart:       realStart,
			Virtual:         derefI32(virtual),
		}
		return w.Ended(now), nil
	}

	return true, nil
}

// ComputeTieRanks assigns tie-aware 1-based ranks for sorted ranking entries.
func ComputeTieRanks(entries []RankingEntry, startOffset int) {
	for i := range entries {
		if i == 0 {
			entries[i].Rank = startOffset + 1
			continue
		}
		prev := entries[i-1]
		curr := entries[i]
		if prev.IsVirtual == curr.IsVirtual &&
			prev.Score == curr.Score &&
			prev.Virtual == curr.Virtual && prev.TimeTaken == curr.TimeTaken && prev.Tiebreaker == curr.Tiebreaker {
			entries[i].Rank = prev.Rank
		} else {
			entries[i].Rank = startOffset + i + 1
		}
	}
}

func (s *contestService) GetRanking(ctx context.Context, contestKey string, viewerID int32, isStaff, forceUnfrozen bool, page, perPage int32, filter RankingFilter) (RankingResult, error) {
	if perPage <= 0 || perPage > 100 {
		perPage = 50
	}
	if page <= 0 {
		page = 1
	}

	contest, err := s.repo.GetContestByKey(ctx, contestKey)
	if err != nil {
		return RankingResult{}, ErrContestNotFound
	}
	accessible, err := s.perms.IsContestAccessible(ctx, contest.ID, viewerID, isStaff)
	if err != nil || !accessible {
		return RankingResult{}, ErrContestInaccessible
	}
	canSeeBoard, err := s.canViewScoreboard(ctx, contest, viewerID, isStaff)
	if err != nil {
		return RankingResult{}, err
	}
	if !canSeeBoard {
		return RankingResult{}, ErrScoreboardHidden
	}

	now := time.Now()
	frozenAt := computeFrozenAt(contest)
	isFrozen := false
	if frozenAt != nil && !now.Before(*frozenAt) && now.Before(contest.EndTime) {
		isFrozen = true
	}
	if isStaff && forceUnfrozen {
		isFrozen = false
	}

	useCache := !(isStaff && forceUnfrozen)
	cacheKey := cache.KeyScoreboard(contestKey, page, perPage)
	if filter.HideVirtual || len(filter.Organizations) > 0 {
		data, _ := json.Marshal(filter)
		cacheKey += ":" + string(data)
	}
	if useCache {
		if cached, ok := cache.GetJSON[RankingCachePayload](ctx, s.cache, cacheKey); ok {
			if cached.Result.IsFrozen == isFrozen && cached.Result.TotalAC != nil {
				res := cached.Result
				copied := make([]RankingEntry, len(res.Rankings))
				for i, e := range res.Rankings {
					sols := make(map[string]RankingSolution, len(e.Solutions))
					for k, v := range e.Solutions {
						sols[k] = v
					}
					e.Solutions = sols
					copied[i] = e
				}
				codeMap := make(map[int32]string, len(res.Problems))
				for _, p := range res.Problems {
					codeMap[p.ID] = p.ProblemCode
				}
				s.overlayPendingSubmissions(ctx, contest.ID, codeMap, copied)
				res.Rankings = copied
				return res, nil
			}
		}
	}

	problems, err := s.repo.GetContestProblems(ctx, repositories.GetContestProblemsParams{
		ContestID: contest.ID,
	})
	if err != nil {
		return RankingResult{}, err
	}

	codeByCP := make(map[int32]string, len(problems))
	pointsByCP := make(map[int32]float64, len(problems))
	for _, p := range problems {
		codeByCP[p.ID] = p.ProblemCode
		pointsByCP[p.ID] = p.Points
	}

	firstSolves, err := s.repo.GetContestFirstSolves(ctx, contest.ID)
	if err != nil {
		return RankingResult{}, err
	}
	firstSolveID := make(map[int32]int32, len(firstSolves))
	for _, f := range firstSolves {
		if isFrozen && frozenAt != nil && !f.FirstSolveDate.Before(*frozenAt) {
			continue
		}
		firstSolveID[f.ContestProblemID] = f.SubmissionID
	}

	offset := int64(page-1) * int64(perPage)
	rankOrderExpr := "COALESCE(cp.virtual, 0), COALESCE(cp.score, 0) DESC, COALESCE(cp.cumtime, 0) ASC, COALESCE(cp.tiebreaker, 0) ASC"
	if isFrozen {
		rankOrderExpr = `COALESCE(cp.virtual, 0),
			CASE WHEN COALESCE(cp.virtual, 0) = 0 THEN COALESCE(cp.frozen_score, cp.score, 0) ELSE COALESCE(cp.score, 0) END DESC,
			CASE WHEN COALESCE(cp.virtual, 0) = 0 THEN COALESCE(cp.frozen_cumtime, cp.cumtime, 0) ELSE COALESCE(cp.cumtime, 0) END ASC,
			CASE WHEN COALESCE(cp.virtual, 0) = 0 THEN COALESCE(cp.frozen_tiebreaker, cp.tiebreaker, 0) ELSE COALESCE(cp.tiebreaker, 0) END ASC`
	}
	orderExpr := rankOrderExpr + ", cp.id ASC"

	rows, err := s.db.QueryContext(ctx, fmt.Sprintf(`
		WITH ranked AS (
			SELECT cp.id, cp.user_id,
			       COALESCE(cp.score, 0) AS score, COALESCE(cp.cumtime, 0) AS cumtime, COALESCE(cp.tiebreaker, 0) AS tiebreaker,
			       COALESCE(cp.frozen_score, cp.score, 0) AS frozen_score,
			       COALESCE(cp.frozen_cumtime, cp.cumtime, 0) AS frozen_cumtime,
			       COALESCE(cp.frozen_tiebreaker, cp.tiebreaker, 0) AS frozen_tiebreaker,
			       cp.is_disqualified, cp.format_data, cp.frozen_format_data, cp.virtual, cp.real_start,
			       `+rankingOrganization+` AS organization,
			       RANK() OVER (ORDER BY %s) AS global_rank
			FROM contest_participations cp
			WHERE cp.contest_id = $1 AND cp.is_disqualified = FALSE
		)
		SELECT cp.id, cp.user_id, cp.global_rank,
		       cp.score, cp.cumtime, cp.tiebreaker,
		       cp.frozen_score, cp.frozen_cumtime, cp.frozen_tiebreaker,
		       cp.is_disqualified, cp.format_data, cp.frozen_format_data, cp.virtual, cp.real_start,
		       u.username, u.display_name, u.rating, cp.organization
		FROM ranked cp
		JOIN users u ON cp.user_id = u.id
		WHERE `+rankingPredicate+`
		ORDER BY %s
		LIMIT $4 OFFSET $5
	`, rankOrderExpr, orderExpr), contest.ID, filter.HideVirtual, pq.Array(filter.Organizations), perPage, offset)
	if err != nil {
		return RankingResult{}, err
	}
	defer rows.Close()

	entries := []RankingEntry{}
	for rows.Next() {
		var cpID, userID int32
		var globalRank int
		var score, cumtime, tiebreaker, frozenScore, frozenCumtime, frozenTiebreaker float64
		var isDisq *bool
		var fdRaw, frozenFDRaw pqtype.NullRawMessage
		var virtual *int32
		var realStart time.Time
		var username, org string
		var displayName *string
		var rating *int32

		if err := rows.Scan(
			&cpID, &userID, &globalRank, &score, &cumtime, &tiebreaker, &frozenScore, &frozenCumtime, &frozenTiebreaker,
			&isDisq, &fdRaw, &frozenFDRaw, &virtual, &realStart,
			&username, &displayName, &rating, &org,
		); err != nil {
			return RankingResult{}, err
		}

		isVirt := derefI32(virtual) != 0
		rowScore := score
		rowTime := cumtime
		if isFrozen && !isVirt {
			rowScore = frozenScore
			rowTime = frozenCumtime
			tiebreaker = frozenTiebreaker
		}

		entry := RankingEntry{
			Rank:           globalRank,
			UserID:         userID,
			Username:       username,
			FullName:       displayName,
			Rating:         rating,
			Organization:   org,
			Score:          rowScore,
			TimeTaken:      rowTime,
			Tiebreaker:     tiebreaker,
			IsVirtual:      isVirt,
			Virtual:        derefI32(virtual),
			IsDisqualified: derefB(isDisq),
			Solutions:      map[string]RankingSolution{},
		}

		var raw []byte
		if fdRaw.Valid {
			raw = fdRaw.RawMessage
		}

		for cpProbID, res := range contest_format.ParseFormatData(raw) {
			code, ok := codeByCP[cpProbID]
			if !ok {
				continue
			}
			maxPoints := pointsByCP[cpProbID]

			sol := RankingSolution{
				Points:       res.Points,
				Time:         res.Time,
				Tries:        res.Tries,
				SubmissionID: res.SubmissionID,
				IsPretest:    res.IsPretest,
				Bonus:        res.Bonus,
			}

			if isFrozen && !isVirt && (res.IsFrozen || res.Pending > 0) && !(maxPoints > 0 && res.FrozenPoints >= maxPoints) {
				sol.Points = res.FrozenPoints
				sol.Time = res.FrozenTime
				sol.Tries = res.FrozenTries
				sol.Pending = res.Pending
				sol.SubmissionID = res.FrozenSubmissionID
				sol.IsPretest = res.FrozenIsPretest
				sol.IsFrozen = true
			}

			switch {
			case maxPoints > 0 && sol.Points >= maxPoints:
				sol.IsFull = true
				sol.IsFirstSolve = !isVirt && sol.SubmissionID > 0 && sol.SubmissionID == firstSolveID[cpProbID]
			case sol.Points > 0:
				sol.IsPartial = true
			default:
				sol.IsFailed = true
			}
			entry.Solutions[code] = sol
		}
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		return RankingResult{}, err
	}

	result := RankingResult{
		Contest: RankingContest{
			ID:                    contest.ID,
			Key:                   contest.Key,
			Name:                  contest.Name,
			StartTime:             contest.StartTime,
			EndTime:               contest.EndTime,
			TimeLimit:             contest.TimeLimit,
			FrozenLastMinutes:     contest.FrozenLastMinutes,
			IsVisible:             contest.IsVisible,
			IsRated:               contest.IsRated,
			IsOrganizationPrivate: contest.IsOrganizationPrivate,
			ScoreboardVisibility:  contest.ScoreboardVisibility,
			RunPretestsOnly:       contest.RunPretestsOnly,
			FormatName:            contest.FormatName,
			FormatConfig:          contest.FormatConfig,
			PointsPrecision:       contest.PointsPrecision,
		},
		Problems:   problems,
		Rankings:   entries,
		Page:       page,
		PerPage:    perPage,
		IsFrozen:   isFrozen,
		FrozenTime: frozenAt,
	}
	if err := s.setRankingTotals(ctx, &result, filter); err != nil {
		return RankingResult{}, err
	}
	if useCache {
		cache.SetJSON(ctx, s.cache, cacheKey, RankingCachePayload{Result: result}, cache.TTLScoreboard)
	}
	s.overlayPendingSubmissions(ctx, contest.ID, codeByCP, result.Rankings)

	return result, nil
}

func (s *contestService) overlayPendingSubmissions(ctx context.Context, contestID int32, codeByCP map[int32]string, entries []RankingEntry) {
	if len(entries) == 0 || len(codeByCP) == 0 {
		return
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT cp.user_id, COALESCE(cp.virtual, 0), cs.problem_id, COUNT(*)::int
		FROM contest_submissions cs
		JOIN contest_participations cp ON cp.id = cs.participation_id
		JOIN submissions s ON s.id = cs.submission_id
		WHERE cp.contest_id = $1 AND s.status IN ('QU', 'P', 'G')
		GROUP BY cp.user_id, COALESCE(cp.virtual, 0), cs.problem_id
	`, contestID)
	if err != nil {
		slog.Warn("failed to query pending contest submissions", "contest_id", contestID, "err", err)
		return
	}
	defer rows.Close()

	type partKey struct {
		userID  int32
		virtual int32
	}
	idxByKey := make(map[partKey]int, len(entries))
	for i, e := range entries {
		idxByKey[partKey{userID: e.UserID, virtual: e.Virtual}] = i
	}

	for rows.Next() {
		var userID, virtual, cpProbID int32
		var count int
		if err := rows.Scan(&userID, &virtual, &cpProbID, &count); err != nil {
			continue
		}
		idx, ok := idxByKey[partKey{userID: userID, virtual: virtual}]
		if !ok {
			continue
		}
		code, ok := codeByCP[cpProbID]
		if !ok {
			continue
		}
		if entries[idx].Solutions == nil {
			entries[idx].Solutions = map[string]RankingSolution{}
		}
		sol := entries[idx].Solutions[code]
		if sol.IsFull {
			continue
		}
		sol.Pending += count
		entries[idx].Solutions[code] = sol
	}
}

// validate checks the fields that the schema cannot enforce on its own.
func (in ContestInput) validate(isCreate bool) error {
	if isCreate && !contestKeyRe.MatchString(in.Key) {
		return ValidationError{"key must be 1-32 characters of letters, digits, underscore or hyphen"}
	}
	if in.Name == "" {
		return ValidationError{"name is required"}
	}
	if in.StartTime.IsZero() || in.EndTime.IsZero() {
		return ValidationError{"start_time and end_time are required"}
	}
	if !in.EndTime.After(in.StartTime) {
		return ValidationError{"end_time must be after start_time"}
	}
	if in.PointsPrecision != nil && (*in.PointsPrecision < 0 || *in.PointsPrecision > 10) {
		return ValidationError{"points_precision must be between 0 and 10"}
	}
	if in.FrozenLastMinutes != nil && *in.FrozenLastMinutes < 0 {
		return ValidationError{"frozen_last_minutes cannot be negative"}
	}
	if in.TimeLimitSeconds != nil && *in.TimeLimitSeconds <= 0 {
		return ValidationError{"time_limit_seconds must be positive"}
	}
	if in.FormatName != nil && !contest_format.IsValidFormat(*in.FormatName) {
		return ValidationError{fmt.Sprintf("unknown format_name %q", *in.FormatName)}
	}
	if in.ScoreboardVisibility != nil {
		switch *in.ScoreboardVisibility {
		case "V", "C", "P", "H":
		default:
			return ValidationError{"scoreboard_visibility must be one of V, C, P, H"}
		}
	}
	if in.RatingFloor != nil && in.RatingCeiling != nil && *in.RatingFloor > *in.RatingCeiling {
		return ValidationError{"rating_floor cannot exceed rating_ceiling"}
	}
	seenProblems := make(map[string]bool, len(in.Problems))
	for i, p := range in.Problems {
		if p.ProblemCode == "" {
			return ValidationError{fmt.Sprintf("problems[%d]: problem_code is required", i)}
		}
		if seenProblems[p.ProblemCode] {
			return ValidationError{fmt.Sprintf("duplicate problem %q in contest", p.ProblemCode)}
		}
		seenProblems[p.ProblemCode] = true
		if p.Points < 0 {
			return ValidationError{fmt.Sprintf("problems[%d]: points cannot be negative", i)}
		}
	}
	return nil
}

// setProblems reconciles a contest's problem set in-place using diff/upsert
// so existing contest_problems.id rows (and their contest_submissions) survive edits.
func setProblems(ctx context.Context, tx *sql.Tx, q *repositories.Queries, contestID int32, problems []ContestProblemInput) (bool, error) {
	existingRows, err := tx.QueryContext(ctx, `SELECT id, problem_id, points, partial FROM contest_problems WHERE contest_id = $1 FOR UPDATE`, contestID)
	if err != nil {
		return false, err
	}
	existingByProblemID := make(map[int32]repositories.ContestProblem)
	for existingRows.Next() {
		var cp repositories.ContestProblem
		if err := existingRows.Scan(&cp.ID, &cp.ProblemID, &cp.Points, &cp.Partial); err != nil {
			existingRows.Close()
			return false, err
		}
		existingByProblemID[cp.ProblemID] = cp
	}
	existingRows.Close()
	if err := existingRows.Err(); err != nil {
		return false, err
	}

	rescore := false
	for i, p := range problems {
		problemID, err := q.GetProblemIDByCode(ctx, p.ProblemCode)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return false, ValidationError{fmt.Sprintf("problem %q does not exist", p.ProblemCode)}
			}
			return false, err
		}
		order := int32(i)
		if p.Order != nil {
			order = *p.Order
		}

		if cp, ok := existingByProblemID[problemID]; ok {
			delete(existingByProblemID, problemID)
			if p.Partial == nil {
				p.Partial = cp.Partial
			}
			rescore = rescore || cp.Points != p.Points || derefB(cp.Partial) != derefB(p.Partial)
			if _, err := tx.ExecContext(ctx, `
				UPDATE contest_problems
				SET points = $2, partial = $3, "order" = $4, short_name = $5
				WHERE id = $1
			`, cp.ID, p.Points, p.Partial, order, p.ShortName); err != nil {
				return false, err
			}
		} else {
			if _, err := q.AddContestProblem(ctx, repositories.AddContestProblemParams{
				ContestID: contestID,
				ProblemID: problemID,
				Points:    p.Points,
				Partial:   p.Partial,
				Order:     &order,
				ShortName: p.ShortName,
			}); err != nil {
				return false, err
			}
		}
	}

	// Deleting a contest problem would cascade to its contest submissions.
	for _, cp := range existingByProblemID {
		result, err := tx.ExecContext(ctx, `DELETE FROM contest_problems WHERE id = $1
			AND NOT EXISTS (SELECT 1 FROM contest_submissions WHERE problem_id = $1)`, cp.ID)
		if err != nil {
			return false, err
		}
		if n, err := result.RowsAffected(); err != nil {
			return false, err
		} else if n == 0 {
			return false, ValidationError{"cannot remove a contest problem with submissions"}
		}
	}
	return rescore, nil
}

func marshalFormatConfig(cfg map[string]any) ([]byte, error) {
	if cfg == nil {
		return []byte("{}"), nil
	}
	return json.Marshal(cfg)
}

func (s *contestService) CreateContest(ctx context.Context, in ContestInput, authorID int32) (repositories.Contest, error) {
	if err := in.validate(true); err != nil {
		return repositories.Contest{}, err
	}

	if _, err := s.repo.GetContestByKey(ctx, in.Key); err == nil {
		return repositories.Contest{}, ErrContestKeyTaken
	} else if !errors.Is(err, sql.ErrNoRows) {
		return repositories.Contest{}, err
	}

	cfgBytes, err := marshalFormatConfig(in.FormatConfig)
	if err != nil {
		return repositories.Contest{}, ValidationError{"invalid format_config"}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return repositories.Contest{}, err
	}
	defer tx.Rollback()
	q := s.repo.WithTx(tx)

	contest, err := q.CreateContest(ctx, repositories.CreateContestParams{
		Key:                   in.Key,
		Name:                  in.Name,
		Description:           in.Description,
		StartTime:             in.StartTime,
		EndTime:               in.EndTime,
		IsVisible:             in.IsVisible,
		IsRated:               in.IsRated,
		FormatName:            in.FormatName,
		OrganizationID:        in.OrganizationID,
		TimeLimit:             timeLimitMicros(in.TimeLimitSeconds),
		FrozenLastMinutes:     in.FrozenLastMinutes,
		IsOrganizationPrivate: in.IsOrganizationPrivate,
		HideProblemTags:       in.HideProblemTags,
		ScoreboardVisibility:  in.ScoreboardVisibility,
		RunPretestsOnly:       in.RunPretestsOnly,
		UseClarifications:     in.UseClarifications,
		PointsPrecision:       in.PointsPrecision,
		RateAll:               in.RateAll,
		RateDisqualified:      in.RateDisqualified,
		RatingFloor:           in.RatingFloor,
		RatingCeiling:         in.RatingCeiling,
		AccessCode:            in.AccessCode,
		Summary:               in.Summary,
	})
	if err != nil {
		return repositories.Contest{}, err
	}

	if _, err := tx.ExecContext(ctx, `UPDATE contests SET format_config = $2 WHERE id = $1`, contest.ID, cfgBytes); err != nil {
		return repositories.Contest{}, err
	}
	contest.FormatConfig = pqtype.NullRawMessage{RawMessage: cfgBytes, Valid: true}

	if _, err := setProblems(ctx, tx, q, contest.ID, in.Problems); err != nil {
		return repositories.Contest{}, err
	}
	if authorID != 0 {
		if err := q.AddContestAuthor(ctx, repositories.AddContestAuthorParams{
			ContestID: contest.ID,
			UserID:    authorID,
		}); err != nil {
			return repositories.Contest{}, err
		}
	}

	if err := tx.Commit(); err != nil {
		return repositories.Contest{}, err
	}
	return contest, nil
}

func contestScoringChanged(a, b repositories.Contest) bool {
	return !a.StartTime.Equal(b.StartTime) || !a.EndTime.Equal(b.EndTime) ||
		!reflect.DeepEqual(a.TimeLimit, b.TimeLimit) || derefI32(a.FrozenLastMinutes) != derefI32(b.FrozenLastMinutes) ||
		derefI32(a.PointsPrecision) != derefI32(b.PointsPrecision) || derefS(a.FormatName) != derefS(b.FormatName) ||
		!reflect.DeepEqual(parseFormatConfig(a.FormatConfig), parseFormatConfig(b.FormatConfig))
}

func (s *contestService) UpdateContest(ctx context.Context, key string, in ContestInput) (repositories.Contest, error) {
	if err := in.validate(false); err != nil {
		return repositories.Contest{}, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return repositories.Contest{}, err
	}
	defer tx.Rollback()
	q := s.repo.WithTx(tx)

	contestID, err := lockContest(ctx, tx, key)
	if err != nil {
		return repositories.Contest{}, err
	}
	before, err := q.GetContestByID(ctx, contestID)
	if err != nil {
		return repositories.Contest{}, err
	}
	contest, err := q.UpdateContest(ctx, repositories.UpdateContestParams{
		Key:                   key,
		Name:                  in.Name,
		Description:           in.Description,
		StartTime:             in.StartTime,
		EndTime:               in.EndTime,
		IsVisible:             in.IsVisible,
		IsRated:               in.IsRated,
		FormatName:            in.FormatName,
		OrganizationID:        in.OrganizationID,
		TimeLimit:             timeLimitMicros(in.TimeLimitSeconds),
		FrozenLastMinutes:     in.FrozenLastMinutes,
		IsOrganizationPrivate: in.IsOrganizationPrivate,
		HideProblemTags:       in.HideProblemTags,
		ScoreboardVisibility:  in.ScoreboardVisibility,
		RunPretestsOnly:       in.RunPretestsOnly,
		UseClarifications:     in.UseClarifications,
		PointsPrecision:       in.PointsPrecision,
		RateAll:               in.RateAll,
		RateDisqualified:      in.RateDisqualified,
		RatingFloor:           in.RatingFloor,
		RatingCeiling:         in.RatingCeiling,
		AccessCode:            in.AccessCode,
		Summary:               in.Summary,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repositories.Contest{}, ErrContestNotFound
		}
		return repositories.Contest{}, err
	}

	if in.FormatConfig != nil {
		cfgBytes, err := marshalFormatConfig(in.FormatConfig)
		if err != nil {
			return repositories.Contest{}, ValidationError{"invalid format_config"}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE contests SET format_config = $2 WHERE id = $1`, contest.ID, cfgBytes); err != nil {
			return repositories.Contest{}, err
		}
		contest.FormatConfig = pqtype.NullRawMessage{RawMessage: cfgBytes, Valid: true}
	}

	var rescore bool
	if in.Problems != nil {
		rescore, err = setProblems(ctx, tx, q, contest.ID, in.Problems)
		if err != nil {
			return repositories.Contest{}, err
		}
	}
	if rescore || contestScoringChanged(before, contest) {
		if _, err := s.recomputeContestInTx(ctx, tx, contest.ID); err != nil {
			return repositories.Contest{}, err
		}
	}

	if err := tx.Commit(); err != nil {
		return repositories.Contest{}, err
	}

	s.invalidateContestCaches(ctx, key)
	return contest, nil
}

func (s *contestService) DeleteContest(ctx context.Context, key string) error {
	rows, err := s.repo.DeleteContest(ctx, key)
	if err != nil {
		return err
	}
	if rows == 0 {
		return ErrContestNotFound
	}

	s.invalidateContestCaches(ctx, key)
	return nil
}

func (s *contestService) CloneContest(ctx context.Context, sourceKey, newKey, newName string, authorID int32) (repositories.Contest, error) {
	newKey = strings.TrimSpace(newKey)
	newName = strings.TrimSpace(newName)
	if !contestKeyRe.MatchString(newKey) {
		return repositories.Contest{}, ValidationError{"key must be 1-32 characters of letters, digits, underscore or hyphen"}
	}

	src, err := s.repo.GetContestByKey(ctx, sourceKey)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repositories.Contest{}, ErrContestNotFound
		}
		return repositories.Contest{}, err
	}
	if newName == "" {
		newName = src.Name + " (Copy)"
	}

	probs, err := s.repo.GetContestProblems(ctx, repositories.GetContestProblemsParams{ContestID: src.ID})
	if err != nil {
		return repositories.Contest{}, err
	}

	probInputs := make([]ContestProblemInput, 0, len(probs))
	for _, p := range probs {
		probInputs = append(probInputs, ContestProblemInput{
			ProblemCode: p.ProblemCode,
			Points:      p.Points,
			Partial:     p.Partial,
			Order:       p.Order,
			ShortName:   p.ShortName,
		})
	}

	var tlSec *int64
	if src.TimeLimit != nil && *src.TimeLimit > 0 {
		sec := *src.TimeLimit / 1_000_000
		tlSec = &sec
	}

	isHidden := false
	return s.CreateContest(ctx, ContestInput{
		Key:                   newKey,
		Name:                  newName,
		Description:           src.Description,
		StartTime:             src.StartTime,
		EndTime:               src.EndTime,
		IsVisible:             &isHidden,
		IsRated:               src.IsRated,
		FormatName:            src.FormatName,
		FormatConfig:          parseFormatConfig(src.FormatConfig),
		OrganizationID:        src.OrganizationID,
		TimeLimitSeconds:      tlSec,
		FrozenLastMinutes:     src.FrozenLastMinutes,
		IsOrganizationPrivate: src.IsOrganizationPrivate,
		HideProblemTags:       src.HideProblemTags,
		ScoreboardVisibility:  src.ScoreboardVisibility,
		RunPretestsOnly:       src.RunPretestsOnly,
		UseClarifications:     src.UseClarifications,
		PointsPrecision:       src.PointsPrecision,
		RateAll:               src.RateAll,
		RateDisqualified:      src.RateDisqualified,
		RatingFloor:           src.RatingFloor,
		RatingCeiling:         src.RatingCeiling,
		AccessCode:            src.AccessCode,
		Summary:               src.Summary,
		Problems:              probInputs,
	}, authorID)
}

func (s *contestService) loadAnnouncementsByContestID(ctx context.Context, contestID int32) ([]ContestAnnouncementItem, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, contest_id, COALESCE(title, ''), COALESCE(description, ''), created_at
		FROM contest_announcements
		WHERE contest_id = $1
		ORDER BY created_at DESC, id DESC
	`, contestID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := []ContestAnnouncementItem{}
	for rows.Next() {
		var a ContestAnnouncementItem
		if err := rows.Scan(&a.ID, &a.ContestID, &a.Title, &a.Description, &a.CreatedAt); err != nil {
			return nil, err
		}
		list = append(list, a)
	}
	return list, rows.Err()
}

func (s *contestService) ListAnnouncements(ctx context.Context, contestKey string, viewerID int32, isStaff bool) ([]ContestAnnouncementItem, error) {
	contest, err := s.repo.GetContestByKey(ctx, contestKey)
	if err != nil {
		return nil, ErrContestNotFound
	}
	accessible, err := s.perms.IsContestAccessible(ctx, contest.ID, viewerID, isStaff)
	if err != nil || !accessible {
		return nil, ErrContestInaccessible
	}
	return s.loadAnnouncementsByContestID(ctx, contest.ID)
}

func (s *contestService) CreateAnnouncement(ctx context.Context, contestKey, title, description string) (ContestAnnouncementItem, int32, error) {
	title = strings.TrimSpace(title)
	description = strings.TrimSpace(description)
	if title == "" && description == "" {
		return ContestAnnouncementItem{}, 0, ValidationError{"title or description is required"}
	}
	contest, err := s.repo.GetContestByKey(ctx, contestKey)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ContestAnnouncementItem{}, 0, ErrContestNotFound
		}
		return ContestAnnouncementItem{}, 0, err
	}

	var item ContestAnnouncementItem
	err = s.db.QueryRowContext(ctx, `
		INSERT INTO contest_announcements (contest_id, title, description)
		VALUES ($1, $2, $3)
		RETURNING id, contest_id, COALESCE(title, ''), COALESCE(description, ''), created_at
	`, contest.ID, title, description).Scan(&item.ID, &item.ContestID, &item.Title, &item.Description, &item.CreatedAt)
	if err != nil {
		return ContestAnnouncementItem{}, 0, err
	}
	return item, contest.ID, nil
}

func (s *contestService) DeleteAnnouncement(ctx context.Context, contestKey string, announcementID int32) error {
	contest, err := s.repo.GetContestByKey(ctx, contestKey)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrContestNotFound
		}
		return err
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM contest_announcements WHERE id = $1 AND contest_id = $2`, announcementID, contest.ID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrAnnouncementMissing
	}
	return nil
}

func (s *contestService) ListParticipations(ctx context.Context, contestKey string) ([]ContestParticipationAdminItem, error) {
	contest, err := s.repo.GetContestByKey(ctx, contestKey)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrContestNotFound
		}
		return nil, err
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT cp.id, cp.user_id, u.username, u.display_name,
		       COALESCE(cp.virtual, 0), cp.real_start,
		       COALESCE(cp.score, 0), COALESCE(cp.cumtime, 0),
		       COALESCE(cp.is_disqualified, FALSE)
		FROM contest_participations cp
		JOIN users u ON u.id = cp.user_id
		WHERE cp.contest_id = $1
		ORDER BY cp.virtual ASC, cp.score DESC, cp.cumtime ASC, cp.id ASC
	`, contest.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := []ContestParticipationAdminItem{}
	for rows.Next() {
		var p ContestParticipationAdminItem
		if err := rows.Scan(
			&p.ID, &p.UserID, &p.Username, &p.DisplayName,
			&p.Virtual, &p.RealStart, &p.Score, &p.Cumtime, &p.IsDisqualified,
		); err != nil {
			return nil, err
		}
		list = append(list, p)
	}
	return list, rows.Err()
}

func (s *contestService) SetDisqualified(ctx context.Context, contestKey string, participationID int32, disqualified bool) error {
	contest, err := s.repo.GetContestByKey(ctx, contestKey)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrContestNotFound
		}
		return err
	}

	var userID int32
	err = s.db.QueryRowContext(ctx, `
		UPDATE contest_participations
		SET is_disqualified = $3
		WHERE id = $1 AND contest_id = $2
		RETURNING user_id
	`, participationID, contest.ID, disqualified).Scan(&userID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrParticipationMissing
		}
		return err
	}

	if disqualified {
		_, _ = s.db.ExecContext(ctx, `
			UPDATE users SET current_contest_id = NULL
			WHERE id = $1 AND current_contest_id = $2
		`, userID, participationID)
	}

	s.invalidateContestCaches(ctx, contest.Key)
	return nil
}

func timeLimitMicros(seconds *int64) *int64 {
	if seconds == nil {
		return nil
	}
	micros := *seconds * 1_000_000
	return &micros
}

func (s *contestService) invalidateContestCaches(ctx context.Context, contestKey string) {
	cache.Invalidate(ctx, s.cache, cache.KeyContest(contestKey))
	cache.Invalidate(ctx, s.cache, cache.KeyContestProblems(contestKey))
	cache.InvalidatePrefix(ctx, s.cache, cache.ScoreboardPrefix(contestKey))
}

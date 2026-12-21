package services

import (
	"context"
	"database/sql"
	"time"

	"vnoj-refresh/internal/repositories"
	"vnoj-refresh/pkg/participation"
)

// PermissionService handles per-object permission checks.
type PermissionService struct {
	repo *repositories.Queries
	db   *sql.DB
}

func NewPermissionService(repo *repositories.Queries, db ...*sql.DB) *PermissionService {
	var conn *sql.DB
	if len(db) > 0 {
		conn = db[0]
	}
	return &PermissionService{repo: repo, db: conn}
}

// IsProblemAccessible checks if a user can view/submit a problem.
// Staff/superuser always have access.
// Otherwise:
// - public non-org-private problem
// - org-private problem where user is an org member
// - author/curator/tester
// - user is currently sitting in an open contest participation containing the problem
func (s *PermissionService) IsProblemAccessible(ctx context.Context, problemID, userID int32, isStaff bool) (bool, error) {
	if isStaff {
		return true, nil
	}
	if s.db != nil {
		ok, err := s.isProblemAccessibleOutsideContest(ctx, s.db, problemID, userID)
		if err != nil || ok || userID == 0 {
			return ok, err
		}
		return s.isProblemInCurrentContest(ctx, problemID, userID)
	}

	if userID == 0 {
		p, err := s.repo.GetProblemByID(ctx, problemID)
		if err != nil {
			return false, err
		}
		return derefB(p.IsPublic) && !derefB(p.IsOrganizationPrivate), nil
	}
	return s.repo.IsProblemAccessible(ctx, repositories.IsProblemAccessibleParams{
		ID:     problemID,
		UserID: userID,
	})
}

func (s *PermissionService) isProblemAccessibleOutsideContest(ctx context.Context, db repositories.DBTX, problemID, userID int32) (bool, error) {
	var ok bool
	err := db.QueryRowContext(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM problems p
				WHERE p.id = $1 AND p.deleted_at IS NULL AND (
					(p.is_public = TRUE AND COALESCE(p.is_organization_private, FALSE) = FALSE)
					OR ($2 > 0 AND EXISTS(SELECT 1 FROM problem_authors pa WHERE pa.problem_id = p.id AND pa.user_id = $2))
					OR ($2 > 0 AND EXISTS(SELECT 1 FROM problem_curators pc WHERE pc.problem_id = p.id AND pc.user_id = $2))
					OR ($2 > 0 AND EXISTS(SELECT 1 FROM problem_testers pt WHERE pt.problem_id = p.id AND pt.user_id = $2))
					OR ($2 > 0 AND p.is_organization_private = TRUE AND EXISTS(
						SELECT 1 FROM organization_members om
						WHERE om.organization_id = p.organization_id AND om.user_id = $2
					))
				)
			)
		`, problemID, userID).Scan(&ok)
	return ok, err
}

func (s *PermissionService) isProblemInCurrentContest(ctx context.Context, problemID, userID int32) (bool, error) {
	var startTime, endTime, realStart time.Time
	var timeLimit *int64
	var virtual *int32

	err := s.db.QueryRowContext(ctx, `
		SELECT c.start_time, c.end_time, (EXTRACT(EPOCH FROM c.time_limit) * 1000000)::bigint, cp.real_start, cp.virtual
		FROM users u
		JOIN contest_participations cp ON cp.id = u.current_contest_id AND cp.user_id = u.id
		JOIN contests c ON c.id = cp.contest_id
		JOIN contest_problems cprob ON cprob.contest_id = c.id
		WHERE u.id = $1
		  AND cprob.problem_id = $2
		  AND cp.is_disqualified = FALSE
	`, userID, problemID).Scan(&startTime, &endTime, &timeLimit, &realStart, &virtual)
	if err != nil {
		if err == sql.ErrNoRows {
			return false, nil
		}
		return false, err
	}

	w := participation.Window{
		ContestStart:    startTime,
		ContestEnd:      endTime,
		TimeLimitMicros: timeLimit,
		RealStart:       realStart,
		Virtual:         derefI32(virtual),
	}
	now := time.Now()
	if now.Before(startTime) && derefI32(virtual) == 0 {
		return false, nil
	}
	return !w.Ended(now), nil
}

// IsProblemEditable checks if a user is an author or curator of a problem.
func (s *PermissionService) IsProblemEditable(ctx context.Context, problemID, userID int32, isStaff bool) (bool, error) {
	if isStaff {
		return true, nil
	}
	isEditor, err := s.repo.IsProblemAuthorOrCurator(ctx, repositories.IsProblemAuthorOrCuratorParams{
		ProblemID: problemID,
		UserID:    userID,
	})
	if err != nil {
		return false, err
	}
	return isEditor, nil
}

// IsContestAccessible checks if a user can view a contest.
func (s *PermissionService) IsContestAccessible(ctx context.Context, contestID, userID int32, isStaff bool) (bool, error) {
	if isStaff {
		return true, nil
	}
	if s.db != nil {
		var ok bool
		err := s.db.QueryRowContext(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM contests c
				WHERE c.id = $1 AND (
					(c.is_visible = TRUE AND COALESCE(c.is_organization_private, FALSE) = FALSE)
					OR ($2 > 0 AND EXISTS(SELECT 1 FROM contest_authors ca WHERE ca.contest_id = c.id AND ca.user_id = $2))
					OR ($2 > 0 AND EXISTS(SELECT 1 FROM contest_curators cc WHERE cc.contest_id = c.id AND cc.user_id = $2))
					OR ($2 > 0 AND EXISTS(SELECT 1 FROM contest_testers ct WHERE ct.contest_id = c.id AND ct.user_id = $2))
					OR ($2 > 0 AND c.is_organization_private = TRUE AND (
						EXISTS(
							SELECT 1 FROM organization_members om
							WHERE om.organization_id = c.organization_id AND om.user_id = $2
						)
						OR EXISTS(
							SELECT 1 FROM contest_organizations co
							JOIN organization_members om ON om.organization_id = co.organization_id
							WHERE co.contest_id = c.id AND om.user_id = $2
						)
					))
				)
			)
		`, contestID, userID).Scan(&ok)
		return ok, err
	}
	return s.repo.IsContestAccessible(ctx, repositories.IsContestAccessibleParams{
		ID:     contestID,
		UserID: userID,
	})
}

// CanSeeSubmissionDetail checks if a user can see a submission's source code.
func (s *PermissionService) CanSeeSubmissionDetail(ctx context.Context, submissionID, userID int32, isStaff bool) (bool, error) {
	if isStaff {
		return true, nil
	}
	visibility, err := s.repo.GetSubmissionVisibility(ctx, submissionID)
	if err != nil {
		return false, err
	}
	if visibility.UserID == userID {
		return true, nil
	}

	mode := "F"
	if visibility.SubmissionSourceVisibilityMode != nil {
		mode = *visibility.SubmissionSourceVisibilityMode
	}

	switch mode {
	case "A":
		return true, nil
	case "S":
		solvedIDs, err := s.repo.GetUserSolvedProblemIDs(ctx, userID)
		if err != nil {
			return false, err
		}
		for _, id := range solvedIDs {
			if id == visibility.ProblemID {
				return true, nil
			}
		}
		return false, nil
	default:
		return false, nil
	}
}

func (s *PermissionService) GetProblemIDByCode(ctx context.Context, code string) (int32, error) {
	return s.repo.GetProblemIDByCode(ctx, code)
}

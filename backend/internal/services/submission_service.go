package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"vnoj-refresh/internal/cache"
	"vnoj-refresh/internal/queue"
	"vnoj-refresh/internal/repositories"
	"vnoj-refresh/pkg/participation"
)

// Submission limits.
const (
	MaxSourceLength = 65536
	// Spam protection: at most SubmitBurst submissions per SubmitWindowSeconds.
	SubmitWindowSeconds = 60.0
	SubmitBurst         = 10
	// RejudgePriority keeps rejudges behind live submissions.
	RejudgePriority = 3
)

var (
	ErrEmptySource               = errors.New("source code is empty")
	ErrSourceTooLong             = errors.New("source code exceeds the maximum length")
	ErrProblemNotFound           = errors.New("problem not found")
	ErrLanguageNotFound          = errors.New("unsupported language")
	ErrLanguageNotAllowed        = errors.New("language is not allowed for this problem")
	ErrUserBanned                = errors.New("you are banned from submitting to this problem")
	ErrRateLimited               = errors.New("too many submissions, slow down")
	ErrProblemInaccessible       = errors.New("you do not have access to this problem")
	ErrContestContextUnavailable = errors.New("failed to resolve submission contest context")
	ErrSubmissionContestConflict = errors.New("no active contest participation for this problem")
)

type SubmissionService struct {
	repo   *repositories.Queries
	db     *sql.DB
	rmq    *queue.RabbitMQ
	perms  *PermissionService
	cache  cache.Store
	logger *slog.Logger
}

func NewSubmissionService(repo *repositories.Queries, db *sql.DB, rmq *queue.RabbitMQ, perms *PermissionService, cacheStore cache.Store, logger *slog.Logger) *SubmissionService {
	return &SubmissionService{repo: repo, db: db, rmq: rmq, perms: perms, cache: cacheStore, logger: logger}
}

// validateSource applies the pure input checks that need no database access.
func validateSource(source string) error {
	if strings.TrimSpace(source) == "" {
		return ErrEmptySource
	}
	if len(source) > MaxSourceLength {
		return ErrSourceTooLong
	}
	return nil
}

type SubmissionResult struct {
	ID         int32
	ContestID  *int32
	ContestKey string
}

type submissionContest struct {
	id, participationID, problemID int32
	key                            string
}

// Lock the profile before reading the participation: a concurrent join or leave
// must either finish first or wait until both submission rows have been saved.
func resolveSubmissionContest(ctx context.Context, tx *sql.Tx, userID, problemID int32, contestKey string) (*submissionContest, error) {
	var current *int32
	if err := tx.QueryRowContext(ctx, `SELECT current_contest_id FROM users WHERE id = $1 FOR SHARE`, userID).Scan(&current); err != nil {
		return nil, fmt.Errorf("%w: load user: %w", ErrContestContextUnavailable, err)
	}
	if current != nil {
		contest := submissionContest{participationID: *current}
		var window participation.Window
		err := tx.QueryRowContext(ctx, `
			SELECT c.id, c.key, p.id, c.start_time, c.end_time,
			       (EXTRACT(EPOCH FROM c.time_limit) * 1000000)::bigint, cp.real_start, COALESCE(cp.virtual, 0)
			FROM contest_participations cp
			JOIN contests c ON c.id = cp.contest_id
			JOIN contest_problems p ON p.contest_id = c.id
			WHERE cp.id = $1 AND cp.user_id = $2 AND p.problem_id = $3 AND cp.is_disqualified = FALSE
			FOR SHARE`, *current, userID, problemID).Scan(&contest.id, &contest.key, &contest.problemID,
			&window.ContestStart, &window.ContestEnd, &window.TimeLimitMicros, &window.RealStart, &window.Virtual)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: load contest problem: %w", ErrContestContextUnavailable, err)
		}
		if err == nil && window.Virtual >= participation.Live && window.Open(time.Now()) {
			return &contest, nil
		}
	}
	// The key signals intent only. It cannot choose or veto the active contest.
	if contestKey != "" {
		return nil, ErrSubmissionContestConflict
	}
	return nil, nil
}

// Submit validates and queues a new submission, returning its committed scope.
func (s *SubmissionService) Submit(ctx context.Context, userID int32, problemCode, languageKey, source string, contestKey string, isStaff bool) (*SubmissionResult, error) {
	if err := validateSource(source); err != nil {
		return nil, err
	}

	problem, err := s.repo.GetProblemByCode(ctx, problemCode)
	if err != nil {
		return nil, ErrProblemNotFound
	}
	if problem.DeletedAt != nil && !isStaff {
		return nil, ErrProblemNotFound
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin transaction: %w", err)
	}
	defer tx.Rollback()
	qtx := s.repo.WithTx(tx)
	contest, err := resolveSubmissionContest(ctx, tx, userID, problem.ID, contestKey)
	if err != nil {
		return nil, err
	}
	result := &SubmissionResult{}
	if contest != nil {
		result.ContestID, result.ContestKey = &contest.id, contest.key
	} else if !isStaff {
		accessible, err := s.perms.isProblemAccessibleOutsideContest(ctx, tx, problem.ID, userID)
		if err != nil || !accessible {
			return nil, ErrProblemInaccessible
		}
	}

	language, err := qtx.GetLanguageByKey(ctx, strings.ToUpper(languageKey))
	if err != nil {
		return nil, ErrLanguageNotFound
	}

	// An empty allow-list means every language is permitted.
	allowed, err := qtx.GetProblemAllowedLanguages(ctx, problem.ID)
	if err != nil {
		return nil, fmt.Errorf("load allowed languages: %w", err)
	}
	if len(allowed) > 0 {
		permitted := false
		for _, l := range allowed {
			if l.ID == language.ID {
				permitted = true
				break
			}
		}
		if !permitted {
			return nil, ErrLanguageNotAllowed
		}
	}

	banned, err := qtx.IsUserBannedFromProblem(ctx, repositories.IsUserBannedFromProblemParams{
		ProblemID: problem.ID,
		UserID:    userID,
	})
	if err != nil {
		return nil, fmt.Errorf("check problem ban: %w", err)
	}
	if banned {
		return nil, ErrUserBanned
	}

	// Staff bypass the burst limit so rejudge tooling isn't throttled.
	if !isStaff {
		limited := false
		if s.cache != nil {
			allowed, _, err := s.cache.SlidingWindow(ctx, cache.KeySubmitRate(userID), SubmitBurst, time.Duration(SubmitWindowSeconds)*time.Second)
			if err == nil {
				if !allowed {
					limited = true
				}
			} else {
				// Cache error: fallback to SQL query
				recent, errSql := qtx.CountRecentSubmissionsByUser(ctx, repositories.CountRecentSubmissionsByUserParams{
					UserID:        userID,
					WindowSeconds: SubmitWindowSeconds,
				})
				if errSql == nil && recent >= SubmitBurst {
					limited = true
				}
			}
		} else {
			recent, err := qtx.CountRecentSubmissionsByUser(ctx, repositories.CountRecentSubmissionsByUserParams{
				UserID:        userID,
				WindowSeconds: SubmitWindowSeconds,
			})
			if err == nil && recent >= SubmitBurst {
				limited = true
			}
		}
		if limited {
			return nil, ErrRateLimited
		}
	}

	sub, err := qtx.CreateSubmission(ctx, repositories.CreateSubmissionParams{
		UserID:          userID,
		ProblemID:       problem.ID,
		LanguageID:      language.ID,
		ContestObjectID: result.ContestID,
	})
	if err != nil {
		return nil, fmt.Errorf("create submission: %w", err)
	}
	if err := qtx.CreateSubmissionSource(ctx, repositories.CreateSubmissionSourceParams{
		SubmissionID: sub.ID,
		Source:       source,
	}); err != nil {
		return nil, fmt.Errorf("save source: %w", err)
	}

	if contest != nil {
		if errPre := markContestSubmissionPretested(ctx, tx, contest.id, sub.ID); errPre != nil {
			return nil, errPre
		}
		_, err = qtx.CreateContestSubmission(ctx, repositories.CreateContestSubmissionParams{
			ParticipationID: contest.participationID,
			SubmissionID:    sub.ID,
			ProblemID:       contest.problemID,
			Points:          ptrFloat64(0),
		})
		if err != nil {
			return nil, fmt.Errorf("create contest submission: %w", err)
		}
		s.logger.Info("Submission attributed to contest",
			"submission_id", sub.ID, "contest_id", contest.id,
			"participation_id", contest.participationID, "contest_problem_id", contest.problemID)
	} else {
		// Not an error, but the usual cause of "my contest score did not move".
		s.logger.Debug("Submission is not a contest submission",
			"submission_id", sub.ID, "user_id", userID, "problem", problem.Code)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit submission: %w", err)
	}

	result.ID = sub.ID
	// Publish after commit: a queued task must always find its row.
	if err := s.rmq.PublishSubmission(ctx, queue.SubmissionTask{
		SubmissionID: int(sub.ID),
		ProblemCode:  problem.Code,
		LanguageKey:  language.Key,
		Source:       source,
	}); err != nil {
		// The row survives; an admin can rejudge it.
		s.logger.Error("Failed to queue submission", "submission_id", sub.ID, "error", err)
		return result, fmt.Errorf("queue submission: %w", err)
	}

	s.logger.Info("Submission queued", "submission_id", sub.ID,
		"user_id", userID, "problem", problem.Code, "language", language.Key)
	return result, nil
}

// markContestSubmissionPretested checks whether the contest runs pretests only
// inside tx so it never opens a second DB pool connection while holding the tx.
func markContestSubmissionPretested(ctx context.Context, tx *sql.Tx, contestID, submissionID int32) error {
	var runPretests bool
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(run_pretests_only, FALSE) FROM contests WHERE id = $1`, contestID).Scan(&runPretests); err != nil {
		return fmt.Errorf("check pretests flag: %w", err)
	}
	if runPretests {
		if _, err := tx.ExecContext(ctx, `UPDATE submissions SET is_pretested = TRUE WHERE id = $1`, submissionID); err != nil {
			return fmt.Errorf("mark submission pretested: %w", err)
		}
	}
	return nil
}

// ReconcileOrphanedSubmissions republishes submissions left in 'QU' older than
// minAge when they are neither in-flight nor queued locally (for example after
// a RabbitMQ outage or crash between tx.Commit and PublishSubmission).
func (s *SubmissionService) ReconcileOrphanedSubmissions(ctx context.Context, minAge time.Duration, isActive func(int) bool) (int, error) {
	if s.rmq == nil || !s.rmq.IsHealthy() {
		return 0, nil
	}
	cutoff := time.Now().Add(-minAge)
	rows, err := s.db.QueryContext(ctx, `
		SELECT s.id, p.code, l.key, COALESCE(ss.source, '')
		FROM submissions s
		JOIN problems p ON s.problem_id = p.id
		JOIN languages l ON s.language_id = l.id
		LEFT JOIN submission_sources ss ON ss.submission_id = s.id
		WHERE s.status = 'QU' AND s.date < $1
		ORDER BY s.id ASC
		LIMIT 50
	`, cutoff)
	if err != nil {
		return 0, err
	}
	defer rows.Close()

	var tasks []queue.SubmissionTask
	for rows.Next() {
		var t queue.SubmissionTask
		if err := rows.Scan(&t.SubmissionID, &t.ProblemCode, &t.LanguageKey, &t.Source); err != nil {
			return 0, err
		}
		if isActive != nil && isActive(t.SubmissionID) {
			continue
		}
		tasks = append(tasks, t)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}

	republished := 0
	for _, t := range tasks {
		if err := s.rmq.PublishSubmission(ctx, t); err != nil {
			s.logger.Error("Reconcile publish failed", "submission_id", t.SubmissionID, "error", err)
			return republished, err
		}
		republished++
	}
	return republished, nil
}

// Rejudge resets a submission and puts it back on the queue.
func (s *SubmissionService) Rejudge(ctx context.Context, submissionID int32) error {
	data, err := s.repo.GetSubmissionDataForJudge(ctx, submissionID)
	if err != nil {
		return fmt.Errorf("load submission %d: %w", submissionID, err)
	}

	if err := s.repo.ResetSubmissionForRejudge(ctx, submissionID); err != nil {
		return fmt.Errorf("reset submission: %w", err)
	}
	if err := s.repo.DeleteSubmissionTestCases(ctx, submissionID); err != nil {
		return fmt.Errorf("clear test cases: %w", err)
	}

	return s.rmq.PublishSubmission(ctx, queue.SubmissionTask{
		SubmissionID: int(submissionID),
		ProblemCode:  data.ProblemCode,
		LanguageKey:  data.LanguageKey,
		Source:       data.Source,
		Priority:     RejudgePriority,
		IsRejudge:    true,
	})
}

// RejudgeFilter narrows a batch rejudge. Nil fields mean "no filter".
type RejudgeFilter struct {
	LanguageID *int32
	Result     *string
}

// BatchRejudge requeues every matching submission for a problem. It runs
// synchronously; callers that need it in the background should use a goroutine
// with their own context, since the request context dies with the response.
func (s *SubmissionService) BatchRejudge(ctx context.Context, problemCode string, filter RejudgeFilter) (int, error) {
	problem, err := s.repo.GetProblemByCode(ctx, problemCode)
	if err != nil {
		return 0, ErrProblemNotFound
	}

	ids, err := s.repo.ListSubmissionIDsForRejudge(ctx, repositories.ListSubmissionIDsForRejudgeParams{
		ProblemID:  problem.ID,
		LanguageID: filter.LanguageID,
		Result:     nullStringPtr(filter.Result),
	})
	if err != nil {
		return 0, fmt.Errorf("list submissions: %w", err)
	}

	queued := 0
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return queued, err
		}
		if err := s.rmq.PublishRejudge(ctx, queue.RejudgeTask{
			SubmissionID: int(id),
			Priority:     RejudgePriority,
		}); err != nil {
			return queued, fmt.Errorf("enqueue rejudge %d: %w", id, err)
		}
		queued++
	}

	s.logger.Info("Batch rejudge queued", "problem", problemCode, "queued", queued, "total", len(ids))
	return queued, nil
}

// nullStringPtr normalizes an empty filter value to NULL (no filter).
func nullStringPtr(v *string) *string {
	if v == nil || *v == "" {
		return nil
	}
	return v
}

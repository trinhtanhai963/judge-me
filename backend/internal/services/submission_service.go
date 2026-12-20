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
	ErrEmptySource         = errors.New("source code is empty")
	ErrSourceTooLong       = errors.New("source code exceeds the maximum length")
	ErrProblemNotFound     = errors.New("problem not found")
	ErrLanguageNotFound    = errors.New("unsupported language")
	ErrLanguageNotAllowed  = errors.New("language is not allowed for this problem")
	ErrUserBanned          = errors.New("you are banned from submitting to this problem")
	ErrRateLimited               = errors.New("too many submissions, slow down")
	ErrProblemInaccessible       = errors.New("you do not have access to this problem")
	ErrContestContextUnavailable = errors.New("failed to resolve submission contest context")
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

// Submit validates and queues a new submission, returning its ID.
func (s *SubmissionService) Submit(ctx context.Context, userID int32, problemCode, languageKey, source string, contestKey string, isStaff bool) (int32, error) {
	if err := validateSource(source); err != nil {
		return 0, err
	}

	problem, err := s.repo.GetProblemByCode(ctx, problemCode)
	if err != nil {
		return 0, ErrProblemNotFound
	}
	if problem.DeletedAt != nil && !isStaff {
		return 0, ErrProblemNotFound
	}

	accessible, err := s.perms.IsProblemAccessible(ctx, problem.ID, userID, isStaff)
	if err != nil || !accessible {
		return 0, ErrProblemInaccessible
	}

	// Contest association. Ported from judge/views/problem.py:329-345 +
	// get_contest_problem() at :50 — the rule is deliberately simple: if the user
	// is sitting in a contest (current_contest is set) and the problem belongs to
	// THAT contest, the submission is a contest submission. There is no time
	// check here on purpose: ContestMiddleware already cleared the participation
	// if its window closed, so reaching this point means the window is open.
	var contestID *int32
	var contestProbID *int32
	var participationID *int32

	user, errU := s.repo.GetUserByID(ctx, userID)
	if errU != nil {
		return 0, fmt.Errorf("%w: load user %d: %w", ErrContestContextUnavailable, userID, errU)
	}
	if user.CurrentContestID != nil {
		// users.current_contest_id stores a *participation* id, not a contest id.
		part, errPart := s.repo.GetContestParticipationByID(ctx, *user.CurrentContestID)
		if errPart != nil {
			return 0, fmt.Errorf("%w: load participation %d: %w", ErrContestContextUnavailable, *user.CurrentContestID, errPart)
		}
		// An explicit contest_key that disagrees with the contest the user is
		// actually in is ignored — they must join it first.
		matched := true
		if contestKey != "" {
			var errMatch error
			matched, errMatch = s.contestKeyMatches(ctx, contestKey, part.ContestID)
			if errMatch != nil {
				return 0, fmt.Errorf("%w: lookup contest %q: %w", ErrContestContextUnavailable, contestKey, errMatch)
			}
		}
		if matched {
			cProb, errCP := s.repo.GetContestProblemForSubmit(ctx, repositories.GetContestProblemForSubmitParams{
				ContestID: part.ContestID,
				ProblemID: problem.ID,
			})
			switch {
			case errCP == nil:
				contestID = &part.ContestID
				contestProbID = &cProb.ContestProblemID
				participationID = &part.ID
			case errors.Is(errCP, sql.ErrNoRows):
				// Normal: submitting a problem outside the contest while in one.
				s.logger.Debug("submit: problem not in current contest",
					"user_id", userID, "problem_id", problem.ID, "contest_id", part.ContestID)
			default:
				return 0, fmt.Errorf("%w: lookup contest problem: %w", ErrContestContextUnavailable, errCP)
			}
		}
	}

	language, err := s.repo.GetLanguageByKey(ctx, strings.ToUpper(languageKey))
	if err != nil {
		return 0, ErrLanguageNotFound
	}

	// An empty allow-list means every language is permitted.
	allowed, err := s.repo.GetProblemAllowedLanguages(ctx, problem.ID)
	if err != nil {
		return 0, fmt.Errorf("load allowed languages: %w", err)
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
			return 0, ErrLanguageNotAllowed
		}
	}

	banned, err := s.repo.IsUserBannedFromProblem(ctx, repositories.IsUserBannedFromProblemParams{
		ProblemID: problem.ID,
		UserID:    userID,
	})
	if err != nil {
		return 0, fmt.Errorf("check problem ban: %w", err)
	}
	if banned {
		return 0, ErrUserBanned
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
				recent, errSql := s.repo.CountRecentSubmissionsByUser(ctx, repositories.CountRecentSubmissionsByUserParams{
					UserID:        userID,
					WindowSeconds: SubmitWindowSeconds,
				})
				if errSql == nil && recent >= SubmitBurst {
					limited = true
				}
			}
		} else {
			recent, err := s.repo.CountRecentSubmissionsByUser(ctx, repositories.CountRecentSubmissionsByUserParams{
				UserID:        userID,
				WindowSeconds: SubmitWindowSeconds,
			})
			if err == nil && recent >= SubmitBurst {
				limited = true
			}
		}
		if limited {
			return 0, ErrRateLimited
		}
	}

	// The submission row and its source must land together, or not at all.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin transaction: %w", err)
	}
	defer tx.Rollback()

	qtx := s.repo.WithTx(tx)
	sub, err := qtx.CreateSubmission(ctx, repositories.CreateSubmissionParams{
		UserID:          userID,
		ProblemID:       problem.ID,
		LanguageID:      language.ID,
		ContestObjectID: contestID,
	})
	if err != nil {
		return 0, fmt.Errorf("create submission: %w", err)
	}
	if err := qtx.CreateSubmissionSource(ctx, repositories.CreateSubmissionSourceParams{
		SubmissionID: sub.ID,
		Source:       source,
	}); err != nil {
		return 0, fmt.Errorf("save source: %w", err)
	}

	if participationID != nil && contestProbID != nil {
		if errPre := markContestSubmissionPretested(ctx, tx, *contestID, sub.ID); errPre != nil {
			return 0, errPre
		}
		_, err = qtx.CreateContestSubmission(ctx, repositories.CreateContestSubmissionParams{
			ParticipationID: *participationID,
			SubmissionID:    sub.ID,
			ProblemID:       *contestProbID,
			Points:          ptrFloat64(0),
		})
		if err != nil {
			return 0, fmt.Errorf("create contest submission: %w", err)
		}
		s.logger.Info("Submission attributed to contest",
			"submission_id", sub.ID, "contest_id", *contestID,
			"participation_id", *participationID, "contest_problem_id", *contestProbID)
	} else {
		// Not an error, but the usual cause of "my contest score did not move".
		s.logger.Debug("Submission is not a contest submission",
			"submission_id", sub.ID, "user_id", userID, "problem", problem.Code)
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit submission: %w", err)
	}

	// Publish after commit: a queued task must always find its row.
	if err := s.rmq.PublishSubmission(ctx, queue.SubmissionTask{
		SubmissionID: int(sub.ID),
		ProblemCode:  problem.Code,
		LanguageKey:  language.Key,
		Source:       source,
	}); err != nil {
		// The row survives; an admin can rejudge it.
		s.logger.Error("Failed to queue submission", "submission_id", sub.ID, "error", err)
		return sub.ID, fmt.Errorf("queue submission: %w", err)
	}

	s.logger.Info("Submission queued", "submission_id", sub.ID,
		"user_id", userID, "problem", problem.Code, "language", language.Key)
	return sub.ID, nil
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
// contestKeyMatches reports whether the given key names the contest the user is
// already in. Used only to reject a mismatched explicit contest_key.
func (s *SubmissionService) contestKeyMatches(ctx context.Context, key string, contestID int32) (bool, error) {
	contest, err := s.repo.GetContestByKey(ctx, key)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	return contest.ID == contestID, nil
}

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

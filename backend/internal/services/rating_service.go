package services

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"math"
	"time"

	"vnoj-refresh/internal/repositories"
	"vnoj-refresh/pkg/rating"
)

var ErrContestNotRated = errors.New("contest is not rated")

// RatingService recomputes contest ratings. It is the Go port of
// judge/ratings.py:rate_contest(); the ordering, filters and rounding must stay
// aligned with that function or the two systems will diverge.
type RatingService interface {
	// RateContest recalculates ratings for one contest and returns how many
	// participants were rated.
	RateContest(ctx context.Context, contestKey string) (int, error)
}

type ratingService struct {
	repo   *repositories.Queries
	db     *sql.DB
	logger *slog.Logger
}

func NewRatingService(repo *repositories.Queries, db *sql.DB, logger *slog.Logger) RatingService {
	return &ratingService{repo: repo, db: db, logger: logger}
}

func (s *ratingService) RateContest(ctx context.Context, contestKey string) (int, error) {
	contest, err := s.repo.GetContestByKey(ctx, contestKey)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrContestNotFound
		}
		return 0, err
	}
	if !derefB(contest.IsRated) {
		return 0, ErrContestNotRated
	}

	candidates, err := s.repo.GetRatingCandidates(ctx, repositories.GetRatingCandidatesParams{
		ContestID:        contest.ID,
		RateAll:          derefB(contest.RateAll),
		RateDisqualified: derefB(contest.RateDisqualified),
		RatingFloor:      contest.RatingFloor,
		RatingCeiling:    contest.RatingCeiling,
	})
	if err != nil {
		return 0, err
	}
	if len(candidates) == 0 {
		return 0, nil
	}

	// The query already sorts by (is_disqualified, -score, cumtime, tiebreaker),
	// which is exactly the key tie_ranker() groups on.
	equal := make([]bool, len(candidates))
	for i := 1; i < len(candidates); i++ {
		p, c := candidates[i-1], candidates[i]
		equal[i] = derefF(p.Score) == derefF(c.Score) &&
			derefF(p.Cumtime) == derefF(c.Cumtime) &&
			derefF(p.Tiebreaker) == derefF(c.Tiebreaker)
	}
	ranking := rating.TieRanker(equal)

	userIDs := make([]int32, len(candidates))
	oldMean := make([]float64, len(candidates))
	timesRanked := make([]int, len(candidates))
	idxByUser := make(map[int32]int, len(candidates))
	for i, cand := range candidates {
		userIDs[i] = cand.UserID
		oldMean[i] = cand.LastMean
		timesRanked[i] = int(cand.TimesRanked)
		idxByUser[cand.UserID] = i
	}

	// Past performances, most recent contest first (the query orders by
	// contests.end_time DESC, so appending preserves that order per user).
	historical := make([][]float64, len(candidates))
	for i := range historical {
		historical[i] = []float64{}
	}
	history, err := s.repo.GetHistoricalPerformances(ctx, userIDs)
	if err != nil {
		return 0, err
	}
	for _, h := range history {
		if idx, ok := idxByUser[h.UserID]; ok && h.Performance != nil {
			historical[idx] = append(historical[idx], *h.Performance)
		}
	}

	res := rating.Recalculate(ranking, oldMean, timesRanked, historical)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	q := s.repo.WithTx(tx)

	// Re-rating an already-rated contest must replace, not stack, its ratings.
	if err := q.DeleteRatingsForContest(ctx, contest.ID); err != nil {
		return 0, err
	}

	now := time.Now()
	for i, cand := range candidates {
		// ranking[i] is fractional on ties (Elo-MMR averages them); the column
		// is INTEGER, so round rather than truncate.
		rank := int32(math.Round(ranking[i]))
		newRating := int32(res.Rating[i])
		if _, err := q.CreateRating(ctx, repositories.CreateRatingParams{
			UserID:          cand.UserID,
			ContestID:       contest.ID,
			ParticipationID: cand.ParticipationID,
			Rank:            &rank,
			Rating:          &newRating,
			Mean:            &res.Mean[i],
			Performance:     &res.Performance[i],
			Volatility:      nil, // Elo-MMR has no volatility term; kept for schema parity.
			LastRated:       &now,
		}); err != nil {
			return 0, err
		}
	}

	// users.rating always mirrors the newest Rating row of each participant.
	if err := q.SyncUserRatingsForContest(ctx, contest.ID); err != nil {
		return 0, err
	}

	if err := tx.Commit(); err != nil {
		return 0, err
	}

	s.logger.Info("contest rated", "contest", contestKey, "participants", len(candidates))
	return len(candidates), nil
}

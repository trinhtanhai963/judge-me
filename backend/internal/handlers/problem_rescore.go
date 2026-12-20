package handlers

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"strconv"
	"time"

	"github.com/gofiber/fiber/v2"

	"vnoj-refresh/internal/cache"
	"vnoj-refresh/internal/repositories"
	"vnoj-refresh/internal/services"
	"vnoj-refresh/pkg/scoring"
)

// ProblemRescoreHandler owns BulkRescore with exact DMOJ/VNOJ batch scoring,
// contest_submissions updates, participation recomputation, stats, cache invalidation,
// and WebSocket notifications.
type ProblemRescoreHandler struct {
	db      *sql.DB
	repo    *repositories.Queries
	cache   cache.Store
	contest services.ContestService
	probSvc *services.ProblemService
	userSvc *services.UserService
	hub     *Hub
}

func NewProblemRescoreHandler(
	db *sql.DB,
	repo *repositories.Queries,
	cacheStore cache.Store,
	contest services.ContestService,
	probSvc *services.ProblemService,
	userSvc *services.UserService,
	hub *Hub,
) *ProblemRescoreHandler {
	// Clear unused placeholder types if any.
	return &ProblemRescoreHandler{
		db:      db,
		repo:    repo,
		cache:   cacheStore,
		contest: contest,
		probSvc: probSvc,
		userSvc: userSvc,
		hub:     hub,
	}
}

// ComputeRescoreUpdates computes new case_points/case_total/points for completed
// submissions that have at least one saved submission_test_cases row.
// Submissions without saved test cases are left untouched (never zeroed/corrupted).
func ComputeRescoreUpdates(
	casesBySub map[int32][]scoring.CaseResult,
	problemPoints float64,
	problemPartial bool,
) map[int32]struct {
	CasePoints float64
	CaseTotal  float64
	Points     float64
} {
	out := make(map[int32]struct {
		CasePoints float64
		CaseTotal  float64
		Points     float64
	}, len(casesBySub))

	for subID, cases := range casesBySub {
		if len(cases) == 0 {
			continue
		}
		summary := scoring.SummarizeCases(cases)
		pts := scoring.ScaleProblemPoints(summary.CasePoints, summary.CaseTotal, problemPoints, problemPartial)
		out[subID] = struct {
			CasePoints float64
			CaseTotal  float64
			Points     float64
		}{
			CasePoints: summary.CasePoints,
			CaseTotal:  summary.CaseTotal,
			Points:     pts,
		}
	}
	return out
}

// BulkRescore handles POST /api/v1/problems/:code/rescore (staff only).
func (h *ProblemRescoreHandler) BulkRescore(c *fiber.Ctx) error {
	code := c.Params("code")
	problem, err := h.repo.GetProblemByCode(c.Context(), code)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fiber.NewError(fiber.StatusNotFound, "problem not found")
		}
		return fiber.NewError(fiber.StatusInternalServerError, "failed to load problem")
	}

	var req struct {
		Preview bool `json:"preview"`
	}
	if len(c.Body()) > 0 {
		if err := c.BodyParser(&req); err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
		}
	}

	ctx := c.Context()
	// Exact eligible set shared identically by preview and apply: completed
	// submissions on this problem that have >= 1 saved submission_test_cases row.
	var eligible int64
	if err := h.db.QueryRowContext(ctx, `
		SELECT COUNT(DISTINCT s.id)
		FROM submissions s
		JOIN submission_test_cases stc ON stc.submission_id = s.id
		WHERE s.problem_id = $1 AND s.status = 'D'
	`, problem.ID).Scan(&eligible); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to count eligible submissions")
	}
	if req.Preview {
		return c.JSON(fiber.Map{
			"problem":  code,
			"preview":  true,
			"affected": eligible,
		})
	}

	problemPartial := problem.Partial != nil && *problem.Partial

	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to begin transaction")
	}
	defer tx.Rollback()

	// Exact DMOJ/VNOJ batch aggregation in SQL (matches scoring.SummarizeCases):
	// non-batched cases (COALESCE(batch,0) = 0) sum directly; each non-zero batch
	// contributes MIN(points) and MAX(total).
	rows, err := tx.QueryContext(ctx, `
		WITH target_subs AS (
			SELECT s.id, s.user_id, COALESCE(s.points, 0) AS old_points
			FROM submissions s
			WHERE s.problem_id = $1
			  AND s.status = 'D'
			  AND EXISTS (SELECT 1 FROM submission_test_cases stc WHERE stc.submission_id = s.id)
		),
		unbatched AS (
			SELECT stc.submission_id,
			       SUM(COALESCE(stc.points, 0)) AS cp,
			       SUM(COALESCE(stc.total, 0)) AS ct
			FROM submission_test_cases stc
			JOIN target_subs ts ON ts.id = stc.submission_id
			WHERE COALESCE(stc.batch, 0) = 0
			GROUP BY stc.submission_id
		),
		batched AS (
			SELECT stc.submission_id,
			       stc.batch,
			       MIN(COALESCE(stc.points, 0)) AS cp,
			       MAX(COALESCE(stc.total, 0)) AS ct
			FROM submission_test_cases stc
			JOIN target_subs ts ON ts.id = stc.submission_id
			WHERE COALESCE(stc.batch, 0) <> 0
			GROUP BY stc.submission_id, stc.batch
		),
		batched_sum AS (
			SELECT submission_id, SUM(cp) AS cp, SUM(ct) AS ct
			FROM batched
			GROUP BY submission_id
		),
		agg AS (
			SELECT ts.id AS submission_id,
			       ts.user_id,
			       ts.old_points,
			       ROUND((COALESCE(u.cp, 0) + COALESCE(b.cp, 0))::numeric, 3)::double precision AS cp,
			       ROUND((COALESCE(u.ct, 0) + COALESCE(b.ct, 0))::numeric, 3)::double precision AS ct
			FROM target_subs ts
			LEFT JOIN unbatched u ON u.submission_id = ts.id
			LEFT JOIN batched_sum b ON b.submission_id = ts.id
		),
		updated AS (
			UPDATE submissions s
			SET case_points = agg.cp,
			    case_total = agg.ct,
			    points = CASE
			        WHEN agg.ct <= 0 THEN 0
			        WHEN $2 = TRUE THEN ROUND((agg.cp / agg.ct * $3)::numeric, 3)::double precision
			        WHEN ROUND((agg.cp / agg.ct * $3)::numeric, 3)::double precision = $3 THEN $3
			        ELSE 0
			    END
			FROM agg
			WHERE s.id = agg.submission_id
			RETURNING s.id, agg.user_id, agg.cp, agg.ct, s.points, agg.old_points
		)
		SELECT id, user_id, cp, ct, points, old_points FROM updated
	`, problem.ID, problemPartial, problem.Points)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "bulk rescore failed")
	}

	userSet := make(map[int32]struct{})
	var rescored int64
	subTotals := make(map[int32]struct{ cp, ct float64 })
	for rows.Next() {
		var id, uid int32
		var cp, ct, newPts, oldPts float64
		if err := rows.Scan(&id, &uid, &cp, &ct, &newPts, &oldPts); err != nil {
			rows.Close()
			return fiber.NewError(fiber.StatusInternalServerError, "failed to scan rescore row")
		}
		rescored++
		subTotals[id] = struct{ cp, ct float64 }{cp: cp, ct: ct}
		if math.Abs(newPts-oldPts) > 1e-9 {
			userSet[uid] = struct{}{}
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fiber.NewError(fiber.StatusInternalServerError, "failed to iterate rescore rows")
	}
	if err := rows.Close(); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to close rescore rows")
	}

	// Single scoped SQL bulk UPDATE on contest_submissions matching exact live
	// scoring semantics (MIN(points)/MAX(total) per batch, both partial flags).
	csRows, err := tx.QueryContext(ctx, `
		WITH target_subs AS (
			SELECT s.id
			FROM submissions s
			WHERE s.problem_id = $1
			  AND s.status = 'D'
			  AND EXISTS (SELECT 1 FROM submission_test_cases stc WHERE stc.submission_id = s.id)
		),
		unbatched AS (
			SELECT stc.submission_id,
			       SUM(COALESCE(stc.points, 0)) AS cp,
			       SUM(COALESCE(stc.total, 0)) AS ct
			FROM submission_test_cases stc
			JOIN target_subs ts ON ts.id = stc.submission_id
			WHERE COALESCE(stc.batch, 0) = 0
			GROUP BY stc.submission_id
		),
		batched AS (
			SELECT stc.submission_id,
			       stc.batch,
			       MIN(COALESCE(stc.points, 0)) AS cp,
			       MAX(COALESCE(stc.total, 0)) AS ct
			FROM submission_test_cases stc
			JOIN target_subs ts ON ts.id = stc.submission_id
			WHERE COALESCE(stc.batch, 0) <> 0
			GROUP BY stc.submission_id, stc.batch
		),
		batched_sum AS (
			SELECT submission_id, SUM(cp) AS cp, SUM(ct) AS ct
			FROM batched
			GROUP BY submission_id
		),
		agg AS (
			SELECT ts.id AS submission_id,
			       ROUND((COALESCE(u.cp, 0) + COALESCE(b.cp, 0))::numeric, 3)::double precision AS cp,
			       ROUND((COALESCE(u.ct, 0) + COALESCE(b.ct, 0))::numeric, 3)::double precision AS ct
			FROM target_subs ts
			LEFT JOIN unbatched u ON u.submission_id = ts.id
			LEFT JOIN batched_sum b ON b.submission_id = ts.id
		),
		updated_cs AS (
			UPDATE contest_submissions cs
			SET points = CASE
				WHEN agg.ct <= 0 THEN 0
				WHEN COALESCE(cp.partial, FALSE) AND COALESCE(p.partial, FALSE)
					THEN ROUND((agg.cp / agg.ct * cp.points)::numeric, 3)::double precision
				WHEN ROUND((agg.cp / agg.ct * cp.points)::numeric, 3)::double precision = cp.points
					THEN cp.points
				ELSE 0
			END
			FROM agg, contest_problems cp, problems p
			WHERE cs.submission_id = agg.submission_id
			  AND cp.id = cs.problem_id
			  AND p.id = cp.problem_id
			  AND p.id = $1
			RETURNING cs.id, cs.participation_id, cp.contest_id
		)
		SELECT id, participation_id, contest_id FROM updated_cs
	`, problem.ID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "bulk contest rescore failed")
	}

	var updatedCS int
	affectedParts := make(map[int32]int32)
	affectedContests := make(map[int32]struct{})
	for csRows.Next() {
		var csID, partID, contestID int32
		if err := csRows.Scan(&csID, &partID, &contestID); err != nil {
			csRows.Close()
			return fiber.NewError(fiber.StatusInternalServerError, "failed to scan updated contest submission")
		}
		updatedCS++
		affectedParts[partID] = contestID
		affectedContests[contestID] = struct{}{}
	}
	if err := csRows.Err(); err != nil {
		csRows.Close()
		return fiber.NewError(fiber.StatusInternalServerError, "failed to iterate contest submissions")
	}
	if err := csRows.Close(); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to close contest submissions rows")
	}

	if err := tx.Commit(); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to commit rescore")
	}

	// Post-commit recomputations using existing services (bounded timeout).
	bgCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var recomputedParts int
	var recomputeErrs []string
	if h.contest != nil {
		for partID := range affectedParts {
			if err := h.contest.RecomputeParticipation(bgCtx, partID); err != nil {
				recomputeErrs = append(recomputeErrs, "participation:"+strconv.Itoa(int(partID))+": "+err.Error())
			} else {
				recomputedParts++
			}
		}
	}
	if h.probSvc != nil {
		if err := h.probSvc.UpdateStats(bgCtx, problem.ID); err != nil {
			recomputeErrs = append(recomputeErrs, "problem_stats: "+err.Error())
		}
	}
	if h.userSvc != nil {
		for uid := range userSet {
			if err := h.userSvc.CalculatePoints(bgCtx, uid); err != nil {
				recomputeErrs = append(recomputeErrs, "user_points:"+strconv.Itoa(int(uid))+": "+err.Error())
			}
		}
	}

	cache.InvalidatePrefix(bgCtx, h.cache, "prob-rank:"+code+":")
	cache.InvalidatePrefix(bgCtx, h.cache, cache.ProblemDetailPrefix(code))
	for cid := range affectedContests {
		_, _ = h.db.ExecContext(bgCtx, `DELETE FROM contest_replay_snapshots WHERE contest_id = $1`, cid)
		var cKey string
		if err := h.db.QueryRowContext(bgCtx, `SELECT key FROM contests WHERE id = $1`, cid).Scan(&cKey); err == nil && cKey != "" {
			cache.InvalidatePrefix(bgCtx, h.cache, cache.ScoreboardPrefix(cKey))
			cache.InvalidatePrefix(bgCtx, h.cache, "contest-replay:"+cKey)
			cache.InvalidatePrefix(bgCtx, h.cache, "contest-stats:"+cKey)
		}
		if h.hub != nil {
			h.hub.BroadcastContestUpdate(int(cid), fiber.Map{
				"type":    "update",
				"reason":  "rescore",
				"problem": code,
			})
		}
	}

	resp := fiber.Map{
		"problem":                   code,
		"rescored":                  rescored,
		"eligible":                  eligible,
		"contest_submissions":       updatedCS,
		"recomputed_participations": recomputedParts,
		"affected_users":            len(userSet),
		"affected_contests":         len(affectedContests),
		"version":                   strconv.FormatInt(time.Now().Unix(), 10),
	}
	if len(recomputeErrs) > 0 {
		resp["recompute_errors"] = recomputeErrs
	}
	return c.JSON(resp)
}

package handlers

import (
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"

	"vnoj-refresh/internal/cache"
	"vnoj-refresh/internal/handlers/middleware"
	"vnoj-refresh/internal/queue"
	"vnoj-refresh/internal/repositories"
	"vnoj-refresh/internal/services"
	"vnoj-refresh/pkg/participation"
	"vnoj-refresh/pkg/plagiarism"
)

const (
	replaySnapshotVersion = 1
	plagiarismBatchSize   = 500
	eventFeedBatchSize    = 500
	exportBatchSize       = 500
)

// ContestExtrasHandler serves Wave 3 features: Winnowing/MOSS plagiarism checks,
// compressed contest replay snapshots & deltas, CLICS NDJSON event feed, stats,
// iCal feed, contest tags, bulk make-problems-public, and streaming ZIP export.
type ContestExtrasHandler struct {
	db        *sql.DB
	repo      *repositories.Queries
	cache     cache.Store
	perms     *services.PermissionService
	plagQueue *queue.PlagiarismQueue
	mossCfg   plagiarism.MOSSConfig
	now       func() time.Time
}

func NewContestExtrasHandler(db *sql.DB, repo *repositories.Queries, cacheStore cache.Store) *ContestExtrasHandler {
	return &ContestExtrasHandler{
		db:    db,
		repo:  repo,
		cache: cacheStore,
		now:   time.Now,
	}
}

// SetPermissionService wires PermissionService for contest visibility checks.
func (h *ContestExtrasHandler) SetPermissionService(p *services.PermissionService) {
	h.perms = p
}

// SetPlagiarismQueue wires the background plagiarism worker pool / RabbitMQ hook.
func (h *ContestExtrasHandler) SetPlagiarismQueue(q *queue.PlagiarismQueue) {
	h.plagQueue = q
}

// SetMOSSConfig configures the optional (disabled-by-default) MOSS adapter.
func (h *ContestExtrasHandler) SetMOSSConfig(cfg plagiarism.MOSSConfig) {
	h.mossCfg = cfg
}

func (h *ContestExtrasHandler) currentTime() time.Time {
	if h.now != nil {
		return h.now()
	}
	return time.Now()
}

func derefBoolPtr(p *bool) bool {
	return p != nil && *p
}

func derefStrPtr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func derefI32Ptr(p *int32) int32 {
	if p == nil {
		return 0
	}
	return *p
}

func isPublicContest(contest repositories.Contest) bool {
	return derefBoolPtr(contest.IsVisible) && !derefBoolPtr(contest.IsOrganizationPrivate)
}

func computeContestFrozenAt(contest repositories.Contest) *time.Time {
	mins := derefI32Ptr(contest.FrozenLastMinutes)
	if mins <= 0 {
		return nil
	}
	t := contest.EndTime.Add(-time.Duration(mins) * time.Minute)
	return &t
}

func (h *ContestExtrasHandler) contestFreezeState(contest repositories.Contest, isStaff, forceUnfrozen bool) (bool, *time.Time) {
	frozenAt := computeContestFrozenAt(contest)
	now := h.currentTime()
	isFrozen := false
	if frozenAt != nil && !now.Before(*frozenAt) && now.Before(contest.EndTime) {
		isFrozen = true
	}
	if isStaff && forceUnfrozen {
		isFrozen = false
	}
	return isFrozen, frozenAt
}

// contestAccessAllowed checks permissions strictly BEFORE reading any cache.
// Fails closed for hidden/org-private contests even when PermissionService is nil.
func (h *ContestExtrasHandler) contestAccessAllowed(ctx context.Context, contest repositories.Contest, userID int32, isStaff bool) (bool, error) {
	if isStaff {
		return true, nil
	}
	if h.perms != nil {
		ok, err := h.perms.IsContestAccessible(ctx, contest.ID, userID, false)
		if err != nil {
			return false, err
		}
		if !ok {
			return false, nil
		}
	} else if !isPublicContest(contest) {
		return false, nil
	}
	// Non-staff cannot access contest internals before it starts.
	if h.currentTime().Before(contest.StartTime) {
		return false, nil
	}
	return true, nil
}

// contestScoreboardAllowed mirrors contest_service.go canViewScoreboard.
func (h *ContestExtrasHandler) contestScoreboardAllowed(ctx context.Context, contest repositories.Contest, viewerID int32, isStaff bool) (bool, error) {
	if isStaff {
		return true, nil
	}
	vis := derefStrPtr(contest.ScoreboardVisibility)
	if vis == "" || vis == "V" {
		return true, nil
	}
	if vis == "H" {
		return false, nil
	}
	now := h.currentTime()
	if now.After(contest.EndTime) {
		return true, nil
	}
	if viewerID <= 0 {
		return false, nil
	}
	if vis == "C" {
		var joined bool
		err := h.db.QueryRowContext(ctx, `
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
		err := h.db.QueryRowContext(ctx, `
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
			Virtual:         derefI32Ptr(virtual),
		}
		return w.Ended(now), nil
	}
	return true, nil
}

func (h *ContestExtrasHandler) authorizeContestRead(c *fiber.Ctx, checkScoreboard bool) (repositories.Contest, bool, error) {
	contest, err := h.repo.GetContestByKey(c.Context(), c.Params("key"))
	if err != nil {
		return repositories.Contest{}, false, fiber.NewError(fiber.StatusNotFound, "contest not found")
	}
	userID := middleware.UserID(c)
	isStaff := middleware.IsStaff(c)

	allowed, err := h.contestAccessAllowed(c.Context(), contest, userID, isStaff)
	if err != nil {
		return repositories.Contest{}, false, fiber.NewError(fiber.StatusInternalServerError, "failed to verify contest access")
	}
	if !allowed {
		return repositories.Contest{}, false, fiber.NewError(fiber.StatusForbidden, "you do not have access to this contest")
	}
	if checkScoreboard {
		canSee, err := h.contestScoreboardAllowed(c.Context(), contest, userID, isStaff)
		if err != nil {
			return repositories.Contest{}, false, fiber.NewError(fiber.StatusInternalServerError, "failed to verify scoreboard access")
		}
		if !canSee {
			return repositories.Contest{}, false, fiber.NewError(fiber.StatusForbidden, "scoreboard is not visible")
		}
	}
	return contest, isStaff, nil
}

// --- Plagiarism ---

// RunPlagiarism enqueues (or synchronously runs if no queue is attached)
// plagiarism detection across all completed contest submissions without truncation.
// POST /api/v1/contests/:key/plagiarism (staff)
func (h *ContestExtrasHandler) RunPlagiarism(c *fiber.Ctx) error {
	contest, err := h.repo.GetContestByKey(c.Context(), c.Params("key"))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "contest not found")
	}

	var req struct {
		ProblemCode       string  `json:"problem_code"`
		Engine            string  `json:"engine"`
		MinSimilarity     float64 `json:"min_similarity"`
		KGram             int     `json:"k_gram"`
		Window            int     `json:"window"`
		Workers           int     `json:"workers"`
		AllowExternalMOSS bool    `json:"allow_external_moss"`
		Sync              bool    `json:"sync"`
	}
	_ = c.BodyParser(&req)

	engine := strings.ToLower(strings.TrimSpace(req.Engine))
	if engine == "" {
		engine = "winnowing"
	}
	switch engine {
	case "winnowing":
	case "moss":
		if err := plagiarism.ValidateMOSS(h.mossCfg, req.AllowExternalMOSS); err != nil {
			return fiber.NewError(fiber.StatusForbidden, err.Error())
		}
	default:
		return fiber.NewError(fiber.StatusBadRequest, "unsupported plagiarism engine")
	}

	opts := plagiarism.DefaultOptions()
	if req.MinSimilarity > 0 && req.MinSimilarity <= 1 {
		opts.MinSimilarity = req.MinSimilarity
	}
	if req.KGram >= 3 && req.KGram <= 15 {
		opts.KGram = req.KGram
	}
	if req.Window >= 2 && req.Window <= 15 {
		opts.Window = req.Window
	}
	if req.Workers > 0 && req.Workers <= 16 {
		opts.Workers = req.Workers
	}

	var problemID sql.NullInt32
	if req.ProblemCode != "" {
		p, err := h.repo.GetProblemByCode(c.Context(), req.ProblemCode)
		if err != nil {
			return fiber.NewError(fiber.StatusNotFound, "problem not found")
		}
		problemID = sql.NullInt32{Int32: p.ID, Valid: true}
	}

	optsBytes, _ := json.Marshal(opts)
	initialStatus := "queued"
	if h.plagQueue == nil || req.Sync {
		initialStatus = "running"
	}

	var reportID int32
	if err := h.db.QueryRowContext(c.Context(), `
		INSERT INTO plagiarism_reports (contest_id, problem_id, engine, status, summary_json, options_json, created_by)
		VALUES ($1, $2, $3, $4, '{}'::jsonb, $5::jsonb, $6)
		RETURNING id
	`, contest.ID, problemID, engine, initialStatus, string(optsBytes), middleware.UserID(c)).Scan(&reportID); err != nil {
		// Fallback insert if migration 000018 columns are not yet present.
		if err2 := h.db.QueryRowContext(c.Context(), `
			INSERT INTO plagiarism_reports (contest_id, problem_id, engine, status, summary_json, created_by)
			VALUES ($1, $2, $3, $4, '{}'::jsonb, $5)
			RETURNING id
		`, contest.ID, problemID, engine, initialStatus, middleware.UserID(c)).Scan(&reportID); err2 != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to create plagiarism report")
		}
	}

	job := queue.PlagiarismJob{
		ReportID:          reportID,
		ContestID:         contest.ID,
		ContestKey:        contest.Key,
		ProblemID:         problemID.Int32,
		Engine:            engine,
		Options:           opts,
		AllowExternalMOSS: req.AllowExternalMOSS,
		RequestedBy:       middleware.UserID(c),
	}

	if h.plagQueue != nil && !req.Sync {
		if err := h.plagQueue.Enqueue(c.Context(), job); err != nil {
			_ = queue.UpdatePlagiarismReportStatus(c.Context(), h.db, reportID, "failed", err.Error())
			return fiber.NewError(fiber.StatusServiceUnavailable, "failed to enqueue plagiarism job")
		}
		return c.Status(fiber.StatusAccepted).JSON(fiber.Map{
			"id":     reportID,
			"engine": engine,
			"status": "queued",
		})
	}

	summary, err := h.runPlagiarismJob(c.Context(), job)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"id":      reportID,
		"engine":  engine,
		"status":  "completed",
		"summary": summary,
	})
}

// ExecutePlagiarismJob runs a queued PlagiarismJob and persists results in
// plagiarism_reports. Exported so main.go can register it on queue.PlagiarismQueue.
func (h *ContestExtrasHandler) ExecutePlagiarismJob(ctx context.Context, job queue.PlagiarismJob) error {
	_, err := h.runPlagiarismJob(ctx, job)
	return err
}

func (h *ContestExtrasHandler) runPlagiarismJob(ctx context.Context, job queue.PlagiarismJob) (fiber.Map, error) {
	_ = queue.UpdatePlagiarismReportStatus(ctx, h.db, job.ReportID, "running", "")

	var problemID sql.NullInt32
	if job.ProblemID > 0 {
		problemID = sql.NullInt32{Int32: job.ProblemID, Valid: true}
	}

	// Paginate all completed submissions with NO silent row truncation,
	// grouping by (problem_id, language_key) so comparisons stay scoped.
	type bucketKey struct {
		problemID int32
		lang      string
	}
	buckets := make(map[bucketKey][]plagiarism.SubmissionDoc)
	var lastID int32
	totalScanned := 0

	for {
		rows, err := h.db.QueryContext(ctx, `
			SELECT s.id, s.problem_id, s.user_id, u.username, l.key, COALESCE(ss.source, '')
			FROM submissions s
			JOIN users u ON u.id = s.user_id
			JOIN languages l ON l.id = s.language_id
			JOIN submission_sources ss ON ss.submission_id = s.id
			WHERE s.contest_object_id = $1
			  AND ($2::integer IS NULL OR s.problem_id = $2)
			  AND s.status = 'D'
			  AND s.id > $3
			ORDER BY s.id ASC
			LIMIT $4
		`, job.ContestID, problemID, lastID, plagiarismBatchSize)
		if err != nil {
			_ = queue.UpdatePlagiarismReportStatus(ctx, h.db, job.ReportID, "failed", "failed to load contest submissions")
			return nil, fmt.Errorf("failed to load contest submissions: %w", err)
		}

		batchCount := 0
		for rows.Next() {
			var d plagiarism.SubmissionDoc
			var pID int32
			if err := rows.Scan(&d.SubmissionID, &pID, &d.UserID, &d.Username, &d.Language, &d.Source); err != nil {
				continue
			}
			lastID = d.SubmissionID
			batchCount++
			totalScanned++
			bk := bucketKey{problemID: pID, lang: d.Language}
			buckets[bk] = append(buckets[bk], d)
		}
		rowsErr := rows.Err()
		rows.Close()
		if rowsErr != nil {
			_ = queue.UpdatePlagiarismReportStatus(ctx, h.db, job.ReportID, "failed", rowsErr.Error())
			return nil, rowsErr
		}
		if batchCount < plagiarismBatchSize {
			break
		}
	}

	var summary fiber.Map
	if job.Engine == "moss" {
		if err := plagiarism.ValidateMOSS(h.mossCfg, job.AllowExternalMOSS); err != nil {
			_ = queue.UpdatePlagiarismReportStatus(ctx, h.db, job.ReportID, "failed", err.Error())
			return nil, err
		}
		results := make([]fiber.Map, 0, len(buckets))
		for bk, docs := range buckets {
			if len(docs) < 2 {
				continue
			}
			res, err := plagiarism.SubmitMOSS(ctx, h.mossCfg, job.AllowExternalMOSS, bk.lang, docs)
			if err != nil {
				_ = queue.UpdatePlagiarismReportStatus(ctx, h.db, job.ReportID, "failed", err.Error())
				return nil, err
			}
			results = append(results, fiber.Map{
				"problem_id":     bk.problemID,
				"language":       bk.lang,
				"report_url":     res.ReportURL,
				"files_uploaded": res.FilesUploaded,
			})
		}
		summary = fiber.Map{
			"engine":              "moss",
			"submissions_scanned": totalScanned,
			"buckets":             results,
		}
	} else {
		allMatches := make([]plagiarism.MatchPair, 0)
		for _, docs := range buckets {
			if len(docs) < 2 {
				continue
			}
			matches := plagiarism.Compare(docs, job.Options)
			allMatches = append(allMatches, matches...)
		}
		sort.Slice(allMatches, func(i, j int) bool {
			if allMatches[i].Similarity != allMatches[j].Similarity {
				return allMatches[i].Similarity > allMatches[j].Similarity
			}
			return allMatches[i].SharedFingerprints > allMatches[j].SharedFingerprints
		})
		maxPairs := job.Options.MaxPairs
		if maxPairs <= 0 {
			maxPairs = plagiarism.DefaultOptions().MaxPairs
		}
		if len(allMatches) > maxPairs {
			allMatches = allMatches[:maxPairs]
		}
		summary = fiber.Map{
			"engine":              "winnowing",
			"submissions_scanned": totalScanned,
			"pairs_found":         len(allMatches),
			"min_similarity":      job.Options.MinSimilarity,
			"matches":             allMatches,
		}
	}

	summaryBytes, _ := json.Marshal(summary)
	if _, err := h.db.ExecContext(ctx, `
		UPDATE plagiarism_reports
		SET status = 'completed', summary_json = $2::jsonb, error_message = '', updated_at = NOW()
		WHERE id = $1
	`, job.ReportID, string(summaryBytes)); err != nil {
		// Fallback for pre-000018 schema.
		_, _ = h.db.ExecContext(ctx, `
			UPDATE plagiarism_reports
			SET status = 'completed', summary_json = $2::jsonb
			WHERE id = $1
		`, job.ReportID, string(summaryBytes))
	}
	return summary, nil
}

// GetPlagiarismReport serves GET /api/v1/contests/:key/plagiarism/:id (staff).
func (h *ContestExtrasHandler) GetPlagiarismReport(c *fiber.Ctx) error {
	contest, err := h.repo.GetContestByKey(c.Context(), c.Params("key"))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "contest not found")
	}
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid report id")
	}
	var pID sql.NullInt32
	var engine, status string
	var raw []byte
	var createdAt time.Time
	err = h.db.QueryRowContext(c.Context(), `
		SELECT problem_id, engine, status, summary_json, created_at
		FROM plagiarism_reports
		WHERE id = $1 AND contest_id = $2
	`, id, contest.ID).Scan(&pID, &engine, &status, &raw, &createdAt)
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "report not found")
	}
	var parsed any
	_ = json.Unmarshal(raw, &parsed)
	return c.JSON(fiber.Map{
		"id":         id,
		"problem_id": pID.Int32,
		"engine":     engine,
		"status":     status,
		"summary":    parsed,
		"created_at": createdAt,
	})
}

// ListPlagiarismReports serves GET /api/v1/contests/:key/plagiarism (staff).
func (h *ContestExtrasHandler) ListPlagiarismReports(c *fiber.Ctx) error {
	contest, err := h.repo.GetContestByKey(c.Context(), c.Params("key"))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "contest not found")
	}
	rows, err := h.db.QueryContext(c.Context(), `
		SELECT id, problem_id, engine, status, summary_json, created_at
		FROM plagiarism_reports
		WHERE contest_id = $1
		ORDER BY created_at DESC
		LIMIT 50
	`, contest.ID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to list reports")
	}
	defer rows.Close()

	reports := make([]fiber.Map, 0)
	for rows.Next() {
		var id int32
		var pID sql.NullInt32
		var engine, status string
		var raw []byte
		var createdAt time.Time
		if err := rows.Scan(&id, &pID, &engine, &status, &raw, &createdAt); err != nil {
			continue
		}
		var parsed any
		_ = json.Unmarshal(raw, &parsed)
		reports = append(reports, fiber.Map{
			"id":         id,
			"problem_id": pID.Int32,
			"engine":     engine,
			"status":     status,
			"summary":    parsed,
			"created_at": createdAt,
		})
	}
	return c.JSON(fiber.Map{"reports": reports})
}

// DeletePlagiarismReport serves DELETE /api/v1/contests/:key/plagiarism/:id (staff).
func (h *ContestExtrasHandler) DeletePlagiarismReport(c *fiber.Ctx) error {
	contest, err := h.repo.GetContestByKey(c.Context(), c.Params("key"))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "contest not found")
	}
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid report id")
	}
	_, _ = h.db.ExecContext(c.Context(), `DELETE FROM plagiarism_reports WHERE id = $1 AND contest_id = $2`, id, contest.ID)
	return c.JSON(fiber.Map{"deleted": id})
}

// --- Replay Snapshots ---

// ReplayEvent is one delta event in a contest replay payload.
type ReplayEvent struct {
	ID      int32   `json:"id"`
	User    string  `json:"user"`
	Problem string  `json:"problem"`
	T       int64   `json:"t"`
	Result  string  `json:"result,omitempty"`
	Points  float64 `json:"points"`
	Frozen  bool    `json:"frozen,omitempty"`
}

// ReplaySnapshot is the versioned, gzip-compressed replay payload.
type ReplaySnapshot struct {
	Version   int           `json:"version"`
	Contest   string        `json:"contest"`
	Name      string        `json:"name"`
	StartTime time.Time     `json:"start_time"`
	EndTime   time.Time     `json:"end_time"`
	IsFrozen  bool          `json:"is_frozen"`
	FrozenAt  *time.Time    `json:"frozen_at,omitempty"`
	Problems  []string      `json:"problems"`
	Events    []ReplayEvent `json:"events"`
}

func replayCacheKey(contestKey string, isFrozen bool) string {
	variant := "live"
	if isFrozen {
		variant = "frozen"
	}
	return fmt.Sprintf("contest-replay:v%d:%s:%s", replaySnapshotVersion, contestKey, variant)
}

// InvalidateContestReplay clears cached and persisted replay snapshots and stats
// caches for a contest. Exported so contest recompute/rescore paths can invalidate
// stale snapshots.
func (h *ContestExtrasHandler) InvalidateContestReplay(ctx context.Context, contestKey string) {
	cache.Invalidate(ctx, h.cache, replayCacheKey(contestKey, false))
	cache.Invalidate(ctx, h.cache, replayCacheKey(contestKey, true))
	cache.Invalidate(ctx, h.cache, "contest-stats:"+contestKey)
	cache.Invalidate(ctx, h.cache, "contest-stats:"+contestKey+":live")
	cache.Invalidate(ctx, h.cache, "contest-stats:"+contestKey+":frozen")
	if h.db != nil {
		if contest, err := h.repo.GetContestByKey(ctx, contestKey); err == nil {
			_, _ = h.db.ExecContext(ctx, `DELETE FROM contest_replay_snapshots WHERE contest_id = $1`, contest.ID)
		}
	}
}

// RecoverStalePlagiarismJobs marks jobs stuck in queued/running longer than
// staleAfter as failed so they are never permanently stranded across restarts.
func (h *ContestExtrasHandler) RecoverStalePlagiarismJobs(ctx context.Context, staleAfter time.Duration) (int64, error) {
	return queue.RecoverStalePlagiarismJobs(ctx, h.db, staleAfter)
}

// PrecomputeMissingEndedReplays builds gzipped replay snapshots for ended,
// visible, non-org-private contests that either lack a snapshot for the current
// version or have a snapshot older than their latest completed submission.
// Work per call is bounded by limit (default 5).
func (h *ContestExtrasHandler) PrecomputeMissingEndedReplays(ctx context.Context, limit int) (int, error) {
	if h.db == nil {
		return 0, nil
	}
	if limit <= 0 {
		limit = 5
	}
	rows, err := h.db.QueryContext(ctx, `
		SELECT c.key
		FROM contests c
		LEFT JOIN contest_replay_snapshots rs
		       ON rs.contest_id = c.id AND rs.is_unfrozen = TRUE AND rs.version = $1
		WHERE c.is_visible = TRUE
		  AND COALESCE(c.is_organization_private, FALSE) = FALSE
		  AND c.end_time <= $2
		  AND (
		      rs.contest_id IS NULL
		      OR rs.computed_at < (
		          SELECT MAX(s.date)
		          FROM contest_submissions cs
		          JOIN contest_participations cp ON cp.id = cs.participation_id
		          JOIN submissions s ON s.id = cs.submission_id
		          WHERE cp.contest_id = c.id AND s.status = 'D'
		      )
		  )
		ORDER BY c.end_time DESC
		LIMIT $3
	`, replaySnapshotVersion, h.currentTime(), limit)
	if err != nil {
		return 0, fmt.Errorf("query missing ended replays: %w", err)
	}
	keys := make([]string, 0, limit)
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err == nil && key != "" {
			keys = append(keys, key)
		}
	}
	rowsErr := rows.Err()
	rows.Close()
	if rowsErr != nil {
		return 0, rowsErr
	}

	built := 0
	var firstErr error
	for _, key := range keys {
		if ctx.Err() != nil {
			break
		}
		if err := h.PrecomputeContestReplay(ctx, key); err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("precompute replay %s: %w", key, err)
			}
			continue
		}
		built++
	}
	return built, firstErr
}

// StartReplayScheduler periodically precomputes missing or stale replay
// snapshots for ended public contests until ctx is cancelled.
func (h *ContestExtrasHandler) StartReplayScheduler(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 5 * time.Minute
	}
	go func() {
		_, _ = h.PrecomputeMissingEndedReplays(ctx, 5)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_, _ = h.PrecomputeMissingEndedReplays(ctx, 5)
			}
		}
	}()
}

// PrecomputeContestReplay builds and stores the gzipped replay snapshot for a contest.
func (h *ContestExtrasHandler) PrecomputeContestReplay(ctx context.Context, contestKey string) error {
	contest, err := h.repo.GetContestByKey(ctx, contestKey)
	if err != nil {
		return err
	}
	isFrozen, frozenAt := h.contestFreezeState(contest, false, false)
	gz, rawLen, err := h.buildReplayGzip(ctx, contest, isFrozen, frozenAt)
	if err != nil {
		return err
	}
	ttl := 30 * time.Second
	if h.currentTime().After(contest.EndTime) {
		ttl = 24 * time.Hour
	}
	h.storeReplayGzip(ctx, contest, isFrozen, gz, rawLen, ttl)
	return nil
}

func (h *ContestExtrasHandler) buildReplayGzip(ctx context.Context, contest repositories.Contest, isFrozen bool, frozenAt *time.Time) ([]byte, int, error) {
	// Load contest problems ordered cleanly.
	problems := make([]string, 0)
	if pRows, err := h.db.QueryContext(ctx, `
		SELECT p.code
		FROM contest_problems cp
		JOIN problems p ON p.id = cp.problem_id
		WHERE cp.contest_id = $1
		ORDER BY cp."order" ASC, cp.id ASC
	`, contest.ID); err == nil {
		for pRows.Next() {
			var code string
			if pRows.Scan(&code) == nil {
				problems = append(problems, code)
			}
		}
		pRows.Close()
	}

	rows, err := h.db.QueryContext(ctx, `
		SELECT s.id, u.username, p.code, s.date, COALESCE(s.result, ''), COALESCE(cs.points, 0)
		FROM contest_submissions cs
		JOIN contest_participations cp ON cp.id = cs.participation_id
		JOIN submissions s ON s.id = cs.submission_id
		JOIN users u ON u.id = s.user_id
		JOIN problems p ON p.id = s.problem_id
		WHERE cp.contest_id = $1 AND s.status = 'D' AND COALESCE(cp.is_disqualified, FALSE) = FALSE
		ORDER BY s.date ASC, s.id ASC
	`, contest.ID)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	events := make([]ReplayEvent, 0, 256)
	for rows.Next() {
		var subID int32
		var username, pCode, result string
		var dt time.Time
		var pts float64
		if err := rows.Scan(&subID, &username, &pCode, &dt, &result, &pts); err != nil {
			continue
		}
		ev := ReplayEvent{
			ID:      subID,
			User:    username,
			Problem: pCode,
			T:       int64(dt.Sub(contest.StartTime).Seconds()),
		}
		if isFrozen && frozenAt != nil && !dt.Before(*frozenAt) {
			ev.Result = "PENDING"
			ev.Points = 0
			ev.Frozen = true
		} else {
			ev.Result = result
			ev.Points = pts
		}
		events = append(events, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	payload := ReplaySnapshot{
		Version:   replaySnapshotVersion,
		Contest:   contest.Key,
		Name:      contest.Name,
		StartTime: contest.StartTime,
		EndTime:   contest.EndTime,
		IsFrozen:  isFrozen,
		FrozenAt:  frozenAt,
		Problems:  problems,
		Events:    events,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, 0, err
	}
	gz, err := gzipBytes(raw)
	if err != nil {
		return nil, 0, err
	}
	return gz, len(raw), nil
}

func (h *ContestExtrasHandler) loadReplayGzip(ctx context.Context, contest repositories.Contest, isFrozen bool) ([]byte, bool) {
	ck := replayCacheKey(contest.Key, isFrozen)
	if h.cache != nil {
		if encoded, err := h.cache.Get(ctx, ck); err == nil && encoded != "" {
			if gz, err := base64.StdEncoding.DecodeString(encoded); err == nil && len(gz) > 0 {
				return gz, true
			}
		}
	}
	// Fallback to persisted DB snapshot if present.
	if h.db != nil && h.currentTime().After(contest.EndTime) {
		var gz []byte
		isUnfrozen := !isFrozen
		err := h.db.QueryRowContext(ctx, `
			SELECT payload_gzip
			FROM contest_replay_snapshots
			WHERE contest_id = $1 AND is_unfrozen = $2 AND version = $3
		`, contest.ID, isUnfrozen, replaySnapshotVersion).Scan(&gz)
		if err == nil && len(gz) > 0 {
			if h.cache != nil {
				_ = h.cache.Set(ctx, ck, base64.StdEncoding.EncodeToString(gz), 24*time.Hour)
			}
			return gz, true
		}
	}
	return nil, false
}

func (h *ContestExtrasHandler) storeReplayGzip(ctx context.Context, contest repositories.Contest, isFrozen bool, gz []byte, rawLen int, ttl time.Duration) {
	ck := replayCacheKey(contest.Key, isFrozen)
	if h.cache != nil && ttl > 0 {
		_ = h.cache.Set(ctx, ck, base64.StdEncoding.EncodeToString(gz), ttl)
	}
	if h.db != nil && h.currentTime().After(contest.EndTime) {
		isUnfrozen := !isFrozen
		_, _ = h.db.ExecContext(ctx, `
			INSERT INTO contest_replay_snapshots (contest_id, is_unfrozen, version, payload_gzip, uncompressed_size, computed_at)
			VALUES ($1, $2, $3, $4, $5, NOW())
			ON CONFLICT (contest_id, is_unfrozen)
			DO UPDATE SET version = EXCLUDED.version,
			              payload_gzip = EXCLUDED.payload_gzip,
			              uncompressed_size = EXCLUDED.uncompressed_size,
			              computed_at = NOW()
		`, contest.ID, isUnfrozen, replaySnapshotVersion, gz, rawLen)
	}
}

// Replay serves GET /api/v1/contests/:key/replay with access + freeze checks
// BEFORE cache lookup and gzip-compressed snapshot caching.
func (h *ContestExtrasHandler) Replay(c *fiber.Ctx) error {
	contest, isStaff, err := h.authorizeContestRead(c, true)
	if err != nil {
		return err
	}

	forceUnfrozen := isStaff && c.QueryBool("unfrozen", false)
	isFrozen, frozenAt := h.contestFreezeState(contest, isStaff, forceUnfrozen)
	ended := h.currentTime().After(contest.EndTime)

	if isPublicContest(contest) && ended && !isFrozen && !forceUnfrozen {
		c.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		c.Set("Cache-Control", "private, no-store")
	}
	c.Set("Vary", "Accept-Encoding")

	gz, hit := h.loadReplayGzip(c.Context(), contest, isFrozen)
	if !hit {
		var rawLen int
		gz, rawLen, err = h.buildReplayGzip(c.Context(), contest, isFrozen, frozenAt)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to load replay events")
		}
		ttl := 15 * time.Second
		if ended {
			ttl = 24 * time.Hour
		}
		h.storeReplayGzip(c.Context(), contest, isFrozen, gz, rawLen, ttl)
	}

	return sendMaybeGzipJSON(c, gz)
}

func gzipBytes(raw []byte) ([]byte, error) {
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	if _, err := gw.Write(raw); err != nil {
		_ = gw.Close()
		return nil, err
	}
	if err := gw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func gunzipBytes(gz []byte) ([]byte, error) {
	gr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return nil, err
	}
	defer gr.Close()
	return io.ReadAll(gr)
}

func sendMaybeGzipJSON(c *fiber.Ctx, gz []byte) error {
	c.Set("Content-Type", "application/json; charset=utf-8")
	if strings.Contains(strings.ToLower(c.Get("Accept-Encoding")), "gzip") {
		c.Set("Content-Encoding", "gzip")
		return c.Send(gz)
	}
	raw, err := gunzipBytes(gz)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to decode replay snapshot")
	}
	return c.Send(raw)
}

// --- CLICS NDJSON Event Feed ---

// EventFeed streams ICPC CLICS NDJSON events (GET /api/v1/contests/:key/event-feed)
// with access checks, freeze enforcement, and cursor-paginated streaming.
func (h *ContestExtrasHandler) EventFeed(c *fiber.Ctx) error {
	contest, isStaff, err := h.authorizeContestRead(c, true)
	if err != nil {
		return err
	}
	forceUnfrozen := isStaff && c.QueryBool("unfrozen", false)
	isFrozen, frozenAt := h.contestFreezeState(contest, isStaff, forceUnfrozen)

	if !isPublicContest(contest) || isFrozen || h.currentTime().Before(contest.EndTime) {
		c.Set("Cache-Control", "private, no-store")
	}

	// Preload teams and problems metadata (bounded by contest roster/problem count).
	type clicsTeam struct {
		id       int32
		username string
	}
	teams := make([]clicsTeam, 0)
	if tRows, err := h.db.QueryContext(c.Context(), `
		SELECT DISTINCT u.id, u.username
		FROM contest_participations cp
		JOIN users u ON u.id = cp.user_id
		WHERE cp.contest_id = $1 AND COALESCE(cp.is_disqualified, FALSE) = FALSE
		ORDER BY u.id ASC
	`, contest.ID); err == nil {
		for tRows.Next() {
			var t clicsTeam
			if tRows.Scan(&t.id, &t.username) == nil {
				teams = append(teams, t)
			}
		}
		tRows.Close()
	}

	type clicsProblem struct {
		code  string
		name  string
		label string
		order int32
	}
	probs := make([]clicsProblem, 0)
	if pRows, err := h.db.QueryContext(c.Context(), `
		SELECT p.code, p.name, COALESCE(cp.short_name, ''), COALESCE(cp."order", 0)
		FROM contest_problems cp
		JOIN problems p ON p.id = cp.problem_id
		WHERE cp.contest_id = $1
		ORDER BY cp."order" ASC, cp.id ASC
	`, contest.ID); err == nil {
		for pRows.Next() {
			var p clicsProblem
			if pRows.Scan(&p.code, &p.name, &p.label, &p.order) == nil {
				probs = append(probs, p)
			}
		}
		pRows.Close()
	}

	c.Set("Content-Type", "application/x-ndjson; charset=utf-8")
	c.Context().SetBodyStreamWriter(func(w *bufio.Writer) {
		enc := json.NewEncoder(w)
		_ = enc.Encode(fiber.Map{
			"type": "contests",
			"id":   contest.Key,
			"data": fiber.Map{
				"id":         contest.Key,
				"name":       contest.Name,
				"start_time": contest.StartTime,
				"end_time":   contest.EndTime,
			},
		})
		for _, t := range teams {
			idStr := strconv.Itoa(int(t.id))
			_ = enc.Encode(fiber.Map{
				"type": "teams",
				"id":   idStr,
				"data": fiber.Map{
					"id":   idStr,
					"name": t.username,
				},
			})
		}
		for i, p := range probs {
			lbl := p.label
			if lbl == "" {
				lbl = string(rune('A' + (i % 26)))
			}
			_ = enc.Encode(fiber.Map{
				"type": "problems",
				"id":   p.code,
				"data": fiber.Map{
					"id":      p.code,
					"label":   lbl,
					"name":    p.name,
					"ordinal": p.order,
				},
			})
		}
		_ = w.Flush()

		ctx := context.Background()
		var lastID int32
		for {
			rows, err := h.db.QueryContext(ctx, `
				SELECT s.id, s.user_id, p.code, l.key, s.date, COALESCE(s.result, ''), COALESCE(s.time, 0)
				FROM submissions s
				JOIN problems p ON p.id = s.problem_id
				JOIN languages l ON l.id = s.language_id
				WHERE s.contest_object_id = $1 AND s.id > $2
				ORDER BY s.id ASC
				LIMIT $3
			`, contest.ID, lastID, eventFeedBatchSize)
			if err != nil {
				break
			}
			batchCount := 0
			for rows.Next() {
				var id, uid int32
				var prob, lang, result string
				var dt time.Time
				var runTime float64
				if err := rows.Scan(&id, &uid, &prob, &lang, &dt, &result, &runTime); err != nil {
					continue
				}
				lastID = id
				batchCount++
				idStr := strconv.Itoa(int(id))
				_ = enc.Encode(fiber.Map{
					"type": "submissions",
					"id":   idStr,
					"data": fiber.Map{
						"id":          idStr,
						"team_id":     strconv.Itoa(int(uid)),
						"problem_id":  prob,
						"language_id": lang,
						"time":        dt,
					},
				})
				suppressed := isFrozen && frozenAt != nil && !dt.Before(*frozenAt)
				if result != "" && !suppressed {
					_ = enc.Encode(fiber.Map{
						"type": "judgements",
						"id":   idStr,
						"data": fiber.Map{
							"id":                idStr,
							"submission_id":     idStr,
							"judgement_type_id": result,
							"max_run_time":      runTime,
						},
					})
				}
			}
			rows.Close()
			_ = w.Flush()
			if batchCount < eventFeedBatchSize {
				break
			}
		}
	})
	return nil
}

// --- Stats ---

// Stats serves GET /api/v1/contests/:key/stats with a single combined SQL query,
// including verdicts, languages, per-minute distribution, and participant count.
func (h *ContestExtrasHandler) Stats(c *fiber.Ctx) error {
	contest, isStaff, err := h.authorizeContestRead(c, false)
	if err != nil {
		return err
	}
	forceUnfrozen := isStaff && c.QueryBool("unfrozen", false)
	isFrozen, frozenAt := h.contestFreezeState(contest, isStaff, forceUnfrozen)
	ended := h.currentTime().After(contest.EndTime)

	if !isPublicContest(contest) || isFrozen {
		c.Set("Cache-Control", "private, no-store")
	}

	variant := "live"
	if isFrozen {
		variant = "frozen"
	}
	cacheKey := fmt.Sprintf("contest-stats:%s:%s", contest.Key, variant)
	if cached, hit := cache.GetJSON[fiber.Map](c.Context(), h.cache, cacheKey); hit {
		return c.JSON(cached)
	}

	var freezeCutoff sql.NullTime
	if isFrozen && frozenAt != nil {
		freezeCutoff = sql.NullTime{Time: *frozenAt, Valid: true}
	}

	rows, err := h.db.QueryContext(c.Context(), `
		SELECT 'v'::text AS kind,
		       CASE
		           WHEN $2::timestamptz IS NOT NULL AND s.date >= $2 THEN 'PENDING'
		           ELSE COALESCE(s.result, 'PENDING')
		       END AS k,
		       COUNT(*)::bigint AS cnt
		FROM submissions s
		WHERE s.contest_object_id = $1
		GROUP BY 2
		UNION ALL
		SELECT 'l'::text AS kind, l.key AS k, COUNT(*)::bigint AS cnt
		FROM submissions s
		JOIN languages l ON l.id = s.language_id
		WHERE s.contest_object_id = $1
		GROUP BY l.key
		UNION ALL
		SELECT 'm'::text AS kind,
		       GREATEST(0, FLOOR(EXTRACT(EPOCH FROM (s.date - $3)) / 60.0))::bigint::text AS k,
		       COUNT(*)::bigint AS cnt
		FROM submissions s
		WHERE s.contest_object_id = $1
		GROUP BY 2
		UNION ALL
		SELECT 'p'::text AS kind, 'count'::text AS k, COUNT(*)::bigint AS cnt
		FROM contest_participations
		WHERE contest_id = $1 AND COALESCE(is_disqualified, FALSE) = FALSE
	`, contest.ID, freezeCutoff, contest.StartTime)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to compute contest stats")
	}
	defer rows.Close()

	verdicts := map[string]int64{}
	langs := map[string]int64{}
	perMinute := map[string]int64{}
	var participants int64
	for rows.Next() {
		var kind, k string
		var cnt int64
		if rows.Scan(&kind, &k, &cnt) != nil {
			continue
		}
		switch kind {
		case "v":
			verdicts[k] = cnt
		case "l":
			langs[k] = cnt
		case "m":
			perMinute[k] = cnt
		case "p":
			participants = cnt
		}
	}

	resp := fiber.Map{
		"contest":                contest.Key,
		"participants":           participants,
		"verdicts":               verdicts,
		"languages":              langs,
		"submissions_per_minute": perMinute,
		"is_frozen":              isFrozen,
	}
	ttl := 60 * time.Second
	if ended && !isFrozen {
		ttl = 24 * time.Hour
	}
	cache.SetJSON(c.Context(), h.cache, cacheKey, resp, ttl)
	return c.JSON(resp)
}

// --- iCal Feed ---

// escapeICalText implements RFC 5545 Section 3.3.11 TEXT escaping.
func escapeICalText(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `;`, `\;`)
	s = strings.ReplaceAll(s, `,`, `\,`)
	s = strings.ReplaceAll(s, "\r\n", `\n`)
	s = strings.ReplaceAll(s, "\n", `\n`)
	s = strings.ReplaceAll(s, "\r", `\n`)
	return s
}

func computeETag(body string) string {
	sum := sha256.Sum256([]byte(body))
	return fmt.Sprintf(`"%x"`, sum[:16])
}

// ICalFeed serves GET /api/v1/contests.ics (RFC 5545 iCalendar, public contests only, ETag + 304).
func (h *ContestExtrasHandler) ICalFeed(c *fiber.Ctx) error {
	cacheKey := "contests-ical"
	var body string
	if h.cache != nil {
		if s, err := h.cache.Get(c.Context(), cacheKey); err == nil && s != "" {
			body = s
		}
	}
	if body == "" {
		rows, err := h.db.QueryContext(c.Context(), `
			SELECT key, name, start_time, end_time
			FROM contests
			WHERE is_visible = TRUE AND COALESCE(is_organization_private, FALSE) = FALSE
			ORDER BY start_time DESC
			LIMIT 200
		`)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to load contests")
		}
		defer rows.Close()

		var b strings.Builder
		b.WriteString("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//judge-me//Contests//EN\r\nCALSCALE:GREGORIAN\r\nMETHOD:PUBLISH\r\n")
		for rows.Next() {
			var key, name string
			var st, et time.Time
			if err := rows.Scan(&key, &name, &st, &et); err != nil {
				continue
			}
			fmt.Fprintf(&b, "BEGIN:VEVENT\r\nUID:%s@newhgoj\r\nDTSTART:%s\r\nDTEND:%s\r\nSUMMARY:%s\r\nEND:VEVENT\r\n",
				escapeICalText(key), st.UTC().Format("20060102T150405Z"), et.UTC().Format("20060102T150405Z"), escapeICalText(name))
		}
		b.WriteString("END:VCALENDAR\r\n")
		body = b.String()
		if h.cache != nil {
			_ = h.cache.Set(c.Context(), cacheKey, body, 10*time.Minute)
		}
	}

	etag := computeETag(body)
	c.Set("ETag", etag)
	c.Set("Cache-Control", "public, max-age=600")
	c.Set("Content-Type", "text/calendar; charset=utf-8")
	if inm := strings.TrimSpace(c.Get("If-None-Match")); inm != "" && (inm == etag || inm == "W/"+etag || inm == "*") {
		return c.SendStatus(fiber.StatusNotModified)
	}
	return c.SendString(body)
}

// --- Contest Tags ---

// ListContestTags serves GET /api/v1/contests/tags.
func (h *ContestExtrasHandler) ListContestTags(c *fiber.Ctx) error {
	rows, err := h.db.QueryContext(c.Context(), `
		SELECT ct.id, ct.name, ct.slug,
		       (SELECT COUNT(*) FROM contest_tag_mappings m WHERE m.tag_id = ct.id)
		FROM contest_tags ct ORDER BY ct.name ASC
	`)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to list contest tags")
	}
	defer rows.Close()
	out := make([]fiber.Map, 0)
	for rows.Next() {
		var id int32
		var name, slug string
		var cnt int64
		if rows.Scan(&id, &name, &slug, &cnt) == nil {
			out = append(out, fiber.Map{"id": id, "name": name, "slug": slug, "contest_count": cnt})
		}
	}
	return c.JSON(fiber.Map{"tags": out})
}

// CreateContestTag serves POST /api/v1/contests/tags (staff).
func (h *ContestExtrasHandler) CreateContestTag(c *fiber.Ctx) error {
	var req struct {
		Name string `json:"name"`
		Slug string `json:"slug"`
	}
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Slug = strings.ToLower(strings.TrimSpace(req.Slug))
	if req.Name == "" || req.Slug == "" {
		return fiber.NewError(fiber.StatusBadRequest, "name and slug required")
	}
	var id int32
	if err := h.db.QueryRowContext(c.Context(), `
		INSERT INTO contest_tags (name, slug) VALUES ($1, $2) RETURNING id
	`, req.Name, req.Slug).Scan(&id); err != nil {
		return fiber.NewError(fiber.StatusConflict, "contest tag already exists")
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"id": id, "name": req.Name, "slug": req.Slug})
}

// AssignContestTag maps a contest tag to a contest (POST /api/v1/contests/:key/tags, staff).
func (h *ContestExtrasHandler) AssignContestTag(c *fiber.Ctx) error {
	contest, err := h.repo.GetContestByKey(c.Context(), c.Params("key"))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "contest not found")
	}
	var req struct {
		TagID int32  `json:"tag_id"`
		Slug  string `json:"slug"`
	}
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	tagID := req.TagID
	if tagID <= 0 && strings.TrimSpace(req.Slug) != "" {
		if err := h.db.QueryRowContext(c.Context(), `
			SELECT id FROM contest_tags WHERE slug = $1
		`, strings.ToLower(strings.TrimSpace(req.Slug))).Scan(&tagID); err != nil {
			return fiber.NewError(fiber.StatusNotFound, "contest tag not found")
		}
	}
	if tagID <= 0 {
		return fiber.NewError(fiber.StatusBadRequest, "tag_id or slug required")
	}
	var exists bool
	if err := h.db.QueryRowContext(c.Context(), `SELECT EXISTS(SELECT 1 FROM contest_tags WHERE id = $1)`, tagID).Scan(&exists); err != nil || !exists {
		return fiber.NewError(fiber.StatusNotFound, "contest tag not found")
	}
	if _, err := h.db.ExecContext(c.Context(), `
		INSERT INTO contest_tag_mappings (contest_id, tag_id)
		VALUES ($1, $2)
		ON CONFLICT (contest_id, tag_id) DO NOTHING
	`, contest.ID, tagID); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to assign contest tag")
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"contest": contest.Key, "tag_id": tagID})
}

// RemoveContestTag removes a tag mapping from a contest (DELETE /api/v1/contests/:key/tags/:tagId, staff).
func (h *ContestExtrasHandler) RemoveContestTag(c *fiber.Ctx) error {
	contest, err := h.repo.GetContestByKey(c.Context(), c.Params("key"))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "contest not found")
	}
	tagID, err := strconv.Atoi(c.Params("tagId"))
	if err != nil || tagID <= 0 {
		return fiber.NewError(fiber.StatusBadRequest, "invalid tag id")
	}
	_, err = h.db.ExecContext(c.Context(), `
		DELETE FROM contest_tag_mappings WHERE contest_id = $1 AND tag_id = $2
	`, contest.ID, tagID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to remove contest tag")
	}
	return c.JSON(fiber.Map{"contest": contest.Key, "removed_tag_id": tagID})
}

// ListContestTagContests lists contests assigned to a given tag slug
// (GET /api/v1/contests/tags/:slug/contests).
func (h *ContestExtrasHandler) ListContestTagContests(c *fiber.Ctx) error {
	slug := strings.ToLower(strings.TrimSpace(c.Params("slug")))
	if slug == "" {
		return fiber.NewError(fiber.StatusBadRequest, "slug required")
	}
	includeHidden := middleware.IsStaff(c)
	rows, err := h.db.QueryContext(c.Context(), `
		SELECT c.id, c.key, c.name, c.start_time, c.end_time, c.is_visible, c.is_rated, c.format_name
		FROM contests c
		JOIN contest_tag_mappings m ON m.contest_id = c.id
		JOIN contest_tags t ON t.id = m.tag_id
		WHERE t.slug = $1
		  AND ($2 OR (c.is_visible = TRUE AND COALESCE(c.is_organization_private, FALSE) = FALSE))
		ORDER BY c.start_time DESC
	`, slug, includeHidden)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to list tagged contests")
	}
	defer rows.Close()

	out := make([]fiber.Map, 0)
	for rows.Next() {
		var id int32
		var key, name string
		var st, et time.Time
		var isVis, isRated *bool
		var fmtName *string
		if rows.Scan(&id, &key, &name, &st, &et, &isVis, &isRated, &fmtName) == nil {
			out = append(out, fiber.Map{
				"id":          id,
				"key":         key,
				"name":        name,
				"start_time":  st,
				"end_time":    et,
				"is_visible":  isVis,
				"is_rated":    isRated,
				"format_name": fmtName,
			})
		}
	}
	return c.JSON(fiber.Map{"tag": slug, "contests": out})
}

// --- Bulk Publish ---

// MakeProblemsPublic bulk-publishes all problems belonging to a contest inside a transaction.
// POST /api/v1/contests/:key/make-problems-public (staff)
func (h *ContestExtrasHandler) MakeProblemsPublic(c *fiber.Ctx) error {
	if !middleware.IsStaff(c) {
		return fiber.NewError(fiber.StatusForbidden, "staff only")
	}
	contest, err := h.repo.GetContestByKey(c.Context(), c.Params("key"))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "contest not found")
	}
	tx, err := h.db.BeginTx(c.Context(), nil)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to start transaction")
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(c.Context(), `
		UPDATE problems p
		SET is_public = TRUE, is_organization_private = FALSE, updated_at = NOW()
		FROM contest_problems cp
		WHERE cp.contest_id = $1 AND cp.problem_id = p.id
	`, contest.ID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to publish contest problems")
	}
	n, _ := res.RowsAffected()
	if err := tx.Commit(); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to commit publish transaction")
	}

	cache.Invalidate(c.Context(), h.cache, cache.KeyContest(contest.Key))
	cache.Invalidate(c.Context(), h.cache, cache.KeyContestProblems(contest.Key))
	cache.InvalidatePrefix(c.Context(), h.cache, "problem:")
	cache.InvalidatePrefix(c.Context(), h.cache, cache.ProblemListPrefix)
	cache.InvalidatePrefix(c.Context(), h.cache, "random-problems:")
	cache.InvalidatePrefix(c.Context(), h.cache, "tag:")
	cache.InvalidatePrefix(c.Context(), h.cache, "problem-tags")
	cache.Invalidate(c.Context(), h.cache, "contests-ical")
	return c.JSON(fiber.Map{"contest": contest.Key, "published": n})
}

// --- Streaming Export ---

// ExportContest streams a complete ZIP of contest summary + submissions + sources
// using cursor pagination (NO silent LIMIT 5000 truncation).
// GET /api/v1/contests/:key/export (staff)
func (h *ContestExtrasHandler) ExportContest(c *fiber.Ctx) error {
	if !middleware.IsStaff(c) {
		return fiber.NewError(fiber.StatusForbidden, "staff only")
	}
	contest, err := h.repo.GetContestByKey(c.Context(), c.Params("key"))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "contest not found")
	}

	var totalCount int64
	_ = h.db.QueryRowContext(c.Context(), `
		SELECT COUNT(*) FROM submissions WHERE contest_object_id = $1
	`, contest.ID).Scan(&totalCount)

	c.Set("Content-Type", "application/zip")
	c.Set("Cache-Control", "private, no-store")
	c.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="contest-%s.zip"`, contest.Key))
	c.Context().SetBodyStreamWriter(func(w *bufio.Writer) {
		ctx := context.Background()
		zw := zip.NewWriter(w)

		if fw, err := zw.Create("contest.json"); err == nil {
			_ = json.NewEncoder(fw).Encode(fiber.Map{
				"key":        contest.Key,
				"name":       contest.Name,
				"start_time": contest.StartTime,
				"end_time":   contest.EndTime,
				"count":      totalCount,
			})
		}

		// Pass 1: stream submissions.csv in cursor batches (constant RAM).
		if fw, err := zw.Create("submissions.csv"); err == nil {
			cw := csv.NewWriter(fw)
			_ = cw.Write([]string{"id", "username", "problem", "language", "result", "points", "date"})
			var lastID int32
			for {
				rows, err := h.db.QueryContext(ctx, `
					SELECT s.id, u.username, p.code, l.key, COALESCE(s.result, ''), COALESCE(s.points, 0), s.date
					FROM submissions s
					JOIN users u ON u.id = s.user_id
					JOIN problems p ON p.id = s.problem_id
					JOIN languages l ON l.id = s.language_id
					WHERE s.contest_object_id = $1 AND s.id > $2
					ORDER BY s.id ASC
					LIMIT $3
				`, contest.ID, lastID, exportBatchSize)
				if err != nil {
					break
				}
				batchCount := 0
				for rows.Next() {
					var id int32
					var user, prob, lang, result string
					var pts float64
					var dt time.Time
					if rows.Scan(&id, &user, &prob, &lang, &result, &pts, &dt) != nil {
						continue
					}
					lastID = id
					batchCount++
					_ = cw.Write([]string{
						strconv.Itoa(int(id)),
						user,
						prob,
						lang,
						result,
						fmt.Sprintf("%.3f", pts),
						dt.Format(time.RFC3339),
					})
				}
				rows.Close()
				cw.Flush()
				if batchCount < exportBatchSize {
					break
				}
			}
			cw.Flush()
		}

		// Pass 2: stream submission source files in cursor batches (constant RAM).
		var lastID int32
		for {
			rows, err := h.db.QueryContext(ctx, `
				SELECT s.id, u.username, p.code, l.key, COALESCE(ss.source, '')
				FROM submissions s
				JOIN users u ON u.id = s.user_id
				JOIN problems p ON p.id = s.problem_id
				JOIN languages l ON l.id = s.language_id
				LEFT JOIN submission_sources ss ON ss.submission_id = s.id
				WHERE s.contest_object_id = $1 AND s.id > $2
				ORDER BY s.id ASC
				LIMIT $3
			`, contest.ID, lastID, exportBatchSize)
			if err != nil {
				break
			}
			batchCount := 0
			for rows.Next() {
				var id int32
				var user, prob, lang, source string
				if rows.Scan(&id, &user, &prob, &lang, &source) != nil {
					continue
				}
				lastID = id
				batchCount++
				ext := langFileExt(lang)
				name := fmt.Sprintf("sources/%s/%s/%d.%s", prob, user, id, ext)
				if fw, err := zw.Create(name); err == nil {
					_, _ = fw.Write([]byte(source))
				}
			}
			rows.Close()
			if batchCount < exportBatchSize {
				break
			}
		}

		_ = zw.Close()
		_ = w.Flush()
	})
	return nil
}

func langFileExt(langKey string) string {
	switch strings.ToUpper(langKey) {
	case "CPP17", "CPP20", "CPP14", "CPP11", "CPP03":
		return "cpp"
	case "C", "C11":
		return "c"
	case "PY3", "PYPY3":
		return "py"
	case "JAVA":
		return "java"
	case "GO":
		return "go"
	case "RUST":
		return "rs"
	case "PAS":
		return "pas"
	case "NODE":
		return "js"
	case "CS":
		return "cs"
	case "KT":
		return "kt"
	default:
		return "txt"
	}
}

package handlers

import (
	"archive/zip"
	"bufio"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"

	"vnoj-refresh/internal/cache"
	"vnoj-refresh/internal/handlers/middleware"
	"vnoj-refresh/internal/repositories"
	"vnoj-refresh/internal/services"
	"vnoj-refresh/pkg/storage"
)

const (
	tagAllPublicSetKey = "tag:all:public"
	tagSetTTL          = 10 * time.Minute
	maxRankCachePage   = 3
	maxRankCacheSize   = 50
)

func tagProblemSetKey(code string) string {
	return "tag:" + code + ":problems"
}

// ProblemExtrasHandler serves Wave 2 features: Editorial, Ranked Submissions,
// Independent Tags (with Redis Set AND/OR + O(1) random), Streaming Package Export,
// and Versioned Testdata Snapshots & Diff.
type ProblemExtrasHandler struct {
	db    *sql.DB
	repo  *repositories.Queries
	perms *services.PermissionService
	store storage.Storage
	cache cache.Store
}

func NewProblemExtrasHandler(
	db *sql.DB,
	repo *repositories.Queries,
	perms *services.PermissionService,
	store storage.Storage,
	cacheStore cache.Store,
) *ProblemExtrasHandler {
	return &ProblemExtrasHandler{
		db:    db,
		repo:  repo,
		perms: perms,
		store: store,
		cache: cacheStore,
	}
}

type editorialDTO struct {
	ProblemCode string     `json:"problem_code"`
	Content     string     `json:"content"`
	IsPublic    bool       `json:"is_public"`
	PublishOn   *time.Time `json:"publish_on,omitempty"`
}

// editorialResponse extends editorialDTO with viewer-specific edit rights.
type editorialResponse struct {
	editorialDTO
	CanEdit bool `json:"can_edit"`
}

// canViewEditorial enforces editorial visibility policy:
//   - editors/staff always have access
//   - public editorials past publish_on (or without publish_on) are visible to anyone with problem access
//   - authenticated users who solved (AC) the accessible problem may also view the editorial
func canViewEditorial(isEditor, isPublic bool, publishOn *time.Time, hasAC bool, now time.Time) (bool, string) {
	if isEditor {
		return true, ""
	}
	if isPublic && (publishOn == nil || !publishOn.After(now)) {
		return true, ""
	}
	if hasAC {
		return true, ""
	}
	if !isPublic {
		return false, "editorial is not public"
	}
	return false, "editorial is not published yet"
}

func (h *ProblemExtrasHandler) userHasAC(ctx context.Context, problemID, userID int32) bool {
	if userID <= 0 || h.db == nil {
		return false
	}
	var exists bool
	err := h.db.QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM submissions
			WHERE problem_id = $1 AND user_id = $2 AND status = 'D' AND result = 'AC'
		)
	`, problemID, userID).Scan(&exists)
	return err == nil && exists
}

// GetEditorial serves GET /api/v1/problems/:code/editorial (cached 30m in Redis).
func (h *ProblemExtrasHandler) GetEditorial(c *fiber.Ctx) error {
	code := c.Params("code")
	problem, err := h.repo.GetProblemByCode(c.Context(), code)
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "problem not found")
	}

	isStaff := middleware.IsStaff(c)
	uid := middleware.UserID(c)

	// Enforce problem visibility first so hidden/private problems never leak editorials.
	accessible, err := h.perms.IsProblemAccessible(c.Context(), problem.ID, uid, isStaff)
	if err != nil || !accessible {
		return fiber.NewError(fiber.StatusForbidden, "problem is not accessible")
	}

	isEditor := isStaff
	if !isEditor && uid > 0 {
		if ok, err := h.perms.IsProblemEditable(c.Context(), problem.ID, uid, false); err == nil && ok {
			isEditor = true
		}
	}

	cacheKey := "editorial:" + code
	dto, hit := cache.GetJSON[editorialDTO](c.Context(), h.cache, cacheKey)
	if !hit {
		dto.ProblemCode = code
		var content sql.NullString
		var isPub sql.NullBool
		var pubOn sql.NullTime
		err = h.db.QueryRowContext(c.Context(), `
			SELECT content, is_public, publish_on FROM solutions WHERE problem_id = $1
		`, problem.ID).Scan(&content, &isPub, &pubOn)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return fiber.NewError(fiber.StatusNotFound, "editorial not found")
			}
			return fiber.NewError(fiber.StatusInternalServerError, "failed to load editorial")
		}
		dto.Content = content.String
		dto.IsPublic = isPub.Valid && isPub.Bool
		if pubOn.Valid {
			t := pubOn.Time
			dto.PublishOn = &t
		}
		cache.SetJSON(c.Context(), h.cache, cacheKey, dto, 30*time.Minute)
	}

	now := time.Now()
	allowed, reason := canViewEditorial(isEditor, dto.IsPublic, dto.PublishOn, false, now)
	if !allowed && uid > 0 {
		allowed, reason = canViewEditorial(isEditor, dto.IsPublic, dto.PublishOn, h.userHasAC(c.Context(), problem.ID, uid), now)
	}
	if !allowed {
		return fiber.NewError(fiber.StatusForbidden, reason)
	}
	return c.JSON(editorialResponse{
		editorialDTO: dto,
		CanEdit:      isEditor,
	})
}

// UpsertEditorial serves PUT /api/v1/problems/:code/editorial (editor/staff).
func (h *ProblemExtrasHandler) UpsertEditorial(c *fiber.Ctx) error {
	code := c.Params("code")
	problem, err := h.repo.GetProblemByCode(c.Context(), code)
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "problem not found")
	}

	uid := middleware.UserID(c)
	isStaff := middleware.IsStaff(c)
	if !isStaff {
		ok, err := h.perms.IsProblemEditable(c.Context(), problem.ID, uid, false)
		if err != nil || !ok {
			return fiber.NewError(fiber.StatusForbidden, "problem editor access required")
		}
	}

	var req struct {
		Content   string     `json:"content"`
		IsPublic  bool       `json:"is_public"`
		PublishOn *time.Time `json:"publish_on"`
	}
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	pub := time.Now()
	if req.PublishOn != nil {
		pub = *req.PublishOn
	}

	var solutionID int32
	var updatedBy any
	if uid > 0 {
		updatedBy = uid
	}
	if err := h.db.QueryRowContext(c.Context(), `
		INSERT INTO solutions (problem_id, content, is_public, publish_on, updated_by)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (problem_id) DO UPDATE
		SET content = EXCLUDED.content,
		    is_public = EXCLUDED.is_public,
		    publish_on = EXCLUDED.publish_on,
		    updated_by = COALESCE(EXCLUDED.updated_by, solutions.updated_by)
		RETURNING id
	`, problem.ID, req.Content, req.IsPublic, pub, updatedBy).Scan(&solutionID); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to save editorial")
	}

	if uid > 0 && solutionID > 0 {
		_, _ = h.db.ExecContext(c.Context(), `
			INSERT INTO solution_authors (solution_id, user_id)
			VALUES ($1, $2)
			ON CONFLICT (solution_id, user_id) DO NOTHING
		`, solutionID, uid)
	}

	cache.Invalidate(c.Context(), h.cache, "editorial:"+code)
	cache.Invalidate(c.Context(), h.cache, "contributors")
	cache.Invalidate(c.Context(), h.cache, "contributors-leaderboard")
	return c.JSON(editorialResponse{
		editorialDTO: editorialDTO{
			ProblemCode: code,
			Content:     req.Content,
			IsPublic:    req.IsPublic,
			PublishOn:   &pub,
		},
		CanEdit: true,
	})
}

// RankTuple represents the ranking tie-break order:
// (points DESC, time ASC, memory ASC, id ASC).
type RankTuple struct {
	Points float64
	Time   float64
	Memory float64
	ID     int32
}

// IsBetterRankTuple reports whether candidate strictly beats current under
// (points DESC, time ASC, memory ASC, id ASC).
func IsBetterRankTuple(candidate, current RankTuple) bool {
	if candidate.Points != current.Points {
		return candidate.Points > current.Points
	}
	if candidate.Time != current.Time {
		return candidate.Time < current.Time
	}
	if candidate.Memory != current.Memory {
		return candidate.Memory < current.Memory
	}
	return candidate.ID < current.ID
}

// ShouldCacheProblemRank limits rank caching to top-N first pages only.
func ShouldCacheProblemRank(page, perPage int) bool {
	return page >= 1 && page <= maxRankCachePage && perPage >= 1 && perPage <= maxRankCacheSize
}

// ShouldInvalidateProblemRank reports whether a newly graded submission breaks
// or establishes a user's personal best.
func ShouldInvalidateProblemRank(prevBest *RankTuple, curBest RankTuple) bool {
	if prevBest == nil {
		return true
	}
	return IsBetterRankTuple(curBest, *prevBest)
}

// RecordProblemRankUpdate invalidates cached rank pages for both "all" and the
// given language key ONLY when the submission improves/sets a personal best.
// Returns true when cache invalidation occurred.
func RecordProblemRankUpdate(
	ctx context.Context,
	cacheStore cache.Store,
	problemCode string,
	langKey string,
	prevBest *RankTuple,
	curBest RankTuple,
) bool {
	if !ShouldInvalidateProblemRank(prevBest, curBest) {
		return false
	}
	cache.InvalidatePrefix(ctx, cacheStore, fmt.Sprintf("prob-rank:%s:all:", problemCode))
	if lk := strings.ToUpper(strings.TrimSpace(langKey)); lk != "" && lk != "ALL" {
		cache.InvalidatePrefix(ctx, cacheStore, fmt.Sprintf("prob-rank:%s:%s:", problemCode, lk))
	}
	return true
}

type rankedSubRow struct {
	Rank         int       `json:"rank"`
	SubmissionID int32     `json:"submission_id"`
	Username     string    `json:"username"`
	Rating       *int32    `json:"rating"`
	Language     string    `json:"language"`
	Points       float64   `json:"points"`
	Time         float64   `json:"time"`
	Memory       float64   `json:"memory"`
	Result       string    `json:"result"`
	Date         time.Time `json:"date"`
}

// RankedSubmissions serves GET /api/v1/problems/:code/rank.
// Supports filtering by language_id (int) or language (key string).
// Caches only top-N first pages (page <= 3 && per_page <= 50) for 2 minutes.
func (h *ProblemExtrasHandler) RankedSubmissions(c *fiber.Ctx) error {
	code := c.Params("code")
	problem, err := h.repo.GetProblemByCode(c.Context(), code)
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "problem not found")
	}
	ok, err := h.perms.IsProblemAccessible(c.Context(), problem.ID, middleware.UserID(c), middleware.IsStaff(c))
	if err != nil || !ok {
		return fiber.NewError(fiber.StatusForbidden, "problem is not accessible")
	}

	page := max(c.QueryInt("page", 1), 1)
	perPage := c.QueryInt("per_page", 50)
	if perPage < 1 || perPage > 100 {
		perPage = 50
	}

	langKey := "all"
	var langIDArg sql.NullInt32
	var langKeyArg sql.NullString

	if rawLangID := strings.TrimSpace(c.Query("language_id")); rawLangID != "" {
		lid, err := strconv.Atoi(rawLangID)
		if err != nil || lid <= 0 {
			return fiber.NewError(fiber.StatusBadRequest, "invalid language_id")
		}
		var resolvedKey string
		if err := h.db.QueryRowContext(c.Context(), `SELECT key FROM languages WHERE id = $1`, lid).Scan(&resolvedKey); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return fiber.NewError(fiber.StatusNotFound, "language not found")
			}
			return fiber.NewError(fiber.StatusInternalServerError, "failed to resolve language")
		}
		langIDArg = sql.NullInt32{Int32: int32(lid), Valid: true}
		langKey = strings.ToUpper(strings.TrimSpace(resolvedKey))
	} else if lang := strings.ToUpper(strings.TrimSpace(c.Query("language"))); lang != "" {
		langKeyArg = sql.NullString{String: lang, Valid: true}
		langKey = lang
	}

	offset := (page - 1) * perPage
	shouldCache := ShouldCacheProblemRank(page, perPage)
	cacheKey := fmt.Sprintf("prob-rank:%s:%s:%d:%d", code, langKey, page, perPage)
	if shouldCache {
		if cached, hit := cache.GetJSON[fiber.Map](c.Context(), h.cache, cacheKey); hit {
			return c.JSON(cached)
		}
	}

	rows, err := h.db.QueryContext(c.Context(), `
		WITH best AS (
			SELECT DISTINCT ON (s.user_id)
			       s.id, s.user_id, l.key AS lang_key,
			       COALESCE(s.points, 0) AS points,
			       COALESCE(s.time, 0) AS time_sec,
			       COALESCE(s.memory, 0) AS mem_kb,
			       COALESCE(s.result, '') AS result,
			       s.date
			FROM submissions s
			JOIN languages l ON l.id = s.language_id
			WHERE s.problem_id = $1
			  AND s.status = 'D'
			  AND ($2::int IS NULL OR s.language_id = $2)
			  AND ($3::text IS NULL OR l.key = $3)
			ORDER BY s.user_id, COALESCE(s.points, 0) DESC, COALESCE(s.time, 0) ASC, COALESCE(s.memory, 0) ASC, s.id ASC
		)
		SELECT b.id, u.username, u.rating, b.lang_key, b.points, b.time_sec, b.mem_kb, b.result, b.date
		FROM best b
		JOIN users u ON u.id = b.user_id
		ORDER BY b.points DESC, b.time_sec ASC, b.mem_kb ASC, b.id ASC
		LIMIT $4 OFFSET $5
	`, problem.ID, langIDArg, langKeyArg, perPage, offset)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to query ranked submissions")
	}
	defer rows.Close()

	out := make([]rankedSubRow, 0, perPage)
	idx := 0
	for rows.Next() {
		var r rankedSubRow
		var rating sql.NullInt32
		if err := rows.Scan(&r.SubmissionID, &r.Username, &rating, &r.Language, &r.Points, &r.Time, &r.Memory, &r.Result, &r.Date); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to scan ranked row")
		}
		if rating.Valid {
			v := rating.Int32
			r.Rating = &v
		}
		idx++
		r.Rank = offset + idx
		out = append(out, r)
	}

	var total int64
	_ = h.db.QueryRowContext(c.Context(), `
		SELECT COUNT(DISTINCT s.user_id)
		FROM submissions s
		JOIN languages l ON l.id = s.language_id
		WHERE s.problem_id = $1
		  AND s.status = 'D'
		  AND ($2::int IS NULL OR s.language_id = $2)
		  AND ($3::text IS NULL OR l.key = $3)
	`, problem.ID, langIDArg, langKeyArg).Scan(&total)

	resp := fiber.Map{
		"problem":     code,
		"submissions": out,
		"total":       total,
		"page":        page,
		"per_page":    perPage,
	}
	if shouldCache {
		cache.SetJSON(c.Context(), h.cache, cacheKey, resp, 2*time.Minute)
	}
	return c.JSON(resp)
}

// InvalidateTagProblemSets drops Redis Set caches and legacy random-problem lists
// for the specified tag codes plus the global public problem set.
func InvalidateTagProblemSets(ctx context.Context, cacheStore cache.Store, tagCodes ...string) {
	cache.Invalidate(ctx, cacheStore, tagAllPublicSetKey)
	cache.Invalidate(ctx, cacheStore, "random-problems:")
	seen := make(map[string]struct{}, len(tagCodes))
	for _, tc := range tagCodes {
		norm := strings.ToLower(strings.TrimSpace(tc))
		if norm == "" {
			continue
		}
		if _, dup := seen[norm]; dup {
			continue
		}
		seen[norm] = struct{}{}
		cache.Invalidate(ctx, cacheStore, tagProblemSetKey(norm))
		cache.Invalidate(ctx, cacheStore, "random-problems:"+norm)
	}
}

func parseTagQuery(c *fiber.Ctx) ([]string, string) {
	seen := make(map[string]struct{})
	add := func(raw string) {
		norm := strings.ToLower(strings.TrimSpace(raw))
		if norm != "" {
			seen[norm] = struct{}{}
		}
	}
	if single := c.Query("tag"); single != "" {
		add(single)
	}
	if multi := c.Query("tags"); multi != "" {
		for _, part := range strings.Split(multi, ",") {
			add(part)
		}
	}
	tags := make([]string, 0, len(seen))
	for t := range seen {
		tags = append(tags, t)
	}
	sort.Strings(tags)

	mode := strings.ToLower(strings.TrimSpace(c.Query("mode")))
	if mode != "or" {
		mode = "and"
	}
	return tags, mode
}

func (h *ProblemExtrasHandler) queryPublicProblemCodesByTag(ctx context.Context, tagCode string) ([]string, error) {
	var rows *sql.Rows
	var err error
	if tagCode == "" {
		rows, err = h.db.QueryContext(ctx, `
			SELECT p.code FROM problems p
			WHERE p.is_public = TRUE AND COALESCE(p.is_organization_private, FALSE) = FALSE
			  AND p.deleted_at IS NULL
		`)
	} else {
		rows, err = h.db.QueryContext(ctx, `
			SELECT DISTINCT p.code
			FROM problems p
			JOIN tag_data td ON td.problem_id = p.id
			JOIN tags t ON t.id = td.tag_id
			WHERE p.is_public = TRUE AND COALESCE(p.is_organization_private, FALSE) = FALSE
			  AND p.deleted_at IS NULL AND t.code = $1
		`, tagCode)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	codes := make([]string, 0, 64)
	for rows.Next() {
		var code string
		if err := rows.Scan(&code); err == nil {
			codes = append(codes, code)
		}
	}
	return codes, rows.Err()
}

func (h *ProblemExtrasHandler) queryPublicProblemCodesMultiTag(ctx context.Context, tagCodes []string, mode string) ([]string, error) {
	if len(tagCodes) == 0 {
		return h.queryPublicProblemCodesByTag(ctx, "")
	}
	if len(tagCodes) == 1 {
		return h.queryPublicProblemCodesByTag(ctx, tagCodes[0])
	}
	placeholders := make([]string, len(tagCodes))
	args := make([]any, len(tagCodes))
	for i, tc := range tagCodes {
		placeholders[i] = fmt.Sprintf("$%d", i+1)
		args[i] = tc
	}
	inClause := strings.Join(placeholders, ", ")

	var query string
	if mode == "or" {
		query = fmt.Sprintf(`
			SELECT DISTINCT p.code
			FROM problems p
			JOIN tag_data td ON td.problem_id = p.id
			JOIN tags t ON t.id = td.tag_id
			WHERE p.is_public = TRUE AND COALESCE(p.is_organization_private, FALSE) = FALSE
			  AND p.deleted_at IS NULL AND t.code IN (%s)
			ORDER BY p.code ASC
		`, inClause)
	} else {
		args = append(args, len(tagCodes))
		query = fmt.Sprintf(`
			SELECT p.code
			FROM problems p
			JOIN tag_data td ON td.problem_id = p.id
			JOIN tags t ON t.id = td.tag_id
			WHERE p.is_public = TRUE AND COALESCE(p.is_organization_private, FALSE) = FALSE
			  AND p.deleted_at IS NULL AND t.code IN (%s)
			GROUP BY p.id, p.code
			HAVING COUNT(DISTINCT t.code) = $%d
			ORDER BY p.code ASC
		`, inClause, len(args))
	}

	rows, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	codes := make([]string, 0)
	for rows.Next() {
		var code string
		if err := rows.Scan(&code); err == nil {
			codes = append(codes, code)
		}
	}
	return codes, rows.Err()
}

// ResolveTagSetCodes returns problem codes matching tagCodes under AND (SInter) or OR (SUnion).
func ResolveTagSetCodes(ctx context.Context, ss cache.SetStore, tagCodes []string, mode string) ([]string, error) {
	if len(tagCodes) == 0 {
		return ss.SMembers(ctx, tagAllPublicSetKey)
	}
	if len(tagCodes) == 1 {
		return ss.SMembers(ctx, tagProblemSetKey(tagCodes[0]))
	}
	keys := make([]string, len(tagCodes))
	for i, tc := range tagCodes {
		keys[i] = tagProblemSetKey(tc)
	}
	if strings.EqualFold(mode, "or") {
		return ss.SUnion(ctx, keys...)
	}
	return ss.SInter(ctx, keys...)
}

func (h *ProblemExtrasHandler) ensureTagSet(ctx context.Context, ss cache.SetStore, tagCode string) (string, bool, error) {
	key := tagAllPublicSetKey
	if tagCode != "" {
		key = tagProblemSetKey(tagCode)
	}
	card, err := ss.SCard(ctx, key)
	if err == nil && card > 0 {
		return key, true, nil
	}
	codes, qErr := h.queryPublicProblemCodesByTag(ctx, tagCode)
	if qErr != nil {
		return key, false, qErr
	}
	if len(codes) == 0 {
		return key, false, nil
	}
	_ = ss.SReplace(ctx, key, codes, tagSetTTL)
	return key, true, nil
}

// RandomProblem serves GET /api/v1/problems/random?tag=...&tags=a,b&mode=and|or.
// Uses Redis Set SRandMember for O(1) selection on 0/1 tags, SInter/SUnion for
// multi-tag queries, and falls back to SQL if Redis is unavailable.
func (h *ProblemExtrasHandler) RandomProblem(c *fiber.Ctx) error {
	ctx := c.Context()
	tags, mode := parseTagQuery(c)

	if ss, ok := h.cache.(cache.SetStore); ok {
		if len(tags) <= 1 {
			tc := ""
			if len(tags) == 1 {
				tc = tags[0]
			}
			key, hasItems, err := h.ensureTagSet(ctx, ss, tc)
			if err == nil {
				if !hasItems {
					return fiber.NewError(fiber.StatusNotFound, "no public problems match")
				}
				if code, rErr := ss.SRandMember(ctx, key); rErr == nil && code != "" {
					var stillPublic bool
					if err := h.db.QueryRowContext(ctx, `
						SELECT EXISTS(
							SELECT 1 FROM problems
							WHERE code = $1 AND is_public = TRUE
							  AND COALESCE(is_organization_private, FALSE) = FALSE
							  AND deleted_at IS NULL
						)
					`, code).Scan(&stillPublic); err == nil && stillPublic {
						return c.JSON(fiber.Map{"code": code})
					}
					cache.Invalidate(ctx, h.cache, key)
				}
			}
		} else {
			allLoaded := true
			for _, tc := range tags {
				if _, _, err := h.ensureTagSet(ctx, ss, tc); err != nil {
					allLoaded = false
					break
				}
			}
			if allLoaded {
				if codes, err := ResolveTagSetCodes(ctx, ss, tags, mode); err == nil {
					if len(codes) == 0 {
						return fiber.NewError(fiber.StatusNotFound, "no public problems match")
					}
					return c.JSON(fiber.Map{"code": codes[rand.Intn(len(codes))]})
				}
			}
		}
	}

	codes, err := h.queryPublicProblemCodesMultiTag(ctx, tags, mode)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to load problem pool")
	}
	if len(codes) == 0 {
		return fiber.NewError(fiber.StatusNotFound, "no public problems match")
	}
	return c.JSON(fiber.Map{"code": codes[rand.Intn(len(codes))]})
}

// FilterProblemsByTags serves GET /api/v1/tags/filter?tags=a,b&mode=and|or.
// Uses Redis Set SInter (AND) / SUnion (OR) with SQL fallback.
func (h *ProblemExtrasHandler) FilterProblemsByTags(c *fiber.Ctx) error {
	ctx := c.Context()
	tags, mode := parseTagQuery(c)
	if len(tags) == 0 {
		return c.JSON(fiber.Map{"tags": tags, "mode": mode, "problems": []fiber.Map{}})
	}

	var codes []string
	resolvedFromCache := false
	if ss, ok := h.cache.(cache.SetStore); ok {
		allLoaded := true
		for _, tc := range tags {
			if _, _, err := h.ensureTagSet(ctx, ss, tc); err != nil {
				allLoaded = false
				break
			}
		}
		if allLoaded {
			if cList, err := ResolveTagSetCodes(ctx, ss, tags, mode); err == nil {
				codes = cList
				resolvedFromCache = true
			}
		}
	}

	if !resolvedFromCache {
		var err error
		codes, err = h.queryPublicProblemCodesMultiTag(ctx, tags, mode)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to filter problems by tags")
		}
	}

	if len(codes) == 0 {
		return c.JSON(fiber.Map{"tags": tags, "mode": mode, "problems": []fiber.Map{}})
	}

	placeholders := make([]string, len(codes))
	args := make([]any, len(codes))
	for i, code := range codes {
		placeholders[i] = fmt.Sprintf("$%d", i+1)
		args[i] = code
	}
	rows, err := h.db.QueryContext(ctx, fmt.Sprintf(`
		SELECT p.code, p.name, p.points, COALESCE(p.ac_rate, 0), COALESCE(p.user_count, 0)
		FROM problems p
		WHERE p.code IN (%s)
		  AND p.is_public = TRUE AND COALESCE(p.is_organization_private, FALSE) = FALSE
		  AND p.deleted_at IS NULL
		ORDER BY p.code ASC
	`, strings.Join(placeholders, ", ")), args...)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to load filtered problems")
	}
	defer rows.Close()

	problems := make([]fiber.Map, 0, len(codes))
	for rows.Next() {
		var pCode, pName string
		var pts, acRate float64
		var uCnt int32
		if err := rows.Scan(&pCode, &pName, &pts, &acRate, &uCnt); err != nil {
			continue
		}
		problems = append(problems, fiber.Map{
			"code":       pCode,
			"name":       pName,
			"points":     pts,
			"ac_rate":    acRate,
			"user_count": uCnt,
		})
	}
	return c.JSON(fiber.Map{"tags": tags, "mode": mode, "problems": problems})
}

// ListTagGroups serves GET /api/v1/tag-groups.
func (h *ProblemExtrasHandler) ListTagGroups(c *fiber.Ctx) error {
	rows, err := h.db.QueryContext(c.Context(), `
		SELECT tg.id, tg.name, tg.code,
		       (SELECT COUNT(*) FROM tags t WHERE t.group_id = tg.id) AS tag_count
		FROM tag_groups tg
		ORDER BY tg.name ASC
	`)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to list tag groups")
	}
	defer rows.Close()

	groups := make([]fiber.Map, 0)
	for rows.Next() {
		var id int32
		var name, code string
		var tagCount int64
		if err := rows.Scan(&id, &name, &code, &tagCount); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to scan tag group")
		}
		groups = append(groups, fiber.Map{
			"id":        id,
			"name":      name,
			"code":      code,
			"tag_count": tagCount,
		})
	}
	return c.JSON(fiber.Map{"groups": groups})
}

// CreateTagGroup serves POST /api/v1/tag-groups (staff).
func (h *ProblemExtrasHandler) CreateTagGroup(c *fiber.Ctx) error {
	var req struct {
		Name string `json:"name"`
		Code string `json:"code"`
	}
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Code = strings.ToLower(strings.TrimSpace(req.Code))
	if req.Name == "" || req.Code == "" {
		return fiber.NewError(fiber.StatusBadRequest, "name and code are required")
	}
	var id int32
	if err := h.db.QueryRowContext(c.Context(), `
		INSERT INTO tag_groups (name, code) VALUES ($1, $2) RETURNING id
	`, req.Name, req.Code).Scan(&id); err != nil {
		return fiber.NewError(fiber.StatusConflict, "tag group already exists")
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"id": id, "name": req.Name, "code": req.Code})
}

// UpdateTagGroup serves PUT /api/v1/tag-groups/:code (staff).
func (h *ProblemExtrasHandler) UpdateTagGroup(c *fiber.Ctx) error {
	oldCode := strings.ToLower(strings.TrimSpace(c.Params("code")))
	var req struct {
		Name *string `json:"name"`
		Code *string `json:"code"`
	}
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}

	var id int32
	var curName, curCode string
	if err := h.db.QueryRowContext(c.Context(), `SELECT id, name, code FROM tag_groups WHERE code = $1`, oldCode).
		Scan(&id, &curName, &curCode); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fiber.NewError(fiber.StatusNotFound, "tag group not found")
		}
		return fiber.NewError(fiber.StatusInternalServerError, "failed to load tag group")
	}
	if req.Name != nil {
		curName = strings.TrimSpace(*req.Name)
	}
	if req.Code != nil {
		curCode = strings.ToLower(strings.TrimSpace(*req.Code))
	}
	if curName == "" || curCode == "" {
		return fiber.NewError(fiber.StatusBadRequest, "name and code cannot be empty")
	}
	if _, err := h.db.ExecContext(c.Context(), `
		UPDATE tag_groups SET name = $1, code = $2 WHERE id = $3
	`, curName, curCode, id); err != nil {
		return fiber.NewError(fiber.StatusConflict, "tag group code already exists")
	}
	return c.JSON(fiber.Map{"id": id, "name": curName, "code": curCode})
}

// DeleteTagGroup serves DELETE /api/v1/tag-groups/:code (staff).
func (h *ProblemExtrasHandler) DeleteTagGroup(c *fiber.Ctx) error {
	code := strings.ToLower(strings.TrimSpace(c.Params("code")))
	res, err := h.db.ExecContext(c.Context(), `DELETE FROM tag_groups WHERE code = $1`, code)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to delete tag group")
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return fiber.NewError(fiber.StatusNotFound, "tag group not found")
	}
	return c.JSON(fiber.Map{"deleted": code})
}

// ListTags serves GET /api/v1/tags.
func (h *ProblemExtrasHandler) ListTags(c *fiber.Ctx) error {
	rows, err := h.db.QueryContext(c.Context(), `
		SELECT t.id, t.name, t.code, t.group_id, tg.name AS group_name, tg.code AS group_code,
		       (SELECT COUNT(DISTINCT td.problem_id) FROM tag_data td WHERE td.tag_id = t.id) AS problem_count
		FROM tags t
		LEFT JOIN tag_groups tg ON tg.id = t.group_id
		ORDER BY t.name ASC
	`)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to list tags")
	}
	defer rows.Close()

	tags := make([]fiber.Map, 0)
	for rows.Next() {
		var id int32
		var name, code string
		var groupID sql.NullInt32
		var groupName, groupCode sql.NullString
		var count int64
		if err := rows.Scan(&id, &name, &code, &groupID, &groupName, &groupCode, &count); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to scan tag")
		}
		item := fiber.Map{
			"id":            id,
			"name":          name,
			"code":          code,
			"group":         groupName.String,
			"group_code":    groupCode.String,
			"problem_count": count,
		}
		if groupID.Valid {
			item["group_id"] = groupID.Int32
		}
		tags = append(tags, item)
	}
	return c.JSON(fiber.Map{"tags": tags})
}

// CreateTag serves POST /api/v1/tags (staff).
func (h *ProblemExtrasHandler) CreateTag(c *fiber.Ctx) error {
	var req struct {
		Name    string `json:"name"`
		Code    string `json:"code"`
		GroupID *int32 `json:"group_id"`
	}
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Code = strings.ToLower(strings.TrimSpace(req.Code))
	if req.Name == "" || req.Code == "" {
		return fiber.NewError(fiber.StatusBadRequest, "name and code are required")
	}
	var id int32
	if err := h.db.QueryRowContext(c.Context(), `
		INSERT INTO tags (name, code, group_id) VALUES ($1, $2, $3)
		RETURNING id
	`, req.Name, req.Code, req.GroupID).Scan(&id); err != nil {
		return fiber.NewError(fiber.StatusConflict, "tag already exists or invalid group")
	}
	InvalidateTagProblemSets(c.Context(), h.cache, req.Code)
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"id": id, "name": req.Name, "code": req.Code, "group_id": req.GroupID})
}

// UpdateTag serves PUT /api/v1/tags/:code (staff).
func (h *ProblemExtrasHandler) UpdateTag(c *fiber.Ctx) error {
	oldCode := strings.ToLower(strings.TrimSpace(c.Params("code")))
	var req struct {
		Name       *string `json:"name"`
		Code       *string `json:"code"`
		GroupID    *int32  `json:"group_id"`
		ClearGroup bool    `json:"clear_group"`
	}
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}

	var id int32
	var curName, curCode string
	var curGroup sql.NullInt32
	if err := h.db.QueryRowContext(c.Context(), `
		SELECT id, name, code, group_id FROM tags WHERE code = $1
	`, oldCode).Scan(&id, &curName, &curCode, &curGroup); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fiber.NewError(fiber.StatusNotFound, "tag not found")
		}
		return fiber.NewError(fiber.StatusInternalServerError, "failed to load tag")
	}
	if req.Name != nil {
		curName = strings.TrimSpace(*req.Name)
	}
	if req.Code != nil {
		curCode = strings.ToLower(strings.TrimSpace(*req.Code))
	}
	if req.ClearGroup {
		curGroup = sql.NullInt32{}
	} else if req.GroupID != nil {
		curGroup = sql.NullInt32{Int32: *req.GroupID, Valid: true}
	}
	if curName == "" || curCode == "" {
		return fiber.NewError(fiber.StatusBadRequest, "name and code cannot be empty")
	}
	if _, err := h.db.ExecContext(c.Context(), `
		UPDATE tags SET name = $1, code = $2, group_id = $3 WHERE id = $4
	`, curName, curCode, curGroup, id); err != nil {
		return fiber.NewError(fiber.StatusConflict, "tag code already exists or invalid group")
	}
	InvalidateTagProblemSets(c.Context(), h.cache, oldCode, curCode)
	resp := fiber.Map{"id": id, "name": curName, "code": curCode}
	if curGroup.Valid {
		resp["group_id"] = curGroup.Int32
	}
	return c.JSON(resp)
}

// DeleteTag serves DELETE /api/v1/tags/:code (staff).
func (h *ProblemExtrasHandler) DeleteTag(c *fiber.Ctx) error {
	code := strings.ToLower(strings.TrimSpace(c.Params("code")))
	if _, err := h.db.ExecContext(c.Context(), `DELETE FROM tags WHERE code = $1`, code); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to delete tag")
	}
	InvalidateTagProblemSets(c.Context(), h.cache, code)
	return c.JSON(fiber.Map{"deleted": code})
}

// ListTagProblems serves GET /api/v1/tags/:code/problems.
func (h *ProblemExtrasHandler) ListTagProblems(c *fiber.Ctx) error {
	code := strings.ToLower(strings.TrimSpace(c.Params("code")))
	rows, err := h.db.QueryContext(c.Context(), `
		SELECT p.code, p.name, p.points, COALESCE(p.ac_rate, 0), COALESCE(p.user_count, 0)
		FROM problems p
		JOIN tag_data td ON td.problem_id = p.id
		JOIN tags t ON t.id = td.tag_id
		WHERE t.code = $1 AND p.is_public = TRUE AND COALESCE(p.is_organization_private, FALSE) = FALSE
		  AND p.deleted_at IS NULL
		ORDER BY p.code ASC
	`, code)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to list tagged problems")
	}
	defer rows.Close()

	problems := make([]fiber.Map, 0)
	for rows.Next() {
		var pCode, pName string
		var pts, acRate float64
		var uCnt int32
		if err := rows.Scan(&pCode, &pName, &pts, &acRate, &uCnt); err != nil {
			continue
		}
		problems = append(problems, fiber.Map{
			"code":       pCode,
			"name":       pName,
			"points":     pts,
			"ac_rate":    acRate,
			"user_count": uCnt,
		})
	}
	return c.JSON(fiber.Map{"tag": code, "problems": problems})
}

// AssignProblemTag serves POST /api/v1/problems/:code/tags (auth).
func (h *ProblemExtrasHandler) AssignProblemTag(c *fiber.Ctx) error {
	pCode := c.Params("code")
	problem, err := h.repo.GetProblemByCode(c.Context(), pCode)
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "problem not found")
	}
	var req struct {
		TagCode string `json:"tag_code"`
		Reason  string `json:"reason"`
	}
	if err := c.BodyParser(&req); err != nil || strings.TrimSpace(req.TagCode) == "" {
		return fiber.NewError(fiber.StatusBadRequest, "tag_code is required")
	}
	normTag := strings.ToLower(strings.TrimSpace(req.TagCode))
	var tagID int32
	if err := h.db.QueryRowContext(c.Context(), `SELECT id FROM tags WHERE code = $1`, normTag).Scan(&tagID); err != nil {
		return fiber.NewError(fiber.StatusNotFound, "tag not found")
	}

	if _, err := h.db.ExecContext(c.Context(), `
		INSERT INTO tag_problems (tag_id, problem_id, user_id, reason) VALUES ($1, $2, $3, $4)
	`, tagID, problem.ID, middleware.UserID(c), req.Reason); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to record tag assignment")
	}

	// Staff or problem editors promote the tag into active tag_data immediately.
	isEditor := middleware.IsStaff(c)
	if !isEditor {
		if ok, err := h.perms.IsProblemEditable(c.Context(), problem.ID, middleware.UserID(c), false); err == nil && ok {
			isEditor = true
		}
	}
	if isEditor {
		_, _ = h.db.ExecContext(c.Context(), `
			INSERT INTO tag_data (tag_id, problem_id, confidence)
			SELECT $1, $2, 1.0
			WHERE NOT EXISTS (SELECT 1 FROM tag_data WHERE tag_id = $1 AND problem_id = $2)
		`, tagID, problem.ID)
		InvalidateTagProblemSets(c.Context(), h.cache, normTag)
	}

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"problem":  pCode,
		"tag_code": normTag,
		"active":   isEditor,
	})
}

// IsSafePackagePath rejects empty, absolute, traversal, and hidden archive entries.
func IsSafePackagePath(entry string) bool {
	if entry == "" || strings.HasPrefix(entry, "/") || strings.HasPrefix(entry, "\\") {
		return false
	}
	if strings.Contains(entry, "\\") {
		return false
	}
	for _, seg := range strings.Split(entry, "/") {
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, ".") {
			return false
		}
	}
	cleaned := path.Clean(entry)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "/") || strings.HasPrefix(cleaned, "../") {
		return false
	}
	return true
}

// ExportPackage streams a problem's testdata + init.yml as a ZIP directly to the
// HTTP response without writing any temporary archive to disk.
// GET /api/v1/problems/:code/package
func (h *ProblemExtrasHandler) ExportPackage(c *fiber.Ctx) error {
	code := c.Params("code")
	problem, err := h.repo.GetProblemByCode(c.Context(), code)
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "problem not found")
	}
	ok, err := h.perms.IsProblemEditable(c.Context(), problem.ID, middleware.UserID(c), middleware.IsStaff(c))
	if err != nil || !ok {
		return fiber.NewError(fiber.StatusForbidden, "problem editor access required")
	}
	files, err := h.store.List(code)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to list problem files")
	}

	c.Set("Content-Type", "application/zip")
	c.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-package.zip"`, code))
	c.Context().SetBodyStreamWriter(func(w *bufio.Writer) {
		zw := zip.NewWriter(w)
		wroteInit := false
		for _, rel := range files {
			entryName := strings.TrimPrefix(filepath.ToSlash(rel), code+"/")
			if !IsSafePackagePath(entryName) {
				continue
			}
			rc, err := h.store.Open(rel)
			if err != nil {
				continue
			}
			fw, err := zw.Create(entryName)
			if err == nil {
				_, _ = io.Copy(fw, rc)
				if entryName == "init.yml" {
					wroteInit = true
				}
			}
			_ = rc.Close()
		}
		if !wroteInit {
			if rc, err := h.store.Open(code + "/init.yml"); err == nil {
				if fw, err := zw.Create("init.yml"); err == nil {
					_, _ = io.Copy(fw, rc)
				}
				_ = rc.Close()
			}
		}
		_ = zw.Close()
		_ = w.Flush()
	})
	return nil
}

// ManifestDiff holds sorted file-level differences between two SHA-256 manifests.
type ManifestDiff struct {
	Added    []string `json:"added"`
	Removed  []string `json:"removed"`
	Modified []string `json:"modified"`
}

// DiffTestdataManifests computes sorted added, removed, and modified files
// moving from `from` manifest to `to` manifest.
func DiffTestdataManifests(from, to map[string]string) ManifestDiff {
	diff := ManifestDiff{
		Added:    []string{},
		Removed:  []string{},
		Modified: []string{},
	}
	for k, toHash := range to {
		if fromHash, exists := from[k]; !exists {
			diff.Added = append(diff.Added, k)
		} else if fromHash != toHash {
			diff.Modified = append(diff.Modified, k)
		}
	}
	for k := range from {
		if _, exists := to[k]; !exists {
			diff.Removed = append(diff.Removed, k)
		}
	}
	sort.Strings(diff.Added)
	sort.Strings(diff.Removed)
	sort.Strings(diff.Modified)
	return diff
}

func (h *ProblemExtrasHandler) buildDiskManifest(code string) (map[string]string, error) {
	diskFiles, err := h.store.List(code)
	if err != nil {
		return nil, err
	}
	manifest := make(map[string]string, len(diskFiles))
	for _, f := range diskFiles {
		short := strings.TrimPrefix(filepath.ToSlash(f), code+"/")
		if !IsSafePackagePath(short) {
			continue
		}
		sum := ""
		if rc, err := h.store.Open(f); err == nil {
			hasher := sha256.New()
			_, _ = io.Copy(hasher, rc)
			_ = rc.Close()
			sum = hex.EncodeToString(hasher.Sum(nil))
		}
		manifest[short] = sum
	}
	return manifest, nil
}

// CreateTestdataSnapshot serves POST /api/v1/problems/:code/testdata/snapshot.
func (h *ProblemExtrasHandler) CreateTestdataSnapshot(c *fiber.Ctx) error {
	code := c.Params("code")
	problem, err := h.repo.GetProblemByCode(c.Context(), code)
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "problem not found")
	}
	uid := middleware.UserID(c)
	ok, err := h.perms.IsProblemEditable(c.Context(), problem.ID, uid, middleware.IsStaff(c))
	if err != nil || !ok {
		return fiber.NewError(fiber.StatusForbidden, "problem editor access required")
	}

	var req struct {
		Note string `json:"note"`
	}
	if len(c.Body()) > 0 {
		_ = c.BodyParser(&req)
	}

	manifest, err := h.buildDiskManifest(code)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to read testdata files")
	}
	manifestJSON, err := json.Marshal(manifest)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to encode manifest")
	}

	var createdBy sql.NullInt32
	if uid > 0 {
		createdBy = sql.NullInt32{Int32: uid, Valid: true}
	}

	var snapID int64
	var version int
	var createdAt time.Time
	if err := h.db.QueryRowContext(c.Context(), `
		INSERT INTO problem_testdata_snapshots (problem_id, version, manifest_json, created_by, note)
		VALUES (
			$1,
			(SELECT COALESCE(MAX(version), 0) + 1 FROM problem_testdata_snapshots WHERE problem_id = $2),
			$3::jsonb,
			$4,
			$5
		)
		RETURNING id, version, created_at
	`, problem.ID, problem.ID, string(manifestJSON), createdBy, strings.TrimSpace(req.Note)).
		Scan(&snapID, &version, &createdAt); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to create testdata snapshot")
	}

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"id":         snapID,
		"problem":    code,
		"version":    version,
		"file_count": len(manifest),
		"note":       strings.TrimSpace(req.Note),
		"created_at": createdAt,
		"manifest":   manifest,
	})
}

// ListTestdataSnapshots serves GET /api/v1/problems/:code/testdata/snapshots.
func (h *ProblemExtrasHandler) ListTestdataSnapshots(c *fiber.Ctx) error {
	code := c.Params("code")
	problem, err := h.repo.GetProblemByCode(c.Context(), code)
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "problem not found")
	}
	ok, err := h.perms.IsProblemEditable(c.Context(), problem.ID, middleware.UserID(c), middleware.IsStaff(c))
	if err != nil || !ok {
		return fiber.NewError(fiber.StatusForbidden, "problem editor access required")
	}

	rows, err := h.db.QueryContext(c.Context(), `
		SELECT s.id, s.version, s.manifest_json, COALESCE(s.note, ''), s.created_at, COALESCE(u.username, '')
		FROM problem_testdata_snapshots s
		LEFT JOIN users u ON u.id = s.created_by
		WHERE s.problem_id = $1
		ORDER BY s.version DESC
	`, problem.ID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to list testdata snapshots")
	}
	defer rows.Close()

	snapshots := make([]fiber.Map, 0)
	for rows.Next() {
		var id int64
		var version int
		var rawJSON []byte
		var note, username string
		var createdAt time.Time
		if err := rows.Scan(&id, &version, &rawJSON, &note, &createdAt, &username); err != nil {
			continue
		}
		var manifest map[string]string
		_ = json.Unmarshal(rawJSON, &manifest)
		snapshots = append(snapshots, fiber.Map{
			"id":         id,
			"version":    version,
			"file_count": len(manifest),
			"note":       note,
			"created_by": username,
			"created_at": createdAt,
		})
	}
	return c.JSON(fiber.Map{"problem": code, "snapshots": snapshots})
}

func (h *ProblemExtrasHandler) loadSnapshotManifest(ctx context.Context, problemID int32, version int) (map[string]string, error) {
	var rawJSON []byte
	err := h.db.QueryRowContext(ctx, `
		SELECT manifest_json FROM problem_testdata_snapshots
		WHERE problem_id = $1 AND version = $2
	`, problemID, version).Scan(&rawJSON)
	if err != nil {
		return nil, err
	}
	manifest := make(map[string]string)
	if err := json.Unmarshal(rawJSON, &manifest); err != nil {
		return nil, err
	}
	return manifest, nil
}

// TestdataDiff serves GET /api/v1/problems/:code/testdata/diff?from=<v1>&to=<v2>.
// When from/to versions are supplied, diffs the two saved SHA-256 snapshot manifests.
// Otherwise compares current disk checksums against the latest snapshot and DB test cases.
func (h *ProblemExtrasHandler) TestdataDiff(c *fiber.Ctx) error {
	code := c.Params("code")
	problem, err := h.repo.GetProblemByCode(c.Context(), code)
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "problem not found")
	}
	ok, err := h.perms.IsProblemEditable(c.Context(), problem.ID, middleware.UserID(c), middleware.IsStaff(c))
	if err != nil || !ok {
		return fiber.NewError(fiber.StatusForbidden, "problem editor access required")
	}

	rawFrom := strings.TrimSpace(c.Query("from"))
	rawTo := strings.TrimSpace(c.Query("to"))
	if rawFrom != "" || rawTo != "" {
		fromV, errF := strconv.Atoi(rawFrom)
		toV, errT := strconv.Atoi(rawTo)
		if errF != nil || errT != nil || fromV <= 0 || toV <= 0 {
			return fiber.NewError(fiber.StatusBadRequest, "both 'from' and 'to' must be positive snapshot versions")
		}
		fromManifest, err := h.loadSnapshotManifest(c.Context(), problem.ID, fromV)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return fiber.NewError(fiber.StatusNotFound, fmt.Sprintf("snapshot version %d not found", fromV))
			}
			return fiber.NewError(fiber.StatusInternalServerError, "failed to load from snapshot")
		}
		toManifest, err := h.loadSnapshotManifest(c.Context(), problem.ID, toV)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return fiber.NewError(fiber.StatusNotFound, fmt.Sprintf("snapshot version %d not found", toV))
			}
			return fiber.NewError(fiber.StatusInternalServerError, "failed to load to snapshot")
		}
		diff := DiffTestdataManifests(fromManifest, toManifest)
		return c.JSON(fiber.Map{
			"problem":      code,
			"from_version": fromV,
			"to_version":   toV,
			"added":        diff.Added,
			"removed":      diff.Removed,
			"modified":     diff.Modified,
		})
	}

	diskSet, err := h.buildDiskManifest(code)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to list disk files")
	}

	dbRows, err := h.db.QueryContext(c.Context(), `
		SELECT ptc.input_file, ptc.output_file
		FROM problem_test_cases ptc
		JOIN problem_data pd ON pd.id = ptc.problem_data_id
		WHERE pd.problem_id = $1
	`, problem.ID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to query db testcases")
	}
	defer dbRows.Close()

	dbSet := make(map[string]bool)
	missingOnDisk := make([]string, 0)
	for dbRows.Next() {
		var inF, outF sql.NullString
		if err := dbRows.Scan(&inF, &outF); err != nil {
			continue
		}
		for _, fn := range []string{inF.String, outF.String} {
			if fn == "" {
				continue
			}
			dbSet[fn] = true
			if _, ok := diskSet[fn]; !ok {
				missingOnDisk = append(missingOnDisk, fn)
			}
		}
	}

	untrackedOnDisk := make([]string, 0)
	for fn := range diskSet {
		if fn == "init.yml" || dbSet[fn] {
			continue
		}
		untrackedOnDisk = append(untrackedOnDisk, fn)
	}
	sort.Strings(missingOnDisk)
	sort.Strings(untrackedOnDisk)

	resp := fiber.Map{
		"problem":           code,
		"disk_files":        diskSet,
		"missing_on_disk":   missingOnDisk,
		"untracked_on_disk": untrackedOnDisk,
	}

	var latestVersion int
	var latestRaw []byte
	if err := h.db.QueryRowContext(c.Context(), `
		SELECT version, manifest_json
		FROM problem_testdata_snapshots
		WHERE problem_id = $1
		ORDER BY version DESC
		LIMIT 1
	`, problem.ID).Scan(&latestVersion, &latestRaw); err == nil {
		var latestManifest map[string]string
		if json.Unmarshal(latestRaw, &latestManifest) == nil {
			diff := DiffTestdataManifests(latestManifest, diskSet)
			resp["latest_version"] = latestVersion
			resp["snapshot_diff"] = diff
			resp["added"] = diff.Added
			resp["removed"] = diff.Removed
			resp["modified"] = diff.Modified
		}
	}

	return c.JSON(resp)
}

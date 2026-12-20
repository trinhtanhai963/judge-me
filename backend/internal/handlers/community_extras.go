package handlers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"

	"vnoj-refresh/internal/cache"
	"vnoj-refresh/internal/handlers/middleware"
	"vnoj-refresh/pkg/media"
)

var (
	shortSlugRe      = regexp.MustCompile(`^[a-zA-Z0-9_-]{2,64}$`)
	safeUploadNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)
)

const (
	imageUploadRateLimit  int64 = 20
	imageUploadRateWindow       = time.Hour
	maxConcurrentHitIncr        = 64
)

// CommunityExtrasHandler serves Wave 5 community & utility endpoints:
// comment revisions, deduplicated markdown image uploads, contributors leaderboard,
// licenses, flat pages, and Redis-cached URL shortener (excluding newsletter & magazine).
type CommunityExtrasHandler struct {
	db        *sql.DB
	cache     cache.Store
	uploadDir string
	hitSem    chan struct{}
}

func NewCommunityExtrasHandler(db *sql.DB, cacheStore cache.Store, uploadDir string) *CommunityExtrasHandler {
	return &CommunityExtrasHandler{
		db:        db,
		cache:     cacheStore,
		uploadDir: uploadDir,
		hitSem:    make(chan struct{}, maxConcurrentHitIncr),
	}
}

// ListCommentRevisions serves GET /api/v1/comments/:id/revisions.
func (h *CommunityExtrasHandler) ListCommentRevisions(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return fiber.NewError(fiber.StatusBadRequest, "invalid comment id")
	}
	var hidden bool
	if err := h.db.QueryRowContext(c.Context(), `
		SELECT COALESCE(hidden, FALSE) FROM comments WHERE id = $1
	`, id).Scan(&hidden); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fiber.NewError(fiber.StatusNotFound, "comment not found")
		}
		return fiber.NewError(fiber.StatusInternalServerError, "failed to load comment")
	}
	if hidden && !middleware.IsStaff(c) {
		return fiber.NewError(fiber.StatusNotFound, "comment not found")
	}
	rows, err := h.db.QueryContext(c.Context(), `
		SELECT r.id, r.body, r.edited_at, COALESCE(u.username, '')
		FROM comment_revisions r
		LEFT JOIN users u ON u.id = r.editor_id
		WHERE r.comment_id = $1
		ORDER BY r.edited_at DESC
	`, id)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to load revisions")
	}
	defer rows.Close()
	revs := make([]fiber.Map, 0)
	for rows.Next() {
		var revID int32
		var body, editor string
		var edited time.Time
		if err := rows.Scan(&revID, &body, &edited, &editor); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to read revision")
		}
		revs = append(revs, fiber.Map{"id": revID, "body": body, "edited_at": edited, "editor": editor})
	}
	if err := rows.Err(); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to iterate revisions")
	}
	return c.JSON(fiber.Map{"comment_id": id, "revisions": revs})
}

// UploadImage converts markdown images to stripped WebP deduplicated by SHA-256 hash (5 MiB limit).
// POST /api/v1/uploads/image
func (h *CommunityExtrasHandler) UploadImage(c *fiber.Ctx) error {
	if h.cache != nil {
		key := fmt.Sprintf("rate:upload:image:%d", middleware.UserID(c))
		if allowed, _, err := h.cache.SlidingWindow(c.Context(), key, imageUploadRateLimit, imageUploadRateWindow); err == nil && !allowed {
			return fiber.NewError(fiber.StatusTooManyRequests, "image upload rate limit exceeded")
		}
	}
	fh, err := c.FormFile("file")
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "missing multipart 'file'")
	}
	if fh.Size > media.DefaultMaxInputBytes {
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, "image exceeds 5 MiB limit")
	}
	f, err := fh.Open()
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to open upload")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, media.DefaultMaxInputBytes+1))
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to read upload")
	}
	if int64(len(data)) > media.DefaultMaxInputBytes {
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, "image exceeds 5 MiB limit")
	}
	webpData, hash, err := media.ConvertToWebP(c.Context(), data, media.Options{
		MaxBytes:  media.DefaultMaxInputBytes,
		MaxWidth:  media.DefaultMaxWidth,
		MaxHeight: media.DefaultMaxHeight,
		Quality:   media.DefaultQuality,
		AllowGIF:  true,
	})
	if err != nil {
		switch {
		case errors.Is(err, media.ErrTooLarge):
			return fiber.NewError(fiber.StatusRequestEntityTooLarge, "image exceeds 5 MiB limit")
		case errors.Is(err, media.ErrUnsupportedFormat):
			return fiber.NewError(fiber.StatusBadRequest, "unsupported image type (PNG/JPEG/WebP/GIF only)")
		default:
			return fiber.NewError(fiber.StatusInternalServerError, "failed to process image")
		}
	}
	filename := hash + ".webp"
	dir := filepath.Join(h.uploadDir, "images")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to create image dir")
	}
	dst := filepath.Join(dir, filename)
	if _, err := os.Stat(dst); os.IsNotExist(err) {
		tmp, err := os.CreateTemp(dir, ".upload-*.webp")
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to save image")
		}
		tmpName := tmp.Name()
		if _, err := tmp.Write(webpData); err != nil {
			tmp.Close()
			_ = os.Remove(tmpName)
			return fiber.NewError(fiber.StatusInternalServerError, "failed to save image")
		}
		if err := tmp.Close(); err != nil {
			_ = os.Remove(tmpName)
			return fiber.NewError(fiber.StatusInternalServerError, "failed to save image")
		}
		if err := os.Rename(tmpName, dst); err != nil {
			_ = os.Remove(tmpName)
			return fiber.NewError(fiber.StatusInternalServerError, "failed to save image")
		}
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"url": "/api/v1/uploads/image/" + filename})
}

// ServeUploaded serves safely named content-addressed files from uploadDir.
func (h *CommunityExtrasHandler) ServeUploaded(subdir string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		raw := c.Params("name")
		if raw == "" || strings.Contains(raw, "..") || strings.ContainsAny(raw, `/\`) || !safeUploadNameRe.MatchString(raw) {
			return fiber.NewError(fiber.StatusBadRequest, "invalid filename")
		}
		path := filepath.Join(h.uploadDir, subdir, raw)
		if _, err := os.Stat(path); err != nil {
			return fiber.NewError(fiber.StatusNotFound, "file not found")
		}
		c.Set("X-Content-Type-Options", "nosniff")
		c.Set("Cache-Control", "public, max-age=31536000, immutable")
		return c.SendFile(path)
	}
}

// Contributors serves GET /api/v1/contributors (cached 1h in Redis).
func (h *CommunityExtrasHandler) Contributors(c *fiber.Ctx) error {
	cacheKey := "contributors-leaderboard"
	if cached, hit := cache.GetJSON[fiber.Map](c.Context(), h.cache, cacheKey); hit {
		return c.JSON(cached)
	}
	rows, err := h.db.QueryContext(c.Context(), `
		WITH ed_contrib AS (
			SELECT sa.user_id, s.problem_id
			FROM solution_authors sa
			JOIN solutions s ON s.id = sa.solution_id
			WHERE s.problem_id IS NOT NULL
			UNION
			SELECT s.updated_by AS user_id, s.problem_id
			FROM solutions s
			WHERE s.updated_by IS NOT NULL AND s.problem_id IS NOT NULL
		)
		SELECT u.username, u.rating,
		       COUNT(DISTINCT pa.problem_id) AS authored,
		       COUNT(DISTINCT pt.problem_id) AS tested,
		       COUNT(DISTINCT ec.problem_id) AS editorials
		FROM users u
		LEFT JOIN problem_authors pa ON pa.user_id = u.id
		LEFT JOIN problem_testers pt ON pt.user_id = u.id
		LEFT JOIN ed_contrib ec ON ec.user_id = u.id
		GROUP BY u.id, u.username, u.rating
		HAVING COUNT(DISTINCT pa.problem_id) + COUNT(DISTINCT pt.problem_id) + COUNT(DISTINCT ec.problem_id) > 0
		ORDER BY (COUNT(DISTINCT pa.problem_id) * 3 + COUNT(DISTINCT ec.problem_id) * 2 + COUNT(DISTINCT pt.problem_id)) DESC, u.username ASC
		LIMIT 100
	`)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to query contributors")
	}
	defer rows.Close()
	list := make([]fiber.Map, 0)
	for rows.Next() {
		var username string
		var rating sql.NullInt32
		var authored, tested, editorials int64
		if rows.Scan(&username, &rating, &authored, &tested, &editorials) == nil {
			item := fiber.Map{
				"username":   username,
				"authored":   authored,
				"tested":     tested,
				"editorials": editorials,
			}
			if rating.Valid {
				item["rating"] = rating.Int32
			}
			list = append(list, item)
		}
	}
	resp := fiber.Map{"contributors": list}
	cache.SetJSON(c.Context(), h.cache, cacheKey, resp, time.Hour)
	return c.JSON(resp)
}

// ListLicenses serves GET /api/v1/licenses.
func (h *CommunityExtrasHandler) ListLicenses(c *fiber.Ctx) error {
	rows, err := h.db.QueryContext(c.Context(), `SELECT key, name, link, display FROM licenses ORDER BY key ASC`)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to list licenses")
	}
	defer rows.Close()
	out := make([]fiber.Map, 0)
	for rows.Next() {
		var k, name, link, display sql.NullString
		if rows.Scan(&k, &name, &link, &display) == nil {
			out = append(out, fiber.Map{"key": k.String, "name": name.String, "link": link.String, "display": display.String})
		}
	}
	return c.JSON(fiber.Map{"licenses": out})
}

// GetLicense serves GET /api/v1/licenses/:key.
func (h *CommunityExtrasHandler) GetLicense(c *fiber.Ctx) error {
	var k, name, link, display, text sql.NullString
	err := h.db.QueryRowContext(c.Context(), `
		SELECT key, name, link, display, text FROM licenses WHERE key = $1
	`, c.Params("key")).Scan(&k, &name, &link, &display, &text)
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "license not found")
	}
	return c.JSON(fiber.Map{"key": k.String, "name": name.String, "link": link.String, "display": display.String, "text": text.String})
}

// GetFlatPage serves GET /api/v1/pages/:slug (cached 30m in Redis).
func (h *CommunityExtrasHandler) GetFlatPage(c *fiber.Ctx) error {
	slug := c.Params("slug")
	cacheKey := "flatpage:" + slug
	if cached, hit := cache.GetJSON[fiber.Map](c.Context(), h.cache, cacheKey); hit {
		return c.JSON(cached)
	}
	var title, content string
	var visible bool
	var updated time.Time
	err := h.db.QueryRowContext(c.Context(), `
		SELECT title, content, is_visible, updated_at FROM flat_pages WHERE slug = $1
	`, slug).Scan(&title, &content, &visible, &updated)
	if err != nil || (!visible && !middleware.IsStaff(c)) {
		return fiber.NewError(fiber.StatusNotFound, "page not found")
	}
	resp := fiber.Map{"slug": slug, "title": title, "content": content, "is_visible": visible, "updated_at": updated}
	if visible {
		cache.SetJSON(c.Context(), h.cache, cacheKey, resp, 30*time.Minute)
	}
	return c.JSON(resp)
}

// UpsertFlatPage serves PUT /api/v1/pages/:slug (staff).
func (h *CommunityExtrasHandler) UpsertFlatPage(c *fiber.Ctx) error {
	slug := strings.TrimSpace(c.Params("slug"))
	var req struct {
		Title     string `json:"title"`
		Content   string `json:"content"`
		IsVisible *bool  `json:"is_visible"`
	}
	if err := c.BodyParser(&req); err != nil || strings.TrimSpace(req.Title) == "" {
		return fiber.NewError(fiber.StatusBadRequest, "title is required")
	}
	vis := true
	if req.IsVisible != nil {
		vis = *req.IsVisible
	}
	if _, err := h.db.ExecContext(c.Context(), `
		INSERT INTO flat_pages (slug, title, content, is_visible, updated_at)
		VALUES ($1, $2, $3, $4, NOW())
		ON CONFLICT (slug) DO UPDATE
		SET title = EXCLUDED.title, content = EXCLUDED.content, is_visible = EXCLUDED.is_visible, updated_at = NOW()
	`, slug, strings.TrimSpace(req.Title), req.Content, vis); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to save page")
	}
	cache.Invalidate(c.Context(), h.cache, "flatpage:"+slug)
	return c.JSON(fiber.Map{"slug": slug, "title": req.Title, "is_visible": vis})
}

// ListShortURLs serves GET /api/v1/shorteners (staff).
func (h *CommunityExtrasHandler) ListShortURLs(c *fiber.Ctx) error {
	rows, err := h.db.QueryContext(c.Context(), `
		SELECT slug, target_url, hits, created_at FROM short_urls ORDER BY created_at DESC LIMIT 200
	`)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to list short urls")
	}
	defer rows.Close()
	out := make([]fiber.Map, 0)
	for rows.Next() {
		var slug, target string
		var hits int64
		var created time.Time
		if rows.Scan(&slug, &target, &hits, &created) == nil {
			out = append(out, fiber.Map{"slug": slug, "target_url": target, "hits": hits, "created_at": created})
		}
	}
	return c.JSON(fiber.Map{"shorteners": out})
}

// CreateShortURL serves POST /api/v1/shorteners (staff). Strictly allows http/https targets.
func (h *CommunityExtrasHandler) CreateShortURL(c *fiber.Ctx) error {
	var req struct {
		Slug      string `json:"slug"`
		TargetURL string `json:"target_url"`
	}
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if !shortSlugRe.MatchString(req.Slug) {
		return fiber.NewError(fiber.StatusBadRequest, "invalid slug")
	}
	u, err := url.Parse(strings.TrimSpace(req.TargetURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fiber.NewError(fiber.StatusBadRequest, "target_url must be a valid http(s) URL")
	}
	if _, err := h.db.ExecContext(c.Context(), `
		INSERT INTO short_urls (slug, target_url, creator_id) VALUES ($1, $2, $3)
	`, req.Slug, u.String(), middleware.UserID(c)); err != nil {
		return fiber.NewError(fiber.StatusConflict, "slug already exists")
	}
	if h.cache != nil {
		_ = h.cache.Set(c.Context(), "shorturl:"+req.Slug, u.String(), 24*time.Hour)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"slug": req.Slug, "target_url": u.String()})
}

// DeleteShortURL serves DELETE /api/v1/shorteners/:slug (staff).
func (h *CommunityExtrasHandler) DeleteShortURL(c *fiber.Ctx) error {
	slug := c.Params("slug")
	_, _ = h.db.ExecContext(c.Context(), `DELETE FROM short_urls WHERE slug = $1`, slug)
	cache.Invalidate(c.Context(), h.cache, "shorturl:"+slug)
	return c.JSON(fiber.Map{"deleted": slug})
}

// RedirectShortURL serves GET /s/:slug (Redis cached redirect).
func (h *CommunityExtrasHandler) RedirectShortURL(c *fiber.Ctx) error {
	slug := c.Params("slug")
	var target string
	if h.cache != nil {
		if s, err := h.cache.Get(c.Context(), "shorturl:"+slug); err == nil && s != "" {
			target = s
		}
	}
	if target == "" {
		if err := h.db.QueryRowContext(c.Context(), `SELECT target_url FROM short_urls WHERE slug = $1`, slug).Scan(&target); err != nil {
			return fiber.NewError(fiber.StatusNotFound, "short url not found")
		}
		if h.cache != nil {
			_ = h.cache.Set(c.Context(), "shorturl:"+slug, target, 24*time.Hour)
		}
	}
	u, err := url.Parse(strings.TrimSpace(target))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fiber.NewError(fiber.StatusNotFound, "short url not found")
	}
	h.recordShortURLHit(slug)
	return c.Redirect(u.String(), fiber.StatusFound)
}

func (h *CommunityExtrasHandler) recordShortURLHit(slug string) {
	if h.hitSem == nil || h.db == nil {
		return
	}
	select {
	case h.hitSem <- struct{}{}:
		go func(sl string) {
			defer func() { <-h.hitSem }()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_, _ = h.db.ExecContext(ctx, `UPDATE short_urls SET hits = hits + 1 WHERE slug = $1`, sl)
		}(slug)
	default:
		// Drop hit increment under saturation so redirects stay fast and bounded.
	}
}

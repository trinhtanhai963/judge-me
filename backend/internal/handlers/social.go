package handlers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"

	"vnoj-refresh/internal/cache"
	"vnoj-refresh/internal/handlers/middleware"
	"vnoj-refresh/internal/repositories"
	"vnoj-refresh/pkg/settings"
)

var nonSlugRe = regexp.MustCompile(`[^a-z0-9]+`)

// SocialHandler serves Blog Posts, Comments, Notifications, and Support Tickets.
type SocialHandler struct {
	db       *sql.DB
	repo     *repositories.Queries
	cache    cache.Store
	settings *settings.Store
}

func NewSocialHandler(db *sql.DB, repo *repositories.Queries, cacheStore cache.Store, settingsStore *settings.Store) *SocialHandler {
	return &SocialHandler{
		db:       db,
		repo:     repo,
		cache:    cacheStore,
		settings: settingsStore,
	}
}

type blogPostDTO struct {
	ID             int32      `json:"id"`
	Title          string     `json:"title"`
	Slug           string     `json:"slug"`
	Summary        string     `json:"summary"`
	Content        string     `json:"content"`
	PublishOn      time.Time  `json:"publish_on"`
	IsVisible      bool       `json:"is_visible"`
	AuthorID       int32      `json:"author_id"`
	AuthorUsername string     `json:"author_username"`
	OrganizationID *int32     `json:"organization_id"`
	Score          int64      `json:"score"`
	UserVote       int        `json:"user_vote,omitempty"`
	CreatedAt      *time.Time `json:"created_at,omitempty"`
	UpdatedAt      *time.Time `json:"updated_at,omitempty"`
}

func makeSlug(title string) string {
	s := strings.ToLower(strings.TrimSpace(title))
	s = nonSlugRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if s == "" {
		return fmt.Sprintf("post-%d", time.Now().Unix())
	}
	if len(s) > 180 {
		s = strings.Trim(s[:180], "-")
	}
	return s
}

// --- Blog Posts ---

// ListPosts lists blog posts with optional org filter and staff draft visibility.
// GET /api/v1/posts
func (h *SocialHandler) ListPosts(c *fiber.Ctx) error {
	page := max(c.QueryInt("page", 1), 1)
	perPage := c.QueryInt("per_page", 20)
	if perPage < 1 || perPage > 50 {
		perPage = 20
	}
	offset := (page - 1) * perPage

	showAll := c.Query("all") == "1" && middleware.IsStaff(c)

	var conds []string
	var args []any
	argIdx := 1

	if !showAll {
		conds = append(conds, "bp.is_visible = TRUE AND bp.publish_on <= NOW()")
	}
	if rawOrg := strings.TrimSpace(c.Query("org_id")); rawOrg != "" {
		orgID, err := strconv.Atoi(rawOrg)
		if err != nil || orgID <= 0 {
			return fiber.NewError(fiber.StatusBadRequest, "invalid org_id")
		}
		conds = append(conds, fmt.Sprintf("bp.organization_id = $%d", argIdx))
		args = append(args, int32(orgID))
		argIdx++
	}

	where := ""
	if len(conds) > 0 {
		where = "WHERE " + strings.Join(conds, " AND ")
	}

	var total int64
	if err := h.db.QueryRowContext(c.Context(),
		"SELECT COUNT(*) FROM blog_posts bp "+where, args...,
	).Scan(&total); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to count posts")
	}

	query := fmt.Sprintf(`
		SELECT bp.id, bp.title, COALESCE(bp.slug, ''), COALESCE(bp.summary, ''), bp.content,
		       bp.publish_on, COALESCE(bp.is_visible, FALSE), bp.author_id, u.username,
		       bp.organization_id, COALESCE(v.score, 0), bp.created_at, bp.updated_at
		FROM blog_posts bp
		JOIN users u ON u.id = bp.author_id
		LEFT JOIN (SELECT post_id, SUM(score) AS score FROM blog_votes GROUP BY post_id) v ON v.post_id = bp.id
		%s
		ORDER BY bp.publish_on DESC, bp.id DESC
		LIMIT $%d OFFSET $%d`, where, argIdx, argIdx+1)
	queryArgs := append(append([]any{}, args...), perPage, offset)

	rows, err := h.db.QueryContext(c.Context(), query, queryArgs...)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to list posts")
	}
	defer rows.Close()

	posts := make([]blogPostDTO, 0)
	for rows.Next() {
		var p blogPostDTO
		if err := rows.Scan(
			&p.ID, &p.Title, &p.Slug, &p.Summary, &p.Content,
			&p.PublishOn, &p.IsVisible, &p.AuthorID, &p.AuthorUsername,
			&p.OrganizationID, &p.Score, &p.CreatedAt, &p.UpdatedAt,
		); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to scan post")
		}
		posts = append(posts, p)
	}
	if err := rows.Err(); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to iterate posts")
	}

	return c.JSON(fiber.Map{
		"posts":    posts,
		"total":    total,
		"page":     page,
		"per_page": perPage,
	})
}

// GetPost returns a single blog post by ID with score and caller's vote.
// GET /api/v1/posts/:id
func (h *SocialHandler) GetPost(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return fiber.NewError(fiber.StatusBadRequest, "invalid post id")
	}

	var p blogPostDTO
	err = h.db.QueryRowContext(c.Context(), `
		SELECT bp.id, bp.title, COALESCE(bp.slug, ''), COALESCE(bp.summary, ''), bp.content,
		       bp.publish_on, COALESCE(bp.is_visible, FALSE), bp.author_id, u.username,
		       bp.organization_id, COALESCE((SELECT SUM(score) FROM blog_votes WHERE post_id = bp.id), 0),
		       bp.created_at, bp.updated_at
		FROM blog_posts bp
		JOIN users u ON u.id = bp.author_id
		WHERE bp.id = $1`, int32(id),
	).Scan(
		&p.ID, &p.Title, &p.Slug, &p.Summary, &p.Content,
		&p.PublishOn, &p.IsVisible, &p.AuthorID, &p.AuthorUsername,
		&p.OrganizationID, &p.Score, &p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fiber.NewError(fiber.StatusNotFound, "post not found")
		}
		return fiber.NewError(fiber.StatusInternalServerError, "failed to load post")
	}

	userID := middleware.UserID(c)
	isStaff := middleware.IsStaff(c)
	published := p.IsVisible && !p.PublishOn.After(time.Now())
	if !published && !isStaff && (userID == 0 || userID != p.AuthorID) {
		return fiber.NewError(fiber.StatusNotFound, "post not found")
	}

	if userID != 0 {
		var vote int
		if err := h.db.QueryRowContext(c.Context(),
			`SELECT score FROM blog_votes WHERE voter_id = $1 AND post_id = $2`,
			userID, p.ID,
		).Scan(&vote); err == nil {
			p.UserVote = vote
		}
	}

	return c.JSON(fiber.Map{"post": p})
}

type writePostRequest struct {
	Title     string  `json:"title"`
	Slug      string  `json:"slug"`
	Summary   string  `json:"summary"`
	Content   string  `json:"content"`
	PublishOn *string `json:"publish_on"`
	IsVisible *bool   `json:"is_visible"`
}

func (h *SocialHandler) insertPost(c *fiber.Ctx, orgID *int32) error {
	var req writePostRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	title := strings.TrimSpace(req.Title)
	content := strings.TrimSpace(req.Content)
	if title == "" || len(title) > 200 {
		return fiber.NewError(fiber.StatusBadRequest, "title must be 1-200 characters")
	}
	if content == "" {
		return fiber.NewError(fiber.StatusBadRequest, "content is required")
	}

	slug := strings.TrimSpace(req.Slug)
	if slug == "" {
		slug = makeSlug(title)
	}
	summary := strings.TrimSpace(req.Summary)

	publishOn := time.Now()
	if req.PublishOn != nil && strings.TrimSpace(*req.PublishOn) != "" {
		parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(*req.PublishOn))
		if err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "publish_on must be RFC3339 timestamp")
		}
		publishOn = parsed
	}
	isVisible := true
	if req.IsVisible != nil {
		isVisible = *req.IsVisible
	}

	var p blogPostDTO
	err := h.db.QueryRowContext(c.Context(), `
		INSERT INTO blog_posts (title, slug, summary, content, publish_on, is_visible, author_id, organization_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING id, title, COALESCE(slug, ''), COALESCE(summary, ''), content, publish_on,
		          COALESCE(is_visible, FALSE), author_id, organization_id, created_at, updated_at`,
		title, slug, summary, content, publishOn, isVisible, middleware.UserID(c), orgID,
	).Scan(
		&p.ID, &p.Title, &p.Slug, &p.Summary, &p.Content, &p.PublishOn,
		&p.IsVisible, &p.AuthorID, &p.OrganizationID, &p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to create post")
	}
	p.AuthorUsername = middleware.Username(c)
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"post": p})
}

// CreatePost creates a global blog post. POST /api/v1/posts (staff)
func (h *SocialHandler) CreatePost(c *fiber.Ctx) error {
	return h.insertPost(c, nil)
}

// CreateOrgPost creates a blog post for an organization. POST /api/v1/organizations/:slug/posts
func (h *SocialHandler) CreateOrgPost(c *fiber.Ctx) error {
	slug := c.Params("slug")
	var orgID int32
	if err := h.db.QueryRowContext(c.Context(), `SELECT id FROM organizations WHERE slug = $1`, slug).Scan(&orgID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fiber.NewError(fiber.StatusNotFound, "organization not found")
		}
		return fiber.NewError(fiber.StatusInternalServerError, "failed to load organization")
	}

	if !middleware.IsStaff(c) {
		var exists bool
		if err := h.db.QueryRowContext(c.Context(),
			`SELECT EXISTS(SELECT 1 FROM organization_admins WHERE organization_id = $1 AND user_id = $2)`,
			orgID, middleware.UserID(c),
		).Scan(&exists); err != nil || !exists {
			return fiber.NewError(fiber.StatusForbidden, "organization admin required")
		}
	}

	return h.insertPost(c, &orgID)
}

// UpdatePost updates an existing blog post. PUT /api/v1/posts/:id
func (h *SocialHandler) UpdatePost(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return fiber.NewError(fiber.StatusBadRequest, "invalid post id")
	}

	var authorID int32
	var curPublishOn time.Time
	var curVisible bool
	var curSlug string
	err = h.db.QueryRowContext(c.Context(),
		`SELECT author_id, publish_on, COALESCE(is_visible, FALSE), COALESCE(slug, '')
		 FROM blog_posts WHERE id = $1`, int32(id),
	).Scan(&authorID, &curPublishOn, &curVisible, &curSlug)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fiber.NewError(fiber.StatusNotFound, "post not found")
		}
		return fiber.NewError(fiber.StatusInternalServerError, "failed to load post")
	}

	if !middleware.IsStaff(c) && middleware.UserID(c) != authorID {
		return fiber.NewError(fiber.StatusForbidden, "not allowed to edit this post")
	}

	var req writePostRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	title := strings.TrimSpace(req.Title)
	content := strings.TrimSpace(req.Content)
	if title == "" || len(title) > 200 {
		return fiber.NewError(fiber.StatusBadRequest, "title must be 1-200 characters")
	}
	if content == "" {
		return fiber.NewError(fiber.StatusBadRequest, "content is required")
	}

	slug := strings.TrimSpace(req.Slug)
	if slug == "" {
		slug = defaultString(curSlug, makeSlug(title))
	}
	summary := strings.TrimSpace(req.Summary)

	publishOn := curPublishOn
	if req.PublishOn != nil && strings.TrimSpace(*req.PublishOn) != "" {
		parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(*req.PublishOn))
		if err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "publish_on must be RFC3339 timestamp")
		}
		publishOn = parsed
	}
	isVisible := curVisible
	if req.IsVisible != nil {
		isVisible = *req.IsVisible
	}

	var p blogPostDTO
	err = h.db.QueryRowContext(c.Context(), `
		UPDATE blog_posts
		SET title = $2, slug = $3, summary = $4, content = $5, publish_on = $6, is_visible = $7, updated_at = NOW()
		WHERE id = $1
		RETURNING id, title, COALESCE(slug, ''), COALESCE(summary, ''), content, publish_on,
		          COALESCE(is_visible, FALSE), author_id, organization_id, created_at, updated_at`,
		int32(id), title, slug, summary, content, publishOn, isVisible,
	).Scan(
		&p.ID, &p.Title, &p.Slug, &p.Summary, &p.Content, &p.PublishOn,
		&p.IsVisible, &p.AuthorID, &p.OrganizationID, &p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to update post")
	}
	return c.JSON(fiber.Map{"post": p})
}

// DeletePost removes a blog post. DELETE /api/v1/posts/:id
func (h *SocialHandler) DeletePost(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return fiber.NewError(fiber.StatusBadRequest, "invalid post id")
	}

	var authorID int32
	if err := h.db.QueryRowContext(c.Context(), `SELECT author_id FROM blog_posts WHERE id = $1`, int32(id)).Scan(&authorID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fiber.NewError(fiber.StatusNotFound, "post not found")
		}
		return fiber.NewError(fiber.StatusInternalServerError, "failed to load post")
	}
	if !middleware.IsStaff(c) && middleware.UserID(c) != authorID {
		return fiber.NewError(fiber.StatusForbidden, "not allowed to delete this post")
	}

	if _, err := h.db.ExecContext(c.Context(), `DELETE FROM blog_posts WHERE id = $1`, int32(id)); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to delete post")
	}
	return c.JSON(fiber.Map{"message": "post deleted"})
}

// VotePost sets or clears caller's upvote/downvote on a post. POST /api/v1/posts/:id/vote
func (h *SocialHandler) VotePost(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return fiber.NewError(fiber.StatusBadRequest, "invalid post id")
	}

	var req struct {
		Score int `json:"score"`
	}
	if err := c.BodyParser(&req); err != nil || (req.Score != -1 && req.Score != 0 && req.Score != 1) {
		return fiber.NewError(fiber.StatusBadRequest, "score must be -1, 0, or 1")
	}

	var exists bool
	if err := h.db.QueryRowContext(c.Context(), `SELECT EXISTS(SELECT 1 FROM blog_posts WHERE id = $1)`, int32(id)).Scan(&exists); err != nil || !exists {
		return fiber.NewError(fiber.StatusNotFound, "post not found")
	}

	userID := middleware.UserID(c)
	if req.Score == 0 {
		_, err = h.db.ExecContext(c.Context(), `DELETE FROM blog_votes WHERE voter_id = $1 AND post_id = $2`, userID, int32(id))
	} else {
		_, err = h.db.ExecContext(c.Context(), `
			INSERT INTO blog_votes (voter_id, post_id, score) VALUES ($1, $2, $3)
			ON CONFLICT (voter_id, post_id) DO UPDATE SET score = EXCLUDED.score`,
			userID, int32(id), req.Score,
		)
	}
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to record vote")
	}

	var total int64
	_ = h.db.QueryRowContext(c.Context(), `SELECT COALESCE(SUM(score), 0) FROM blog_votes WHERE post_id = $1`, int32(id)).Scan(&total)
	return c.JSON(fiber.Map{"score": total, "user_vote": req.Score})
}

// --- Comments ---

type commentDTO struct {
	ID                int32     `json:"id"`
	AuthorID          int32     `json:"author_id"`
	AuthorUsername    string    `json:"author_username"`
	AuthorDisplayName *string   `json:"author_display_name"`
	Time              time.Time `json:"time"`
	Page              string    `json:"page"`
	Score             int32     `json:"score"`
	Body              string    `json:"body"`
	ParentID          *int32    `json:"parent_id"`
	UserVote          int       `json:"user_vote,omitempty"`
}

// ListComments returns non-hidden comments for ?page=... along with lock status.
// GET /api/v1/comments
func (h *SocialHandler) ListComments(c *fiber.Ctx) error {
	page := strings.TrimSpace(c.Query("page"))
	if page == "" || len(page) > 30 {
		return fiber.NewError(fiber.StatusBadRequest, "page must be 1-30 characters")
	}

	var locked bool
	_ = h.db.QueryRowContext(c.Context(), `SELECT EXISTS(SELECT 1 FROM comment_locks WHERE page = $1)`, page).Scan(&locked)

	userID := middleware.UserID(c)
	rows, err := h.db.QueryContext(c.Context(), `
		SELECT c.id, c.author_id, u.username, u.display_name, c.time, c.page,
		       COALESCE(c.score, 0), c.body, c.parent_id,
		       COALESCE(cv.score, 0)
		FROM comments c
		JOIN users u ON u.id = c.author_id
		LEFT JOIN comment_votes cv ON cv.comment_id = c.id AND cv.voter_id = $2
		WHERE c.page = $1 AND COALESCE(c.hidden, FALSE) = FALSE
		ORDER BY c.time ASC, c.id ASC`, page, userID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to list comments")
	}
	defer rows.Close()

	comments := make([]commentDTO, 0)
	for rows.Next() {
		var cm commentDTO
		if err := rows.Scan(
			&cm.ID, &cm.AuthorID, &cm.AuthorUsername, &cm.AuthorDisplayName,
			&cm.Time, &cm.Page, &cm.Score, &cm.Body, &cm.ParentID, &cm.UserVote,
		); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to scan comment")
		}
		comments = append(comments, cm)
	}
	if err := rows.Err(); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to iterate comments")
	}

	return c.JSON(fiber.Map{"comments": comments, "locked": locked})
}

// CreateComment posts a comment or reply and notifies parent comment author.
// POST /api/v1/comments
func (h *SocialHandler) CreateComment(c *fiber.Ctx) error {
	var req struct {
		Page     string `json:"page"`
		Body     string `json:"body"`
		ParentID *int32 `json:"parent_id"`
	}
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	page := strings.TrimSpace(req.Page)
	body := strings.TrimSpace(req.Body)
	if page == "" || len(page) > 30 {
		return fiber.NewError(fiber.StatusBadRequest, "page must be 1-30 characters")
	}
	if body == "" || len(body) > 8000 {
		return fiber.NewError(fiber.StatusBadRequest, "body must be 1-8000 characters")
	}

	if !middleware.IsStaff(c) {
		var locked bool
		_ = h.db.QueryRowContext(c.Context(), `SELECT EXISTS(SELECT 1 FROM comment_locks WHERE page = $1)`, page).Scan(&locked)
		if locked {
			return fiber.NewError(fiber.StatusForbidden, "comments are locked on this page")
		}
	}

	userID := middleware.UserID(c)
	var parentAuthorID int32
	if req.ParentID != nil {
		var parentPage string
		err := h.db.QueryRowContext(c.Context(),
			`SELECT author_id, page FROM comments WHERE id = $1 AND COALESCE(hidden, FALSE) = FALSE`,
			*req.ParentID,
		).Scan(&parentAuthorID, &parentPage)
		if err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "parent comment not found")
		}
		if parentPage != page {
			return fiber.NewError(fiber.StatusBadRequest, "parent comment belongs to another page")
		}
	}

	var cm commentDTO
	err := h.db.QueryRowContext(c.Context(), `
		INSERT INTO comments (author_id, page, body, parent_id)
		VALUES ($1, $2, $3, $4)
		RETURNING id, author_id, time, page, COALESCE(score, 0), body, parent_id`,
		userID, page, body, req.ParentID,
	).Scan(&cm.ID, &cm.AuthorID, &cm.Time, &cm.Page, &cm.Score, &cm.Body, &cm.ParentID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to create comment")
	}
	cm.AuthorUsername = middleware.Username(c)

	if req.ParentID != nil && parentAuthorID != 0 && parentAuthorID != userID {
		link := commentPageLink(page)
		snippet := body
		if len(snippet) > 120 {
			snippet = snippet[:120] + "..."
		}
		h.notifyUser(c.Context(), parentAuthorID, &userID, "comment", link,
			fmt.Sprintf("%s đã trả lời bình luận của bạn: %s", middleware.Username(c), snippet))
	}

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"comment": cm})
}

func commentPageLink(page string) string {
	switch {
	case strings.HasPrefix(page, "p:"):
		return "/problems/" + strings.TrimPrefix(page, "p:")
	case strings.HasPrefix(page, "b:"):
		return "/post/" + strings.TrimPrefix(page, "b:")
	case strings.HasPrefix(page, "c:"):
		return "/contests/" + strings.TrimPrefix(page, "c:")
	default:
		return "/"
	}
}

// UpdateComment edits a comment's body (author or staff). PUT /api/v1/comments/:id
func (h *SocialHandler) UpdateComment(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return fiber.NewError(fiber.StatusBadRequest, "invalid comment id")
	}

	var req struct {
		Body string `json:"body"`
	}
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	body := strings.TrimSpace(req.Body)
	if body == "" || len(body) > 8000 {
		return fiber.NewError(fiber.StatusBadRequest, "body must be 1-8000 characters")
	}

	tx, err := h.db.BeginTx(c.Context(), nil)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to start transaction")
	}
	defer tx.Rollback()

	var authorID int32
	var oldBody string
	if err := tx.QueryRowContext(c.Context(),
		`SELECT author_id, body FROM comments WHERE id = $1 FOR UPDATE`, int32(id),
	).Scan(&authorID, &oldBody); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fiber.NewError(fiber.StatusNotFound, "comment not found")
		}
		return fiber.NewError(fiber.StatusInternalServerError, "failed to load comment")
	}
	if !middleware.IsStaff(c) && middleware.UserID(c) != authorID {
		return fiber.NewError(fiber.StatusForbidden, "not allowed to edit this comment")
	}

	if oldBody != body {
		if _, err := tx.ExecContext(c.Context(), `
			INSERT INTO comment_revisions (comment_id, editor_id, body)
			VALUES ($1, $2, $3)
		`, int32(id), middleware.UserID(c), oldBody); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to record comment revision")
		}
	}
	if _, err := tx.ExecContext(c.Context(), `UPDATE comments SET body = $2 WHERE id = $1`, int32(id), body); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to update comment")
	}
	if err := tx.Commit(); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to commit comment update")
	}
	return c.JSON(fiber.Map{"message": "comment updated", "body": body})
}

// DeleteComment hides a comment (author or staff). DELETE /api/v1/comments/:id
func (h *SocialHandler) DeleteComment(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return fiber.NewError(fiber.StatusBadRequest, "invalid comment id")
	}
	var authorID int32
	if err := h.db.QueryRowContext(c.Context(), `SELECT author_id FROM comments WHERE id = $1`, int32(id)).Scan(&authorID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fiber.NewError(fiber.StatusNotFound, "comment not found")
		}
		return fiber.NewError(fiber.StatusInternalServerError, "failed to load comment")
	}
	if !middleware.IsStaff(c) && middleware.UserID(c) != authorID {
		return fiber.NewError(fiber.StatusForbidden, "not allowed to delete this comment")
	}

	if _, err := h.db.ExecContext(c.Context(), `UPDATE comments SET hidden = TRUE WHERE id = $1`, int32(id)); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to hide comment")
	}
	return c.JSON(fiber.Map{"message": "comment deleted"})
}

// VoteComment up/downvotes a comment. POST /api/v1/comments/:id/vote
func (h *SocialHandler) VoteComment(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return fiber.NewError(fiber.StatusBadRequest, "invalid comment id")
	}
	var req struct {
		Score int `json:"score"`
	}
	if err := c.BodyParser(&req); err != nil || (req.Score != -1 && req.Score != 0 && req.Score != 1) {
		return fiber.NewError(fiber.StatusBadRequest, "score must be -1, 0, or 1")
	}

	var exists bool
	if err := h.db.QueryRowContext(c.Context(), `SELECT EXISTS(SELECT 1 FROM comments WHERE id = $1 AND COALESCE(hidden, FALSE) = FALSE)`, int32(id)).Scan(&exists); err != nil || !exists {
		return fiber.NewError(fiber.StatusNotFound, "comment not found")
	}

	userID := middleware.UserID(c)
	if req.Score == 0 {
		_, err = h.db.ExecContext(c.Context(), `DELETE FROM comment_votes WHERE voter_id = $1 AND comment_id = $2`, userID, int32(id))
	} else {
		_, err = h.db.ExecContext(c.Context(), `
			INSERT INTO comment_votes (voter_id, comment_id, score) VALUES ($1, $2, $3)
			ON CONFLICT (voter_id, comment_id) DO UPDATE SET score = EXCLUDED.score`,
			userID, int32(id), req.Score,
		)
	}
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to record vote")
	}

	var score int32
	if err := h.db.QueryRowContext(c.Context(), `
		UPDATE comments
		SET score = (SELECT COALESCE(SUM(score), 0) FROM comment_votes WHERE comment_id = $1)
		WHERE id = $1
		RETURNING score`, int32(id),
	).Scan(&score); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to update comment score")
	}

	return c.JSON(fiber.Map{"score": score, "user_vote": req.Score})
}

// --- Notifications ---

type notificationDTO struct {
	ID             int32     `json:"id"`
	Category       string    `json:"category"`
	HTMLLink       string    `json:"html_link"`
	Body           string    `json:"body"`
	Time           time.Time `json:"time"`
	Read           bool      `json:"read"`
	AuthorUsername *string   `json:"author_username"`
}

func notifUnreadCacheKey(userID int32) string {
	return fmt.Sprintf("notif:unread:%d", userID)
}

func (h *SocialHandler) notifyUser(ctx context.Context, ownerID int32, authorID *int32, category, htmlLink, body string) {
	if ownerID <= 0 {
		return
	}
	_, _ = h.db.ExecContext(ctx,
		`INSERT INTO notifications (owner_id, author_id, category, html_link, body) VALUES ($1, $2, $3, $4, $5)`,
		ownerID, authorID, category, htmlLink, body,
	)
	if h.cache != nil {
		_ = h.cache.Del(ctx, notifUnreadCacheKey(ownerID))
	}
}

// ListNotifications returns latest notifications and unread count for the caller.
// GET /api/v1/notifications
func (h *SocialHandler) ListNotifications(c *fiber.Ctx) error {
	userID := middleware.UserID(c)

	var unreadCount int64
	gotCached := false
	if h.cache != nil {
		if raw, err := h.cache.Get(c.Context(), notifUnreadCacheKey(userID)); err == nil {
			if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
				unreadCount = n
				gotCached = true
			}
		}
	}
	if !gotCached {
		_ = h.db.QueryRowContext(c.Context(),
			`SELECT COUNT(*) FROM notifications WHERE owner_id = $1 AND COALESCE(read, FALSE) = FALSE`,
			userID,
		).Scan(&unreadCount)
		if h.cache != nil {
			_ = h.cache.Set(c.Context(), notifUnreadCacheKey(userID), strconv.FormatInt(unreadCount, 10), 60*time.Second)
		}
	}

	rows, err := h.db.QueryContext(c.Context(), `
		SELECT n.id, n.category, COALESCE(n.html_link, ''), COALESCE(n.body, ''), n.time, COALESCE(n.read, FALSE), u.username
		FROM notifications n
		LEFT JOIN users u ON u.id = n.author_id
		WHERE n.owner_id = $1
		ORDER BY n.time DESC, n.id DESC
		LIMIT 30`, userID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to load notifications")
	}
	defer rows.Close()

	items := make([]notificationDTO, 0)
	for rows.Next() {
		var item notificationDTO
		if err := rows.Scan(
			&item.ID, &item.Category, &item.HTMLLink, &item.Body,
			&item.Time, &item.Read, &item.AuthorUsername,
		); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to scan notification")
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to iterate notifications")
	}

	return c.JSON(fiber.Map{"notifications": items, "unread_count": unreadCount})
}

// MarkNotificationsRead marks one or all unread notifications as read.
// POST /api/v1/notifications/read and /api/v1/notifications/mark-read
func (h *SocialHandler) MarkNotificationsRead(c *fiber.Ctx) error {
	var req struct {
		ID *int32 `json:"id"`
	}
	_ = c.BodyParser(&req)

	userID := middleware.UserID(c)
	var err error
	if req.ID != nil && *req.ID > 0 {
		_, err = h.db.ExecContext(c.Context(),
			`UPDATE notifications SET read = TRUE WHERE owner_id = $1 AND id = $2`,
			userID, *req.ID,
		)
	} else {
		_, err = h.db.ExecContext(c.Context(),
			`UPDATE notifications SET read = TRUE WHERE owner_id = $1 AND COALESCE(read, FALSE) = FALSE`,
			userID,
		)
	}
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to mark notifications read")
	}

	if h.cache != nil {
		_ = h.cache.Del(c.Context(), notifUnreadCacheKey(userID))
	}
	return c.JSON(fiber.Map{"message": "marked as read"})
}

// --- Tickets ---

type ticketDTO struct {
	ID           int32     `json:"id"`
	Title        string    `json:"title"`
	UserID       int32     `json:"user_id"`
	UserUsername string    `json:"user_username"`
	Time         time.Time `json:"time"`
	ContentType  *string   `json:"content_type"`
	ObjectID     *int32    `json:"object_id"`
	IsOpen       bool      `json:"is_open"`
	LinkedItem   *string   `json:"linked_item"`
}

type ticketMessageDTO struct {
	ID           int32     `json:"id"`
	TicketID     int32     `json:"ticket_id"`
	UserID       int32     `json:"user_id"`
	UserUsername string    `json:"user_username"`
	Body         string    `json:"body"`
	Time         time.Time `json:"time"`
}

// ListTickets lists support tickets (all for staff, own for regular users).
// GET /api/v1/tickets
func (h *SocialHandler) ListTickets(c *fiber.Ctx) error {
	status := c.Query("status", "all")
	var conds []string
	var args []any
	argIdx := 1

	if !middleware.IsStaff(c) {
		conds = append(conds, fmt.Sprintf("t.user_id = $%d", argIdx))
		args = append(args, middleware.UserID(c))
		argIdx++
	}
	switch status {
	case "open":
		conds = append(conds, "COALESCE(t.is_open, TRUE) = TRUE")
	case "closed":
		conds = append(conds, "COALESCE(t.is_open, TRUE) = FALSE")
	}

	where := ""
	if len(conds) > 0 {
		where = "WHERE " + strings.Join(conds, " AND ")
	}

	query := fmt.Sprintf(`
		SELECT t.id, t.title, t.user_id, u.username, t.time, t.content_type, t.object_id,
		       COALESCE(t.is_open, TRUE), t.linked_item
		FROM tickets t
		JOIN users u ON u.id = t.user_id
		%s
		ORDER BY COALESCE(t.is_open, TRUE) DESC, t.time DESC, t.id DESC
		LIMIT 100`, where)

	rows, err := h.db.QueryContext(c.Context(), query, args...)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to list tickets")
	}
	defer rows.Close()

	tickets := make([]ticketDTO, 0)
	for rows.Next() {
		var tk ticketDTO
		if err := rows.Scan(
			&tk.ID, &tk.Title, &tk.UserID, &tk.UserUsername, &tk.Time,
			&tk.ContentType, &tk.ObjectID, &tk.IsOpen, &tk.LinkedItem,
		); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to scan ticket")
		}
		tickets = append(tickets, tk)
	}
	if err := rows.Err(); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to iterate tickets")
	}

	return c.JSON(fiber.Map{"tickets": tickets})
}

// CreateTicket opens a new support ticket and records an optional initial message.
// POST /api/v1/tickets
func (h *SocialHandler) CreateTicket(c *fiber.Ctx) error {
	var req struct {
		Title       string  `json:"title"`
		Body        string  `json:"body"`
		ContentType *string `json:"content_type"`
		ObjectID    *int32  `json:"object_id"`
		LinkedItem  *string `json:"linked_item"`
	}
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	title := strings.TrimSpace(req.Title)
	if title == "" || len(title) > 200 {
		return fiber.NewError(fiber.StatusBadRequest, "title must be 1-200 characters")
	}

	userID := middleware.UserID(c)
	var tk ticketDTO
	err := h.db.QueryRowContext(c.Context(), `
		INSERT INTO tickets (title, user_id, content_type, object_id, linked_item)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, title, user_id, time, content_type, object_id, COALESCE(is_open, TRUE), linked_item`,
		title, userID, req.ContentType, req.ObjectID, req.LinkedItem,
	).Scan(&tk.ID, &tk.Title, &tk.UserID, &tk.Time, &tk.ContentType, &tk.ObjectID, &tk.IsOpen, &tk.LinkedItem)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to create ticket")
	}
	tk.UserUsername = middleware.Username(c)

	if body := strings.TrimSpace(req.Body); body != "" {
		_, _ = h.db.ExecContext(c.Context(),
			`INSERT INTO ticket_messages (ticket_id, user_id, body) VALUES ($1, $2, $3)`,
			tk.ID, userID, body,
		)
	}

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"ticket": tk})
}

func (h *SocialHandler) loadAuthorizedTicket(c *fiber.Ctx) (ticketDTO, error) {
	var tk ticketDTO
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return tk, fiber.NewError(fiber.StatusBadRequest, "invalid ticket id")
	}
	err = h.db.QueryRowContext(c.Context(), `
		SELECT t.id, t.title, t.user_id, u.username, t.time, t.content_type, t.object_id,
		       COALESCE(t.is_open, TRUE), t.linked_item
		FROM tickets t
		JOIN users u ON u.id = t.user_id
		WHERE t.id = $1`, int32(id),
	).Scan(
		&tk.ID, &tk.Title, &tk.UserID, &tk.UserUsername, &tk.Time,
		&tk.ContentType, &tk.ObjectID, &tk.IsOpen, &tk.LinkedItem,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return tk, fiber.NewError(fiber.StatusNotFound, "ticket not found")
		}
		return tk, fiber.NewError(fiber.StatusInternalServerError, "failed to load ticket")
	}
	if !middleware.IsStaff(c) && middleware.UserID(c) != tk.UserID {
		return tk, fiber.NewError(fiber.StatusForbidden, "not allowed to access this ticket")
	}
	return tk, nil
}

// GetTicket returns a ticket and its message thread. GET /api/v1/tickets/:id
func (h *SocialHandler) GetTicket(c *fiber.Ctx) error {
	tk, err := h.loadAuthorizedTicket(c)
	if err != nil {
		return err
	}

	rows, err := h.db.QueryContext(c.Context(), `
		SELECT tm.id, tm.ticket_id, tm.user_id, u.username, tm.body, tm.time
		FROM ticket_messages tm
		JOIN users u ON u.id = tm.user_id
		WHERE tm.ticket_id = $1
		ORDER BY tm.time ASC, tm.id ASC`, tk.ID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to load ticket messages")
	}
	defer rows.Close()

	msgs := make([]ticketMessageDTO, 0)
	for rows.Next() {
		var m ticketMessageDTO
		if err := rows.Scan(&m.ID, &m.TicketID, &m.UserID, &m.UserUsername, &m.Body, &m.Time); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to scan ticket message")
		}
		msgs = append(msgs, m)
	}
	if err := rows.Err(); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to iterate ticket messages")
	}

	return c.JSON(fiber.Map{"ticket": tk, "messages": msgs})
}

// CreateTicketMessage appends a reply to a ticket. POST /api/v1/tickets/:id/messages
func (h *SocialHandler) CreateTicketMessage(c *fiber.Ctx) error {
	tk, err := h.loadAuthorizedTicket(c)
	if err != nil {
		return err
	}
	if !tk.IsOpen {
		return fiber.NewError(fiber.StatusBadRequest, "ticket is closed")
	}

	var req struct {
		Body string `json:"body"`
	}
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	body := strings.TrimSpace(req.Body)
	if body == "" || len(body) > 10000 {
		return fiber.NewError(fiber.StatusBadRequest, "body must be 1-10000 characters")
	}

	userID := middleware.UserID(c)
	var m ticketMessageDTO
	err = h.db.QueryRowContext(c.Context(), `
		INSERT INTO ticket_messages (ticket_id, user_id, body)
		VALUES ($1, $2, $3)
		RETURNING id, ticket_id, user_id, body, time`,
		tk.ID, userID, body,
	).Scan(&m.ID, &m.TicketID, &m.UserID, &m.Body, &m.Time)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to create ticket message")
	}
	m.UserUsername = middleware.Username(c)

	if userID != tk.UserID {
		h.notifyUser(c.Context(), tk.UserID, &userID, "ticket", fmt.Sprintf("/tickets/%d", tk.ID),
			fmt.Sprintf("%s đã phản hồi phiếu hỗ trợ \"%s\"", middleware.Username(c), tk.Title))
	}

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"message": m})
}

// CloseTicket closes a ticket. POST /api/v1/tickets/:id/close
func (h *SocialHandler) CloseTicket(c *fiber.Ctx) error {
	return h.setTicketOpen(c, false)
}

// OpenTicket reopens a ticket. POST /api/v1/tickets/:id/open
func (h *SocialHandler) OpenTicket(c *fiber.Ctx) error {
	return h.setTicketOpen(c, true)
}

func (h *SocialHandler) setTicketOpen(c *fiber.Ctx, open bool) error {
	tk, err := h.loadAuthorizedTicket(c)
	if err != nil {
		return err
	}
	if _, err := h.db.ExecContext(c.Context(), `UPDATE tickets SET is_open = $2 WHERE id = $1`, tk.ID, open); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to update ticket status")
	}
	return c.JSON(fiber.Map{"is_open": open})
}

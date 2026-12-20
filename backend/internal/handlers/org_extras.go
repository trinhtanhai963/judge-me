package handlers

import (
	"database/sql"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/lib/pq"

	"vnoj-refresh/internal/cache"
	"vnoj-refresh/internal/handlers/middleware"
	"vnoj-refresh/pkg/quota"
	"vnoj-refresh/pkg/storage"
)

// OrgExtrasHandler serves Wave 5 organization storage quota, usage, and bulk delete.
type OrgExtrasHandler struct {
	db    *sql.DB
	cache cache.Store
	store storage.Storage
}

func NewOrgExtrasHandler(db *sql.DB, cacheStore cache.Store) *OrgExtrasHandler {
	return &OrgExtrasHandler{db: db, cache: cacheStore}
}

// SetStorage configures the backing problem storage used by ReconcileUsage.
func (h *OrgExtrasHandler) SetStorage(store storage.Storage) {
	h.store = store
}

// Usage serves GET /api/v1/organizations/:slug/usage using atomic DB counters (O(1)).
func (h *OrgExtrasHandler) Usage(c *fiber.Ctx) error {
	slug := c.Params("slug")
	var id int32
	var quota, used int64
	err := h.db.QueryRowContext(c.Context(), `
		SELECT id, COALESCE(storage_quota_bytes, 536870912), COALESCE(storage_used_bytes, 0)
		FROM organizations WHERE slug = $1
	`, slug).Scan(&id, &quota, &used)
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "organization not found")
	}
	remaining := quota - used
	if remaining < 0 {
		remaining = 0
	}
	return c.JSON(fiber.Map{
		"slug":        slug,
		"quota_bytes": quota,
		"used_bytes":  used,
		"remaining":   remaining,
	})
}

// UpdateQuota serves PUT /api/v1/organizations/:slug/quota (staff).
func (h *OrgExtrasHandler) UpdateQuota(c *fiber.Ctx) error {
	var req struct {
		QuotaBytes int64 `json:"quota_bytes"`
	}
	if err := c.BodyParser(&req); err != nil || req.QuotaBytes < 0 {
		return fiber.NewError(fiber.StatusBadRequest, "quota_bytes must be >= 0")
	}
	res, err := h.db.ExecContext(c.Context(), `
		UPDATE organizations SET storage_quota_bytes = $1 WHERE slug = $2
	`, req.QuotaBytes, c.Params("slug"))
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to update quota")
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fiber.NewError(fiber.StatusNotFound, "organization not found")
	}
	return c.JSON(fiber.Map{"slug": c.Params("slug"), "quota_bytes": req.QuotaBytes})
}

// BulkDeleteProblems soft-deletes selected problems owned by an organization in one tx.
// POST /api/v1/organizations/:slug/problems/bulk-delete
func (h *OrgExtrasHandler) BulkDeleteProblems(c *fiber.Ctx) error {
	slug := c.Params("slug")
	var orgID int32
	if err := h.db.QueryRowContext(c.Context(), `SELECT id FROM organizations WHERE slug = $1`, slug).Scan(&orgID); err != nil {
		return fiber.NewError(fiber.StatusNotFound, "organization not found")
	}
	if !middleware.IsStaff(c) {
		var isAdmin bool
		_ = h.db.QueryRowContext(c.Context(), `
			SELECT EXISTS(SELECT 1 FROM organization_admins WHERE organization_id = $1 AND user_id = $2)
		`, orgID, middleware.UserID(c)).Scan(&isAdmin)
		if !isAdmin {
			return fiber.NewError(fiber.StatusForbidden, "organization admin required")
		}
	}

	var req struct {
		Codes []string `json:"codes"`
	}
	if err := c.BodyParser(&req); err != nil || len(req.Codes) == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "codes array is required")
	}
	cleaned := make([]string, 0, len(req.Codes))
	for _, code := range req.Codes {
		if t := strings.TrimSpace(code); t != "" {
			cleaned = append(cleaned, t)
		}
	}
	if len(cleaned) == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "no valid problem codes provided")
	}

	tx, err := h.db.BeginTx(c.Context(), nil)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to start transaction")
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(c.Context(), `
		UPDATE problems SET deleted_at = NOW(), updated_at = NOW()
		WHERE organization_id = $1 AND code = ANY($2) AND deleted_at IS NULL
	`, orgID, pq.Array(cleaned))
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "bulk delete failed")
	}
	n, _ := res.RowsAffected()
	if err := tx.Commit(); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to commit bulk delete")
	}
	cache.InvalidatePrefix(c.Context(), h.cache, "problem:")
	cache.InvalidatePrefix(c.Context(), h.cache, "tag:")
	cache.InvalidatePrefix(c.Context(), h.cache, "tags:")
	cache.InvalidatePrefix(c.Context(), h.cache, "random-problems:")
	return c.JSON(fiber.Map{"slug": slug, "deleted": n})
}

// ReconcileUsage recomputes actual disk usage for an organization from storage.
// POST /api/v1/organizations/:slug/usage/reconcile (staff or organization admin).
func (h *OrgExtrasHandler) ReconcileUsage(c *fiber.Ctx) error {
	if h.store == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "storage is not configured")
	}
	slug := c.Params("slug")
	var orgID int32
	var quotaBytes int64
	if err := h.db.QueryRowContext(c.Context(), `
		SELECT id, COALESCE(storage_quota_bytes, $2) FROM organizations WHERE slug = $1
	`, slug, quota.DefaultQuotaBytes).Scan(&orgID, &quotaBytes); err != nil {
		return fiber.NewError(fiber.StatusNotFound, "organization not found")
	}
	if !middleware.IsStaff(c) {
		var isAdmin bool
		_ = h.db.QueryRowContext(c.Context(), `
			SELECT EXISTS(SELECT 1 FROM organization_admins WHERE organization_id = $1 AND user_id = $2)
		`, orgID, middleware.UserID(c)).Scan(&isAdmin)
		if !isAdmin {
			return fiber.NewError(fiber.StatusForbidden, "organization admin required")
		}
	}
	used, err := quota.ReconcileOrg(c.Context(), h.db, h.store, orgID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to reconcile organization usage")
	}
	remaining := quotaBytes - used
	if remaining < 0 {
		remaining = 0
	}
	return c.JSON(fiber.Map{
		"slug":        slug,
		"quota_bytes": quotaBytes,
		"used_bytes":  used,
		"remaining":   remaining,
	})
}

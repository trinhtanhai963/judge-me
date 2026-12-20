package handlers

import (
	"errors"
	"net/mail"
	"strings"

	"github.com/gofiber/fiber/v2"

	"vnoj-refresh/internal/repositories"
	"vnoj-refresh/pkg/mailer"
	"vnoj-refresh/pkg/settings"
)

// SettingsHandler serves public site metadata and staff-only runtime settings.
type SettingsHandler struct {
	repo   *repositories.Queries
	store  *settings.Store
	mailer *mailer.Mailer
}

func NewSettingsHandler(repo *repositories.Queries, store *settings.Store, m *mailer.Mailer) *SettingsHandler {
	return &SettingsHandler{repo: repo, store: store, mailer: m}
}

// Public returns non-sensitive site metadata and judge limits.
// GET /api/v1/site-config
func (h *SettingsHandler) Public(c *fiber.Ctx) error {
	s := h.store.Snapshot()
	return c.JSON(fiber.Map{
		"site_name":              s.SiteName,
		"site_url":               s.SiteURL,
		"site_default_language":  s.SiteDefaultLanguage,
		"require_email_verified": s.RequireEmailVerified,
		"judge_limits": fiber.Map{
			"min_time_limit":   s.JudgeMinTimeLimit,
			"max_time_limit":   s.JudgeMaxTimeLimit,
			"min_memory_limit": s.JudgeMinMemoryLimit,
			"max_memory_limit": s.JudgeMaxMemoryLimit,
			"min_points":       s.JudgeMinPoints,
		},
	})
}

// Get returns all operator settings without revealing stored SMTP password.
// GET /api/v1/admin/settings
func (h *SettingsHandler) Get(c *fiber.Ctx) error {
	return c.JSON(h.store.View())
}

// Update validates, persists to misc_configs, and applies settings live.
// PUT /api/v1/admin/settings
func (h *SettingsHandler) Update(c *fiber.Ctx) error {
	var in settings.UpdateInput
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}

	next, err := h.store.MergeAndValidate(in)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}

	for k, v := range settings.ToMap(next) {
		val := v
		if err := h.repo.UpsertMiscConfig(c.Context(), repositories.UpsertMiscConfigParams{
			Key:   k,
			Value: &val,
		}); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to persist settings")
		}
	}

	h.store.Update(next)
	return c.JSON(h.store.View())
}

// TestEmail sends a verification message using the live SMTP configuration.
// POST /api/v1/admin/settings/test-email
func (h *SettingsHandler) TestEmail(c *fiber.Ctx) error {
	var req struct {
		To string `json:"to"`
	}
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	to := strings.TrimSpace(req.To)
	if _, err := mail.ParseAddress(to); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid recipient email")
	}

	if err := h.mailer.SendTestEmail(to); err != nil {
		if errors.Is(err, mailer.ErrSMTPNotConfigured) {
			return fiber.NewError(fiber.StatusBadRequest, "SMTP host is not configured")
		}
		return fiber.NewError(fiber.StatusBadGateway, "failed to send test email: "+err.Error())
	}
	return c.JSON(fiber.Map{"message": "test email sent"})
}

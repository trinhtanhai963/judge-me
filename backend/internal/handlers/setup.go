package handlers

import (
	"context"
	"database/sql"
	"errors"
	"net/mail"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5/pgconn"

	"vnoj-refresh/internal/repositories"
	"vnoj-refresh/pkg/auth"
	"vnoj-refresh/pkg/config"
	"vnoj-refresh/pkg/settings"
)

type defaultLanguageSeed struct {
	Key        string
	Name       string
	ShortName  string
	CommonName string
	AceMode    string
	Extension  string
}

var defaultLanguages = []defaultLanguageSeed{
	{Key: "CPP17", Name: "C++17", ShortName: "C++17", CommonName: "C++", AceMode: "c_cpp", Extension: "cpp"},
	{Key: "CPP20", Name: "C++20", ShortName: "C++20", CommonName: "C++", AceMode: "c_cpp", Extension: "cpp"},
	{Key: "PY3", Name: "Python 3", ShortName: "Py3", CommonName: "Python", AceMode: "python", Extension: "py"},
	{Key: "JAVA", Name: "Java 17", ShortName: "Java", CommonName: "Java", AceMode: "java", Extension: "java"},
	{Key: "C", Name: "C11", ShortName: "C11", CommonName: "C", AceMode: "c_cpp", Extension: "c"},
	{Key: "GO", Name: "Go", ShortName: "Go", CommonName: "Go", AceMode: "golang", Extension: "go"},
	{Key: "RUST", Name: "Rust", ShortName: "Rust", CommonName: "Rust", AceMode: "rust", Extension: "rs"},
	{Key: "PAS", Name: "Pascal", ShortName: "Pas", CommonName: "Pascal", AceMode: "pascal", Extension: "pas"},
}

// EnsureDefaultLanguages seeds a minimal language set when the languages table
// is empty so a fresh database can create and submit problems immediately.
func EnsureDefaultLanguages(ctx context.Context, db *sql.DB) (int, error) {
	var count int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM languages`).Scan(&count); err != nil {
		return 0, err
	}
	if count > 0 {
		return 0, nil
	}

	inserted := 0
	for _, lang := range defaultLanguages {
		res, err := db.ExecContext(ctx,
			`INSERT INTO languages (key, name, short_name, common_name, ace_mode, extension, include_in_problem)
			 VALUES ($1, $2, $3, $4, $5, $6, TRUE)
			 ON CONFLICT (key) DO NOTHING`,
			lang.Key, lang.Name, lang.ShortName, lang.CommonName, lang.AceMode, lang.Extension,
		)
		if err != nil {
			return inserted, err
		}
		if n, err := res.RowsAffected(); err == nil && n > 0 {
			inserted += int(n)
		}
	}
	return inserted, nil
}

// SetupHandler bootstraps the initial Superuser/Admin account on an empty DB.
type SetupHandler struct {
	db         *sql.DB
	repo       *repositories.Queries
	sessions   *auth.SessionStore
	sessionCfg config.SessionConfig
	settings   *settings.Store
}

func NewSetupHandler(
	db *sql.DB,
	repo *repositories.Queries,
	sessions *auth.SessionStore,
	sessionCfg config.SessionConfig,
	settingsStore *settings.Store,
) *SetupHandler {
	return &SetupHandler{
		db:         db,
		repo:       repo,
		sessions:   sessions,
		sessionCfg: sessionCfg,
		settings:   settingsStore,
	}
}

// Status reports whether initial admin setup is still required.
// GET /api/v1/setup/status
func (h *SetupHandler) Status(c *fiber.Ctx) error {
	var count int64
	if err := h.db.QueryRowContext(c.Context(), `SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to check setup status")
	}
	s := h.settings.Snapshot()
	return c.JSON(fiber.Map{
		"needs_setup": count == 0,
		"site_name":   s.SiteName,
		"site_url":    s.SiteURL,
	})
}

type setupRequest struct {
	Username    string `json:"username"`
	Email       string `json:"email"`
	Password    string `json:"password"`
	DisplayName string `json:"display_name"`
	SiteName    string `json:"site_name"`
	SiteURL     string `json:"site_url"`
}

// Complete creates the first staff+superuser account when zero users exist.
// POST /api/v1/setup
func (h *SetupHandler) Complete(c *fiber.Ctx) error {
	var req setupRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}

	username := strings.TrimSpace(req.Username)
	email := strings.TrimSpace(req.Email)
	displayName := strings.TrimSpace(req.DisplayName)

	if !usernameRe.MatchString(username) {
		return fiber.NewError(fiber.StatusBadRequest, "username must be 3-30 characters of letters, digits, underscore")
	}
	if _, err := mail.ParseAddress(email); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid email address")
	}
	if len(req.Password) < 8 {
		return fiber.NewError(fiber.StatusBadRequest, "password must be at least 8 characters")
	}

	var nextSettings *settings.RuntimeSettings
	if strings.TrimSpace(req.SiteName) != "" || strings.TrimSpace(req.SiteURL) != "" {
		snap := h.settings.Snapshot()
		in := settings.UpdateInput{
			SiteName:             defaultString(strings.TrimSpace(req.SiteName), snap.SiteName),
			SiteURL:              defaultString(strings.TrimSpace(req.SiteURL), snap.SiteURL),
			SiteDefaultLanguage:  snap.SiteDefaultLanguage,
			RequireEmailVerified: snap.RequireEmailVerified,
			JudgeMinTimeLimit:    snap.JudgeMinTimeLimit,
			JudgeMaxTimeLimit:    snap.JudgeMaxTimeLimit,
			JudgeMinMemoryLimit:  snap.JudgeMinMemoryLimit,
			JudgeMaxMemoryLimit:  snap.JudgeMaxMemoryLimit,
			JudgeMinPoints:       snap.JudgeMinPoints,
			SMTPHost:             snap.SMTPHost,
			SMTPPort:             snap.SMTPPort,
			SMTPUsername:         snap.SMTPUsername,
		}
		validated, err := h.settings.MergeAndValidate(in)
		if err != nil {
			return fiber.NewError(fiber.StatusBadRequest, err.Error())
		}
		nextSettings = &validated
	}

	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		if errors.Is(err, auth.ErrPasswordTooLong) {
			return fiber.NewError(fiber.StatusBadRequest, "password too long (max 72 bytes)")
		}
		return fiber.NewError(fiber.StatusInternalServerError, "failed to hash password")
	}

	tx, err := h.db.BeginTx(c.Context(), nil)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to start transaction")
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(c.Context(), `SELECT pg_advisory_xact_lock(70657475)`); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to lock setup")
	}

	var userCount int64
	if err := tx.QueryRowContext(c.Context(), `SELECT COUNT(*) FROM users`).Scan(&userCount); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to verify user count")
	}
	if userCount > 0 {
		return fiber.NewError(fiber.StatusForbidden, "setup already completed")
	}

	var userID int32
	var createdUsername string
	err = tx.QueryRowContext(c.Context(),
		`INSERT INTO users (username, email, password_hash, display_name, is_active, is_staff, is_superuser, email_verified)
		 VALUES ($1, $2, $3, $4, TRUE, TRUE, TRUE, TRUE)
		 RETURNING id, username`,
		username, email, hash, nullIfEmpty(displayName),
	).Scan(&userID, &createdUsername)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return fiber.NewError(fiber.StatusConflict, "username or email already taken")
		}
		return fiber.NewError(fiber.StatusInternalServerError, "failed to create admin user")
	}

	if err := tx.Commit(); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to commit setup")
	}

	if nextSettings != nil {
		for k, v := range settings.ToMap(*nextSettings) {
			val := v
			_ = h.repo.UpsertMiscConfig(c.Context(), repositories.UpsertMiscConfigParams{
				Key:   k,
				Value: &val,
			})
		}
		h.settings.Update(*nextSettings)
	}

	_, _ = EnsureDefaultLanguages(c.Context(), h.db)

	sid, err := h.sessions.Create(c.Context(), auth.SessionData{
		UserID:      userID,
		Username:    createdUsername,
		IsStaff:     true,
		IsSuperuser: true,
	})
	if err == nil {
		c.Cookie(&fiber.Cookie{
			Name:     h.sessionCfg.CookieName,
			Value:    sid,
			Path:     "/",
			Domain:   h.sessionCfg.Domain,
			MaxAge:   int(h.sessions.TTL().Seconds()),
			Secure:   h.sessionCfg.Secure,
			HTTPOnly: true,
			SameSite: h.sessionCfg.SameSite,
		})
	}

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"message":  "setup completed",
		"id":       userID,
		"username": createdUsername,
	})
}

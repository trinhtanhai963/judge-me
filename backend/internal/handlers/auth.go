package handlers

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/mail"
	"regexp"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5/pgconn"

	"vnoj-refresh/internal/handlers/middleware"
	"vnoj-refresh/internal/repositories"
	"vnoj-refresh/pkg/auth"
	"vnoj-refresh/pkg/config"
	"vnoj-refresh/pkg/mailer"
	"vnoj-refresh/pkg/settings"
)

var usernameRe = regexp.MustCompile(`^[a-zA-Z0-9_]{3,30}$`)

type AuthHandler struct {
	repo     *repositories.Queries
	jwt      *auth.JWTManager
	sessions *auth.SessionStore
	cfg      config.SessionConfig
	mailer   *mailer.Mailer
	settings *settings.Store
}

func NewAuthHandler(repo *repositories.Queries, jwtManager *auth.JWTManager, sessions *auth.SessionStore, cfg config.SessionConfig, m *mailer.Mailer, settingsStore *settings.Store) *AuthHandler {
	return &AuthHandler{repo: repo, jwt: jwtManager, sessions: sessions, cfg: cfg, mailer: m, settings: settingsStore}
}

type registerRequest struct {
	Username    string `json:"username"`
	Email       string `json:"email"`
	Password    string `json:"password"`
	DisplayName string `json:"display_name"`
	Timezone    string `json:"timezone"`
	LanguageID  string `json:"language_id"`
}

// Register creates a new account. POST /api/v1/auth/register
func (h *AuthHandler) Register(c *fiber.Ctx) error {
	var req registerRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if !usernameRe.MatchString(req.Username) {
		return fiber.NewError(fiber.StatusBadRequest, "username must be 3-30 characters of letters, digits, underscore")
	}
	if _, err := mail.ParseAddress(req.Email); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid email address")
	}
	if len(req.Password) < 8 {
		return fiber.NewError(fiber.StatusBadRequest, "password must be at least 8 characters")
	}

	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		if errors.Is(err, auth.ErrPasswordTooLong) {
			return fiber.NewError(fiber.StatusBadRequest, "password too long (max 72 bytes)")
		}
		return fiber.NewError(fiber.StatusInternalServerError, "failed to hash password")
	}

	user, err := h.repo.CreateUser(c.Context(), repositories.CreateUserParams{
		Username:     req.Username,
		Email:        req.Email,
		PasswordHash: hash,
		DisplayName:  nullIfEmpty(req.DisplayName),
		Timezone:     nullIfEmpty(req.Timezone),
		LanguageID:   nullIfEmpty(req.LanguageID),
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" { // unique_violation
			return fiber.NewError(fiber.StatusConflict, "username or email already taken")
		}
		return fiber.NewError(fiber.StatusInternalServerError, "failed to create user")
	}

	var token [32]byte
	if _, err := rand.Read(token[:]); err == nil {
		tokenHex := hex.EncodeToString(token[:])
		hash := sha256.Sum256([]byte(tokenHex))
		hashHex := hex.EncodeToString(hash[:])

		_, _ = h.repo.CreateEmailToken(c.Context(), repositories.CreateEmailTokenParams{
			UserID:    &user.ID,
			TokenHash: hashHex,
			Purpose:   "verify_email",
			ExpiresAt: time.Now().Add(24 * time.Hour),
		})

		_ = h.mailer.SendEmailVerification(user.Email, user.Username, tokenHex)
	}

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"id":             user.ID,
		"username":       user.Username,
		"email_verified": false,
	})
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	TOTPCode string `json:"totp_code"`
	// Mode "token" returns a JWT pair (API clients); default sets a session cookie.
	Mode string `json:"mode"`
}

// Login authenticates. POST /api/v1/auth/login
func (h *AuthHandler) Login(c *fiber.Ctx) error {
	var req loginRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}

	user, err := h.repo.GetUserByUsername(c.Context(), req.Username)
	if err != nil {
		// Hash anyway so response timing doesn't reveal whether the user exists.
		auth.VerifyPassword("$2a$12$invalidsaltinvalidsaltinvalidsaltinvalidsalt", req.Password)
		return fiber.NewError(fiber.StatusUnauthorized, "invalid username or password")
	}
	if !auth.VerifyPassword(user.PasswordHash, req.Password) {
		return fiber.NewError(fiber.StatusUnauthorized, "invalid username or password")
	}
	if !derefB(user.IsActive) {
		return fiber.NewError(fiber.StatusForbidden, "account is disabled")
	}
	if h.settings.RequireEmailVerified() && !derefB(user.EmailVerified) {
		return fiber.NewError(fiber.StatusForbidden, "email_not_verified")
	}

	if derefB(user.MfaEnabled) {
		code := strings.TrimSpace(req.TOTPCode)
		if code == "" {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
				"error":         "totp_required",
				"totp_required": true,
			})
		}
		valid := user.TotpKey != nil && auth.VerifyTOTP(*user.TotpKey, code)
		if !valid && user.ScratchCodes != nil {
			if updated, ok := auth.UseScratchCode(*user.ScratchCodes, code); ok {
				valid = true
				_ = h.repo.UpdateUserMFA(c.Context(), repositories.UpdateUserMFAParams{
					ID:           user.ID,
					MfaEnabled:   user.MfaEnabled,
					TotpKey:      user.TotpKey,
					ScratchCodes: ptrString(updated),
				})
			}
		}
		if !valid {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
				"error":         "invalid_totp",
				"totp_required": true,
			})
		}
	}

	// Transparently upgrade legacy Django hashes on successful login.
	if auth.NeedsRehash(user.PasswordHash) {
		if newHash, err := auth.HashPassword(req.Password); err == nil {
			_ = h.repo.UpdateUserPassword(c.Context(), repositories.UpdateUserPasswordParams{
				ID: user.ID, PasswordHash: newHash,
			})
		}
	}

	if req.Mode == "token" {
		access, refresh, err := h.jwt.GeneratePair(user.ID, user.Username, derefB(user.IsStaff), derefB(user.IsSuperuser))
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to issue tokens")
		}
		return c.JSON(fiber.Map{
			"access_token":  access,
			"refresh_token": refresh,
			"token_type":    "Bearer",
		})
	}

	sid, err := h.sessions.Create(c.Context(), auth.SessionData{
		UserID:      user.ID,
		Username:    user.Username,
		IsStaff:     derefB(user.IsStaff),
		IsSuperuser: derefB(user.IsSuperuser),
	})
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to create session")
	}
	c.Cookie(h.sessionCookie(sid, h.sessions.TTL()))
	return c.JSON(fiber.Map{"message": "logged in", "username": user.Username})
}

// Logout destroys the session. POST /api/v1/auth/logout
func (h *AuthHandler) Logout(c *fiber.Ctx) error {
	if sid := c.Cookies(h.cfg.CookieName); sid != "" {
		_ = h.sessions.Destroy(c.Context(), sid)
	}
	c.Cookie(h.sessionCookie("", -time.Hour)) // expire the cookie
	return c.JSON(fiber.Map{"message": "logged out"})
}

type refreshRequest struct {
	RefreshToken string `json:"refresh_token"`
}

// Refresh exchanges a refresh token for a new access token. POST /api/v1/auth/refresh
func (h *AuthHandler) Refresh(c *fiber.Ctx) error {
	var req refreshRequest
	if err := c.BodyParser(&req); err != nil || req.RefreshToken == "" {
		return fiber.NewError(fiber.StatusBadRequest, "refresh_token required")
	}
	claims, err := h.jwt.Parse(req.RefreshToken, auth.TokenRefresh)
	if err != nil {
		return fiber.NewError(fiber.StatusUnauthorized, "invalid refresh token")
	}
	// Re-read the user so revoked staff/disabled accounts don't keep minting tokens.
	user, err := h.repo.GetUserByID(c.Context(), claims.UserID)
	if err != nil || !derefB(user.IsActive) {
		return fiber.NewError(fiber.StatusUnauthorized, "account unavailable")
	}
	access, err := h.jwt.Generate(user.ID, user.Username, derefB(user.IsStaff), derefB(user.IsSuperuser), auth.TokenAccess)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to issue token")
	}
	return c.JSON(fiber.Map{"access_token": access, "token_type": "Bearer"})
}

// Me returns the current user. GET /api/v1/auth/me (behind RequireAuth)
func (h *AuthHandler) Me(c *fiber.Ctx) error {
	user, err := h.repo.GetUserByID(c.Context(), middleware.UserID(c))
	if err != nil {
		return fiber.NewError(fiber.StatusUnauthorized, "user not found")
	}

	// The contest the user is sitting in, resolved once per request by
	// ContestMiddleware (which also clears it when the window closes). null when
	// not in a contest.
	var currentContest any
	if p := middleware.Participation(c); p != nil {
		currentContest = p
	}

	return c.JSON(fiber.Map{
		"id":                 user.ID,
		"username":           user.Username,
		"email":              user.Email,
		"email_verified":     derefB(user.EmailVerified),
		"mfa_enabled":        derefB(user.MfaEnabled),
		"display_name":       derefS(user.DisplayName),
		"about":              derefS(user.About),
		"is_staff":           derefB(user.IsStaff),
		"is_superuser":       derefB(user.IsSuperuser),
		"points":             derefF(user.Points),
		"performance_points": derefF(user.PerformancePoints),
		"problem_count":      derefI32(user.ProblemCount),
		"rating":             user.Rating,
		"current_contest":    currentContest,
		// Display preferences: the web UI reads these on every page (editor
		// theme, site theme, timezone), so they ride along with the session
		// rather than costing a second request.
		"ace_theme":   derefS(user.AceTheme),
		"site_theme":  derefS(user.SiteTheme),
		"math_engine": derefS(user.MathEngine),
		"timezone":    derefS(user.Timezone),
		"language_id": derefS(user.LanguageID),
	})
}

func (h *AuthHandler) sessionCookie(value string, ttl time.Duration) *fiber.Cookie {
	return &fiber.Cookie{
		Name:     h.cfg.CookieName,
		Value:    value,
		Path:     "/",
		Domain:   h.cfg.Domain,
		MaxAge:   int(ttl.Seconds()),
		Secure:   h.cfg.Secure,
		HTTPOnly: true,
		SameSite: h.cfg.SameSite,
	}
}

type forgotPasswordRequest struct {
	Email string `json:"email"`
}

func (h *AuthHandler) ForgotPassword(c *fiber.Ctx) error {
	var req forgotPasswordRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}

	user, err := h.repo.GetUserByEmail(c.Context(), req.Email)
	if err != nil {
		// Always return 200
		return c.JSON(fiber.Map{"message": "if email exists, a reset link has been sent"})
	}

	count, _ := h.repo.CountRecentTokensByUser(c.Context(), repositories.CountRecentTokensByUserParams{
		UserID:  &user.ID,
		Purpose: "reset_password",
	})
	if count >= 3 {
		return c.JSON(fiber.Map{"message": "if email exists, a reset link has been sent"})
	}

	var token [32]byte
	if _, err := rand.Read(token[:]); err == nil {
		tokenHex := hex.EncodeToString(token[:])
		hash := sha256.Sum256([]byte(tokenHex))
		hashHex := hex.EncodeToString(hash[:])

		_, _ = h.repo.CreateEmailToken(c.Context(), repositories.CreateEmailTokenParams{
			UserID:    &user.ID,
			TokenHash: hashHex,
			Purpose:   "reset_password",
			ExpiresAt: time.Now().Add(10 * time.Minute),
		})

		_ = h.mailer.SendPasswordReset(user.Email, user.Username, tokenHex)
	}

	return c.JSON(fiber.Map{"message": "if email exists, a reset link has been sent"})
}

type resetPasswordRequest struct {
	Token       string `json:"token"`
	NewPassword string `json:"new_password"`
}

func (h *AuthHandler) ResetPassword(c *fiber.Ctx) error {
	var req resetPasswordRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}

	if len(req.NewPassword) < 8 {
		return fiber.NewError(fiber.StatusBadRequest, "password must be at least 8 characters")
	}

	hash := sha256.Sum256([]byte(req.Token))
	hashHex := hex.EncodeToString(hash[:])

	tokenRec, err := h.repo.GetEmailTokenByHash(c.Context(), repositories.GetEmailTokenByHashParams{
		TokenHash: hashHex,
		Purpose:   "reset_password",
	})
	if err != nil || tokenRec.UserID == nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid or expired token")
	}

	newHash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		if errors.Is(err, auth.ErrPasswordTooLong) {
			return fiber.NewError(fiber.StatusBadRequest, "password too long (max 72 bytes)")
		}
		return fiber.NewError(fiber.StatusInternalServerError, "failed to hash password")
	}

	_ = h.repo.UpdateUserPassword(c.Context(), repositories.UpdateUserPasswordParams{
		ID:           *tokenRec.UserID,
		PasswordHash: newHash,
	})
	_ = h.repo.MarkEmailTokenUsed(c.Context(), tokenRec.ID)
	_ = h.repo.InvalidateUserTokens(c.Context(), repositories.InvalidateUserTokensParams{
		UserID:  tokenRec.UserID,
		Purpose: "reset_password",
	})

	user, _ := h.repo.GetUserByID(c.Context(), *tokenRec.UserID)
	if user.Username != "" {
		_ = h.mailer.SendPasswordChanged(user.Email, user.Username)
	}

	return c.JSON(fiber.Map{"message": "password reset successfully"})
}

type verifyEmailRequest struct {
	Token string `json:"token"`
}

func (h *AuthHandler) VerifyEmail(c *fiber.Ctx) error {
	var req verifyEmailRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}

	hash := sha256.Sum256([]byte(req.Token))
	hashHex := hex.EncodeToString(hash[:])

	tokenRec, err := h.repo.GetEmailTokenByHash(c.Context(), repositories.GetEmailTokenByHashParams{
		TokenHash: hashHex,
		Purpose:   "verify_email",
	})
	if err != nil || tokenRec.UserID == nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid or expired token")
	}

	_ = h.repo.SetEmailVerified(c.Context(), *tokenRec.UserID)
	_ = h.repo.MarkEmailTokenUsed(c.Context(), tokenRec.ID)
	_ = h.repo.InvalidateUserTokens(c.Context(), repositories.InvalidateUserTokensParams{
		UserID:  tokenRec.UserID,
		Purpose: "verify_email",
	})

	return c.JSON(fiber.Map{"message": "email verified successfully"})
}

type resendVerificationRequest struct {
	Email string `json:"email"`
}

func (h *AuthHandler) ResendVerification(c *fiber.Ctx) error {
	var req resendVerificationRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}

	user, err := h.repo.GetUserByEmail(c.Context(), req.Email)
	if err != nil {
		return c.JSON(fiber.Map{"message": "if email exists, a verification link has been sent"})
	}

	if derefB(user.EmailVerified) {
		return c.JSON(fiber.Map{"message": "if email exists, a verification link has been sent"})
	}

	count, _ := h.repo.CountRecentTokensByUser(c.Context(), repositories.CountRecentTokensByUserParams{
		UserID:  &user.ID,
		Purpose: "verify_email",
	})
	if count >= 3 {
		return c.JSON(fiber.Map{"message": "if email exists, a verification link has been sent"})
	}

	_ = h.repo.InvalidateUserTokens(c.Context(), repositories.InvalidateUserTokensParams{
		UserID:  &user.ID,
		Purpose: "verify_email",
	})

	var token [32]byte
	if _, err := rand.Read(token[:]); err == nil {
		tokenHex := hex.EncodeToString(token[:])
		hash := sha256.Sum256([]byte(tokenHex))
		hashHex := hex.EncodeToString(hash[:])

		_, _ = h.repo.CreateEmailToken(c.Context(), repositories.CreateEmailTokenParams{
			UserID:    &user.ID,
			TokenHash: hashHex,
			Purpose:   "verify_email",
			ExpiresAt: time.Now().Add(24 * time.Hour),
		})

		_ = h.mailer.SendEmailVerification(user.Email, user.Username, tokenHex)
	}

	return c.JSON(fiber.Map{"message": "if email exists, a verification link has been sent"})
}

type changePasswordRequest struct {
	OldPassword string `json:"old_password"`
	NewPassword string `json:"new_password"`
}

func (h *AuthHandler) ChangePassword(c *fiber.Ctx) error {
	var req changePasswordRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}

	if len(req.NewPassword) < 8 {
		return fiber.NewError(fiber.StatusBadRequest, "password must be at least 8 characters")
	}

	userID := middleware.UserID(c)
	user, err := h.repo.GetUserByID(c.Context(), userID)
	if err != nil {
		return fiber.NewError(fiber.StatusUnauthorized, "user not found")
	}

	if !auth.VerifyPassword(user.PasswordHash, req.OldPassword) {
		return fiber.NewError(fiber.StatusUnauthorized, "invalid old password")
	}

	newHash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		if errors.Is(err, auth.ErrPasswordTooLong) {
			return fiber.NewError(fiber.StatusBadRequest, "password too long (max 72 bytes)")
		}
		return fiber.NewError(fiber.StatusInternalServerError, "failed to hash password")
	}

	_ = h.repo.UpdateUserPassword(c.Context(), repositories.UpdateUserPasswordParams{
		ID:           user.ID,
		PasswordHash: newHash,
	})

	_ = h.mailer.SendPasswordChanged(user.Email, user.Username)

	return c.JSON(fiber.Map{"message": "password changed successfully"})
}

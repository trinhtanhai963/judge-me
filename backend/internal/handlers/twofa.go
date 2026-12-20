package handlers

import (
	"encoding/json"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"

	"vnoj-refresh/internal/cache"
	"vnoj-refresh/internal/handlers/middleware"
	"vnoj-refresh/internal/repositories"
	"vnoj-refresh/pkg/auth"
	"vnoj-refresh/pkg/settings"
)

const pending2FATTL = 10 * time.Minute

type pendingTwoFA struct {
	Secret       string    `json:"secret"`
	ScratchCodes string    `json:"scratch_codes"`
	ExpiresAt    time.Time `json:"expires_at"`
}

type TwoFAHandler struct {
	repo     *repositories.Queries
	settings *settings.Store
	cache    cache.Store

	mu      sync.Mutex
	pending map[int32]pendingTwoFA
}

func NewTwoFAHandler(repo *repositories.Queries, settingsStore *settings.Store) *TwoFAHandler {
	return &TwoFAHandler{
		repo:     repo,
		settings: settingsStore,
		pending:  make(map[int32]pendingTwoFA),
	}
}

// SetCache configures a shared cache store for pending 2FA setup staging.
func (h *TwoFAHandler) SetCache(store cache.Store) {
	h.cache = store
}

func (h *TwoFAHandler) savePending(c *fiber.Ctx, userID int32, p pendingTwoFA) error {
	if h.cache != nil {
		raw, err := json.Marshal(p)
		if err != nil {
			return err
		}
		return h.cache.Set(c.Context(), cache.KeyPending2FA(userID), string(raw), pending2FATTL)
	}
	h.mu.Lock()
	h.pending[userID] = p
	h.mu.Unlock()
	return nil
}

func (h *TwoFAHandler) loadPending(c *fiber.Ctx, userID int32) (pendingTwoFA, bool) {
	if h.cache != nil {
		raw, err := h.cache.Get(c.Context(), cache.KeyPending2FA(userID))
		if err != nil || raw == "" {
			return pendingTwoFA{}, false
		}
		var p pendingTwoFA
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			return pendingTwoFA{}, false
		}
		if time.Now().After(p.ExpiresAt) {
			_ = h.cache.Del(c.Context(), cache.KeyPending2FA(userID))
			return pendingTwoFA{}, false
		}
		return p, true
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	p, ok := h.pending[userID]
	if !ok {
		return pendingTwoFA{}, false
	}
	if time.Now().After(p.ExpiresAt) {
		delete(h.pending, userID)
		return pendingTwoFA{}, false
	}
	return p, true
}

func (h *TwoFAHandler) clearPending(c *fiber.Ctx, userID int32) {
	if h.cache != nil {
		_ = h.cache.Del(c.Context(), cache.KeyPending2FA(userID))
		return
	}
	h.mu.Lock()
	delete(h.pending, userID)
	h.mu.Unlock()
}

// Setup generates a new TOTP secret and scratch codes staged with expiration.
// Active MFA state in the database is untouched until /enable verifies a code.
func (h *TwoFAHandler) Setup(c *fiber.Ctx) error {
	userID := middleware.UserID(c)
	username := middleware.Username(c)

	secret, err := auth.GenerateTOTPSecret()
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": "failed to generate secret"})
	}

	siteName := "judge-me"
	if h.settings != nil {
		siteName = h.settings.Site().Name
	}
	uri := auth.TOTPProvisioningURI(secret, username, siteName)

	codes, err := auth.GenerateScratchCodes()
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": "failed to generate scratch codes"})
	}

	pending := pendingTwoFA{
		Secret:       secret,
		ScratchCodes: auth.EncodeScratchCodes(codes),
		ExpiresAt:    time.Now().Add(pending2FATTL),
	}
	if err := h.savePending(c, userID, pending); err != nil {
		return c.Status(500).JSON(fiber.Map{"error": "failed to stage 2FA setup"})
	}

	return c.JSON(fiber.Map{
		"secret":           secret,
		"provisioning_uri": uri,
		"scratch_codes":    codes,
		"ttl_seconds":      int(pending2FATTL.Seconds()),
	})
}

// Enable verifies a TOTP code against the staged pending setup and activates 2FA.
func (h *TwoFAHandler) Enable(c *fiber.Ctx) error {
	userID := middleware.UserID(c)

	var req struct {
		Code string `json:"code"`
	}
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "invalid request"})
	}

	pending, ok := h.loadPending(c, userID)
	if !ok {
		return c.Status(400).JSON(fiber.Map{"error": "no pending 2FA setup or setup expired"})
	}

	if !auth.VerifyTOTP(pending.Secret, req.Code) {
		return c.Status(400).JSON(fiber.Map{"error": "invalid TOTP code"})
	}

	err := h.repo.UpdateUserMFA(c.Context(), repositories.UpdateUserMFAParams{
		ID:           userID,
		MfaEnabled:   ptrBool(true),
		TotpKey:      ptrString(pending.Secret),
		ScratchCodes: ptrString(pending.ScratchCodes),
	})
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": "failed to enable 2FA"})
	}
	h.clearPending(c, userID)

	return c.JSON(fiber.Map{"message": "2FA enabled successfully"})
}

// Disable disables 2FA after password confirmation.
func (h *TwoFAHandler) Disable(c *fiber.Ctx) error {
	userID := middleware.UserID(c)

	var req struct {
		Password string `json:"password"`
	}
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "invalid request"})
	}

	user, err := h.repo.GetUserByID(c.Context(), userID)
	if err != nil {
		return c.Status(404).JSON(fiber.Map{"error": "user not found"})
	}

	if !auth.VerifyPassword(user.PasswordHash, req.Password) {
		return c.Status(403).JSON(fiber.Map{"error": "incorrect password"})
	}

	// Clear MFA
	err = h.repo.UpdateUserMFA(c.Context(), repositories.UpdateUserMFAParams{
		ID:           userID,
		MfaEnabled:   ptrBool(false),
		TotpKey:      nil,
		ScratchCodes: nil,
	})
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": "failed to disable 2FA"})
	}

	return c.JSON(fiber.Map{"message": "2FA disabled"})
}

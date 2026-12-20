package handlers

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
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
	"vnoj-refresh/internal/repositories"
	"vnoj-refresh/pkg/auth"
	"vnoj-refresh/pkg/config"
)

const (
	impersonateTTL     = time.Hour
	impersonateMinWhy  = 5
	oauthStateTTL      = 5 * time.Minute
	oauthNonceCookie   = "oauth_nonce"
	pendingMFACookie   = "mfa_pending"
	pendingMFATTL      = 5 * time.Minute
	oauthMaxRespBytes  = 1 << 20 // 1 MiB
	exportLimitPerHour = 3
	exportMaxSources   = 500
	exportMaxSourceSz  = 256 * 1024       // 256 KiB per file
	exportMaxTotalSz   = 20 * 1024 * 1024 // 20 MiB total source bytes
	avatarMaxDim       = 512
)

// OAuthProviderEndpoints defines fixed OAuth2 URLs for a provider.
type OAuthProviderEndpoints struct {
	AuthURL     string
	TokenURL    string
	UserInfoURL string
	EmailsURL   string // Used by GitHub to verify primary email
}

// OAuthProviderConfig holds client credentials for an OAuth2 provider.
type OAuthProviderConfig struct {
	ClientID     string
	ClientSecret string
}

// WebAuthnVerifier abstracts FIDO2/WebAuthn ceremony verification so the server
// never stores unverified client-supplied public keys or implements custom crypto.
type WebAuthnVerifier interface {
	BeginRegistration(ctx context.Context, userID int32, username string) (options any, sessionData []byte, err error)
	FinishRegistration(ctx context.Context, userID int32, sessionData []byte, body []byte) (credentialID []byte, publicKey []byte, signCount int32, err error)
	BeginAssertion(ctx context.Context, userID int32, username string) (options any, sessionData []byte, err error)
	FinishAssertion(ctx context.Context, userID int32, sessionData []byte, body []byte) (credentialID []byte, newSignCount int32, err error)
}

// ImageProcessor sanitizes and re-encodes uploaded images (e.g. resize, EXIF strip, WebP).
type ImageProcessor func(ctx context.Context, data []byte, maxDim int) ([]byte, string, error)

type sessionStore interface {
	Create(ctx context.Context, data auth.SessionData) (string, error)
	Get(ctx context.Context, id string) (*auth.SessionData, error)
	Destroy(ctx context.Context, id string) error
	TTL() time.Duration
}

// AccountExtrasHandler serves account/security features: SHA-256 Personal
// API Tokens, OAuth2 Authorization Code + PKCE S256 (Google/GitHub), WebAuthn
// CRUD (behind WebAuthnVerifier), scratch code regeneration, audited superuser
// impersonation, GDPR streaming export, and sanitized avatar upload.
type AccountExtrasHandler struct {
	db               *sql.DB
	repo             *repositories.Queries
	sessions         sessionStore
	sessionCfg       config.SessionConfig
	cache            cache.Store
	uploadDir        string
	imageProcessor   ImageProcessor
	webauthn         WebAuthnVerifier
	oauthHTTPClient  *http.Client
	oauthEndpoints   map[string]OAuthProviderEndpoints
	oauthConfigs     map[string]OAuthProviderConfig
	oauthAllowedBase string
}

func NewAccountExtrasHandler(
	db *sql.DB,
	repo *repositories.Queries,
	sessions *auth.SessionStore,
	sessionCfg config.SessionConfig,
	cacheStore cache.Store,
	uploadDir string,
) *AccountExtrasHandler {
	var ss sessionStore
	if sessions != nil {
		ss = sessions
	}
	return &AccountExtrasHandler{
		db:              db,
		repo:            repo,
		sessions:        ss,
		sessionCfg:      sessionCfg,
		cache:           cacheStore,
		uploadDir:       uploadDir,
		oauthHTTPClient: &http.Client{Timeout: 10 * time.Second},
		oauthEndpoints: map[string]OAuthProviderEndpoints{
			"google": {
				AuthURL:     "https://accounts.google.com/o/oauth2/v2/auth",
				TokenURL:    "https://oauth2.googleapis.com/token",
				UserInfoURL: "https://openidconnect.googleapis.com/v1/userinfo",
			},
			"github": {
				AuthURL:     "https://github.com/login/oauth/authorize",
				TokenURL:    "https://github.com/login/oauth/access_token",
				UserInfoURL: "https://api.github.com/user",
				EmailsURL:   "https://api.github.com/user/emails",
			},
		},
		oauthConfigs: make(map[string]OAuthProviderConfig),
	}
}

// SetImageProcessor wires server-side image sanitization (resize, EXIF strip, WebP).
func (h *AccountExtrasHandler) SetImageProcessor(fn func(ctx context.Context, data []byte, maxDim int) ([]byte, string, error)) {
	h.imageProcessor = fn
}

// SetWebAuthnVerifier wires a server-side FIDO2/WebAuthn ceremony verifier.
func (h *AccountExtrasHandler) SetWebAuthnVerifier(v WebAuthnVerifier) {
	h.webauthn = v
}

// SetOAuthHTTPClient overrides the HTTP client used for OAuth2 token/userinfo calls.
func (h *AccountExtrasHandler) SetOAuthHTTPClient(client *http.Client) {
	if client != nil {
		h.oauthHTTPClient = client
	}
}

// SetOAuthEndpoints overrides the endpoints for a provider ("google" or "github").
func (h *AccountExtrasHandler) SetOAuthEndpoints(provider string, ep OAuthProviderEndpoints) {
	if h.oauthEndpoints == nil {
		h.oauthEndpoints = make(map[string]OAuthProviderEndpoints)
	}
	h.oauthEndpoints[strings.ToLower(provider)] = ep
}

// SetOAuthConfig overrides the client credentials for a provider ("google" or "github").
func (h *AccountExtrasHandler) SetOAuthConfig(provider string, cfg OAuthProviderConfig) {
	if h.oauthConfigs == nil {
		h.oauthConfigs = make(map[string]OAuthProviderConfig)
	}
	h.oauthConfigs[strings.ToLower(provider)] = cfg
}

// SetOAuthAllowedRedirectBase sets the trusted base URL for OAuth redirect_uri validation.
func (h *AccountExtrasHandler) SetOAuthAllowedRedirectBase(base string) {
	h.oauthAllowedBase = strings.TrimSpace(base)
}

func (h *AccountExtrasHandler) oauthConfig(provider string) (OAuthProviderConfig, OAuthProviderEndpoints, bool) {
	provider = strings.ToLower(provider)
	ep, ok := h.oauthEndpoints[provider]
	if !ok {
		return OAuthProviderConfig{}, OAuthProviderEndpoints{}, false
	}
	if cfg, exists := h.oauthConfigs[provider]; exists {
		return cfg, ep, true
	}
	switch provider {
	case "google":
		return OAuthProviderConfig{
			ClientID:     strings.TrimSpace(os.Getenv("OAUTH_GOOGLE_CLIENT_ID")),
			ClientSecret: strings.TrimSpace(os.Getenv("OAUTH_GOOGLE_CLIENT_SECRET")),
		}, ep, true
	case "github":
		return OAuthProviderConfig{
			ClientID:     strings.TrimSpace(os.Getenv("OAUTH_GITHUB_CLIENT_ID")),
			ClientSecret: strings.TrimSpace(os.Getenv("OAUTH_GITHUB_CLIENT_SECRET")),
		}, ep, true
	default:
		return OAuthProviderConfig{}, OAuthProviderEndpoints{}, false
	}
}

func (h *AccountExtrasHandler) allowedRedirectBase() string {
	if h.oauthAllowedBase != "" {
		return h.oauthAllowedBase
	}
	return strings.TrimSpace(os.Getenv("OAUTH_ALLOWED_REDIRECT_BASE"))
}

// GenerateAPIToken produces a CSPRNG token with prefix "vnoj_" and its SHA-256 hex hash.
func GenerateAPIToken() (raw string, prefix string, hashHex string, err error) {
	var b [32]byte
	if _, err = rand.Read(b[:]); err != nil {
		return "", "", "", err
	}
	raw = "vnoj_" + hex.EncodeToString(b[:])
	prefix = raw[:12]
	sum := sha256.Sum256([]byte(raw))
	hashHex = hex.EncodeToString(sum[:])
	return raw, prefix, hashHex, nil
}

// ListTokens serves GET /api/v1/auth/tokens.
func (h *AccountExtrasHandler) ListTokens(c *fiber.Ctx) error {
	rows, err := h.db.QueryContext(c.Context(), `
		SELECT id, name, prefix, scopes, expires_at, last_used_at, created_at
		FROM api_tokens WHERE user_id = $1 ORDER BY created_at DESC
	`, middleware.UserID(c))
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to list tokens")
	}
	defer rows.Close()

	tokens := make([]fiber.Map, 0)
	for rows.Next() {
		var id int32
		var name, prefix, scopes string
		var exp, last sql.NullTime
		var created time.Time
		if rows.Scan(&id, &name, &prefix, &scopes, &exp, &last, &created) == nil {
			item := fiber.Map{
				"id":         id,
				"name":       name,
				"prefix":     prefix,
				"scopes":     scopes,
				"created_at": created,
			}
			if exp.Valid {
				item["expires_at"] = exp.Time
			}
			if last.Valid {
				item["last_used_at"] = last.Time
			}
			tokens = append(tokens, item)
		}
	}
	return c.JSON(fiber.Map{"tokens": tokens})
}

// CreateToken serves POST /api/v1/auth/tokens. Raw token is returned ONCE; only SHA-256 hash is stored.
func (h *AccountExtrasHandler) CreateToken(c *fiber.Ctx) error {
	var req struct {
		Name          string `json:"name"`
		Scopes        string `json:"scopes"`
		ExpiresInDays int    `json:"expires_in_days"`
	}
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		req.Name = "personal-token"
	}
	if len(req.Name) > 100 {
		return fiber.NewError(fiber.StatusBadRequest, "token name too long (max 100 chars)")
	}
	canonicalScopes, _, err := middleware.ValidateAPITokenScopes(req.Scopes)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	if req.ExpiresInDays < 0 || req.ExpiresInDays > 3650 {
		return fiber.NewError(fiber.StatusBadRequest, "expires_in_days must be between 0 and 3650")
	}
	var expiresAt *time.Time
	if req.ExpiresInDays > 0 {
		t := time.Now().Add(time.Duration(req.ExpiresInDays) * 24 * time.Hour)
		expiresAt = &t
	}

	raw, prefix, hashHex, err := GenerateAPIToken()
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to generate token")
	}
	var id int32
	if err := h.db.QueryRowContext(c.Context(), `
		INSERT INTO api_tokens (user_id, name, token_hash, prefix, scopes, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id
	`, middleware.UserID(c), req.Name, hashHex, prefix, canonicalScopes, expiresAt).Scan(&id); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to store token")
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"id":         id,
		"name":       req.Name,
		"prefix":     prefix,
		"scopes":     canonicalScopes,
		"expires_at": expiresAt,
		"token":      raw,
	})
}

// DeleteToken serves DELETE /api/v1/auth/tokens/:id.
func (h *AccountExtrasHandler) DeleteToken(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid token id")
	}
	res, err := h.db.ExecContext(c.Context(), `DELETE FROM api_tokens WHERE id = $1 AND user_id = $2`, id, middleware.UserID(c))
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to delete token")
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fiber.NewError(fiber.StatusNotFound, "token not found")
	}
	return c.JSON(fiber.Map{"deleted": id})
}

type oauthStateRecord struct {
	Provider    string `json:"provider"`
	Verifier    string `json:"verifier"`
	Nonce       string `json:"nonce"`
	RedirectURI string `json:"redirect_uri"`
}

func validateRedirectURI(rawBase, rawCandidate, provider string) (string, error) {
	base, err := url.Parse(rawBase)
	if err != nil || base.Host == "" || (base.Scheme != "http" && base.Scheme != "https") || base.User != nil {
		return "", errors.New("invalid configured oauth redirect base")
	}
	if rawCandidate == "" {
		return strings.TrimRight(rawBase, "/") + "/api/v1/auth/oauth/" + provider + "/callback", nil
	}
	u, err := url.Parse(rawCandidate)
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" {
		return "", errors.New("invalid redirect_uri")
	}
	if u.Scheme != base.Scheme || !strings.EqualFold(u.Host, base.Host) {
		return "", errors.New("redirect_uri does not match allowed origin")
	}
	basePath := strings.TrimRight(base.Path, "/")
	if basePath != "" && u.Path != basePath && !strings.HasPrefix(u.Path, basePath+"/") {
		return "", errors.New("redirect_uri does not match allowed base path")
	}
	return u.String(), nil
}

// OAuthStart initiates OAuth2 Authorization Code + PKCE S256 (Google/GitHub).
// GET /api/v1/auth/oauth/:provider/start
func (h *AccountExtrasHandler) OAuthStart(c *fiber.Ctx) error {
	provider := strings.ToLower(c.Params("provider"))
	cfg, ep, ok := h.oauthConfig(provider)
	if !ok {
		return fiber.NewError(fiber.StatusBadRequest, "unsupported oauth provider")
	}
	if cfg.ClientID == "" || cfg.ClientSecret == "" {
		return fiber.NewError(fiber.StatusServiceUnavailable, "oauth provider is not configured")
	}
	if h.cache == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "oauth state store unavailable")
	}
	base := h.allowedRedirectBase()
	if base == "" {
		return fiber.NewError(fiber.StatusServiceUnavailable, "oauth redirect base is not configured")
	}
	redirectURI, err := validateRedirectURI(base, strings.TrimSpace(c.Query("redirect_uri")), provider)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}

	var rawState, rawVerifier, rawNonce [32]byte
	if _, err := rand.Read(rawState[:]); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to generate oauth state")
	}
	if _, err := rand.Read(rawVerifier[:]); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to generate pkce verifier")
	}
	if _, err := rand.Read(rawNonce[:]); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to generate oauth nonce")
	}
	state := base64.RawURLEncoding.EncodeToString(rawState[:])
	verifier := base64.RawURLEncoding.EncodeToString(rawVerifier[:])
	nonce := base64.RawURLEncoding.EncodeToString(rawNonce[:])
	chSum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(chSum[:])

	recBytes, _ := json.Marshal(oauthStateRecord{
		Provider:    provider,
		Verifier:    verifier,
		Nonce:       nonce,
		RedirectURI: redirectURI,
	})
	if err := h.cache.Set(c.Context(), "oauth-state:"+state, string(recBytes), oauthStateTTL); err != nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "failed to store oauth state")
	}

	c.Cookie(&fiber.Cookie{
		Name:     oauthNonceCookie,
		Value:    nonce,
		HTTPOnly: true,
		Secure:   h.sessionCfg.Secure,
		SameSite: "Lax",
		Domain:   h.sessionCfg.Domain,
		MaxAge:   int(oauthStateTTL.Seconds()),
		Path:     "/",
	})

	q := url.Values{}
	q.Set("client_id", cfg.ClientID)
	q.Set("response_type", "code")
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	q.Set("redirect_uri", redirectURI)
	switch provider {
	case "google":
		q.Set("scope", "openid email profile")
	case "github":
		q.Set("scope", "read:user user:email")
	}
	authURL := ep.AuthURL + "?" + q.Encode()
	return c.JSON(fiber.Map{"authorization_url": authURL, "state": state})
}

func (h *AccountExtrasHandler) consumeOAuthState(ctx context.Context, state string) (*oauthStateRecord, error) {
	raw, err := cache.GetDel(ctx, h.cache, "oauth-state:"+state)
	if err != nil {
		return nil, err
	}
	var rec oauthStateRecord
	if err := json.Unmarshal([]byte(raw), &rec); err != nil {
		return nil, err
	}
	return &rec, nil
}

type oauthIdentity struct {
	ProviderUserID string
	Email          string
	DisplayName    string
	Login          string
}

func (h *AccountExtrasHandler) oauthClient() *http.Client {
	if h.oauthHTTPClient != nil {
		return h.oauthHTTPClient
	}
	return &http.Client{Timeout: 10 * time.Second}
}

func (h *AccountExtrasHandler) exchangeOAuthCode(
	ctx context.Context,
	cfg OAuthProviderConfig,
	ep OAuthProviderEndpoints,
	code, verifier, redirectURI string,
) (string, error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("client_id", cfg.ClientID)
	form.Set("client_secret", cfg.ClientSecret)
	form.Set("code_verifier", verifier)
	form.Set("redirect_uri", redirectURI)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ep.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", errors.New("failed to build token request")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := h.oauthClient().Do(req)
	if err != nil {
		return "", errors.New("oauth token exchange failed")
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, oauthMaxRespBytes))
	if err != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", errors.New("oauth token exchange rejected")
	}
	var tokenResp struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(body, &tokenResp); err != nil || tokenResp.AccessToken == "" {
		return "", errors.New("oauth token response missing access_token")
	}
	return tokenResp.AccessToken, nil
}

func (h *AccountExtrasHandler) fetchOAuthIdentity(
	ctx context.Context,
	provider string,
	ep OAuthProviderEndpoints,
	accessToken string,
) (*oauthIdentity, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ep.UserInfoURL, nil)
	if err != nil {
		return nil, fiber.StatusBadGateway, errors.New("failed to build userinfo request")
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")

	resp, err := h.oauthClient().Do(req)
	if err != nil {
		return nil, fiber.StatusBadGateway, errors.New("oauth userinfo request failed")
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, oauthMaxRespBytes))
	if err != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fiber.StatusBadGateway, errors.New("oauth userinfo rejected")
	}

	switch provider {
	case "google":
		var info struct {
			Sub           string `json:"sub"`
			Email         string `json:"email"`
			EmailVerified bool   `json:"email_verified"`
			Name          string `json:"name"`
		}
		if err := json.Unmarshal(body, &info); err != nil {
			return nil, fiber.StatusBadGateway, errors.New("invalid google userinfo response")
		}
		if info.Sub == "" || info.Email == "" {
			return nil, fiber.StatusBadGateway, errors.New("google userinfo missing sub or email")
		}
		if !info.EmailVerified {
			return nil, fiber.StatusForbidden, errors.New("oauth email is not verified")
		}
		return &oauthIdentity{
			ProviderUserID: info.Sub,
			Email:          strings.ToLower(strings.TrimSpace(info.Email)),
			DisplayName:    strings.TrimSpace(info.Name),
		}, 0, nil

	case "github":
		var info struct {
			ID    json.Number `json:"id"`
			Login string      `json:"login"`
			Name  string      `json:"name"`
		}
		if err := json.Unmarshal(body, &info); err != nil || info.ID.String() == "" {
			return nil, fiber.StatusBadGateway, errors.New("invalid github user response")
		}
		if ep.EmailsURL == "" {
			return nil, fiber.StatusServiceUnavailable, errors.New("github emails endpoint not configured")
		}
		ereq, err := http.NewRequestWithContext(ctx, http.MethodGet, ep.EmailsURL, nil)
		if err != nil {
			return nil, fiber.StatusBadGateway, errors.New("failed to build github emails request")
		}
		ereq.Header.Set("Authorization", "Bearer "+accessToken)
		ereq.Header.Set("Accept", "application/vnd.github+json")
		eresp, err := h.oauthClient().Do(ereq)
		if err != nil {
			return nil, fiber.StatusBadGateway, errors.New("github emails request failed")
		}
		defer eresp.Body.Close()
		ebody, err := io.ReadAll(io.LimitReader(eresp.Body, oauthMaxRespBytes))
		if err != nil || eresp.StatusCode < 200 || eresp.StatusCode >= 300 {
			return nil, fiber.StatusBadGateway, errors.New("github emails request rejected")
		}
		var emails []struct {
			Email    string `json:"email"`
			Primary  bool   `json:"primary"`
			Verified bool   `json:"verified"`
		}
		if err := json.Unmarshal(ebody, &emails); err != nil {
			return nil, fiber.StatusBadGateway, errors.New("invalid github emails response")
		}
		verifiedEmail := ""
		for _, em := range emails {
			if em.Primary && em.Verified && strings.TrimSpace(em.Email) != "" {
				verifiedEmail = strings.ToLower(strings.TrimSpace(em.Email))
				break
			}
		}
		if verifiedEmail == "" {
			return nil, fiber.StatusForbidden, errors.New("oauth primary email is not verified")
		}
		return &oauthIdentity{
			ProviderUserID: info.ID.String(),
			Email:          verifiedEmail,
			DisplayName:    strings.TrimSpace(info.Name),
			Login:          strings.TrimSpace(info.Login),
		}, 0, nil

	default:
		return nil, fiber.StatusBadRequest, errors.New("unsupported oauth provider")
	}
}

type oauthUserRow struct {
	ID          int32
	Username    string
	IsActive    bool
	IsStaff     bool
	IsSuperuser bool
	MFAEnabled  bool
}

var nonUsernameCharRe = regexp.MustCompile(`[^a-zA-Z0-9_]+`)

func sanitizeOAuthUsernameBase(ident *oauthIdentity) string {
	raw := ident.Login
	if raw == "" {
		raw, _, _ = strings.Cut(ident.Email, "@")
	}
	base := nonUsernameCharRe.ReplaceAllString(raw, "_")
	base = strings.Trim(base, "_")
	if len(base) < 3 {
		base = "user"
	}
	if len(base) > 22 {
		base = base[:22]
	}
	return base
}

func (h *AccountExtrasHandler) linkOrCreateOAuthUser(ctx context.Context, provider string, ident *oauthIdentity) (*oauthUserRow, int, error) {
	var u oauthUserRow
	err := h.db.QueryRowContext(ctx, `
		SELECT u.id, u.username, COALESCE(u.is_active, FALSE), COALESCE(u.is_staff, FALSE),
		       COALESCE(u.is_superuser, FALSE), COALESCE(u.mfa_enabled, FALSE)
		FROM oauth_accounts oa
		JOIN users u ON u.id = oa.user_id
		WHERE oa.provider = $1 AND oa.provider_user_id = $2
	`, provider, ident.ProviderUserID).Scan(&u.ID, &u.Username, &u.IsActive, &u.IsStaff, &u.IsSuperuser, &u.MFAEnabled)
	if err == nil {
		return &u, 0, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, fiber.StatusInternalServerError, errors.New("failed to look up oauth account")
	}

	// No existing link: match verified email against an existing user.
	err = h.db.QueryRowContext(ctx, `
		SELECT id, username, COALESCE(is_active, FALSE), COALESCE(is_staff, FALSE),
		       COALESCE(is_superuser, FALSE), COALESCE(mfa_enabled, FALSE)
		FROM users
		WHERE LOWER(email) = LOWER($1)
	`, ident.Email).Scan(&u.ID, &u.Username, &u.IsActive, &u.IsStaff, &u.IsSuperuser, &u.MFAEnabled)
	if err == nil {
		res, insErr := h.db.ExecContext(ctx, `
			INSERT INTO oauth_accounts (user_id, provider, provider_user_id, email)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (provider, provider_user_id) DO NOTHING
		`, u.ID, provider, ident.ProviderUserID, ident.Email)
		if insErr != nil {
			return nil, fiber.StatusInternalServerError, errors.New("failed to link oauth account")
		}
		if n, _ := res.RowsAffected(); n == 0 {
			var existingUID int32
			if qErr := h.db.QueryRowContext(ctx, `
				SELECT user_id FROM oauth_accounts WHERE provider = $1 AND provider_user_id = $2
			`, provider, ident.ProviderUserID).Scan(&existingUID); qErr != nil || existingUID != u.ID {
				return nil, fiber.StatusConflict, errors.New("oauth account already linked to another user")
			}
		}
		return &u, 0, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, fiber.StatusInternalServerError, errors.New("failed to look up user by email")
	}

	// Create a brand new user account with a verified email and unusable random password.
	var randPwd [32]byte
	if _, err := rand.Read(randPwd[:]); err != nil {
		return nil, fiber.StatusInternalServerError, errors.New("failed to generate placeholder password")
	}
	pwHash, err := auth.HashPassword(hex.EncodeToString(randPwd[:]))
	if err != nil {
		return nil, fiber.StatusInternalServerError, errors.New("failed to hash placeholder password")
	}
	base := sanitizeOAuthUsernameBase(ident)
	displayName := ident.DisplayName
	if displayName == "" {
		displayName = base
	}
	var created oauthUserRow
	for attempt := 0; attempt < 5; attempt++ {
		candidate := base
		if attempt > 0 {
			var suffix [3]byte
			_, _ = rand.Read(suffix[:])
			candidate = base + "_" + hex.EncodeToString(suffix[:])
		}
		err = h.db.QueryRowContext(ctx, `
			INSERT INTO users (username, email, password_hash, display_name, email_verified, is_active)
			VALUES ($1, $2, $3, $4, TRUE, TRUE)
			RETURNING id, username, COALESCE(is_active, TRUE), COALESCE(is_staff, FALSE),
			          COALESCE(is_superuser, FALSE), COALESCE(mfa_enabled, FALSE)
		`, candidate, ident.Email, pwHash, displayName).Scan(
			&created.ID, &created.Username, &created.IsActive, &created.IsStaff, &created.IsSuperuser, &created.MFAEnabled,
		)
		if err == nil {
			break
		}
	}
	if err != nil {
		return nil, fiber.StatusConflict, errors.New("failed to create user account for oauth login")
	}
	if _, err := h.db.ExecContext(ctx, `
		INSERT INTO oauth_accounts (user_id, provider, provider_user_id, email)
		VALUES ($1, $2, $3, $4)
	`, created.ID, provider, ident.ProviderUserID, ident.Email); err != nil {
		return nil, fiber.StatusInternalServerError, errors.New("failed to persist oauth account link")
	}
	return &created, 0, nil
}

// OAuthCallback completes OAuth2 Authorization Code + PKCE S256 login.
// GET /api/v1/auth/oauth/:provider/callback
func (h *AccountExtrasHandler) OAuthCallback(c *fiber.Ctx) error {
	provider := strings.ToLower(c.Params("provider"))
	cfg, ep, ok := h.oauthConfig(provider)
	if !ok {
		return fiber.NewError(fiber.StatusBadRequest, "unsupported oauth provider")
	}
	if cfg.ClientID == "" || cfg.ClientSecret == "" {
		return fiber.NewError(fiber.StatusServiceUnavailable, "oauth provider is not configured")
	}
	nonce := c.Cookies(oauthNonceCookie)
	// Clear one-time nonce cookie regardless of outcome.
	c.Cookie(&fiber.Cookie{
		Name:     oauthNonceCookie,
		Value:    "",
		HTTPOnly: true,
		Secure:   h.sessionCfg.Secure,
		SameSite: "Lax",
		Domain:   h.sessionCfg.Domain,
		MaxAge:   -1,
		Path:     "/",
	})
	if c.Query("error") != "" {
		return fiber.NewError(fiber.StatusUnauthorized, "oauth authorization denied")
	}
	state := c.Query("state")
	code := c.Query("code")
	if state == "" || code == "" {
		return fiber.NewError(fiber.StatusBadRequest, "missing state or code")
	}
	if nonce == "" {
		return fiber.NewError(fiber.StatusUnauthorized, "missing oauth nonce cookie")
	}
	if h.cache == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "oauth state store unavailable")
	}

	rec, err := h.consumeOAuthState(c.Context(), state)
	if err != nil || rec.Provider != provider || subtle.ConstantTimeCompare([]byte(rec.Nonce), []byte(nonce)) != 1 {
		return fiber.NewError(fiber.StatusUnauthorized, "invalid or expired oauth state")
	}

	accessToken, err := h.exchangeOAuthCode(c.Context(), cfg, ep, code, rec.Verifier, rec.RedirectURI)
	if err != nil {
		return fiber.NewError(fiber.StatusUnauthorized, err.Error())
	}
	ident, status, err := h.fetchOAuthIdentity(c.Context(), provider, ep, accessToken)
	if err != nil {
		return fiber.NewError(status, err.Error())
	}

	user, status, err := h.linkOrCreateOAuthUser(c.Context(), provider, ident)
	if err != nil {
		return fiber.NewError(status, err.Error())
	}
	if !user.IsActive {
		return fiber.NewError(fiber.StatusForbidden, "account is disabled")
	}

	// Never bypass MFA: issue a short-lived pending-MFA token and redirect.
	if user.MFAEnabled {
		var rawPending [32]byte
		if _, err := rand.Read(rawPending[:]); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to create mfa challenge")
		}
		pendingTok := base64.RawURLEncoding.EncodeToString(rawPending[:])
		payload, _ := json.Marshal(fiber.Map{
			"user_id":    user.ID,
			"username":   user.Username,
			"provider":   provider,
			"created_at": time.Now(),
		})
		if err := h.cache.Set(c.Context(), "pending-mfa:"+pendingTok, string(payload), pendingMFATTL); err != nil {
			return fiber.NewError(fiber.StatusServiceUnavailable, "failed to store mfa challenge")
		}
		c.Cookie(&fiber.Cookie{
			Name:     pendingMFACookie,
			Value:    pendingTok,
			HTTPOnly: true,
			Secure:   h.sessionCfg.Secure,
			SameSite: "Lax",
			Domain:   h.sessionCfg.Domain,
			MaxAge:   int(pendingMFATTL.Seconds()),
			Path:     "/",
		})
		return c.Redirect("/login?mfa_required=1", fiber.StatusFound)
	}

	if h.sessions == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "session store unavailable")
	}
	sid, err := h.sessions.Create(c.Context(), auth.SessionData{
		UserID:      user.ID,
		Username:    user.Username,
		IsStaff:     user.IsStaff,
		IsSuperuser: user.IsSuperuser,
	})
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to create session")
	}
	c.Cookie(&fiber.Cookie{
		Name:     h.sessionCfg.CookieName,
		Value:    sid,
		HTTPOnly: true,
		Secure:   h.sessionCfg.Secure,
		SameSite: h.sessionCfg.SameSite,
		Domain:   h.sessionCfg.Domain,
		MaxAge:   int(h.sessions.TTL().Seconds()),
		Path:     "/",
	})
	return c.Redirect("/", fiber.StatusFound)
}

const (
	oauthMFARateLimit  = 10
	oauthMFARateWindow = 10 * time.Minute
)

// CompleteOAuthMFA finishes an OAuth login for an MFA-enabled account.
// POST /api/v1/auth/oauth/mfa
func (h *AccountExtrasHandler) CompleteOAuthMFA(c *fiber.Ctx) error {
	var req struct {
		Code string `json:"code"`
	}
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	code := strings.TrimSpace(req.Code)
	if code == "" {
		return fiber.NewError(fiber.StatusBadRequest, "mfa code is required")
	}
	if h.cache == nil || h.sessions == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "mfa completion store unavailable")
	}
	if allowed, _, err := h.cache.SlidingWindow(c.Context(), "oauth-mfa-ip:"+c.IP(), oauthMFARateLimit, oauthMFARateWindow); err == nil && !allowed {
		return fiber.NewError(fiber.StatusTooManyRequests, "too many mfa attempts, please try again later")
	}

	pendingTok := c.Cookies(pendingMFACookie)
	// Always clear the single-use pending-MFA cookie.
	c.Cookie(&fiber.Cookie{
		Name:     pendingMFACookie,
		Value:    "",
		HTTPOnly: true,
		Secure:   h.sessionCfg.Secure,
		SameSite: "Lax",
		Domain:   h.sessionCfg.Domain,
		MaxAge:   -1,
		Path:     "/",
	})
	if pendingTok == "" {
		return fiber.NewError(fiber.StatusUnauthorized, "missing pending mfa token")
	}

	raw, err := cache.GetDel(c.Context(), h.cache, "pending-mfa:"+pendingTok)
	if err != nil {
		return fiber.NewError(fiber.StatusUnauthorized, "invalid or expired pending mfa token")
	}
	var pending struct {
		UserID   int32  `json:"user_id"`
		Username string `json:"username"`
		Provider string `json:"provider"`
	}
	if err := json.Unmarshal([]byte(raw), &pending); err != nil || pending.UserID == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "invalid pending mfa payload")
	}

	user, err := h.repo.GetUserByID(c.Context(), pending.UserID)
	if err != nil {
		return fiber.NewError(fiber.StatusUnauthorized, "user not found")
	}
	if !derefB(user.IsActive) {
		return fiber.NewError(fiber.StatusForbidden, "account is disabled")
	}
	if !derefB(user.MfaEnabled) {
		return fiber.NewError(fiber.StatusUnauthorized, "mfa is not enabled for this account")
	}

	valid := user.TotpKey != nil && auth.VerifyTOTP(*user.TotpKey, code)
	if !valid && user.ScratchCodes != nil {
		if updated, ok := auth.UseScratchCode(*user.ScratchCodes, code); ok {
			valid = true
			if err := h.repo.UpdateUserMFA(c.Context(), repositories.UpdateUserMFAParams{
				ID:           user.ID,
				MfaEnabled:   user.MfaEnabled,
				TotpKey:      user.TotpKey,
				ScratchCodes: &updated,
			}); err != nil {
				return fiber.NewError(fiber.StatusInternalServerError, "failed to update scratch codes")
			}
		}
	}
	if !valid {
		return fiber.NewError(fiber.StatusUnauthorized, "invalid_totp")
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
	c.Cookie(&fiber.Cookie{
		Name:     h.sessionCfg.CookieName,
		Value:    sid,
		HTTPOnly: true,
		Secure:   h.sessionCfg.Secure,
		SameSite: h.sessionCfg.SameSite,
		Domain:   h.sessionCfg.Domain,
		MaxAge:   int(h.sessions.TTL().Seconds()),
		Path:     "/",
	})
	return c.JSON(fiber.Map{"message": "logged in", "username": user.Username})
}

// BeginLoginWebAuthn starts a server-verified WebAuthn assertion (Passkey login) ceremony.
// POST /api/v1/auth/login/webauthn/challenge
func (h *AccountExtrasHandler) BeginLoginWebAuthn(c *fiber.Ctx) error {
	if h.webauthn == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "webauthn verifier not configured")
	}
	if h.cache == nil || h.sessions == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "webauthn session store unavailable")
	}
	var req struct {
		Username string `json:"username"`
	}
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	username := strings.TrimSpace(req.Username)
	if username == "" {
		return fiber.NewError(fiber.StatusBadRequest, "username is required")
	}

	var uid int32
	var isActive *bool
	if err := h.db.QueryRowContext(c.Context(),
		`SELECT id, is_active FROM users WHERE username = $1`, username,
	).Scan(&uid, &isActive); err != nil {
		return fiber.NewError(fiber.StatusUnauthorized, "invalid username or no passkey registered")
	}
	if isActive == nil || !*isActive {
		return fiber.NewError(fiber.StatusForbidden, "account is disabled")
	}

	options, sessionData, err := h.webauthn.BeginAssertion(c.Context(), uid, username)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "no passkey available for this account")
	}

	var rawNonce [16]byte
	if _, err := rand.Read(rawNonce[:]); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to create challenge id")
	}
	challengeID := hex.EncodeToString(rawNonce[:])

	stored, err := json.Marshal(struct {
		UserID      int32  `json:"user_id"`
		Username    string `json:"username"`
		SessionData string `json:"session_data"`
	}{
		UserID:      uid,
		Username:    username,
		SessionData: base64.RawURLEncoding.EncodeToString(sessionData),
	})
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to encode webauthn challenge")
	}
	if err := h.cache.Set(c.Context(), "webauthn-login:"+challengeID, string(stored), 5*time.Minute); err != nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "failed to store webauthn session")
	}
	return c.JSON(fiber.Map{
		"options":      options,
		"challenge_id": challengeID,
		"ttl_seconds":  300,
	})
}

// FinishLoginWebAuthn verifies a Passkey assertion and establishes a session cookie.
// POST /api/v1/auth/login/webauthn
func (h *AccountExtrasHandler) FinishLoginWebAuthn(c *fiber.Ctx) error {
	if h.webauthn == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "webauthn verifier not configured")
	}
	if h.cache == nil || h.sessions == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "webauthn session store unavailable")
	}

	var envelope struct {
		ChallengeID string          `json:"challenge_id"`
		Credential  json.RawMessage `json:"credential"`
	}
	_ = json.Unmarshal(c.Body(), &envelope)
	challengeID := strings.TrimSpace(envelope.ChallengeID)
	credBody := envelope.Credential
	if challengeID == "" {
		challengeID = strings.TrimSpace(c.Query("challenge_id"))
		credBody = c.Body()
	}
	if challengeID == "" || len(credBody) == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "challenge_id and credential are required")
	}

	raw, err := cache.GetDel(c.Context(), h.cache, "webauthn-login:"+challengeID)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "missing or expired webauthn login challenge")
	}
	var saved struct {
		UserID      int32  `json:"user_id"`
		Username    string `json:"username"`
		SessionData string `json:"session_data"`
	}
	if err := json.Unmarshal([]byte(raw), &saved); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid stored webauthn challenge")
	}
	sessionData, err := base64.RawURLEncoding.DecodeString(saved.SessionData)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid stored webauthn session")
	}

	credID, newSignCount, err := h.webauthn.FinishAssertion(c.Context(), saved.UserID, sessionData, credBody)
	if err != nil {
		return fiber.NewError(fiber.StatusUnauthorized, "webauthn assertion verification failed")
	}

	user, err := h.repo.GetUserByID(c.Context(), saved.UserID)
	if err != nil || !derefB(user.IsActive) {
		return fiber.NewError(fiber.StatusForbidden, "account is disabled")
	}

	if _, err := h.db.ExecContext(c.Context(),
		`UPDATE webauthn_credentials SET sign_count = $1 WHERE user_id = $2 AND credential_id = $3`,
		newSignCount, saved.UserID, credID,
	); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to update passkey counter")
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
	c.Cookie(&fiber.Cookie{
		Name:     h.sessionCfg.CookieName,
		Value:    sid,
		HTTPOnly: true,
		Secure:   h.sessionCfg.Secure,
		SameSite: h.sessionCfg.SameSite,
		Domain:   h.sessionCfg.Domain,
		MaxAge:   int(h.sessions.TTL().Seconds()),
		Path:     "/",
	})
	return c.JSON(fiber.Map{"message": "logged in", "username": user.Username})
}

// ListWebAuthn serves GET /api/v1/auth/2fa/webauthn.
func (h *AccountExtrasHandler) ListWebAuthn(c *fiber.Ctx) error {
	rows, err := h.db.QueryContext(c.Context(), `
		SELECT id, name, sign_count, created_at FROM webauthn_credentials WHERE user_id = $1 ORDER BY created_at DESC
	`, middleware.UserID(c))
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to list passkeys")
	}
	defer rows.Close()
	creds := make([]fiber.Map, 0)
	for rows.Next() {
		var id, signCount int32
		var name string
		var created time.Time
		if rows.Scan(&id, &name, &signCount, &created) == nil {
			creds = append(creds, fiber.Map{"id": id, "name": name, "sign_count": signCount, "created_at": created})
		}
	}
	return c.JSON(fiber.Map{
		"credentials": creds,
		"available":   h.webauthn != nil,
	})
}

// WebAuthnChallenge starts a server-verified WebAuthn registration ceremony.
// POST /api/v1/auth/2fa/webauthn/challenge
func (h *AccountExtrasHandler) WebAuthnChallenge(c *fiber.Ctx) error {
	if h.webauthn == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "webauthn verifier not configured")
	}
	if h.cache == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "webauthn session store unavailable")
	}
	uid := middleware.UserID(c)
	options, sessionData, err := h.webauthn.BeginRegistration(c.Context(), uid, middleware.Username(c))
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to start webauthn registration")
	}
	if err := h.cache.Set(c.Context(), fmt.Sprintf("webauthn-reg:%d", uid), base64.RawURLEncoding.EncodeToString(sessionData), 5*time.Minute); err != nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "failed to store webauthn session")
	}
	return c.JSON(fiber.Map{"options": options, "ttl_seconds": 300})
}

// RegisterWebAuthn verifies and registers a passkey via the configured WebAuthnVerifier.
// POST /api/v1/auth/2fa/webauthn
func (h *AccountExtrasHandler) RegisterWebAuthn(c *fiber.Ctx) error {
	if h.webauthn == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "webauthn verifier not configured")
	}
	if h.cache == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "webauthn session store unavailable")
	}
	uid := middleware.UserID(c)
	key := fmt.Sprintf("webauthn-reg:%d", uid)
	rawSession, err := cache.GetDel(c.Context(), h.cache, key)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "missing or expired webauthn registration challenge")
	}
	sessionData, err := base64.RawURLEncoding.DecodeString(rawSession)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid stored webauthn session")
	}
	name := strings.TrimSpace(c.Query("name"))
	if name == "" {
		var meta struct {
			Name string `json:"name"`
		}
		_ = json.Unmarshal(c.Body(), &meta)
		name = strings.TrimSpace(meta.Name)
	}
	if name == "" {
		name = "Passkey"
	}
	if len(name) > 64 {
		name = name[:64]
	}

	credID, pubKey, signCount, err := h.webauthn.FinishRegistration(c.Context(), uid, sessionData, c.Body())
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "webauthn registration verification failed")
	}
	var id int32
	if err := h.db.QueryRowContext(c.Context(), `
		INSERT INTO webauthn_credentials (user_id, name, credential_id, public_key, sign_count)
		VALUES ($1, $2, $3, $4, $5) RETURNING id
	`, uid, name, credID, pubKey, signCount).Scan(&id); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to save passkey")
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"id": id, "name": name})
}

// DeleteWebAuthn removes a passkey (DELETE /api/v1/auth/2fa/webauthn/:id).
func (h *AccountExtrasHandler) DeleteWebAuthn(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid credential id")
	}
	res, err := h.db.ExecContext(c.Context(), `DELETE FROM webauthn_credentials WHERE id = $1 AND user_id = $2`, id, middleware.UserID(c))
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to delete passkey")
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fiber.NewError(fiber.StatusNotFound, "passkey not found")
	}
	return c.JSON(fiber.Map{"deleted": id})
}

// RegenerateScratchCodes verifies password and issues fresh 2FA recovery codes.
// POST /api/v1/auth/2fa/scratch-codes
func (h *AccountExtrasHandler) RegenerateScratchCodes(c *fiber.Ctx) error {
	var req struct {
		Password string `json:"password"`
	}
	if err := c.BodyParser(&req); err != nil || req.Password == "" {
		return fiber.NewError(fiber.StatusBadRequest, "password is required")
	}
	user, err := h.repo.GetUserByID(c.Context(), middleware.UserID(c))
	if err != nil {
		return fiber.NewError(fiber.StatusUnauthorized, "user not found")
	}
	if !auth.VerifyPassword(user.PasswordHash, req.Password) {
		return fiber.NewError(fiber.StatusUnauthorized, "invalid password")
	}
	codes, err := auth.GenerateScratchCodes()
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to generate scratch codes")
	}
	encoded := auth.EncodeScratchCodes(codes)
	if err := h.repo.UpdateUserMFA(c.Context(), repositories.UpdateUserMFAParams{
		ID:           user.ID,
		MfaEnabled:   user.MfaEnabled,
		TotpKey:      user.TotpKey,
		ScratchCodes: &encoded,
	}); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to save scratch codes")
	}
	return c.JSON(fiber.Map{"scratch_codes": codes})
}

type impersonationRecord struct {
	ActorID        int32     `json:"actor_id"`
	ActorUsername  string    `json:"actor_username"`
	TargetID       int32     `json:"target_id"`
	TargetUsername string    `json:"target_username"`
	Reason         string    `json:"reason"`
	ExpiresAt      time.Time `json:"expires_at"`
	OriginalSID    string    `json:"original_sid,omitempty"`
}

func impersonateKey(sid string) string       { return "impersonate:" + sid }
func impersonateMarkerKey(sid string) string { return "impersonate-marker:" + sid }

type cacheExpirer interface {
	Expire(ctx context.Context, k string, ttl time.Duration) error
}

// Impersonate lets a superuser assume a non-superuser account with mandatory
// reason and fail-closed audit logging.
// POST /api/v1/admin/impersonate/:username
func (h *AccountExtrasHandler) Impersonate(c *fiber.Ctx) error {
	var req struct {
		Reason string `json:"reason"`
	}
	_ = c.BodyParser(&req)
	reason := strings.TrimSpace(req.Reason)
	if len(reason) < impersonateMinWhy {
		return fiber.NewError(fiber.StatusBadRequest, fmt.Sprintf("reason must be at least %d characters", impersonateMinWhy))
	}
	if h.cache == nil || h.sessions == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "impersonation backing store unavailable")
	}

	// Disallow nested impersonation.
	originalSID := c.Cookies(h.sessionCfg.CookieName)
	if originalSID != "" {
		if _, err := h.cache.Get(c.Context(), impersonateKey(originalSID)); err == nil {
			return fiber.NewError(fiber.StatusForbidden, "cannot start nested impersonation session")
		}
		if _, err := h.cache.Get(c.Context(), impersonateMarkerKey(originalSID)); err == nil {
			return fiber.NewError(fiber.StatusForbidden, "cannot start nested impersonation session")
		}
	}

	target, err := h.repo.GetUserByUsername(c.Context(), c.Params("username"))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "target user not found")
	}
	actorID := middleware.UserID(c)
	actorUsername := middleware.Username(c)
	if target.ID == actorID {
		return fiber.NewError(fiber.StatusBadRequest, "cannot impersonate yourself")
	}
	if target.IsSuperuser != nil && *target.IsSuperuser {
		return fiber.NewError(fiber.StatusForbidden, "cannot impersonate another superuser")
	}
	if target.IsActive == nil || !*target.IsActive {
		return fiber.NewError(fiber.StatusForbidden, "cannot impersonate an inactive account")
	}

	// Fail closed: do NOT create session if audit log insert fails.
	if _, err := h.db.ExecContext(c.Context(), `
		INSERT INTO admin_audit_logs (actor_id, action, target_user_id, reason, ip)
		VALUES ($1, 'impersonate', $2, $3, $4)
	`, actorID, target.ID, reason, c.IP()); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to record impersonation audit log")
	}

	sid, err := h.sessions.Create(c.Context(), auth.SessionData{
		UserID:      target.ID,
		Username:    target.Username,
		IsStaff:     derefB(target.IsStaff),
		IsSuperuser: false,
	})
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to create impersonation session")
	}

	expiresAt := time.Now().Add(impersonateTTL)
	markerTTL := h.sessions.TTL() + impersonateTTL
	if markerTTL < 25*time.Hour {
		markerTTL = 25 * time.Hour
	}
	if err := h.cache.Set(c.Context(), impersonateMarkerKey(sid), strconv.FormatInt(expiresAt.Unix(), 10), markerTTL); err != nil {
		_ = h.sessions.Destroy(c.Context(), sid)
		return fiber.NewError(fiber.StatusInternalServerError, "failed to record impersonation expiry marker")
	}
	meta, _ := json.Marshal(impersonationRecord{
		ActorID:        actorID,
		ActorUsername:  actorUsername,
		TargetID:       target.ID,
		TargetUsername: target.Username,
		Reason:         reason,
		ExpiresAt:      expiresAt,
		OriginalSID:    originalSID,
	})
	if err := h.cache.Set(c.Context(), impersonateKey(sid), string(meta), impersonateTTL); err != nil {
		_ = h.cache.Del(c.Context(), impersonateMarkerKey(sid))
		_ = h.sessions.Destroy(c.Context(), sid)
		return fiber.NewError(fiber.StatusInternalServerError, "failed to record impersonation state")
	}
	if exp, ok := h.cache.(cacheExpirer); ok {
		_ = exp.Expire(c.Context(), "session:"+sid, impersonateTTL)
	}

	c.Cookie(&fiber.Cookie{
		Name:     h.sessionCfg.CookieName,
		Value:    sid,
		HTTPOnly: true,
		Secure:   h.sessionCfg.Secure,
		SameSite: h.sessionCfg.SameSite,
		Domain:   h.sessionCfg.Domain,
		MaxAge:   int(impersonateTTL.Seconds()),
		Path:     "/",
	})
	return c.JSON(fiber.Map{
		"impersonating":  target.Username,
		"actor_id":       actorID,
		"actor_username": actorUsername,
		"reason":         reason,
		"expires_at":     expiresAt,
		"ttl_seconds":    int(impersonateTTL.Seconds()),
	})
}

// ImpersonationStatus returns server-backed impersonation state for the current session.
// GET /api/v1/auth/impersonation
func (h *AccountExtrasHandler) ImpersonationStatus(c *fiber.Ctx) error {
	sid := c.Cookies(h.sessionCfg.CookieName)
	if sid == "" || h.cache == nil {
		return c.JSON(fiber.Map{"impersonating": false})
	}
	raw, err := h.cache.Get(c.Context(), impersonateKey(sid))
	if err != nil {
		return c.JSON(fiber.Map{"impersonating": false})
	}
	var rec impersonationRecord
	if err := json.Unmarshal([]byte(raw), &rec); err != nil || time.Now().Unix() >= rec.ExpiresAt.Unix() {
		_ = h.cache.Del(c.Context(), impersonateKey(sid))
		_ = h.cache.Del(c.Context(), impersonateMarkerKey(sid))
		if h.sessions != nil {
			_ = h.sessions.Destroy(c.Context(), sid)
		}
		return c.JSON(fiber.Map{"impersonating": false})
	}
	return c.JSON(fiber.Map{
		"impersonating":   true,
		"actor_id":        rec.ActorID,
		"actor_username":  rec.ActorUsername,
		"target_username": rec.TargetUsername,
		"reason":          rec.Reason,
		"expires_at":      rec.ExpiresAt,
	})
}

// StopImpersonate ends an active impersonation session and restores the original
// superuser session cookie if still valid.
// POST /api/v1/admin/impersonate/stop (NOTE: must NOT be behind RequireAdmin()).
func (h *AccountExtrasHandler) StopImpersonate(c *fiber.Ctx) error {
	sid := c.Cookies(h.sessionCfg.CookieName)
	if sid == "" || h.cache == nil {
		return fiber.NewError(fiber.StatusBadRequest, "not currently impersonating")
	}
	raw, err := h.cache.Get(c.Context(), impersonateKey(sid))
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "not currently impersonating")
	}
	var rec impersonationRecord
	if err := json.Unmarshal([]byte(raw), &rec); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid impersonation state")
	}

	_ = h.cache.Del(c.Context(), impersonateKey(sid))
	_ = h.cache.Del(c.Context(), impersonateMarkerKey(sid))
	if h.sessions != nil {
		_ = h.sessions.Destroy(c.Context(), sid)
	}
	if h.db != nil {
		_, _ = h.db.ExecContext(c.Context(), `
			INSERT INTO admin_audit_logs (actor_id, action, target_user_id, reason, ip)
			VALUES ($1, 'impersonate_stop', $2, $3, $4)
		`, rec.ActorID, rec.TargetID, rec.Reason, c.IP())
	}

	restored := false
	if rec.OriginalSID != "" && h.sessions != nil {
		if orig, err := h.sessions.Get(c.Context(), rec.OriginalSID); err == nil && orig.UserID == rec.ActorID {
			_, isNested := h.cache.Get(c.Context(), impersonateMarkerKey(rec.OriginalSID))
			if isNested != nil {
				actor, uErr := h.repo.GetUserByID(c.Context(), rec.ActorID)
				if uErr == nil && derefB(actor.IsActive) && derefB(actor.IsSuperuser) {
					c.Cookie(&fiber.Cookie{
						Name:     h.sessionCfg.CookieName,
						Value:    rec.OriginalSID,
						HTTPOnly: true,
						Secure:   h.sessionCfg.Secure,
						SameSite: h.sessionCfg.SameSite,
						Domain:   h.sessionCfg.Domain,
						MaxAge:   int(h.sessions.TTL().Seconds()),
						Path:     "/",
					})
					restored = true
				}
			}
		}
	}
	if !restored {
		c.Cookie(&fiber.Cookie{
			Name:     h.sessionCfg.CookieName,
			Value:    "",
			HTTPOnly: true,
			Secure:   h.sessionCfg.Secure,
			SameSite: h.sessionCfg.SameSite,
			Domain:   h.sessionCfg.Domain,
			MaxAge:   -1,
			Path:     "/",
		})
	}
	return c.JSON(fiber.Map{
		"stopped":  true,
		"restored": restored,
		"username": rec.ActorUsername,
	})
}

var safeExtRe = regexp.MustCompile(`^[a-zA-Z0-9]{1,10}$`)

func sanitizeSourceExt(raw string) string {
	ext := strings.TrimPrefix(strings.TrimSpace(raw), ".")
	if safeExtRe.MatchString(ext) {
		return strings.ToLower(ext)
	}
	return "txt"
}

// ExportData streams a rate-limited GDPR ZIP archive containing the caller's
// profile, comments, submissions metadata, and bounded source files.
// GET /api/v1/auth/export-data
func (h *AccountExtrasHandler) ExportData(c *fiber.Ctx) error {
	uid := middleware.UserID(c)
	if h.cache != nil {
		allowed, _, err := h.cache.SlidingWindow(c.Context(), fmt.Sprintf("gdpr-export:%d", uid), exportLimitPerHour, time.Hour)
		if err == nil && !allowed {
			return fiber.NewError(fiber.StatusTooManyRequests, "export rate limit exceeded (max 3 per hour)")
		}
	}
	user, err := h.repo.GetUserByID(c.Context(), uid)
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "user not found")
	}

	safeName := nonUsernameCharRe.ReplaceAllString(user.Username, "_")
	c.Set("Content-Type", "application/zip")
	c.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="user-%s-data.zip"`, safeName))
	c.Context().SetBodyStreamWriter(func(w *bufio.Writer) {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()

		zw := zip.NewWriter(w)
		var commentCount, submissionCount, sourceCount, sourceBytes int
		var truncated, truncatedByLimit, truncatedByFileSize, truncatedByTotalSize bool

		if fw, err := zw.Create("profile.json"); err == nil {
			_ = json.NewEncoder(fw).Encode(fiber.Map{
				"username":     user.Username,
				"email":        user.Email,
				"display_name": user.DisplayName,
				"about":        user.About,
				"created_at":   user.CreatedAt,
			})
		}
		if rows, err := h.db.QueryContext(ctx, `SELECT id, page, body, time FROM comments WHERE author_id = $1 ORDER BY id`, uid); err == nil {
			if fw, err := zw.Create("comments.json"); err == nil {
				list := make([]fiber.Map, 0)
				for rows.Next() {
					var id int32
					var page, body string
					var tm time.Time
					if rows.Scan(&id, &page, &body, &tm) == nil {
						list = append(list, fiber.Map{"id": id, "page": page, "body": body, "time": tm})
					}
				}
				commentCount = len(list)
				_ = json.NewEncoder(fw).Encode(list)
			}
			rows.Close()
		}
		if rows, err := h.db.QueryContext(ctx, `
			SELECT s.id, p.code, l.key, s.date, s.time, s.memory, s.points, s.status, s.result
			FROM submissions s
			JOIN problems p ON p.id = s.problem_id
			JOIN languages l ON l.id = s.language_id
			WHERE s.user_id = $1
			ORDER BY s.id
		`, uid); err == nil {
			if fw, err := zw.Create("submissions.json"); err == nil {
				list := make([]fiber.Map, 0)
				for rows.Next() {
					var id int32
					var problemCode, langKey, status string
					var dt time.Time
					var tm, mem, pts sql.NullFloat64
					var res sql.NullString
					if rows.Scan(&id, &problemCode, &langKey, &dt, &tm, &mem, &pts, &status, &res) == nil {
						item := fiber.Map{
							"id":       id,
							"problem":  problemCode,
							"language": langKey,
							"date":     dt,
							"status":   status,
						}
						if tm.Valid {
							item["time"] = tm.Float64
						}
						if mem.Valid {
							item["memory"] = mem.Float64
						}
						if pts.Valid {
							item["points"] = pts.Float64
						}
						if res.Valid {
							item["result"] = res.String
						}
						list = append(list, item)
					}
				}
				submissionCount = len(list)
				_ = json.NewEncoder(fw).Encode(list)
			}
			rows.Close()
		}
		if rows, err := h.db.QueryContext(ctx, `
			SELECT s.id, l.extension, ss.source
			FROM submissions s
			JOIN submission_sources ss ON ss.submission_id = s.id
			JOIN languages l ON l.id = s.language_id
			WHERE s.user_id = $1
			ORDER BY s.id DESC
			LIMIT $2
		`, uid, exportMaxSources+1); err == nil {
			for rows.Next() {
				var id int32
				var ext, src string
				if rows.Scan(&id, &ext, &src) != nil {
					continue
				}
				if sourceCount >= exportMaxSources {
					truncated = true
					truncatedByLimit = true
					break
				}
				if len(src) > exportMaxSourceSz {
					src = src[:exportMaxSourceSz]
					truncated = true
					truncatedByFileSize = true
				}
				if sourceBytes+len(src) > exportMaxTotalSz {
					truncated = true
					truncatedByTotalSize = true
					break
				}
				sourceBytes += len(src)
				sourceCount++
				name := fmt.Sprintf("sources/%d.%s", id, sanitizeSourceExt(ext))
				if fw, err := zw.Create(name); err == nil {
					_, _ = io.WriteString(fw, src)
				}
			}
			rows.Close()
		}
		if fw, err := zw.Create("manifest.json"); err == nil {
			_ = json.NewEncoder(fw).Encode(fiber.Map{
				"exported_at":             time.Now().UTC().Format(time.RFC3339),
				"comments_count":          commentCount,
				"submissions_count":       submissionCount,
				"sources_count":           sourceCount,
				"sources_bytes":           sourceBytes,
				"truncated":               truncated,
				"truncated_by_limit":      truncatedByLimit,
				"truncated_by_file_size":  truncatedByFileSize,
				"truncated_by_total_size": truncatedByTotalSize,
				"limits": fiber.Map{
					"max_sources":            exportMaxSources,
					"max_source_bytes":       exportMaxSourceSz,
					"max_total_source_bytes": exportMaxTotalSz,
				},
			})
		}
		_ = zw.Close()
		_ = w.Flush()
	})
	return nil
}

// UploadAvatar validates magic bytes (PNG/JPEG/WebP, max 2 MiB), sanitizes via
// the configured ImageProcessor (resize, EXIF strip, WebP), and stores under SHA-256 filename.
// POST /api/v1/users/:username/avatar
func (h *AccountExtrasHandler) UploadAvatar(c *fiber.Ctx) error {
	username := c.Params("username")
	if username != middleware.Username(c) && !middleware.IsStaff(c) {
		return fiber.NewError(fiber.StatusForbidden, "cannot change another user's avatar")
	}
	if h.imageProcessor == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "image processor not configured")
	}
	fh, err := c.FormFile("file")
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "missing multipart 'file'")
	}
	if fh.Size > 2*1024*1024 {
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, "avatar exceeds 2 MiB")
	}
	f, err := fh.Open()
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to read upload")
	}
	defer f.Close()
	buf := new(bytes.Buffer)
	if _, err := io.Copy(buf, io.LimitReader(f, 2*1024*1024+1)); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to buffer upload")
	}
	if buf.Len() > 2*1024*1024 {
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, "avatar exceeds 2 MiB")
	}
	data := buf.Bytes()
	if detectImageExt(data, false) == "" {
		return fiber.NewError(fiber.StatusBadRequest, "unsupported image format (PNG/JPEG/WebP only)")
	}
	processed, ext, err := h.imageProcessor(c.Context(), data, avatarMaxDim)
	if err != nil || len(processed) == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "failed to process avatar image")
	}
	ext = strings.ToLower(strings.TrimSpace(ext))
	if ext != "" && !strings.HasPrefix(ext, ".") {
		ext = "." + ext
	}
	if ext != ".webp" && ext != ".png" && ext != ".jpg" {
		return fiber.NewError(fiber.StatusInternalServerError, "image processor returned unsupported extension")
	}
	sum := sha256.Sum256(processed)
	filename := hex.EncodeToString(sum[:]) + ext
	dir := filepath.Join(h.uploadDir, "avatars")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to prepare avatar dir")
	}
	dst := filepath.Join(dir, filename)
	if _, err := os.Stat(dst); os.IsNotExist(err) {
		if err := os.WriteFile(dst, processed, 0o644); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to save avatar")
		}
	}
	avatarURL := "/api/v1/uploads/avatars/" + filename
	if _, err := h.db.ExecContext(c.Context(), `UPDATE users SET avatar_url = $1, updated_at = NOW() WHERE username = $2`, avatarURL, username); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to update avatar url")
	}
	cache.Invalidate(c.Context(), h.cache, cache.KeyUserProfile(username))
	return c.JSON(fiber.Map{"avatar_url": avatarURL})
}

func detectImageExt(data []byte, allowGIF bool) string {
	mime := http.DetectContentType(data)
	switch mime {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	case "image/gif":
		if allowGIF {
			return ".gif"
		}
	}
	return ""
}

package middleware

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	pathpkg "path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"

	"vnoj-refresh/internal/cache"
	"vnoj-refresh/internal/repositories"
	"vnoj-refresh/pkg/auth"
)

// Locals keys for the authenticated principal.
const (
	LocalUserID          = "user_id"
	LocalUsername        = "username"
	LocalIsStaff         = "is_staff"
	LocalIsSuperuser     = "is_superuser"
	LocalUser            = "auth_user"
	LocalAuthResolved    = "auth_resolved"
	LocalAuthKind        = "auth_kind"
	LocalTokenScopes     = "token_scopes"
	LocalAuthScopeDenied = "auth_scope_denied"
)

// Auth kind values stored in LocalAuthKind.
const (
	AuthKindSession  = "session"
	AuthKindJWT      = "jwt"
	AuthKindAPIToken = "api_token"
)

const lastUsedQueueSize = 128

type lastUsedJob struct {
	db      *sql.DB
	tokenID int32
}

var (
	lastUsedOnce      sync.Once
	lastUsedCh        chan lastUsedJob
	submitAbortPathRe = regexp.MustCompile(`^/api/v1/submissions/[0-9]+/abort$`)
)

func enqueueLastUsedUpdate(db *sql.DB, tokenID int32) {
	if db == nil {
		return
	}
	lastUsedOnce.Do(func() {
		lastUsedCh = make(chan lastUsedJob, lastUsedQueueSize)
		go func() {
			for job := range lastUsedCh {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				_, _ = job.db.ExecContext(ctx, `
					UPDATE api_tokens SET last_used_at = NOW()
					WHERE id = $1 AND (last_used_at IS NULL OR last_used_at < NOW() - INTERVAL '5 minutes')
				`, job.tokenID)
				cancel()
			}
		}()
	})
	select {
	case lastUsedCh <- lastUsedJob{db: db, tokenID: tokenID}:
	default:
		// Drop updates when saturated so bursts cannot block auth or grow goroutines.
	}
}

// ParseAPITokenScopes extracts allowed API token scopes ("read", "submit") from
// a comma-separated string. Unknown scopes are ignored (default-deny).
func ParseAPITokenScopes(raw string) map[string]bool {
	scopes := make(map[string]bool)
	for _, part := range strings.Split(raw, ",") {
		switch strings.ToLower(strings.TrimSpace(part)) {
		case "read":
			scopes["read"] = true
		case "submit":
			scopes["submit"] = true
		}
	}
	return scopes
}

// ValidateAPITokenScopes validates and canonicalizes a requested scope list for
// Personal API Tokens. Empty input defaults to "read,submit".
func ValidateAPITokenScopes(raw string) (string, map[string]bool, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "read,submit", map[string]bool{"read": true, "submit": true}, nil
	}
	scopes := make(map[string]bool)
	for _, part := range strings.Split(trimmed, ",") {
		s := strings.ToLower(strings.TrimSpace(part))
		switch s {
		case "":
			continue
		case "read", "submit":
			scopes[s] = true
		default:
			return "", nil, fmt.Errorf("invalid scope %q: allowed values are read, submit", s)
		}
	}
	if len(scopes) == 0 {
		return "", nil, fmt.Errorf("at least one valid scope is required (read, submit)")
	}
	ordered := make([]string, 0, 2)
	if scopes["read"] {
		ordered = append(ordered, "read")
	}
	if scopes["submit"] {
		ordered = append(ordered, "submit")
	}
	return strings.Join(ordered, ","), scopes, nil
}

// APIAuthScopeAllowed enforces default-deny scope rules for Personal API Tokens.
func APIAuthScopeAllowed(method, rawPath string, scopes map[string]bool) bool {
	if len(scopes) == 0 {
		return false
	}
	method = strings.ToUpper(strings.TrimSpace(method))
	if rawPath == "" || strings.Contains(rawPath, "..") || strings.Contains(rawPath, `\`) {
		return false
	}
	clean := pathpkg.Clean(rawPath)
	if !strings.HasPrefix(clean, "/api/v1/") {
		return false
	}

	if scopes["submit"] && method == fiber.MethodPost {
		if clean == "/api/v1/submit" || submitAbortPathRe.MatchString(clean) {
			return true
		}
	}

	if scopes["read"] && (method == fiber.MethodGet || method == fiber.MethodHead) {
		if isDisallowedAPITokenReadPath(clean) {
			return false
		}
		if clean == "/api/v1/auth/me" || clean == "/api/v1/contributors" || clean == "/api/v1/contests.ics" {
			return true
		}
		readPrefixes := []string{
			"/api/v1/problems",
			"/api/v1/contests",
			"/api/v1/submissions",
			"/api/v1/tags",
			"/api/v1/tag-groups",
			"/api/v1/languages",
			"/api/v1/users",
			"/api/v1/organizations",
			"/api/v1/judges",
			"/api/v1/posts",
			"/api/v1/comments",
			"/api/v1/licenses",
			"/api/v1/pages",
		}
		for _, prefix := range readPrefixes {
			if clean == prefix || strings.HasPrefix(clean, prefix+"/") {
				return true
			}
		}
	}

	return false
}

func isDisallowedAPITokenReadPath(clean string) bool {
	if clean == "/api/v1/judges/status" {
		return true
	}
	if strings.HasPrefix(clean, "/api/v1/problems/") {
		rest := strings.TrimPrefix(clean, "/api/v1/problems/")
		if idx := strings.IndexByte(rest, '/'); idx >= 0 {
			sub := rest[idx:]
			if sub == "/package" || sub == "/testdata" || strings.HasPrefix(sub, "/testdata/") {
				return true
			}
		}
	}
	if strings.HasPrefix(clean, "/api/v1/contests/") {
		rest := strings.TrimPrefix(clean, "/api/v1/contests/")
		if idx := strings.IndexByte(rest, '/'); idx >= 0 {
			sub := rest[idx:]
			if sub == "/participations" || sub == "/plagiarism" || strings.HasPrefix(sub, "/plagiarism/") || sub == "/export" {
				return true
			}
		}
	}
	if strings.HasPrefix(clean, "/api/v1/organizations/") {
		rest := strings.TrimPrefix(clean, "/api/v1/organizations/")
		if idx := strings.IndexByte(rest, '/'); idx >= 0 {
			sub := rest[idx:]
			if sub == "/requests" || strings.HasPrefix(sub, "/requests/") {
				return true
			}
		}
	}
	if strings.HasPrefix(clean, "/api/v1/submissions/") {
		rest := strings.TrimPrefix(clean, "/api/v1/submissions/")
		if rest == "diff" || strings.HasSuffix(rest, "/download") {
			return true
		}
	}
	return false
}

// Authenticator resolves a request to a user via JWT Bearer token or session cookie.
type Authenticator struct {
	jwt        *auth.JWTManager
	sessions   *auth.SessionStore
	cookieName string
	repo       *repositories.Queries
	db         *sql.DB
	cache      cache.Store
}

func NewAuthenticator(jwtManager *auth.JWTManager, sessions *auth.SessionStore, cookieName string, repo *repositories.Queries) *Authenticator {
	return &Authenticator{jwt: jwtManager, sessions: sessions, cookieName: cookieName, repo: repo}
}

// SetDB enables SHA-256 Personal API Token ("vnoj_...") authentication.
func (a *Authenticator) SetDB(db *sql.DB) {
	a.db = db
}

// SetCache enables server-side enforcement of short-lived impersonation session expiry.
func (a *Authenticator) SetCache(store cache.Store) {
	a.cache = store
}

// resolve populates locals if credentials are present and valid. It does not
// reject anonymous requests — RequireAuth does that.
func (a *Authenticator) resolve(c *fiber.Ctx) bool {
	if resolved, ok := c.Locals(LocalAuthResolved).(bool); ok && resolved {
		return UserID(c) != 0
	}

	if header := c.Get(fiber.HeaderAuthorization); strings.HasPrefix(header, "Bearer ") {
		token := strings.TrimPrefix(header, "Bearer ")
		if strings.HasPrefix(token, "vnoj_") {
			if a.db == nil {
				c.Locals(LocalAuthResolved, true)
				return false
			}
			sum := sha256.Sum256([]byte(token))
			hashHex := hex.EncodeToString(sum[:])
			var userID int32
			var tokenID int32
			var rawScopes sql.NullString
			err := a.db.QueryRowContext(c.Context(), `
				SELECT user_id, id, scopes FROM api_tokens
				WHERE token_hash = $1 AND (expires_at IS NULL OR expires_at > NOW())
			`, hashHex).Scan(&userID, &tokenID, &rawScopes)
			if err == nil {
				enqueueLastUsedUpdate(a.db, tokenID)
				scopes := ParseAPITokenScopes(rawScopes.String)
				c.Locals(LocalAuthKind, AuthKindAPIToken)
				c.Locals(LocalTokenScopes, scopes)
				if !APIAuthScopeAllowed(c.Method(), c.Path(), scopes) {
					c.Locals(LocalAuthScopeDenied, true)
					c.Locals(LocalAuthResolved, true)
					return false
				}
				c.Locals(LocalUserID, userID)
				return a.refreshPrincipal(c)
			}
			c.Locals(LocalAuthResolved, true)
			return false
		}
		claims, err := a.jwt.Parse(token, auth.TokenAccess)
		if err == nil {
			c.Locals(LocalAuthKind, AuthKindJWT)
			c.Locals(LocalUserID, claims.UserID)
			c.Locals(LocalUsername, claims.Username)
			c.Locals(LocalIsStaff, claims.IsStaff)
			c.Locals(LocalIsSuperuser, claims.IsSuperuser)
			return a.refreshPrincipal(c)
		}
		c.Locals(LocalAuthResolved, true)
		return false
	}

	sid := c.Cookies(a.cookieName)
	if sid == "" {
		c.Locals(LocalAuthResolved, true)
		return false
	}
	data, err := a.sessions.Get(c.Context(), sid)
	if err != nil {
		c.Locals(LocalAuthResolved, true)
		return false
	}
	// Enforce server-side hard expiry on impersonation sessions and never slide their TTL.
	isImpersonated := false
	if a.cache != nil {
		if rawExp, mErr := a.cache.Get(c.Context(), "impersonate-marker:"+sid); mErr == nil {
			isImpersonated = true
			expUnix, pErr := strconv.ParseInt(rawExp, 10, 64)
			if pErr != nil || time.Now().Unix() >= expUnix {
				_ = a.sessions.Destroy(c.Context(), sid)
				_ = a.cache.Del(c.Context(), "impersonate-marker:"+sid)
				_ = a.cache.Del(c.Context(), "impersonate:"+sid)
				c.Locals(LocalAuthResolved, true)
				return false
			}
		}
	}
	if !isImpersonated {
		_ = a.sessions.Touch(c.Context(), sid)
	}
	c.Locals(LocalAuthKind, AuthKindSession)
	c.Locals(LocalUserID, data.UserID)
	c.Locals(LocalUsername, data.Username)
	c.Locals(LocalIsStaff, data.IsStaff)
	c.Locals(LocalIsSuperuser, data.IsSuperuser)
	return a.refreshPrincipal(c)
}

// refreshPrincipal makes account locks and role changes effective immediately
// instead of trusting role flags cached in a long-lived session or JWT.
func (a *Authenticator) refreshPrincipal(c *fiber.Ctx) bool {
	user, err := a.repo.GetUserByID(c.Context(), UserID(c))
	if err != nil || user.IsActive == nil || !*user.IsActive {
		c.Locals(LocalUserID, nil)
		c.Locals(LocalUsername, nil)
		c.Locals(LocalIsStaff, nil)
		c.Locals(LocalIsSuperuser, nil)
		c.Locals(LocalUser, nil)
		c.Locals(LocalAuthResolved, true)
		return false
	}
	c.Locals(LocalUsername, user.Username)
	c.Locals(LocalIsStaff, user.IsStaff != nil && *user.IsStaff)
	c.Locals(LocalIsSuperuser, user.IsSuperuser != nil && *user.IsSuperuser)
	c.Locals(LocalUser, &user)
	c.Locals(LocalAuthResolved, true)
	return true
}

// Optional attaches user info when present, but always continues.
func (a *Authenticator) Optional() fiber.Handler {
	return func(c *fiber.Ctx) error {
		a.resolve(c)
		return c.Next()
	}
}

func (a *Authenticator) checkAPITokenScope(c *fiber.Ctx) error {
	if !IsAPIToken(c) {
		return nil
	}
	if denied, _ := c.Locals(LocalAuthScopeDenied).(bool); denied || !APIAuthScopeAllowed(c.Method(), c.Path(), TokenScopes(c)) {
		return fiber.NewError(fiber.StatusForbidden, "api token scope does not permit this action")
	}
	return nil
}

func (a *Authenticator) RequireAuth() fiber.Handler {
	return func(c *fiber.Ctx) error {
		ok := a.resolve(c)
		if err := a.checkAPITokenScope(c); err != nil {
			return err
		}
		if !ok {
			return fiber.NewError(fiber.StatusUnauthorized, "authentication required")
		}
		return c.Next()
	}
}

// RequireScope enforces that API token callers possess the specified scope
// (and pass default-deny route checks). Session and JWT callers pass through.
func (a *Authenticator) RequireScope(scope string) fiber.Handler {
	normalized := strings.ToLower(strings.TrimSpace(scope))
	return func(c *fiber.Ctx) error {
		ok := a.resolve(c)
		if IsAPIToken(c) {
			if err := a.checkAPITokenScope(c); err != nil {
				return err
			}
			if !TokenScopes(c)[normalized] {
				return fiber.NewError(fiber.StatusForbidden, "api token missing required scope")
			}
		}
		if !ok {
			return fiber.NewError(fiber.StatusUnauthorized, "authentication required")
		}
		return c.Next()
	}
}

func (a *Authenticator) RequireStaff() fiber.Handler {
	return func(c *fiber.Ctx) error {
		ok := a.resolve(c)
		if IsAPIToken(c) {
			return fiber.NewError(fiber.StatusForbidden, "api tokens cannot access staff endpoints")
		}
		if !ok {
			return fiber.NewError(fiber.StatusUnauthorized, "authentication required")
		}
		if !IsStaff(c) {
			return fiber.NewError(fiber.StatusForbidden, "staff access required")
		}
		return c.Next()
	}
}

func (a *Authenticator) RequireAdmin() fiber.Handler {
	return func(c *fiber.Ctx) error {
		ok := a.resolve(c)
		if IsAPIToken(c) {
			return fiber.NewError(fiber.StatusForbidden, "api tokens cannot access admin endpoints")
		}
		if !ok {
			return fiber.NewError(fiber.StatusUnauthorized, "authentication required")
		}
		if !IsSuperuser(c) {
			return fiber.NewError(fiber.StatusForbidden, "admin access required")
		}
		return c.Next()
	}
}

// AuthKind returns "session", "jwt", "api_token", or "" for anonymous requests.
func AuthKind(c *fiber.Ctx) string {
	if v, ok := c.Locals(LocalAuthKind).(string); ok {
		return v
	}
	return ""
}

// IsAPIToken reports whether the request presented a valid Personal API Token.
func IsAPIToken(c *fiber.Ctx) bool {
	return AuthKind(c) == AuthKindAPIToken
}

// TokenScopes returns the parsed scope map for API token callers, or nil.
func TokenScopes(c *fiber.Ctx) map[string]bool {
	if v, ok := c.Locals(LocalTokenScopes).(map[string]bool); ok {
		return v
	}
	return nil
}

// UserID returns the authenticated user's ID, or 0 for anonymous requests.
func UserID(c *fiber.Ctx) int32 {
	if v, ok := c.Locals(LocalUserID).(int32); ok {
		return v
	}
	return 0
}

func Username(c *fiber.Ctx) string {
	if v, ok := c.Locals(LocalUsername).(string); ok {
		return v
	}
	return ""
}

// IsStaff is true for staff and superusers.
func IsStaff(c *fiber.Ctx) bool {
	if v, ok := c.Locals(LocalIsStaff).(bool); ok && v {
		return true
	}
	return IsSuperuser(c)
}

func IsSuperuser(c *fiber.Ctx) bool {
	v, ok := c.Locals(LocalIsSuperuser).(bool)
	return ok && v
}

package handlers

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"github.com/gofiber/fiber/v2"

	"vnoj-refresh/internal/cache"
	"vnoj-refresh/internal/handlers/middleware"
	"vnoj-refresh/internal/repositories"
	"vnoj-refresh/pkg/auth"
	"vnoj-refresh/pkg/config"
)

type fakeSessionStore struct {
	mu       sync.Mutex
	sessions map[string]auth.SessionData
	seq      int
	ttl      time.Duration
}

func newFakeSessionStore(ttl time.Duration) *fakeSessionStore {
	return &fakeSessionStore{sessions: make(map[string]auth.SessionData), ttl: ttl}
}

func (s *fakeSessionStore) Create(_ context.Context, data auth.SessionData) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	id := "sid-" + strings.Repeat("a", 8) + "-" + string(rune('0'+s.seq))
	s.sessions[id] = data
	return id, nil
}

func (s *fakeSessionStore) Get(_ context.Context, id string) (*auth.SessionData, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.sessions[id]
	if !ok {
		return nil, auth.ErrSessionNotFound
	}
	return &d, nil
}

func (s *fakeSessionStore) Destroy(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, id)
	return nil
}

func (s *fakeSessionStore) TTL() time.Duration { return s.ttl }

func (s *fakeSessionStore) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sessions)
}

// --- Offline sql/driver fake for AccountExtrasHandler tests ---

type accountFakeDB struct {
	mu             sync.Mutex
	auditErr       error
	auditInserts   []string
	tokensInserted []string
	usersByName    map[string]testUser
	usersByID      map[int32]testUser
	oauthLinks     map[string]int32 // "provider:sub" -> userID
	avatarUpdates  map[string]string
	nextUserID     int32
	nextTokenID    int32
}

type testUser struct {
	id           int32
	username     string
	email        string
	isActive     bool
	isStaff      bool
	isSuperuser  bool
	mfaEnabled   bool
	totpKey      string
	scratchCodes string
}

func newAccountFakeDB() *accountFakeDB {
	return &accountFakeDB{
		usersByName:   make(map[string]testUser),
		usersByID:     make(map[int32]testUser),
		oauthLinks:    make(map[string]int32),
		avatarUpdates: make(map[string]string),
		nextUserID:    10,
		nextTokenID:   1,
	}
}

func (d *accountFakeDB) addUser(u testUser) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.usersByName[u.username] = u
	d.usersByID[u.id] = u
}

func (d *accountFakeDB) Connect(context.Context) (driver.Conn, error) {
	return &accountFakeConn{db: d}, nil
}
func (d *accountFakeDB) Driver() driver.Driver { return nil }

type accountFakeConn struct{ db *accountFakeDB }

func (c *accountFakeConn) Prepare(string) (driver.Stmt, error) { return nil, driver.ErrSkip }
func (c *accountFakeConn) Close() error                        { return nil }
func (c *accountFakeConn) Begin() (driver.Tx, error)           { return nil, driver.ErrSkip }

func (c *accountFakeConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	c.db.mu.Lock()
	defer c.db.mu.Unlock()

	switch {
	case strings.Contains(query, "INSERT INTO admin_audit_logs"):
		if c.db.auditErr != nil {
			return nil, c.db.auditErr
		}
		action := "impersonate"
		if strings.Contains(query, "'impersonate_stop'") {
			action = "impersonate_stop"
		}
		c.db.auditInserts = append(c.db.auditInserts, action)
		return driver.RowsAffected(1), nil

	case strings.Contains(query, "INSERT INTO oauth_accounts"):
		uid := int32(args[0].Value.(int64))
		prov := args[1].Value.(string)
		sub := args[2].Value.(string)
		key := prov + ":" + sub
		if _, exists := c.db.oauthLinks[key]; exists {
			return driver.RowsAffected(0), nil
		}
		c.db.oauthLinks[key] = uid
		return driver.RowsAffected(1), nil

	case strings.Contains(query, "UPDATE users SET avatar_url"):
		url := args[0].Value.(string)
		username := args[1].Value.(string)
		c.db.avatarUpdates[username] = url
		return driver.RowsAffected(1), nil

	default:
		return driver.RowsAffected(1), nil
	}
}

func userRowValues(u testUser) []driver.Value {
	now := time.Now()
	var totp, scratch any
	if u.totpKey != "" {
		totp = u.totpKey
	}
	if u.scratchCodes != "" {
		scratch = u.scratchCodes
	}
	return []driver.Value{
		int64(u.id), u.username, u.email, "hash", u.username, "",
		"UTC", "PY3", "github", "light", "auto",
		u.isActive, u.isStaff, u.isSuperuser, false, float64(0),
		float64(0), int64(0), nil, nil,
		nil, nil, nil, u.mfaEnabled, totp,
		scratch, nil, now, now,
		nil, nil, nil, true,
	}
}

var userCols = []string{
	"id", "username", "email", "password_hash", "display_name", "about",
	"timezone", "language_id", "ace_theme", "site_theme", "math_engine",
	"is_active", "is_staff", "is_superuser", "is_unlisted", "points",
	"performance_points", "problem_count", "rating", "max_rating",
	"current_contest_id", "ip", "last_access", "mfa_enabled", "totp_key",
	"scratch_codes", "avatar_url", "created_at", "updated_at",
	"ban_reason", "banned_at", "banned_by", "email_verified",
}

func (c *accountFakeConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.db.mu.Lock()
	defer c.db.mu.Unlock()

	switch {
	case strings.Contains(query, "INSERT INTO api_tokens"):
		scopes := args[4].Value.(string)
		c.db.tokensInserted = append(c.db.tokensInserted, scopes)
		id := c.db.nextTokenID
		c.db.nextTokenID++
		return &simpleRows{cols: []string{"id"}, data: [][]driver.Value{{int64(id)}}}, nil

	case strings.Contains(query, "FROM oauth_accounts oa"):
		prov := args[0].Value.(string)
		sub := args[1].Value.(string)
		uid, ok := c.db.oauthLinks[prov+":"+sub]
		if !ok {
			return nil, sql.ErrNoRows
		}
		u := c.db.usersByID[uid]
		return &simpleRows{
			cols: []string{"id", "username", "is_active", "is_staff", "is_superuser", "mfa_enabled"},
			data: [][]driver.Value{{int64(u.id), u.username, u.isActive, u.isStaff, u.isSuperuser, u.mfaEnabled}},
		}, nil

	case strings.Contains(query, "WHERE LOWER(email) = LOWER($1)"):
		email := strings.ToLower(args[0].Value.(string))
		for _, u := range c.db.usersByID {
			if strings.ToLower(u.email) == email {
				return &simpleRows{
					cols: []string{"id", "username", "is_active", "is_staff", "is_superuser", "mfa_enabled"},
					data: [][]driver.Value{{int64(u.id), u.username, u.isActive, u.isStaff, u.isSuperuser, u.mfaEnabled}},
				}, nil
			}
		}
		return nil, sql.ErrNoRows

	case strings.Contains(query, "INSERT INTO users"):
		username := args[0].Value.(string)
		email := args[1].Value.(string)
		id := c.db.nextUserID
		c.db.nextUserID++
		u := testUser{id: id, username: username, email: email, isActive: true}
		c.db.usersByID[id] = u
		c.db.usersByName[username] = u
		return &simpleRows{
			cols: []string{"id", "username", "is_active", "is_staff", "is_superuser", "mfa_enabled"},
			data: [][]driver.Value{{int64(u.id), u.username, true, false, false, false}},
		}, nil

	case strings.Contains(query, "FROM users WHERE username = $1"):
		name := args[0].Value.(string)
		u, ok := c.db.usersByName[name]
		if !ok {
			return nil, sql.ErrNoRows
		}
		return &simpleRows{cols: userCols, data: [][]driver.Value{userRowValues(u)}}, nil

	case strings.Contains(query, "FROM users WHERE id = $1"):
		id := int32(args[0].Value.(int64))
		u, ok := c.db.usersByID[id]
		if !ok {
			return nil, sql.ErrNoRows
		}
		return &simpleRows{cols: userCols, data: [][]driver.Value{userRowValues(u)}}, nil

	case strings.Contains(query, "FROM comments WHERE author_id"):
		return &simpleRows{
			cols: []string{"id", "page", "body", "time"},
			data: [][]driver.Value{{int64(1), "problem:aplusb", "hello", time.Now()}},
		}, nil

	case strings.Contains(query, "FROM submissions s") && strings.Contains(query, "submission_sources"):
		return &simpleRows{
			cols: []string{"id", "extension", "source"},
			data: [][]driver.Value{{int64(42), "cpp", "int main() { return 0; }"}},
		}, nil

	case strings.Contains(query, "FROM submissions s"):
		return &simpleRows{
			cols: []string{"id", "code", "key", "date", "time", "memory", "points", "status", "result"},
			data: [][]driver.Value{{int64(42), "aplusb", "CPP17", time.Now(), 0.01, 1024.0, 100.0, "D", "AC"}},
		}, nil

	default:
		return &simpleRows{}, nil
	}
}

type simpleRows struct {
	cols []string
	data [][]driver.Value
	idx  int
}

func (r *simpleRows) Columns() []string { return r.cols }
func (r *simpleRows) Close() error      { return nil }
func (r *simpleRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.data) {
		return io.EOF
	}
	copy(dest, r.data[r.idx])
	r.idx++
	return nil
}

func newTestAccountHandler(t *testing.T) (*AccountExtrasHandler, *accountFakeDB, *cache.FakeStore, *fakeSessionStore, string) {
	t.Helper()
	fakeDB := newAccountFakeDB()
	sqlDB := sql.OpenDB(fakeDB)
	t.Cleanup(func() { _ = sqlDB.Close() })
	fakeCache := cache.NewFakeStore()
	ss := newFakeSessionStore(24 * time.Hour)
	dir := t.TempDir()
	h := NewAccountExtrasHandler(sqlDB, repositories.New(sqlDB), nil, config.SessionConfig{
		CookieName: "vnoj_session",
		SameSite:   "Lax",
	}, fakeCache, dir)
	h.sessions = ss
	return h, fakeDB, fakeCache, ss, dir
}

func TestCreateTokenScopeValidation(t *testing.T) {
	h, fakeDB, _, _, _ := newTestAccountHandler(t)
	app := fiber.New()
	app.Post("/tokens", func(c *fiber.Ctx) error {
		c.Locals(middleware.LocalUserID, int32(1))
		return h.CreateToken(c)
	})

	// Invalid scope rejected
	req := httptest.NewRequest("POST", "/tokens", strings.NewReader(`{"name":"bad","scopes":"read,admin"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 400 {
		t.Fatalf("expected 400 for invalid scope, got %d", resp.StatusCode)
	}

	// Negative expiry rejected
	req = httptest.NewRequest("POST", "/tokens", strings.NewReader(`{"name":"bad","scopes":"read","expires_in_days":-1}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err = app.Test(req, -1)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 400 {
		t.Fatalf("expected 400 for negative expiry, got %d", resp.StatusCode)
	}

	// Valid scope accepted and canonicalized
	req = httptest.NewRequest("POST", "/tokens", strings.NewReader(`{"name":"cli","scopes":"submit, read"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err = app.Test(req, -1)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 201 {
		t.Fatalf("expected 201, got %d", resp.StatusCode)
	}
	if len(fakeDB.tokensInserted) != 1 || fakeDB.tokensInserted[0] != "read,submit" {
		t.Fatalf("unexpected inserted scopes: %v", fakeDB.tokensInserted)
	}
}

func TestImpersonationHardeningAndStop(t *testing.T) {
	h, fakeDB, _, ss, _ := newTestAccountHandler(t)
	fakeDB.addUser(testUser{id: 1, username: "root", email: "root@example.com", isActive: true, isSuperuser: true, isStaff: true})
	fakeDB.addUser(testUser{id: 2, username: "bob", email: "bob@example.com", isActive: true})
	fakeDB.addUser(testUser{id: 3, username: "otheradmin", email: "oa@example.com", isActive: true, isSuperuser: true})

	origSID, _ := ss.Create(context.Background(), auth.SessionData{UserID: 1, Username: "root", IsSuperuser: true})

	app := fiber.New()
	app.Post("/impersonate/:username", func(c *fiber.Ctx) error {
		c.Locals(middleware.LocalUserID, int32(1))
		c.Locals(middleware.LocalUsername, "root")
		return h.Impersonate(c)
	})
	app.Get("/impersonation", h.ImpersonationStatus)
	app.Post("/impersonate-stop", h.StopImpersonate)

	// Missing/short reason -> 400
	req := httptest.NewRequest("POST", "/impersonate/bob", strings.NewReader(`{"reason":"hi"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := app.Test(req, -1)
	if resp.StatusCode != 400 {
		t.Fatalf("expected 400 for short reason, got %d", resp.StatusCode)
	}

	// Superuser target -> 403
	req = httptest.NewRequest("POST", "/impersonate/otheradmin", strings.NewReader(`{"reason":"debug issue 123"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, _ = app.Test(req, -1)
	if resp.StatusCode != 403 {
		t.Fatalf("expected 403 for superuser target, got %d", resp.StatusCode)
	}

	// Audit log failure -> 500 and NO new session created
	before := ss.Count()
	fakeDB.auditErr = errors.New("db down")
	req = httptest.NewRequest("POST", "/impersonate/bob", strings.NewReader(`{"reason":"debug issue 123"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cookie", "vnoj_session="+origSID)
	resp, _ = app.Test(req, -1)
	if resp.StatusCode != 500 {
		t.Fatalf("expected 500 when audit insert fails, got %d", resp.StatusCode)
	}
	if ss.Count() != before {
		t.Fatalf("session was created even though audit log failed!")
	}

	// Success
	fakeDB.auditErr = nil
	req = httptest.NewRequest("POST", "/impersonate/bob", strings.NewReader(`{"reason":"debug issue 123"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cookie", "vnoj_session="+origSID)
	resp, _ = app.Test(req, -1)
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	var impCookie *http.Cookie
	for _, ck := range resp.Cookies() {
		if ck.Name == "vnoj_session" {
			impCookie = ck
		}
	}
	if impCookie == nil || impCookie.Value == origSID || impCookie.MaxAge != 3600 {
		t.Fatalf("unexpected impersonation cookie: %+v", impCookie)
	}

	// Nested impersonation blocked
	req = httptest.NewRequest("POST", "/impersonate/bob", strings.NewReader(`{"reason":"nested attempt"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cookie", "vnoj_session="+impCookie.Value)
	resp, _ = app.Test(req, -1)
	if resp.StatusCode != 403 {
		t.Fatalf("expected 403 for nested impersonation, got %d", resp.StatusCode)
	}

	// Status reports impersonating=true without leaking original_sid
	req = httptest.NewRequest("GET", "/impersonation", nil)
	req.Header.Set("Cookie", "vnoj_session="+impCookie.Value)
	resp, _ = app.Test(req, -1)
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"impersonating":true`) || strings.Contains(string(body), origSID) {
		t.Fatalf("unexpected status response: code=%d body=%s", resp.StatusCode, string(body))
	}

	// Stop restores original session and records impersonate_stop
	req = httptest.NewRequest("POST", "/impersonate-stop", nil)
	req.Header.Set("Cookie", "vnoj_session="+impCookie.Value)
	resp, _ = app.Test(req, -1)
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200 on stop, got %d", resp.StatusCode)
	}
	var restored string
	for _, ck := range resp.Cookies() {
		if ck.Name == "vnoj_session" {
			restored = ck.Value
		}
	}
	if restored != origSID {
		t.Fatalf("expected restored cookie %q, got %q", origSID, restored)
	}
	if _, err := ss.Get(context.Background(), impCookie.Value); err == nil {
		t.Fatalf("impersonated session should be destroyed")
	}
}

func TestOAuthFlowOffline(t *testing.T) {
	var googleVerified bool
	var githubPrimaryVerified bool

	mockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/google/token":
			_ = r.ParseForm()
			if r.Form.Get("code_verifier") == "" {
				w.WriteHeader(400)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "g-tok-secret"})
		case "/google/userinfo":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"sub":            "google-sub-1",
				"email":          "alice@example.com",
				"email_verified": googleVerified,
				"name":           "Alice",
			})
		case "/github/token":
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "gh-tok-secret"})
		case "/github/user":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 99, "login": "octocat", "name": "Octo"})
		case "/github/emails":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"email": "octo@example.com", "primary": true, "verified": githubPrimaryVerified},
			})
		default:
			w.WriteHeader(404)
		}
	}))
	defer mockSrv.Close()

	h, fakeDB, fakeCache, ss, _ := newTestAccountHandler(t)
	h.SetOAuthAllowedRedirectBase("https://judge.example.com")
	h.SetOAuthEndpoints("google", OAuthProviderEndpoints{
		AuthURL:     mockSrv.URL + "/google/auth",
		TokenURL:    mockSrv.URL + "/google/token",
		UserInfoURL: mockSrv.URL + "/google/userinfo",
	})
	h.SetOAuthEndpoints("github", OAuthProviderEndpoints{
		AuthURL:     mockSrv.URL + "/github/auth",
		TokenURL:    mockSrv.URL + "/github/token",
		UserInfoURL: mockSrv.URL + "/github/user",
		EmailsURL:   mockSrv.URL + "/github/emails",
	})

	app := fiber.New()
	app.Get("/oauth/:provider/start", h.OAuthStart)
	app.Get("/oauth/:provider/callback", h.OAuthCallback)

	// Missing credentials -> 503
	h.SetOAuthConfig("google", OAuthProviderConfig{})
	resp, _ := app.Test(httptest.NewRequest("GET", "/oauth/google/start", nil), -1)
	if resp.StatusCode != 503 {
		t.Fatalf("expected 503 without creds, got %d", resp.StatusCode)
	}

	h.SetOAuthConfig("google", OAuthProviderConfig{ClientID: "cid", ClientSecret: "csec"})
	h.SetOAuthConfig("github", OAuthProviderConfig{ClientID: "ghid", ClientSecret: "ghsec"})

	// Untrusted redirect_uri -> 400
	resp, _ = app.Test(httptest.NewRequest("GET", "/oauth/google/start?redirect_uri=https://evil.example/cb", nil), -1)
	if resp.StatusCode != 400 {
		t.Fatalf("expected 400 for untrusted redirect_uri, got %d", resp.StatusCode)
	}

	startOAuth := func(provider string) (string, string) {
		resp, err := app.Test(httptest.NewRequest("GET", "/oauth/"+provider+"/start", nil), -1)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("start %s failed: status=%d err=%v", provider, resp.StatusCode, err)
		}
		var out struct {
			AuthURL string `json:"authorization_url"`
			State   string `json:"state"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&out)
		if _, err := url.Parse(out.AuthURL); err != nil {
			t.Fatalf("invalid authorization_url: %v", err)
		}
		var nonce string
		for _, ck := range resp.Cookies() {
			if ck.Name == oauthNonceCookie {
				if !ck.HttpOnly || ck.SameSite != http.SameSiteLaxMode {
					t.Fatalf("nonce cookie must be HttpOnly SameSite=Lax, got %+v", ck)
				}
				nonce = ck.Value
			}
		}
		if nonce == "" {
			t.Fatalf("missing oauth_nonce cookie")
		}
		return out.State, nonce
	}

	// Google with email_verified=false -> 403
	googleVerified = false
	state, nonce := startOAuth("google")
	req := httptest.NewRequest("GET", "/oauth/google/callback?state="+state+"&code=abc", nil)
	req.Header.Set("Cookie", oauthNonceCookie+"="+nonce)
	resp, _ = app.Test(req, -1)
	if resp.StatusCode != 403 {
		t.Fatalf("expected 403 for unverified google email, got %d", resp.StatusCode)
	}
	if ss.Count() != 0 {
		t.Fatalf("no session should be created for unverified email")
	}

	// Replayed state -> 401
	req = httptest.NewRequest("GET", "/oauth/google/callback?state="+state+"&code=abc", nil)
	req.Header.Set("Cookie", oauthNonceCookie+"="+nonce)
	resp, _ = app.Test(req, -1)
	if resp.StatusCode != 401 {
		t.Fatalf("expected 401 for replayed state, got %d", resp.StatusCode)
	}

	// Bad nonce -> 401
	state, _ = startOAuth("google")
	req = httptest.NewRequest("GET", "/oauth/google/callback?state="+state+"&code=abc", nil)
	req.Header.Set("Cookie", oauthNonceCookie+"=wrong-nonce")
	resp, _ = app.Test(req, -1)
	if resp.StatusCode != 401 {
		t.Fatalf("expected 401 for bad nonce, got %d", resp.StatusCode)
	}

	// Google verified success
	googleVerified = true
	state, nonce = startOAuth("google")
	req = httptest.NewRequest("GET", "/oauth/google/callback?state="+state+"&code=abc", nil)
	req.Header.Set("Cookie", oauthNonceCookie+"="+nonce)
	resp, _ = app.Test(req, -1)
	if resp.StatusCode != 302 || resp.Header.Get("Location") != "/" {
		t.Fatalf("expected 302 to /, got %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if ss.Count() != 1 {
		t.Fatalf("expected 1 session created, got %d", ss.Count())
	}

	// GitHub unverified -> 403
	githubPrimaryVerified = false
	state, nonce = startOAuth("github")
	req = httptest.NewRequest("GET", "/oauth/github/callback?state="+state+"&code=abc", nil)
	req.Header.Set("Cookie", oauthNonceCookie+"="+nonce)
	resp, _ = app.Test(req, -1)
	if resp.StatusCode != 403 {
		t.Fatalf("expected 403 for unverified github email, got %d", resp.StatusCode)
	}

	// MFA-enabled existing user via GitHub -> pending MFA, no session!
	fakeDB.addUser(testUser{id: 50, username: "octo_mfa", email: "octo@example.com", isActive: true, mfaEnabled: true})
	githubPrimaryVerified = true
	state, nonce = startOAuth("github")
	req = httptest.NewRequest("GET", "/oauth/github/callback?state="+state+"&code=abc", nil)
	req.Header.Set("Cookie", oauthNonceCookie+"="+nonce)
	resp, _ = app.Test(req, -1)
	if resp.StatusCode != 302 || resp.Header.Get("Location") != "/login?mfa_required=1" {
		t.Fatalf("expected MFA redirect, got %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if ss.Count() != 1 {
		t.Fatalf("MFA-enabled OAuth login must NOT create session, count=%d", ss.Count())
	}
	var pendingTok string
	for _, ck := range resp.Cookies() {
		if ck.Name == pendingMFACookie {
			pendingTok = ck.Value
		}
	}
	if pendingTok == "" {
		t.Fatalf("expected mfa_pending cookie")
	}
	if _, err := fakeCache.Get(context.Background(), "pending-mfa:"+pendingTok); err != nil {
		t.Fatalf("expected pending-mfa key in cache")
	}
}

func TestWebAuthnFailsClosedWithoutVerifier(t *testing.T) {
	h, _, _, _, _ := newTestAccountHandler(t)
	app := fiber.New()
	app.Post("/webauthn/challenge", func(c *fiber.Ctx) error {
		c.Locals(middleware.LocalUserID, int32(1))
		return h.WebAuthnChallenge(c)
	})
	app.Post("/webauthn", func(c *fiber.Ctx) error {
		c.Locals(middleware.LocalUserID, int32(1))
		return h.RegisterWebAuthn(c)
	})

	resp, _ := app.Test(httptest.NewRequest("POST", "/webauthn/challenge", nil), -1)
	if resp.StatusCode != 503 {
		t.Fatalf("expected 503 for challenge without verifier, got %d", resp.StatusCode)
	}
	resp, _ = app.Test(httptest.NewRequest("POST", "/webauthn", strings.NewReader(`{"name":"k","credential_id":"AA","public_key":"BB"}`)), -1)
	if resp.StatusCode != 503 {
		t.Fatalf("expected 503 for register without verifier, got %d", resp.StatusCode)
	}
}

func TestWebAuthnChallengeAndInvalidFinishWithRealVerifier(t *testing.T) {
	h, _, fakeCache, _, _ := newTestAccountHandler(t)
	svc, err := auth.NewWebAuthnService(auth.WebAuthnConfig{
		RPID:          "localhost",
		RPDisplayName: "VNOJ",
		RPOrigins:     []string{"http://localhost:3000"},
	}, func(ctx context.Context, userID int32) ([]auth.WebAuthnCredentialRecord, error) {
		return nil, nil
	})
	if err != nil {
		t.Fatalf("NewWebAuthnService failed: %v", err)
	}
	h.SetWebAuthnVerifier(svc)

	app := fiber.New()
	app.Get("/webauthn", func(c *fiber.Ctx) error {
		c.Locals(middleware.LocalUserID, int32(1))
		return h.ListWebAuthn(c)
	})
	app.Post("/webauthn/challenge", func(c *fiber.Ctx) error {
		c.Locals(middleware.LocalUserID, int32(1))
		c.Locals(middleware.LocalUsername, "alice")
		return h.WebAuthnChallenge(c)
	})
	app.Post("/webauthn", func(c *fiber.Ctx) error {
		c.Locals(middleware.LocalUserID, int32(1))
		return h.RegisterWebAuthn(c)
	})

	resp, err := app.Test(httptest.NewRequest("GET", "/webauthn", nil), -1)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("expected 200 for list, got err=%v code=%d", err, resp.StatusCode)
	}
	var listBody struct {
		Available bool `json:"available"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&listBody); err != nil || !listBody.Available {
		t.Fatalf("expected available=true, got err=%v body=%+v", err, listBody)
	}

	resp, err = app.Test(httptest.NewRequest("POST", "/webauthn/challenge", nil), -1)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("expected 200 for challenge, got err=%v code=%d", err, resp.StatusCode)
	}
	var chBody struct {
		Options map[string]any `json:"options"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&chBody); err != nil || chBody.Options["publicKey"] == nil {
		t.Fatalf("expected options.publicKey in response, got err=%v body=%+v", err, chBody)
	}
	if _, err := fakeCache.Get(context.Background(), "webauthn-reg:1"); err != nil {
		t.Fatalf("expected webauthn-reg:1 stored in cache: %v", err)
	}

	resp, err = app.Test(httptest.NewRequest("POST", "/webauthn", strings.NewReader(`{"name":"k","id":"AA","rawId":"AA","type":"public-key","response":{}}`)), -1)
	if err != nil || resp.StatusCode != 400 {
		t.Fatalf("expected 400 for invalid attestation, got err=%v code=%d", err, resp.StatusCode)
	}
	if _, err := fakeCache.Get(context.Background(), "webauthn-reg:1"); err == nil {
		t.Fatal("expected webauthn-reg:1 challenge to be consumed")
	}
}

func TestExportDataZipAndRateLimit(t *testing.T) {
	h, fakeDB, _, _, _ := newTestAccountHandler(t)
	fakeDB.addUser(testUser{id: 7, username: "alice", email: "alice@example.com", isActive: true})

	app := fiber.New()
	app.Get("/export", func(c *fiber.Ctx) error {
		c.Locals(middleware.LocalUserID, int32(7))
		return h.ExportData(c)
	})

	var lastZip []byte
	for i := 0; i < 3; i++ {
		resp, err := app.Test(httptest.NewRequest("GET", "/export", nil), -1)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != 200 {
			t.Fatalf("call %d expected 200, got %d", i+1, resp.StatusCode)
		}
		lastZip, _ = io.ReadAll(resp.Body)
	}
	// 4th call within 1h -> 429
	resp, _ := app.Test(httptest.NewRequest("GET", "/export", nil), -1)
	if resp.StatusCode != 429 {
		t.Fatalf("expected 429 on 4th export, got %d", resp.StatusCode)
	}

	zr, err := zip.NewReader(bytes.NewReader(lastZip), int64(len(lastZip)))
	if err != nil {
		t.Fatalf("invalid zip: %v", err)
	}
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	for _, want := range []string{"profile.json", "comments.json", "submissions.json", "sources/42.cpp", "manifest.json"} {
		if !names[want] {
			t.Fatalf("zip missing %q, got %v", want, names)
		}
	}
	for _, f := range zr.File {
		if f.Name == "manifest.json" {
			rc, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			var m struct {
				CommentsCount    int  `json:"comments_count"`
				SubmissionsCount int  `json:"submissions_count"`
				SourcesCount     int  `json:"sources_count"`
				Truncated        bool `json:"truncated"`
			}
			if err := json.NewDecoder(rc).Decode(&m); err != nil {
				t.Fatal(err)
			}
			_ = rc.Close()
			if m.CommentsCount != 1 || m.SubmissionsCount != 1 || m.SourcesCount != 1 || m.Truncated {
				t.Fatalf("unexpected manifest: %+v", m)
			}
		}
	}
}

func testTOTPCode(t *testing.T, secret string, now time.Time) string {
	t.Helper()
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		t.Fatal(err)
	}
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], uint64(now.Unix()/30))
	mac := hmac.New(sha1.New, key)
	mac.Write(buf[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	code := (uint32(sum[off]&0x7f)<<24 | uint32(sum[off+1])<<16 | uint32(sum[off+2])<<8 | uint32(sum[off+3])) % 1000000
	return fmt.Sprintf("%06d", code)
}

func TestCompleteOAuthMFA(t *testing.T) {
	secret := "JBSWY3DPEHPK3PXP"
	h, fakeDB, fakeCache, ss, _ := newTestAccountHandler(t)
	fakeDB.addUser(testUser{
		id:         55,
		username:   "mfa_user",
		email:      "mfa@example.com",
		isActive:   true,
		mfaEnabled: true,
		totpKey:    secret,
	})

	app := fiber.New()
	app.Post("/oauth/mfa", h.CompleteOAuthMFA)

	seedPending := func(tok string) {
		raw, _ := json.Marshal(fiber.Map{"user_id": 55, "username": "mfa_user", "provider": "google"})
		_ = fakeCache.Set(context.Background(), "pending-mfa:"+tok, string(raw), 5*time.Minute)
	}

	// Valid TOTP -> 200 and session created
	seedPending("tok-valid")
	code := testTOTPCode(t, secret, time.Now())
	req := httptest.NewRequest("POST", "/oauth/mfa", strings.NewReader(`{"code":"`+code+`"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cookie", pendingMFACookie+"=tok-valid")
	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("expected 200, got %d body=%s", resp.StatusCode, string(body))
	}
	if ss.Count() != 1 {
		t.Fatalf("expected 1 session created, got %d", ss.Count())
	}

	// Replay of tok-valid -> 401
	req = httptest.NewRequest("POST", "/oauth/mfa", strings.NewReader(`{"code":"`+code+`"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cookie", pendingMFACookie+"=tok-valid")
	resp, _ = app.Test(req, -1)
	if resp.StatusCode != 401 {
		t.Fatalf("expected 401 on replay, got %d", resp.StatusCode)
	}

	// Invalid code -> 401 and token consumed
	seedPending("tok-bad")
	req = httptest.NewRequest("POST", "/oauth/mfa", strings.NewReader(`{"code":"000000"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cookie", pendingMFACookie+"=tok-bad")
	resp, _ = app.Test(req, -1)
	if resp.StatusCode != 401 {
		t.Fatalf("expected 401 on invalid totp, got %d", resp.StatusCode)
	}
	if _, err := fakeCache.Get(context.Background(), "pending-mfa:tok-bad"); err == nil {
		t.Fatalf("pending-mfa token must be deleted atomically even on bad code")
	}

	// Rate limit (limit is 10 per 10m; we already made 3 attempts)
	var lastStatus int
	for i := 0; i < 8; i++ {
		seedPending(fmt.Sprintf("tok-rl-%d", i))
		req = httptest.NewRequest("POST", "/oauth/mfa", strings.NewReader(`{"code":"000000"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Cookie", fmt.Sprintf("%s=tok-rl-%d", pendingMFACookie, i))
		resp, _ = app.Test(req, -1)
		lastStatus = resp.StatusCode
	}
	if lastStatus != 429 {
		t.Fatalf("expected 429 after rate limit exceeded, got %d", lastStatus)
	}
}

func TestImpersonationServerSideExpiry(t *testing.T) {
	h, fakeDB, fakeCache, ss, _ := newTestAccountHandler(t)
	fakeDB.addUser(testUser{id: 1, username: "root", email: "root@example.com", isActive: true, isSuperuser: true})
	fakeDB.addUser(testUser{id: 2, username: "bob", email: "bob@example.com", isActive: true})

	app := fiber.New()
	app.Post("/impersonate/:username", func(c *fiber.Ctx) error {
		c.Locals(middleware.LocalUserID, int32(1))
		c.Locals(middleware.LocalUsername, "root")
		return h.Impersonate(c)
	})
	app.Get("/impersonation", h.ImpersonationStatus)

	req := httptest.NewRequest("POST", "/impersonate/bob", strings.NewReader(`{"reason":"check expiry"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, -1)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("impersonate failed: %d %v", resp.StatusCode, err)
	}
	var sid string
	for _, ck := range resp.Cookies() {
		if ck.Name == "vnoj_session" {
			sid = ck.Value
		}
	}
	rawMarker, err := fakeCache.Get(context.Background(), impersonateMarkerKey(sid))
	if err != nil {
		t.Fatalf("expected impersonate-marker key in cache: %v", err)
	}
	if _, err := strconv.ParseInt(rawMarker, 10, 64); err != nil {
		t.Fatalf("marker value should be unix timestamp, got %q", rawMarker)
	}

	// Simulate expired impersonation record
	past := time.Now().Add(-time.Minute)
	meta, _ := json.Marshal(impersonationRecord{
		ActorID: 1, ActorUsername: "root", TargetID: 2, TargetUsername: "bob",
		Reason: "check expiry", ExpiresAt: past,
	})
	_ = fakeCache.Set(context.Background(), impersonateKey(sid), string(meta), time.Minute)

	req = httptest.NewRequest("GET", "/impersonation", nil)
	req.Header.Set("Cookie", "vnoj_session="+sid)
	resp, _ = app.Test(req, -1)
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), `"impersonating":false`) {
		t.Fatalf("expected impersonating:false for expired record, got %s", string(body))
	}
	if _, err := ss.Get(context.Background(), sid); err == nil {
		t.Fatalf("expired impersonated session must be destroyed server-side")
	}
	if _, err := fakeCache.Get(context.Background(), impersonateMarkerKey(sid)); err == nil {
		t.Fatalf("marker should be cleaned up on expiry")
	}
}

func TestUploadAvatarProcessorFailClosedAndHook(t *testing.T) {
	h, fakeDB, _, _, dir := newTestAccountHandler(t)
	app := fiber.New()
	app.Post("/users/:username/avatar", func(c *fiber.Ctx) error {
		c.Locals(middleware.LocalUserID, int32(7))
		c.Locals(middleware.LocalUsername, "alice")
		return h.UploadAvatar(c)
	})

	// Minimal valid PNG header
	pngBytes := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89")
	makeUploadReq := func() *http.Request {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		fw, _ := mw.CreateFormFile("file", "pic.png")
		_, _ = fw.Write(pngBytes)
		_ = mw.Close()
		req := httptest.NewRequest("POST", "/users/alice/avatar", &buf)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		return req
	}

	// Nil processor -> 503 fail closed
	resp, _ := app.Test(makeUploadReq(), -1)
	if resp.StatusCode != 503 {
		t.Fatalf("expected 503 when image processor nil, got %d", resp.StatusCode)
	}

	// Wired processor -> stores processed WebP bytes
	webpBytes := []byte("RIFF\x12\x00\x00\x00WEBPVP8 ")
	h.SetImageProcessor(func(_ context.Context, _ []byte, maxDim int) ([]byte, string, error) {
		if maxDim != avatarMaxDim {
			t.Fatalf("expected maxDim=%d, got %d", avatarMaxDim, maxDim)
		}
		return webpBytes, ".webp", nil
	})
	resp, _ = app.Test(makeUploadReq(), -1)
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200 with processor wired, got %d", resp.StatusCode)
	}
	var out struct {
		AvatarURL string `json:"avatar_url"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	if !strings.HasSuffix(out.AvatarURL, ".webp") {
		t.Fatalf("expected .webp avatar url, got %q", out.AvatarURL)
	}
	stored, err := os.ReadFile(filepath.Join(dir, "avatars", filepath.Base(out.AvatarURL)))
	if err != nil || !bytes.Equal(stored, webpBytes) {
		t.Fatalf("stored avatar mismatch: err=%v bytes=%q", err, string(stored))
	}
	if fakeDB.avatarUpdates["alice"] != out.AvatarURL {
		t.Fatalf("expected DB update to %q, got %q", out.AvatarURL, fakeDB.avatarUpdates["alice"])
	}
}

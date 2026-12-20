package middleware

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"

	"vnoj-refresh/internal/repositories"
	"vnoj-refresh/pkg/auth"
)

func TestAPIAuthScopeAllowed(t *testing.T) {
	readOnly := ParseAPITokenScopes("read")
	submitOnly := ParseAPITokenScopes("submit")
	both := ParseAPITokenScopes("read,submit")
	unknown := ParseAPITokenScopes("admin,superuser,write")

	if len(unknown) != 0 {
		t.Fatalf("expected unknown scopes to be ignored, got %v", unknown)
	}

	cases := []struct {
		name   string
		method string
		path   string
		scopes map[string]bool
		want   bool
	}{
		// read scope allowed
		{"read problems list", "GET", "/api/v1/problems", readOnly, true},
		{"read problems detail", "GET", "/api/v1/problems/aplusb", readOnly, true},
		{"read problem editorial", "GET", "/api/v1/problems/aplusb/editorial", readOnly, true},
		{"read problem rank", "HEAD", "/api/v1/problems/aplusb/rank", readOnly, true},
		{"read contests", "GET", "/api/v1/contests/test-contest/ranking", readOnly, true},
		{"read submissions", "GET", "/api/v1/submissions/123", readOnly, true},
		{"read tags", "GET", "/api/v1/tags", readOnly, true},
		{"read languages", "GET", "/api/v1/languages/matrix", readOnly, true},
		{"read users", "GET", "/api/v1/users/alice", readOnly, true},
		{"read organizations", "GET", "/api/v1/organizations/vnoi", readOnly, true},
		{"read auth me", "GET", "/api/v1/auth/me", readOnly, true},
		{"read judges", "GET", "/api/v1/judges", readOnly, true},
		{"read posts", "GET", "/api/v1/posts/1", readOnly, true},
		{"read comments", "GET", "/api/v1/comments", readOnly, true},
		{"read contributors", "GET", "/api/v1/contributors", readOnly, true},
		{"read licenses", "GET", "/api/v1/licenses/mit", readOnly, true},
		{"read pages", "GET", "/api/v1/pages/about", readOnly, true},

		// read scope denied
		{"read cannot submit", "POST", "/api/v1/submit", readOnly, false},
		{"read cannot abort", "POST", "/api/v1/submissions/12/abort", readOnly, false},
		{"read cannot mint tokens", "POST", "/api/v1/auth/tokens", readOnly, false},
		{"read cannot list tokens", "GET", "/api/v1/auth/tokens", readOnly, false},
		{"read cannot delete tokens", "DELETE", "/api/v1/auth/tokens/1", readOnly, false},
		{"read cannot export gdpr data", "GET", "/api/v1/auth/export-data", readOnly, false},
		{"read cannot access admin overview", "GET", "/api/v1/admin/overview", readOnly, false},
		{"read cannot impersonate", "POST", "/api/v1/admin/impersonate/bob", readOnly, false},
		{"read cannot access impersonation status", "GET", "/api/v1/auth/impersonation", readOnly, false},
		{"read cannot change password", "POST", "/api/v1/auth/change-password", readOnly, false},
		{"read cannot access 2fa", "POST", "/api/v1/auth/2fa/scratch-codes", readOnly, false},
		{"read cannot access oauth", "GET", "/api/v1/auth/oauth/google/start", readOnly, false},
		{"read cannot read auth/me subpath", "GET", "/api/v1/auth/me/extra", readOnly, false},
		{"read cannot upload avatar", "POST", "/api/v1/users/alice/avatar", readOnly, false},
		{"read cannot update profile", "PUT", "/api/v1/users/alice", readOnly, false},
		{"read cannot upload image", "POST", "/api/v1/uploads/image", readOnly, false},
		{"read cannot download source", "GET", "/api/v1/submissions/12/download", readOnly, false},
		{"read cannot diff source", "GET", "/api/v1/submissions/diff", readOnly, false},
		{"read cannot read problem package", "GET", "/api/v1/problems/aplusb/package", readOnly, false},
		{"read cannot read testdata", "GET", "/api/v1/problems/aplusb/testdata", readOnly, false},
		{"read cannot read contest export", "GET", "/api/v1/contests/c1/export", readOnly, false},
		{"read cannot read contest plagiarism", "GET", "/api/v1/contests/c1/plagiarism", readOnly, false},
		{"read cannot read contest participations", "GET", "/api/v1/contests/c1/participations", readOnly, false},
		{"read cannot read judge status", "GET", "/api/v1/judges/status", readOnly, false},
		{"read cannot read org requests", "GET", "/api/v1/organizations/o1/requests", readOnly, false},
		{"read cannot read notifications", "GET", "/api/v1/notifications", readOnly, false},
		{"read cannot read tickets", "GET", "/api/v1/tickets", readOnly, false},
		{"read cannot traverse path", "GET", "/api/v1/problems/../admin/overview", readOnly, false},
		{"read cannot delete problem", "DELETE", "/api/v1/problems/aplusb", both, false},

		// submit scope
		{"submit allowed post submit", "POST", "/api/v1/submit", submitOnly, true},
		{"submit allowed abort numeric id", "POST", "/api/v1/submissions/42/abort", submitOnly, true},
		{"submit denied abort non-numeric", "POST", "/api/v1/submissions/abc/abort", submitOnly, false},
		{"submit denied abort extra segment", "POST", "/api/v1/submissions/42/abort/extra", submitOnly, false},
		{"submit denied get submit", "GET", "/api/v1/submit", submitOnly, false},
		{"submit denied get problems", "GET", "/api/v1/problems", submitOnly, false},
		{"submit denied get auth me", "GET", "/api/v1/auth/me", submitOnly, false},
		{"submit denied admin", "GET", "/api/v1/admin/overview", submitOnly, false},
		{"submit denied tokens", "POST", "/api/v1/auth/tokens", submitOnly, false},
		{"submit denied export", "GET", "/api/v1/auth/export-data", submitOnly, false},

		// combined read,submit
		{"both allowed submit", "POST", "/api/v1/submit", both, true},
		{"both allowed read problems", "GET", "/api/v1/problems", both, true},
		{"both denied admin", "GET", "/api/v1/admin/overview", both, false},
		{"both denied tokens", "POST", "/api/v1/auth/tokens", both, false},
		{"both denied export", "GET", "/api/v1/auth/export-data", both, false},
		{"both denied unknown", "GET", "/api/v1/unknown", both, false},

		// empty scopes
		{"empty denied read", "GET", "/api/v1/problems", nil, false},
		{"empty denied submit", "POST", "/api/v1/submit", map[string]bool{}, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := APIAuthScopeAllowed(tc.method, tc.path, tc.scopes)
			if got != tc.want {
				t.Fatalf("APIAuthScopeAllowed(%s, %s, %v) = %v, want %v", tc.method, tc.path, tc.scopes, got, tc.want)
			}
		})
	}
}

func TestValidateAPITokenScopes(t *testing.T) {
	canonical, scopes, err := ValidateAPITokenScopes("")
	if err != nil || canonical != "read,submit" || !scopes["read"] || !scopes["submit"] {
		t.Fatalf("empty default failed: %q %v %v", canonical, scopes, err)
	}
	canonical, _, err = ValidateAPITokenScopes("submit, read, submit")
	if err != nil || canonical != "read,submit" {
		t.Fatalf("canonicalization failed: %q %v", canonical, err)
	}
	canonical, _, err = ValidateAPITokenScopes("READ")
	if err != nil || canonical != "read" {
		t.Fatalf("case-insensitive read failed: %q %v", canonical, err)
	}
	if _, _, err := ValidateAPITokenScopes("read,admin"); err == nil {
		t.Fatalf("expected invalid scope error for admin")
	}
	if _, _, err := ValidateAPITokenScopes(", ,"); err == nil {
		t.Fatalf("expected error for empty comma list")
	}
}

// --- Minimal offline sql/driver fake for Authenticator middleware tests ---

type fakeAuthConnector struct {
	tokens map[string]fakeTokenRow
	users  map[int32]fakeUserRow
}

type fakeTokenRow struct {
	userID  int32
	tokenID int32
	scopes  string
}

type fakeUserRow struct {
	id          int32
	username    string
	isActive    bool
	isStaff     bool
	isSuperuser bool
}

func (c *fakeAuthConnector) Connect(context.Context) (driver.Conn, error) {
	return &fakeAuthConn{connector: c}, nil
}
func (c *fakeAuthConnector) Driver() driver.Driver { return nil }

type fakeAuthConn struct{ connector *fakeAuthConnector }

func (fc *fakeAuthConn) Prepare(string) (driver.Stmt, error) { return nil, driver.ErrSkip }
func (fc *fakeAuthConn) Close() error                        { return nil }
func (fc *fakeAuthConn) Begin() (driver.Tx, error)           { return nil, driver.ErrSkip }

func (fc *fakeAuthConn) ExecContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Result, error) {
	if strings.Contains(query, "UPDATE api_tokens") {
		return driver.RowsAffected(1), nil
	}
	return driver.RowsAffected(0), nil
}

func (fc *fakeAuthConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if strings.Contains(query, "FROM api_tokens") {
		hashHex, _ := args[0].Value.(string)
		tok, ok := fc.connector.tokens[hashHex]
		if !ok {
			return nil, sql.ErrNoRows
		}
		return &fakeRows{
			cols: []string{"user_id", "id", "scopes"},
			data: [][]driver.Value{{int64(tok.userID), int64(tok.tokenID), tok.scopes}},
		}, nil
	}
	if strings.Contains(query, "FROM users") {
		uid, _ := args[0].Value.(int64)
		u, ok := fc.connector.users[int32(uid)]
		if !ok {
			return nil, sql.ErrNoRows
		}
		now := time.Now()
		// Column order must match sqlc GetUserByID scan order (31 columns).
		return &fakeRows{
			cols: []string{
				"id", "username", "email", "password_hash", "display_name", "about",
				"timezone", "language_id", "ace_theme", "site_theme", "math_engine",
				"is_active", "is_staff", "is_superuser", "is_unlisted", "points",
				"performance_points", "problem_count", "rating", "max_rating",
				"current_contest_id", "ip", "last_access", "mfa_enabled", "totp_key",
				"scratch_codes", "avatar_url", "created_at", "updated_at",
				"ban_reason", "banned_at", "banned_by", "email_verified",
			},
			data: [][]driver.Value{{
				int64(u.id), u.username, u.username + "@example.com", "hash", nil, "",
				"UTC", "PY3", "github", "light", "auto",
				u.isActive, u.isStaff, u.isSuperuser, false, float64(0),
				float64(0), int64(0), nil, nil,
				nil, nil, nil, false, nil,
				nil, nil, now, now,
				nil, nil, nil, true,
			}},
		}, nil
	}
	return nil, sql.ErrNoRows
}

type fakeRows struct {
	cols []string
	data [][]driver.Value
	idx  int
}

func (r *fakeRows) Columns() []string { return r.cols }
func (r *fakeRows) Close() error      { return nil }
func (r *fakeRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.data) {
		return io.EOF
	}
	copy(dest, r.data[r.idx])
	r.idx++
	return nil
}

func hashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func TestAuthenticatorAPITokenEnforcement(t *testing.T) {
	readTok := "vnoj_read_token_1234567890"
	submitTok := "vnoj_submit_token_1234567890"

	conn := &fakeAuthConnector{
		tokens: map[string]fakeTokenRow{
			hashToken(readTok):   {userID: 1, tokenID: 10, scopes: "read"},
			hashToken(submitTok): {userID: 1, tokenID: 11, scopes: "submit"},
		},
		users: map[int32]fakeUserRow{
			1: {id: 1, username: "admin", isActive: true, isStaff: true, isSuperuser: true},
		},
	}
	db := sql.OpenDB(conn)
	defer db.Close()

	repo := repositories.New(db)
	jwtMgr := auth.NewJWTManager("test-secret", time.Minute, time.Hour)
	authn := NewAuthenticator(jwtMgr, nil, "vnoj_session", repo)
	authn.SetDB(db)

	app := fiber.New()
	api := app.Group("/api/v1")
	api.Use(authn.Optional())
	api.Get("/auth/me", authn.RequireAuth(), func(c *fiber.Ctx) error {
		return c.JSON(fiber.Map{"user_id": UserID(c), "kind": AuthKind(c)})
	})
	api.Get("/problems", func(c *fiber.Ctx) error {
		return c.JSON(fiber.Map{"user_id": UserID(c)})
	})
	api.Post("/submit", authn.RequireAuth(), func(c *fiber.Ctx) error {
		return c.JSON(fiber.Map{"submitted": true})
	})
	api.Post("/auth/tokens", authn.RequireAuth(), func(c *fiber.Ctx) error {
		return c.JSON(fiber.Map{"minted": true})
	})
	api.Get("/auth/export-data", authn.RequireAuth(), func(c *fiber.Ctx) error {
		return c.JSON(fiber.Map{"exported": true})
	})
	api.Get("/admin/overview", authn.RequireStaff(), func(c *fiber.Ctx) error {
		return c.JSON(fiber.Map{"admin": true})
	})
	api.Post("/admin/impersonate/bob", authn.RequireAdmin(), func(c *fiber.Ctx) error {
		return c.JSON(fiber.Map{"impersonated": true})
	})
	api.Get("/submissions/1/download", func(c *fiber.Ctx) error {
		return c.JSON(fiber.Map{"user_id": UserID(c)})
	})

	tests := []struct {
		name       string
		method     string
		path       string
		bearer     string
		cookie     string
		wantStatus int
		wantBody   string
	}{
		{"read token allowed auth/me", "GET", "/api/v1/auth/me", readTok, "", 200, `"api_token"`},
		{"read token denied submit", "POST", "/api/v1/submit", readTok, "", 403, ""},
		{"read token denied mint token", "POST", "/api/v1/auth/tokens", readTok, "", 403, ""},
		{"read token denied export", "GET", "/api/v1/auth/export-data", readTok, "", 403, ""},
		{"read token denied admin overview even if user is superuser", "GET", "/api/v1/admin/overview", readTok, "", 403, ""},
		{"read token denied impersonate even if user is superuser", "POST", "/api/v1/admin/impersonate/bob", readTok, "", 403, ""},
		{"read token treated anonymous on optional download", "GET", "/api/v1/submissions/1/download", readTok, "", 200, `"user_id":0`},

		{"submit token allowed submit", "POST", "/api/v1/submit", submitTok, "", 200, `"submitted":true`},
		{"submit token denied auth/me", "GET", "/api/v1/auth/me", submitTok, "", 403, ""},
		{"submit token denied admin overview", "GET", "/api/v1/admin/overview", submitTok, "", 403, ""},
		{"submit token denied mint token", "POST", "/api/v1/auth/tokens", submitTok, "", 403, ""},
		{"submit token denied export", "GET", "/api/v1/auth/export-data", submitTok, "", 403, ""},

		{"invalid bearer does not fall back to session cookie", "GET", "/api/v1/auth/me", "vnoj_invalid_token", "vnoj_session=some-sid", 401, ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			if tc.bearer != "" {
				req.Header.Set("Authorization", "Bearer "+tc.bearer)
			}
			if tc.cookie != "" {
				req.Header.Set("Cookie", tc.cookie)
			}
			resp, err := app.Test(req, -1)
			if err != nil {
				t.Fatalf("app.Test error: %v", err)
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode != tc.wantStatus {
				t.Fatalf("status=%d want=%d body=%s", resp.StatusCode, tc.wantStatus, string(body))
			}
			if tc.wantBody != "" && !strings.Contains(string(body), tc.wantBody) {
				t.Fatalf("body=%q missing %q", string(body), tc.wantBody)
			}
		})
	}
}

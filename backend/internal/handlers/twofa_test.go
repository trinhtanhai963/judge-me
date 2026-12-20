package handlers

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"

	"vnoj-refresh/internal/handlers/middleware"
	"vnoj-refresh/internal/repositories"
	"vnoj-refresh/pkg/auth"
)

type twoFAStubConn struct {
	userPasswordHash string
	mfaEnabled       bool
	totpKey          string
	scratchCodes     string
	updateCalls      int
}

type twoFAStubConnector struct{ conn *twoFAStubConn }

func (c twoFAStubConnector) Connect(context.Context) (driver.Conn, error) { return c.conn, nil }
func (c twoFAStubConnector) Driver() driver.Driver                        { return twoFAStubDriver{} }

type twoFAStubDriver struct{}

func (twoFAStubDriver) Open(string) (driver.Conn, error) { return nil, errors.New("unused") }

func (c *twoFAStubConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unused") }
func (c *twoFAStubConn) Close() error                        { return nil }
func (c *twoFAStubConn) Begin() (driver.Tx, error)           { return nil, errors.New("unused") }

func (c *twoFAStubConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if strings.Contains(query, "UpdateUserMFA") {
		c.updateCalls++
		if b, ok := args[1].Value.(bool); ok {
			c.mfaEnabled = b
		}
		if s, ok := args[2].Value.(string); ok {
			c.totpKey = s
		} else {
			c.totpKey = ""
		}
		if s, ok := args[3].Value.(string); ok {
			c.scratchCodes = s
		} else {
			c.scratchCodes = ""
		}
	}
	return driver.RowsAffected(1), nil
}

func (c *twoFAStubConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	if strings.Contains(query, "GetUserByID") {
		cols := make([]string, 33)
		vals := make([]driver.Value, 33)
		vals[0] = int64(7)
		vals[1] = "alice"
		vals[2] = "alice@example.com"
		vals[3] = c.userPasswordHash
		vals[23] = c.mfaEnabled
		vals[24] = c.totpKey
		vals[25] = c.scratchCodes
		return &m4StubRows{cols: cols, rows: [][]driver.Value{vals}}, nil
	}
	return &m4StubRows{cols: []string{"id"}, rows: [][]driver.Value{}}, nil
}

func TestTwoFASetupStagesWithoutMutatingActiveConfig(t *testing.T) {
	hash, err := auth.HashPassword("correct-password")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	conn := &twoFAStubConn{
		userPasswordHash: hash,
		mfaEnabled:       true,
		totpKey:          "OLDSECRET",
		scratchCodes:     "old-code-1",
	}
	db := sql.OpenDB(twoFAStubConnector{conn: conn})
	defer db.Close()

	h := NewTwoFAHandler(repositories.New(db), nil)
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error {
		c.Locals(middleware.LocalUserID, int32(7))
		c.Locals(middleware.LocalUsername, "alice")
		return c.Next()
	})
	app.Post("/setup", h.Setup)
	app.Post("/enable", h.Enable)
	app.Post("/disable", h.Disable)

	// 1. Setup stages secret without mutating DB.
	resp, err := app.Test(httptest.NewRequest("POST", "/setup", nil))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("setup status=%d err=%v", resp.StatusCode, err)
	}
	var setupBody struct {
		Secret string `json:"secret"`
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = json.Unmarshal(raw, &setupBody)
	if setupBody.Secret == "" || conn.updateCalls != 0 || !conn.mfaEnabled || conn.totpKey != "OLDSECRET" {
		t.Fatalf("setup mutated DB: calls=%d enabled=%v key=%q", conn.updateCalls, conn.mfaEnabled, conn.totpKey)
	}

	// 2. Enable with invalid code keeps active DB config untouched.
	badEnable, _ := json.Marshal(map[string]string{"code": "000000"})
	req := httptest.NewRequest("POST", "/enable", bytes.NewReader(badEnable))
	req.Header.Set("Content-Type", "application/json")
	resp, _ = app.Test(req)
	if resp.StatusCode != 400 || conn.updateCalls != 0 || conn.totpKey != "OLDSECRET" {
		t.Fatalf("invalid enable status=%d calls=%d key=%q", resp.StatusCode, conn.updateCalls, conn.totpKey)
	}

	// 3. Expired pending setup fails cleanly without mutating DB.
	h.mu.Lock()
	p := h.pending[7]
	p.ExpiresAt = time.Now().Add(-time.Second)
	h.pending[7] = p
	h.mu.Unlock()
	req = httptest.NewRequest("POST", "/enable", bytes.NewReader(badEnable))
	req.Header.Set("Content-Type", "application/json")
	resp, _ = app.Test(req)
	if resp.StatusCode != 400 || conn.updateCalls != 0 {
		t.Fatalf("expired enable status=%d calls=%d", resp.StatusCode, conn.updateCalls)
	}

	// 4. Disable rejects wrong password and succeeds with correct password.
	wrongPwd, _ := json.Marshal(map[string]string{"password": "wrong"})
	req = httptest.NewRequest("POST", "/disable", bytes.NewReader(wrongPwd))
	req.Header.Set("Content-Type", "application/json")
	resp, err = app.Test(req, 10000)
	if err != nil {
		t.Fatalf("wrong disable error: %v", err)
	}
	if resp.StatusCode != 403 || !conn.mfaEnabled {
		t.Fatalf("wrong disable status=%d enabled=%v", resp.StatusCode, conn.mfaEnabled)
	}

	rightPwd, _ := json.Marshal(map[string]string{"password": "correct-password"})
	req = httptest.NewRequest("POST", "/disable", bytes.NewReader(rightPwd))
	req.Header.Set("Content-Type", "application/json")
	resp, err = app.Test(req, 10000)
	if err != nil {
		t.Fatalf("valid disable error: %v", err)
	}
	if resp.StatusCode != 200 || conn.mfaEnabled || conn.totpKey != "" {
		t.Fatalf("valid disable status=%d enabled=%v key=%q", resp.StatusCode, conn.mfaEnabled, conn.totpKey)
	}
}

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

	"github.com/gofiber/fiber/v2"

	"vnoj-refresh/internal/repositories"
)

type m4StubConn struct {
	queries   []string
	txStarted bool
	committed bool
	rolledBk  bool
	failMatch string
}

type m4StubConnector struct {
	conn *m4StubConn
}

func (c m4StubConnector) Connect(context.Context) (driver.Conn, error) { return c.conn, nil }
func (c m4StubConnector) Driver() driver.Driver                        { return m4StubDriver{} }

type m4StubDriver struct{}

func (m4StubDriver) Open(string) (driver.Conn, error) { return nil, errors.New("unused") }

func (c *m4StubConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unused") }
func (c *m4StubConn) Close() error                        { return nil }
func (c *m4StubConn) Begin() (driver.Tx, error)           { c.txStarted = true; return c, nil }
func (c *m4StubConn) Commit() error                       { c.committed = true; return nil }
func (c *m4StubConn) Rollback() error                     { c.rolledBk = true; return nil }

func (c *m4StubConn) ExecContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Result, error) {
	c.queries = append(c.queries, query)
	if c.failMatch != "" && strings.Contains(query, c.failMatch) {
		return nil, errors.New("injected db error")
	}
	return driver.RowsAffected(1), nil
}

func (c *m4StubConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.queries = append(c.queries, query)
	if strings.Contains(query, "FROM problems WHERE code =") {
		return &m4StubRows{cols: []string{"id"}, rows: [][]driver.Value{}}, nil
	}
	if strings.Contains(query, "INSERT INTO problems") {
		cols := make([]string, 30)
		vals := make([]driver.Value, 30)
		cols[0], vals[0] = "id", int64(42)
		cols[1], vals[1] = "code", "TESTTX"
		cols[2], vals[2] = "name", "Test TX"
		cols[6], vals[6] = "time_limit", float64(1)
		cols[7], vals[7] = "memory_limit", int64(262144)
		cols[8], vals[8] = "points", float64(100)
		return &m4StubRows{cols: cols, rows: [][]driver.Value{vals}}, nil
	}
	return &m4StubRows{cols: []string{"id"}, rows: [][]driver.Value{}}, nil
}

type m4StubRows struct {
	cols []string
	rows [][]driver.Value
	idx  int
}

func (r *m4StubRows) Columns() []string { return r.cols }
func (r *m4StubRows) Close() error      { return nil }
func (r *m4StubRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}

func TestProblemCreateRollsBackOnLanguageInsertError(t *testing.T) {
	conn := &m4StubConn{failMatch: "INSERT INTO problem_allowed_languages"}
	db := sql.OpenDB(m4StubConnector{conn: conn})
	defer db.Close()

	h := NewProblemHandler(repositories.New(db), nil, nil, nil, nil, nil)
	h.SetQuotaDB(db)

	app := fiber.New()
	app.Post("/problems", h.Create)

	body, _ := json.Marshal(map[string]any{
		"code":         "TESTTX",
		"name":         "Test TX",
		"time_limit":   1.0,
		"memory_limit": 262144,
		"points":       100,
		"language_ids": []int{1, 2},
	})
	req := httptest.NewRequest("POST", "/problems", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	if resp.StatusCode != 500 {
		t.Fatalf("status = %d, want 500", resp.StatusCode)
	}
	if !conn.txStarted || !conn.rolledBk || conn.committed {
		t.Fatalf("tx state started=%v rolledBack=%v committed=%v; want true/true/false",
			conn.txStarted, conn.rolledBk, conn.committed)
	}
}

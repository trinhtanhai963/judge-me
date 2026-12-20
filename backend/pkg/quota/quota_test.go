package quota

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"

	"vnoj-refresh/pkg/storage"
)

// --- Minimal in-memory database/sql driver (zero external deps) ---

type fakeOrgState struct {
	mu       sync.Mutex
	orgs     map[int32]*fakeOrg
	problems map[int32][]string
}

type fakeOrg struct {
	quota int64
	used  int64
}

type fakeDriver struct {
	state *fakeOrgState
}

func (d *fakeDriver) Open(string) (driver.Conn, error) {
	return &fakeConn{state: d.state}, nil
}

type fakeConn struct {
	state *fakeOrgState
}

func (c *fakeConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unsupported") }
func (c *fakeConn) Close() error                        { return nil }
func (c *fakeConn) Begin() (driver.Tx, error)           { return nil, errors.New("unsupported") }

func (c *fakeConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	c.state.mu.Lock()
	defer c.state.mu.Unlock()

	q := strings.Join(strings.Fields(query), " ")
	switch {
	case strings.Contains(q, "storage_used_bytes = COALESCE(storage_used_bytes, 0) + $2"):
		orgID := int32(args[0].Value.(int64))
		delta := args[1].Value.(int64)
		org, ok := c.state.orgs[orgID]
		if !ok {
			return driver.RowsAffected(0), nil
		}
		limit := org.quota
		if limit == 0 {
			limit = DefaultQuotaBytes
		}
		if org.used+delta > limit {
			return driver.RowsAffected(0), nil
		}
		org.used += delta
		return driver.RowsAffected(1), nil
	case strings.Contains(q, "GREATEST(COALESCE(storage_used_bytes, 0) - $2, 0)"):
		orgID := int32(args[0].Value.(int64))
		delta := args[1].Value.(int64)
		org, ok := c.state.orgs[orgID]
		if !ok {
			return driver.RowsAffected(0), nil
		}
		org.used -= delta
		if org.used < 0 {
			org.used = 0
		}
		return driver.RowsAffected(1), nil
	case strings.Contains(q, "SET storage_used_bytes = $2 WHERE id = $1"):
		orgID := int32(args[0].Value.(int64))
		used := args[1].Value.(int64)
		org, ok := c.state.orgs[orgID]
		if !ok {
			return driver.RowsAffected(0), nil
		}
		org.used = used
		return driver.RowsAffected(1), nil
	default:
		return nil, errors.New("unexpected exec: " + q)
	}
}

func (c *fakeConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.state.mu.Lock()
	defer c.state.mu.Unlock()

	q := strings.Join(strings.Fields(query), " ")
	switch {
	case q == "SELECT id FROM organizations":
		rows := make([][]driver.Value, 0, len(c.state.orgs))
		for id := range c.state.orgs {
			rows = append(rows, []driver.Value{int64(id)})
		}
		return &fakeRows{cols: []string{"id"}, data: rows}, nil
	case strings.Contains(q, "SELECT code FROM problems WHERE organization_id = $1"):
		orgID := int32(args[0].Value.(int64))
		var rows [][]driver.Value
		for _, code := range c.state.problems[orgID] {
			rows = append(rows, []driver.Value{code})
		}
		return &fakeRows{cols: []string{"code"}, data: rows}, nil
	case strings.Contains(q, "SELECT organization_id, code FROM problems"):
		var rows [][]driver.Value
		for orgID, codes := range c.state.problems {
			for _, code := range codes {
				rows = append(rows, []driver.Value{int64(orgID), code})
			}
		}
		return &fakeRows{cols: []string{"organization_id", "code"}, data: rows}, nil
	default:
		return nil, errors.New("unexpected query: " + q)
	}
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

type fakeConnector struct {
	drv *fakeDriver
}

func (c fakeConnector) Connect(context.Context) (driver.Conn, error) { return c.drv.Open("") }
func (c fakeConnector) Driver() driver.Driver                        { return c.drv }

func newFakeDB(state *fakeOrgState) *sql.DB {
	return sql.OpenDB(fakeConnector{drv: &fakeDriver{state: state}})
}

func TestReserveAndReleaseBytes(t *testing.T) {
	state := &fakeOrgState{
		orgs: map[int32]*fakeOrg{
			1: {quota: 100, used: 20},
		},
	}
	db := newFakeDB(state)
	defer db.Close()
	ctx := context.Background()

	if err := ReserveBytes(ctx, db, 1, 50); err != nil {
		t.Fatalf("expected reserve 50 to succeed, got %v", err)
	}
	if state.orgs[1].used != 70 {
		t.Fatalf("expected used=70, got %d", state.orgs[1].used)
	}
	if err := ReserveBytes(ctx, db, 1, 40); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("expected ErrQuotaExceeded, got %v", err)
	}
	if state.orgs[1].used != 70 {
		t.Fatalf("failed reserve must not mutate used, got %d", state.orgs[1].used)
	}
	if err := ReleaseBytes(ctx, db, 1, 999); err != nil {
		t.Fatalf("release failed: %v", err)
	}
	if state.orgs[1].used != 0 {
		t.Fatalf("release must clamp at 0, got %d", state.orgs[1].used)
	}
}

func TestReconcileAllOrgs(t *testing.T) {
	dir := t.TempDir()
	store, err := storage.NewLocalStorage(dir)
	if err != nil {
		t.Fatalf("NewLocalStorage: %v", err)
	}
	if _, err := store.Save("p1/01.in", bytes.NewReader([]byte("hello"))); err != nil {
		t.Fatalf("save p1/01.in: %v", err)
	}
	if _, err := store.Save("p1/01.out", bytes.NewReader([]byte("world!"))); err != nil {
		t.Fatalf("save p1/01.out: %v", err)
	}
	if _, err := store.Save("p2/01.in", bytes.NewReader([]byte("1234"))); err != nil {
		t.Fatalf("save p2/01.in: %v", err)
	}

	state := &fakeOrgState{
		orgs: map[int32]*fakeOrg{
			1: {quota: 1024, used: 999}, // stale counter
			2: {quota: 1024, used: 500}, // no problems -> must reset to 0
		},
		problems: map[int32][]string{
			1: {"p1", "p2", "missing_dir"},
		},
	}
	db := newFakeDB(state)
	defer db.Close()

	totals, err := ReconcileAllOrgs(context.Background(), db, store)
	if err != nil {
		t.Fatalf("ReconcileAllOrgs failed: %v", err)
	}
	if totals[1] != 15 || state.orgs[1].used != 15 {
		t.Fatalf("expected org 1 used=15, got map=%d db=%d", totals[1], state.orgs[1].used)
	}
	if totals[2] != 0 || state.orgs[2].used != 0 {
		t.Fatalf("expected org 2 used=0, got map=%d db=%d", totals[2], state.orgs[2].used)
	}
}

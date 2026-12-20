package services

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"io"
	"strings"
	"testing"
	"time"
)

// TestSubmitValidationRules covers the pure input checks Submit performs
// before it touches the database.
func TestSubmitValidationRules(t *testing.T) {
	tests := []struct {
		name   string
		source string
		want   error
	}{
		{"empty", "", ErrEmptySource},
		{"whitespace only", "   \n\t ", ErrEmptySource},
		{"too long", strings.Repeat("x", MaxSourceLength+1), ErrSourceTooLong},
		{"at the limit", strings.Repeat("x", MaxSourceLength), nil},
		{"normal", "int main(){}", nil},
	}

	for _, tt := range tests {
		got := validateSource(tt.source)
		if got != tt.want {
			t.Errorf("%s: validateSource = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestRejudgePriorityBelowNormal(t *testing.T) {
	// Rejudges must sort after live submissions (priority 0).
	if RejudgePriority <= 0 {
		t.Errorf("RejudgePriority = %d, want a value above the normal priority", RejudgePriority)
	}
}

func TestNullStringPtr(t *testing.T) {
	if nullStringPtr(nil) != nil {
		t.Error("nil pointer should stay NULL")
	}
	empty := ""
	if nullStringPtr(&empty) != nil {
		t.Error("pointer to an empty string should map to NULL")
	}
	value := "AC"
	if got := nullStringPtr(&value); got == nil || *got != "AC" {
		t.Errorf("nullStringPtr(&\"AC\") = %v, want pointer to AC", got)
	}
}

type pretestStubDriver struct{}
type pretestStubConn struct {
	queries *[]string
}
type pretestStubTx struct{}
type pretestStubRows struct{ done bool }

func (d *pretestStubDriver) Open(_ string) (driver.Conn, error) {
	return &pretestStubConn{queries: &[]string{}}, nil
}

type sharedPretestDriver struct {
	queries []string
}

func (d *sharedPretestDriver) Open(_ string) (driver.Conn, error) {
	return &pretestStubConn{queries: &d.queries}, nil
}
func (c *pretestStubConn) Prepare(_ string) (driver.Stmt, error) { return nil, nil }
func (c *pretestStubConn) Close() error                        { return nil }
func (c *pretestStubConn) Begin() (driver.Tx, error)           { return &pretestStubTx{}, nil }
func (c *pretestStubConn) ExecContext(_ context.Context, q string, _ []driver.NamedValue) (driver.Result, error) {
	*c.queries = append(*c.queries, q)
	return driver.RowsAffected(1), nil
}
func (c *pretestStubConn) QueryContext(_ context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
	*c.queries = append(*c.queries, q)
	return &pretestStubRows{}, nil
}
func (t *pretestStubTx) Commit() error   { return nil }
func (t *pretestStubTx) Rollback() error { return nil }
func (r *pretestStubRows) Columns() []string {
	return []string{"run_pretests_only"}
}
func (r *pretestStubRows) Close() error { return nil }
func (r *pretestStubRows) Next(dest []driver.Value) error {
	if r.done {
		return io.EOF
	}
	r.done = true
	dest[0] = true
	return nil
}

// TestMarkContestSubmissionPretestedSingleConnPool ensures pretest lookup and
// update run inside the caller's tx so MaxOpenConns=1 never deadlocks.
func TestMarkContestSubmissionPretestedSingleConnPool(t *testing.T) {
	drv := &sharedPretestDriver{}
	sql.Register("pretest_stub_single_conn", drv)
	db, err := sql.Open("pretest_stub_single_conn", "")
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("BeginTx: %v", err)
	}
	if err := markContestSubmissionPretested(ctx, tx, 10, 42); err != nil {
		_ = tx.Rollback()
		t.Fatalf("markContestSubmissionPretested: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if len(drv.queries) != 2 {
		t.Fatalf("expected 2 queries on tx, got %d", len(drv.queries))
	}
}

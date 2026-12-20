package services

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"

	"vnoj-refresh/internal/repositories"
)

type svcStubConn struct {
	queries     []string
	subs        [][]driver.Value
	failSubID   int64
	updatedRows map[int64]float64
}

type svcStubConnector struct{ conn *svcStubConn }

func (c svcStubConnector) Connect(context.Context) (driver.Conn, error) { return c.conn, nil }
func (c svcStubConnector) Driver() driver.Driver                        { return svcStubDriver{} }

type svcStubDriver struct{}

func (svcStubDriver) Open(string) (driver.Conn, error) { return nil, errors.New("unused") }

func (c *svcStubConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unused") }
func (c *svcStubConn) Close() error                        { return nil }
func (c *svcStubConn) Begin() (driver.Tx, error)           { return nil, errors.New("unused") }

func (c *svcStubConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	c.queries = append(c.queries, query)
	if strings.Contains(query, "UPDATE submissions") && strings.Contains(query, "SET points =") && len(args) >= 2 {
		id := args[0].Value.(int64)
		pts := args[1].Value.(float64)
		if id == c.failSubID {
			return nil, errors.New("row write failed")
		}
		if c.updatedRows != nil {
			c.updatedRows[id] = pts
		}
	}
	return driver.RowsAffected(1), nil
}

func (c *svcStubConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.queries = append(c.queries, query)
	switch {
	case strings.Contains(query, "FROM problems WHERE id ="):
		cols := make([]string, 30)
		vals := make([]driver.Value, 30)
		vals[0] = int64(1)
		vals[1] = "P1"
		vals[2] = "Prob 1"
		vals[6] = float64(1)
		vals[7] = int64(262144)
		vals[8] = float64(100)
		vals[9] = true
		return &svcStubRows{cols: cols, rows: [][]driver.Value{vals}}, nil
	case strings.Contains(query, "ListProblemSubmissionsForRescore"):
		return &svcStubRows{cols: []string{"id", "case_points", "case_total"}, rows: c.subs}, nil
	case strings.Contains(query, "GetUserBestSubmissionsPerProblem"):
		return &svcStubRows{
			cols: []string{"problem_id", "points"},
			rows: [][]driver.Value{{int64(10), float64(10)}},
		}, nil
	case strings.Contains(query, "GetUserSolvedCount"):
		return &svcStubRows{cols: []string{"count"}, rows: [][]driver.Value{{int64(1)}}}, nil
	default:
		return &svcStubRows{cols: []string{"id"}, rows: [][]driver.Value{}}, nil
	}
}

type svcStubRows struct {
	cols []string
	rows [][]driver.Value
	idx  int
}

func (r *svcStubRows) Columns() []string { return r.cols }
func (r *svcStubRows) Close() error      { return nil }
func (r *svcStubRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}

func TestUserCalculatePointsFiltersPublicNonOrgProblems(t *testing.T) {
	conn := &svcStubConn{}
	db := sql.OpenDB(svcStubConnector{conn: conn})
	defer db.Close()

	svc := NewUserService(repositories.New(db), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := svc.CalculatePoints(context.Background(), 7); err != nil {
		t.Fatalf("CalculatePoints: %v", err)
	}
	foundFilter := false
	for _, q := range conn.queries {
		if strings.Contains(q, "GetUserBestSubmissionsPerProblem") &&
			strings.Contains(q, "is_public IS TRUE") &&
			strings.Contains(q, "is_organization_private") &&
			strings.Contains(q, "deleted_at IS NULL") {
			foundFilter = true
		}
	}
	if !foundFilter {
		t.Fatalf("expected public/non-org/non-deleted filter in GetUserBestSubmissionsPerProblem; got queries: %v", conn.queries)
	}
}

func TestProblemRescoreBatchResumeAndErrorCount(t *testing.T) {
	conn := &svcStubConn{
		failSubID: 2,
		subs: [][]driver.Value{
			{int64(3), float64(5), float64(10)},
			{int64(1), float64(10), float64(10)},
			{int64(2), float64(1), float64(10)},
		},
		updatedRows: map[int64]float64{},
	}
	db := sql.OpenDB(svcStubConnector{conn: conn})
	defer db.Close()

	svc := NewProblemService(repositories.New(db), nil)
	b1, err := svc.RescoreBatch(context.Background(), 1, 0, 2)
	if err != nil {
		t.Fatalf("batch 1: %v", err)
	}
	if b1.Updated != 1 || b1.Failed != 1 || b1.LastID != 2 || b1.Done {
		t.Fatalf("batch 1 = %+v, want Updated=1 Failed=1 LastID=2 Done=false", b1)
	}

	b2, err := svc.RescoreBatch(context.Background(), 1, b1.LastID, 2)
	if err != nil {
		t.Fatalf("batch 2: %v", err)
	}
	if b2.Updated != 1 || b2.Failed != 0 || b2.LastID != 3 || !b2.Done {
		t.Fatalf("batch 2 = %+v, want Updated=1 Failed=0 LastID=3 Done=true", b2)
	}
	if conn.updatedRows[1] != 100 || conn.updatedRows[3] != 50 {
		t.Fatalf("updatedRows = %v, want {1:100, 3:50}", conn.updatedRows)
	}
}

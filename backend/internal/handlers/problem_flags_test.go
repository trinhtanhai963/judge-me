package handlers

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"

	"vnoj-refresh/internal/handlers/middleware"
	"vnoj-refresh/internal/repositories"
	"vnoj-refresh/internal/services"
)

type flagsStubConn struct {
	manualManaged bool
	tcMode        string
	resultMode    string
	allowFeedback bool
	inContest     bool
}

type flagsStubConnector struct{ conn *flagsStubConn }

func (c flagsStubConnector) Connect(context.Context) (driver.Conn, error) { return c.conn, nil }
func (c flagsStubConnector) Driver() driver.Driver                        { return flagsStubDriver{} }

type flagsStubDriver struct{}

func (flagsStubDriver) Open(string) (driver.Conn, error) { return nil, errors.New("unused") }

func (c *flagsStubConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unused") }
func (c *flagsStubConn) Close() error                        { return nil }
func (c *flagsStubConn) Begin() (driver.Tx, error)           { return nil, errors.New("unused") }
func (c *flagsStubConn) ExecContext(context.Context, string, []driver.NamedValue) (driver.Result, error) {
	return driver.RowsAffected(1), nil
}

func (c *flagsStubConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	switch {
	case strings.Contains(query, "FROM problems WHERE code =") || strings.Contains(query, "FROM problems WHERE id ="):
		cols := make([]string, 30)
		vals := make([]driver.Value, 30)
		vals[0] = int64(10)
		vals[1] = "FLAGTEST"
		vals[2] = "Flag Test"
		vals[6] = float64(1)
		vals[7] = int64(262144)
		vals[8] = float64(100)
		vals[11] = true
		vals[14] = c.manualManaged
		vals[17] = c.tcMode
		vals[18] = c.resultMode
		vals[19] = c.allowFeedback
		return &m4StubRows{cols: cols, rows: [][]driver.Value{vals}}, nil
	case strings.Contains(query, "GetSubmissionWithDetails"):
		cols := make([]string, 34)
		vals := make([]driver.Value, 34)
		vals[0] = int64(99)
		vals[1] = int64(7)
		vals[2] = int64(10)
		vals[3] = int64(1)
		vals[10] = "D"
		vals[11] = "AC"
		if c.inContest {
			vals[19] = int64(5)
		}
		vals[21] = "FLAGTEST"
		vals[22] = "Flag Test"
		vals[23] = float64(100)
		vals[29] = "CPP17"
		vals[30] = "C++17"
		vals[33] = "alice"
		return &m4StubRows{cols: cols, rows: [][]driver.Value{vals}}, nil
	case strings.Contains(query, "GetSubmissionTestCases"):
		cols := []string{"id", "submission_id", "position", "status", "time", "memory", "points", "total", "batch", "feedback", "extended_feedback", "output"}
		return &m4StubRows{cols: cols, rows: [][]driver.Value{
			{int64(1), int64(99), int64(1), "AC", 0.01, 1024.0, 5.0, 5.0, int64(1), "fb1", "ext1", "out1"},
			{int64(2), int64(99), int64(2), "WA", 0.02, 1024.0, 0.0, 5.0, int64(1), "fb2", "ext2", "out2"},
			{int64(3), int64(99), int64(3), "AC", 0.01, 1024.0, 5.0, 5.0, int64(2), "fb3", "ext3", "out3"},
		}}, nil
	case strings.Contains(query, "GetSubmissionSource"):
		return &m4StubRows{cols: []string{"source"}, rows: [][]driver.Value{{"int main(){}"}}}, nil
	case strings.Contains(query, "IsProblemEditable") || strings.Contains(query, "problem_authors"):
		return &m4StubRows{cols: []string{"exists"}, rows: [][]driver.Value{}}, nil
	case strings.Contains(query, "GetSubmissionVisibilityInfo") || strings.Contains(query, "submission_source_visibility_mode"):
		return &m4StubRows{cols: []string{"user_id", "problem_id", "submission_source_visibility_mode"}, rows: [][]driver.Value{{int64(7), int64(10), "A"}}}, nil
	default:
		return &m4StubRows{cols: []string{"id"}, rows: [][]driver.Value{}}, nil
	}
}

func TestManuallyManagedBlocksTestDataMutations(t *testing.T) {
	conn := &flagsStubConn{manualManaged: true, tcMode: "O", resultMode: "A", allowFeedback: true}
	db := sql.OpenDB(flagsStubConnector{conn: conn})
	defer db.Close()

	h := NewProblemHandler(repositories.New(db), nil, nil, nil, nil, nil)
	app := fiber.New()
	app.Post("/problems/:code/testdata", h.UploadTestData)
	app.Delete("/problems/:code/testdata/files/*", h.DeleteTestDataFile)

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", "1.in")
	_, _ = fw.Write([]byte("1 2\n"))
	_ = mw.Close()

	req := httptest.NewRequest("POST", "/problems/FLAGTEST/testdata", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := app.Test(req)
	if err != nil || resp.StatusCode != 409 {
		t.Fatalf("upload status=%d err=%v, want 409", resp.StatusCode, err)
	}

	req = httptest.NewRequest("DELETE", "/problems/FLAGTEST/testdata/files/1.in", nil)
	resp, err = app.Test(req)
	if err != nil || resp.StatusCode != 409 {
		t.Fatalf("delete status=%d err=%v, want 409", resp.StatusCode, err)
	}
}

func TestSubmissionTestcaseVisibilityModes(t *testing.T) {
	cases := []struct {
		name          string
		tcMode        string
		resultMode    string
		allowFeedback bool
		inContest     bool
		wantCases     int
		wantOutput    bool
		wantFeedback  bool
	}{
		{"O hides output", "O", "A", true, false, 3, false, true},
		{"C hides output in contest", "C", "A", true, true, 3, false, true},
		{"C shows output outside contest", "C", "A", true, false, 3, true, true},
		{"A shows output and hides feedback when disabled", "A", "A", false, true, 3, true, false},
		{"B shows one row per batch", "A", "B", true, false, 2, true, true},
		{"S hides all cases", "A", "S", true, false, 0, false, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conn := &flagsStubConn{
				tcMode:        tc.tcMode,
				resultMode:    tc.resultMode,
				allowFeedback: tc.allowFeedback,
				inContest:     tc.inContest,
			}
			db := sql.OpenDB(flagsStubConnector{conn: conn})
			defer db.Close()

			repo := repositories.New(db)
			perms := services.NewPermissionService(repo, db)
			h := NewSubmissionHandler(repo, nil, nil, perms)

			app := fiber.New()
			app.Use(func(c *fiber.Ctx) error {
				c.Locals(middleware.LocalUserID, int32(7))
				c.Locals(middleware.LocalIsStaff, false)
				return c.Next()
			})
			app.Get("/submissions/:id", h.Get)

			resp, err := app.Test(httptest.NewRequest("GET", "/submissions/99", nil))
			if err != nil || resp.StatusCode != 200 {
				raw, _ := io.ReadAll(resp.Body)
				t.Fatalf("status=%d err=%v body=%s", resp.StatusCode, err, raw)
			}
			var payload struct {
				TestCases []repositories.SubmissionTestCase `json:"test_cases"`
			}
			raw, _ := io.ReadAll(resp.Body)
			if err := json.Unmarshal(raw, &payload); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if len(payload.TestCases) != tc.wantCases {
				t.Fatalf("len(test_cases) = %d, want %d", len(payload.TestCases), tc.wantCases)
			}
			if tc.wantCases > 0 {
				gotOut := payload.TestCases[0].Output != nil
				gotFB := payload.TestCases[0].Feedback != nil
				if gotOut != tc.wantOutput {
					t.Errorf("hasOutput = %v, want %v", gotOut, tc.wantOutput)
				}
				if gotFB != tc.wantFeedback {
					t.Errorf("hasFeedback = %v, want %v", gotFB, tc.wantFeedback)
				}
			}
		})
	}
}

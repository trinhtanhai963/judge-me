package handlers

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"

	"vnoj-refresh/internal/cache"
	"vnoj-refresh/internal/handlers/middleware"
	"vnoj-refresh/internal/queue"
	"vnoj-refresh/internal/repositories"
	"vnoj-refresh/pkg/plagiarism"
)

type stubQueryHandler func(query string, args []driver.NamedValue) (driver.Rows, error)

type contestStubConnector struct {
	handler stubQueryHandler
}

func (c *contestStubConnector) Connect(context.Context) (driver.Conn, error) {
	return &contestStubConn{handler: c.handler}, nil
}

func (c *contestStubConnector) Driver() driver.Driver { return contestStubDriver{} }

type contestStubDriver struct{}

func (contestStubDriver) Open(string) (driver.Conn, error) { return nil, driver.ErrSkip }

type contestStubConn struct {
	handler stubQueryHandler
}

func (c *contestStubConn) Prepare(string) (driver.Stmt, error) { return nil, driver.ErrSkip }
func (c *contestStubConn) Close() error                        { return nil }
func (c *contestStubConn) Begin() (driver.Tx, error)           { return contestStubTx{}, nil }

func (c *contestStubConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	return c.handler(query, args)
}

func (c *contestStubConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	_, err := c.handler(query, args)
	if err != nil {
		return nil, err
	}
	return driver.RowsAffected(1), nil
}

type contestStubTx struct{}

func (contestStubTx) Commit() error   { return nil }
func (contestStubTx) Rollback() error { return nil }

type contestStubRows struct {
	cols []string
	data [][]driver.Value
	idx  int
}

func (r *contestStubRows) Columns() []string { return r.cols }
func (r *contestStubRows) Close() error      { return nil }
func (r *contestStubRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.data) {
		return io.EOF
	}
	copy(dest, r.data[r.idx])
	r.idx++
	return nil
}

func newStubDB(fn stubQueryHandler) *sql.DB {
	return sql.OpenDB(&contestStubConnector{handler: fn})
}

func boolP(v bool) *bool    { return &v }
func strP(v string) *string { return &v }
func i32P(v int32) *int32   { return &v }

func contestRowValues(c repositories.Contest) []driver.Value {
	return []driver.Value{
		c.ID, c.Key, c.Name, nil, nil,
		c.StartTime, c.EndTime, nil, nil, nil,
		c.FrozenLastMinutes, c.IsVisible, c.IsRated, c.IsOrganizationPrivate, nil,
		c.ScoreboardVisibility, nil, nil, c.FormatName, nil,
		nil, nil, nil, nil, nil,
		nil, nil, nil, nil, nil, nil,
	}
}

var contestCols = []string{
	"id", "key", "name", "description", "terms",
	"start_time", "end_time", "registration_start", "registration_end", "time_limit",
	"frozen_last_minutes", "is_visible", "is_rated", "is_organization_private", "hide_problem_tags",
	"scoreboard_visibility", "run_pretests_only", "use_clarifications", "format_name", "format_config",
	"og_image", "summary", "access_code", "banned_users_reason", "points_precision",
	"rate_all", "organization_id", "created_at", "rate_disqualified", "rating_floor", "rating_ceiling",
}

func newTestContestApp(h *ContestExtrasHandler, userID int32, isStaff bool) *fiber.App {
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error {
		if userID > 0 {
			c.Locals(middleware.LocalUserID, userID)
		}
		c.Locals(middleware.LocalIsStaff, isStaff)
		return c.Next()
	})
	app.Get("/contests.ics", h.ICalFeed)
	app.Get("/contests/:key/replay", h.Replay)
	app.Get("/contests/:key/event-feed", h.EventFeed)
	app.Get("/contests/:key/stats", h.Stats)
	app.Get("/contests/:key/export", h.ExportContest)
	app.Post("/contests/:key/plagiarism", h.RunPlagiarism)
	return app
}

func TestReplayPrivateContestDeniedBeforeCache(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	privContest := repositories.Contest{
		ID:                    1,
		Key:                   "priv1",
		Name:                  "Secret Contest",
		StartTime:             now.Add(-3 * time.Hour),
		EndTime:               now.Add(-1 * time.Hour),
		IsVisible:             boolP(false),
		IsOrganizationPrivate: boolP(true),
		ScoreboardVisibility:  strP("V"),
	}

	db := newStubDB(func(query string, args []driver.NamedValue) (driver.Rows, error) {
		if strings.Contains(query, "FROM contests") && strings.Contains(query, "WHERE key =") {
			return &contestStubRows{cols: contestCols, data: [][]driver.Value{contestRowValues(privContest)}}, nil
		}
		return &contestStubRows{cols: []string{"x"}}, nil
	})
	defer db.Close()

	store := cache.NewFakeStore()
	h := NewContestExtrasHandler(db, repositories.New(db), store)
	h.now = func() time.Time { return now }

	// Seed cache BEFORE request to prove auth check runs BEFORE cache read!
	gz, err := gzipBytes([]byte(`{"secret":"must-not-leak"}`))
	if err != nil {
		t.Fatal(err)
	}
	h.storeReplayGzip(context.Background(), privContest, false, gz, len(gz), time.Hour)
	cache.SetJSON(context.Background(), store, "contest-stats:priv1:live", fiber.Map{"secret": "nope"}, time.Hour)

	app := newTestContestApp(h, 42, false)
	for _, path := range []string{"/contests/priv1/replay", "/contests/priv1/event-feed", "/contests/priv1/stats"} {
		resp, err := app.Test(httptest.NewRequest(http.MethodGet, path, nil))
		if err != nil {
			t.Fatalf("%s error: %v", path, err)
		}
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("%s status = %d, want 403 (body=%s)", path, resp.StatusCode, string(body))
		}
		if strings.Contains(string(body), "must-not-leak") {
			t.Fatalf("%s leaked cached private data", path)
		}
	}
}

func TestReplayFreezeMaskingGzipAndCacheHeaders(t *testing.T) {
	now := time.Date(2026, 6, 1, 11, 30, 0, 0, time.UTC)
	start := now.Add(-90 * time.Minute)
	end := now.Add(30 * time.Minute) // frozen_last_minutes=60 -> frozenAt = now-30m
	activeContest := repositories.Contest{
		ID:                    2,
		Key:                   "live1",
		Name:                  "Live Frozen Contest",
		StartTime:             start,
		EndTime:               end,
		FrozenLastMinutes:     i32P(60),
		IsVisible:             boolP(true),
		IsOrganizationPrivate: boolP(false),
		ScoreboardVisibility:  strP("V"),
	}

	subBefore := start.Add(10 * time.Minute)
	subAfter := now.Add(-10 * time.Minute) // inside freeze window!

	db := newStubDB(func(query string, args []driver.NamedValue) (driver.Rows, error) {
		switch {
		case strings.Contains(query, "FROM contests") && strings.Contains(query, "WHERE key ="):
			return &contestStubRows{cols: contestCols, data: [][]driver.Value{contestRowValues(activeContest)}}, nil
		case strings.Contains(query, "FROM contest_problems"):
			return &contestStubRows{cols: []string{"code"}, data: [][]driver.Value{{"A"}}}, nil
		case strings.Contains(query, "FROM contest_submissions"):
			return &contestStubRows{
				cols: []string{"id", "username", "code", "date", "result", "points"},
				data: [][]driver.Value{
					{int64(1), "alice", "A", subBefore, "AC", float64(100)},
					{int64(2), "bob", "A", subAfter, "AC", float64(100)},
				},
			}, nil
		}
		return &contestStubRows{cols: []string{"x"}}, nil
	})
	defer db.Close()

	store := cache.NewFakeStore()
	h := NewContestExtrasHandler(db, repositories.New(db), store)
	h.now = func() time.Time { return now }

	// Non-staff gets frozen view with gzip and private, no-store.
	userApp := newTestContestApp(h, 10, false)
	req := httptest.NewRequest(http.MethodGet, "/contests/live1/replay", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	resp, err := userApp.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "private, no-store" {
		t.Fatalf("Cache-Control = %q, want private, no-store", cc)
	}
	if ce := resp.Header.Get("Content-Encoding"); ce != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", ce)
	}
	gr, err := gzip.NewReader(resp.Body)
	if err != nil {
		t.Fatalf("gzip decode failed: %v", err)
	}
	raw, _ := io.ReadAll(gr)
	gr.Close()

	var snap ReplaySnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatalf("json unmarshal failed: %v", err)
	}
	if !snap.IsFrozen || len(snap.Events) != 2 {
		t.Fatalf("unexpected frozen snapshot: %+v", snap)
	}
	if snap.Events[0].Result != "AC" || snap.Events[0].Points != 100 || snap.Events[0].Frozen {
		t.Fatalf("pre-freeze event altered: %+v", snap.Events[0])
	}
	if snap.Events[1].Result != "PENDING" || snap.Events[1].Points != 0 || !snap.Events[1].Frozen {
		t.Fatalf("post-freeze event leaked! %+v", snap.Events[1])
	}

	// Staff with ?unfrozen=1 gets live view (separate cache key!) with bob's AC visible.
	staffApp := newTestContestApp(h, 1, true)
	resp2, err := staffApp.Test(httptest.NewRequest(http.MethodGet, "/contests/live1/replay?unfrozen=1", nil))
	if err != nil {
		t.Fatal(err)
	}
	var liveSnap ReplaySnapshot
	if err := json.NewDecoder(resp2.Body).Decode(&liveSnap); err != nil {
		t.Fatalf("staff decode failed: %v", err)
	}
	if liveSnap.IsFrozen || liveSnap.Events[1].Result != "AC" || liveSnap.Events[1].Points != 100 {
		t.Fatalf("staff unfrozen replay wrong: %+v", liveSnap)
	}
	if cc := resp2.Header.Get("Cache-Control"); cc != "private, no-store" {
		t.Fatalf("staff unfrozen Cache-Control = %q, want private, no-store", cc)
	}

	// Non-staff requesting ?unfrozen=1 MUST still see frozen data.
	resp3, err := userApp.Test(httptest.NewRequest(http.MethodGet, "/contests/live1/replay?unfrozen=1", nil))
	if err != nil {
		t.Fatal(err)
	}
	var stillFrozen ReplaySnapshot
	_ = json.NewDecoder(resp3.Body).Decode(&stillFrozen)
	if !stillFrozen.IsFrozen || stillFrozen.Events[1].Result != "PENDING" {
		t.Fatalf("non-staff bypassed freeze via ?unfrozen=1: %+v", stillFrozen)
	}

	// InvalidateContestReplay removes both cache variants.
	h.InvalidateContestReplay(context.Background(), "live1")
	if _, hit := h.loadReplayGzip(context.Background(), activeContest, true); hit {
		t.Fatal("frozen cache key survived InvalidateContestReplay")
	}
	if _, hit := h.loadReplayGzip(context.Background(), activeContest, false); hit {
		t.Fatal("live cache key survived InvalidateContestReplay")
	}
}

func TestReplayPublicEndedIsImmutable(t *testing.T) {
	now := time.Date(2026, 6, 1, 15, 0, 0, 0, time.UTC)
	endedContest := repositories.Contest{
		ID:                    3,
		Key:                   "past1",
		Name:                  "Public Past Contest",
		StartTime:             now.Add(-5 * time.Hour),
		EndTime:               now.Add(-1 * time.Hour),
		FrozenLastMinutes:     i32P(30),
		IsVisible:             boolP(true),
		IsOrganizationPrivate: boolP(false),
		ScoreboardVisibility:  strP("V"),
	}
	db := newStubDB(func(query string, args []driver.NamedValue) (driver.Rows, error) {
		if strings.Contains(query, "FROM contests") && strings.Contains(query, "WHERE key =") {
			return &contestStubRows{cols: contestCols, data: [][]driver.Value{contestRowValues(endedContest)}}, nil
		}
		if strings.Contains(query, "FROM contest_problems") {
			return &contestStubRows{cols: []string{"code"}}, nil
		}
		if strings.Contains(query, "FROM contest_submissions") {
			return &contestStubRows{cols: []string{"id", "username", "code", "date", "result", "points"}}, nil
		}
		return &contestStubRows{cols: []string{"x"}}, nil
	})
	defer db.Close()

	h := NewContestExtrasHandler(db, repositories.New(db), cache.NewFakeStore())
	h.now = func() time.Time { return now }
	app := newTestContestApp(h, 0, false)

	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/contests/past1/replay", nil))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if got := resp.Header.Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Fatalf("Cache-Control = %q, want immutable public", got)
	}
}

func TestEventFeedFreezeSuppressesJudgements(t *testing.T) {
	now := time.Date(2026, 6, 1, 11, 30, 0, 0, time.UTC)
	start := now.Add(-90 * time.Minute)
	end := now.Add(30 * time.Minute)
	contest := repositories.Contest{
		ID:                    4,
		Key:                   "clics1",
		Name:                  "CLICS Frozen",
		StartTime:             start,
		EndTime:               end,
		FrozenLastMinutes:     i32P(60),
		IsVisible:             boolP(true),
		IsOrganizationPrivate: boolP(false),
		ScoreboardVisibility:  strP("V"),
	}

	db := newStubDB(func(query string, args []driver.NamedValue) (driver.Rows, error) {
		switch {
		case strings.Contains(query, "FROM contests") && strings.Contains(query, "WHERE key ="):
			return &contestStubRows{cols: contestCols, data: [][]driver.Value{contestRowValues(contest)}}, nil
		case strings.Contains(query, "FROM contest_participations cp"):
			return &contestStubRows{cols: []string{"id", "username"}, data: [][]driver.Value{{int64(7), "alice"}}}, nil
		case strings.Contains(query, "FROM contest_problems cp"):
			return &contestStubRows{cols: []string{"code", "name", "label", "order"}, data: [][]driver.Value{{"A", "Sum", "A", int64(0)}}}, nil
		case strings.Contains(query, "FROM submissions s"):
			return &contestStubRows{
				cols: []string{"id", "user_id", "code", "key", "date", "result", "time"},
				data: [][]driver.Value{
					{int64(1), int64(7), "A", "CPP17", start.Add(10 * time.Minute), "AC", float64(0.1)},
					{int64(2), int64(7), "A", "CPP17", now.Add(-5 * time.Minute), "WA", float64(0.2)},
				},
			}, nil
		}
		return &contestStubRows{cols: []string{"x"}}, nil
	})
	defer db.Close()

	h := NewContestExtrasHandler(db, repositories.New(db), cache.NewFakeStore())
	h.now = func() time.Time { return now }
	app := newTestContestApp(h, 7, false)

	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/contests/clics1/event-feed", nil))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	var types []string
	var judgementIDs []string
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		var ev struct {
			Type string `json:"type"`
			ID   string `json:"id"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &ev); err != nil {
			t.Fatalf("invalid NDJSON line %q: %v", scanner.Text(), err)
		}
		types = append(types, ev.Type)
		if ev.Type == "judgements" {
			judgementIDs = append(judgementIDs, ev.ID)
		}
	}
	joined := strings.Join(types, ",")
	for _, want := range []string{"contests", "teams", "problems", "submissions", "judgements"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing CLICS event type %q in %s", want, joined)
		}
	}
	if len(judgementIDs) != 1 || judgementIDs[0] != "1" {
		t.Fatalf("expected only pre-freeze judgement [1], got %v", judgementIDs)
	}
}

func TestICalEscapingAndETag304(t *testing.T) {
	if got := escapeICalText(`A\B;C,D` + "\r\n" + "E\nF"); got != `A\\B\;C\,D\nE\nF` {
		t.Fatalf("escapeICalText = %q", got)
	}

	st := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)
	et := st.Add(2 * time.Hour)
	db := newStubDB(func(query string, args []driver.NamedValue) (driver.Rows, error) {
		return &contestStubRows{
			cols: []string{"key", "name", "start_time", "end_time"},
			data: [][]driver.Value{{"c1", "Round 1; Test, Live\nNow", st, et}},
		}, nil
	})
	defer db.Close()

	h := NewContestExtrasHandler(db, repositories.New(db), cache.NewFakeStore())
	app := newTestContestApp(h, 0, false)

	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/contests.ics", nil))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	etag := resp.Header.Get("ETag")
	if resp.StatusCode != http.StatusOK || etag == "" {
		t.Fatalf("status=%d etag=%q", resp.StatusCode, etag)
	}
	if !strings.Contains(string(body), `SUMMARY:Round 1\; Test\, Live\nNow`) {
		t.Fatalf("improper RFC 5545 escaping in:\n%s", string(body))
	}

	req2 := httptest.NewRequest(http.MethodGet, "/contests.ics", nil)
	req2.Header.Set("If-None-Match", etag)
	resp2, err := app.Test(req2)
	if err != nil {
		t.Fatal(err)
	}
	if resp2.StatusCode != http.StatusNotModified {
		t.Fatalf("expected 304 Not Modified, got %d", resp2.StatusCode)
	}
}

func TestStatsSingleQuery(t *testing.T) {
	now := time.Date(2026, 6, 1, 14, 0, 0, 0, time.UTC)
	contest := repositories.Contest{
		ID:                    5,
		Key:                   "stats1",
		Name:                  "Stats Contest",
		StartTime:             now.Add(-2 * time.Hour),
		EndTime:               now.Add(-1 * time.Hour),
		IsVisible:             boolP(true),
		IsOrganizationPrivate: boolP(false),
	}
	var queryCount int
	db := newStubDB(func(query string, args []driver.NamedValue) (driver.Rows, error) {
		if strings.Contains(query, "FROM contests") && strings.Contains(query, "WHERE key =") {
			return &contestStubRows{cols: contestCols, data: [][]driver.Value{contestRowValues(contest)}}, nil
		}
		queryCount++
		return &contestStubRows{
			cols: []string{"kind", "k", "cnt"},
			data: [][]driver.Value{
				{"v", "AC", int64(5)},
				{"v", "WA", int64(3)},
				{"l", "CPP20", int64(8)},
				{"m", "0", int64(2)},
				{"m", "5", int64(6)},
				{"p", "count", int64(4)},
			},
		}, nil
	})
	defer db.Close()

	h := NewContestExtrasHandler(db, repositories.New(db), cache.NewFakeStore())
	h.now = func() time.Time { return now }
	app := newTestContestApp(h, 0, false)

	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/contests/stats1/stats", nil))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || queryCount != 1 {
		t.Fatalf("status=%d queryCount=%d (want 200, 1)", resp.StatusCode, queryCount)
	}
	var parsed map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&parsed)
	if parsed["participants"] != float64(4) {
		t.Fatalf("unexpected participants: %+v", parsed)
	}
	if _, ok := parsed["submissions_per_minute"].(map[string]any); !ok {
		t.Fatalf("missing submissions_per_minute: %+v", parsed)
	}
}

func TestPlagiarismQueueAndMOSSConsentGate(t *testing.T) {
	now := time.Date(2026, 6, 1, 14, 0, 0, 0, time.UTC)
	contest := repositories.Contest{
		ID:                    6,
		Key:                   "plag1",
		Name:                  "Plag Contest",
		StartTime:             now.Add(-2 * time.Hour),
		EndTime:               now.Add(-1 * time.Hour),
		IsVisible:             boolP(true),
		IsOrganizationPrivate: boolP(false),
	}
	db := newStubDB(func(query string, args []driver.NamedValue) (driver.Rows, error) {
		if strings.Contains(query, "FROM contests") && strings.Contains(query, "WHERE key =") {
			return &contestStubRows{cols: contestCols, data: [][]driver.Value{contestRowValues(contest)}}, nil
		}
		if strings.Contains(query, "INSERT INTO plagiarism_reports") {
			return &contestStubRows{cols: []string{"id"}, data: [][]driver.Value{{int64(99)}}}, nil
		}
		return &contestStubRows{cols: []string{"id"}}, nil
	})
	defer db.Close()

	var mu sync.Mutex
	var gotJob *queue.PlagiarismJob
	done := make(chan struct{}, 1)
	pq := queue.NewPlagiarismQueue(1, 4, func(ctx context.Context, job queue.PlagiarismJob) error {
		mu.Lock()
		cp := job
		gotJob = &cp
		mu.Unlock()
		done <- struct{}{}
		return nil
	}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pq.Start(ctx)
	defer pq.Stop()

	h := NewContestExtrasHandler(db, repositories.New(db), cache.NewFakeStore())
	h.SetPlagiarismQueue(pq)
	app := newTestContestApp(h, 1, true)

	// MOSS disabled by default -> 403.
	reqMOSS := httptest.NewRequest(http.MethodPost, "/contests/plag1/plagiarism", bytes.NewBufferString(`{"engine":"moss","allow_external_moss":true}`))
	reqMOSS.Header.Set("Content-Type", "application/json")
	respMOSS, err := app.Test(reqMOSS)
	if err != nil {
		t.Fatal(err)
	}
	if respMOSS.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for disabled MOSS, got %d", respMOSS.StatusCode)
	}

	// Winnowing enqueued asynchronously -> 202 Accepted.
	reqWin := httptest.NewRequest(http.MethodPost, "/contests/plag1/plagiarism", bytes.NewBufferString(`{"engine":"winnowing","min_similarity":0.5}`))
	reqWin.Header.Set("Content-Type", "application/json")
	respWin, err := app.Test(reqWin)
	if err != nil {
		t.Fatal(err)
	}
	if respWin.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202 Accepted for queued winnowing job, got %d", respWin.StatusCode)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for queued plagiarism job")
	}
	mu.Lock()
	defer mu.Unlock()
	if gotJob == nil || gotJob.ReportID != 99 || gotJob.Engine != "winnowing" {
		t.Fatalf("unexpected queued job: %+v", gotJob)
	}

	// Non-staff blocked on ExportContest.
	userApp := newTestContestApp(h, 2, false)
	respExp, err := userApp.Test(httptest.NewRequest(http.MethodGet, "/contests/plag1/export", nil))
	if err != nil {
		t.Fatal(err)
	}
	if respExp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for non-staff export, got %d", respExp.StatusCode)
	}

	// Verify MOSS adapter config still requires both flags.
	h.SetMOSSConfig(plagiarism.MOSSConfig{Enabled: true, UserID: "12345"})
	reqNoConsent := httptest.NewRequest(http.MethodPost, "/contests/plag1/plagiarism", bytes.NewBufferString(`{"engine":"moss","allow_external_moss":true}`))
	reqNoConsent.Header.Set("Content-Type", "application/json")
	respNC, _ := app.Test(reqNoConsent)
	if respNC.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 when AllowExternalMOSS config flag false, got %d", respNC.StatusCode)
	}
}

func TestPrecomputeMissingEndedReplaysAndStatsInvalidation(t *testing.T) {
	now := time.Date(2026, 6, 2, 12, 0, 0, 0, time.UTC)
	c1 := repositories.Contest{
		ID:                    11,
		Key:                   "ended-a",
		Name:                  "Ended A",
		StartTime:             now.Add(-4 * time.Hour),
		EndTime:               now.Add(-2 * time.Hour),
		IsVisible:             boolP(true),
		IsOrganizationPrivate: boolP(false),
	}
	c2 := repositories.Contest{
		ID:                    12,
		Key:                   "ended-b",
		Name:                  "Ended B",
		StartTime:             now.Add(-6 * time.Hour),
		EndTime:               now.Add(-3 * time.Hour),
		IsVisible:             boolP(true),
		IsOrganizationPrivate: boolP(false),
	}

	var sawMissingQuery bool
	var queryLimit int64
	var upsertCount int
	var deletedStats bool
	db := newStubDB(func(query string, args []driver.NamedValue) (driver.Rows, error) {
		switch {
		case strings.Contains(query, "LEFT JOIN contest_replay_snapshots"):
			sawMissingQuery = true
			if !strings.Contains(query, "rs.contest_id IS NULL") ||
				!strings.Contains(query, "rs.computed_at <") ||
				!strings.Contains(query, "c.is_visible = TRUE") ||
				!strings.Contains(query, "is_organization_private") {
				t.Fatalf("missing required predicates in scheduler query: %s", query)
			}
			if len(args) >= 3 {
				if lim, ok := args[2].Value.(int64); ok {
					queryLimit = lim
				}
			}
			return &contestStubRows{
				cols: []string{"key"},
				data: [][]driver.Value{{"ended-a"}, {"ended-b"}},
			}, nil
		case strings.Contains(query, "FROM contests") && strings.Contains(query, "WHERE key ="):
			key, _ := args[0].Value.(string)
			if key == "ended-a" {
				return &contestStubRows{cols: contestCols, data: [][]driver.Value{contestRowValues(c1)}}, nil
			}
			return &contestStubRows{cols: contestCols, data: [][]driver.Value{contestRowValues(c2)}}, nil
		case strings.Contains(query, "FROM contest_problems"):
			return &contestStubRows{cols: []string{"code"}}, nil
		case strings.Contains(query, "FROM contest_submissions"):
			return &contestStubRows{cols: []string{"id", "username", "code", "date", "result", "points"}}, nil
		case strings.Contains(query, "INSERT INTO contest_replay_snapshots"):
			upsertCount++
			return &contestStubRows{cols: []string{"ok"}}, nil
		case strings.Contains(query, "DELETE FROM contest_replay_snapshots"):
			deletedStats = true
			return &contestStubRows{cols: []string{"ok"}}, nil
		}
		return &contestStubRows{cols: []string{"x"}}, nil
	})
	defer db.Close()

	store := cache.NewFakeStore()
	h := NewContestExtrasHandler(db, repositories.New(db), store)
	h.now = func() time.Time { return now }

	built, err := h.PrecomputeMissingEndedReplays(context.Background(), 0)
	if err != nil {
		t.Fatalf("PrecomputeMissingEndedReplays error: %v", err)
	}
	if !sawMissingQuery || queryLimit != 5 || built != 2 || upsertCount != 2 {
		t.Fatalf("sawQuery=%v limit=%d built=%d upserts=%d (want true, 5, 2, 2)", sawMissingQuery, queryLimit, built, upsertCount)
	}
	if _, hit := h.loadReplayGzip(context.Background(), c1, false); !hit {
		t.Fatal("expected ended-a replay cached after precompute")
	}

	// Verify InvalidateContestReplay also clears contest-stats keys.
	cache.SetJSON(context.Background(), store, "contest-stats:ended-a", fiber.Map{"x": 1}, time.Hour)
	cache.SetJSON(context.Background(), store, "contest-stats:ended-a:live", fiber.Map{"x": 1}, time.Hour)
	cache.SetJSON(context.Background(), store, "contest-stats:ended-a:frozen", fiber.Map{"x": 1}, time.Hour)
	h.InvalidateContestReplay(context.Background(), "ended-a")
	if !deletedStats {
		t.Fatal("expected DELETE FROM contest_replay_snapshots")
	}
	for _, k := range []string{"contest-stats:ended-a", "contest-stats:ended-a:live", "contest-stats:ended-a:frozen"} {
		if _, hit := cache.GetJSON[fiber.Map](context.Background(), store, k); hit {
			t.Fatalf("expected cache key %q to be invalidated", k)
		}
	}
}

func TestRecoverStalePlagiarismJobs(t *testing.T) {
	var sawQuery string
	var gotSecs int64
	db := newStubDB(func(query string, args []driver.NamedValue) (driver.Rows, error) {
		sawQuery = query
		if len(args) > 0 {
			gotSecs, _ = args[0].Value.(int64)
		}
		return &contestStubRows{cols: []string{"ok"}}, nil
	})
	defer db.Close()

	n, err := queue.RecoverStalePlagiarismJobs(context.Background(), db, 0)
	if err != nil {
		t.Fatalf("RecoverStalePlagiarismJobs error: %v", err)
	}
	if n != 1 {
		t.Fatalf("affected rows = %d, want 1", n)
	}
	if gotSecs != int64((15 * time.Minute).Seconds()) {
		t.Fatalf("default stale seconds = %d, want 900", gotSecs)
	}
	if !strings.Contains(sawQuery, "status IN ('queued', 'running')") || !strings.Contains(sawQuery, "status = 'failed'") {
		t.Fatalf("unexpected recovery SQL: %s", sawQuery)
	}

	h := NewContestExtrasHandler(db, repositories.New(db), cache.NewFakeStore())
	if _, err := h.RecoverStalePlagiarismJobs(context.Background(), 2*time.Minute); err != nil {
		t.Fatalf("handler RecoverStalePlagiarismJobs error: %v", err)
	}
	if gotSecs != 120 {
		t.Fatalf("explicit stale seconds = %d, want 120", gotSecs)
	}
}

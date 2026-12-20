package handlers

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"

	"vnoj-refresh/internal/cache"
	"vnoj-refresh/pkg/media"
	"vnoj-refresh/pkg/storage"
)

// --- Minimal fake SQL driver for offline handler unit tests ---

type omState struct {
	mu               sync.Mutex
	failRevisionIns  bool
	failBulkDelete   bool
	comments         map[int32]omComment
	revisions        []omRevision
	orgs             map[string]*omOrg
	orgAdmins        map[string]bool
	orgProblems      map[int32][]string
	shortURLs        map[string]string
	shortHits        map[string]int64
	lastCommitCount  int
	lastRollbackCnt  int
	txActive         int
	contributorsRows [][]driver.Value
}

type omComment struct {
	authorID int32
	body     string
	hidden   bool
}

type omRevision struct {
	id        int32
	commentID int32
	editorID  int32
	body      string
	editedAt  time.Time
}

type omOrg struct {
	id    int32
	quota int64
	used  int64
}

type omConnector struct{ st *omState }

func (c omConnector) Connect(context.Context) (driver.Conn, error) { return &omConn{st: c.st}, nil }
func (c omConnector) Driver() driver.Driver                        { return nil }

type omConn struct{ st *omState }

func (c *omConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unsupported") }
func (c *omConn) Close() error                        { return nil }
func (c *omConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

func (c *omConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	c.st.mu.Lock()
	c.st.txActive++
	snapshotComments := make(map[int32]omComment, len(c.st.comments))
	for k, v := range c.st.comments {
		snapshotComments[k] = v
	}
	snapshotRevs := append([]omRevision(nil), c.st.revisions...)
	c.st.mu.Unlock()
	return &omTx{st: c.st, snapComments: snapshotComments, snapRevs: snapshotRevs}, nil
}

type omTx struct {
	st           *omState
	snapComments map[int32]omComment
	snapRevs     []omRevision
}

func (t *omTx) Commit() error {
	t.st.mu.Lock()
	defer t.st.mu.Unlock()
	t.st.txActive--
	t.st.lastCommitCount++
	return nil
}

func (t *omTx) Rollback() error {
	t.st.mu.Lock()
	defer t.st.mu.Unlock()
	t.st.txActive--
	t.st.lastRollbackCnt++
	t.st.comments = t.snapComments
	t.st.revisions = t.snapRevs
	return nil
}

func normSQL(q string) string { return strings.Join(strings.Fields(q), " ") }

func (c *omConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.st.mu.Lock()
	defer c.st.mu.Unlock()
	q := normSQL(query)

	switch {
	case strings.Contains(q, "SELECT author_id, body FROM comments WHERE id = $1"):
		id := int32(args[0].Value.(int64))
		cm, ok := c.st.comments[id]
		if !ok {
			return &omRows{cols: []string{"author_id", "body"}}, nil
		}
		return &omRows{cols: []string{"author_id", "body"}, data: [][]driver.Value{{int64(cm.authorID), cm.body}}}, nil

	case strings.Contains(q, "SELECT COALESCE(hidden, FALSE) FROM comments WHERE id = $1"):
		id := int32(args[0].Value.(int64))
		cm, ok := c.st.comments[id]
		if !ok {
			return &omRows{cols: []string{"hidden"}}, nil
		}
		return &omRows{cols: []string{"hidden"}, data: [][]driver.Value{{cm.hidden}}}, nil

	case strings.Contains(q, "FROM comment_revisions r"):
		cid := int32(args[0].Value.(int64))
		var out [][]driver.Value
		for _, rev := range c.st.revisions {
			if rev.commentID == cid {
				out = append(out, []driver.Value{int64(rev.id), rev.body, rev.editedAt, "editor"})
			}
		}
		return &omRows{cols: []string{"id", "body", "edited_at", "username"}, data: out}, nil

	case strings.Contains(q, "SELECT id, COALESCE(storage_quota_bytes"):
		slug := args[0].Value.(string)
		org, ok := c.st.orgs[slug]
		if !ok {
			return &omRows{cols: []string{"id", "quota"}}, nil
		}
		return &omRows{cols: []string{"id", "quota"}, data: [][]driver.Value{{int64(org.id), org.quota}}}, nil

	case q == "SELECT id FROM organizations WHERE slug = $1":
		slug := args[0].Value.(string)
		org, ok := c.st.orgs[slug]
		if !ok {
			return &omRows{cols: []string{"id"}}, nil
		}
		return &omRows{cols: []string{"id"}, data: [][]driver.Value{{int64(org.id)}}}, nil

	case strings.Contains(q, "FROM organization_admins"):
		orgID := args[0].Value.(int64)
		uid := args[1].Value.(int64)
		key := string(rune('0'+orgID)) + ":" + string(rune('0'+uid))
		return &omRows{cols: []string{"exists"}, data: [][]driver.Value{{c.st.orgAdmins[key]}}}, nil

	case strings.Contains(q, "SELECT code FROM problems WHERE organization_id = $1"):
		orgID := int32(args[0].Value.(int64))
		var out [][]driver.Value
		for _, code := range c.st.orgProblems[orgID] {
			out = append(out, []driver.Value{code})
		}
		return &omRows{cols: []string{"code"}, data: out}, nil

	case strings.Contains(q, "AS editorials"):
		return &omRows{cols: []string{"username", "rating", "authored", "tested", "editorials"}, data: c.st.contributorsRows}, nil

	case strings.Contains(q, "SELECT target_url FROM short_urls WHERE slug = $1"):
		slug := args[0].Value.(string)
		target, ok := c.st.shortURLs[slug]
		if !ok {
			return &omRows{cols: []string{"target_url"}}, nil
		}
		return &omRows{cols: []string{"target_url"}, data: [][]driver.Value{{target}}}, nil

	default:
		return nil, errors.New("unexpected query: " + q)
	}
}

func (c *omConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	c.st.mu.Lock()
	defer c.st.mu.Unlock()
	q := normSQL(query)

	switch {
	case strings.Contains(q, "INSERT INTO comment_revisions"):
		if c.st.failRevisionIns {
			return nil, errors.New("simulated revision insert error")
		}
		cid := int32(args[0].Value.(int64))
		eid := int32(args[1].Value.(int64))
		body := args[2].Value.(string)
		c.st.revisions = append(c.st.revisions, omRevision{
			id:        int32(len(c.st.revisions) + 1),
			commentID: cid,
			editorID:  eid,
			body:      body,
			editedAt:  time.Now(),
		})
		return driver.RowsAffected(1), nil

	case strings.Contains(q, "UPDATE comments SET body = $2 WHERE id = $1"):
		id := int32(args[0].Value.(int64))
		body := args[1].Value.(string)
		cm := c.st.comments[id]
		cm.body = body
		c.st.comments[id] = cm
		return driver.RowsAffected(1), nil

	case strings.Contains(q, "UPDATE problems SET deleted_at = NOW()"):
		if c.st.failBulkDelete {
			return nil, errors.New("simulated bulk delete failure")
		}
		return driver.RowsAffected(2), nil

	case strings.Contains(q, "UPDATE organizations SET storage_used_bytes = $2 WHERE id = $1"):
		orgID := int32(args[0].Value.(int64))
		used := args[1].Value.(int64)
		for _, o := range c.st.orgs {
			if o.id == orgID {
				o.used = used
				return driver.RowsAffected(1), nil
			}
		}
		return driver.RowsAffected(0), nil

	case strings.Contains(q, "INSERT INTO short_urls"):
		slug := args[0].Value.(string)
		target := args[1].Value.(string)
		if _, exists := c.st.shortURLs[slug]; exists {
			return nil, errors.New("duplicate slug")
		}
		c.st.shortURLs[slug] = target
		return driver.RowsAffected(1), nil

	case strings.Contains(q, "UPDATE short_urls SET hits = hits + 1 WHERE slug = $1"):
		slug := args[0].Value.(string)
		c.st.shortHits[slug]++
		return driver.RowsAffected(1), nil

	default:
		return nil, errors.New("unexpected exec: " + q)
	}
}

type omRows struct {
	cols []string
	data [][]driver.Value
	idx  int
}

func (r *omRows) Columns() []string { return r.cols }
func (r *omRows) Close() error      { return nil }
func (r *omRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.data) {
		return io.EOF
	}
	copy(dest, r.data[r.idx])
	r.idx++
	return nil
}

func newOMDB(st *omState) *sql.DB {
	if st.comments == nil {
		st.comments = map[int32]omComment{}
	}
	if st.orgs == nil {
		st.orgs = map[string]*omOrg{}
	}
	if st.orgAdmins == nil {
		st.orgAdmins = map[string]bool{}
	}
	if st.orgProblems == nil {
		st.orgProblems = map[int32][]string{}
	}
	if st.shortURLs == nil {
		st.shortURLs = map[string]string{}
	}
	if st.shortHits == nil {
		st.shortHits = map[string]int64{}
	}
	return sql.OpenDB(omConnector{st: st})
}

func withAuth(uid int32, staff bool) fiber.Handler {
	return func(c *fiber.Ctx) error {
		c.Locals("user_id", uid)
		c.Locals("is_staff", staff)
		c.Locals("username", "tester")
		return c.Next()
	}
}

func makeSmallPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 120, G: 200, B: 80, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func makeImageUploadReq(t *testing.T, path, filename string, content []byte) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("file", filename)
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	if _, err := fw.Write(content); err != nil {
		t.Fatalf("write form file: %v", err)
	}
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, path, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req
}

func TestUpdateCommentRevisionAtomicRollback(t *testing.T) {
	st := &omState{
		failRevisionIns: true,
		comments:        map[int32]omComment{7: {authorID: 42, body: "original"}},
	}
	db := newOMDB(st)
	defer db.Close()

	social := NewSocialHandler(db, nil, cache.NewFakeStore(), nil)
	app := fiber.New()
	app.Put("/api/v1/comments/:id", withAuth(42, false), social.UpdateComment)

	// Revision failure must abort update and return 500.
	req := httptest.NewRequest(http.MethodPut, "/api/v1/comments/7", strings.NewReader(`{"body":"edited"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("expected 500 when revision insert fails, got %d", resp.StatusCode)
	}
	if st.comments[7].body != "original" || len(st.revisions) != 0 {
		t.Fatalf("expected rollback leaving body='original' and 0 revisions, got body=%q revs=%d", st.comments[7].body, len(st.revisions))
	}

	// Succeeding revision insert commits both revision and updated body atomically.
	st.failRevisionIns = false
	req2 := httptest.NewRequest(http.MethodPut, "/api/v1/comments/7", strings.NewReader(`{"body":"edited"}`))
	req2.Header.Set("Content-Type", "application/json")
	resp2, err := app.Test(req2)
	if err != nil {
		t.Fatalf("app.Test 2: %v", err)
	}
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp2.StatusCode)
	}
	if st.comments[7].body != "edited" || len(st.revisions) != 1 || st.revisions[0].body != "original" {
		t.Fatalf("expected committed body='edited' and 1 revision with 'original'")
	}
}

func TestListCommentRevisionsVisibility(t *testing.T) {
	st := &omState{
		comments: map[int32]omComment{
			1: {authorID: 10, body: "vis", hidden: false},
			2: {authorID: 10, body: "hid", hidden: true},
		},
		revisions: []omRevision{
			{id: 1, commentID: 1, editorID: 10, body: "old-vis", editedAt: time.Now()},
			{id: 2, commentID: 2, editorID: 10, body: "old-hid", editedAt: time.Now()},
		},
	}
	db := newOMDB(st)
	defer db.Close()

	h := NewCommunityExtrasHandler(db, cache.NewFakeStore(), t.TempDir())
	appUser := fiber.New()
	appUser.Get("/api/v1/comments/:id/revisions", withAuth(99, false), h.ListCommentRevisions)
	appStaff := fiber.New()
	appStaff.Get("/api/v1/comments/:id/revisions", withAuth(1, true), h.ListCommentRevisions)

	for _, tc := range []struct {
		name string
		app  *fiber.App
		path string
		want int
	}{
		{"visible_user", appUser, "/api/v1/comments/1/revisions", http.StatusOK},
		{"hidden_user_blocked", appUser, "/api/v1/comments/2/revisions", http.StatusNotFound},
		{"missing_user", appUser, "/api/v1/comments/999/revisions", http.StatusNotFound},
		{"hidden_staff_allowed", appStaff, "/api/v1/comments/2/revisions", http.StatusOK},
	} {
		resp, err := tc.app.Test(httptest.NewRequest(http.MethodGet, tc.path, nil))
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if resp.StatusCode != tc.want {
			t.Fatalf("%s: got %d want %d", tc.name, resp.StatusCode, tc.want)
		}
	}
}

func TestOrgBulkDeleteTransactionAndReconcile(t *testing.T) {
	storeDir := t.TempDir()
	store, err := storage.NewLocalStorage(storeDir)
	if err != nil {
		t.Fatalf("NewLocalStorage: %v", err)
	}
	_, _ = store.Save("p1/01.in", strings.NewReader("abcdef"))

	st := &omState{
		orgs:        map[string]*omOrg{"acme": {id: 1, quota: 1000, used: 777}},
		orgProblems: map[int32][]string{1: {"p1"}},
	}
	db := newOMDB(st)
	defer db.Close()

	fc := cache.NewFakeStore()
	_ = fc.Set(context.Background(), "problem:p1", "cached", time.Minute)
	_ = fc.Set(context.Background(), "tags:all", "cached", time.Minute)
	_ = fc.Set(context.Background(), "random-problems:1", "cached", time.Minute)

	h := NewOrgExtrasHandler(db, fc)
	h.SetStorage(store)

	appStaff := fiber.New()
	appStaff.Post("/api/v1/organizations/:slug/problems/bulk-delete", withAuth(1, true), h.BulkDeleteProblems)
	appStaff.Post("/api/v1/organizations/:slug/usage/reconcile", withAuth(1, true), h.ReconcileUsage)

	appUser := fiber.New()
	appUser.Post("/api/v1/organizations/:slug/usage/reconcile", withAuth(5, false), h.ReconcileUsage)

	// Reconcile forbidden for non-admin non-staff.
	resp, _ := appUser.Test(httptest.NewRequest(http.MethodPost, "/api/v1/organizations/acme/usage/reconcile", nil))
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin reconcile, got %d", resp.StatusCode)
	}

	// Reconcile succeeds for staff and fixes stale counter from 777 -> 6.
	resp, _ = appStaff.Test(httptest.NewRequest(http.MethodPost, "/api/v1/organizations/acme/usage/reconcile", nil))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for reconcile, got %d", resp.StatusCode)
	}
	if st.orgs["acme"].used != 6 {
		t.Fatalf("expected reconciled used=6, got %d", st.orgs["acme"].used)
	}

	// Bulk delete rolls back on error.
	st.failBulkDelete = true
	reqFail := httptest.NewRequest(http.MethodPost, "/api/v1/organizations/acme/problems/bulk-delete", strings.NewReader(`{"codes":["p1"]}`))
	reqFail.Header.Set("Content-Type", "application/json")
	resp, _ = appStaff.Test(reqFail)
	if resp.StatusCode != http.StatusInternalServerError || st.lastRollbackCnt == 0 {
		t.Fatalf("expected 500 with rollback, got status=%d rollbacks=%d", resp.StatusCode, st.lastRollbackCnt)
	}

	// Bulk delete commits and clears problem/tags/random-problems caches.
	st.failBulkDelete = false
	reqOK := httptest.NewRequest(http.MethodPost, "/api/v1/organizations/acme/problems/bulk-delete", strings.NewReader(`{"codes":["p1"]}`))
	reqOK.Header.Set("Content-Type", "application/json")
	resp, _ = appStaff.Test(reqOK)
	if resp.StatusCode != http.StatusOK || st.lastCommitCount == 0 {
		t.Fatalf("expected 200 with commit, got status=%d commits=%d", resp.StatusCode, st.lastCommitCount)
	}
	for _, k := range []string{"problem:p1", "tags:all", "random-problems:1"} {
		if _, err := fc.Get(context.Background(), k); err == nil {
			t.Fatalf("expected cache key %q to be invalidated", k)
		}
	}
}

func TestCommunityUploadImageRateLimitAndServeHeaders(t *testing.T) {
	if _, err := os.Stat(media.ConvertBinary); err != nil {
		t.Skipf("%s not installed; skipping UploadImage WebP test", media.ConvertBinary)
	}
	dir := t.TempDir()
	fc := cache.NewFakeStore()
	h := NewCommunityExtrasHandler(nil, fc, dir)

	app := fiber.New()
	app.Post("/api/v1/uploads/image", withAuth(7, false), h.UploadImage)
	app.Get("/api/v1/uploads/image/:name", h.ServeUploaded("images"))

	pngBytes := makeSmallPNG(t, 64, 64)
	resp, err := app.Test(makeImageUploadReq(t, "/api/v1/uploads/image", "evil.png", pngBytes))
	if err != nil {
		t.Fatalf("upload test: %v", err)
	}
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201, got %d", resp.StatusCode)
	}
	var payload map[string]string
	_ = json.NewDecoder(resp.Body).Decode(&payload)
	urlPath := payload["url"]
	if !strings.HasPrefix(urlPath, "/api/v1/uploads/image/") || !strings.HasSuffix(urlPath, ".webp") {
		t.Fatalf("expected .webp content-addressed URL, got %q", urlPath)
	}

	// Serve uploaded asset with nosniff + immutable cache header.
	sResp, _ := app.Test(httptest.NewRequest(http.MethodGet, urlPath, nil))
	if sResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 serving uploaded webp, got %d", sResp.StatusCode)
	}
	if sResp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing X-Content-Type-Options: nosniff")
	}
	if !strings.Contains(sResp.Header.Get("Cache-Control"), "immutable") {
		t.Fatalf("missing immutable Cache-Control header")
	}

	// Reject traversal / unsafe filenames.
	for _, bad := range []string{"..%2fsecret", "a..b.webp", "bad%5cfile.webp"} {
		bResp, _ := app.Test(httptest.NewRequest(http.MethodGet, "/api/v1/uploads/image/"+bad, nil))
		if bResp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 for %q, got %d", bad, bResp.StatusCode)
		}
	}

	// Exhaust 20/hour sliding window rate limit -> 21st request returns 429.
	for i := 1; i < int(imageUploadRateLimit); i++ {
		allowed, _, _ := fc.SlidingWindow(context.Background(), "rate:upload:image:7", imageUploadRateLimit, imageUploadRateWindow)
		if !allowed {
			t.Fatalf("unexpected early rate limit at %d", i)
		}
	}
	rlResp, _ := app.Test(makeImageUploadReq(t, "/api/v1/uploads/image", "ok.png", pngBytes))
	if rlResp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after rate limit exhausted, got %d", rlResp.StatusCode)
	}

	// Ensure converted file on disk is actually RIFF/WEBP.
	storedName := filepath.Base(urlPath)
	diskBytes, err := os.ReadFile(filepath.Join(dir, "images", storedName))
	if err != nil {
		t.Fatalf("read stored image: %v", err)
	}
	if media.DetectImageFormat(diskBytes, false) != "webp" {
		t.Fatalf("stored file is not valid WebP")
	}
}

func TestContributorsIncludesEditorialsAndShortURL(t *testing.T) {
	st := &omState{
		contributorsRows: [][]driver.Value{
			{"alice", int64(2100), int64(2), int64(1), int64(5)},
		},
	}
	db := newOMDB(st)
	defer db.Close()
	fc := cache.NewFakeStore()
	h := NewCommunityExtrasHandler(db, fc, t.TempDir())

	app := fiber.New()
	app.Get("/api/v1/contributors", h.Contributors)
	app.Post("/api/v1/shorteners", withAuth(1, true), h.CreateShortURL)
	app.Get("/s/:slug", h.RedirectShortURL)

	// Contributors includes editorials and caches result.
	resp, _ := app.Test(httptest.NewRequest(http.MethodGet, "/api/v1/contributors", nil))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("contributors status: %d", resp.StatusCode)
	}
	var cBody struct {
		Contributors []map[string]any `json:"contributors"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&cBody)
	if len(cBody.Contributors) != 1 || cBody.Contributors[0]["editorials"].(float64) != 5 {
		t.Fatalf("expected alice with editorials=5, got %+v", cBody.Contributors)
	}
	if _, err := fc.Get(context.Background(), "contributors-leaderboard"); err != nil {
		t.Fatalf("expected contributors leaderboard cached")
	}

	// ShortURL rejects javascript: URLs and caches valid https:// URLs.
	badReq := httptest.NewRequest(http.MethodPost, "/api/v1/shorteners", strings.NewReader(`{"slug":"xss","target_url":"javascript:alert(1)"}`))
	badReq.Header.Set("Content-Type", "application/json")
	if r, _ := app.Test(badReq); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for javascript: url, got %d", r.StatusCode)
	}

	goodReq := httptest.NewRequest(http.MethodPost, "/api/v1/shorteners", strings.NewReader(`{"slug":"docs","target_url":"https://example.org/docs"}`))
	goodReq.Header.Set("Content-Type", "application/json")
	if r, _ := app.Test(goodReq); r.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 for valid short url, got %d", r.StatusCode)
	}

	redResp, _ := app.Test(httptest.NewRequest(http.MethodGet, "/s/docs", nil))
	if redResp.StatusCode != http.StatusFound || redResp.Header.Get("Location") != "https://example.org/docs" {
		t.Fatalf("expected 302 to https://example.org/docs, got %d %q", redResp.StatusCode, redResp.Header.Get("Location"))
	}

	// Poisoned non-http cached URL must fail closed (404).
	_ = fc.Set(context.Background(), "shorturl:bad", "data:text/html,<script>", time.Minute)
	badRed, _ := app.Test(httptest.NewRequest(http.MethodGet, "/s/bad", nil))
	if badRed.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for poisoned short url, got %d", badRed.StatusCode)
	}
}

package handlers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"vnoj-refresh/pkg/polygon"
	"vnoj-refresh/pkg/storage"
)

type countingPDFRenderer struct {
	calls    atomic.Int32
	inFlight atomic.Int32
	peak     atomic.Int32
	delay    time.Duration
}

func (r *countingPDFRenderer) Render(ctx context.Context, doc ProblemPDFDoc) ([]byte, error) {
	r.calls.Add(1)
	cur := r.inFlight.Add(1)
	for {
		prev := r.peak.Load()
		if cur <= prev || r.peak.CompareAndSwap(prev, cur) {
			break
		}
	}
	defer r.inFlight.Add(-1)

	if r.delay > 0 {
		select {
		case <-time.After(r.delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return (BuiltinPDFRenderer{}).Render(ctx, doc)
}

func TestPDFOutputValidAndEscaped(t *testing.T) {
	doc := ProblemPDFDoc{
		Code:          "sum_ab",
		Title:         "Tổng A + B (easy)",
		TimeLimitSec:  1.5,
		MemoryLimitKB: 262144,
		Points:        100,
		Statement:     "Cho 2 số nguyên a, b với 1 ≤ a, b ≤ 10^9.\nEscape test: (parens) and \\backslash\\ and )( /JS <<alert>>\n" + strings.Repeat("word ", 200),
		Samples: []PDFSample{
			{Index: 1, Input: "2 3\n", Output: "5\n"},
		},
	}

	pdf, err := (BuiltinPDFRenderer{}).Render(context.Background(), doc)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if !bytes.HasPrefix(pdf, []byte("%PDF-1.")) {
		t.Fatalf("PDF does not start with %%PDF-1.: got %q", string(pdf[:min(16, len(pdf))]))
	}
	text := string(pdf)
	if !strings.Contains(text, "xref\n") || !strings.Contains(text, "%%EOF") {
		t.Fatalf("PDF missing xref or EOF trailer")
	}
	if !strings.Contains(text, "Tong A + B") || !strings.Contains(text, "1 <= a, b <= 10^9") {
		t.Fatalf("expected transliterated title/math in PDF:\n%s", text)
	}
	if !strings.Contains(text, `\(parens\)`) || !strings.Contains(text, `\\backslash\\`) || !strings.Contains(text, `\)\(`) {
		t.Fatalf("expected escaped parentheses and backslashes in PDF:\n%s", text)
	}
	if !strings.Contains(text, "Page 1 of ") {
		t.Fatalf("expected page footer in PDF")
	}
}

func TestPDFCacheHitAndInvalidation(t *testing.T) {
	cacheDir := filepath.Join(t.TempDir(), "pdfcache")
	h := NewPolygonHandler(nil, nil, nil, nil, nil, t.TempDir(), cacheDir, nil)
	counter := &countingPDFRenderer{}
	h.SetPDFRenderer(counter)

	doc1 := ProblemPDFDoc{
		Code:          "aplusb",
		Title:         "A + B",
		TimeLimitSec:  1.0,
		MemoryLimitKB: 262144,
		Points:        100,
		Statement:     "Statement v1",
		Language:      "vi",
	}
	key1 := ComputePDFCacheKey(doc1.Statement, doc1.Language, PDFTemplateVersion)
	if key1 != ComputePDFCacheKey(doc1.Statement, doc1.Language, PDFTemplateVersion) {
		t.Fatalf("expected deterministic cache key")
	}

	pdf1, hit1, err := h.getOrRenderPDF(context.Background(), key1, doc1)
	if err != nil {
		t.Fatalf("first render: %v", err)
	}
	if hit1 {
		t.Fatalf("expected cache MISS on first render")
	}
	if !bytes.HasPrefix(pdf1, []byte("%PDF-1.")) {
		t.Fatalf("invalid PDF header")
	}
	if got := counter.calls.Load(); got != 1 {
		t.Fatalf("expected 1 render call, got %d", got)
	}

	pdf1Cached, hit2, err := h.getOrRenderPDF(context.Background(), key1, doc1)
	if err != nil {
		t.Fatalf("cached fetch: %v", err)
	}
	if !hit2 {
		t.Fatalf("expected cache HIT on second fetch")
	}
	if got := counter.calls.Load(); got != 1 {
		t.Fatalf("expected cache hit (1 render call), got %d", got)
	}
	if !bytes.Equal(pdf1, pdf1Cached) {
		t.Fatalf("cached PDF bytes differ from rendered PDF")
	}
	if _, err := os.Stat(filepath.Join(cacheDir, key1+".pdf")); err != nil {
		t.Fatalf("expected cached PDF file on disk: %v", err)
	}

	doc2 := doc1
	doc2.Statement = "Statement v2 updated"
	key2 := ComputePDFCacheKey(doc2.Statement, doc2.Language, PDFTemplateVersion)
	if key2 == key1 {
		t.Fatalf("expected cache key change when statement changes")
	}
	pdf2, hit3, err := h.getOrRenderPDF(context.Background(), key2, doc2)
	if err != nil {
		t.Fatalf("second render: %v", err)
	}
	if hit3 {
		t.Fatalf("expected cache MISS after statement change")
	}
	if got := counter.calls.Load(); got != 2 {
		t.Fatalf("expected 2 render calls, got %d", got)
	}
	if bytes.Equal(pdf1, pdf2) {
		t.Fatalf("expected updated statement PDF to differ")
	}

	if ComputePDFCacheKey(doc2.Statement, doc2.Language, "v2") == key2 {
		t.Fatalf("expected cache key change on template version change")
	}
}

func TestPDFSingleflightAndBoundedConcurrency(t *testing.T) {
	cacheDir := filepath.Join(t.TempDir(), "pdfcache")
	h := NewPolygonHandler(nil, nil, nil, nil, nil, t.TempDir(), cacheDir, nil)
	h.SetPDFConcurrency(2)
	counter := &countingPDFRenderer{delay: 40 * time.Millisecond}
	h.SetPDFRenderer(counter)

	// 1) Singleflight: 8 concurrent requests for identical uncached key -> 1 render.
	doc := ProblemPDFDoc{Code: "sf", Title: "SF", Statement: "same statement"}
	sameKey := ComputePDFCacheKey(doc.Statement, "en", PDFTemplateVersion)
	var wg sync.WaitGroup
	var misses atomic.Int32
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			pdf, hit, err := h.getOrRenderPDF(context.Background(), sameKey, doc)
			if err != nil {
				t.Errorf("singleflight render failed: %v", err)
				return
			}
			if !bytes.HasPrefix(pdf, []byte("%PDF-1.")) {
				t.Errorf("invalid PDF header")
			}
			if !hit {
				misses.Add(1)
			}
		}()
	}
	wg.Wait()
	if got := counter.calls.Load(); got != 1 {
		t.Fatalf("singleflight expected 1 render call, got %d", got)
	}
	if got := misses.Load(); got != 1 {
		t.Fatalf("singleflight expected exactly 1 MISS leader, got %d", got)
	}

	// 2) Bounded concurrency: 6 distinct keys with concurrency=2 -> peak <= 2.
	counter.peak.Store(0)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		stmt := "distinct statement " + string(rune('A'+i))
		k := ComputePDFCacheKey(stmt, "en", PDFTemplateVersion)
		d := ProblemPDFDoc{Code: "bc", Title: "BC", Statement: stmt}
		go func() {
			defer wg.Done()
			if _, _, err := h.getOrRenderPDF(context.Background(), k, d); err != nil {
				t.Errorf("bounded render failed: %v", err)
			}
		}()
	}
	wg.Wait()
	if peak := counter.peak.Load(); peak > 2 {
		t.Fatalf("expected peak PDF concurrency <= 2, got %d", peak)
	}
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func TestPolygonHashSkipAndQuotaRollback(t *testing.T) {
	storeDir := filepath.Join(t.TempDir(), "store")
	stageDir := filepath.Join(t.TempDir(), "stage")
	store, err := storage.NewLocalStorage(storeDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(stageDir, "tests"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Existing problem files: 01 (unchanged), 02 (will grow), init.yml (unchanged).
	unchanged := "unchanged-test-01\n"
	old02 := "old-02"
	new02 := "new-longer-test-02-payload"
	new03 := "brand-new-03"
	initYML := "test_cases:\n"

	_, _ = store.Save("prob/tests/01", strings.NewReader(unchanged))
	_, _ = store.Save("prob/tests/02", strings.NewReader(old02))
	_, _ = store.Save("prob/init.yml", strings.NewReader(initYML))

	_ = os.WriteFile(filepath.Join(stageDir, "tests/01"), []byte(unchanged), 0o644)
	_ = os.WriteFile(filepath.Join(stageDir, "tests/02"), []byte(new02), 0o644)
	_ = os.WriteFile(filepath.Join(stageDir, "tests/03"), []byte(new03), 0o644)

	pkg := &polygon.ParsedPackage{
		InitYML: initYML,
		Files: []polygon.PackageFile{
			{RelPath: "tests/01", SHA256: sha256Hex(unchanged), Size: int64(len(unchanged))},
			{RelPath: "tests/02", SHA256: sha256Hex(new02), Size: int64(len(new02))},
			{RelPath: "tests/03", SHA256: sha256Hex(new03), Size: int64(len(new03))},
		},
	}

	plan := planPolygonWrites(store, "prob", stageDir, pkg, false)
	if plan.skipped != 2 {
		t.Fatalf("expected 2 skipped files (tests/01 + init.yml), got %d", plan.skipped)
	}
	wantDelta := int64(len(new02)-len(old02)) + int64(len(new03))
	if plan.netDelta != wantDelta {
		t.Fatalf("expected netDelta=%d, got %d", wantDelta, plan.netDelta)
	}

	// Track quota reserve/release calls.
	var quotaNet atomic.Int64
	h := NewPolygonHandler(nil, nil, nil, store, nil, stageDir, t.TempDir(), nil)
	h.SetQuotaHook(func(_ context.Context, _ int32, delta int64) error {
		quotaNet.Add(delta)
		return nil
	})

	// Simulate DB commit failure -> overwritten tests/02 restored, new tests/03 deleted, quota released!
	_, err = h.applyPolygonPlan(context.Background(), 42, stageDir, plan, func() error {
		return errors.New("simulated db failure")
	})
	if err == nil {
		t.Fatal("expected error from simulated db failure")
	}
	if got := quotaNet.Load(); got != 0 {
		t.Fatalf("expected quota net 0 after rollback, got %d", got)
	}
	rc, err := store.Open("prob/tests/02")
	if err != nil {
		t.Fatalf("open restored tests/02: %v", err)
	}
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(rc)
	_ = rc.Close()
	if buf.String() != old02 {
		t.Fatalf("expected tests/02 rolled back to %q, got %q", old02, buf.String())
	}
	if exists, _ := store.Exists("prob/tests/03"); exists {
		t.Fatalf("expected newly created tests/03 to be deleted on rollback")
	}

	// Over-quota rejection must fail cleanly before writing anything.
	h.SetQuotaHook(func(_ context.Context, _ int32, _ int64) error {
		return errors.New("quota limit reached")
	})
	if _, err := h.applyPolygonPlan(context.Background(), 42, stageDir, plan, nil); err == nil {
		t.Fatal("expected quota rejection error")
	}
	if exists, _ := store.Exists("prob/tests/03"); exists {
		t.Fatalf("expected tests/03 NOT to be created when quota reservation fails")
	}
}

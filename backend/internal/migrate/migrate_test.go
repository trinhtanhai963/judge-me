package migrate

import (
	"encoding/json"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// --- dumpdata reading ---

const miniDump = `[
{"model": "judge.language", "pk": 9, "fields": {"key": "PY3", "name": "Python 3", "common_name": "Python", "extension": "py", "ace": "python", "pygments": "python", "file_only": false, "file_size_limit": 0, "include_in_problem": true}},
{"model": "auth.user", "pk": 2, "fields": {"password": "pbkdf2_sha256$600000$abc$def=", "username": "alice", "first_name": "Al", "last_name": "Ice", "email": "alice@example.com", "is_staff": true, "is_active": true, "is_superuser": false, "date_joined": "2026-06-20T14:43:41.111Z"}},
{"model": "judge.profile", "pk": 2, "fields": {"user": 2, "language": 9, "timezone": "Asia/Ho_Chi_Minh", "points": 75.0, "performance_points": 69.4, "problem_count": 14, "ace_theme": "auto", "site_theme": "dark", "ip": "172.71.124.176", "is_unlisted": false, "is_totp_enabled": false, "organizations": [1]}}
]`

func writeTemp(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "dump.json")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write temp dump: %v", err)
	}
	return path
}

func TestStreamDumpReadsEveryRecord(t *testing.T) {
	path := writeTemp(t, miniDump)

	var models []string
	err := StreamDump(path, func(rec Record) error {
		models = append(models, rec.Model)
		return nil
	})
	if err != nil {
		t.Fatalf("StreamDump: %v", err)
	}
	if len(models) != 3 {
		t.Fatalf("read %d records, want 3", len(models))
	}
	if models[0] != "judge.language" {
		t.Errorf("first model = %q, want judge.language", models[0])
	}
}

func TestLoadDumpGroupsByModel(t *testing.T) {
	dump, err := LoadDump(writeTemp(t, miniDump))
	if err != nil {
		t.Fatalf("LoadDump: %v", err)
	}
	if got := len(dump.Models("auth.user")); got != 1 {
		t.Errorf("auth.user count = %d, want 1", got)
	}
	if got := len(dump.Models("judge.nonexistent")); got != 0 {
		t.Errorf("unknown model should be empty, got %d", got)
	}
	if dump.Counts()["judge.profile"] != 1 {
		t.Errorf("Counts() = %v", dump.Counts())
	}
}

func TestStreamDumpRejectsNonArray(t *testing.T) {
	path := writeTemp(t, `{"model": "x"}`)
	if err := StreamDump(path, func(Record) error { return nil }); err == nil {
		t.Error("expected an error for a non-array dump")
	}
}

func TestRecordIntPK(t *testing.T) {
	rec := Record{Model: "auth.user", PK: json.Number("42")}
	id, err := rec.IntPK()
	if err != nil || id != 42 {
		t.Errorf("IntPK = %d, %v; want 42, nil", id, err)
	}

	// Some Django models use a natural string key; that must be reported, not
	// silently coerced to zero.
	rec = Record{Model: "contenttypes.contenttype", PK: json.Number("abc")}
	if _, err := rec.IntPK(); err == nil {
		t.Error("expected an error for a non-numeric pk")
	}
}

// --- value coercion ---

func TestDjangoTime(t *testing.T) {
	valid := "2026-06-20T14:43:41.111Z"
	if ts, ok := DjangoTime(&valid); !ok || ts.Year() != 2026 {
		t.Errorf("DjangoTime(%q) = %v, %v", valid, ts, ok)
	}

	empty := ""
	if _, ok := DjangoTime(&empty); ok {
		t.Error("empty string should not parse")
	}
	if _, ok := DjangoTime(nil); ok {
		t.Error("nil should not parse")
	}

	garbage := "not-a-date"
	if _, ok := DjangoTime(&garbage); ok {
		t.Error("garbage should not parse")
	}
}

// TestParseINET covers the crash this guard exists to prevent: Django writes
// "" for a missing IP, and PostgreSQL's inet type rejects that outright.
func TestParseINET(t *testing.T) {
	valid := "172.71.124.176"
	if v, ok := ParseINET(&valid); !ok || v != valid {
		t.Errorf("ParseINET(%q) = %q, %v", valid, v, ok)
	}

	for _, bad := range []*string{nil, ptr(""), ptr("   ")} {
		if _, ok := ParseINET(bad); ok {
			t.Errorf("ParseINET(%v) should be invalid", bad)
		}
	}
}

// TestTruncate guards submission_test_cases.feedback, which is VARCHAR(50)
// while Django's column is wider.
func TestTruncate(t *testing.T) {
	if got := Truncate("short", 50); got != "short" {
		t.Errorf("short string should be unchanged, got %q", got)
	}
	long := strings.Repeat("x", 120)
	if got := Truncate(long, maxFeedbackLen); len(got) != maxFeedbackLen {
		t.Errorf("length = %d, want %d", len(got), maxFeedbackLen)
	}
	// Multi-byte input must not be cut mid-rune.
	vietnamese := strings.Repeat("ữ", 40)
	got := Truncate(vietnamese, maxFeedbackLen)
	if len(got) > maxFeedbackLen {
		t.Errorf("byte length = %d, want <= %d", len(got), maxFeedbackLen)
	}
	if !utf8Valid(got) {
		t.Error("truncation produced invalid UTF-8")
	}
}

func TestStringAndBoolHelpers(t *testing.T) {
	if StringOrEmpty(nil) != "" {
		t.Error("nil should become an empty string")
	}
	if StringOrEmpty(ptr("v")) != "v" {
		t.Error("value should pass through")
	}

	// problem_data.unicode and .nobigmath arrive as null and must not crash a
	// NOT NULL boolean column.
	if BoolOrFalse(nil) {
		t.Error("nil bool should become false")
	}
	if !BoolOrFalse(ptr(true)) {
		t.Error("true should pass through")
	}

	if v, ok := NullableString(ptr(""), true); ok || v != "" {
		t.Error("empty string with emptyIsNull should be invalid")
	}
	if v, ok := NullableString(ptr(""), false); !ok || v != "" {
		t.Error("empty string without emptyIsNull should stay valid")
	}
}

func TestDefaultStr(t *testing.T) {
	if got := defaultStr(nil, "UTC"); got != "UTC" {
		t.Errorf("nil should fall back, got %q", got)
	}
	if got := defaultStr(ptr(""), "UTC"); got != "UTC" {
		t.Errorf("empty should fall back, got %q", got)
	}
	if got := defaultStr(ptr("Asia/Saigon"), "UTC"); got != "Asia/Saigon" {
		t.Errorf("value should win, got %q", got)
	}
}

func TestTruncPtr(t *testing.T) {
	if truncPtr(nil, 10) != nil {
		t.Error("nil in, nil out")
	}
	got := truncPtr(ptr(strings.Repeat("a", 100)), 10)
	if got == nil || len(*got) != 10 {
		t.Errorf("truncPtr = %v, want a 10-character string", got)
	}
}

// --- importer field mapping ---

// TestLanguageKeyMapping is the regression test for the mismatch that would
// otherwise corrupt every imported profile: Django stores the language as a
// numeric FK, while users.language_id holds the text key.
func TestLanguageKeyMapping(t *testing.T) {
	dump, err := LoadDump(writeTemp(t, miniDump))
	if err != nil {
		t.Fatalf("LoadDump: %v", err)
	}

	im := NewImporter(nil, dump, discardLogger())
	for _, rec := range dump.Models("judge.language") {
		id, _ := rec.IntPK()
		var f djangoLanguage
		if err := decodeFields(rec, &f); err != nil {
			t.Fatalf("decode language: %v", err)
		}
		im.languageKeys[id] = f.Key
	}

	if got := im.languageKeys[9]; got != "PY3" {
		t.Errorf("languageKeys[9] = %q, want PY3", got)
	}

	var p djangoProfile
	if err := decodeFields(dump.Models("judge.profile")[0], &p); err != nil {
		t.Fatalf("decode profile: %v", err)
	}
	if p.Language == nil {
		t.Fatal("profile.language should be set")
	}
	if key, ok := im.languageKeys[*p.Language]; !ok || key != "PY3" {
		t.Errorf("resolved key = %q (found=%v), want PY3", key, ok)
	}
}

func TestDecodeDjangoUser(t *testing.T) {
	dump, _ := LoadDump(writeTemp(t, miniDump))
	var u djangoUser
	if err := decodeFields(dump.Models("auth.user")[0], &u); err != nil {
		t.Fatalf("decode user: %v", err)
	}

	// The Django hash must survive verbatim; pkg/auth verifies it on login.
	if !strings.HasPrefix(u.Password, "pbkdf2_sha256$") {
		t.Errorf("password = %q, want the Django hash preserved", u.Password)
	}
	if u.Username != "alice" || !u.IsStaff || u.IsSuperuser {
		t.Errorf("decoded user = %+v", u)
	}
}

func TestPlaceholderEmailFormat(t *testing.T) {
	// Mirrors the substitution in importUsers for a NOT NULL UNIQUE column
	// that Django leaves blank.
	got := placeholderEmail(42)
	if got != "user42@invalid.local" {
		t.Errorf("placeholderEmail(42) = %q", got)
	}
	if strings.Contains(got, " ") {
		t.Error("placeholder email must not contain spaces")
	}
}

// --- seeder distributions ---

func TestProfileByName(t *testing.T) {
	if p, err := ProfileByName("small"); err != nil || p.Submissions != 50000 {
		t.Errorf("small profile = %+v, %v", p, err)
	}
	if p, err := ProfileByName("LARGE"); err != nil || p.Submissions != 1000000 {
		t.Errorf("large profile should be case-insensitive, got %+v, %v", p, err)
	}
	if _, err := ProfileByName("huge"); err == nil {
		t.Error("unknown scale should error")
	}
}

func TestResultMixSumsToOne(t *testing.T) {
	var total float64
	for _, entry := range resultMix {
		total += entry.weight
	}
	if math.Abs(total-1.0) > 1e-9 {
		t.Errorf("result weights sum to %v, want 1.0", total)
	}
}

func TestPickResultFollowsDistribution(t *testing.T) {
	s := NewSeeder(nil, ProfileSmall, discardLogger(), 1)

	const n = 100000
	counts := make(map[string]int)
	for i := 0; i < n; i++ {
		counts[s.pickResult()]++
	}

	for _, entry := range resultMix {
		share := float64(counts[entry.code]) / n
		if math.Abs(share-entry.weight) > 0.02 {
			t.Errorf("%s share = %.3f, want about %.3f", entry.code, share, entry.weight)
		}
	}
}

// TestZipfPickIsSkewed is what keeps the benchmark honest: a uniform spread
// would make per-user indexes look better than they are in production.
func TestZipfPickIsSkewed(t *testing.T) {
	s := NewSeeder(nil, ProfileSmall, discardLogger(), 7)

	const n, population = 50000, 1000
	counts := make([]int, population+1)
	for i := 0; i < n; i++ {
		id := s.zipfPick(population)
		if id < 1 || id > population {
			t.Fatalf("zipfPick returned %d, outside [1,%d]", id, population)
		}
		counts[id]++
	}

	// The busiest tenth of ids should take clearly more than a tenth of rows.
	// With zipfExponent = 3 the expected share is 0.1^(1/3) ≈ 0.46.
	var topDecile int
	for id := 1; id <= population/10; id++ {
		topDecile += counts[id]
	}
	share := float64(topDecile) / n
	if share < 0.35 {
		t.Errorf("top decile holds %.3f of submissions; distribution is too flat", share)
	}
	// A guard in the other direction: everything must not pile onto a few ids.
	if share > 0.75 {
		t.Errorf("top decile holds %.3f of submissions; distribution is too concentrated", share)
	}
}

func TestZipfPickHandlesTinyPopulation(t *testing.T) {
	s := NewSeeder(nil, ProfileSmall, discardLogger(), 3)
	for _, n := range []int{0, 1} {
		if got := s.zipfPick(n); got != 1 {
			t.Errorf("zipfPick(%d) = %d, want 1", n, got)
		}
	}
}

func TestSeedIsReproducible(t *testing.T) {
	a := NewSeeder(nil, ProfileSmall, discardLogger(), 99)
	b := NewSeeder(nil, ProfileSmall, discardLogger(), 99)
	for i := 0; i < 100; i++ {
		if a.pickResult() != b.pickResult() {
			t.Fatal("same seed produced different data")
		}
	}
}

func TestDedupePairs(t *testing.T) {
	rows := [][]any{{1, 2}, {1, 2}, {1, 3}, {2, 2}}
	got := dedupePairs(rows)
	if len(got) != 3 {
		t.Errorf("dedupePairs kept %d rows, want 3", len(got))
	}
}

func TestNullIfZero(t *testing.T) {
	if nullIfZero(0) != nil {
		t.Error("zero should become nil")
	}
	if nullIfZero(1.5) != 1.5 {
		t.Error("non-zero should pass through")
	}
}

// --- benchmark definitions ---

func TestBenchQueriesAreWellFormed(t *testing.T) {
	queries := BenchQueries(1, 1, 100000)
	if len(queries) == 0 {
		t.Fatal("no benchmark queries defined")
	}

	names := make(map[string]bool, len(queries))
	for _, q := range queries {
		if names[q.Name] {
			t.Errorf("duplicate query name %q", q.Name)
		}
		names[q.Name] = true

		if strings.TrimSpace(q.SQL) == "" {
			t.Errorf("%s has empty SQL", q.Name)
		}
		if q.Threshold <= 0 {
			t.Errorf("%s has no threshold", q.Name)
		}

		// Every $n placeholder must have a matching argument, or the query
		// fails at runtime rather than at review time.
		wanted := placeholderCount(q.SQL)
		if wanted != len(q.Args) {
			t.Errorf("%s uses %d placeholders but supplies %d args", q.Name, wanted, len(q.Args))
		}
	}
}

func TestBenchResultPassed(t *testing.T) {
	q := BenchQuery{Name: "x", Threshold: SlowQueryThreshold}

	fast := BenchResult{Query: q, Warm: SlowQueryThreshold / 2}
	if !fast.Passed() {
		t.Error("a fast query should pass")
	}
	slow := BenchResult{Query: q, Warm: SlowQueryThreshold * 2}
	if slow.Passed() {
		t.Error("a slow query should fail")
	}
	broken := BenchResult{Query: q, Warm: 0, Err: os.ErrNotExist}
	if broken.Passed() {
		t.Error("an errored query should never pass")
	}
}

func TestWriteReport(t *testing.T) {
	dir := t.TempDir()
	results := []BenchResult{
		{Query: BenchQuery{Name: "fast", Threshold: SlowQueryThreshold}, Warm: 5, Plan: "Index Scan"},
		{Query: BenchQuery{Name: "slow", Threshold: SlowQueryThreshold, Note: "needs an index"},
			Warm: SlowQueryThreshold * 3, Plan: "Seq Scan on submissions", SeqScans: 1},
	}

	path, err := WriteReport(results, "small", dir)
	if err != nil {
		t.Fatalf("WriteReport: %v", err)
	}

	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read report: %v", err)
	}
	text := string(body)

	for _, want := range []string{"1/2 queries within budget", "Over budget", "needs an index", "Seq Scan on submissions"} {
		if !strings.Contains(text, want) {
			t.Errorf("report is missing %q", want)
		}
	}
}

// --- schema bookkeeping ---

func TestTableLoadOrderCoversSerialTables(t *testing.T) {
	inOrder := make(map[string]bool, len(TablesInLoadOrder))
	for _, table := range TablesInLoadOrder {
		inOrder[table] = true
	}
	for _, table := range serialTables {
		if !inOrder[table] {
			t.Errorf("%s has a sequence to reset but is not in TablesInLoadOrder", table)
		}
	}
}

func TestLoadOrderPutsParentsFirst(t *testing.T) {
	position := make(map[string]int, len(TablesInLoadOrder))
	for i, table := range TablesInLoadOrder {
		position[table] = i
	}

	// child → parent it depends on
	deps := map[string]string{
		"users":                 "languages",
		"problems":              "organizations",
		"problem_data":          "problems",
		"problem_test_cases":    "problem_data",
		"submissions":           "problems",
		"submission_sources":    "submissions",
		"submission_test_cases": "submissions",
		"contest_problems":      "contests",
		"contest_submissions":   "contest_participations",
		"judge_runtimes":        "judges",
		"judge_problems":        "problems",
	}
	for child, parent := range deps {
		if position[child] < position[parent] {
			t.Errorf("%s is loaded before its parent %s", child, parent)
		}
	}
}

func TestModelToTableTargetsKnownTables(t *testing.T) {
	known := make(map[string]bool, len(TablesInLoadOrder))
	for _, table := range TablesInLoadOrder {
		known[table] = true
	}
	for model, table := range modelToTable {
		if !known[table] {
			t.Errorf("%s maps to %q, which is not a known table", model, table)
		}
	}
}

// --- helpers ---

func ptr[T any](v T) *T { return &v }

func utf8Valid(s string) bool {
	for _, r := range s {
		if r == '�' {
			return false
		}
	}
	return true
}

func placeholderCount(sql string) int {
	seen := make(map[string]bool)
	for i := 1; i <= 9; i++ {
		token := "$" + string(rune('0'+i))
		if strings.Contains(sql, token) {
			seen[token] = true
		}
	}
	return len(seen)
}

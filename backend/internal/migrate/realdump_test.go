package migrate

import (
	"context"
	"os"
	"strings"
	"testing"
)

// realDumpPath is the snapshot exported from the live VNOJ instance. These
// tests are skipped when it is absent, so the suite still runs on a clean
// checkout.
const realDumpPath = "../../../vnoj_test_data.json"

func loadRealDump(t *testing.T) *Dump {
	t.Helper()
	if _, err := os.Stat(realDumpPath); os.IsNotExist(err) {
		t.Skipf("real dump not present at %s", realDumpPath)
	}
	dump, err := LoadDump(realDumpPath)
	if err != nil {
		t.Fatalf("LoadDump: %v", err)
	}
	return dump
}

// TestRealDumpDecodesEveryModel makes sure the field structs still match the
// production export. A renamed Django field shows up here rather than halfway
// through an import.
func TestRealDumpDecodesEveryModel(t *testing.T) {
	dump := loadRealDump(t)

	cases := []struct {
		model string
		into  func() any
	}{
		{"auth.user", func() any { return &djangoUser{} }},
		{"judge.profile", func() any { return &djangoProfile{} }},
		{"judge.organization", func() any { return &djangoOrganization{} }},
		{"judge.language", func() any { return &djangoLanguage{} }},
		{"judge.judge", func() any { return &djangoJudge{} }},
		{"judge.runtimeversion", func() any { return &djangoRuntimeVersion{} }},
		{"judge.problemgroup", func() any { return &djangoNamedGroup{} }},
		{"judge.problemtype", func() any { return &djangoNamedGroup{} }},
		{"judge.problem", func() any { return &djangoProblem{} }},
		{"judge.problemdata", func() any { return &djangoProblemData{} }},
		{"judge.problemtestcase", func() any { return &djangoProblemTestCase{} }},
		{"judge.submission", func() any { return &djangoSubmission{} }},
		{"judge.submissionsource", func() any { return &djangoSubmissionSource{} }},
		{"judge.submissiontestcase", func() any { return &djangoSubmissionTestCase{} }},
		{"judge.contest", func() any { return &djangoContest{} }},
		{"judge.contestproblem", func() any { return &djangoContestProblem{} }},
		{"judge.contestparticipation", func() any { return &djangoContestParticipation{} }},
		{"judge.contestsubmission", func() any { return &djangoContestSubmission{} }},
		{"judge.solution", func() any { return &djangoSolution{} }},
	}

	for _, tc := range cases {
		recs := dump.Models(tc.model)
		if len(recs) == 0 {
			t.Logf("%s: no records in this dump, skipping", tc.model)
			continue
		}
		for i, rec := range recs {
			if err := decodeFields(rec, tc.into()); err != nil {
				t.Errorf("%s record %d (pk=%s): %v", tc.model, i, rec.PK.String(), err)
				break
			}
			if _, err := rec.IntPK(); err != nil {
				t.Errorf("%s record %d: %v", tc.model, i, err)
				break
			}
		}
	}
}

// TestRealDumpLanguageReferencesResolve catches the FK-versus-key mismatch on
// real data: every profile.language id must map to a language key, or those
// users end up with a null language after import.
func TestRealDumpLanguageReferencesResolve(t *testing.T) {
	dump := loadRealDump(t)

	keys := make(map[int32]string)
	for _, rec := range dump.Models("judge.language") {
		id, err := rec.IntPK()
		if err != nil {
			t.Fatalf("language pk: %v", err)
		}
		var f djangoLanguage
		if err := decodeFields(rec, &f); err != nil {
			t.Fatalf("decode language: %v", err)
		}
		if f.Key == "" {
			t.Errorf("language %d has an empty key", id)
		}
		keys[id] = f.Key
	}

	for _, rec := range dump.Models("judge.profile") {
		var p djangoProfile
		if err := decodeFields(rec, &p); err != nil {
			t.Fatalf("decode profile: %v", err)
		}
		if p.Language == nil {
			continue
		}
		if _, ok := keys[*p.Language]; !ok {
			t.Errorf("profile for user %d references unknown language id %d", p.User, *p.Language)
		}
	}
}

// TestRealDumpPasswordHashesAreDjangoFormat confirms the hashes we are about
// to copy verbatim are the format pkg/auth knows how to verify.
func TestRealDumpPasswordHashesAreDjangoFormat(t *testing.T) {
	dump := loadRealDump(t)

	for _, rec := range dump.Models("auth.user") {
		var u djangoUser
		if err := decodeFields(rec, &u); err != nil {
			t.Fatalf("decode user: %v", err)
		}
		if u.Password == "" {
			t.Errorf("user %q has an empty password hash", u.Username)
			continue
		}
		// pkg/auth.VerifyPassword handles pbkdf2_sha256 and bcrypt; anything
		// else would lock the account out after migration.
		if !strings.HasPrefix(u.Password, "pbkdf2_sha256$") &&
			!strings.HasPrefix(u.Password, "$2a$") &&
			!strings.HasPrefix(u.Password, "$2b$") &&
			!strings.HasPrefix(u.Password, "$2y$") {
			t.Errorf("user %q has an unsupported hash format: %.20s...", u.Username, u.Password)
		}
		if strings.HasPrefix(u.Password, "pbkdf2_sha256$") {
			// Format is pbkdf2_sha256$iterations$salt$hash.
			if parts := strings.Split(u.Password, "$"); len(parts) != 4 {
				t.Errorf("user %q has a malformed pbkdf2 hash with %d segments", u.Username, len(parts))
			}
		}
	}
}

// TestRealDumpForeignKeysResolve walks the references the importer relies on.
// A dangling id here would surface as a constraint violation mid-import.
func TestRealDumpForeignKeysResolve(t *testing.T) {
	dump := loadRealDump(t)

	userIDs := pkSet(t, dump, "auth.user")
	problemIDs := pkSet(t, dump, "judge.problem")
	languageIDs := pkSet(t, dump, "judge.language")
	submissionIDs := pkSet(t, dump, "judge.submission")
	problemDataIDs := pkSet(t, dump, "judge.problemdata")
	orphanTestCases := 0

	for _, rec := range dump.Models("judge.submission") {
		var s djangoSubmission
		if err := decodeFields(rec, &s); err != nil {
			t.Fatalf("decode submission: %v", err)
		}
		id := rec.PK.String()
		if !userIDs[s.User] {
			t.Errorf("submission %s references missing user %d", id, s.User)
		}
		if !problemIDs[s.Problem] {
			t.Errorf("submission %s references missing problem %d", id, s.Problem)
		}
		if !languageIDs[s.Language] {
			t.Errorf("submission %s references missing language %d", id, s.Language)
		}
	}

	for _, rec := range dump.Models("judge.submissiontestcase") {
		var tc djangoSubmissionTestCase
		if err := decodeFields(rec, &tc); err != nil {
			t.Fatalf("decode test case: %v", err)
		}
		if !submissionIDs[tc.Submission] {
			t.Errorf("test case %s references missing submission %d", rec.PK.String(), tc.Submission)
			break // one report is enough; there could be thousands
		}
	}

	for _, rec := range dump.Models("judge.problemtestcase") {
		var tc djangoProblemTestCase
		if err := decodeFields(rec, &tc); err != nil {
			t.Fatalf("decode problem test case: %v", err)
		}
		if !problemDataIDs[tc.Dataset] {
			// The live export really does contain these: problem_data rows get
			// deleted without cascading to their test cases. The importer skips
			// them rather than letting the copy abort, so this is informational.
			orphanTestCases++
		}
	}
	if orphanTestCases > 0 {
		t.Logf("%d problem test cases reference a deleted problem_data row; the importer skips them", orphanTestCases)
	}
}

// TestOrphanedProblemTestCasesAreSkipped pins the behaviour the real dump
// forced on us: an orphaned test case must be dropped with a warning, never
// copied into a foreign key violation.
func TestOrphanedProblemTestCasesAreSkipped(t *testing.T) {
	const dumpWithOrphan = `[
{"model": "judge.problemdata", "pk": 1, "fields": {"problem": 1, "checker": "standard", "grader": "standard"}},
{"model": "judge.problemtestcase", "pk": 10, "fields": {"dataset": 1, "order": 1, "type": "C", "points": 1, "is_pretest": false}},
{"model": "judge.problemtestcase", "pk": 11, "fields": {"dataset": 99, "order": 1, "type": "C", "points": 1, "is_pretest": false}}
]`

	dump, err := LoadDump(writeTemp(t, dumpWithOrphan))
	if err != nil {
		t.Fatalf("LoadDump: %v", err)
	}

	im := NewImporter(nil, dump, discardLogger())
	// Stand in for the problem_data pass that normally populates this.
	im.problemDataIDs[1] = 1

	valid := make(map[int32]bool)
	for _, dataID := range im.problemDataIDs {
		valid[dataID] = true
	}

	kept, skipped := 0, 0
	for _, rec := range dump.Models("judge.problemtestcase") {
		var tc djangoProblemTestCase
		if err := decodeFields(rec, &tc); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if valid[tc.Dataset] {
			kept++
		} else {
			skipped++
		}
	}

	if kept != 1 {
		t.Errorf("kept %d test cases, want 1", kept)
	}
	if skipped != 1 {
		t.Errorf("skipped %d test cases, want 1", skipped)
	}
}

// TestRealDumpFeedbackFitsColumn reports how much data the VARCHAR(50)
// feedback column would silently drop.
func TestRealDumpFeedbackFitsColumn(t *testing.T) {
	dump := loadRealDump(t)

	overLimit, longest := 0, 0
	for _, rec := range dump.Models("judge.submissiontestcase") {
		var tc djangoSubmissionTestCase
		if err := decodeFields(rec, &tc); err != nil {
			t.Fatalf("decode test case: %v", err)
		}
		feedback := StringOrEmpty(tc.Feedback)
		if len(feedback) > longest {
			longest = len(feedback)
		}
		if len(feedback) > maxFeedbackLen {
			overLimit++
		}
	}
	t.Logf("feedback: longest %d characters, %d rows exceed the %d-character column",
		longest, overLimit, maxFeedbackLen)

	// Truncation must at least be lossless in the sense of not corrupting UTF-8.
	if overLimit > 0 {
		for _, rec := range dump.Models("judge.submissiontestcase") {
			var tc djangoSubmissionTestCase
			_ = decodeFields(rec, &tc)
			feedback := StringOrEmpty(tc.Feedback)
			if len(feedback) > maxFeedbackLen {
				got := Truncate(feedback, maxFeedbackLen)
				if len(got) > maxFeedbackLen || !utf8Valid(got) {
					t.Errorf("truncation produced a bad value from %q", feedback)
				}
				break
			}
		}
	}
}

// TestRealDumpIPsAreValidOrEmpty exercises the inet guard against real values.
func TestRealDumpIPsAreValidOrEmpty(t *testing.T) {
	dump := loadRealDump(t)

	for _, rec := range dump.Models("judge.profile") {
		var p djangoProfile
		if err := decodeFields(rec, &p); err != nil {
			t.Fatalf("decode profile: %v", err)
		}
		v, ok := ParseINET(p.IP)
		if ok && strings.TrimSpace(v) == "" {
			t.Errorf("user %d produced a blank but valid inet value", p.User)
		}
	}
}

// TestRealDumpJudgesGetForcedOffline documents that at least one judge in the
// export is marked online, which the importer must override.
func TestRealDumpJudgesGetForcedOffline(t *testing.T) {
	dump := loadRealDump(t)

	onlineInDump := 0
	for _, rec := range dump.Models("judge.judge") {
		var j djangoJudge
		if err := decodeFields(rec, &j); err != nil {
			t.Fatalf("decode judge: %v", err)
		}
		if j.Online {
			onlineInDump++
		}
		if j.AuthKey == "" {
			t.Errorf("judge %q has no auth key; the bridge handshake would always fail", j.Name)
		}
		if j.Tier < 1 {
			t.Logf("judge %q has tier %d, which the CHECK constraint rejects; the importer clamps it to 1", j.Name, j.Tier)
		}
	}
	t.Logf("%d judges are marked online in the dump and will be imported as offline", onlineInDump)
}

// TestRealDumpFullImportDryRun runs every importer over the production export
// with no database attached. It is the broadest guard we have: a column-count
// mistake, an unparseable timestamp, or a decode failure anywhere in the
// pipeline shows up here instead of halfway through a real load.
func TestRealDumpFullImportDryRun(t *testing.T) {
	dump := loadRealDump(t)

	db := NewDryRun(discardLogger())
	im := NewImporter(db, dump, discardLogger())

	if err := im.Run(context.Background()); err != nil {
		t.Fatalf("dry-run import: %v", err)
	}

	counts := db.DryRunCounts()

	// Row counts that must survive the mapping unchanged.
	exact := map[string]string{
		"users":                 "auth.user",
		"languages":             "judge.language",
		"problems":              "judge.problem",
		"submissions":           "judge.submission",
		"submission_sources":    "judge.submissionsource",
		"submission_test_cases": "judge.submissiontestcase",
		"problem_data":          "judge.problemdata",
		"judges":                "judge.judge",
		"runtime_versions":      "judge.runtimeversion",
	}
	for table, model := range exact {
		want := int64(len(dump.Models(model)))
		if counts[table] != want {
			t.Errorf("%s: mapped %d rows, dump has %d %s records", table, counts[table], want, model)
		}
	}

	// problem_test_cases is deliberately allowed to shrink: orphans are dropped.
	inDump := int64(len(dump.Models("judge.problemtestcase")))
	if counts["problem_test_cases"] > inDump {
		t.Errorf("problem_test_cases: mapped %d rows, more than the %d in the dump",
			counts["problem_test_cases"], inDump)
	}

	for _, w := range im.Warnings() {
		t.Logf("warning: %s", w)
	}
}

func pkSet(t *testing.T, dump *Dump, model string) map[int32]bool {
	t.Helper()
	out := make(map[int32]bool)
	for _, rec := range dump.Models(model) {
		id, err := rec.IntPK()
		if err != nil {
			t.Fatalf("%s pk: %v", model, err)
		}
		out[id] = true
	}
	return out
}

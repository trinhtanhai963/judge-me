package migrate

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"math/rand"
	"strings"
	"time"
)

// SeedProfile describes how much mock data to generate.
type SeedProfile struct {
	Name        string
	Users       int
	Problems    int
	Submissions int
}

var (
	ProfileSmall = SeedProfile{Name: "small", Users: 5000, Problems: 500, Submissions: 50000}
	ProfileLarge = SeedProfile{Name: "large", Users: 50000, Problems: 2000, Submissions: 1000000}
)

func ProfileByName(name string) (SeedProfile, error) {
	switch strings.ToLower(name) {
	case "small":
		return ProfileSmall, nil
	case "large":
		return ProfileLarge, nil
	default:
		return SeedProfile{}, fmt.Errorf("unknown scale %q (want small or large)", name)
	}
}

// resultMix is the verdict distribution observed on a real judge. Seeding a
// uniform mix would make every result-filtered query look equally selective,
// which is not what the planner faces in production.
var resultMix = []struct {
	code   string
	weight float64
}{
	{"AC", 0.35},
	{"WA", 0.30},
	{"TLE", 0.15},
	{"RTE", 0.08},
	{"CE", 0.07},
	{"MLE", 0.03},
	{"IE", 0.02},
}

// languageKeys are seeded alongside submissions so language filters are real.
var seedLanguages = []struct {
	key, name, common, ext string
}{
	{"CPP17", "C++17", "C++", "cpp"},
	{"CPP20", "C++20", "C++", "cpp"},
	{"PY3", "Python 3", "Python", "py"},
	{"JAVA", "Java 17", "Java", "java"},
	{"C", "C11", "C", "c"},
	{"GO", "Go", "Go", "go"},
	{"RUST", "Rust", "Rust", "rs"},
	{"PAS", "Pascal", "Pascal", "pas"},
}

// Seeder generates benchmark-grade mock data.
type Seeder struct {
	db      *DB
	profile SeedProfile
	logger  *slog.Logger
	rng     *rand.Rand
}

func NewSeeder(db *DB, profile SeedProfile, logger *slog.Logger, seed int64) *Seeder {
	return &Seeder{
		db:      db,
		profile: profile,
		logger:  logger,
		rng:     rand.New(rand.NewSource(seed)),
	}
}

func (s *Seeder) Run(ctx context.Context) error {
	start := time.Now()
	s.logger.Info("Seeding mock data", "profile", s.profile.Name,
		"users", s.profile.Users, "problems", s.profile.Problems, "submissions", s.profile.Submissions)

	steps := []struct {
		name string
		fn   func(context.Context) error
	}{
		{"languages", s.seedLanguages},
		{"problem groups and types", s.seedGroupsAndTypes},
		{"organizations", s.seedOrganizations},
		{"users", s.seedUsers},
		{"organization members", s.seedOrgMembers},
		{"problems", s.seedProblems},
		{"submissions", s.seedSubmissions},
	}
	for _, step := range steps {
		if err := step.fn(ctx); err != nil {
			return fmt.Errorf("seed %s: %w", step.name, err)
		}
	}

	if err := s.db.ResetSequences(ctx); err != nil {
		return err
	}
	// Without fresh statistics the planner still believes the tables are empty.
	if err := s.db.Analyze(ctx); err != nil {
		return err
	}

	s.logger.Info("Seeding finished", "profile", s.profile.Name, "took", time.Since(start).Round(time.Second))
	return nil
}

func (s *Seeder) seedLanguages(ctx context.Context) error {
	rows := make([][]any, 0, len(seedLanguages))
	for i, l := range seedLanguages {
		rows = append(rows, []any{
			i + 1, l.key, l.name, l.key, l.common,
			"text", "text", "", "", "", l.ext, false, 0, true,
		})
	}
	_, err := s.db.CopyInto(ctx, "languages", []string{
		"id", "key", "name", "short_name", "common_name",
		"ace_mode", "pygments_name", "template", "info", "description",
		"extension", "file_only", "file_size_limit", "include_in_problem",
	}, rows)
	return err
}

func (s *Seeder) seedGroupsAndTypes(ctx context.Context) error {
	groups := [][]any{
		{1, "uncategorized", "Uncategorized"},
		{2, "beginner", "Beginner"},
		{3, "intermediate", "Intermediate"},
		{4, "advanced", "Advanced"},
	}
	if _, err := s.db.CopyInto(ctx, "problem_groups", []string{"id", "name", "full_name"}, groups); err != nil {
		return err
	}
	types := [][]any{
		{1, "dp", "Dynamic Programming"},
		{2, "graph", "Graph Theory"},
		{3, "math", "Mathematics"},
		{4, "greedy", "Greedy"},
		{5, "string", "String Processing"},
	}
	_, err := s.db.CopyInto(ctx, "problem_types", []string{"id", "name", "full_name"}, types)
	return err
}

const seedOrgCount = 20

func (s *Seeder) seedOrganizations(ctx context.Context) error {
	rows := make([][]any, 0, seedOrgCount)
	for i := 1; i <= seedOrgCount; i++ {
		rows = append(rows, []any{
			i, fmt.Sprintf("Organization %d", i), fmt.Sprintf("org%d", i),
			fmt.Sprintf("ORG%d", i), "", "",
			i%3 != 0, false, 0, nil,
			0.0, 0, 0.0, 0.0, 0.0, 100.0, time.Now(),
		})
	}
	_, err := s.db.CopyInto(ctx, "organizations", []string{
		"id", "name", "slug", "short_name", "about", "logo_override_image",
		"is_open", "is_unlisted", "slots", "access_code",
		"performance_points", "member_count",
		"current_consumed_credit", "paid_credit", "free_credit", "monthly_free_credit_limit",
		"created_at",
	}, rows)
	return err
}

// bcryptPlaceholder is a real bcrypt hash of "password" at cost 12. Seeded
// users are never logged into, but the column is NOT NULL and a realistic
// 60-byte value keeps row widths honest.
const bcryptPlaceholder = "$2a$12$LQv3c1yqBWVHxkd0LHAkCOYz6TtxMQJqhN8/LewKyDPfZ.6PBGQ4."

func (s *Seeder) seedUsers(ctx context.Context) error {
	rows := make([][]any, 0, s.profile.Users)
	now := time.Now()

	for i := 1; i <= s.profile.Users; i++ {
		// Roughly 5% unlisted, so ComputeProblemStats has rows to exclude.
		unlisted := s.rng.Float64() < 0.05
		// Points follow the same skew as submissions: a few very active users.
		points := math.Floor(s.zipfWeight() * 5000)

		var rating *int32
		if s.rng.Float64() < 0.4 {
			r := int32(800 + s.rng.Intn(2400))
			rating = &r
		}

		joined := now.AddDate(0, 0, -s.rng.Intn(1095))
		rows = append(rows, []any{
			i, fmt.Sprintf("user%d", i), fmt.Sprintf("user%d@example.test", i),
			bcryptPlaceholder, fmt.Sprintf("User %d", i),
			"", "UTC", seedLanguages[i%len(seedLanguages)].key,
			"github", "light", "auto",
			true, i%500 == 0, i == 1, unlisted,
			points, points * 0.85, int32(points / 50),
			rating, rating, nil,
			nil, joined,
			false, nil, nil,
			joined, joined,
		})
	}

	_, err := s.db.CopyInto(ctx, "users", []string{
		"id", "username", "email", "password_hash", "display_name",
		"about", "timezone", "language_id",
		"ace_theme", "site_theme", "math_engine",
		"is_active", "is_staff", "is_superuser", "is_unlisted",
		"points", "performance_points", "problem_count",
		"rating", "max_rating", "current_contest_id",
		"ip", "last_access",
		"mfa_enabled", "totp_key", "scratch_codes",
		"created_at", "updated_at",
	}, rows)
	return err
}

func (s *Seeder) seedOrgMembers(ctx context.Context) error {
	var rows [][]any
	seen := make(map[[2]int]bool)
	// About a third of users belong to an organization.
	for i := 1; i <= s.profile.Users; i++ {
		if s.rng.Float64() > 0.33 {
			continue
		}
		org := 1 + s.rng.Intn(seedOrgCount)
		key := [2]int{org, i}
		if seen[key] {
			continue
		}
		seen[key] = true
		rows = append(rows, []any{org, i, time.Now()})
	}
	_, err := s.db.CopyInto(ctx, "organization_members",
		[]string{"organization_id", "user_id", "joined_at"}, rows)
	return err
}

func (s *Seeder) seedProblems(ctx context.Context) error {
	rows := make([][]any, 0, s.profile.Problems)
	var typeRows, langRows, authorRows [][]any
	now := time.Now()

	for i := 1; i <= s.profile.Problems; i++ {
		// 20% org-private forces ListVisibleProblems down its EXISTS branch
		// instead of short-circuiting on is_public.
		orgPrivate := s.rng.Float64() < 0.20
		var orgID *int32
		isPublic := true
		if orgPrivate {
			id := int32(1 + s.rng.Intn(seedOrgCount))
			orgID = &id
		} else if s.rng.Float64() < 0.10 {
			// A slice of problems stay entirely private (drafts).
			isPublic = false
		}

		points := float64(1 + s.rng.Intn(50))
		created := now.AddDate(0, 0, -s.rng.Intn(1095))

		rows = append(rows, []any{
			i, fmt.Sprintf("prob%04d", i), fmt.Sprintf("Problem %d", i),
			strings.Repeat("Sample problem statement. ", 20),
			"", "",
			float64(1+s.rng.Intn(10)), int32(65536 << uint(s.rng.Intn(3))),
			points, s.rng.Float64() < 0.5, false,
			isPublic, orgPrivate, orgID,
			false, false,
			"F", "O", "A", false,
			int32(1 + s.rng.Intn(4)), nil,
			"", "",
			0, 0.0, created, nil, created, created,
		})

		for _, t := range s.rng.Perm(5)[:1+s.rng.Intn(2)] {
			typeRows = append(typeRows, []any{i, t + 1})
		}
		// Half the problems restrict languages, so the allow-list branch of
		// Submit is exercised rather than always short-circuiting on "empty".
		if s.rng.Float64() < 0.5 {
			for _, l := range s.rng.Perm(len(seedLanguages))[:3] {
				langRows = append(langRows, []any{i, l + 1})
			}
		}
		// A handful of authors per problem, drawn from the first 200 users.
		authorRows = append(authorRows, []any{i, 1 + s.rng.Intn(200)})
	}

	if _, err := s.db.CopyInto(ctx, "problems", []string{
		"id", "code", "name", "description", "pdf_url", "source",
		"time_limit", "memory_limit", "points", "partial", "short_circuit",
		"is_public", "is_organization_private", "organization_id",
		"is_manually_managed", "is_full_markup",
		"submission_source_visibility_mode", "testcase_visibility_mode",
		"testcase_result_visibility_mode", "allow_view_feedback",
		"group_id", "license_id", "og_image", "summary",
		"user_count", "ac_rate", "date", "deleted_at", "created_at", "updated_at",
	}, rows); err != nil {
		return err
	}

	if _, err := s.db.CopyInto(ctx, "problem_type_mappings",
		[]string{"problem_id", "type_id"}, dedupePairs(typeRows)); err != nil {
		return err
	}
	if _, err := s.db.CopyInto(ctx, "problem_allowed_languages",
		[]string{"problem_id", "language_id"}, dedupePairs(langRows)); err != nil {
		return err
	}
	_, err := s.db.CopyInto(ctx, "problem_authors",
		[]string{"problem_id", "user_id"}, dedupePairs(authorRows))
	return err
}

// seedSubmissions writes submissions plus their sources and test cases,
// flushing in slices so a million-row profile never holds everything at once.
func (s *Seeder) seedSubmissions(ctx context.Context) error {
	const flushEvery = 20000
	now := time.Now()

	subs := make([][]any, 0, flushEvery)
	sources := make([][]any, 0, flushEvery)
	cases := make([][]any, 0, flushEvery*20)
	caseID := 1

	flush := func() error {
		if _, err := s.db.CopyInto(ctx, "submissions", []string{
			"id", "user_id", "problem_id", "language_id", "date",
			"time", "memory", "points", "case_points", "case_total",
			"status", "result", "error",
			"current_testcase", "batch", "judged_on_id", "judged_date", "rejudged_date",
			"is_pretested", "contest_object_id", "locked_after",
		}, subs); err != nil {
			return err
		}
		if _, err := s.db.CopyInto(ctx, "submission_sources",
			[]string{"id", "submission_id", "source"}, sources); err != nil {
			return err
		}
		if _, err := s.db.CopyInto(ctx, "submission_test_cases", []string{
			"id", "submission_id", "case", "status",
			"time", "memory", "points", "total", "batch",
			"feedback", "extended_feedback", "output",
		}, cases); err != nil {
			return err
		}
		subs = subs[:0]
		sources = sources[:0]
		cases = cases[:0]
		return nil
	}

	for id := 1; id <= s.profile.Submissions; id++ {
		// Skewed picks: a small number of users and problems dominate, which
		// is what makes per-user and per-problem indexes worth measuring.
		userID := s.zipfPick(s.profile.Users)
		problemID := s.zipfPick(s.profile.Problems)
		langID := 1 + s.rng.Intn(len(seedLanguages))

		result := s.pickResult()
		// Spread over three years so date-ordered and heatmap queries have
		// something real to scan.
		date := now.Add(-time.Duration(s.rng.Int63n(int64(3 * 365 * 24 * time.Hour))))

		caseCount := 5 + s.rng.Intn(46)
		// A quarter of submissions are batched, exercising the batch-aware
		// aggregation path.
		batched := s.rng.Float64() < 0.25

		var maxTime, maxMem, casePoints, caseTotal float64

		if result != "CE" && result != "IE" {
			for c := 1; c <= caseCount; c++ {
				caseStatus := "AC"
				pts := 1.0
				if result != "AC" && c == caseCount {
					caseStatus = result
					pts = 0
				}
				t := s.rng.Float64() * 2
				mem := 1024 + s.rng.Float64()*60000
				if t > maxTime {
					maxTime = t
				}
				if mem > maxMem {
					maxMem = mem
				}
				casePoints += pts
				caseTotal += 1

				var batch any
				if batched {
					batch = int32(1 + (c-1)/10)
				}
				cases = append(cases, []any{
					caseID, id, int32(c), caseStatus,
					t, mem, pts, 1.0, batch,
					"", "", "",
				})
				caseID++
			}
		}

		problemPoints := float64(1 + s.rng.Intn(50))
		points := 0.0
		if caseTotal > 0 {
			points = math.Round(casePoints/caseTotal*problemPoints*1000) / 1000
		}
		status := "D"
		if result == "CE" || result == "IE" {
			status = result
			points = 0
		}

		subs = append(subs, []any{
			id, userID, problemID, langID, date,
			nullIfZero(maxTime), nullIfZero(maxMem), points, casePoints, caseTotal,
			status, result, nil,
			int32(caseCount), batched, nil, date, nil,
			false, nil, nil,
		})
		sources = append(sources, []any{id, id, s.mockSource(langID)})

		if len(subs) >= flushEvery {
			if err := flush(); err != nil {
				return err
			}
			s.logger.Info("Seeded submissions", "done", id, "total", s.profile.Submissions)
		}
	}

	return flush()
}

func (s *Seeder) mockSource(langID int) string {
	switch seedLanguages[langID-1].key {
	case "PY3":
		return "import sys\nprint(sum(map(int, sys.stdin.read().split())))\n"
	case "JAVA":
		return "public class Main { public static void main(String[] a){ System.out.println(1); } }\n"
	default:
		return "#include <bits/stdc++.h>\nint main(){int a,b;std::cin>>a>>b;std::cout<<a+b;}\n"
	}
}

// pickResult samples the verdict distribution.
func (s *Seeder) pickResult() string {
	r := s.rng.Float64()
	var cum float64
	for _, entry := range resultMix {
		cum += entry.weight
		if r < cum {
			return entry.code
		}
	}
	return resultMix[len(resultMix)-1].code
}

// zipfWeight returns a value in (0,1] that is heavily biased toward small
// numbers, approximating the Zipf-like activity distribution of a real judge.
func (s *Seeder) zipfWeight() float64 {
	return 1.0 / (1.0 + s.rng.Float64()*20)
}

// zipfPick chooses an id in [1,n] where low ids are far more likely, modelling
// "a few users submit constantly, most submit rarely".
//
// For u uniform in [0,1), pow(u, k)*n puts the top x fraction of ids at
// x^(1/k) of all draws. With k = 3 the busiest 10% of ids take about 46% of
// submissions, which is close to what a real judge looks like. A smaller
// exponent flattens the curve until per-user indexes benchmark better than
// they ever would in production.
const zipfExponent = 3.0

func (s *Seeder) zipfPick(n int) int32 {
	if n <= 1 {
		return 1
	}
	u := s.rng.Float64()
	idx := int(math.Pow(u, zipfExponent) * float64(n))
	if idx < 0 {
		idx = 0
	}
	if idx >= n {
		idx = n - 1
	}
	return int32(idx + 1)
}

func nullIfZero(v float64) any {
	if v == 0 {
		return nil
	}
	return v
}

// dedupePairs removes duplicate (a,b) rows, since several junction tables have
// a composite primary key that CopyFrom cannot resolve conflicts for.
func dedupePairs(rows [][]any) [][]any {
	seen := make(map[[2]any]bool, len(rows))
	out := make([][]any, 0, len(rows))
	for _, row := range rows {
		if len(row) != 2 {
			out = append(out, row)
			continue
		}
		key := [2]any{row[0], row[1]}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, row)
	}
	return out
}

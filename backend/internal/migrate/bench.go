package migrate

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// SlowQueryThreshold is the budget for a paginated list query. Anything above
// this needs an index before it ships.
const SlowQueryThreshold = 100 * time.Millisecond

// BenchQuery is one measured statement.
type BenchQuery struct {
	Name      string
	SQL       string
	Args      []any
	Threshold time.Duration
	Note      string
}

// BenchResult holds the timings and plan for one query.
type BenchResult struct {
	Query    BenchQuery
	Cold     time.Duration
	Warm     time.Duration
	Plan     string
	SeqScans int
	Err      error
}

// Passed reports whether the warm run met the query's budget.
func (r BenchResult) Passed() bool {
	return r.Err == nil && r.Warm <= r.Query.Threshold
}

// BenchQueries returns the statements to measure. They mirror the SQL that
// sqlc generates for the hot API paths, with literal arguments so they can run
// standalone under EXPLAIN.
//
// cursor is the submission id the keyset pagination case starts from; it should
// sit deep in the table so it is comparable to the OFFSET case.
func BenchQueries(userID, problemID, cursor int32) []BenchQuery {
	listThreshold := SlowQueryThreshold
	aggThreshold := 300 * time.Millisecond
	pointThreshold := 10 * time.Millisecond

	visibilityPredicate := `
      AND (
        $1::bool
        OR p.is_public = TRUE AND p.is_organization_private = FALSE
        OR (p.is_organization_private = TRUE AND EXISTS(
            SELECT 1 FROM organization_members om
            WHERE om.organization_id = p.organization_id AND om.user_id = $2))
        OR EXISTS(SELECT 1 FROM problem_authors pa WHERE pa.problem_id = p.id AND pa.user_id = $2)
        OR EXISTS(SELECT 1 FROM problem_curators pc WHERE pc.problem_id = p.id AND pc.user_id = $2)
        OR EXISTS(SELECT 1 FROM problem_testers pt WHERE pt.problem_id = p.id AND pt.user_id = $2)
      )`

	return []BenchQuery{
		{
			Name: "ListVisibleProblems/anonymous",
			SQL: `SELECT p.id, p.code, p.name, p.points, p.ac_rate, p.user_count
			      FROM problems p WHERE p.deleted_at IS NULL` + visibilityPredicate + `
			      ORDER BY p.code LIMIT 50 OFFSET 0`,
			Args:      []any{false, int32(0)},
			Threshold: listThreshold,
			Note:      "five EXISTS branches; watch for a sequential scan on the junction tables",
		},
		{
			Name: "ListVisibleProblems/user",
			SQL: `SELECT p.id, p.code, p.name, p.points, p.ac_rate, p.user_count
			      FROM problems p WHERE p.deleted_at IS NULL` + visibilityPredicate + `
			      ORDER BY p.code LIMIT 50 OFFSET 0`,
			Args:      []any{false, userID},
			Threshold: listThreshold,
		},
		{
			Name: "ListVisibleProblems/staff",
			SQL: `SELECT p.id, p.code, p.name, p.points, p.ac_rate, p.user_count
			      FROM problems p WHERE p.deleted_at IS NULL` + visibilityPredicate + `
			      ORDER BY p.code LIMIT 50 OFFSET 0`,
			Args:      []any{true, userID},
			Threshold: listThreshold,
			Note:      "staff shortcut should collapse the predicate entirely",
		},
		{
			Name: "CountVisibleProblems",
			SQL: `SELECT COUNT(*) FROM problems p WHERE p.deleted_at IS NULL` + visibilityPredicate,
			Args:      []any{false, userID},
			Threshold: listThreshold,
			Note:      "repeats the list predicate; if slow, fold into the list via COUNT(*) OVER()",
		},
		{
			Name: "ListSubmissions/page1",
			SQL: `SELECT s.id, s.user_id, s.problem_id, s.date, s.status, s.result,
			             u.username, p.code, l.key
			      FROM submissions s
			      JOIN users u ON s.user_id = u.id
			      JOIN problems p ON s.problem_id = p.id
			      JOIN languages l ON s.language_id = l.id
			      ORDER BY s.id DESC LIMIT 20 OFFSET 0`,
			Threshold: listThreshold,
		},
		{
			Name: "ListSubmissions/deepOffset",
			SQL: `SELECT s.id, s.user_id, s.problem_id, s.date, s.status, s.result,
			             u.username, p.code, l.key
			      FROM submissions s
			      JOIN users u ON s.user_id = u.id
			      JOIN problems p ON s.problem_id = p.id
			      JOIN languages l ON s.language_id = l.id
			      ORDER BY s.id DESC LIMIT 20 OFFSET 100000`,
			Threshold: listThreshold,
			Note:      "deep OFFSET is the classic pagination trap; the keyset variant below is the fix",
		},
		{
			Name: "ListSubmissions/keyset",
			SQL: `SELECT s.id, s.user_id, s.problem_id, s.date, s.status, s.result,
			             u.username, p.code, l.key
			      FROM submissions s
			      JOIN users u ON s.user_id = u.id
			      JOIN problems p ON s.problem_id = p.id
			      JOIN languages l ON s.language_id = l.id
			      WHERE s.id < $1
			      ORDER BY s.id DESC LIMIT 20`,
			Args:      []any{cursor},
			Threshold: listThreshold,
			Note:      "same depth as deepOffset, but cost is independent of how far in the list we are",
		},
		{
			Name: "ListSubmissions/byUser",
			SQL: `SELECT s.id, s.problem_id, s.date, s.status, s.result
			      FROM submissions s WHERE s.user_id = $1
			      ORDER BY s.id DESC LIMIT 20`,
			Args:      []any{userID},
			Threshold: listThreshold,
		},
		{
			Name: "ListSubmissions/byResult",
			SQL: `SELECT s.id, s.problem_id, s.date, s.status, s.result
			      FROM submissions s WHERE s.result = 'AC'
			      ORDER BY s.id DESC LIMIT 20`,
			Threshold: listThreshold,
			Note:      "AC is roughly a third of all rows, so this is the least selective filter",
		},
		{
			Name:      "GetUserProfile",
			SQL:       `SELECT id, username, points, performance_points, problem_count, rating FROM users WHERE username = $1`,
			Args:      []any{fmt.Sprintf("user%d", userID)},
			Threshold: pointThreshold,
		},
		{
			Name: "GetUserSolvedProblemIDs",
			SQL: `SELECT DISTINCT problem_id FROM submissions
			      WHERE user_id = $1 AND result = 'AC'`,
			Args:      []any{userID},
			Threshold: listThreshold,
		},
		{
			Name: "GetSubmissionHeatmap",
			SQL: `SELECT DATE(date) AS day, COUNT(*) FROM submissions
			      WHERE user_id = $1 AND date > NOW() - INTERVAL '365 days'
			      GROUP BY DATE(date) ORDER BY day`,
			Args:      []any{userID},
			Threshold: aggThreshold,
		},
		{
			Name: "ComputeProblemStats",
			SQL: `SELECT COUNT(DISTINCT s.user_id) FILTER (WHERE s.result = 'AC'),
			             COUNT(*), COUNT(*) FILTER (WHERE s.result = 'AC')
			      FROM submissions s
			      JOIN users u ON u.id = s.user_id
			      WHERE s.problem_id = $1 AND u.is_unlisted = FALSE`,
			Args:      []any{problemID},
			Threshold: aggThreshold,
			Note:      "runs after every grading, so it sits on the judge throughput path",
		},
		{
			Name: "GetUserBestSubmissionsPerProblem",
			SQL: `SELECT problem_id, MAX(points) FROM submissions
			      WHERE user_id = $1 AND points IS NOT NULL
			      GROUP BY problem_id`,
			Args:      []any{userID},
			Threshold: aggThreshold,
			Note:      "also on the post-grading path, via CalculatePoints",
		},
		{
			Name:      "ListProblemSubmissionsForRescore",
			SQL:       `SELECT id, case_points, case_total FROM submissions WHERE problem_id = $1 AND status = 'D'`,
			Args:      []any{problemID},
			Threshold: aggThreshold,
		},
	}
}

// Benchmarker runs the query set and writes a report.
type Benchmarker struct {
	db     *DB
	logger *slog.Logger
}

func NewBenchmarker(db *DB, logger *slog.Logger) *Benchmarker {
	return &Benchmarker{db: db, logger: logger}
}

// Run measures every query cold then warm, capturing the plan from the warm run.
func (b *Benchmarker) Run(ctx context.Context, queries []BenchQuery) ([]BenchResult, error) {
	// Stale statistics make every plan below meaningless.
	if err := b.db.Analyze(ctx); err != nil {
		return nil, err
	}

	results := make([]BenchResult, 0, len(queries))
	for _, q := range queries {
		res := BenchResult{Query: q}

		cold, err := b.timeQuery(ctx, q)
		if err != nil {
			res.Err = err
			results = append(results, res)
			b.logger.Error("Benchmark query failed", "query", q.Name, "error", err)
			continue
		}
		res.Cold = cold

		warm, err := b.timeQuery(ctx, q)
		if err != nil {
			res.Err = err
			results = append(results, res)
			continue
		}
		res.Warm = warm

		plan, err := b.explain(ctx, q)
		if err != nil {
			res.Err = err
		} else {
			res.Plan = plan
			res.SeqScans = strings.Count(plan, "Seq Scan")
		}

		level := slog.LevelInfo
		if !res.Passed() {
			level = slog.LevelWarn
		}
		b.logger.Log(ctx, level, "Benchmarked query",
			"query", q.Name,
			"cold", cold.Round(time.Microsecond),
			"warm", warm.Round(time.Microsecond),
			"budget", q.Threshold,
			"seq_scans", res.SeqScans,
			"passed", res.Passed())

		results = append(results, res)
	}
	return results, nil
}

func (b *Benchmarker) timeQuery(ctx context.Context, q BenchQuery) (time.Duration, error) {
	start := time.Now()
	rows, err := b.db.pool.Query(ctx, q.SQL, q.Args...)
	if err != nil {
		return 0, err
	}
	// Drain: without consuming rows the server-side work is not all accounted for.
	for rows.Next() {
	}
	err = rows.Err()
	rows.Close()
	return time.Since(start), err
}

func (b *Benchmarker) explain(ctx context.Context, q BenchQuery) (string, error) {
	rows, err := b.db.pool.Query(ctx, "EXPLAIN (ANALYZE, BUFFERS) "+q.SQL, q.Args...)
	if err != nil {
		return "", err
	}
	defer rows.Close()

	var lines []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			return "", err
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n"), rows.Err()
}

// WriteReport renders the results as markdown.
func WriteReport(results []BenchResult, profile string, dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, fmt.Sprintf("bench-%s.md", profile))

	var sb strings.Builder
	fmt.Fprintf(&sb, "# SQL Benchmark — profile `%s`\n\n", profile)
	fmt.Fprintf(&sb, "Generated %s\n\n", time.Now().Format(time.RFC3339))

	failed := make([]BenchResult, 0)
	for _, r := range results {
		if !r.Passed() {
			failed = append(failed, r)
		}
	}

	fmt.Fprintf(&sb, "**%d/%d queries within budget.**\n\n", len(results)-len(failed), len(results))

	sb.WriteString("| Query | Cold | Warm | Budget | Seq scans | Status |\n")
	sb.WriteString("|---|---:|---:|---:|---:|---|\n")
	for _, r := range results {
		status := "✅ pass"
		if r.Err != nil {
			status = "💥 error"
		} else if !r.Passed() {
			status = "⚠️ over budget"
		}
		fmt.Fprintf(&sb, "| `%s` | %v | %v | %v | %d | %s |\n",
			r.Query.Name,
			r.Cold.Round(time.Microsecond),
			r.Warm.Round(time.Microsecond),
			r.Query.Threshold,
			r.SeqScans, status)
	}

	if len(failed) > 0 {
		sb.WriteString("\n## Over budget — needs an index\n\n")
		sort.Slice(failed, func(i, j int) bool { return failed[i].Warm > failed[j].Warm })
		for _, r := range failed {
			fmt.Fprintf(&sb, "### `%s` — %v (budget %v)\n\n", r.Query.Name, r.Warm.Round(time.Microsecond), r.Query.Threshold)
			if r.Query.Note != "" {
				fmt.Fprintf(&sb, "> %s\n\n", r.Query.Note)
			}
			if r.Err != nil {
				fmt.Fprintf(&sb, "Error: `%v`\n\n", r.Err)
			}
			fmt.Fprintf(&sb, "```\n%s\n```\n\n", r.Plan)
		}
	}

	sb.WriteString("\n## All plans\n\n")
	for _, r := range results {
		fmt.Fprintf(&sb, "<details><summary><code>%s</code></summary>\n\n", r.Query.Name)
		if r.Query.Note != "" {
			fmt.Fprintf(&sb, "> %s\n\n", r.Query.Note)
		}
		fmt.Fprintf(&sb, "```sql\n%s\n```\n\n```\n%s\n```\n\n</details>\n\n", strings.TrimSpace(r.Query.SQL), r.Plan)
	}

	if err := os.WriteFile(path, []byte(sb.String()), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

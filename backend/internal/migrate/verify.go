package migrate

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
)

// modelToTable maps a Django model to the table its rows land in, for verify.
var modelToTable = map[string]string{
	"judge.language":           "languages",
	"judge.problemgroup":       "problem_groups",
	"judge.problemtype":        "problem_types",
	"judge.organization":       "organizations",
	"auth.user":                "users",
	"judge.judge":              "judges",
	"judge.runtimeversion":     "runtime_versions",
	"judge.problem":            "problems",
	"judge.problemdata":        "problem_data",
	"judge.problemtestcase":    "problem_test_cases",
	"judge.solution":           "solutions",
	"judge.contest":            "contests",
	"judge.contestproblem":     "contest_problems",
	"judge.contestparticipation": "contest_participations",
	"judge.submission":         "submissions",
	"judge.submissionsource":   "submission_sources",
	"judge.submissiontestcase": "submission_test_cases",
	"judge.contestsubmission":  "contest_submissions",
}

// orphanCheck looks for rows whose foreign key points at nothing.
type orphanCheck struct {
	label  string
	query  string
}

var orphanChecks = []orphanCheck{
	{"submissions → users", `SELECT COUNT(*) FROM submissions s LEFT JOIN users u ON u.id = s.user_id WHERE u.id IS NULL`},
	{"submissions → problems", `SELECT COUNT(*) FROM submissions s LEFT JOIN problems p ON p.id = s.problem_id WHERE p.id IS NULL`},
	{"submissions → languages", `SELECT COUNT(*) FROM submissions s LEFT JOIN languages l ON l.id = s.language_id WHERE l.id IS NULL`},
	{"submission_test_cases → submissions", `SELECT COUNT(*) FROM submission_test_cases t LEFT JOIN submissions s ON s.id = t.submission_id WHERE s.id IS NULL`},
	{"problem_test_cases → problem_data", `SELECT COUNT(*) FROM problem_test_cases t LEFT JOIN problem_data d ON d.id = t.problem_data_id WHERE d.id IS NULL`},
	{"users with an unknown language key", `SELECT COUNT(*) FROM users u WHERE u.language_id IS NOT NULL AND NOT EXISTS(SELECT 1 FROM languages l WHERE l.key = u.language_id)`},
	{"judges left marked online", `SELECT COUNT(*) FROM judges WHERE online = TRUE`},
}

// VerifyReport is the outcome of comparing the database against the dump.
type VerifyReport struct {
	RowCounts   []RowCount
	Orphans     []OrphanResult
	SequenceOK  bool
	SequenceMsg string
}

type RowCount struct {
	Table    string
	Model    string
	InDump   int
	InDB     int64
	Mismatch bool
}

type OrphanResult struct {
	Label string
	Count int64
}

// Verify compares table counts against the dump and looks for broken FKs.
// Pass a nil dump to run the integrity checks only.
func Verify(ctx context.Context, db *DB, dump *Dump, logger *slog.Logger) (*VerifyReport, error) {
	report := &VerifyReport{}

	if dump != nil {
		counts := dump.Counts()
		models := make([]string, 0, len(counts))
		for model := range counts {
			models = append(models, model)
		}
		sort.Strings(models)

		for _, model := range models {
			table, ok := modelToTable[model]
			if !ok {
				continue // model has no counterpart in the Go schema yet
			}
			inDB, err := db.CountRows(ctx, table)
			if err != nil {
				return nil, fmt.Errorf("count %s: %w", table, err)
			}
			rc := RowCount{
				Table:    table,
				Model:    model,
				InDump:   counts[model],
				InDB:     inDB,
				Mismatch: int64(counts[model]) != inDB,
			}
			report.RowCounts = append(report.RowCounts, rc)
			if rc.Mismatch {
				logger.Warn("Row count mismatch", "table", table, "dump", rc.InDump, "db", rc.InDB)
			}
		}
	}

	for _, check := range orphanChecks {
		var n int64
		if err := db.pool.QueryRow(ctx, check.query).Scan(&n); err != nil {
			return nil, fmt.Errorf("orphan check %q: %w", check.label, err)
		}
		report.Orphans = append(report.Orphans, OrphanResult{Label: check.label, Count: n})
		if n > 0 {
			logger.Warn("Integrity check found rows", "check", check.label, "count", n)
		}
	}

	// A sequence still sitting at 1 while rows exist means ResetSequences was
	// skipped, and the next INSERT will collide.
	var seqIssues []string
	for _, table := range serialTables {
		var maxID, nextVal int64
		q := fmt.Sprintf(
			`SELECT COALESCE(MAX(id),0), COALESCE(last_value,0)
			 FROM %s, (SELECT last_value FROM pg_sequences
			           WHERE schemaname = 'public' AND sequencename = %s) seq`,
			table, "'"+table+"_id_seq'")
		if err := db.pool.QueryRow(ctx, q).Scan(&maxID, &nextVal); err != nil {
			continue // table may be empty or lack a sequence; not fatal
		}
		if maxID > 0 && nextVal < maxID {
			seqIssues = append(seqIssues, fmt.Sprintf("%s (max id %d, sequence at %d)", table, maxID, nextVal))
		}
	}
	report.SequenceOK = len(seqIssues) == 0
	if !report.SequenceOK {
		report.SequenceMsg = "sequences behind max id: " + strings.Join(seqIssues, ", ")
		logger.Error("Sequences are behind; run the import again or reset them", "detail", report.SequenceMsg)
	}

	return report, nil
}

// HasProblems reports whether anything in the report needs attention.
func (r *VerifyReport) HasProblems() bool {
	if !r.SequenceOK {
		return true
	}
	for _, rc := range r.RowCounts {
		if rc.Mismatch {
			return true
		}
	}
	for _, o := range r.Orphans {
		if o.Count > 0 {
			return true
		}
	}
	return false
}

// String renders the report for the terminal.
func (r *VerifyReport) String() string {
	var sb strings.Builder

	if len(r.RowCounts) > 0 {
		sb.WriteString("Row counts (dump vs database):\n")
		for _, rc := range r.RowCounts {
			marker := "  ok"
			if rc.Mismatch {
				marker = "MISMATCH"
			}
			fmt.Fprintf(&sb, "  %-8s %-26s dump=%-8d db=%-8d\n", marker, rc.Table, rc.InDump, rc.InDB)
		}
	}

	sb.WriteString("\nIntegrity checks (all should be 0):\n")
	for _, o := range r.Orphans {
		marker := "  ok"
		if o.Count > 0 {
			marker = " FAIL"
		}
		fmt.Fprintf(&sb, "  %-8s %-42s %d\n", marker, o.Label, o.Count)
	}

	sb.WriteString("\nSequences: ")
	if r.SequenceOK {
		sb.WriteString("ok\n")
	} else {
		sb.WriteString(r.SequenceMsg + "\n")
	}

	return sb.String()
}

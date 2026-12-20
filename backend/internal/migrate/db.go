package migrate

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// CopyBatchSize is how many rows are buffered per CopyFrom call.
const CopyBatchSize = 5000

// TablesInLoadOrder lists every table an import touches, parents before
// children. Truncate walks it backwards.
var TablesInLoadOrder = []string{
	"languages",
	"problem_groups",
	"problem_types",
	"licenses",
	"organizations",
	"users",
	"organization_members",
	"organization_admins",
	"judges",
	"judge_runtimes",
	"runtime_versions",
	"problems",
	"problem_authors",
	"problem_curators",
	"problem_testers",
	"problem_type_mappings",
	"problem_allowed_languages",
	"problem_banned_users",
	"judge_problems",
	"language_limits",
	"problem_data",
	"problem_test_cases",
	"solutions",
	"solution_authors",
	"contests",
	"contest_authors",
	"contest_problems",
	"contest_participations",
	"submissions",
	"submission_sources",
	"submission_test_cases",
	"contest_submissions",
}

// serialTables have a SERIAL id whose sequence must be re-synced after an
// import that preserves the original primary keys.
var serialTables = []string{
	"languages", "problem_groups", "problem_types", "licenses",
	"organizations", "organization_members", "organization_admins",
	"users", "judges", "runtime_versions",
	"problems", "language_limits", "problem_data", "problem_test_cases",
	"solutions", "contests", "contest_problems", "contest_participations",
	"submissions", "submission_sources", "submission_test_cases",
	"contest_submissions",
}

type DB struct {
	pool   *pgxpool.Pool
	logger *slog.Logger

	// dryRun validates and counts rows without writing. It lets the whole
	// mapping be exercised against a real dump with no database present.
	dryRun bool
	// dryRunCounts records what a real run would have written.
	dryRunCounts map[string]int64
}

// NewDryRun builds a DB that validates rows instead of inserting them.
func NewDryRun(logger *slog.Logger) *DB {
	return &DB{logger: logger, dryRun: true, dryRunCounts: make(map[string]int64)}
}

// DryRunCounts returns the rows a dry run would have written, per table.
func (db *DB) DryRunCounts() map[string]int64 { return db.dryRunCounts }

func Connect(ctx context.Context, dsn string, logger *slog.Logger) (*DB, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse dsn: %w", err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping: %w", err)
	}
	return &DB{pool: pool, logger: logger}, nil
}

func (db *DB) Close() {
	if db.pool != nil {
		db.pool.Close()
	}
}

func (db *DB) Pool() *pgxpool.Pool { return db.pool }

// CopyInto bulk-loads rows into a table. rows may be arbitrarily long; it is
// chunked internally so memory stays flat.
func (db *DB) CopyInto(ctx context.Context, table string, columns []string, rows [][]any) (int64, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	start := time.Now()

	if db.dryRun {
		// Validate shape only: a column-count mismatch is the failure mode
		// that would otherwise surface as an opaque COPY error.
		for i, row := range rows {
			if len(row) != len(columns) {
				return 0, fmt.Errorf("dry run: %s row %d has %d values but %d columns",
					table, i, len(row), len(columns))
			}
		}
		n := int64(len(rows))
		db.dryRunCounts[table] += n
		db.logger.Info("Validated table (dry run)", "table", table, "rows", n)
		return n, nil
	}

	var total int64
	for offset := 0; offset < len(rows); offset += CopyBatchSize {
		end := offset + CopyBatchSize
		if end > len(rows) {
			end = len(rows)
		}
		chunk := rows[offset:end]

		n, err := db.pool.CopyFrom(ctx,
			pgx.Identifier{table}, columns, pgx.CopyFromRows(chunk))
		if err != nil {
			return total, fmt.Errorf("copy into %s (rows %d-%d): %w", table, offset, end, err)
		}
		total += n
	}

	db.logger.Info("Loaded table", "table", table, "rows", total, "took", time.Since(start).Round(time.Millisecond))
	return total, nil
}

// ResetSequences re-points every SERIAL sequence past the highest existing id.
// Imports keep Django's primary keys, so without this the next INSERT collides
// with an imported row — the single easiest thing to forget.
func (db *DB) ResetSequences(ctx context.Context) error {
	if db.dryRun {
		return nil
	}
	for _, table := range serialTables {
		const q = `SELECT setval(
			pg_get_serial_sequence($1, 'id'),
			GREATEST(COALESCE((SELECT MAX(id) FROM %s), 1), 1)
		)`
		if _, err := db.pool.Exec(ctx, fmt.Sprintf(q, table), table); err != nil {
			return fmt.Errorf("reset sequence for %s: %w", table, err)
		}
	}
	db.logger.Info("Reset all serial sequences", "tables", len(serialTables))
	return nil
}

// Truncate empties every table, children first.
func (db *DB) Truncate(ctx context.Context) error {
	for i := len(TablesInLoadOrder) - 1; i >= 0; i-- {
		table := TablesInLoadOrder[i]
		if _, err := db.pool.Exec(ctx, fmt.Sprintf("TRUNCATE TABLE %s CASCADE", table)); err != nil {
			return fmt.Errorf("truncate %s: %w", table, err)
		}
	}
	db.logger.Info("Truncated all tables")
	return db.ResetSequences(ctx)
}

// CountRows returns the row count of a table.
func (db *DB) CountRows(ctx context.Context, table string) (int64, error) {
	var n int64
	err := db.pool.QueryRow(ctx, fmt.Sprintf("SELECT COUNT(*) FROM %s", table)).Scan(&n)
	return n, err
}

// DeepCursor returns the submission id that sits `depth` rows from the newest,
// so keyset pagination can be measured at the same position an OFFSET query
// would reach. Falls back to the lowest id when the table is shorter than that.
func (db *DB) DeepCursor(ctx context.Context, depth int) (int32, error) {
	var id int32
	err := db.pool.QueryRow(ctx,
		`SELECT COALESCE(
			(SELECT id FROM submissions ORDER BY id DESC OFFSET $1 LIMIT 1),
			(SELECT MIN(id) FROM submissions),
			0)`, depth).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("derive keyset cursor: %w", err)
	}
	return id, nil
}

// Analyze refreshes planner statistics. Benchmarking before this runs produces
// meaningless numbers, because the planner is still working off stale
// estimates from an empty table.
func (db *DB) Analyze(ctx context.Context) error {
	if db.dryRun {
		return nil
	}
	start := time.Now()
	if _, err := db.pool.Exec(ctx, "ANALYZE"); err != nil {
		return fmt.Errorf("analyze: %w", err)
	}
	db.logger.Info("Refreshed planner statistics", "took", time.Since(start).Round(time.Millisecond))
	return nil
}

// Command migrate applies the SQL migrations in sql/migrations.
//
// It exists so a fresh checkout needs nothing beyond the Go toolchain — the
// golang-migrate CLI referenced by `make migrate-up` is a separate binary that
// has to be installed out of band, which is one more thing to get wrong when
// bringing the stack up.
//
// The files are embedded, so the built binary carries its own migrations.
package main

import (
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"

	_ "github.com/jackc/pgx/v5/stdlib"

	"vnoj-refresh/pkg/config"
	sqlfiles "vnoj-refresh/sql"
)

type migration struct {
	version int
	name    string
	up      string
	down    string
}

func main() {
	steps := flag.Int("steps", 0, "for `down`: how many migrations to roll back (default 1)")
	flag.Parse()

	cmd := flag.Arg(0)
	if cmd == "" {
		cmd = "up"
	}

	cfg, err := config.LoadConfig()
	if err != nil {
		fatal("load config: %v", err)
	}

	db, err := sql.Open("pgx", cfg.Database.DSN())
	if err != nil {
		fatal("open database: %v", err)
	}
	defer db.Close()

	if err := db.Ping(); err != nil {
		fatal("cannot reach database at %s:%d — is the stack up? (%v)",
			cfg.Database.Host, cfg.Database.Port, err)
	}

	migrations, err := loadMigrations()
	if err != nil {
		fatal("load migrations: %v", err)
	}

	if err := ensureVersionTable(db); err != nil {
		fatal("create version table: %v", err)
	}

	switch cmd {
	case "up":
		err = up(db, migrations)
	case "down":
		n := *steps
		if n == 0 {
			n = 1
		}
		err = down(db, migrations, n)
	case "version":
		err = printVersion(db, migrations)
	default:
		fatal("unknown command %q (want up, down, or version)", cmd)
	}
	if err != nil {
		fatal("%v", err)
	}
}

// schema_migrations mirrors golang-migrate's table so the two tools can be
// swapped without reapplying anything. `dirty` marks a migration that failed
// midway; it blocks further runs until a human looks at it.
func ensureVersionTable(db *sql.DB) error {
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version BIGINT PRIMARY KEY,
			dirty   BOOLEAN NOT NULL DEFAULT FALSE
		)`)
	return err
}

func currentVersion(db *sql.DB) (int, bool, error) {
	var version int
	var dirty bool
	err := db.QueryRow(`SELECT version, dirty FROM schema_migrations
	                    ORDER BY version DESC LIMIT 1`).Scan(&version, &dirty)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return version, dirty, err
}

func up(db *sql.DB, migrations []migration) error {
	current, dirty, err := currentVersion(db)
	if err != nil {
		return fmt.Errorf("read current version: %w", err)
	}
	if dirty {
		return fmt.Errorf("migration %d is marked dirty; fix the database by hand, "+
			"then DELETE FROM schema_migrations WHERE version = %d", current, current)
	}

	applied := 0
	for _, m := range migrations {
		if m.version <= current {
			continue
		}
		fmt.Printf("applying %d_%s\n", m.version, m.name)
		if err := apply(db, m.version, m.up); err != nil {
			return fmt.Errorf("migration %d_%s: %w", m.version, m.name, err)
		}
		applied++
	}

	if applied == 0 {
		fmt.Println("already up to date")
	} else {
		fmt.Printf("applied %d migration(s)\n", applied)
	}
	return nil
}

func down(db *sql.DB, migrations []migration, steps int) error {
	current, dirty, err := currentVersion(db)
	if err != nil {
		return fmt.Errorf("read current version: %w", err)
	}
	if dirty {
		return fmt.Errorf("migration %d is marked dirty; resolve it before rolling back", current)
	}
	if current == 0 {
		fmt.Println("nothing to roll back")
		return nil
	}

	// Walk backwards from the newest applied migration.
	for i := len(migrations) - 1; i >= 0 && steps > 0; i-- {
		m := migrations[i]
		if m.version > current {
			continue
		}
		if m.down == "" {
			return fmt.Errorf("migration %d_%s has no down file", m.version, m.name)
		}
		fmt.Printf("reverting %d_%s\n", m.version, m.name)
		if err := revert(db, m.version, m.down); err != nil {
			return fmt.Errorf("revert %d_%s: %w", m.version, m.name, err)
		}
		steps--
	}
	return nil
}

// apply runs one migration in a transaction, so a failure leaves no partial
// schema behind. None of the current migrations use CREATE INDEX CONCURRENTLY,
// which is the one thing that cannot run inside a transaction — if that
// changes, this needs a per-migration escape hatch.
func apply(db *sql.DB, version int, body string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(body); err != nil {
		// Record the failure outside the rolled-back transaction so the next
		// run refuses to continue instead of skipping a broken migration.
		tx.Rollback()
		_, _ = db.Exec(`INSERT INTO schema_migrations (version, dirty) VALUES ($1, TRUE)
		                ON CONFLICT (version) DO UPDATE SET dirty = TRUE`, version)
		return err
	}
	if _, err := tx.Exec(`INSERT INTO schema_migrations (version, dirty) VALUES ($1, FALSE)
	                      ON CONFLICT (version) DO UPDATE SET dirty = FALSE`, version); err != nil {
		return err
	}
	return tx.Commit()
}

func revert(db *sql.DB, version int, body string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(body); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM schema_migrations WHERE version = $1`, version); err != nil {
		return err
	}
	return tx.Commit()
}

func printVersion(db *sql.DB, migrations []migration) error {
	current, dirty, err := currentVersion(db)
	if err != nil {
		return err
	}
	latest := 0
	if len(migrations) > 0 {
		latest = migrations[len(migrations)-1].version
	}
	state := "clean"
	if dirty {
		state = "DIRTY"
	}
	fmt.Printf("current: %d (%s), latest available: %d\n", current, state, latest)
	return nil
}

// loadMigrations pairs up NNN_name.up.sql / .down.sql files.
func loadMigrations() ([]migration, error) {
	entries, err := fs.ReadDir(sqlfiles.Migrations, "migrations")
	if err != nil {
		return nil, err
	}

	byVersion := map[int]*migration{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		version, name, direction, err := parseName(e.Name())
		if err != nil {
			return nil, err
		}
		body, err := fs.ReadFile(sqlfiles.Migrations, path.Join("migrations", e.Name()))
		if err != nil {
			return nil, err
		}

		m := byVersion[version]
		if m == nil {
			m = &migration{version: version, name: name}
			byVersion[version] = m
		}
		if direction == "up" {
			m.up = string(body)
		} else {
			m.down = string(body)
		}
	}

	out := make([]migration, 0, len(byVersion))
	for _, m := range byVersion {
		if m.up == "" {
			return nil, fmt.Errorf("migration %d_%s has no up file", m.version, m.name)
		}
		out = append(out, *m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].version < out[j].version })
	return out, nil
}

func parseName(filename string) (version int, name, direction string, err error) {
	// e.g. 000004_problems.up.sql
	base := strings.TrimSuffix(filename, ".sql")
	dot := strings.LastIndex(base, ".")
	if dot < 0 {
		return 0, "", "", fmt.Errorf("%s: expected NNN_name.up.sql", filename)
	}
	direction = base[dot+1:]
	if direction != "up" && direction != "down" {
		return 0, "", "", fmt.Errorf("%s: direction must be up or down", filename)
	}

	rest := base[:dot]
	under := strings.Index(rest, "_")
	if under < 0 {
		return 0, "", "", fmt.Errorf("%s: expected NNN_name.up.sql", filename)
	}
	version, err = strconv.Atoi(rest[:under])
	if err != nil {
		return 0, "", "", fmt.Errorf("%s: bad version number: %w", filename, err)
	}
	return version, rest[under+1:], direction, nil
}

func fatal(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "migrate: "+format+"\n", args...)
	os.Exit(1)
}

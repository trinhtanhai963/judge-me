// Command migrate-data moves a Django dumpdata snapshot into the Go
// PostgreSQL schema, seeds benchmark-scale mock data, and measures the queries
// the API depends on.
//
//	migrate-data import   --file vnoj_test_data.json
//	migrate-data seed     --scale small|large
//	migrate-data verify   [--file vnoj_test_data.json]
//	migrate-data bench    [--scale small] [--out .agent/bench]
//	migrate-data truncate --yes
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"time"

	"vnoj-refresh/internal/migrate"
	"vnoj-refresh/pkg/config"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	var err error
	switch os.Args[1] {
	case "import":
		err = runImport(logger, os.Args[2:])
	case "seed":
		err = runSeed(logger, os.Args[2:])
	case "verify":
		err = runVerify(logger, os.Args[2:])
	case "bench":
		err = runBench(logger, os.Args[2:])
	case "truncate":
		err = runTruncate(logger, os.Args[2:])
	case "-h", "--help", "help":
		usage()
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}

	if err != nil {
		logger.Error("Command failed", "error", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `migrate-data — VNOJ data migration and SQL benchmarking

Commands:
  import    --file <dumpdata.json>     Load a Django dumpdata snapshot
  seed      --scale small|large        Generate mock data for benchmarking
  verify    [--file <dumpdata.json>]   Check row counts, foreign keys, sequences
  bench     [--scale small] [--out d]  Run EXPLAIN ANALYZE and write a report
  truncate  --yes                      Empty every table

Connection settings come from the usual DB_* environment variables.
`)
}

// connect opens the pool using the same configuration the API server reads.
func connect(ctx context.Context, logger *slog.Logger) (*migrate.DB, error) {
	cfg, err := config.LoadConfig()
	if err != nil {
		return nil, fmt.Errorf("load config: %w", err)
	}
	return migrate.Connect(ctx, cfg.Database.DSN(), logger)
}

func runImport(logger *slog.Logger, args []string) error {
	fs := flag.NewFlagSet("import", flag.ExitOnError)
	file := fs.String("file", "vnoj_test_data.json", "path to the Django dumpdata JSON")
	truncate := fs.Bool("truncate", false, "empty every table before importing")
	dryRun := fs.Bool("dry-run", false, "validate the mapping without writing or connecting")
	_ = fs.Parse(args)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
	defer cancel()

	logger.Info("Reading dump", "file", *file)
	dump, err := migrate.LoadDump(*file)
	if err != nil {
		return err
	}
	for model, n := range dump.Counts() {
		logger.Info("Dump contains", "model", model, "records", n)
	}

	if *dryRun {
		db := migrate.NewDryRun(logger)
		importer := migrate.NewImporter(db, dump, logger)
		if err := importer.Run(ctx); err != nil {
			return err
		}
		fmt.Println("\nRows a real import would write:")
		for _, table := range migrate.TablesInLoadOrder {
			if n := db.DryRunCounts()[table]; n > 0 {
				fmt.Printf("  %-28s %d\n", table, n)
			}
		}
		reportWarnings(logger, importer.Warnings())
		return nil
	}

	db, err := connect(ctx, logger)
	if err != nil {
		return err
	}
	defer db.Close()

	if *truncate {
		if err := db.Truncate(ctx); err != nil {
			return err
		}
	}

	importer := migrate.NewImporter(db, dump, logger)
	if err := importer.Run(ctx); err != nil {
		return err
	}
	reportWarnings(logger, importer.Warnings())

	report, err := migrate.Verify(ctx, db, dump, logger)
	if err != nil {
		return err
	}
	fmt.Print("\n" + report.String())
	if report.HasProblems() {
		return fmt.Errorf("verification found problems; see the report above")
	}
	logger.Info("Import complete and verified")
	return nil
}

func reportWarnings(logger *slog.Logger, warnings []string) {
	if len(warnings) == 0 {
		return
	}
	logger.Warn("Import finished with warnings", "count", len(warnings))
	fmt.Println("\nWarnings:")
	for _, w := range warnings {
		fmt.Printf("  - %s\n", w)
	}
}

func runSeed(logger *slog.Logger, args []string) error {
	fs := flag.NewFlagSet("seed", flag.ExitOnError)
	scale := fs.String("scale", "small", "small or large")
	seed := fs.Int64("seed", 42, "random seed, for reproducible data")
	truncate := fs.Bool("truncate", true, "empty every table before seeding")
	_ = fs.Parse(args)

	profile, err := migrate.ProfileByName(*scale)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Hour)
	defer cancel()

	db, err := connect(ctx, logger)
	if err != nil {
		return err
	}
	defer db.Close()

	if *truncate {
		if err := db.Truncate(ctx); err != nil {
			return err
		}
	}

	return migrate.NewSeeder(db, profile, logger, *seed).Run(ctx)
}

func runVerify(logger *slog.Logger, args []string) error {
	fs := flag.NewFlagSet("verify", flag.ExitOnError)
	file := fs.String("file", "", "dumpdata JSON to compare row counts against (optional)")
	_ = fs.Parse(args)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()

	db, err := connect(ctx, logger)
	if err != nil {
		return err
	}
	defer db.Close()

	var dump *migrate.Dump
	if *file != "" {
		if dump, err = migrate.LoadDump(*file); err != nil {
			return err
		}
	}

	report, err := migrate.Verify(ctx, db, dump, logger)
	if err != nil {
		return err
	}
	fmt.Print("\n" + report.String())
	if report.HasProblems() {
		return fmt.Errorf("verification found problems")
	}
	return nil
}

func runBench(logger *slog.Logger, args []string) error {
	fs := flag.NewFlagSet("bench", flag.ExitOnError)
	scale := fs.String("scale", "small", "label for the report filename")
	out := fs.String("out", ".agent/bench", "directory to write the markdown report into")
	userID := fs.Int("user", 1, "user id to benchmark per-user queries against")
	problemID := fs.Int("problem", 1, "problem id to benchmark per-problem queries against")
	cursor := fs.Int("cursor", 0, "submission id for the keyset pagination case (0 = derive from the table)")
	_ = fs.Parse(args)

	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Hour)
	defer cancel()

	db, err := connect(ctx, logger)
	if err != nil {
		return err
	}
	defer db.Close()

	// Default the cursor to the same depth the OFFSET case reaches, so the two
	// pagination strategies are measured at a comparable position.
	if *cursor == 0 {
		derived, err := db.DeepCursor(ctx, 100000)
		if err != nil {
			return err
		}
		*cursor = int(derived)
		logger.Info("Derived keyset cursor", "submission_id", *cursor)
	}

	queries := migrate.BenchQueries(int32(*userID), int32(*problemID), int32(*cursor))
	results, err := migrate.NewBenchmarker(db, logger).Run(ctx, queries)
	if err != nil {
		return err
	}

	path, err := migrate.WriteReport(results, *scale, *out)
	if err != nil {
		return err
	}
	logger.Info("Wrote benchmark report", "path", path)

	over := 0
	for _, r := range results {
		if !r.Passed() {
			over++
		}
	}
	if over > 0 {
		return fmt.Errorf("%d of %d queries exceeded their budget; see %s", over, len(results), path)
	}
	logger.Info("All queries within budget", "count", len(results))
	return nil
}

func runTruncate(logger *slog.Logger, args []string) error {
	fs := flag.NewFlagSet("truncate", flag.ExitOnError)
	yes := fs.Bool("yes", false, "required: confirms that every table will be emptied")
	_ = fs.Parse(args)

	if !*yes {
		return fmt.Errorf("refusing to truncate without --yes")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()

	db, err := connect(ctx, logger)
	if err != nil {
		return err
	}
	defer db.Close()

	return db.Truncate(ctx)
}

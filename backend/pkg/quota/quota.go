package quota

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"vnoj-refresh/pkg/storage"
)

// DefaultQuotaBytes mirrors the DB column default (512 MiB).
const DefaultQuotaBytes int64 = 536870912

// ErrQuotaExceeded is returned when an atomic reservation would exceed the org quota.
var ErrQuotaExceeded = errors.New("quota: organization storage quota exceeded")

// ReserveBytes atomically increments storage_used_bytes for orgID iff the new
// total stays within storage_quota_bytes (default 512 MiB).
func ReserveBytes(ctx context.Context, db *sql.DB, orgID int32, delta int64) error {
	if db == nil || orgID <= 0 || delta <= 0 {
		return nil
	}
	res, err := db.ExecContext(ctx, `
		UPDATE organizations
		SET storage_used_bytes = COALESCE(storage_used_bytes, 0) + $2
		WHERE id = $1
		  AND COALESCE(storage_used_bytes, 0) + $2 <= COALESCE(storage_quota_bytes, 536870912)
	`, orgID, delta)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrQuotaExceeded
	}
	return nil
}

// ReleaseBytes atomically decrements storage_used_bytes clamped at 0.
func ReleaseBytes(ctx context.Context, db *sql.DB, orgID int32, delta int64) error {
	if db == nil || orgID <= 0 || delta <= 0 {
		return nil
	}
	_, err := db.ExecContext(ctx, `
		UPDATE organizations
		SET storage_used_bytes = GREATEST(COALESCE(storage_used_bytes, 0) - $2, 0)
		WHERE id = $1
	`, orgID, delta)
	return err
}

// PrefixBytes sums actual file sizes stored under prefix using storage.Storage (no shell du).
func PrefixBytes(store storage.Storage, prefix string) (int64, error) {
	if store == nil {
		return 0, errors.New("quota: storage is nil")
	}
	files, err := store.List(prefix)
	if err != nil {
		return 0, err
	}
	var total int64
	for _, f := range files {
		sz, err := store.Size(f)
		if errors.Is(err, storage.ErrNotFound) {
			continue
		}
		if err != nil {
			return 0, err
		}
		total += sz
	}
	return total, nil
}

// ReconcileOrg recomputes actual disk usage across all problems owned by orgID
// and updates organizations.storage_used_bytes.
func ReconcileOrg(ctx context.Context, db *sql.DB, store storage.Storage, orgID int32) (int64, error) {
	if db == nil {
		return 0, errors.New("quota: db is nil")
	}
	if store == nil {
		return 0, errors.New("quota: storage is nil")
	}
	rows, err := db.QueryContext(ctx, `SELECT code FROM problems WHERE organization_id = $1`, orgID)
	if err != nil {
		return 0, fmt.Errorf("quota: query org problems: %w", err)
	}
	defer rows.Close()

	var total int64
	for rows.Next() {
		var code string
		if err := rows.Scan(&code); err != nil {
			return 0, fmt.Errorf("quota: scan problem code: %w", err)
		}
		n, err := PrefixBytes(store, storage.ProblemPrefix(code))
		if err != nil {
			return 0, fmt.Errorf("quota: sum prefix %s: %w", code, err)
		}
		total += n
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("quota: iterate org problems: %w", err)
	}

	if _, err := db.ExecContext(ctx, `
		UPDATE organizations SET storage_used_bytes = $2 WHERE id = $1
	`, orgID, total); err != nil {
		return 0, fmt.Errorf("quota: update org usage: %w", err)
	}
	return total, nil
}

// ReconcileAllOrgs recomputes actual disk usage for every organization using
// storage.Storage and persists storage_used_bytes in the database.
func ReconcileAllOrgs(ctx context.Context, db *sql.DB, store storage.Storage) (map[int32]int64, error) {
	if db == nil {
		return nil, errors.New("quota: db is nil")
	}
	if store == nil {
		return nil, errors.New("quota: storage is nil")
	}

	totals := make(map[int32]int64)
	orgRows, err := db.QueryContext(ctx, `SELECT id FROM organizations`)
	if err != nil {
		return nil, fmt.Errorf("quota: query organizations: %w", err)
	}
	for orgRows.Next() {
		var id int32
		if err := orgRows.Scan(&id); err != nil {
			orgRows.Close()
			return nil, fmt.Errorf("quota: scan org id: %w", err)
		}
		totals[id] = 0
	}
	if err := orgRows.Err(); err != nil {
		orgRows.Close()
		return nil, fmt.Errorf("quota: iterate organizations: %w", err)
	}
	orgRows.Close()

	probRows, err := db.QueryContext(ctx, `SELECT organization_id, code FROM problems WHERE organization_id IS NOT NULL`)
	if err != nil {
		return nil, fmt.Errorf("quota: query problems: %w", err)
	}
	for probRows.Next() {
		var orgID int32
		var code string
		if err := probRows.Scan(&orgID, &code); err != nil {
			probRows.Close()
			return nil, fmt.Errorf("quota: scan problem: %w", err)
		}
		n, err := PrefixBytes(store, storage.ProblemPrefix(code))
		if err != nil {
			probRows.Close()
			return nil, fmt.Errorf("quota: sum prefix %s: %w", code, err)
		}
		totals[orgID] += n
	}
	if err := probRows.Err(); err != nil {
		probRows.Close()
		return nil, fmt.Errorf("quota: iterate problems: %w", err)
	}
	probRows.Close()

	for orgID, used := range totals {
		if _, err := db.ExecContext(ctx, `
			UPDATE organizations SET storage_used_bytes = $2 WHERE id = $1
		`, orgID, used); err != nil {
			return nil, fmt.Errorf("quota: update org %d usage: %w", orgID, err)
		}
	}
	return totals, nil
}

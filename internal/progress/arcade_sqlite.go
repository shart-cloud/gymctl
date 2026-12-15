package progress

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"time"

	"gymctl/internal/storage"
)

// arcadeRunsVersion is the schema migration that adds the arcade_runs table.
const arcadeRunsVersion = 3

// ArcadeRun is one arcade run stored in a SQLite learner database. Record is
// the run encoded as JSON by the arcade package, which owns its fields.
type ArcadeRun struct {
	ID          string
	CompletedAt string
	Record      []byte
}

// PreviewArcadeRuns reads arcade runs from a SQLite learner database without
// creating it or applying migrations. ok is false when the database does not
// exist yet or predates the arcade_runs table.
func PreviewArcadeRuns(path string) (runs []ArcadeRun, ok bool, err error) {
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	db, err := openReadOnly(path)
	if err != nil {
		return nil, false, err
	}
	defer db.Close()
	ctx := context.Background()
	version, err := storage.SchemaVersion(ctx, db)
	if err != nil {
		return nil, false, err
	}
	if version < arcadeRunsVersion {
		return nil, false, nil
	}
	runs, err = readArcadeRuns(ctx, db)
	if err != nil {
		return nil, false, err
	}
	return runs, true, nil
}

// AddArcadeRuns stores runs in the SQLite learner database at path, creating
// or migrating it as needed. Runs whose ID is already stored are skipped, so
// adding the same runs again is safe. It returns how many runs were new.
func AddArcadeRuns(path string, runs []ArcadeRun) (int, error) {
	store, err := OpenSQLite(path)
	if err != nil {
		return 0, err
	}
	defer store.Close()

	added := 0
	now := time.Now().UTC().Format(time.RFC3339Nano)
	err = storage.WithTx(context.Background(), store.db, func(tx *sql.Tx) error {
		for _, run := range runs {
			id := strings.TrimSpace(run.ID)
			if id == "" {
				return fmt.Errorf("add arcade run: missing run id")
			}
			res, err := tx.Exec(`INSERT OR IGNORE INTO arcade_runs (id, completed_at, record, recorded_at) VALUES (?, ?, ?, ?)`,
				id, strings.TrimSpace(run.CompletedAt), string(run.Record), now)
			if err != nil {
				return fmt.Errorf("add arcade run %s: %w", id, err)
			}
			if n, err := res.RowsAffected(); err == nil {
				added += int(n)
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return added, nil
}

func readArcadeRuns(ctx context.Context, db *sql.DB) ([]ArcadeRun, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, completed_at, record FROM arcade_runs ORDER BY completed_at, rowid`)
	if err != nil {
		return nil, fmt.Errorf("read arcade runs: %w", err)
	}
	defer rows.Close()
	var runs []ArcadeRun
	for rows.Next() {
		var run ArcadeRun
		var record string
		if err := rows.Scan(&run.ID, &run.CompletedAt, &record); err != nil {
			return nil, fmt.Errorf("read arcade runs: %w", err)
		}
		run.Record = []byte(record)
		runs = append(runs, run)
	}
	return runs, rows.Err()
}

package progress

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"gymctl/internal/storage"
)

// Preview reads learner state without creating a database or applying migrations.
func Preview(path string) (*File, error) {
	if !IsSQLitePath(path) {
		return loadYAML(path)
	}
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return &File{Version: CurrentVersion, Exercises: map[string]ExerciseStatus{}}, nil
		}
		return nil, err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	uri := url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(abs), "/"), RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	defer db.Close()
	ctx := context.Background()
	applied, err := storage.AppliedMigrations(ctx, db)
	if err != nil {
		return nil, err
	}
	known := learnerStateMigrations()
	if len(applied) == 0 || len(applied) > len(known) {
		return nil, storage.ErrUnsupportedSchemaVersion
	}
	for i, m := range applied {
		if m.Version != known[i].Version || m.Checksum != known[i].Checksum() {
			return nil, fmt.Errorf("migration %d: %w", m.Version, storage.ErrMigrationChecksumMismatch)
		}
	}
	// v1 already contains all learner rows. v2 only adds the import audit log.
	return (&SQLiteStore{db: db, path: path}).LoadSnapshot(ctx)
}

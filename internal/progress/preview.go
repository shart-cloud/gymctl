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
	db, err := openReadOnly(path)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	// v1 already contains all learner rows. Later versions only add tables
	// (import audit log, arcade runs) that the snapshot does not read.
	return (&SQLiteStore{db: db, path: path}).LoadSnapshot(context.Background())
}

// openReadOnly opens an existing learner database read-only and checks that
// every migration it has applied is one this build knows. It never creates
// the file or applies migrations, so older schemas stay as they are.
func openReadOnly(path string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	uri := url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(abs), "/"), RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	applied, err := storage.AppliedMigrations(context.Background(), db)
	if err != nil {
		db.Close()
		return nil, err
	}
	known := learnerStateMigrations()
	if len(applied) == 0 || len(applied) > len(known) {
		db.Close()
		return nil, storage.ErrUnsupportedSchemaVersion
	}
	for i, m := range applied {
		if m.Version != known[i].Version || m.Checksum != known[i].Checksum() {
			db.Close()
			return nil, fmt.Errorf("migration %d: %w", m.Version, storage.ErrMigrationChecksumMismatch)
		}
	}
	return db, nil
}

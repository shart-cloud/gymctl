package storage

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func sampleMigrations() []Migration {
	return []Migration{
		{
			Version: 1,
			Name:    "create_items",
			Statements: []string{
				`CREATE TABLE items (
					id   TEXT PRIMARY KEY,
					val  INTEGER NOT NULL CHECK (val >= 0)
				)`,
			},
		},
		{
			Version: 2,
			Name:    "create_notes",
			Statements: []string{
				`CREATE TABLE notes (
					id      INTEGER PRIMARY KEY AUTOINCREMENT,
					item_id TEXT NOT NULL REFERENCES items(id),
					body    TEXT NOT NULL
				)`,
			},
		},
	}
}

func TestOpenSQLiteMigrationsAndReopen(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "sub dir", "state.db")

	db, err := OpenSQLite(ctx, dbPath, sampleMigrations())
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}

	ver, err := SchemaVersion(ctx, db)
	if err != nil {
		t.Fatalf("SchemaVersion: %v", err)
	}
	if ver != 2 {
		t.Fatalf("expected schema version 2, got %d", ver)
	}

	applied, err := AppliedMigrations(ctx, db)
	if err != nil {
		t.Fatalf("AppliedMigrations: %v", err)
	}
	if len(applied) != 2 || applied[0].Version != 1 || applied[1].Version != 2 {
		t.Fatalf("unexpected applied migrations: %+v", applied)
	}

	// Verify foreign keys are enforced.
	if _, err := db.ExecContext(ctx, `INSERT INTO notes (item_id, body) VALUES ('missing', 'orphan')`); err == nil {
		t.Fatalf("expected foreign key constraint error for orphan note")
	}

	if _, err := db.ExecContext(ctx, `INSERT INTO items (id, val) VALUES ('k1', 42)`); err != nil {
		t.Fatalf("insert item: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}

	// Reopen should be idempotent and retain committed rows.
	db2, err := OpenSQLite(ctx, dbPath, sampleMigrations())
	if err != nil {
		t.Fatalf("reopen OpenSQLite: %v", err)
	}
	defer db2.Close()

	ver, err = SchemaVersion(ctx, db2)
	if err != nil {
		t.Fatalf("reopen SchemaVersion: %v", err)
	}
	if ver != 2 {
		t.Fatalf("expected schema version 2 after reopen, got %d", ver)
	}
	var gotVal int
	if err := db2.QueryRowContext(ctx, `SELECT val FROM items WHERE id = 'k1'`).Scan(&gotVal); err != nil {
		t.Fatalf("select item after reopen: %v", err)
	}
	if gotVal != 42 {
		t.Fatalf("expected val=42 after reopen, got %d", gotVal)
	}
}

func TestIncrementalUpgradeAndFailedMigrationRollback(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "upgrade.db")
	migs := sampleMigrations()

	// 1. Initialize at v1 only and write data.
	db1, err := OpenSQLite(ctx, dbPath, migs[:1])
	if err != nil {
		t.Fatalf("OpenSQLite v1: %v", err)
	}
	if _, err := db1.ExecContext(ctx, `INSERT INTO items (id, val) VALUES ('v1-row', 7)`); err != nil {
		t.Fatalf("insert v1 row: %v", err)
	}
	if err := db1.Close(); err != nil {
		t.Fatalf("close v1 db: %v", err)
	}

	// 2. Upgrade to v2; v1 row must survive and v2 table must exist.
	db2, err := OpenSQLite(ctx, dbPath, migs)
	if err != nil {
		t.Fatalf("OpenSQLite v2 upgrade: %v", err)
	}
	if _, err := db2.ExecContext(ctx, `INSERT INTO notes (item_id, body) VALUES ('v1-row', 'upgraded')`); err != nil {
		t.Fatalf("insert v2 note: %v", err)
	}
	if err := db2.Close(); err != nil {
		t.Fatalf("close v2 db: %v", err)
	}

	// 3. Attempt a broken v3 migration that creates a table then fails on statement 2.
	brokenV3 := append(append([]Migration{}, migs...), Migration{
		Version: 3,
		Name:    "broken_v3",
		Statements: []string{
			`CREATE TABLE should_not_exist (id TEXT PRIMARY KEY)`,
			`INSERT INTO items (id, val) VALUES ('bad', -1)`, // violates CHECK (val >= 0)
		},
	})
	if dbBad, err := OpenSQLite(ctx, dbPath, brokenV3); err == nil {
		_ = dbBad.Close()
		t.Fatalf("expected broken v3 migration to fail")
	}

	// 4. Reopen with valid v1+v2 migrations: DB must still be at v2, no partial table, prior data intact.
	db3, err := OpenSQLite(ctx, dbPath, migs)
	if err != nil {
		t.Fatalf("reopen after failed v3: %v", err)
	}
	defer db3.Close()

	ver, err := SchemaVersion(ctx, db3)
	if err != nil {
		t.Fatalf("SchemaVersion after rollback: %v", err)
	}
	if ver != 2 {
		t.Fatalf("expected version 2 after v3 rollback, got %d", ver)
	}

	var tableCount int
	if err := db3.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='should_not_exist'`).Scan(&tableCount); err != nil {
		t.Fatalf("check rolled-back table: %v", err)
	}
	if tableCount != 0 {
		t.Fatalf("expected partial v3 table to be rolled back, found %d", tableCount)
	}

	var noteBody string
	if err := db3.QueryRowContext(ctx, `SELECT body FROM notes WHERE item_id = 'v1-row'`).Scan(&noteBody); err != nil {
		t.Fatalf("read existing note: %v", err)
	}
	if noteBody != "upgraded" {
		t.Fatalf("expected existing note 'upgraded', got %q", noteBody)
	}
}

func TestMigrationVersionAndChecksumGuards(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "guards.db")
	migs := sampleMigrations()

	db, err := OpenSQLite(ctx, dbPath, migs)
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO schema_migrations (version, name, checksum, applied_at) VALUES (99, 'future', 'abc', '2026-12-14T00:00:00Z')`,
	); err != nil {
		t.Fatalf("insert future version: %v", err)
	}
	_ = db.Close()

	// Future version must be rejected.
	if dbFuture, err := OpenSQLite(ctx, dbPath, migs); !errors.Is(err, ErrUnsupportedSchemaVersion) {
		if dbFuture != nil {
			_ = dbFuture.Close()
		}
		t.Fatalf("expected ErrUnsupportedSchemaVersion, got %v", err)
	}

	// Remove future row, tamper checksum of v1.
	raw, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("raw open: %v", err)
	}
	if _, err := raw.ExecContext(ctx, `DELETE FROM schema_migrations WHERE version = 99`); err != nil {
		t.Fatalf("delete future row: %v", err)
	}
	if _, err := raw.ExecContext(ctx, `UPDATE schema_migrations SET checksum = 'tampered' WHERE version = 1`); err != nil {
		t.Fatalf("tamper checksum: %v", err)
	}
	_ = raw.Close()

	if dbTampered, err := OpenSQLite(ctx, dbPath, migs); !errors.Is(err, ErrMigrationChecksumMismatch) {
		if dbTampered != nil {
			_ = dbTampered.Close()
		}
		t.Fatalf("expected ErrMigrationChecksumMismatch, got %v", err)
	}
}

func TestWithTxRollbackPreservesStateAcrossReopen(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "tx.db")

	db, err := OpenSQLite(ctx, dbPath, sampleMigrations())
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}

	if err := WithTx(ctx, db, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO items (id, val) VALUES ('committed', 10)`)
		return err
	}); err != nil {
		t.Fatalf("commit tx: %v", err)
	}

	sentinel := errors.New("abort mid-tx")
	err = WithTx(ctx, db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE items SET val = 999 WHERE id = 'committed'`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO items (id, val) VALUES ('rolled-back', 20)`); err != nil {
			return err
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("expected sentinel error, got %v", err)
	}
	_ = db.Close()

	db2, err := OpenSQLite(ctx, dbPath, sampleMigrations())
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer db2.Close()

	var count int
	if err := db2.QueryRowContext(ctx, `SELECT COUNT(*) FROM items`).Scan(&count); err != nil {
		t.Fatalf("count items: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 committed item, got %d", count)
	}
	var val int
	if err := db2.QueryRowContext(ctx, `SELECT val FROM items WHERE id = 'committed'`).Scan(&val); err != nil {
		t.Fatalf("select committed item: %v", err)
	}
	if val != 10 {
		t.Fatalf("expected val=10 after rollback, got %d", val)
	}
}

func TestOpenSQLiteRejectsCorruptFileAndInvalidMigrations(t *testing.T) {
	ctx := context.Background()
	corruptPath := filepath.Join(t.TempDir(), "corrupt.db")
	if err := os.WriteFile(corruptPath, []byte("not a valid sqlite database file"), 0o644); err != nil {
		t.Fatalf("write corrupt file: %v", err)
	}
	if db, err := OpenSQLite(ctx, corruptPath, sampleMigrations()); err == nil {
		_ = db.Close()
		t.Fatalf("expected error opening corrupt sqlite file")
	}

	cases := []struct {
		name string
		migs []Migration
	}{
		{
			name: "non-positive version",
			migs: []Migration{{Version: 0, Name: "bad", Statements: []string{"SELECT 1"}}},
		},
		{
			name: "duplicate version",
			migs: []Migration{
				{Version: 1, Name: "a", Statements: []string{"SELECT 1"}},
				{Version: 1, Name: "b", Statements: []string{"SELECT 1"}},
			},
		},
		{
			name: "empty name",
			migs: []Migration{{Version: 1, Name: "   ", Statements: []string{"SELECT 1"}}},
		},
		{
			name: "no statements",
			migs: []Migration{{Version: 1, Name: "empty"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "invalid.db")
			if db, err := OpenSQLite(ctx, path, tc.migs); !errors.Is(err, ErrInvalidMigration) {
				if db != nil {
					_ = db.Close()
				}
				t.Fatalf("expected ErrInvalidMigration, got %v", err)
			}
		})
	}
}

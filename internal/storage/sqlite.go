package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const defaultBusyTimeoutMS = 5000

var (
	// ErrUnsupportedSchemaVersion indicates the database was migrated by a newer
	// binary than the current build supports.
	ErrUnsupportedSchemaVersion = errors.New("unsupported sqlite schema version")

	// ErrMigrationChecksumMismatch indicates an already-applied migration's
	// recorded checksum does not match the binary's migration definition.
	ErrMigrationChecksumMismatch = errors.New("sqlite migration checksum mismatch")

	// ErrInvalidMigration indicates a malformed migration list passed to Migrate.
	ErrInvalidMigration = errors.New("invalid sqlite migration definition")
)

// Migration defines one forward-only, transactional SQLite schema migration.
type Migration struct {
	Version    int
	Name       string
	Statements []string
}

// AppliedMigration records one migration stored in schema_migrations.
type AppliedMigration struct {
	Version   int
	Name      string
	Checksum  string
	AppliedAt string
}

// Checksum returns a stable SHA-256 hex digest of a migration's SQL statements.
func (m Migration) Checksum() string {
	h := sha256.New()
	for i, stmt := range m.Statements {
		if i > 0 {
			h.Write([]byte("\n--\n"))
		}
		h.Write([]byte(strings.TrimSpace(stmt)))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// OpenSQLite opens (or creates) a SQLite database at path, configures durable
// pragmas, validates database readability, and applies pending migrations
// transactionally.
func OpenSQLite(ctx context.Context, path string, migrations []Migration) (*sql.DB, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, fmt.Errorf("open sqlite: empty database path")
	}

	inMemory := isInMemoryPath(path)
	if !inMemory {
		dir := filepath.Dir(path)
		if dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("create sqlite dir %s: %w", dir, err)
			}
		}
	}

	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", path, err)
	}

	// Pin to a single connection so connection-scoped PRAGMAs stay active for
	// the full lifetime of the handle and intra-process writers never collide.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)

	if err := configureSQLite(ctx, db, inMemory); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("configure sqlite %s: %w", path, err)
	}

	if err := Migrate(ctx, db, migrations); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate sqlite %s: %w", path, err)
	}

	return db, nil
}

func isInMemoryPath(path string) bool {
	return path == ":memory:" || strings.Contains(path, "mode=memory")
}

func configureSQLite(ctx context.Context, db *sql.DB, inMemory bool) error {
	if err := db.PingContext(ctx); err != nil {
		return err
	}

	// Verify the file is actually a readable SQLite database before applying
	// DDL or mutating pragmas.
	var schemaVer int
	if err := db.QueryRowContext(ctx, "PRAGMA schema_version").Scan(&schemaVer); err != nil {
		return fmt.Errorf("verify sqlite header: %w", err)
	}

	pragmas := []string{
		fmt.Sprintf("PRAGMA busy_timeout = %d", defaultBusyTimeoutMS),
		"PRAGMA foreign_keys = ON",
		"PRAGMA synchronous = FULL",
	}
	if !inMemory {
		pragmas = append(pragmas, "PRAGMA journal_mode = WAL")
	}

	for _, pragma := range pragmas {
		if _, err := db.ExecContext(ctx, pragma); err != nil {
			return fmt.Errorf("apply %q: %w", pragma, err)
		}
	}
	return nil
}

// Migrate validates and applies any unapplied migrations in ascending version
// order. Each migration executes inside its own SQLite transaction so failures
// roll back cleanly without partial schema state.
func Migrate(ctx context.Context, db *sql.DB, migrations []Migration) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if db == nil {
		return fmt.Errorf("migrate sqlite: nil db")
	}

	if err := validateMigrations(migrations); err != nil {
		return err
	}

	if _, err := db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version    INTEGER PRIMARY KEY,
			name       TEXT NOT NULL,
			checksum   TEXT NOT NULL,
			applied_at TEXT NOT NULL
		)
	`); err != nil {
		return fmt.Errorf("ensure schema_migrations table: %w", err)
	}

	applied, err := AppliedMigrations(ctx, db)
	if err != nil {
		return err
	}

	maxKnown := 0
	byVersion := make(map[int]Migration, len(migrations))
	for _, m := range migrations {
		byVersion[m.Version] = m
		if m.Version > maxKnown {
			maxKnown = m.Version
		}
	}

	appliedByVersion := make(map[int]AppliedMigration, len(applied))
	maxApplied := 0
	for _, a := range applied {
		appliedByVersion[a.Version] = a
		if a.Version > maxApplied {
			maxApplied = a.Version
		}
	}

	if maxApplied > maxKnown {
		return fmt.Errorf("%w: database is at version %d, binary supports up to version %d",
			ErrUnsupportedSchemaVersion, maxApplied, maxKnown)
	}

	for _, a := range applied {
		expected, ok := byVersion[a.Version]
		if !ok {
			return fmt.Errorf("%w: applied migration version %d (%q) is not known to this binary",
				ErrInvalidMigration, a.Version, a.Name)
		}
		if expectedChecksum := expected.Checksum(); a.Checksum != expectedChecksum {
			return fmt.Errorf("%w: version %d (%s) recorded=%s expected=%s",
				ErrMigrationChecksumMismatch, a.Version, a.Name, a.Checksum, expectedChecksum)
		}
	}

	for _, m := range migrations {
		if _, exists := appliedByVersion[m.Version]; exists {
			continue
		}
		if err := applyMigration(ctx, db, m); err != nil {
			return err
		}
	}

	return nil
}

func validateMigrations(migrations []Migration) error {
	prevVersion := 0
	for _, m := range migrations {
		if m.Version <= 0 {
			return fmt.Errorf("%w: version must be > 0 (got %d)", ErrInvalidMigration, m.Version)
		}
		if m.Version <= prevVersion {
			return fmt.Errorf("%w: versions must be strictly ascending (%d after %d)",
				ErrInvalidMigration, m.Version, prevVersion)
		}
		if strings.TrimSpace(m.Name) == "" {
			return fmt.Errorf("%w: migration %d has empty name", ErrInvalidMigration, m.Version)
		}
		if len(m.Statements) == 0 {
			return fmt.Errorf("%w: migration %d (%s) has no SQL statements",
				ErrInvalidMigration, m.Version, m.Name)
		}
		for i, stmt := range m.Statements {
			if strings.TrimSpace(stmt) == "" {
				return fmt.Errorf("%w: migration %d (%s) statement %d is empty",
					ErrInvalidMigration, m.Version, m.Name, i)
			}
		}
		prevVersion = m.Version
	}
	return nil
}

func applyMigration(ctx context.Context, db *sql.DB, m Migration) error {
	return WithTx(ctx, db, func(tx *sql.Tx) error {
		for i, stmt := range m.Statements {
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				return fmt.Errorf("apply migration %d (%s) statement %d: %w", m.Version, m.Name, i+1, err)
			}
		}
		appliedAt := time.Now().UTC().Format(time.RFC3339)
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO schema_migrations (version, name, checksum, applied_at) VALUES (?, ?, ?, ?)`,
			m.Version, m.Name, m.Checksum(), appliedAt,
		); err != nil {
			return fmt.Errorf("record migration %d (%s): %w", m.Version, m.Name, err)
		}
		return nil
	})
}

// AppliedMigrations lists all applied migrations in ascending version order.
func AppliedMigrations(ctx context.Context, db *sql.DB) ([]AppliedMigration, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	rows, err := db.QueryContext(ctx, `
		SELECT version, name, checksum, applied_at
		FROM schema_migrations
		ORDER BY version ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("query schema_migrations: %w", err)
	}
	defer rows.Close()

	var result []AppliedMigration
	for rows.Next() {
		var rec AppliedMigration
		if err := rows.Scan(&rec.Version, &rec.Name, &rec.Checksum, &rec.AppliedAt); err != nil {
			return nil, fmt.Errorf("scan schema_migrations: %w", err)
		}
		result = append(result, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate schema_migrations: %w", err)
	}
	return result, nil
}

// SchemaVersion returns the highest applied migration version, or 0 if none
// have been applied.
func SchemaVersion(ctx context.Context, db *sql.DB) (int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var version int
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&version); err != nil {
		return 0, fmt.Errorf("read schema version: %w", err)
	}
	return version, nil
}

// WithTx executes fn inside a SQLite transaction, rolling back on error or
// panic and committing only when fn returns nil.
func WithTx(ctx context.Context, db *sql.DB, fn func(tx *sql.Tx) error) (err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin sqlite transaction: %w", err)
	}
	defer func() {
		if r := recover(); r != nil {
			_ = tx.Rollback()
			panic(r)
		}
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	if err = fn(tx); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("commit sqlite transaction: %w", err)
	}
	return nil
}

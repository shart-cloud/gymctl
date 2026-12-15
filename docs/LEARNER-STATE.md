# Learner State Storage (`gymctl`)

`gymctl` tracks per-learner progress, FSRS-inspired skill memory (stability, median cold solve time, next review, readiness), and append-only attempt history.

**Exercise definitions stay YAML.** Tasks, packs, exams, and checks remain plain YAML files under version control. Only learner state supports an opt-in SQLite backend.

## Choosing YAML or SQLite

YAML at `~/.gym/progress.yaml` is the default. To switch to SQLite, run:

```bash
gymctl setup --sqlite
```

This copies your YAML history and arcade runs into `~/.gym/progress.db`, keeps
the YAML files unchanged as backups, and sets `learnerState` in `~/.gym/config.yaml`. Every
command then uses the database without extra flags. Running it again is safe:
attempts already imported are skipped. Setup refuses to switch while an
unfinished practice session still records to YAML; finish it or run
`gymctl practice --end` first.

gymctl picks the learner history file in this order:

1. `--progress-file <path>` on the command
2. `learnerState: <path>` in `~/.gym/config.yaml` (`~/` is expanded)
3. `~/.gym/progress.yaml`

A path ending in `.db` uses SQLite; anything else uses YAML. To go back to
YAML, export a snapshot and remove `learnerState` from `config.yaml`:

```bash
gymctl progress export ~/.gym/snapshot.yaml
gymctl progress import ~/.gym/other.yaml   # merge another YAML file into the database
```

`progress.Load(path)` and `progress.Save(path, file)` automatically dispatch to SQLite whenever `progress.IsSQLitePath(path)` is true (case-insensitive `.db` extension):

- **Missing `.db` on `Load`:** returns an empty v2 `*progress.File` without creating a database file on disk, matching YAML `Load` semantics.
- **Corrupt `.db` on `Load`:** returns an error instead of silently masking corruption.
- **First `Save` on `.db`:** creates parent directories (`0o755`), initializes the SQLite database, runs versioned schema migrations, and commits the learner snapshot atomically.

## Pure-Go Cross-Platform Driver

The SQLite backend uses `modernc.org/sqlite` (pure Go, zero CGo) so `CGO_ENABLED=0` builds work across Linux, macOS, and Windows (`amd64` and `arm64`).

Every opened database connection applies durable settings:

- `PRAGMA busy_timeout = 5000`
- `PRAGMA foreign_keys = ON`
- `PRAGMA synchronous = FULL`
- `PRAGMA journal_mode = WAL` (for on-disk databases)
- Single pinned connection (`SetMaxOpenConns(1)`) to keep connection-scoped PRAGMAs active and avoid intra-process lock contention.

## Versioned Transactional Schema

Schema lifecycle is managed by `internal/storage` (`storage.OpenSQLite`, `storage.Migrate`, `storage.WithTx`) and learner migrations live in `internal/progress/sqlite_migrations.go`.

### Migration Guarantees

- **Transactional forward-only DDL:** each migration executes inside its own SQLite transaction. If any statement fails, the entire migration rolls back and leaves the previous schema version and existing data untouched.
- **Checksum verification:** `schema_migrations` stores `(version, name, checksum, applied_at)` where `checksum` is a SHA-256 digest of the migration SQL. Reopening a database with a tampered migration checksum fails with `storage.ErrMigrationChecksumMismatch`.
- **Future-version guard:** opening a database migrated by a newer `gymctl` binary fails with `storage.ErrUnsupportedSchemaVersion` rather than misreading or corrupting newer state.

### Current Tables (Schema Version 3)

1. **`schema_migrations`** (managed by `internal/storage`)
   - Tracks applied schema versions, names, SHA-256 checksums, and UTC timestamps.
2. **`learner_meta`** (Migration 1 — `initial_learner_state`)
   - Key-value metadata (`progress_version`, `created_at`, `updated_at`).
3. **`exercise_progress`** (Migration 1 — `initial_learner_state`)
   - One row per exercise keyed by `exercise`, storing all v1 progress fields (`status`, `started_at`, `completed_at`, `time_spent`, `hints_used`, `resets`, `score`) and all v2 skill-memory fields (`attempts`, `cold_passes`, `median_cold_seconds`, `last_attempt_at`, `stability_days`, `next_review_at`, `readiness`), enforced with non-negative `CHECK` constraints and indexed on `readiness` and `next_review_at`.
4. **`attempt_history`** (Migration 1 — `initial_learner_state`)
   - Append-ordered attempt log (`seq INTEGER PRIMARY KEY AUTOINCREMENT`, `id TEXT NOT NULL UNIQUE`), storing every `AttemptRecord` field plus provenance (`source`, `recorded_at`), indexed on `(exercise, seq)`, `completed_at`, and non-empty `exam_session_id`.
5. **`import_audit_log`** (Migration 2 — `import_audit_log`)
   - Durable audit trail of YAML imports (`source_path`, `source_sha256`, exercise added/updated/skipped counts, attempt added/skipped counts, `imported_at`).
6. **`arcade_runs`** (Migration 3 — `arcade_runs`)
   - One row per arcade run keyed by run `id`, with `completed_at` (indexed), the run as JSON in `record`, and `recorded_at`. Learner snapshots never read this table, so arcade runs cannot become passes or readiness. Read-only views use `progress.PreviewArcadeRuns`, which never migrates; recording a run migrates and copies `arcade.yaml` runs that are missing (`INSERT OR IGNORE` by id).

## Idempotent Non-Destructive YAML Import & Export

Existing YAML progress files (both legacy `version: 1` and current `version: 2`) can be imported into SQLite and exported back to YAML without losing data.

### Import Semantics (`ImportYAMLToSQLite` / `(*SQLiteStore).ImportYAML`)

- **Source file untouched:** the YAML file is read-only and never modified or removed.
- **Target database preserved:** pre-existing SQLite-only exercises and attempts are never deleted.
- **Deterministic, idempotent exercise merge:**
  - Lifecycle `status` never regresses (`"" < not_started < stopped < started < in_progress < completed`).
  - `startedAt` keeps the earliest valid RFC3339 timestamp; `completedAt` keeps the latest.
  - `score` and `resets` keep the maximum value; completed cold-solve `hintsUsed` is not inflated by older incomplete snapshots.
  - v2 skill-memory fields (`attempts`, `coldPasses`, `medianColdSeconds`, `lastAttemptAt`, `stabilityDays`, `nextReviewAt`, `readiness`) advance monotonically as a coherent tuple while preserving any populated secondary fields.
- **Idempotent attempt import:** duplicate IDs retain the existing row. Other constraint violations roll back the import. Legacy attempts without an `id` receive a deterministic `yaml-<hash>` identifier derived from their content and occurrence index.
- **Transactional:** any parse error or constraint failure aborts and rolls back the entire import transaction.

### Export Semantics (`ExportSQLiteToYAML` / `(*SQLiteStore).ExportYAML`)

- Reads a consistent transactional snapshot from SQLite without mutating the database.
- Writes YAML atomically using a temporary file (`0o644`) + `os.Rename`, matching standard `progress.Save` format.
- Preserves full roundtrip parity (`YAML -> SQLite -> YAML -> Load`).

## Package API Summary

- `internal/storage`:
  - `OpenSQLite(ctx, path, migrations)`
  - `Migrate(ctx, db, migrations)`
  - `SchemaVersion(ctx, db)` / `AppliedMigrations(ctx, db)`
  - `WithTx(ctx, db, fn)`
- `internal/progress`:
  - `IsSQLitePath(path)`
  - `Load(path)` / `Save(path, file)` (auto-dispatches `*.db` to SQLite, otherwise YAML)
  - `OpenSQLite(path)` / `OpenSQLiteContext(ctx, path)`
  - `(*SQLiteStore).LoadSnapshot(ctx)` / `SaveSnapshot(ctx, file)`
  - `(*SQLiteStore).GetExercise(ctx, exercise)` / `UpsertExercise(ctx, exercise, status)`
  - `(*SQLiteStore).AppendAttempt(ctx, rec, targetSeconds)` / `ListAttempts(ctx, exercise)`
  - `(*SQLiteStore).ImportYAML(ctx, yamlPath)` / `ImportFile(ctx, file, source)` / `ImportAuditLog(ctx)`
  - `(*SQLiteStore).ExportYAML(ctx, yamlPath)`
  - `ImportYAMLToSQLite(dbPath, yamlPath)` / `ExportSQLiteToYAML(dbPath, yamlPath)`

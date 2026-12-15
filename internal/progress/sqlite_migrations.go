package progress

import "gymctl/internal/storage"

// CurrentSchemaVersion is the latest SQLite learner state schema version.
const CurrentSchemaVersion = 3

func learnerStateMigrations() []storage.Migration {
	return []storage.Migration{
		{
			Version: 1,
			Name:    "initial_learner_state",
			Statements: []string{
				`CREATE TABLE learner_meta (
					key        TEXT PRIMARY KEY,
					value      TEXT NOT NULL,
					updated_at TEXT NOT NULL
				)`,
				`CREATE TABLE exercise_progress (
					exercise            TEXT PRIMARY KEY,
					status              TEXT NOT NULL DEFAULT '',
					started_at          TEXT NOT NULL DEFAULT '',
					completed_at        TEXT NOT NULL DEFAULT '',
					time_spent          TEXT NOT NULL DEFAULT '',
					hints_used          INTEGER NOT NULL DEFAULT 0 CHECK (hints_used >= 0),
					resets              INTEGER NOT NULL DEFAULT 0 CHECK (resets >= 0),
					score               INTEGER NOT NULL DEFAULT 0,
					attempts            INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
					cold_passes         INTEGER NOT NULL DEFAULT 0 CHECK (cold_passes >= 0),
					median_cold_seconds INTEGER NOT NULL DEFAULT 0 CHECK (median_cold_seconds >= 0),
					last_attempt_at     TEXT NOT NULL DEFAULT '',
					stability_days      REAL NOT NULL DEFAULT 0 CHECK (stability_days >= 0),
					next_review_at      TEXT NOT NULL DEFAULT '',
					readiness           TEXT NOT NULL DEFAULT '',
					updated_at          TEXT NOT NULL
				)`,
				`CREATE INDEX idx_exercise_progress_readiness ON exercise_progress (readiness)`,
				`CREATE INDEX idx_exercise_progress_next_review ON exercise_progress (next_review_at)`,
				`CREATE TABLE attempt_history (
					seq              INTEGER PRIMARY KEY AUTOINCREMENT,
					id               TEXT NOT NULL UNIQUE,
					exercise         TEXT NOT NULL,
					seed             INTEGER NOT NULL DEFAULT 0,
					exam_session_id  TEXT NOT NULL DEFAULT '',
					started_at       TEXT NOT NULL DEFAULT '',
					completed_at     TEXT NOT NULL DEFAULT '',
					duration_seconds INTEGER NOT NULL DEFAULT 0 CHECK (duration_seconds >= 0),
					hints_used       INTEGER NOT NULL DEFAULT 0 CHECK (hints_used >= 0),
					coach_tier_used  INTEGER NOT NULL DEFAULT 0 CHECK (coach_tier_used >= 0),
					passed           INTEGER NOT NULL DEFAULT 0 CHECK (passed IN (0, 1)),
					checks_passed    INTEGER NOT NULL DEFAULT 0 CHECK (checks_passed >= 0),
					checks_total     INTEGER NOT NULL DEFAULT 0 CHECK (checks_total >= 0),
					cold_solve       INTEGER NOT NULL DEFAULT 0 CHECK (cold_solve IN (0, 1)),
					source           TEXT NOT NULL DEFAULT 'runtime',
					recorded_at      TEXT NOT NULL
				)`,
				`CREATE INDEX idx_attempt_history_exercise_seq ON attempt_history (exercise, seq)`,
				`CREATE INDEX idx_attempt_history_completed_at ON attempt_history (completed_at)`,
				`CREATE INDEX idx_attempt_history_exam_session ON attempt_history (exam_session_id) WHERE exam_session_id != ''`,
			},
		},
		{
			Version: 2,
			Name:    "import_audit_log",
			Statements: []string{
				`CREATE TABLE import_audit_log (
					id                INTEGER PRIMARY KEY AUTOINCREMENT,
					source_path       TEXT NOT NULL,
					source_sha256     TEXT NOT NULL,
					exercises_added   INTEGER NOT NULL DEFAULT 0 CHECK (exercises_added >= 0),
					exercises_updated INTEGER NOT NULL DEFAULT 0 CHECK (exercises_updated >= 0),
					exercises_skipped INTEGER NOT NULL DEFAULT 0 CHECK (exercises_skipped >= 0),
					attempts_added    INTEGER NOT NULL DEFAULT 0 CHECK (attempts_added >= 0),
					attempts_skipped  INTEGER NOT NULL DEFAULT 0 CHECK (attempts_skipped >= 0),
					imported_at       TEXT NOT NULL
				)`,
				`CREATE INDEX idx_import_audit_log_sha256 ON import_audit_log (source_sha256)`,
			},
		},
		{
			// Arcade runs live beside learner history but in their own table:
			// LoadSnapshot never reads it, so runs cannot become passes or
			// readiness. The record column holds the run as JSON so new run
			// fields need no migration.
			Version: 3,
			Name:    "arcade_runs",
			Statements: []string{
				`CREATE TABLE arcade_runs (
					id           TEXT PRIMARY KEY,
					completed_at TEXT NOT NULL DEFAULT '',
					record       TEXT NOT NULL,
					recorded_at  TEXT NOT NULL
				)`,
				`CREATE INDEX idx_arcade_runs_completed_at ON arcade_runs (completed_at)`,
			},
		},
	}
}

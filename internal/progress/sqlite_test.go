package progress

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"gymctl/internal/storage"
)

func TestIsSQLitePath(t *testing.T) {
	cases := []struct {
		name string
		path string
		want bool
	}{
		{name: "lowercase db", path: "/tmp/learner.db", want: true},
		{name: "uppercase db", path: "/tmp/LEARNER.DB", want: true},
		{name: "mixed case with whitespace", path: "  state.Db  ", want: true},
		{name: "default yaml", path: "/home/u/.gym/progress.yaml", want: false},
		{name: "short yml", path: "progress.yml", want: false},
		{name: "no extension", path: "/tmp/progress", want: false},
		{name: "empty", path: "", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsSQLitePath(tc.path); got != tc.want {
				t.Fatalf("IsSQLitePath(%q) = %v, want %v", tc.path, got, tc.want)
			}
		})
	}
}

func TestDefaultYAMLBehaviorPreserved(t *testing.T) {
	yamlPath := filepath.Join(t.TempDir(), "progress.yaml")

	empty, err := Load(yamlPath)
	if err != nil {
		t.Fatalf("Load missing yaml: %v", err)
	}
	if empty.Version != CurrentVersion || len(empty.Exercises) != 0 || len(empty.AttemptLog) != 0 {
		t.Fatalf("unexpected empty yaml load: %+v", empty)
	}
	if _, err := os.Stat(yamlPath); !os.IsNotExist(err) {
		t.Fatalf("expected missing yaml file not to be created on Load, stat err=%v", err)
	}

	want := sampleRichProgressFile()
	if err := Save(yamlPath, want); err != nil {
		t.Fatalf("Save yaml: %v", err)
	}

	raw, err := os.ReadFile(yamlPath)
	if err != nil {
		t.Fatalf("read yaml bytes: %v", err)
	}
	if bytes.HasPrefix(raw, []byte("SQLite format 3")) {
		t.Fatalf("expected YAML output for .yaml path, got SQLite header")
	}
	if !strings.Contains(string(raw), "version: 2") {
		t.Fatalf("expected YAML version field, got:\n%s", string(raw))
	}

	got, err := Load(yamlPath)
	if err != nil {
		t.Fatalf("Load saved yaml: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("yaml roundtrip mismatch:\ngot:  %+v\nwant: %+v", got, want)
	}
}

func TestLoadMissingAndCorruptSQLite(t *testing.T) {
	dir := t.TempDir()
	missingDB := filepath.Join(dir, "missing.db")

	got, err := Load(missingDB)
	if err != nil {
		t.Fatalf("Load missing db: %v", err)
	}
	if got.Version != CurrentVersion || len(got.Exercises) != 0 || len(got.AttemptLog) != 0 {
		t.Fatalf("unexpected empty db load: %+v", got)
	}
	if _, err := os.Stat(missingDB); !os.IsNotExist(err) {
		t.Fatalf("Load on missing .db must not create file on disk, stat err=%v", err)
	}

	corruptDB := filepath.Join(dir, "corrupt.db")
	if err := os.WriteFile(corruptDB, []byte("corrupted non-sqlite bytes"), 0o644); err != nil {
		t.Fatalf("write corrupt db: %v", err)
	}
	if _, err := Load(corruptDB); err == nil {
		t.Fatalf("expected error loading corrupt .db file")
	}

	if err := Save(missingDB, nil); err == nil {
		t.Fatalf("expected error saving nil progress file")
	}
}

func TestSQLiteSaveLoadRoundtripAndReopen(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "learner.db")
	want := sampleRichProgressFile()

	if err := Save(dbPath, want); err != nil {
		t.Fatalf("Save sqlite: %v", err)
	}

	raw, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatalf("read sqlite file: %v", err)
	}
	if !bytes.HasPrefix(raw, []byte("SQLite format 3")) {
		t.Fatalf("expected SQLite header for .db path")
	}

	got, err := Load(dbPath)
	if err != nil {
		t.Fatalf("Load sqlite: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sqlite Save/Load roundtrip mismatch:\ngot:  %+v\nwant: %+v", got, want)
	}

	// Append a new attempt through standard Load -> RecordAttempt -> Save flow.
	RecordAttempt(got, AttemptRecord{
		ID:              "att-follow-up-3",
		Exercise:        "01-jerry-forgot-resources",
		Seed:            9876543210123,
		StartedAt:       "2026-12-12T08:00:00Z",
		CompletedAt:     "2026-12-12T08:04:10Z",
		DurationSeconds: 250,
		HintsUsed:       0,
		CoachTierUsed:   0,
		Passed:          true,
		ChecksPassed:    4,
		ChecksTotal:     4,
	}, 900)
	if err := Save(dbPath, got); err != nil {
		t.Fatalf("Save follow-up sqlite: %v", err)
	}

	// Reopen via explicit store handle and verify schema version & full state.
	store, err := OpenSQLite(dbPath)
	if err != nil {
		t.Fatalf("OpenSQLite reopen: %v", err)
	}
	defer store.Close()

	schemaVer, err := store.SchemaVersion(context.Background())
	if err != nil {
		t.Fatalf("SchemaVersion: %v", err)
	}
	if schemaVer != CurrentSchemaVersion {
		t.Fatalf("expected schema version %d, got %d", CurrentSchemaVersion, schemaVer)
	}

	reopened, err := store.LoadSnapshot(context.Background())
	if err != nil {
		t.Fatalf("LoadSnapshot: %v", err)
	}
	if !reflect.DeepEqual(reopened, got) {
		t.Fatalf("reopened snapshot mismatch:\ngot:  %+v\nwant: %+v", reopened, got)
	}

	// Snapshot replacement (removing an exercise) must roundtrip accurately.
	delete(reopened.Exercises, "04-jerry-probe-failures")
	if err := store.SaveSnapshot(context.Background(), reopened); err != nil {
		t.Fatalf("SaveSnapshot after delete: %v", err)
	}
	afterDelete, err := Load(dbPath)
	if err != nil {
		t.Fatalf("Load after delete: %v", err)
	}
	if !reflect.DeepEqual(afterDelete, reopened) {
		t.Fatalf("snapshot delete mismatch:\ngot:  %+v\nwant: %+v", afterDelete, reopened)
	}
}

func TestSQLiteAppendAttemptParityAndReopen(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "attempts.db")

	store, err := OpenSQLite(dbPath)
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}

	t0 := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	t1 := t0.Add(24 * time.Hour)

	inputs := []AttemptRecord{
		{
			ID:              "att-parity-1",
			Exercise:        "ex-skill",
			Seed:            101,
			CompletedAt:     t0.Format(time.RFC3339),
			DurationSeconds: 600,
			HintsUsed:       1,
			Passed:          true,
			ChecksPassed:    3,
			ChecksTotal:     3,
		},
		{
			ID:              "att-parity-2",
			Exercise:        "ex-skill",
			Seed:            202,
			CompletedAt:     t1.Format(time.RFC3339),
			DurationSeconds: 420,
			HintsUsed:       0,
			CoachTierUsed:   0,
			Passed:          true,
			ChecksPassed:    3,
			ChecksTotal:     3,
		},
	}

	memFile := &File{Version: CurrentVersion, Exercises: map[string]ExerciseStatus{}}
	for _, rec := range inputs {
		RecordAttempt(memFile, rec, 900)
		if _, _, err := store.AppendAttempt(ctx, rec, 900); err != nil {
			t.Fatalf("AppendAttempt %s: %v", rec.ID, err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}

	reopened, err := OpenSQLite(dbPath)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	defer reopened.Close()

	st, ok, err := reopened.GetExercise(ctx, "ex-skill")
	if err != nil || !ok {
		t.Fatalf("GetExercise after reopen: ok=%v err=%v", ok, err)
	}
	if !reflect.DeepEqual(st, memFile.Exercises["ex-skill"]) {
		t.Fatalf("AppendAttempt skill state mismatch vs RecordAttempt:\ngot:  %+v\nwant: %+v",
			st, memFile.Exercises["ex-skill"])
	}

	attempts, err := reopened.ListAttempts(ctx, "ex-skill")
	if err != nil {
		t.Fatalf("ListAttempts: %v", err)
	}
	if !reflect.DeepEqual(attempts, memFile.AttemptLog) {
		t.Fatalf("ListAttempts mismatch:\ngot:  %+v\nwant: %+v", attempts, memFile.AttemptLog)
	}

	if got := ReadinessAt(st, t1.Add(time.Hour), 900); got != ReadinessLearning || !AwaitingRepeat(st, t1.Add(time.Hour), 900) {
		t.Fatalf("expected one cold solve to await its repeat after reopen, got %q", got)
	}
	if got := ReadinessAt(st, t1.Add(14*24*time.Hour), 900); got != ReadinessRusty {
		t.Fatalf("expected rusty after decay window, got %q", got)
	}
}

func TestSQLiteMigrationUpgradeV1ToV2AndRollback(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "migrate.db")
	allMigs := learnerStateMigrations()

	// 1. Seed a v1-only database with existing learner progress and attempts.
	v1DB, err := storage.OpenSQLite(ctx, dbPath, allMigs[:1])
	if err != nil {
		t.Fatalf("open v1 db: %v", err)
	}
	now := "2026-12-10T10:00:00Z"
	if _, err := v1DB.ExecContext(ctx,
		`INSERT INTO learner_meta (key, value, updated_at) VALUES ('progress_version', '2', ?)`, now,
	); err != nil {
		t.Fatalf("insert v1 meta: %v", err)
	}
	if _, err := v1DB.ExecContext(ctx, `
		INSERT INTO exercise_progress (
			exercise, status, started_at, completed_at, time_spent,
			hints_used, resets, score,
			attempts, cold_passes, median_cold_seconds,
			last_attempt_at, stability_days, next_review_at, readiness, updated_at
		) VALUES (
			'v1-ex', 'completed', '2026-12-10T09:50:00Z', '2026-12-10T09:58:00Z', '8m 0s',
			0, 0, 100,
			1, 1, 480,
			'2026-12-10T09:58:00Z', 5.0, '2026-12-15T09:58:00Z', 'exam-ready', ?
		)
	`, now); err != nil {
		t.Fatalf("insert v1 exercise: %v", err)
	}
	if _, err := v1DB.ExecContext(ctx, `
		INSERT INTO attempt_history (
			id, exercise, seed, exam_session_id,
			started_at, completed_at, duration_seconds,
			hints_used, coach_tier_used, passed,
			checks_passed, checks_total, cold_solve,
			source, recorded_at
		) VALUES (
			'att-v1-1', 'v1-ex', 55, '',
			'2026-12-10T09:50:00Z', '2026-12-10T09:58:00Z', 480,
			0, 0, 1,
			2, 2, 1,
			'runtime', ?
		)
	`, now); err != nil {
		t.Fatalf("insert v1 attempt: %v", err)
	}
	preview, err := Preview(dbPath)
	if err != nil || len(preview.AttemptLog) != 1 {
		t.Fatalf("preview v1 database: %+v, %v", preview, err)
	}
	if version, err := storage.SchemaVersion(ctx, v1DB); err != nil || version != 1 {
		t.Fatalf("preview changed v1 schema: %d, %v", version, err)
	}
	if err := v1DB.Close(); err != nil {
		t.Fatalf("close v1 db: %v", err)
	}

	// 2. Reopen via OpenSQLite (upgrades v1 -> v2) and verify all v1 data survives.
	store, err := OpenSQLite(dbPath)
	if err != nil {
		t.Fatalf("OpenSQLite upgrade v1->v2: %v", err)
	}
	ver, err := store.SchemaVersion(ctx)
	if err != nil {
		t.Fatalf("SchemaVersion: %v", err)
	}
	if ver != CurrentSchemaVersion {
		t.Fatalf("expected upgraded schema version %d, got %d", CurrentSchemaVersion, ver)
	}
	snap, err := store.LoadSnapshot(ctx)
	if err != nil {
		t.Fatalf("LoadSnapshot after upgrade: %v", err)
	}
	if snap.Exercises["v1-ex"].Score != 100 || snap.Exercises["v1-ex"].StabilityDays != 5.0 {
		t.Fatalf("v1 exercise corrupted after upgrade: %+v", snap.Exercises["v1-ex"])
	}
	if len(snap.AttemptLog) != 1 || snap.AttemptLog[0].ID != "att-v1-1" || !snap.AttemptLog[0].ColdSolve {
		t.Fatalf("v1 attempt corrupted after upgrade: %+v", snap.AttemptLog)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close upgraded store: %v", err)
	}

	// 3. Simulate a failing v3 migration and ensure complete rollback.
	brokenMigs := append(append([]storage.Migration{}, allMigs...), storage.Migration{
		Version: 3,
		Name:    "broken_future_migration",
		Statements: []string{
			`CREATE TABLE partial_v3 (id TEXT PRIMARY KEY)`,
			`UPDATE exercise_progress SET hints_used = -5 WHERE exercise = 'v1-ex'`,
		},
	})
	if badDB, err := storage.OpenSQLite(ctx, dbPath, brokenMigs); err == nil {
		_ = badDB.Close()
		t.Fatalf("expected broken v3 migration to fail")
	}

	// 4. Reopen via progress.Load: DB must still be at v2 and v1-ex data must be intact.
	afterRollback, err := Load(dbPath)
	if err != nil {
		t.Fatalf("Load after rolled-back v3 migration: %v", err)
	}
	if !reflect.DeepEqual(afterRollback, snap) {
		t.Fatalf("learner data altered by failed migration:\ngot:  %+v\nwant: %+v", afterRollback, snap)
	}

	// 5. Stamp a future schema version (99) and verify OpenSQLite / Load rejects it.
	rawDB, err := storage.OpenSQLite(ctx, dbPath, allMigs)
	if err != nil {
		t.Fatalf("reopen raw db: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx,
		`INSERT INTO schema_migrations (version, name, checksum, applied_at) VALUES (99, 'future', 'deadbeef', ?)`, now,
	); err != nil {
		t.Fatalf("stamp future schema version: %v", err)
	}
	_ = rawDB.Close()

	if _, err := Load(dbPath); !errors.Is(err, storage.ErrUnsupportedSchemaVersion) {
		t.Fatalf("expected ErrUnsupportedSchemaVersion on future DB, got %v", err)
	}
}

func TestSQLiteSaveRollbackPreservesCommittedState(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "rollback.db")
	initial := sampleRichProgressFile()
	if err := Save(dbPath, initial); err != nil {
		t.Fatalf("initial Save: %v", err)
	}

	// Trigger a mid-transaction CHECK constraint violation on a second exercise
	// after mutating a valid first exercise.
	invalidExercises := &File{
		Version: CurrentVersion,
		Exercises: map[string]ExerciseStatus{
			"01-jerry-forgot-resources": {Status: "completed", Score: 999},
			"zz-bad-exercise":           {Status: "in_progress", HintsUsed: -3},
		},
		AttemptLog: initial.AttemptLog,
	}
	if err := Save(dbPath, invalidExercises); err == nil {
		t.Fatalf("expected CHECK constraint error for negative hints_used")
	}

	// Trigger a duplicate attempt ID failure after valid exercise mutations.
	dupAttempts := &File{
		Version: CurrentVersion,
		Exercises: map[string]ExerciseStatus{
			"01-jerry-forgot-resources": {Status: "completed", Score: 888},
		},
		AttemptLog: []AttemptRecord{
			{ID: "dup-1", Exercise: "01-jerry-forgot-resources", CompletedAt: "2026-12-11T00:00:00Z", Passed: true},
			{ID: "dup-1", Exercise: "01-jerry-forgot-resources", CompletedAt: "2026-12-11T00:05:00Z", Passed: true},
		},
	}
	if err := Save(dbPath, dupAttempts); err == nil {
		t.Fatalf("expected error for duplicate attempt ID in snapshot")
	}

	// Reopen and confirm initial committed state is completely untouched.
	got, err := Load(dbPath)
	if err != nil {
		t.Fatalf("Load after rollbacks: %v", err)
	}
	if !reflect.DeepEqual(got, initial) {
		t.Fatalf("committed state modified after rolled-back saves:\ngot:  %+v\nwant: %+v", got, initial)
	}
}

func TestYAMLImportIdempotentNonDestructiveAndLegacyV1(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "learner.db")
	v2YAMLPath := filepath.Join(dir, "existing-v2.yaml")
	v1YAMLPath := filepath.Join(dir, "legacy-v1.yaml")

	// Pre-populate SQLite with:
	// - sqlite-only exercise & attempt (must never be deleted)
	// - ex-advanced: already completed cold in SQLite (incoming YAML is older in_progress)
	// - ex-older: older in_progress in SQLite (incoming YAML has completed cold solve)
	preexisting := &File{
		Version: CurrentVersion,
		Exercises: map[string]ExerciseStatus{
			"sqlite-only": {
				Status:        "completed",
				CompletedAt:   "2026-12-13T10:00:00Z",
				Score:         100,
				Attempts:      1,
				ColdPasses:    1,
				StabilityDays: 5.0,
				Readiness:     ReadinessExamReady,
			},
			"ex-advanced": {
				Status:            "completed",
				StartedAt:         "2026-12-11T09:00:00Z",
				CompletedAt:       "2026-12-11T09:10:00Z",
				TimeSpent:         "10m 0s",
				HintsUsed:         0,
				Resets:            1,
				Score:             100,
				Attempts:          2,
				ColdPasses:        2,
				MedianColdSeconds: 420,
				LastAttemptAt:     "2026-12-11T09:10:00Z",
				StabilityDays:     11.5,
				NextReviewAt:      "2026-12-22T21:10:00Z",
				Readiness:         ReadinessExamReady,
			},
			"ex-older": {
				Status:        "in_progress",
				StartedAt:     "2026-12-09T08:00:00Z",
				HintsUsed:     1,
				Resets:        2,
				Attempts:      1,
				LastAttemptAt: "2026-12-09T08:15:00Z",
				StabilityDays: 0.5,
				Readiness:     ReadinessLearning,
			},
		},
		AttemptLog: []AttemptRecord{
			{
				ID:              "att-sqlite-only",
				Exercise:        "sqlite-only",
				CompletedAt:     "2026-12-13T10:00:00Z",
				DurationSeconds: 300,
				Passed:          true,
				ColdSolve:       true,
			},
		},
	}
	if err := Save(dbPath, preexisting); err != nil {
		t.Fatalf("seed sqlite: %v", err)
	}

	// Prepare incoming v2 YAML including an attempt with an empty ID.
	incomingV2 := &File{
		Version: CurrentVersion,
		Exercises: map[string]ExerciseStatus{
			"yaml-only": {
				Status:            "completed",
				StartedAt:         "2026-12-08T12:00:00Z",
				CompletedAt:       "2026-12-08T12:07:00Z",
				TimeSpent:         "7m 0s",
				Score:             100,
				Attempts:          1,
				ColdPasses:        1,
				MedianColdSeconds: 420,
				LastAttemptAt:     "2026-12-08T12:07:00Z",
				StabilityDays:     5.0,
				NextReviewAt:      "2026-12-13T12:07:00Z",
				Readiness:         ReadinessExamReady,
			},
			"ex-advanced": {
				// Older snapshot: must NOT downgrade completed status, HintsUsed=0, or newer skill state,
				// but SHOULD contribute earlier StartedAt.
				Status:        "in_progress",
				StartedAt:     "2026-12-10T07:00:00Z",
				HintsUsed:     2,
				Resets:        0,
				Score:         50,
				Attempts:      1,
				LastAttemptAt: "2026-12-10T07:30:00Z",
				StabilityDays: 1.5,
				Readiness:     ReadinessLearning,
			},
			"ex-older": {
				// Newer completed cold solve: must advance status, completion, score, and skill state,
				// while preserving existing max Resets=2 and earlier StartedAt.
				Status:            "completed",
				StartedAt:         "2026-12-10T10:00:00Z",
				CompletedAt:       "2026-12-10T10:06:00Z",
				TimeSpent:         "6m 0s",
				HintsUsed:         0,
				Resets:            0,
				Score:             100,
				Attempts:          2,
				ColdPasses:        1,
				MedianColdSeconds: 360,
				LastAttemptAt:     "2026-12-10T10:06:00Z",
				StabilityDays:     5.0,
				NextReviewAt:      "2026-12-15T10:06:00Z",
				Readiness:         ReadinessExamReady,
			},
		},
		AttemptLog: []AttemptRecord{
			{
				ID:              "att-yaml-1",
				Exercise:        "yaml-only",
				Seed:            77,
				CompletedAt:     "2026-12-08T12:07:00Z",
				DurationSeconds: 420,
				Passed:          true,
				ChecksPassed:    2,
				ChecksTotal:     2,
				ColdSolve:       true,
			},
			{
				// Empty ID: must get deterministic ID so re-imports are idempotent.
				Exercise:        "ex-older",
				CompletedAt:     "2026-12-10T10:06:00Z",
				DurationSeconds: 360,
				Passed:          true,
				ColdSolve:       true,
			},
		},
	}
	if err := Save(v2YAMLPath, incomingV2); err != nil {
		t.Fatalf("write incoming v2 yaml: %v", err)
	}
	beforeYAMLBytes, err := os.ReadFile(v2YAMLPath)
	if err != nil {
		t.Fatalf("read yaml before import: %v", err)
	}

	// First import.
	rep1, err := ImportYAMLToSQLite(dbPath, v2YAMLPath)
	if err != nil {
		t.Fatalf("1st ImportYAMLToSQLite: %v", err)
	}
	if rep1.ExercisesAdded != 1 || rep1.ExercisesUpdated != 2 || rep1.ExercisesSkipped != 0 {
		t.Fatalf("unexpected 1st import exercise counts: %+v", rep1)
	}
	if rep1.AttemptsAdded != 2 || rep1.AttemptsSkipped != 0 {
		t.Fatalf("unexpected 1st import attempt counts: %+v", rep1)
	}

	// Source YAML must be untouched.
	afterYAMLBytes, err := os.ReadFile(v2YAMLPath)
	if err != nil {
		t.Fatalf("read yaml after import: %v", err)
	}
	if !bytes.Equal(beforeYAMLBytes, afterYAMLBytes) {
		t.Fatalf("source YAML file was modified by import")
	}

	afterFirst, err := Load(dbPath)
	if err != nil {
		t.Fatalf("Load after 1st import: %v", err)
	}

	// Verify SQLite-only data survived.
	if _, ok := afterFirst.Exercises["sqlite-only"]; !ok {
		t.Fatalf("sqlite-only exercise was lost during import")
	}
	if len(afterFirst.AttemptLog) != 3 || afterFirst.AttemptLog[0].ID != "att-sqlite-only" {
		t.Fatalf("expected 3 attempts starting with att-sqlite-only, got %+v", afterFirst.AttemptLog)
	}

	// Verify merge semantics on ex-advanced.
	adv := afterFirst.Exercises["ex-advanced"]
	if adv.Status != "completed" || adv.HintsUsed != 0 || adv.Score != 100 || adv.StabilityDays != 11.5 || adv.StartedAt != "2026-12-10T07:00:00Z" {
		t.Fatalf("unexpected merged ex-advanced: %+v", adv)
	}

	// Verify merge semantics on ex-older.
	older := afterFirst.Exercises["ex-older"]
	if older.Status != "completed" || older.Score != 100 || older.Resets != 2 || older.HintsUsed != 0 || older.StartedAt != "2026-12-09T08:00:00Z" || older.Readiness != ReadinessExamReady {
		t.Fatalf("unexpected merged ex-older: %+v", older)
	}

	// Second and third imports of the exact same YAML must be strict no-ops.
	for attempt := 2; attempt <= 3; attempt++ {
		rep, err := ImportYAMLToSQLite(dbPath, v2YAMLPath)
		if err != nil {
			t.Fatalf("import #%d: %v", attempt, err)
		}
		if rep.ExercisesAdded != 0 || rep.ExercisesUpdated != 0 || rep.ExercisesSkipped != 3 {
			t.Fatalf("import #%d not idempotent for exercises: %+v", attempt, rep)
		}
		if rep.AttemptsAdded != 0 || rep.AttemptsSkipped != 2 {
			t.Fatalf("import #%d not idempotent for attempts: %+v", attempt, rep)
		}
	}

	afterRepeat, err := Load(dbPath)
	if err != nil {
		t.Fatalf("Load after repeat imports: %v", err)
	}
	if !reflect.DeepEqual(afterRepeat, afterFirst) {
		t.Fatalf("DB state changed on idempotent re-import:\ngot:  %+v\nwant: %+v", afterRepeat, afterFirst)
	}

	// Legacy v1 YAML import (version: 1, no attemptLog, no v2 skill fields).
	legacyYAML := `version: 1
exercises:
  legacy-k8s-task:
    status: completed
    startedAt: "2025-05-01T10:00:00Z"
    completedAt: "2025-05-01T10:12:00Z"
    timeSpent: 12m 0s
    hintsUsed: 0
    score: 100
`
	if err := os.WriteFile(v1YAMLPath, []byte(legacyYAML), 0o644); err != nil {
		t.Fatalf("write legacy v1 yaml: %v", err)
	}
	repLegacy, err := ImportYAMLToSQLite(dbPath, v1YAMLPath)
	if err != nil {
		t.Fatalf("import legacy v1 yaml: %v", err)
	}
	if repLegacy.ExercisesAdded != 1 || repLegacy.AttemptsAdded != 0 {
		t.Fatalf("unexpected legacy v1 import report: %+v", repLegacy)
	}

	// Verify legacy v1 completed exercise readiness decays properly after reopen.
	afterLegacy, err := Load(dbPath)
	if err != nil {
		t.Fatalf("Load after legacy v1 import: %v", err)
	}
	legacySt := afterLegacy.Exercises["legacy-k8s-task"]
	nextDay := time.Date(2025, 5, 2, 10, 0, 0, 0, time.UTC)
	if got := ReadinessAt(legacySt, nextDay, 900); got != ReadinessLearning || !AwaitingRepeat(legacySt, nextDay, 900) {
		t.Fatalf("expected legacy v1 cold completion to await a repeat next day, got %q", got)
	}
	if got := ReadinessAt(legacySt, time.Date(2025, 6, 1, 10, 0, 0, 0, time.UTC), 900); got != ReadinessRusty {
		t.Fatalf("expected legacy v1 completion to decay to rusty after 31 days, got %q", got)
	}

	// Invalid YAML, missing YAML, and constraint-violating YAML imports must fail
	// and roll back without mutating existing DB state.
	badYAML := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(badYAML, []byte("version: [broken"), 0o644); err != nil {
		t.Fatalf("write bad yaml: %v", err)
	}
	if _, err := ImportYAMLToSQLite(dbPath, badYAML); err == nil {
		t.Fatalf("expected error importing malformed yaml")
	}
	if _, err := ImportYAMLToSQLite(dbPath, filepath.Join(dir, "nope.yaml")); err == nil {
		t.Fatalf("expected error importing missing yaml")
	}
	constraintYAML := filepath.Join(dir, "constraint.yaml")
	if err := os.WriteFile(constraintYAML, []byte(`version: 2
exercises:
  aa-valid-before-failure:
    status: completed
    score: 100
  zz-invalid-negative-hints:
    status: in_progress
    hintsUsed: -2
`), 0o644); err != nil {
		t.Fatalf("write constraint yaml: %v", err)
	}
	if _, err := ImportYAMLToSQLite(dbPath, constraintYAML); err == nil {
		t.Fatalf("expected constraint violation error importing negative hintsUsed")
	}
	afterFailedImports, err := Load(dbPath)
	if err != nil {
		t.Fatalf("Load after failed imports: %v", err)
	}
	if !reflect.DeepEqual(afterFailedImports, afterLegacy) {
		t.Fatalf("failed YAML import mutated SQLite state:\ngot:  %+v\nwant: %+v", afterFailedImports, afterLegacy)
	}

	// Verify import audit log recorded the 4 successful imports.
	store, err := OpenSQLite(dbPath)
	if err != nil {
		t.Fatalf("open store for audit check: %v", err)
	}
	defer store.Close()

	audit, err := store.ImportAuditLog(ctx)
	if err != nil {
		t.Fatalf("ImportAuditLog: %v", err)
	}
	if len(audit) != 4 {
		t.Fatalf("expected 4 import audit entries, got %d: %+v", len(audit), audit)
	}
}

func TestInvalidAttemptRollsBackImport(t *testing.T) {
	dir := t.TempDir()
	src, db := filepath.Join(dir, "progress.yaml"), filepath.Join(dir, "progress.db")
	if err := os.WriteFile(src, []byte("exercises: {one: {status: completed}}\nattemptLog: [{exercise: one, durationSeconds: -1}]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportYAMLToSQLite(db, src); err == nil {
		t.Fatal("invalid attempt silently skipped")
	}
	if err := ExportSQLiteToYAML(db, db); err == nil {
		t.Fatal("export must not overwrite the database")
	}
	state, err := Load(db)
	if err != nil || len(state.Exercises) != 0 {
		t.Fatalf("expected intact empty database, got %+v, %v", state, err)
	}
}

func TestYAMLExportRoundtripAndMissingDB(t *testing.T) {
	dir := t.TempDir()
	srcYAML := filepath.Join(dir, "source.yaml")
	dbPath := filepath.Join(dir, "state.db")
	exportedYAML := filepath.Join(dir, "exported.yaml")

	original := sampleRichProgressFile()
	if err := Save(srcYAML, original); err != nil {
		t.Fatalf("write source yaml: %v", err)
	}

	// Full roundtrip: YAML -> SQLite (import) -> YAML (export) -> Load(YAML).
	if _, err := ImportYAMLToSQLite(dbPath, srcYAML); err != nil {
		t.Fatalf("ImportYAMLToSQLite: %v", err)
	}
	if err := ExportSQLiteToYAML(dbPath, exportedYAML); err != nil {
		t.Fatalf("ExportSQLiteToYAML: %v", err)
	}

	roundtripped, err := Load(exportedYAML)
	if err != nil {
		t.Fatalf("Load exported yaml: %v", err)
	}
	if !reflect.DeepEqual(roundtripped, original) {
		t.Fatalf("YAML -> SQLite -> YAML roundtrip mismatch:\ngot:  %+v\nwant: %+v", roundtripped, original)
	}

	// SQLite state must remain intact after export.
	fromDB, err := Load(dbPath)
	if err != nil {
		t.Fatalf("Load db after export: %v", err)
	}
	if !reflect.DeepEqual(fromDB, original) {
		t.Fatalf("SQLite state altered by export:\ngot:  %+v\nwant: %+v", fromDB, original)
	}

	// Exporting from a missing .db path must fail without creating the .db file.
	missingDB := filepath.Join(dir, "does-not-exist.db")
	if err := ExportSQLiteToYAML(missingDB, filepath.Join(dir, "unused.yaml")); err == nil {
		t.Fatalf("expected error exporting missing db")
	}
	if _, err := os.Stat(missingDB); !os.IsNotExist(err) {
		t.Fatalf("expected missing db not to be created by failed export, stat err=%v", err)
	}
}

func sampleRichProgressFile() *File {
	return &File{
		Version: CurrentVersion,
		Exercises: map[string]ExerciseStatus{
			"01-jerry-forgot-resources": {
				Status:            "completed",
				StartedAt:         "2026-12-10T10:00:00Z",
				CompletedAt:       "2026-12-10T10:08:30Z",
				TimeSpent:         "8m 30s",
				HintsUsed:         0,
				Resets:            1,
				Score:             100,
				Attempts:          2,
				ColdPasses:        1,
				MedianColdSeconds: 510,
				LastAttemptAt:     "2026-12-10T10:08:30Z",
				StabilityDays:     5.0,
				NextReviewAt:      "2026-12-15T10:08:30Z",
				Readiness:         ReadinessExamReady,
			},
			"04-jerry-probe-failures": {
				Status:        "in_progress",
				StartedAt:     "2026-12-11T14:00:00Z",
				HintsUsed:     2,
				Resets:        0,
				Score:         0,
				Attempts:      1,
				ColdPasses:    0,
				LastAttemptAt: "2026-12-11T14:15:00Z",
				StabilityDays: 0.5,
				NextReviewAt:  "2026-12-12T02:15:00Z",
				Readiness:     ReadinessLearning,
			},
		},
		AttemptLog: []AttemptRecord{
			{
				ID:              "att-1765360000-1",
				Exercise:        "01-jerry-forgot-resources",
				Seed:            42,
				ExamSessionID:   "exam-2026-12-10",
				StartedAt:       "2026-12-10T09:30:00Z",
				CompletedAt:     "2026-12-10T09:42:00Z",
				DurationSeconds: 720,
				HintsUsed:       1,
				CoachTierUsed:   2,
				Passed:          false,
				ChecksPassed:    2,
				ChecksTotal:     4,
				ColdSolve:       false,
			},
			{
				ID:              "att-1765361310-2",
				Exercise:        "01-jerry-forgot-resources",
				Seed:            123456789012345,
				StartedAt:       "2026-12-10T10:00:00Z",
				CompletedAt:     "2026-12-10T10:08:30Z",
				DurationSeconds: 510,
				HintsUsed:       0,
				CoachTierUsed:   0,
				Passed:          true,
				ChecksPassed:    4,
				ChecksTotal:     4,
				ColdSolve:       true,
			},
		},
	}
}

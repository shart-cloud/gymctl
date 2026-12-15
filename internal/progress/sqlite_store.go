package progress

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"gymctl/internal/storage"
)

const (
	metaKeyProgressVersion = "progress_version"
	metaKeyCreatedAt       = "created_at"
	metaKeyUpdatedAt       = "updated_at"

	attemptSourceRuntime    = "runtime"
	attemptSourceYAMLImport = "yaml-import"
)

// SQLiteStore provides durable, transactional SQLite storage for learner
// exercise progress, skill-memory state, and append-only attempt history.
type SQLiteStore struct {
	db   *sql.DB
	path string
}

// OpenSQLite opens (or creates) a SQLite learner state store at path and
// applies all schema migrations transactionally.
func OpenSQLite(path string) (*SQLiteStore, error) {
	return OpenSQLiteContext(context.Background(), path)
}

// OpenSQLiteContext opens (or creates) a SQLite learner state store at path
// using the supplied context.
func OpenSQLiteContext(ctx context.Context, path string) (*SQLiteStore, error) {
	db, err := storage.OpenSQLite(ctx, path, learnerStateMigrations())
	if err != nil {
		return nil, err
	}
	return &SQLiteStore{
		db:   db,
		path: path,
	}, nil
}

// Path returns the filesystem path (or :memory:) of this SQLite store.
func (s *SQLiteStore) Path() string {
	return s.path
}

// Close closes the underlying SQLite database handle.
func (s *SQLiteStore) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// SchemaVersion returns the highest applied SQLite schema migration version.
func (s *SQLiteStore) SchemaVersion(ctx context.Context) (int, error) {
	return storage.SchemaVersion(ctx, s.db)
}

// LoadSnapshot reads a consistent snapshot of learner progress, skill state,
// and attempt history as a *File.
func (s *SQLiteStore) LoadSnapshot(ctx context.Context) (*File, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	var result *File
	err := storage.WithTx(ctx, s.db, func(tx *sql.Tx) error {
		version, err := readProgressVersionTx(ctx, tx)
		if err != nil {
			return err
		}
		exercises, err := readAllExercisesTx(ctx, tx)
		if err != nil {
			return err
		}
		attempts, err := readAllAttemptsTx(ctx, tx)
		if err != nil {
			return err
		}
		result = &File{
			Version:    version,
			Exercises:  exercises,
			AttemptLog: attempts,
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("load sqlite progress %s: %w", s.path, err)
	}
	return result, nil
}

// SaveSnapshot atomically persists a complete *File snapshot into SQLite.
func (s *SQLiteStore) SaveSnapshot(ctx context.Context, file *File) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if file == nil {
		return fmt.Errorf("save sqlite progress: nil progress file")
	}
	if file.Version < CurrentVersion {
		file.Version = CurrentVersion
	}

	now := time.Now().UTC().Format(time.RFC3339)

	err := storage.WithTx(ctx, s.db, func(tx *sql.Tx) error {
		if err := upsertMetaTx(ctx, tx, file.Version, now); err != nil {
			return err
		}
		if err := syncExercisesTx(ctx, tx, file.Exercises, now); err != nil {
			return err
		}
		if err := syncAttemptsTx(ctx, tx, file.AttemptLog, now); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("save sqlite progress %s: %w", s.path, err)
	}
	return nil
}

// GetExercise returns the stored ExerciseStatus for one exercise.
func (s *SQLiteStore) GetExercise(ctx context.Context, exercise string) (ExerciseStatus, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var st ExerciseStatus
	err := s.db.QueryRowContext(ctx, `
		SELECT status, started_at, completed_at, time_spent,
		       hints_used, resets, score,
		       attempts, cold_passes, median_cold_seconds,
		       last_attempt_at, stability_days, next_review_at, readiness
		FROM exercise_progress
		WHERE exercise = ?
	`, exercise).Scan(
		&st.Status, &st.StartedAt, &st.CompletedAt, &st.TimeSpent,
		&st.HintsUsed, &st.Resets, &st.Score,
		&st.Attempts, &st.ColdPasses, &st.MedianColdSeconds,
		&st.LastAttemptAt, &st.StabilityDays, &st.NextReviewAt, &st.Readiness,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return ExerciseStatus{}, false, nil
	}
	if err != nil {
		return ExerciseStatus{}, false, fmt.Errorf("get exercise %q: %w", exercise, err)
	}
	return st, true, nil
}

// UpsertExercise inserts or updates a single exercise's progress and skill state.
func (s *SQLiteStore) UpsertExercise(ctx context.Context, exercise string, st ExerciseStatus) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(exercise) == "" {
		return fmt.Errorf("upsert exercise: empty exercise name")
	}
	now := time.Now().UTC().Format(time.RFC3339)
	return storage.WithTx(ctx, s.db, func(tx *sql.Tx) error {
		if err := upsertMetaTx(ctx, tx, CurrentVersion, now); err != nil {
			return err
		}
		return upsertExerciseTx(ctx, tx, exercise, st, now)
	})
}

// AppendAttempt appends one attempt to attempt_history and updates the
// exercise's FSRS-inspired skill-memory fields in a single transaction using
// the same RecordAttempt domain logic as in-memory progress files.
func (s *SQLiteStore) AppendAttempt(ctx context.Context, rec AttemptRecord, targetSeconds int64) (AttemptRecord, ExerciseStatus, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(rec.Exercise) == "" {
		return AttemptRecord{}, ExerciseStatus{}, fmt.Errorf("append attempt: empty exercise name")
	}

	now := time.Now().UTC().Format(time.RFC3339)
	var savedRec AttemptRecord
	var savedStatus ExerciseStatus

	err := storage.WithTx(ctx, s.db, func(tx *sql.Tx) error {
		st, _, err := readExerciseTx(ctx, tx, rec.Exercise)
		if err != nil {
			return err
		}
		priorAttempts, err := readExerciseAttemptsTx(ctx, tx, rec.Exercise)
		if err != nil {
			return err
		}

		var totalAttempts int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM attempt_history`).Scan(&totalAttempts); err != nil {
			return fmt.Errorf("count attempts: %w", err)
		}

		if rec.ID == "" {
			ts := time.Now().UTC()
			if rec.CompletedAt != "" {
				if parsed, parseErr := time.Parse(time.RFC3339, rec.CompletedAt); parseErr == nil {
					ts = parsed
				}
			} else {
				rec.CompletedAt = ts.Format(time.RFC3339)
			}
			rec.ID, err = nextUniqueAttemptIDTx(ctx, tx, ts, totalAttempts+1)
			if err != nil {
				return err
			}
		}

		tmp := &File{
			Version:    CurrentVersion,
			Exercises:  map[string]ExerciseStatus{rec.Exercise: st},
			AttemptLog: priorAttempts,
		}
		RecordAttempt(tmp, rec, targetSeconds)

		savedRec = tmp.AttemptLog[len(tmp.AttemptLog)-1]
		savedStatus = tmp.Exercises[rec.Exercise]

		if err := upsertMetaTx(ctx, tx, CurrentVersion, now); err != nil {
			return err
		}
		if err := insertAttemptTx(ctx, tx, savedRec, attemptSourceRuntime, now); err != nil {
			return err
		}
		if err := upsertExerciseTx(ctx, tx, rec.Exercise, savedStatus, now); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return AttemptRecord{}, ExerciseStatus{}, fmt.Errorf("append attempt for %q: %w", rec.Exercise, err)
	}
	return savedRec, savedStatus, nil
}

// ListAttempts returns recorded attempts in chronological insertion order.
// When exercise is empty, all attempts across all exercises are returned.
func (s *SQLiteStore) ListAttempts(ctx context.Context, exercise string) ([]AttemptRecord, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var attempts []AttemptRecord
	err := storage.WithTx(ctx, s.db, func(tx *sql.Tx) error {
		var err error
		if strings.TrimSpace(exercise) == "" {
			attempts, err = readAllAttemptsTx(ctx, tx)
		} else {
			attempts, err = readExerciseAttemptsTx(ctx, tx, exercise)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return attempts, nil
}

type storedAttemptRow struct {
	rec        AttemptRecord
	source     string
	recordedAt string
}

func readProgressVersionTx(ctx context.Context, tx *sql.Tx) (int, error) {
	var raw string
	err := tx.QueryRowContext(ctx,
		`SELECT value FROM learner_meta WHERE key = ?`, metaKeyProgressVersion,
	).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return CurrentVersion, nil
	}
	if err != nil {
		return 0, fmt.Errorf("read progress version meta: %w", err)
	}
	v, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || v < CurrentVersion {
		return CurrentVersion, nil
	}
	return v, nil
}

func upsertMetaTx(ctx context.Context, tx *sql.Tx, version int, now string) error {
	if version < CurrentVersion {
		version = CurrentVersion
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO learner_meta (key, value, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(key) DO NOTHING
	`, metaKeyCreatedAt, now, now); err != nil {
		return fmt.Errorf("upsert created_at meta: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO learner_meta (key, value, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at
	`, metaKeyProgressVersion, strconv.Itoa(version), now); err != nil {
		return fmt.Errorf("upsert progress_version meta: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO learner_meta (key, value, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at
	`, metaKeyUpdatedAt, now, now); err != nil {
		return fmt.Errorf("upsert updated_at meta: %w", err)
	}
	return nil
}

func readExerciseTx(ctx context.Context, tx *sql.Tx, exercise string) (ExerciseStatus, bool, error) {
	var st ExerciseStatus
	err := tx.QueryRowContext(ctx, `
		SELECT status, started_at, completed_at, time_spent,
		       hints_used, resets, score,
		       attempts, cold_passes, median_cold_seconds,
		       last_attempt_at, stability_days, next_review_at, readiness
		FROM exercise_progress
		WHERE exercise = ?
	`, exercise).Scan(
		&st.Status, &st.StartedAt, &st.CompletedAt, &st.TimeSpent,
		&st.HintsUsed, &st.Resets, &st.Score,
		&st.Attempts, &st.ColdPasses, &st.MedianColdSeconds,
		&st.LastAttemptAt, &st.StabilityDays, &st.NextReviewAt, &st.Readiness,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return ExerciseStatus{}, false, nil
	}
	if err != nil {
		return ExerciseStatus{}, false, fmt.Errorf("read exercise %q: %w", exercise, err)
	}
	return st, true, nil
}

func readAllExercisesTx(ctx context.Context, tx *sql.Tx) (map[string]ExerciseStatus, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT exercise, status, started_at, completed_at, time_spent,
		       hints_used, resets, score,
		       attempts, cold_passes, median_cold_seconds,
		       last_attempt_at, stability_days, next_review_at, readiness
		FROM exercise_progress
		ORDER BY exercise ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("query exercise_progress: %w", err)
	}
	defer rows.Close()

	exercises := map[string]ExerciseStatus{}
	for rows.Next() {
		var name string
		var st ExerciseStatus
		if err := rows.Scan(
			&name, &st.Status, &st.StartedAt, &st.CompletedAt, &st.TimeSpent,
			&st.HintsUsed, &st.Resets, &st.Score,
			&st.Attempts, &st.ColdPasses, &st.MedianColdSeconds,
			&st.LastAttemptAt, &st.StabilityDays, &st.NextReviewAt, &st.Readiness,
		); err != nil {
			return nil, fmt.Errorf("scan exercise_progress: %w", err)
		}
		exercises[name] = st
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate exercise_progress: %w", err)
	}
	return exercises, nil
}

func upsertExerciseTx(ctx context.Context, tx *sql.Tx, name string, st ExerciseStatus, now string) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("exercise name must not be empty")
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO exercise_progress (
			exercise, status, started_at, completed_at, time_spent,
			hints_used, resets, score,
			attempts, cold_passes, median_cold_seconds,
			last_attempt_at, stability_days, next_review_at, readiness, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(exercise) DO UPDATE SET
			status              = excluded.status,
			started_at          = excluded.started_at,
			completed_at        = excluded.completed_at,
			time_spent          = excluded.time_spent,
			hints_used          = excluded.hints_used,
			resets              = excluded.resets,
			score               = excluded.score,
			attempts            = excluded.attempts,
			cold_passes         = excluded.cold_passes,
			median_cold_seconds = excluded.median_cold_seconds,
			last_attempt_at     = excluded.last_attempt_at,
			stability_days      = excluded.stability_days,
			next_review_at      = excluded.next_review_at,
			readiness           = excluded.readiness,
			updated_at          = excluded.updated_at
	`,
		name, st.Status, st.StartedAt, st.CompletedAt, st.TimeSpent,
		st.HintsUsed, st.Resets, st.Score,
		st.Attempts, st.ColdPasses, st.MedianColdSeconds,
		st.LastAttemptAt, st.StabilityDays, st.NextReviewAt, st.Readiness, now,
	)
	if err != nil {
		return fmt.Errorf("upsert exercise %q: %w", name, err)
	}
	return nil
}

func syncExercisesTx(ctx context.Context, tx *sql.Tx, exercises map[string]ExerciseStatus, now string) error {
	existing, err := readAllExercisesTx(ctx, tx)
	if err != nil {
		return err
	}

	names := make([]string, 0, len(exercises))
	for name := range exercises {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		if err := upsertExerciseTx(ctx, tx, name, exercises[name], now); err != nil {
			return err
		}
	}

	for existingName := range existing {
		if _, keep := exercises[existingName]; !keep {
			if _, err := tx.ExecContext(ctx, `DELETE FROM exercise_progress WHERE exercise = ?`, existingName); err != nil {
				return fmt.Errorf("delete removed exercise %q: %w", existingName, err)
			}
		}
	}
	return nil
}

func readAllAttemptsTx(ctx context.Context, tx *sql.Tx) ([]AttemptRecord, error) {
	rows, err := readAllAttemptRowsTx(ctx, tx)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	out := make([]AttemptRecord, len(rows))
	for i, r := range rows {
		out[i] = r.rec
	}
	return out, nil
}

func readAllAttemptRowsTx(ctx context.Context, tx *sql.Tx) ([]storedAttemptRow, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT id, exercise, seed, exam_session_id,
		       started_at, completed_at, duration_seconds,
		       hints_used, coach_tier_used, passed,
		       checks_passed, checks_total, cold_solve,
		       source, recorded_at
		FROM attempt_history
		ORDER BY seq ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("query attempt_history: %w", err)
	}
	defer rows.Close()

	var result []storedAttemptRow
	for rows.Next() {
		var row storedAttemptRow
		var passedInt, coldInt int
		if err := rows.Scan(
			&row.rec.ID, &row.rec.Exercise, &row.rec.Seed, &row.rec.ExamSessionID,
			&row.rec.StartedAt, &row.rec.CompletedAt, &row.rec.DurationSeconds,
			&row.rec.HintsUsed, &row.rec.CoachTierUsed, &passedInt,
			&row.rec.ChecksPassed, &row.rec.ChecksTotal, &coldInt,
			&row.source, &row.recordedAt,
		); err != nil {
			return nil, fmt.Errorf("scan attempt_history: %w", err)
		}
		row.rec.Passed = passedInt != 0
		row.rec.ColdSolve = coldInt != 0
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate attempt_history: %w", err)
	}
	return result, nil
}

func readExerciseAttemptsTx(ctx context.Context, tx *sql.Tx, exercise string) ([]AttemptRecord, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT id, exercise, seed, exam_session_id,
		       started_at, completed_at, duration_seconds,
		       hints_used, coach_tier_used, passed,
		       checks_passed, checks_total, cold_solve
		FROM attempt_history
		WHERE exercise = ?
		ORDER BY seq ASC
	`, exercise)
	if err != nil {
		return nil, fmt.Errorf("query attempt_history for %q: %w", exercise, err)
	}
	defer rows.Close()

	var result []AttemptRecord
	for rows.Next() {
		var rec AttemptRecord
		var passedInt, coldInt int
		if err := rows.Scan(
			&rec.ID, &rec.Exercise, &rec.Seed, &rec.ExamSessionID,
			&rec.StartedAt, &rec.CompletedAt, &rec.DurationSeconds,
			&rec.HintsUsed, &rec.CoachTierUsed, &passedInt,
			&rec.ChecksPassed, &rec.ChecksTotal, &coldInt,
		); err != nil {
			return nil, fmt.Errorf("scan attempt_history for %q: %w", exercise, err)
		}
		rec.Passed = passedInt != 0
		rec.ColdSolve = coldInt != 0
		result = append(result, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate attempt_history for %q: %w", exercise, err)
	}
	return result, nil
}

func insertAttemptTx(ctx context.Context, tx *sql.Tx, rec AttemptRecord, source, recordedAt string) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO attempt_history (
			id, exercise, seed, exam_session_id,
			started_at, completed_at, duration_seconds,
			hints_used, coach_tier_used, passed,
			checks_passed, checks_total, cold_solve,
			source, recorded_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		rec.ID, rec.Exercise, rec.Seed, rec.ExamSessionID,
		rec.StartedAt, rec.CompletedAt, rec.DurationSeconds,
		rec.HintsUsed, rec.CoachTierUsed, boolToInt(rec.Passed),
		rec.ChecksPassed, rec.ChecksTotal, boolToInt(rec.ColdSolve),
		source, recordedAt,
	)
	if err != nil {
		return fmt.Errorf("insert attempt %q: %w", rec.ID, err)
	}
	return nil
}

func syncAttemptsTx(ctx context.Context, tx *sql.Tx, attempts []AttemptRecord, now string) error {
	normalized := make([]AttemptRecord, len(attempts))
	seenIDs := make(map[string]struct{}, len(attempts))
	anonCounts := map[string]int{}

	for i, rec := range attempts {
		if strings.TrimSpace(rec.Exercise) == "" {
			return fmt.Errorf("attempt %d has empty exercise name", i)
		}
		if strings.TrimSpace(rec.ID) == "" {
			fp := attemptFingerprint(rec)
			occ := anonCounts[fp]
			anonCounts[fp] = occ + 1
			rec.ID = deterministicAttemptID(fp, occ)
		}
		if _, dup := seenIDs[rec.ID]; dup {
			return fmt.Errorf("duplicate attempt id %q in progress snapshot", rec.ID)
		}
		seenIDs[rec.ID] = struct{}{}
		normalized[i] = rec
	}

	existing, err := readAllAttemptRowsTx(ctx, tx)
	if err != nil {
		return err
	}

	// Fast append-only path (the standard Load -> RecordAttempt -> Save cycle):
	// existing rows match the prefix verbatim, so only append new tail attempts.
	if len(existing) <= len(normalized) {
		prefixMatches := true
		for i := range existing {
			if existing[i].rec != normalized[i] {
				prefixMatches = false
				break
			}
		}
		if prefixMatches {
			for i := len(existing); i < len(normalized); i++ {
				if err := insertAttemptTx(ctx, tx, normalized[i], attemptSourceRuntime, now); err != nil {
					return err
				}
			}
			return nil
		}
	}

	// Replacement snapshot path: preserve original provenance for surviving IDs.
	metaByID := make(map[string]storedAttemptRow, len(existing))
	for _, row := range existing {
		metaByID[row.rec.ID] = row
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM attempt_history`); err != nil {
		return fmt.Errorf("clear attempt_history for snapshot replace: %w", err)
	}
	for _, rec := range normalized {
		source := attemptSourceRuntime
		recordedAt := now
		if prev, ok := metaByID[rec.ID]; ok {
			source = prev.source
			recordedAt = prev.recordedAt
		}
		if err := insertAttemptTx(ctx, tx, rec, source, recordedAt); err != nil {
			return err
		}
	}
	return nil
}

func nextUniqueAttemptIDTx(ctx context.Context, tx *sql.Tx, ts time.Time, startSeq int) (string, error) {
	for seq := startSeq; ; seq++ {
		candidate := fmt.Sprintf("att-%d-%d", ts.Unix(), seq)
		var exists int
		err := tx.QueryRowContext(ctx, `SELECT 1 FROM attempt_history WHERE id = ?`, candidate).Scan(&exists)
		if errors.Is(err, sql.ErrNoRows) {
			return candidate, nil
		}
		if err != nil {
			return "", fmt.Errorf("check attempt id uniqueness: %w", err)
		}
	}
}

func attemptFingerprint(rec AttemptRecord) string {
	return fmt.Sprintf("%s|%d|%s|%s|%s|%d|%d|%d|%t|%d|%d|%t",
		rec.Exercise, rec.Seed, rec.ExamSessionID,
		rec.StartedAt, rec.CompletedAt, rec.DurationSeconds,
		rec.HintsUsed, rec.CoachTierUsed, rec.Passed,
		rec.ChecksPassed, rec.ChecksTotal, rec.ColdSolve,
	)
}

func deterministicAttemptID(fingerprint string, occurrence int) string {
	h := sha256.Sum256([]byte(fmt.Sprintf("%s#%d", fingerprint, occurrence)))
	return "yaml-" + hex.EncodeToString(h[:8])
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

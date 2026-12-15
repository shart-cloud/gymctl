package progress

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"sigs.k8s.io/yaml"

	"gymctl/internal/storage"
)

// ImportReport summarizes the outcome of an idempotent, non-destructive YAML
// import into SQLite.
type ImportReport struct {
	SourcePath       string
	SourceSHA256     string
	ExercisesAdded   int
	ExercisesUpdated int
	ExercisesSkipped int
	AttemptsAdded    int
	AttemptsSkipped  int
}

// ImportAuditRecord captures one persisted row from import_audit_log.
type ImportAuditRecord struct {
	ID               int64
	SourcePath       string
	SourceSHA256     string
	ExercisesAdded   int
	ExercisesUpdated int
	ExercisesSkipped int
	AttemptsAdded    int
	AttemptsSkipped  int
	ImportedAt       string
}

// ImportYAMLToSQLite opens (or creates) the SQLite store at dbPath and performs
// an idempotent, non-destructive import of an existing YAML progress file.
// The source YAML file is never modified or deleted.
func ImportYAMLToSQLite(dbPath, yamlPath string) (ImportReport, error) {
	store, err := OpenSQLite(dbPath)
	if err != nil {
		return ImportReport{}, err
	}
	report, importErr := store.ImportYAML(context.Background(), yamlPath)
	closeErr := store.Close()
	if importErr != nil {
		return ImportReport{}, importErr
	}
	if closeErr != nil {
		return ImportReport{}, closeErr
	}
	return report, nil
}

// ExportSQLiteToYAML opens the existing SQLite store at dbPath and atomically
// writes its full learner state snapshot to yamlPath in progress YAML format.
func ExportSQLiteToYAML(dbPath, yamlPath string) error {
	if _, err := os.Stat(dbPath); err != nil {
		return fmt.Errorf("stat progress db %s: %w", dbPath, err)
	}
	store, err := OpenSQLite(dbPath)
	if err != nil {
		return err
	}
	exportErr := store.ExportYAML(context.Background(), yamlPath)
	closeErr := store.Close()
	if exportErr != nil {
		return exportErr
	}
	return closeErr
}

// ImportYAML reads yamlPath without modifying it and merges its exercises and
// attempt history into SQLite inside a single transaction. Re-running with the
// same YAML file is idempotent and preserves all pre-existing SQLite state.
func (s *SQLiteStore) ImportYAML(ctx context.Context, yamlPath string) (ImportReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	data, err := os.ReadFile(yamlPath)
	if err != nil {
		return ImportReport{}, fmt.Errorf("read progress yaml %s: %w", yamlPath, err)
	}

	var file File
	if err := yaml.Unmarshal(data, &file); err != nil {
		return ImportReport{}, fmt.Errorf("parse progress yaml %s: %w", yamlPath, err)
	}
	if file.Exercises == nil {
		file.Exercises = map[string]ExerciseStatus{}
	}

	sum := sha256.Sum256(data)
	return s.importFile(ctx, &file, yamlPath, hex.EncodeToString(sum[:]))
}

// ImportFile merges an in-memory *File snapshot into SQLite non-destructively
// and idempotently inside a single transaction.
func (s *SQLiteStore) ImportFile(ctx context.Context, file *File, source string) (ImportReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if file == nil {
		return ImportReport{}, fmt.Errorf("import progress: nil progress file")
	}
	raw, err := yaml.Marshal(file)
	if err != nil {
		return ImportReport{}, fmt.Errorf("hash import file: %w", err)
	}
	sum := sha256.Sum256(raw)
	if strings.TrimSpace(source) == "" {
		source = "<memory>"
	}
	return s.importFile(ctx, file, source, hex.EncodeToString(sum[:]))
}

func (s *SQLiteStore) importFile(ctx context.Context, file *File, sourcePath, sourceSHA string) (ImportReport, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	report := ImportReport{
		SourcePath:   sourcePath,
		SourceSHA256: sourceSHA,
	}

	err := storage.WithTx(ctx, s.db, func(tx *sql.Tx) error {
		existingVersion, err := readProgressVersionTx(ctx, tx)
		if err != nil {
			return err
		}
		targetVersion := existingVersion
		if file.Version > targetVersion {
			targetVersion = file.Version
		}
		if targetVersion < CurrentVersion {
			targetVersion = CurrentVersion
		}
		if err := upsertMetaTx(ctx, tx, targetVersion, now); err != nil {
			return err
		}

		names := make([]string, 0, len(file.Exercises))
		for name := range file.Exercises {
			names = append(names, name)
		}
		sort.Strings(names)

		for _, name := range names {
			if strings.TrimSpace(name) == "" {
				return fmt.Errorf("import progress: exercise name must not be empty")
			}
			incoming := file.Exercises[name]
			existing, found, err := readExerciseTx(ctx, tx, name)
			if err != nil {
				return err
			}
			if !found {
				if err := upsertExerciseTx(ctx, tx, name, incoming, now); err != nil {
					return err
				}
				report.ExercisesAdded++
				continue
			}

			merged := mergeExerciseStatus(existing, incoming)
			if merged == existing {
				report.ExercisesSkipped++
				continue
			}
			if err := upsertExerciseTx(ctx, tx, name, merged, now); err != nil {
				return err
			}
			report.ExercisesUpdated++
		}

		anonCounts := map[string]int{}
		for i, rec := range file.AttemptLog {
			if strings.TrimSpace(rec.Exercise) == "" {
				return fmt.Errorf("import progress: attempt %d has empty exercise name", i)
			}
			if strings.TrimSpace(rec.ID) == "" {
				fp := attemptFingerprint(rec)
				occ := anonCounts[fp]
				anonCounts[fp] = occ + 1
				rec.ID = deterministicAttemptID(fp, occ)
			}

			res, err := tx.ExecContext(ctx, `
				INSERT INTO attempt_history (
					id, exercise, seed, exam_session_id,
					started_at, completed_at, duration_seconds,
					hints_used, coach_tier_used, passed,
					checks_passed, checks_total, cold_solve,
					source, recorded_at
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT(id) DO NOTHING
			`,
				rec.ID, rec.Exercise, rec.Seed, rec.ExamSessionID,
				rec.StartedAt, rec.CompletedAt, rec.DurationSeconds,
				rec.HintsUsed, rec.CoachTierUsed, boolToInt(rec.Passed),
				rec.ChecksPassed, rec.ChecksTotal, boolToInt(rec.ColdSolve),
				attemptSourceYAMLImport, now,
			)
			if err != nil {
				return fmt.Errorf("import attempt %q: %w", rec.ID, err)
			}
			affected, err := res.RowsAffected()
			if err != nil {
				return fmt.Errorf("check imported attempt %q rows affected: %w", rec.ID, err)
			}
			if affected > 0 {
				report.AttemptsAdded++
			} else {
				report.AttemptsSkipped++
			}
		}

		if _, err := tx.ExecContext(ctx, `
			INSERT INTO import_audit_log (
				source_path, source_sha256,
				exercises_added, exercises_updated, exercises_skipped,
				attempts_added, attempts_skipped, imported_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		`,
			report.SourcePath, report.SourceSHA256,
			report.ExercisesAdded, report.ExercisesUpdated, report.ExercisesSkipped,
			report.AttemptsAdded, report.AttemptsSkipped, now,
		); err != nil {
			return fmt.Errorf("record import audit log: %w", err)
		}

		return nil
	})
	if err != nil {
		return ImportReport{}, fmt.Errorf("import yaml %s into %s: %w", sourcePath, s.path, err)
	}
	return report, nil
}

// ExportYAML exports the current SQLite learner state snapshot atomically to
// yamlPath without mutating the database.
func (s *SQLiteStore) ExportYAML(ctx context.Context, yamlPath string) error {
	if IsSQLitePath(yamlPath) {
		return fmt.Errorf("choose a YAML destination, not a database: %s", yamlPath)
	}
	snapshot, err := s.LoadSnapshot(ctx)
	if err != nil {
		return err
	}
	return saveYAML(yamlPath, snapshot)
}

// ImportAuditLog returns all recorded YAML import events in chronological order.
func (s *SQLiteStore) ImportAuditLog(ctx context.Context) ([]ImportAuditRecord, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, source_path, source_sha256,
		       exercises_added, exercises_updated, exercises_skipped,
		       attempts_added, attempts_skipped, imported_at
		FROM import_audit_log
		ORDER BY id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("query import_audit_log: %w", err)
	}
	defer rows.Close()

	var result []ImportAuditRecord
	for rows.Next() {
		var rec ImportAuditRecord
		if err := rows.Scan(
			&rec.ID, &rec.SourcePath, &rec.SourceSHA256,
			&rec.ExercisesAdded, &rec.ExercisesUpdated, &rec.ExercisesSkipped,
			&rec.AttemptsAdded, &rec.AttemptsSkipped, &rec.ImportedAt,
		); err != nil {
			return nil, fmt.Errorf("scan import_audit_log: %w", err)
		}
		result = append(result, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate import_audit_log: %w", err)
	}
	return result, nil
}

// mergeExerciseStatus merges incoming YAML exercise status into existing
// SQLite state non-destructively and idempotently:
// mergeExerciseStatus(mergeExerciseStatus(a, b), b) == mergeExerciseStatus(a, b).
func mergeExerciseStatus(existing, incoming ExerciseStatus) ExerciseStatus {
	if existing == incoming {
		return existing
	}

	out := existing

	// Status never regresses to a lower lifecycle stage.
	if statusRank(incoming.Status) > statusRank(existing.Status) {
		out.Status = incoming.Status
	}

	// Keep earliest start and latest completion timestamps.
	out.StartedAt = pickEarlierTimestamp(existing.StartedAt, incoming.StartedAt)
	newCompletedAt, incomingNewerCompletion := pickLaterTimestamp(existing.CompletedAt, incoming.CompletedAt)
	out.CompletedAt = newCompletedAt

	if incomingNewerCompletion && incoming.TimeSpent != "" {
		out.TimeSpent = incoming.TimeSpent
	} else if out.TimeSpent == "" && incoming.TimeSpent != "" {
		out.TimeSpent = incoming.TimeSpent
	}

	// Preserve completed exercise hint count rather than letting an older
	// incomplete snapshot inflate HintsUsed on a cold-solved exercise.
	existingCompleted := strings.EqualFold(existing.Status, "completed")
	incomingCompleted := strings.EqualFold(incoming.Status, "completed")
	switch {
	case existingCompleted && !incomingCompleted:
		out.HintsUsed = existing.HintsUsed
	case incomingCompleted && !existingCompleted:
		out.HintsUsed = incoming.HintsUsed
	case incoming.HintsUsed > existing.HintsUsed:
		out.HintsUsed = incoming.HintsUsed
	}

	if incoming.Resets > existing.Resets {
		out.Resets = incoming.Resets
	}
	if incoming.Score > existing.Score {
		out.Score = incoming.Score
	}

	// Skill-memory fields move monotonically forward as a coherent tuple,
	// filling any unset secondary fields non-destructively.
	if skillStrictlyAhead(incoming, existing) {
		out.Attempts = incoming.Attempts
		out.ColdPasses = incoming.ColdPasses
		out.LastAttemptAt = incoming.LastAttemptAt
		out.StabilityDays = incoming.StabilityDays
		if incoming.MedianColdSeconds > 0 {
			out.MedianColdSeconds = incoming.MedianColdSeconds
		}
		if incoming.NextReviewAt != "" {
			out.NextReviewAt = incoming.NextReviewAt
		}
		if incoming.Readiness != "" {
			out.Readiness = incoming.Readiness
		}
	} else {
		if out.MedianColdSeconds == 0 && incoming.MedianColdSeconds > 0 {
			out.MedianColdSeconds = incoming.MedianColdSeconds
		}
		if out.NextReviewAt == "" && incoming.NextReviewAt != "" {
			out.NextReviewAt = incoming.NextReviewAt
		}
		if out.Readiness == "" && incoming.Readiness != "" {
			out.Readiness = incoming.Readiness
		}
	}

	return out
}

func statusRank(status string) int {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "":
		return 0
	case "not_started":
		return 1
	case "stopped":
		return 2
	case "started":
		return 3
	case "in_progress":
		return 4
	case "completed":
		return 5
	default:
		return 3
	}
}

func pickEarlierTimestamp(existing, incoming string) string {
	if existing == "" {
		return incoming
	}
	if incoming == "" {
		return existing
	}
	tExisting, errE := time.Parse(time.RFC3339, existing)
	tIncoming, errI := time.Parse(time.RFC3339, incoming)
	if errE == nil && errI == nil {
		if tIncoming.Before(tExisting) {
			return incoming
		}
		return existing
	}
	return existing
}

func pickLaterTimestamp(existing, incoming string) (string, bool) {
	if existing == "" {
		return incoming, incoming != ""
	}
	if incoming == "" {
		return existing, false
	}
	tExisting, errE := time.Parse(time.RFC3339, existing)
	tIncoming, errI := time.Parse(time.RFC3339, incoming)
	if errE == nil && errI == nil {
		if tIncoming.After(tExisting) {
			return incoming, true
		}
		return existing, false
	}
	return existing, false
}

func skillStrictlyAhead(incoming, existing ExerciseStatus) bool {
	if cmp := compareTimestamps(incoming.LastAttemptAt, existing.LastAttemptAt); cmp != 0 {
		return cmp > 0
	}
	if incoming.Attempts != existing.Attempts {
		return incoming.Attempts > existing.Attempts
	}
	if incoming.ColdPasses != existing.ColdPasses {
		return incoming.ColdPasses > existing.ColdPasses
	}
	if incoming.StabilityDays != existing.StabilityDays {
		return incoming.StabilityDays > existing.StabilityDays
	}
	return false
}

func compareTimestamps(a, b string) int {
	if a == b {
		return 0
	}
	if a == "" {
		return -1
	}
	if b == "" {
		return 1
	}
	ta, errA := time.Parse(time.RFC3339, a)
	tb, errB := time.Parse(time.RFC3339, b)
	if errA == nil && errB == nil {
		switch {
		case ta.After(tb):
			return 1
		case ta.Before(tb):
			return -1
		default:
			return 0
		}
	}
	return strings.Compare(a, b)
}

package cli

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gymctl/internal/agent"
	"gymctl/internal/progress"
	"gymctl/internal/storage"
)

func TestSummarizeAttemptsScopesToExerciseAndWindow(t *testing.T) {
	log := []progress.AttemptRecord{
		{Exercise: "ex", Passed: false, DurationSeconds: 900, HintsUsed: 2, CoachTierUsed: 3, CompletedAt: "2026-11-01T10:00:00Z"},
		{Exercise: "other", Passed: true, DurationSeconds: 10, HintsUsed: 9, CoachTierUsed: 4, ColdSolve: true},
		{Exercise: "ex", Passed: true, DurationSeconds: 600, HintsUsed: 1, CoachTierUsed: 2, CompletedAt: "2026-11-02T10:00:00Z"},
		{Exercise: "ex", Passed: true, DurationSeconds: 400, ColdSolve: true, ChecksPassed: 5, ChecksTotal: 5, Seed: 42, ExamSessionID: "exam-x", CompletedAt: "2026-11-03T10:00:00.5Z"},
	}
	tests := []struct {
		name   string
		window int
		want   agent.AttemptEvidence
	}{
		{name: "all", window: 5, want: agent.AttemptEvidence{Exercise: "ex", Window: 5, Attempts: 3, Passes: 2, ColdSolves: 1, LastPassed: true, LastDurationSeconds: 400, LastChecksPassed: 5, LastChecksTotal: 5, FastestPassSeconds: 400, HintsUsed: 3, MaxCoachTier: 3}},
		{name: "window", window: 1, want: agent.AttemptEvidence{Exercise: "ex", Window: 1, Attempts: 1, Passes: 1, ColdSolves: 1, LastPassed: true, LastDurationSeconds: 400, LastChecksPassed: 5, LastChecksTotal: 5, FastestPassSeconds: 400}},
		{name: "none", window: 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ex := "ex"
			if tt.name == "none" {
				ex = "missing"
				tt.want = agent.AttemptEvidence{Exercise: ex, Window: 5}
			}
			got := summarizeAttempts(ex, log, tt.window)
			if got.Attempts > 0 && got.LastAttemptAt.IsZero() {
				t.Errorf("last attempt time not parsed")
			}
			got.LastAttemptAt = tt.want.LastAttemptAt
			if *got != tt.want {
				t.Fatalf("got %+v\nwant %+v", *got, tt.want)
			}
			text := agent.FormatAttemptEvidence(got)
			for _, leak := range []string{"42", "exam-x", "other"} {
				if strings.Contains(text, leak) {
					t.Errorf("evidence leaks %q:\n%s", leak, text)
				}
			}
		})
	}
}

func TestLoadCoachEvidenceReadsLearnerFileOnly(t *testing.T) {
	dir := coachTestGymDir(t)
	prev := progressFile
	t.Cleanup(func() { progressFile = prev })
	progressFile = filepath.Join(dir, "progress.yaml")

	ev, err := loadCoachEvidence(t.Context(), "ex")
	if err != nil || ev.Attempts != 0 {
		t.Fatalf("missing learner file: ev=%+v err=%v", ev, err)
	}
	if _, err := os.Stat(progressFile); !os.IsNotExist(err) {
		t.Fatalf("evidence must not create the learner file: %v", err)
	}
}

func TestLoadCoachEvidenceLeavesSQLiteUntouched(t *testing.T) {
	dir := coachTestGymDir(t)
	prev := progressFile
	t.Cleanup(func() { progressFile = prev })
	progressFile = filepath.Join(dir, "progress.db")

	seed := &progress.File{
		Version:   progress.CurrentVersion,
		Exercises: map[string]progress.ExerciseStatus{},
		AttemptLog: []progress.AttemptRecord{{
			ID: "att-1", Exercise: "ex", Passed: true, DurationSeconds: 300,
			StartedAt: "2026-11-01T10:00:00Z", CompletedAt: "2026-11-01T10:05:00Z",
		}},
	}
	if err := progress.Save(progressFile, seed); err != nil {
		t.Fatalf("seed learner db: %v", err)
	}
	// Downgrade to schema v1 so any implicit migration would be visible.
	db, err := sql.Open("sqlite", progressFile)
	if err != nil {
		t.Fatalf("open learner db: %v", err)
	}
	defer db.Close()
	ctx := context.Background()
	for _, stmt := range []string{`DROP TABLE arcade_runs`, `DROP TABLE import_audit_log`, `DELETE FROM schema_migrations WHERE version >= 2`} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("downgrade learner db: %v", err)
		}
	}

	ev, err := loadCoachEvidence(t.Context(), "ex")
	if err != nil || ev.Attempts != 1 || ev.Passes != 1 {
		t.Fatalf("sqlite evidence: ev=%+v err=%v", ev, err)
	}
	if version, err := storage.SchemaVersion(ctx, db); err != nil || version != 1 {
		t.Fatalf("loading coach evidence migrated the learner db: version=%d err=%v", version, err)
	}
}

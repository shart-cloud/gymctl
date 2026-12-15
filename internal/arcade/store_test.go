package arcade

import (
	"os"
	"path/filepath"
	"testing"

	"gymctl/internal/progress"
)

func TestRecordRunInSQLiteCopiesYAMLRunsOnce(t *testing.T) {
	gymDir := t.TempDir()
	dbPath := filepath.Join(gymDir, "progress.db")
	// One run with an ID and one old run saved without one.
	legacy := &File{Version: CurrentVersion, Runs: []RunRecord{
		{ID: "yaml-1", Activity: ActivitySeamSweep, CompletedAt: "2026-12-01T10:00:00Z", Score: 900, PacketsCleared: 1},
		{Activity: ActivityFields, CompletedAt: "2026-12-02T10:00:00Z", Score: 400, FieldsCorrect: 2, FieldsAnswered: 3},
	}}
	if err := Save(gymDir, legacy); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(Path(gymDir))

	// Before anything is written, the database does not exist and the
	// YAML runs are still shown.
	if f, err := LoadRuns(gymDir, dbPath); err != nil || len(f.Runs) != 2 {
		t.Fatalf("LoadRuns before first write = %+v, %v", f, err)
	}
	if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
		t.Fatal("LoadRuns created the learner database")
	}

	run := RunRecord{ID: "new-1", Activity: "hex", CompletedAt: "2026-12-03T10:00:00Z", Score: 2500, PacketsCleared: 3}
	for range 2 {
		if err := RecordRunIn(gymDir, dbPath, run); err != nil {
			t.Fatalf("RecordRunIn: %v", err)
		}
	}

	stored, ok, err := progress.PreviewArcadeRuns(dbPath)
	if err != nil || !ok || len(stored) != 3 {
		t.Fatalf("database holds %d runs (ok=%v err=%v); want the 2 YAML runs plus the new one", len(stored), ok, err)
	}
	f, err := LoadRuns(gymDir, dbPath)
	if err != nil || len(f.Runs) != 3 {
		t.Fatalf("LoadRuns = %d runs, %v; want 3 with no duplicates", len(f.Runs), err)
	}
	if f.Runs[2].ID != "new-1" || f.Runs[2].Activity != ActivitySeamSweep {
		t.Fatalf("newest run = %+v; want new-1 with a canonical activity", f.Runs[2])
	}
	if after, _ := os.ReadFile(Path(gymDir)); string(after) != string(before) {
		t.Fatal("recording to SQLite modified arcade.yaml")
	}

	report, err := LoadProgress(gymDir, ProgressOptions{LearnerState: dbPath})
	if err != nil || report.TotalRuns != 3 || report.Bests.BestScore != 2500 {
		t.Fatalf("progress = %+v, %v; want 3 runs, best 2500", report, err)
	}
	if n, err := ImportYAMLRuns(gymDir, dbPath); err != nil || n != 0 {
		t.Fatalf("re-importing YAML runs added %d (err %v); want 0", n, err)
	}
	snap, err := progress.Preview(dbPath)
	if err != nil || len(snap.Exercises) != 0 || len(snap.AttemptLog) != 0 {
		t.Fatalf("arcade runs leaked into learner history: %+v, %v", snap, err)
	}
}

func TestRecordRunInYAMLLeavesDatabaseAlone(t *testing.T) {
	gymDir := t.TempDir()
	yamlState := filepath.Join(gymDir, "progress.yaml")
	if err := RecordRunIn(gymDir, yamlState, RunRecord{ID: "r1", Score: 100, PacketsCleared: 1}); err != nil {
		t.Fatal(err)
	}
	f, err := LoadRuns(gymDir, yamlState)
	if err != nil || len(f.Runs) != 1 {
		t.Fatalf("LoadRuns = %+v, %v", f, err)
	}
	if _, err := os.Stat(filepath.Join(gymDir, "progress.db")); !os.IsNotExist(err) {
		t.Fatal("YAML learner state must not create a database")
	}
	if got := Location(yamlState); got != "~/.gym/arcade.yaml" {
		t.Fatalf("Location(yaml) = %q", got)
	}
	if got := Location("/x/progress.db"); got != "/x/progress.db" {
		t.Fatalf("Location(db) = %q", got)
	}
}

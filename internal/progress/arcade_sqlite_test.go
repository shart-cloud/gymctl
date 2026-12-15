package progress

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"gymctl/internal/storage"
)

func TestPreviewArcadeRunsMissingDatabaseCreatesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "progress.db")
	runs, ok, err := PreviewArcadeRuns(path)
	if err != nil || ok || len(runs) != 0 {
		t.Fatalf("PreviewArcadeRuns = %v, %v, %v; want nothing", runs, ok, err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatalf("preview created %s", filepath.Dir(path))
	}
}

func TestAddArcadeRunsSkipsKnownIDsAndStaysOutOfSnapshots(t *testing.T) {
	path := filepath.Join(t.TempDir(), "progress.db")
	first := []ArcadeRun{
		{ID: "b", CompletedAt: "2026-12-02T10:00:00Z", Record: []byte(`{"id":"b"}`)},
		{ID: "a", CompletedAt: "2026-12-01T10:00:00Z", Record: []byte(`{"id":"a"}`)},
	}
	if n, err := AddArcadeRuns(path, first); err != nil || n != 2 {
		t.Fatalf("first add = %d, %v; want 2", n, err)
	}
	again := append(first, ArcadeRun{ID: "c", CompletedAt: "2026-12-03T10:00:00Z", Record: []byte(`{"id":"c"}`)})
	if n, err := AddArcadeRuns(path, again); err != nil || n != 1 {
		t.Fatalf("second add = %d, %v; want 1", n, err)
	}
	if _, err := AddArcadeRuns(path, []ArcadeRun{{Record: []byte(`{}`)}}); err == nil {
		t.Fatal("a run without an ID must be refused")
	}

	runs, ok, err := PreviewArcadeRuns(path)
	if err != nil || !ok {
		t.Fatalf("PreviewArcadeRuns: ok=%v err=%v", ok, err)
	}
	var ids []string
	for _, r := range runs {
		ids = append(ids, r.ID)
	}
	if got := len(ids); got != 3 || ids[0] != "a" || ids[1] != "b" || ids[2] != "c" {
		t.Fatalf("runs in completion order = %v; want [a b c]", ids)
	}

	snap, err := Preview(path)
	if err != nil {
		t.Fatalf("Preview: %v", err)
	}
	if len(snap.Exercises) != 0 || len(snap.AttemptLog) != 0 {
		t.Fatalf("arcade runs leaked into learner history: %+v", snap)
	}
}

func TestPreviewArcadeRunsLeavesOlderSchemaAlone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "progress.db")
	if err := Save(path, &File{Version: CurrentVersion, Exercises: map[string]ExerciseStatus{}}); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	for _, stmt := range []string{`DROP TABLE arcade_runs`, `DELETE FROM schema_migrations WHERE version = 3`} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("downgrade: %v", err)
		}
	}

	runs, ok, err := PreviewArcadeRuns(path)
	if err != nil || ok || len(runs) != 0 {
		t.Fatalf("PreviewArcadeRuns on v2 = %v, %v, %v; want nothing", runs, ok, err)
	}
	if v, err := storage.SchemaVersion(ctx, db); err != nil || v != 2 {
		t.Fatalf("preview migrated the database: version=%d err=%v", v, err)
	}

	if n, err := AddArcadeRuns(path, []ArcadeRun{{ID: "a", Record: []byte(`{}`)}}); err != nil || n != 1 {
		t.Fatalf("AddArcadeRuns on v2 = %d, %v", n, err)
	}
	if v, err := storage.SchemaVersion(ctx, db); err != nil || v != CurrentSchemaVersion {
		t.Fatalf("writing a run should migrate to v%d: version=%d err=%v", CurrentSchemaVersion, v, err)
	}
}

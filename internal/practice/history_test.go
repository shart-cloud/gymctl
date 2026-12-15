package practice

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func saveArchivedSession(t *testing.T, gymDir, id string, startedAt time.Time, status string) *Session {
	t.Helper()
	s := &Session{
		Version:      SchemaVersion,
		ID:           id,
		Target:       "gx-ia",
		Minutes:      20,
		ProgressFile: filepath.Join(gymDir, "progress.yaml"),
		Status:       status,
		StartedAt:    startedAt.UTC().Format(time.RFC3339),
		EndedAt:      startedAt.Add(10 * time.Minute).UTC().Format(time.RFC3339),
		Items:        []Item{{Exercise: "ex-1", EstimatedMinutes: 10, LaunchedAt: startedAt.UTC().Format(time.RFC3339)}},
	}
	if err := Save(gymDir, s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestListHistoryEmptyAndMissing(t *testing.T) {
	gym := t.TempDir()
	got, err := ListHistory(gym, 10)
	if err != nil || len(got) != 0 {
		t.Fatalf("missing history dir: got %v, err %v", got, err)
	}
	if err := os.MkdirAll(HistoryDir(gym), 0o755); err != nil {
		t.Fatal(err)
	}
	// Non-yaml, hidden temp files, and subdirectories are ignored.
	if err := os.WriteFile(filepath.Join(HistoryDir(gym), ".session-tmp.yaml"), []byte("version: 99\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(HistoryDir(gym), "notes.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(HistoryDir(gym), "subdir.yaml"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err = ListHistory(gym, 10)
	if err != nil || len(got) != 0 {
		t.Fatalf("ignored entries: got %v, err %v", got, err)
	}
}

func TestListHistoryOrderingAndLimit(t *testing.T) {
	gym := t.TempDir()
	base := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)

	saveArchivedSession(t, gym, "sess-oldest", base, StatusCompleted)
	saveArchivedSession(t, gym, "sess-newest", base.Add(48*time.Hour), StatusEnded)
	saveArchivedSession(t, gym, "sess-middle", base.Add(24*time.Hour), StatusCompleted)

	all, err := ListHistory(gym, 0)
	if err != nil {
		t.Fatalf("ListHistory(0): %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("len = %d, want 3", len(all))
	}
	wantOrder := []string{"sess-newest", "sess-middle", "sess-oldest"}
	for i, want := range wantOrder {
		if all[i].ID != want {
			t.Fatalf("all[%d].ID = %q, want %q", i, all[i].ID, want)
		}
	}

	limited, err := ListHistory(gym, 2)
	if err != nil {
		t.Fatalf("ListHistory(2): %v", err)
	}
	if len(limited) != 2 || limited[0].ID != "sess-newest" || limited[1].ID != "sess-middle" {
		t.Fatalf("limited = %+v", limited)
	}
}

func TestListHistoryRejectsUnsupportedVersion(t *testing.T) {
	gym := t.TempDir()
	if err := os.MkdirAll(HistoryDir(gym), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(HistoryPath(gym, "future"), []byte("version: 99\nid: future\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ListHistory(gym, 10); err == nil {
		t.Fatal("expected error for unsupported schema version")
	}
}

func TestLoadCurrentOrLatest(t *testing.T) {
	gym := t.TempDir()
	if _, err := LoadCurrentOrLatest(gym); !errors.Is(err, ErrNoSession) {
		t.Fatalf("empty dir = %v, want ErrNoSession", err)
	}

	base := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	saveArchivedSession(t, gym, "practice-20261212-090000.000", base, StatusCompleted)
	got, err := LoadCurrentOrLatest(gym)
	if err != nil || got.ID != "practice-20261212-090000.000" {
		t.Fatalf("latest fallback = %+v, %v", got, err)
	}

	active, err := New(Options{Target: "cka", Minutes: 20, ProgressFile: filepath.Join(gym, "p.db")}, []Item{{Exercise: "ex-a"}}, base.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(gym, active); err != nil {
		t.Fatal(err)
	}
	got, err = LoadCurrentOrLatest(gym)
	if err != nil || got.ID != active.ID {
		t.Fatalf("active precedence = %+v, %v", got, err)
	}

	// Corrupt active session must return an error instead of falling back to history.
	if err := os.WriteFile(ActivePath(gym), []byte("version: 99\nid: bad\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadCurrentOrLatest(gym); err == nil || errors.Is(err, ErrNoSession) {
		t.Fatalf("corrupt active session = %v, want parse/version error", err)
	}
}

func TestLoadByID(t *testing.T) {
	gym := t.TempDir()
	base := time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)
	saveArchivedSession(t, gym, "practice-20261213-090000.000", base, StatusCompleted)

	active, err := New(Options{Target: "cka", Minutes: 15, ProgressFile: filepath.Join(gym, "p.yaml")}, []Item{{Exercise: "ex-a"}}, base.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(gym, active); err != nil {
		t.Fatal(err)
	}

	got, err := LoadByID(gym, active.ID)
	if err != nil || got.ID != active.ID {
		t.Fatalf("LoadByID(active) = %+v, %v", got, err)
	}
	got, err = LoadByID(gym, "practice-20261213-090000.000")
	if err != nil || got.Status != StatusCompleted {
		t.Fatalf("LoadByID(history) = %+v, %v", got, err)
	}
	if _, err := LoadByID(gym, "missing-id"); !errors.Is(err, ErrNoSession) {
		t.Fatalf("LoadByID(missing) = %v, want ErrNoSession", err)
	}
	for _, bad := range []string{"", ".", "..", "../session", "a/b", `a\b`, ".hidden"} {
		if _, err := LoadByID(gym, bad); err == nil || errors.Is(err, ErrNoSession) {
			t.Fatalf("LoadByID(%q) = %v, want validation error", bad, err)
		}
	}
}

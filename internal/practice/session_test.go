package practice

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gymctl/internal/progress"
)

var t0 = time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)

func stamp(d time.Duration) string { return t0.Add(d).Format(time.RFC3339) }

func newTestSession(t *testing.T) *Session {
	t.Helper()
	s, err := New(Options{Target: "gx-ia", Minutes: 30, Profile: "evening", ProgressFile: "/tmp/p.db", Cockpit: true},
		[]Item{{Exercise: "a", EstimatedMinutes: 10}, {Exercise: "b", EstimatedMinutes: 15}}, t0)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func pass(name string, at time.Duration, exam string) progress.AttemptRecord {
	return progress.AttemptRecord{Exercise: name, CompletedAt: stamp(at), Passed: true, ColdSolve: true, DurationSeconds: 300, ExamSessionID: exam}
}

func TestNewRejectsIncompleteInput(t *testing.T) {
	if _, err := New(Options{ProgressFile: "p"}, nil, t0); err == nil {
		t.Fatal("empty plan accepted")
	}
	if _, err := New(Options{}, []Item{{Exercise: "a"}}, t0); err == nil {
		t.Fatal("missing progress file accepted")
	}
}

func TestSaveLoadRoundTripAndArchive(t *testing.T) {
	gym := t.TempDir()
	if _, err := Load(gym); !errors.Is(err, ErrNoSession) {
		t.Fatalf("Load on empty dir = %v, want ErrNoSession", err)
	}
	s := newTestSession(t)
	if err := s.MarkLaunched(t0); err != nil {
		t.Fatal(err)
	}
	if err := Save(gym, s); err != nil {
		t.Fatal(err)
	}
	got, err := Load(gym)
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != SchemaVersion || got.Profile != "evening" || got.ProgressFile != "/tmp/p.db" || !got.Cockpit || got.Items[0].LaunchedAt != stamp(0) {
		t.Fatalf("round trip lost fields: %+v", got)
	}
	leftovers, _ := filepath.Glob(filepath.Join(gym, DirName, ".session-*"))
	if len(leftovers) != 0 {
		t.Fatalf("temp files left behind: %v", leftovers)
	}

	if err := got.End(t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := Save(gym, got); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(gym); !errors.Is(err, ErrNoSession) {
		t.Fatalf("active cursor still present after end: %v", err)
	}
	hist, err := LatestHistory(gym)
	if err != nil || hist.ID != s.ID || hist.Status != StatusEnded {
		t.Fatalf("LatestHistory = %+v, %v", hist, err)
	}
	if err := got.End(t0); !errors.Is(err, ErrNoSession) {
		t.Fatalf("ending twice = %v, want ErrNoSession", err)
	}
}

func TestLoadRejectsUnknownVersion(t *testing.T) {
	gym := t.TempDir()
	path := ActivePath(gym)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{"version: 99\nid: x\n", "id: x\n"} {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(gym); err == nil || errors.Is(err, ErrNoSession) {
			t.Fatalf("Load(%q) = %v, want version error", body, err)
		}
	}
}

func TestMarkLaunchedKeepsFirstStamp(t *testing.T) {
	s := newTestSession(t)
	_ = s.MarkLaunched(t0)
	_ = s.MarkLaunched(t0.Add(time.Hour))
	if s.Items[0].LaunchedAt != stamp(0) {
		t.Fatalf("relaunch moved stamp to %s", s.Items[0].LaunchedAt)
	}
}

func TestRepeatWithinOneSecond(t *testing.T) {
	s := &Session{Status: StatusActive, Items: []Item{{Exercise: "a"}}}
	if err := s.MarkLaunched(t0.Add(200 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	file := &progress.File{AttemptLog: []progress.AttemptRecord{pass("a", 0, "")}}
	if _, ok := Verify(s.Items[0], file); ok {
		t.Fatal("credited an earlier pass from the same second")
	}
	rec := pass("a", 0, "")
	rec.CompletedAt = t0.Add(400 * time.Millisecond).Format(time.RFC3339Nano)
	file.AttemptLog = append(file.AttemptLog, rec)
	if _, err := Advance(s, file, t0.Add(500*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if sum := Summarize(s, file); sum.Passed != 1 || sum.Items[0].CompletedAt != rec.CompletedAt {
		t.Fatalf("wrong archived pass: %+v", sum)
	}
}

func TestVerify(t *testing.T) {
	launched := Item{Exercise: "a", LaunchedAt: stamp(0)}
	for _, tc := range []struct {
		name string
		item Item
		file *progress.File
		want bool
	}{
		{"not launched", Item{Exercise: "a"}, &progress.File{AttemptLog: []progress.AttemptRecord{pass("a", time.Minute, "")}}, false},
		{"pass after launch", launched, &progress.File{AttemptLog: []progress.AttemptRecord{pass("a", time.Minute, "")}}, true},
		{"pass in same second", launched, &progress.File{AttemptLog: []progress.AttemptRecord{pass("a", 0, "")}}, true},
		{"pass before launch", launched, &progress.File{AttemptLog: []progress.AttemptRecord{pass("a", -time.Minute, "")}}, false},
		{"other exercise", launched, &progress.File{AttemptLog: []progress.AttemptRecord{pass("b", time.Minute, "")}}, false},
		{"exam attempt", launched, &progress.File{AttemptLog: []progress.AttemptRecord{pass("a", time.Minute, "exam-1")}}, false},
		{"failed attempt", launched, &progress.File{AttemptLog: []progress.AttemptRecord{{Exercise: "a", CompletedAt: stamp(time.Minute)}}}, false},
		{"after advance", Item{Exercise: "a", LaunchedAt: stamp(0), AdvancedAt: stamp(time.Minute)}, &progress.File{AttemptLog: []progress.AttemptRecord{pass("a", time.Hour, "")}}, false},
		{"exam must not fall back to status", launched, &progress.File{AttemptLog: []progress.AttemptRecord{pass("a", time.Minute, "exam-1")}, Exercises: map[string]progress.ExerciseStatus{"a": {Status: "completed", CompletedAt: stamp(time.Minute)}}}, false},
		{"status fallback", launched, &progress.File{Exercises: map[string]progress.ExerciseStatus{"a": {Status: "completed", CompletedAt: stamp(time.Minute)}}}, true},
		{"stale status", launched, &progress.File{Exercises: map[string]progress.ExerciseStatus{"a": {Status: "completed", CompletedAt: stamp(-time.Hour)}}}, false},
		{"nil file", launched, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, got := Verify(tc.item, tc.file); got != tc.want {
				t.Fatalf("Verify = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAdvanceRequiresVerifiedCompletion(t *testing.T) {
	s := newTestSession(t)
	file := &progress.File{}
	if _, err := Advance(s, file, t0); err == nil {
		t.Fatal("advanced an item that was never launched")
	}
	_ = s.MarkLaunched(t0)
	if _, err := Advance(s, file, t0.Add(time.Minute)); err == nil {
		t.Fatal("advanced without a passing attempt")
	}
	if s.Cursor != 0 || s.Items[0].AdvancedAt != "" {
		t.Fatalf("failed advance mutated session: %+v", s)
	}

	file.AttemptLog = append(file.AttemptLog, pass("a", 2*time.Minute, ""))
	done, err := Advance(s, file, t0.Add(3*time.Minute))
	if err != nil || done || s.Cursor != 1 || s.Items[0].AdvancedAt != stamp(3*time.Minute) {
		t.Fatalf("Advance = %v, %v; cursor %d", done, err, s.Cursor)
	}

	_ = s.MarkLaunched(t0.Add(4 * time.Minute))
	file.AttemptLog = append(file.AttemptLog, pass("b", 5*time.Minute, ""))
	done, err = Advance(s, file, t0.Add(6*time.Minute))
	if err != nil || !done || s.Status != StatusCompleted || s.EndedAt != stamp(6*time.Minute) {
		t.Fatalf("final Advance = %v, %v; %+v", done, err, s)
	}
	if _, err := Advance(s, file, t0); !errors.Is(err, ErrNoSession) {
		t.Fatalf("advance after completion = %v", err)
	}
}

func TestSummarize(t *testing.T) {
	s := newTestSession(t)
	_ = s.MarkLaunched(t0)
	file := &progress.File{AttemptLog: []progress.AttemptRecord{pass("a", time.Minute, "")}}

	sum := Summarize(s, file)
	if sum.Passed != 1 || sum.ColdSolves != 1 || sum.ActiveSeconds != 300 || !sum.CurrentVerified || sum.NextExercise != "a" {
		t.Fatalf("summary = %+v", sum)
	}
	if sum.Items[0].State != ResultPassed || sum.Items[1].State != ResultPending || sum.RemainingMinutes != 15 {
		t.Fatalf("item states = %+v, remaining %d", sum.Items, sum.RemainingMinutes)
	}

	if _, err := Advance(s, file, t0.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	_ = s.MarkLaunched(t0.Add(2 * time.Minute))
	if got := Summarize(s, file).Items[1].State; got != ResultOpen {
		t.Fatalf("launched item state = %s, want open", got)
	}
	_ = s.End(t0.Add(time.Hour))
	file.AttemptLog = append(file.AttemptLog, pass(s.Items[1].Exercise, 2*time.Hour, ""))
	sum = Summarize(s, file)
	if sum.Items[1].State != ResultSkipped || sum.NextExercise != "" || sum.RemainingMinutes != 0 {
		t.Fatalf("ended summary = %+v", sum)
	}
}

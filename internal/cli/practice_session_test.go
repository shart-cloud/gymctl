package cli

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"gymctl/internal/practice"
	"gymctl/internal/progress"
	"gymctl/internal/scenario"
)

type launchCall struct {
	exercise string
	profile  string
	cockpit  bool
	progress string
}

type practiceHarness struct {
	t        *testing.T
	gymDir   string
	progress string
	now      time.Time
	launches []launchCall
}

func newPracticeHarness(t *testing.T) *practiceHarness {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	h := &practiceHarness{
		t:        t,
		gymDir:   filepath.Join(home, ".gym"),
		progress: filepath.Join(home, "state", "progress.yaml"),
		now:      time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC),
	}

	tasks := filepath.Join(home, "tasks")
	for i, name := range []string{"practice-alpha", "practice-beta"} {
		dir := filepath.Join(tasks, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		spec := fmt.Sprintf(`apiVersion: gym.jerry.io/v1
kind: Exercise
metadata:
  name: %s
  title: %s
  track: zz-practice
  order: %d
spec:
  difficulty: beginner
  estimatedTime: 10m
  points: 10
  description: test exercise
  environment:
    type: local
  checks:
    - name: ok
      type: script
      script: "true"
  hints:
    - cost: 0
      content: hint
`, name, name, i+1)
		if err := os.WriteFile(filepath.Join(dir, "task.yaml"), []byte(spec), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	prevTasks, prevProgress, prevNow, prevLaunch, prevFormat, prevCockpit := tasksDir, progressFile, practiceNow, practiceLauncher, outputFormat, cockpitAvailable
	t.Cleanup(func() {
		tasksDir, progressFile, practiceNow, practiceLauncher, outputFormat, cockpitAvailable = prevTasks, prevProgress, prevNow, prevLaunch, prevFormat, prevCockpit
	})
	cockpitAvailable = func() bool { return false }
	tasksDir = tasks
	progressFile = h.progress
	outputFormat = "table"
	practiceNow = func() time.Time { return h.now }
	practiceLauncher = func(cmd *cobra.Command, entry *scenario.CatalogEntry, profile string, cockpit bool, _ localWorkspaceOptions) error {
		h.launches = append(h.launches, launchCall{entry.Exercise.Metadata.Name, profile, cockpit, progressFile})
		return nil
	}
	return h
}

// run executes a command with a local --progress-file flag standing in for
// the root persistent flag.
func (h *practiceHarness) run(cmd *cobra.Command, args ...string) (string, error) {
	h.t.Helper()
	cmd.Flags().StringVar(&progressFile, "progress-file", progressFile, "")
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func (h *practiceHarness) pass(exercise string) {
	h.t.Helper()
	file, err := progress.Load(h.progress)
	if err != nil {
		h.t.Fatal(err)
	}
	progress.RecordAttempt(file, progress.AttemptRecord{
		Exercise:        exercise,
		CompletedAt:     h.now.Format(time.RFC3339),
		DurationSeconds: 240,
		Passed:          true,
	}, 600)
	if err := progress.Save(h.progress, file); err != nil {
		h.t.Fatal(err)
	}
}

func (h *practiceHarness) session() *practice.Session {
	h.t.Helper()
	s, err := practice.Load(h.gymDir)
	if err != nil {
		h.t.Fatal(err)
	}
	return s
}

func TestPracticePlanIsReadOnly(t *testing.T) {
	h := newPracticeHarness(t)
	out, err := h.run(newDrillCmd(), "20m", "zz-practice", "--plan")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "practice-alpha") {
		t.Fatalf("plan output missing exercise:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(h.gymDir, practice.DirName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("--plan wrote session state: %v", err)
	}
	if len(h.launches) != 0 {
		t.Fatalf("--plan launched %v", h.launches)
	}
}

func TestNextFollowsSavedPracticeDatabase(t *testing.T) {
	h := newPracticeHarness(t)
	h.progress = filepath.Join(t.TempDir(), "personal.db")
	if _, err := h.run(newDrillCmd(), "20m", "zz-practice", "--progress-file", h.progress); err != nil {
		t.Fatal(err)
	}
	progressFile = ""
	if out, err := h.run(newNextCmd()); err != nil || !strings.Contains(out, "gymctl resume") {
		t.Fatalf("before pass: %v %s", err, out)
	}
	h.pass(h.session().Items[0].Exercise)
	if out, err := h.run(newNextCmd()); err != nil || !strings.Contains(out, "gymctl practice --next") {
		t.Fatalf("after pass: %v %s", err, out)
	}
}

func TestPracticeSessionLifecycle(t *testing.T) {
	h := newPracticeHarness(t)

	// Start through the legacy alias's command with cockpit and a profile-free run.
	if _, err := h.run(newDrillCmd(), "20m", "zz-practice", "--cockpit"); err != nil {
		t.Fatal(err)
	}
	s := h.session()
	if len(s.Items) != 2 || s.Cursor != 0 || !s.Cockpit || s.ProgressFile != h.progress || s.Items[0].LaunchedAt == "" {
		t.Fatalf("new session = %+v", s)
	}
	if len(h.launches) != 1 || h.launches[0] != (launchCall{s.Items[0].Exercise, "", true, h.progress}) {
		t.Fatalf("launches = %+v", h.launches)
	}
	first := s.Items[0].Exercise

	// An unfinished session is never replaced.
	h.now = h.now.Add(time.Minute)
	if _, err := h.run(newDrillCmd(), "20m", "zz-practice"); err == nil || !strings.Contains(err.Error(), "unfinished") {
		t.Fatalf("second practice = %v, want unfinished error", err)
	}
	if h.session().ID != s.ID {
		t.Fatal("unfinished session was replaced")
	}

	// Advancing requires a verified pass.
	if _, err := h.run(newDrillCmd(), "--next"); err == nil || !strings.Contains(err.Error(), "not verified") {
		t.Fatalf("--next before pass = %v", err)
	}

	// Resume from a fresh process: progress path and launch mode come from the session.
	progressFile = ""
	h.now = h.now.Add(time.Minute)
	if _, err := h.run(newResumeCmd()); err != nil {
		t.Fatal(err)
	}
	if got := h.launches[len(h.launches)-1]; got != (launchCall{first, "", true, h.progress}) {
		t.Fatalf("resume launch = %+v", got)
	}
	if h.session().Items[0].LaunchedAt != s.Items[0].LaunchedAt {
		t.Fatal("resume moved the launch stamp")
	}

	// Resume rejects a different learner-state file.
	if _, err := h.run(newResumeCmd(), "--progress-file", filepath.Join(t.TempDir(), "other.db")); err == nil {
		t.Fatal("resume accepted a different progress file")
	}

	h.pass(first)
	if _, err := h.run(newResumeCmd()); err == nil || !strings.Contains(err.Error(), "already verified") {
		t.Fatalf("resume after pass = %v", err)
	}
	summary, err := h.run(newDrillCmd(), "--summary")
	if err != nil || !strings.Contains(summary, "Passed 1/2") || !strings.Contains(summary, "--next") {
		t.Fatalf("summary = %v\n%s", err, summary)
	}

	h.now = h.now.Add(time.Minute)
	launches := len(h.launches)
	if _, err := h.run(newDrillCmd(), "--next", "--cockpit=false"); err != nil {
		t.Fatal(err)
	}
	s = h.session()
	if s.Cursor != 1 || len(h.launches) != launches+1 || h.launches[launches].cockpit {
		t.Fatalf("after --next: cursor %d launches %+v", s.Cursor, h.launches)
	}
	if !s.Cockpit {
		t.Fatal("one-off --cockpit=false changed the saved launch mode")
	}

	h.now = h.now.Add(time.Minute)
	h.pass(s.Items[1].Exercise)
	h.now = h.now.Add(time.Minute)
	out, err := h.run(newDrillCmd(), "--next")
	if err != nil || !strings.Contains(out, "completed") || !strings.Contains(out, "Passed 2/2") {
		t.Fatalf("final --next = %v\n%s", err, out)
	}
	if _, err := practice.Load(h.gymDir); !errors.Is(err, practice.ErrNoSession) {
		t.Fatalf("completed session still active: %v", err)
	}

	// Summary falls back to history; JSON output is machine readable.
	outputFormat = "json"
	out, err = h.run(newDrillCmd(), "--summary")
	if err != nil || !strings.Contains(out, `"status":"completed"`) || !strings.Contains(out, `"passed":2`) {
		t.Fatalf("json summary = %v\n%s", err, out)
	}
	outputFormat = "table"

	if _, err := h.run(newResumeCmd()); !errors.Is(err, practice.ErrNoSession) {
		t.Fatalf("resume without session = %v", err)
	}
}

func TestPracticeEndThenStartNew(t *testing.T) {
	h := newPracticeHarness(t)
	if _, err := h.run(newDrillCmd(), "20m", "zz-practice", "--cockpit=false"); err != nil {
		t.Fatal(err)
	}
	old := h.session().ID
	h.now = h.now.Add(time.Second)
	out, err := h.run(newDrillCmd(), "--end")
	if err != nil || !strings.Contains(out, "ended") || !strings.Contains(out, "skipped") {
		t.Fatalf("--end = %v\n%s", err, out)
	}
	if _, err := practice.LoadHistory(h.gymDir, old); err != nil {
		t.Fatalf("ended session not archived: %v", err)
	}
	if _, err := h.run(newDrillCmd(), "20m", "zz-practice"); err != nil {
		t.Fatalf("new session after --end: %v", err)
	}
	if h.session().ID == old {
		t.Fatal("new session reused the old ID")
	}
}

func TestPracticeSessionFlagValidation(t *testing.T) {
	h := newPracticeHarness(t)
	for _, args := range [][]string{
		{"--next", "20m"},
		{"--summary", "--exam", "zz-practice"},
		{"--next", "--plan"},
		{"--next", "--end"},
	} {
		if _, err := h.run(newDrillCmd(), args...); err == nil {
			t.Fatalf("%v accepted", args)
		}
	}
	if _, err := h.run(newDrillCmd(), "--next"); !errors.Is(err, practice.ErrNoSession) {
		t.Fatalf("--next without session = %v", err)
	}
}

func TestPracticeSessionProfileIsPinned(t *testing.T) {
	h := newPracticeHarness(t)
	s, err := practice.New(practice.Options{Target: "zz-practice", Profile: "evening", ProgressFile: h.progress},
		[]practice.Item{{Exercise: "practice-alpha"}}, h.now)
	if err != nil {
		t.Fatal(err)
	}
	if err := practice.Save(h.gymDir, s); err != nil {
		t.Fatal(err)
	}
	if _, err := h.run(newResumeCmd()); err != nil {
		t.Fatal(err)
	}
	if got := h.launches[0]; got.profile != "evening" || got.cockpit {
		t.Fatalf("resume launch = %+v", got)
	}
	if _, err := h.run(newDrillCmd(), "--next", "--profile", "morning"); err == nil || !strings.Contains(err.Error(), "evening") {
		t.Fatalf("--next with other profile = %v", err)
	}
}

func TestPracticeRejectsTooShortWindow(t *testing.T) {
	h := newPracticeHarness(t)
	out, err := h.run(newDrillCmd(), "5m", "--plan")
	if err != nil || !strings.Contains(out, "gymctl practice 10m zz-practice") {
		t.Fatalf("preview: %s, %v", out, err)
	}
	_, err = h.run(newDrillCmd(), "5m")
	if err == nil || !strings.Contains(err.Error(), "gymctl practice 10m zz-practice") || len(h.launches) != 0 {
		t.Fatalf("start: %v, launches: %v", err, h.launches)
	}
	if _, err := os.Stat(practice.ActivePath(h.gymDir)); !os.IsNotExist(err) {
		t.Fatalf("unexpected active session: %v", err)
	}
}

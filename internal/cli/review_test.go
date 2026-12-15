package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"gymctl/internal/practice"
	"gymctl/internal/progress"
	"gymctl/internal/review"
	"gymctl/internal/scenario"
)

type reviewTestEnv struct {
	t      *testing.T
	home   string
	gymDir string
	now    time.Time
}

func newReviewTestEnv(t *testing.T, withCatalog bool) *reviewTestEnv {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("GYMCTL_TASKS_DIRS", "")
	t.Setenv("GYMCTL_TASKS_DIR", "")

	env := &reviewTestEnv{
		t:      t,
		home:   home,
		gymDir: filepath.Join(home, ".gym"),
		now:    time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC),
	}

	prevTasks, prevProgress, prevFormat, prevJSON, prevNow := tasksDir, progressFile, outputFormat, outputJSON, reviewNow
	t.Cleanup(func() {
		tasksDir = prevTasks
		progressFile = prevProgress
		outputFormat = prevFormat
		outputJSON = prevJSON
		reviewNow = prevNow
	})

	progressFile = filepath.Join(home, "default-unrelated.yaml")
	outputFormat = "table"
	outputJSON = false
	reviewNow = func() time.Time { return env.now }

	if withCatalog {
		tasksRoot := filepath.Join(home, "tasks")
		writeReviewCatalog(t, tasksRoot, []*scenario.Exercise{
			testExercise("ex-cold", "track-rev", 1, 1, "10m", "ready", nil, nil),
			testExercise("ex-assisted", "track-rev", 1, 2, "10m", "ready", nil, nil),
			testExercise("ex-next-up", "track-rev", 1, 3, "15m", "ready", []string{"ex-cold"}, nil),
		})
		tasksDir = tasksRoot
	} else {
		// Point to a non-existent path so resolveTasksDirectories does not pick up repo ./tasks.
		tasksDir = filepath.Join(home, "no-such-catalog")
	}

	return env
}

func writeReviewCatalog(t *testing.T, root string, exercises []*scenario.Exercise) {
	t.Helper()
	for _, ex := range exercises {
		dir := filepath.Join(root, ex.Metadata.Track, ex.Metadata.Name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		var prereqYAML string
		if len(ex.Spec.Prerequisites) > 0 {
			prereqYAML = "  prerequisites:\n"
			for _, p := range ex.Spec.Prerequisites {
				prereqYAML += "    - " + p + "\n"
			}
		}
		spec := "apiVersion: gym.jerry.io/v1\nkind: Exercise\nmetadata:\n" +
			"  name: " + ex.Metadata.Name + "\n" +
			"  title: " + ex.Metadata.Title + "\n" +
			"  track: " + ex.Metadata.Track + "\n" +
			"spec:\n" +
			"  difficulty: intermediate\n" +
			"  estimatedTime: " + ex.Spec.EstimatedTime + "\n" +
			"  implementationStatus: ready\n" +
			prereqYAML +
			"  description: test\n" +
			"  environment:\n    type: local\n" +
			"  checks:\n    - name: ok\n      type: script\n      script: \"true\"\n" +
			"  hints:\n    - cost: 10\n      content: Check the docs.\n"
		if err := os.WriteFile(filepath.Join(dir, "task.yaml"), []byte(spec), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// runReviewStandalone executes newReviewCmd under a minimal stand-in parent
// that mirrors rootCmd's persistent flags without touching root.go.
func (e *reviewTestEnv) run(args ...string) (string, error) {
	e.t.Helper()
	outputFormat = "table"
	outputJSON = false

	parent := &cobra.Command{Use: "gymctl", SilenceErrors: true, SilenceUsage: true}
	parent.PersistentFlags().StringVar(&tasksDir, "tasks-dir", tasksDir, "")
	parent.PersistentFlags().StringVar(&progressFile, "progress-file", progressFile, "")
	parent.PersistentFlags().StringVarP(&outputFormat, "output", "o", "table", "")
	parent.PersistentFlags().BoolVar(&outputJSON, "json", false, "")
	parent.AddCommand(newReviewCmd())

	var out bytes.Buffer
	parent.SetOut(&out)
	parent.SetErr(&out)
	parent.SetArgs(append([]string{"review"}, args...))
	err := parent.Execute()
	return out.String(), err
}

func (e *reviewTestEnv) stamp(d time.Duration) string {
	return e.now.Add(d).UTC().Format(time.RFC3339)
}

func TestReviewMissingStateAndNoCatalogIsReadOnly(t *testing.T) {
	env := newReviewTestEnv(t, false)

	// Text debrief when ~/.gym does not exist at all.
	out, err := env.run()
	if err != nil {
		t.Fatalf("review empty state: %v\n%s", err, out)
	}
	if !strings.Contains(out, "No practice sessions recorded yet") {
		t.Fatalf("unexpected empty output:\n%s", out)
	}

	// JSON debrief when ~/.gym does not exist at all.
	out, err = env.run("--json")
	if err != nil {
		t.Fatalf("review --json empty state: %v\n%s", err, out)
	}
	var empty review.EmptyDebrief
	if err := json.Unmarshal([]byte(out), &empty); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if empty.Found || len(empty.NextSteps) == 0 || empty.NextSteps[0].Command != "gymctl practice" {
		t.Fatalf("empty json = %+v", empty)
	}

	// History text and JSON when ~/.gym does not exist.
	out, err = env.run("--history")
	if err != nil || !strings.Contains(out, "No practice sessions recorded yet") {
		t.Fatalf("review --history empty: %v\n%s", err, out)
	}
	out, err = env.run("--history", "-o", "json")
	if err != nil {
		t.Fatalf("review --history -o json empty: %v\n%s", err, out)
	}
	var hist review.HistoryReport
	if err := json.Unmarshal([]byte(out), &hist); err != nil {
		t.Fatalf("invalid history json: %v\n%s", err, out)
	}
	if hist.TotalAvailable != 0 || hist.Sessions == nil || len(hist.Sessions) != 0 {
		t.Fatalf("history json = %+v", hist)
	}

	// Read-only guarantee: ~/.gym must NOT have been created.
	if _, err := os.Stat(env.gymDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("review created ~/.gym unexpectedly: %v", err)
	}
}

func TestReviewMissingPinnedDatabaseDoesNotCreateFile(t *testing.T) {
	env := newReviewTestEnv(t, false)
	missingDB := filepath.Join(env.home, "missing-dir", "learner.db")

	sess := &practice.Session{
		Version:      practice.SchemaVersion,
		ID:           "practice-20261214-090000.000",
		Target:       "gx-ia",
		TargetName:   "GX-IA",
		Minutes:      20,
		ProgressFile: missingDB,
		Status:       practice.StatusActive,
		StartedAt:    env.stamp(-10 * time.Minute),
		Cursor:       0,
		Items: []practice.Item{
			{Exercise: "ex-1", EstimatedMinutes: 10, LaunchedAt: env.stamp(-10 * time.Minute)},
		},
	}
	if err := practice.Save(env.gymDir, sess); err != nil {
		t.Fatal(err)
	}

	out, err := env.run()
	if err != nil {
		t.Fatalf("review missing db: %v\n%s", err, out)
	}
	for _, want := range []string{"not found", "Passed:        0/1", "not recorded", "gymctl resume"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in output:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Failures:") {
		t.Fatalf("must not fabricate failure line:\n%s", out)
	}

	outJSON, err := env.run("--json")
	if err != nil {
		t.Fatalf("review --json missing db: %v", err)
	}
	var d review.Debrief
	if err := json.Unmarshal([]byte(outJSON), &d); err != nil {
		t.Fatalf("unmarshal: %v\n%s", err, outJSON)
	}
	if !d.Found || d.LearnerStateFound || d.CatalogAvailable || d.Passed != 0 || d.RecordedFailedAttempts != 0 {
		t.Fatalf("debrief = %+v", d)
	}

	// Read-only guarantee: missing SQLite DB and its parent dir must NOT exist.
	if _, err := os.Stat(missingDB); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("review created missing db: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(missingDB)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("review created missing db parent dir: %v", err)
	}
}

func TestReviewPinnedSQLiteDBExcludesFutureAndExamAttempts(t *testing.T) {
	env := newReviewTestEnv(t, false)

	pinnedDB := filepath.Join(env.home, "pinned", "learner.db")
	otherYAML := filepath.Join(env.home, "other", "progress.yaml")

	// Populate the OTHER (unpinned) progress file with misleading passes to prove
	// review reads only the session's pinned SQLite DB.
	otherPF := &progress.File{Version: progress.CurrentVersion, Exercises: map[string]progress.ExerciseStatus{}}
	progress.RecordAttempt(otherPF, progress.AttemptRecord{
		Exercise:        "ex-skipped",
		CompletedAt:     env.stamp(-15 * time.Minute),
		DurationSeconds: 120,
		Passed:          true,
	}, 600)
	if err := progress.Save(otherYAML, otherPF); err != nil {
		t.Fatal(err)
	}
	progressFile = otherYAML

	// Populate the PINNED SQLite DB with:
	// - independent solve for ex-cold inside its window
	// - assisted solve (1 hint + coach tier 2) for ex-assisted inside its window
	// - exam pass for ex-skipped inside the session window (must be excluded)
	// - unrelated future pass for ex-skipped after session EndedAt (must be excluded)
	// - unrelated future fail for ex-cold after AdvancedAt (must be excluded)
	pinnedPF := &progress.File{Version: progress.CurrentVersion, Exercises: map[string]progress.ExerciseStatus{}}
	progress.RecordAttempt(pinnedPF, progress.AttemptRecord{
		Exercise:        "ex-cold",
		CompletedAt:     env.stamp(-25 * time.Minute),
		DurationSeconds: 300,
		Passed:          true,
	}, 600)
	progress.RecordAttempt(pinnedPF, progress.AttemptRecord{
		Exercise:        "ex-cold",
		CompletedAt:     env.stamp(-10 * time.Minute), // after AdvancedAt (-20m)
		DurationSeconds: 60,
		Passed:          false,
	}, 600)
	progress.RecordAttempt(pinnedPF, progress.AttemptRecord{
		Exercise:        "ex-assisted",
		CompletedAt:     env.stamp(-12 * time.Minute),
		DurationSeconds: 780, // 13m > 10m est
		HintsUsed:       1,
		CoachTierUsed:   2,
		Passed:          true,
	}, 600)
	progress.RecordAttempt(pinnedPF, progress.AttemptRecord{
		Exercise:        "ex-skipped",
		ExamSessionID:   "exam-99",
		CompletedAt:     env.stamp(-8 * time.Minute),
		DurationSeconds: 180,
		Passed:          true,
	}, 600)
	progress.RecordAttempt(pinnedPF, progress.AttemptRecord{
		Exercise:        "ex-skipped",
		CompletedAt:     env.stamp(30 * time.Minute), // future attempt after EndedAt (-5m)
		DurationSeconds: 200,
		Passed:          true,
	}, 600)
	if err := progress.Save(pinnedDB, pinnedPF); err != nil {
		t.Fatal(err)
	}

	sess := &practice.Session{
		Version:      practice.SchemaVersion,
		ID:           "practice-20261214-093000.000",
		Target:       "gx-ia",
		TargetName:   "GX-IA",
		Minutes:      30,
		Profile:      "night",
		ProgressFile: pinnedDB,
		Status:       practice.StatusEnded,
		StartedAt:    env.stamp(-30 * time.Minute),
		EndedAt:      env.stamp(-5 * time.Minute),
		Cursor:       2,
		Items: []practice.Item{
			{Exercise: "ex-cold", EstimatedMinutes: 10, LaunchedAt: env.stamp(-30 * time.Minute), AdvancedAt: env.stamp(-20 * time.Minute)},
			{Exercise: "ex-assisted", EstimatedMinutes: 10, LaunchedAt: env.stamp(-20 * time.Minute), AdvancedAt: env.stamp(-10 * time.Minute)},
			{Exercise: "ex-skipped", EstimatedMinutes: 10, LaunchedAt: env.stamp(-10 * time.Minute)},
		},
	}
	if err := practice.Save(env.gymDir, sess); err != nil {
		t.Fatal(err)
	}

	histPath := practice.HistoryPath(env.gymDir, sess.ID)
	beforeSessionBytes, err := os.ReadFile(histPath)
	if err != nil {
		t.Fatal(err)
	}

	// Text review
	out, err := env.run()
	if err != nil {
		t.Fatalf("review text: %v\n%s", err, out)
	}
	for _, want := range []string{
		"Practice Review — GX-IA (ended)",
		"Passed:        2/3  (1 independent, 1 assisted) · 1 unfinished",
		"18m 0s recorded  (planned 30m)",
		"span 25m 0s",
		"ex-cold",
		"independent",
		"ex-assisted",
		"assisted",
		"1 hint",
		"coach tier 2",
		"ex-skipped",
		"skipped",
		"gymctl start ex-assisted",
		"gymctl start ex-skipped",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in review output:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Failures:") {
		t.Fatalf("unexpected Failures section when no in-window failures exist:\n%s", out)
	}

	// JSON review
	outJSON, err := env.run("--json")
	if err != nil {
		t.Fatalf("review --json: %v\n%s", err, outJSON)
	}
	var d review.Debrief
	if err := json.Unmarshal([]byte(outJSON), &d); err != nil {
		t.Fatalf("unmarshal: %v\n%s", err, outJSON)
	}
	if d.Passed != 2 || d.IndependentSolves != 1 || d.AssistedSolves != 1 || d.Unfinished != 1 {
		t.Fatalf("json counts = %+v", d)
	}
	if d.RecordedSolveSeconds != 1080 || d.TimedSolves != 2 || d.SessionElapsedSeconds != 1500 {
		t.Fatalf("json durations = %+v", d)
	}
	if d.RecordedFailedAttempts != 0 || d.ProgressFile != pinnedDB || !d.LearnerStateFound {
		t.Fatalf("json state/failures = %+v", d)
	}

	// Verify session file was untouched (read-only).
	afterSessionBytes, err := os.ReadFile(histPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(beforeSessionBytes, afterSessionBytes) {
		t.Fatal("review modified the archived session file")
	}
}

func TestReviewWithCatalogAndSpecificSessionID(t *testing.T) {
	env := newReviewTestEnv(t, true)
	dbPath := filepath.Join(env.gymDir, "progress.db")

	pf := &progress.File{Version: progress.CurrentVersion, Exercises: map[string]progress.ExerciseStatus{}}
	progress.RecordAttempt(pf, progress.AttemptRecord{
		Exercise:        "ex-cold",
		CompletedAt:     env.stamp(-12 * time.Minute),
		DurationSeconds: 240,
		Passed:          true,
	}, 600)
	st := pf.Exercises["ex-cold"]
	st.Status = "completed"
	st.CompletedAt = env.stamp(-12 * time.Minute)
	pf.Exercises["ex-cold"] = st
	if err := progress.Save(dbPath, pf); err != nil {
		t.Fatal(err)
	}

	archived := &practice.Session{
		Version:      practice.SchemaVersion,
		ID:           "practice-20261214-094000.000",
		Target:       "track-rev",
		TargetName:   "TRACK-REV",
		Minutes:      15,
		ProgressFile: dbPath,
		Status:       practice.StatusCompleted,
		StartedAt:    env.stamp(-20 * time.Minute),
		EndedAt:      env.stamp(-10 * time.Minute),
		Items: []practice.Item{
			{Exercise: "ex-cold", EstimatedMinutes: 10, LaunchedAt: env.stamp(-20 * time.Minute), AdvancedAt: env.stamp(-10 * time.Minute)},
		},
	}
	if err := practice.Save(env.gymDir, archived); err != nil {
		t.Fatal(err)
	}

	// Also create a newer active session to verify active takes default precedence,
	// while explicit <session-id> inspects the archived session.
	active := &practice.Session{
		Version:      practice.SchemaVersion,
		ID:           "practice-20261214-095500.000",
		Target:       "track-rev",
		Minutes:      10,
		ProgressFile: dbPath,
		Status:       practice.StatusActive,
		StartedAt:    env.stamp(-5 * time.Minute),
		Cursor:       0,
		Items: []practice.Item{
			{Exercise: "ex-assisted", EstimatedMinutes: 10, LaunchedAt: env.stamp(-5 * time.Minute)},
		},
	}
	if err := practice.Save(env.gymDir, active); err != nil {
		t.Fatal(err)
	}

	// Default review picks the active session.
	out, err := env.run("--json")
	if err != nil {
		t.Fatalf("default review: %v\n%s", err, out)
	}
	var activeDebrief review.Debrief
	if err := json.Unmarshal([]byte(out), &activeDebrief); err != nil {
		t.Fatal(err)
	}
	if activeDebrief.SessionID != active.ID || activeDebrief.Status != practice.StatusActive {
		t.Fatalf("expected active session, got %+v", activeDebrief)
	}

	// Explicit session ID reviews the archived session and gets catalog recommendation.
	out, err = env.run(archived.ID, "--json")
	if err != nil {
		t.Fatalf("review by id: %v\n%s", err, out)
	}
	var archDebrief review.Debrief
	if err := json.Unmarshal([]byte(out), &archDebrief); err != nil {
		t.Fatal(err)
	}
	if archDebrief.SessionID != archived.ID || !archDebrief.CatalogAvailable || archDebrief.IndependentSolves != 1 {
		t.Fatalf("archived debrief = %+v", archDebrief)
	}
	if len(archDebrief.NextSteps) == 0 || archDebrief.NextSteps[0].Kind != review.NextKindRecommendedDrill {
		t.Fatalf("expected catalog-backed recommended_drill step, got %+v", archDebrief.NextSteps)
	}

	// Unknown ID and path traversal fail cleanly.
	if _, err := env.run("does-not-exist"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("unknown id = %v", err)
	}
	if _, err := env.run("../session"); err == nil || !strings.Contains(err.Error(), "invalid") {
		t.Fatalf("path traversal = %v", err)
	}
}

func TestReviewHistoryAcrossMultiplePinnedDatabases(t *testing.T) {
	env := newReviewTestEnv(t, false)

	yamlState := filepath.Join(env.home, "state-a.yaml")
	dbState := filepath.Join(env.home, "state-b.db")
	missingState := filepath.Join(env.home, "state-missing.db")
	corruptState := filepath.Join(env.home, "state-corrupt.db")
	if err := os.WriteFile(corruptState, []byte("not a sqlite database"), 0o644); err != nil {
		t.Fatal(err)
	}

	pfA := &progress.File{Version: progress.CurrentVersion, Exercises: map[string]progress.ExerciseStatus{}}
	progress.RecordAttempt(pfA, progress.AttemptRecord{
		Exercise: "ex-1", CompletedAt: env.stamp(-50 * time.Minute), DurationSeconds: 180, Passed: true,
	}, 600)
	if err := progress.Save(yamlState, pfA); err != nil {
		t.Fatal(err)
	}

	pfB := &progress.File{Version: progress.CurrentVersion, Exercises: map[string]progress.ExerciseStatus{}}
	progress.RecordAttempt(pfB, progress.AttemptRecord{
		Exercise: "ex-2", CompletedAt: env.stamp(-25 * time.Minute), DurationSeconds: 420, HintsUsed: 1, Passed: true,
	}, 600)
	if err := progress.Save(dbState, pfB); err != nil {
		t.Fatal(err)
	}

	// 3 archived sessions + 1 active session = 4 total.
	for _, s := range []*practice.Session{
		{
			Version: practice.SchemaVersion, ID: "practice-20261214-080000.000", Target: "cka",
			Minutes: 15, ProgressFile: corruptState, Status: practice.StatusEnded,
			StartedAt: env.stamp(-120 * time.Minute), EndedAt: env.stamp(-110 * time.Minute),
			Items: []practice.Item{{Exercise: "ex-0", LaunchedAt: env.stamp(-120 * time.Minute)}},
		},
		{
			Version: practice.SchemaVersion, ID: "practice-20261214-090000.000", Target: "gx-ia",
			Minutes: 20, ProgressFile: yamlState, Status: practice.StatusCompleted,
			StartedAt: env.stamp(-60 * time.Minute), EndedAt: env.stamp(-45 * time.Minute),
			Items: []practice.Item{{Exercise: "ex-1", LaunchedAt: env.stamp(-60 * time.Minute), AdvancedAt: env.stamp(-45 * time.Minute)}},
		},
		{
			Version: practice.SchemaVersion, ID: "practice-20261214-093000.000", Target: "cks",
			Minutes: 25, ProgressFile: dbState, Status: practice.StatusCompleted,
			StartedAt: env.stamp(-30 * time.Minute), EndedAt: env.stamp(-20 * time.Minute),
			Items: []practice.Item{{Exercise: "ex-2", LaunchedAt: env.stamp(-30 * time.Minute), AdvancedAt: env.stamp(-20 * time.Minute)}},
		},
		{
			Version: practice.SchemaVersion, ID: "practice-20261214-095000.000", Target: "gx-cs",
			Minutes: 15, ProgressFile: missingState, Status: practice.StatusActive,
			StartedAt: env.stamp(-10 * time.Minute),
			Items:     []practice.Item{{Exercise: "ex-3", LaunchedAt: env.stamp(-10 * time.Minute)}},
		},
	} {
		if err := practice.Save(env.gymDir, s); err != nil {
			t.Fatal(err)
		}
	}

	// Full history table.
	out, err := env.run("--history")
	if err != nil {
		t.Fatalf("review --history: %v\n%s", err, out)
	}
	for _, want := range []string{
		"Practice History — 4 recent session(s)",
		"practice-20261214-095000.000",
		"active",
		"(no state)",
		"practice-20261214-093000.000",
		"7m 0s",
		"practice-20261214-090000.000",
		"3m 0s",
		"unreadable",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in history output:\n%s", want, out)
		}
	}

	// Limited JSON history.
	outJSON, err := env.run("--history", "--limit", "2", "--json")
	if err != nil {
		t.Fatalf("review --history --limit 2 --json: %v\n%s", err, outJSON)
	}
	var rep review.HistoryReport
	if err := json.Unmarshal([]byte(outJSON), &rep); err != nil {
		t.Fatalf("unmarshal: %v\n%s", err, outJSON)
	}
	if rep.TotalAvailable != 4 || rep.Limit != 2 || len(rep.Sessions) != 2 {
		t.Fatalf("report = %+v", rep)
	}
	if rep.Sessions[0].SessionID != "practice-20261214-095000.000" || rep.Sessions[0].LearnerStateFound {
		t.Fatalf("row 0 = %+v", rep.Sessions[0])
	}
	if rep.Sessions[1].SessionID != "practice-20261214-093000.000" || rep.Sessions[1].AssistedSolves != 1 || rep.Sessions[1].RecordedSolveSeconds != 420 {
		t.Fatalf("row 1 = %+v", rep.Sessions[1])
	}

	// Reviewing the corrupt session directly must return an error.
	if _, err := env.run("practice-20261214-080000.000"); err == nil {
		t.Fatal("expected error when single-reviewing a session with a corrupt pinned DB")
	}
}

func TestReviewFlagValidation(t *testing.T) {
	env := newReviewTestEnv(t, false)
	for _, args := range [][]string{
		{"--history", "practice-123"},
		{"--limit", "5"},
		{"--history", "--limit", "0"},
		{"--history", "--limit", "-2"},
		{"-o", "yaml"},
	} {
		if _, err := env.run(args...); err == nil {
			t.Fatalf("args %v unexpectedly succeeded", args)
		}
	}
}

func TestReviewDirectStandaloneCommandExecution(t *testing.T) {
	env := newReviewTestEnv(t, false)

	// Invoke newReviewCmd() directly with no parent command attached.
	cmd := newReviewCmd()
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetErr(&buf)
	if err := cmd.Execute(); err != nil {
		t.Fatalf("standalone review execute: %v\n%s", err, buf.String())
	}
	if !strings.Contains(buf.String(), "No practice sessions recorded yet") {
		t.Fatalf("unexpected standalone output:\n%s", buf.String())
	}
	if _, err := os.Stat(env.gymDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("standalone review created ~/.gym: %v", err)
	}
}

func TestReviewActiveSessionVerifiedAndFailedAttemptEvidence(t *testing.T) {
	env := newReviewTestEnv(t, false)
	dbPath := filepath.Join(env.home, "active.db")

	pf := &progress.File{Version: progress.CurrentVersion, Exercises: map[string]progress.ExerciseStatus{}}
	progress.RecordAttempt(pf, progress.AttemptRecord{
		Exercise:    "ex-1",
		CompletedAt: env.stamp(-8 * time.Minute),
		Passed:      false,
	}, 600)
	if err := progress.Save(dbPath, pf); err != nil {
		t.Fatal(err)
	}

	sess := &practice.Session{
		Version:      practice.SchemaVersion,
		ID:           "practice-20261214-095000.000",
		Target:       "cka",
		Minutes:      20,
		ProgressFile: dbPath,
		Status:       practice.StatusActive,
		StartedAt:    env.stamp(-10 * time.Minute),
		Cursor:       0,
		Items: []practice.Item{
			{Exercise: "ex-1", EstimatedMinutes: 10, LaunchedAt: env.stamp(-10 * time.Minute)},
			{Exercise: "ex-2", EstimatedMinutes: 10},
		},
	}
	if err := practice.Save(env.gymDir, sess); err != nil {
		t.Fatal(err)
	}

	// Before pass: surfaces the real recorded failure and recommends resume.
	out, err := env.run()
	if err != nil {
		t.Fatalf("active unverified review: %v\n%s", err, out)
	}
	for _, want := range []string{"Failures:      1 recorded failed attempt(s)", "1 failed attempt", "gymctl resume"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in active unverified output:\n%s", want, out)
		}
	}

	// After pass: recommends advancing with --next.
	progress.RecordAttempt(pf, progress.AttemptRecord{
		Exercise:        "ex-1",
		CompletedAt:     env.stamp(-3 * time.Minute),
		DurationSeconds: 300,
		Passed:          true,
	}, 600)
	if err := progress.Save(dbPath, pf); err != nil {
		t.Fatal(err)
	}
	out, err = env.run()
	if err != nil {
		t.Fatalf("active verified review: %v\n%s", err, out)
	}
	for _, want := range []string{"Passed:        1/2  (1 independent, 0 assisted)", "5m 0s recorded", "gymctl practice --next"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in active verified output:\n%s", want, out)
		}
	}
}

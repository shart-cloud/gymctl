package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"gymctl/internal/scenario"
)

func TestAdaptiveAttempts(t *testing.T) {
	h := newGradeHarness(t)
	const name = "quarterly-sales-summary"
	raw, err := os.ReadFile(filepath.Join("..", "..", "examples", "variants", name, "task.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{name, "second-ledger"} {
		dir := filepath.Join(tasksDir, id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "task.yaml"), []byte(strings.Replace(string(raw), name, id, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	start := func(seed string, choice bool, hints int) *scenario.Exercise {
		t.Helper()
		args := []string{name}
		if seed != "" {
			args = append(args, "--seed", seed)
		}
		if out, err := h.run(newStartCmd(), args...); err != nil {
			t.Fatalf("start: %v\n%s", err, out)
		}
		ex, err := resolveAnswerExercise([]string{name})
		if err != nil {
			t.Fatal(err)
		}
		if ex.Spec.Answers.Fields[1].IsMultipleChoice() != choice || len(ex.Spec.Hints) != hints {
			t.Fatalf("seed %s: field %+v, hints %d, want choice %v and %d hints", seed, ex.Spec.Answers.Fields[1], len(ex.Spec.Hints), choice, hints)
		}
		ctx, err := (liveMCPBackend{}).ExerciseContext(t.Context(), name)
		if err != nil || ctx.HintsTotal != hints {
			t.Fatalf("context: %+v, %v", ctx, err)
		}
		return ex
	}
	start("4242", true, 2)
	h.pass(name)
	start("", true, 2)
	start("7777", false, 1)
	h.pass("second-ledger")
	start("", false, 1)
	ex := start("4242", false, 0)
	if out, err := h.run(newHintCmd(), name); err != nil || !strings.Contains(out, "No more hints available") {
		t.Fatalf("mastered hint: %v\n%s", err, out)
	}
	ladder, err := (liveMCPBackend{}).HintLadder(t.Context(), name, true)
	if err != nil || ladder.HintsRemaining != 0 || len(ladder.UnlockedHints) != 0 {
		t.Fatalf("mastered hint ladder: %+v, %v", ladder, err)
	}
	workDir, err := resolveWorkDir(name)
	if err != nil {
		t.Fatal(err)
	}
	question, err := os.ReadFile(filepath.Join(workDir, workspaceQuestionFile))
	if err != nil || strings.Contains(string(question), "**A**") || !strings.Contains(string(question), "0 hints") {
		t.Fatalf("mastered question: %v\n%s", err, question)
	}
	for line := range strings.Lines(solveQuarterlySalesForTest(t, filepath.Join(workDir, workspaceArtifactsDir))) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		t.Setenv("ANSWER_"+strings.ToUpper(key), value)
	}
	total := os.Getenv("ANSWER_TARGET_UNITS")
	t.Setenv("ANSWER_TARGET_UNITS", "A")
	if out, err := h.run(newGradeCmd(), name); err == nil || !strings.Contains(out, "4/5") {
		t.Fatalf("letter should fail in typed mode: %v\n%s", err, out)
	}
	t.Setenv("ANSWER_TARGET_UNITS", total)
	if out, err := h.run(newGradeCmd(), name); err != nil || !strings.Contains(out, "5/5") {
		t.Fatalf("typed total: %v\n%s", err, out)
	}
	if _, err := prepareLocalWorkspaceWithOptions(t.Context(), ex, filepath.Join(tasksDir, name), localWorkspaceOptions{Exam: true, Fresh: true, Seed: 4242}); err != nil {
		t.Fatal(err)
	}
	if !ex.Spec.Answers.Fields[1].IsMultipleChoice() || len(ex.Spec.Hints) != 2 {
		t.Fatal("exam did not restore authored choices and hints")
	}
	h.now = h.now.AddDate(1, 0, 0)
	start("7777", true, 2)
}

func TestAdaptiveCockpitLaunchAndResume(t *testing.T) {
	h := newPracticeHarness(t)
	tasksDir = filepath.Join("..", "..", "examples", "variants")
	var launches []bool
	practiceLauncher = func(_ *cobra.Command, _ *scenario.CatalogEntry, _ string, cockpit bool, opts localWorkspaceOptions) error {
		if !cockpit {
			t.Fatal("expected cockpit practice")
		}
		launches = append(launches, opts.Fresh)
		return nil
	}
	if out, err := h.run(newDrillCmd(), "15m", "data-ops", "--cockpit"); err != nil {
		t.Fatalf("practice: %v\n%s", err, out)
	}
	if out, err := h.run(newResumeCmd()); err != nil {
		t.Fatalf("resume: %v\n%s", err, out)
	}
	if len(launches) != 2 || !launches[0] || launches[1] {
		t.Fatalf("fresh launches = %v, want [true false]", launches)
	}
}

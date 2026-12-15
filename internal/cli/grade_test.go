package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"gymctl/internal/scenario"
)

const gradeTaskYAML = `apiVersion: gym.jerry.io/v1
kind: Exercise
metadata:
  name: grade-me
  title: Grade me
  track: zz-practice
  order: 9
spec:
  difficulty: beginner
  estimatedTime: 5m
  points: 10
  description: answer two questions
  environment:
    type: local
  answers:
    fields:
      - key: c2_domain
        prompt: C2 domain
        type: text
        caseInsensitive: true
        expect:
          value: evil.example
      - key: scan_type
        prompt: Scan type
        type: choice
        choices:
          - {key: A, text: TCP connect scan}
          - {key: B, text: SYN scan}
        expect:
          value: B
  hints:
    - cost: 0
      content: hint
`

// newGradeHarness adds an exercise with declared answers to a practice
// harness catalog and keeps grade non-interactive unless a test opts in.
func newGradeHarness(t *testing.T) *practiceHarness {
	t.Helper()
	h := newPracticeHarness(t)
	dir := filepath.Join(tasksDir, "grade-me")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "task.yaml"), []byte(gradeTaskYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	prevInteractive, prevForm := gradeIsInteractive, gradeRunForm
	t.Cleanup(func() { gradeIsInteractive, gradeRunForm = prevInteractive, prevForm })
	gradeIsInteractive = func(*cobra.Command) bool { return false }
	t.Setenv("ANSWER_C2_DOMAIN", "")
	t.Setenv("ANSWER_SCAN_TYPE", "")
	return h
}

func gradeAnswerFile(t *testing.T) string {
	t.Helper()
	workDir, err := resolveWorkDir("grade-me")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(workDir, "answer.txt"))
	return string(data)
}

func TestGradeFromEnvRecordsAndGrades(t *testing.T) {
	h := newGradeHarness(t)
	t.Setenv("ANSWER_C2_DOMAIN", "Evil.Example")
	t.Setenv("ANSWER_SCAN_TYPE", "syn scan")

	out, err := h.run(newGradeCmd(), "grade-me")
	if err != nil {
		t.Fatalf("grade: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Recorded 2 answers from ANSWER_C2_DOMAIN, ANSWER_SCAN_TYPE") {
		t.Errorf("missing recorded summary:\n%s", out)
	}
	if got := gradeAnswerFile(t); !strings.Contains(got, "c2_domain=Evil.Example") || !strings.Contains(got, "scan_type=B") {
		t.Errorf("answer.txt = %q; want the domain and the choice key B", got)
	}
	if !strings.Contains(out, "2/2") {
		t.Errorf("expected both answers to pass:\n%s", out)
	}
}

func TestGradeOneAnswerAtATime(t *testing.T) {
	h := newGradeHarness(t)
	t.Setenv("ANSWER_SCAN_TYPE", "B")
	out, _ := h.run(newGradeCmd(), "grade-me")
	if !strings.Contains(out, "Still unanswered: c2_domain") {
		t.Errorf("missing unanswered note:\n%s", out)
	}

	t.Setenv("ANSWER_SCAN_TYPE", "")
	t.Setenv("ANSWER_C2_DOMAIN", "evil.example")
	out, err := h.run(newGradeCmd(), "grade-me")
	if err != nil || !strings.Contains(out, "2/2") {
		t.Fatalf("second grade should pass with the saved choice: %v\n%s", err, out)
	}
}

func TestGradeRejectsUnknownChoice(t *testing.T) {
	h := newGradeHarness(t)
	t.Setenv("ANSWER_SCAN_TYPE", "Z")
	_, err := h.run(newGradeCmd(), "grade-me")
	if err == nil || !strings.Contains(err.Error(), "ANSWER_SCAN_TYPE=\"Z\" is not one of the choices") {
		t.Fatalf("err = %v", err)
	}
	if got := gradeAnswerFile(t); got != "" {
		t.Fatalf("a rejected answer must not be saved, got %q", got)
	}
}

func TestGradeWithoutAnswersExplainsVariables(t *testing.T) {
	h := newGradeHarness(t)
	out, err := h.run(newGradeCmd(), "grade-me")
	if err == nil || !strings.Contains(err.Error(), "no answers set") {
		t.Fatalf("err = %v", err)
	}
	for _, want := range []string{"ANSWER_C2_DOMAIN", "ANSWER_SCAN_TYPE", "B  SYN scan", "gymctl grade --form"} {
		if !strings.Contains(out, want) {
			t.Errorf("help is missing %q:\n%s", want, out)
		}
	}
}

func TestGradeOpensFormInTerminal(t *testing.T) {
	h := newGradeHarness(t)
	gradeIsInteractive = func(*cobra.Command) bool { return true }
	var shown []string
	gradeRunForm = func(title string, fields []scenario.AnswerField, values map[string]string) (map[string]string, bool, error) {
		for _, f := range fields {
			shown = append(shown, f.Key)
		}
		return map[string]string{"c2_domain": "evil.example", "scan_type": "B"}, true, nil
	}
	out, err := h.run(newGradeCmd(), "grade-me")
	if err != nil || !strings.Contains(out, "2/2") {
		t.Fatalf("form answers should pass: %v\n%s", err, out)
	}
	if strings.Join(shown, ",") != "c2_domain,scan_type" {
		t.Errorf("form fields = %v", shown)
	}
}

func TestGradeRefusesCheckOnlyExercise(t *testing.T) {
	h := newGradeHarness(t)
	_, err := h.run(newGradeCmd(), "practice-alpha")
	if err == nil || !strings.Contains(err.Error(), "run `gymctl check`") {
		t.Fatalf("err = %v", err)
	}
}

func TestLeftoverAnswerEnv(t *testing.T) {
	t.Setenv("ANSWER_OLD_KEY", "x")
	t.Setenv("ANSWERS_NOT_OURS", "y")
	got := strings.Join(leftoverAnswerEnv(), ",")
	if !strings.Contains(got, "ANSWER_OLD_KEY") || strings.Contains(got, "ANSWERS_NOT_OURS") {
		t.Fatalf("leftoverAnswerEnv = %q", got)
	}
}

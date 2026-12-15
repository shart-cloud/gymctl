package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"gymctl/internal/answerform"
	"gymctl/internal/cockpit"
	"gymctl/internal/scenario"
)

const generatedChoiceTaskYAML = `apiVersion: gym.jerry.io/v1
kind: Exercise
metadata:
  name: pick-c2
  title: Pick the C2
  track: zz-practice
  order: 10
spec:
  difficulty: beginner
  estimatedTime: 5m
  points: 10
  description: find the C2
  environment:
    type: local
  answers:
    answerKey: key.json
    fields:
      - key: c2_ip
        prompt: C2 IP
        type: choice
        distractors: {count: 2}
        expect:
          fromKey: .c2_ip
  hints:
    - cost: 0
      content: hint
`

func addGeneratedChoiceTask(t *testing.T, key string) {
	t.Helper()
	dir := filepath.Join(tasksDir, "pick-c2")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "task.yaml"), []byte(generatedChoiceTaskYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if key != "" {
		if err := os.WriteFile(filepath.Join(dir, "key.json"), []byte(key), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func pickC2Field(t *testing.T) scenario.AnswerField {
	t.Helper()
	entries, err := loadCatalogEntries()
	if err != nil {
		t.Fatal(err)
	}
	entry, ok := scenario.FindByName(entries, "pick-c2")
	if !ok {
		t.Fatal("pick-c2 not in catalog")
	}
	return entry.Exercise.Spec.Answers.Fields[0]
}

func TestCatalogBuildsGeneratedChoices(t *testing.T) {
	newGradeHarness(t)
	addGeneratedChoiceTask(t, `{"c2_ip":"198.51.100.7","victim_ip":"10.0.0.5","dns":"10.0.0.53"}`)
	if err := saveAttemptState(AttemptState{Exercise: "pick-c2", Seed: 99, Generated: true}); err != nil {
		t.Fatal(err)
	}

	field := pickC2Field(t)
	if !field.IsMultipleChoice() || len(field.Choices) != 3 {
		t.Fatalf("choices = %+v, want the answer and 2 distractors", field.Choices)
	}
	again := pickC2Field(t)
	for i := range field.Choices {
		if field.Choices[i] != again.Choices[i] {
			t.Fatalf("choices changed between loads: %+v vs %+v", field.Choices, again.Choices)
		}
	}
}

func TestGradeGeneratedChoiceByValue(t *testing.T) {
	h := newGradeHarness(t)
	addGeneratedChoiceTask(t, `{"c2_ip":"198.51.100.7","victim_ip":"10.0.0.5","dns":"10.0.0.53"}`)
	t.Setenv("ANSWER_C2_IP", "198.51.100.7")

	out, err := h.run(newGradeCmd(), "pick-c2")
	if err != nil || !strings.Contains(out, "1/1") {
		t.Fatalf("grading the right address should pass: %v\n%s", err, out)
	}
	workDir, err := resolveWorkDir("pick-c2")
	if err != nil {
		t.Fatal(err)
	}
	saved, _ := os.ReadFile(filepath.Join(workDir, "answer.txt"))
	if strings.Contains(string(saved), "198.51.100.7") {
		t.Errorf("answer.txt = %q; want the choice letter", saved)
	}
}

func TestGeneratedChoiceWithoutKeyIsTyped(t *testing.T) {
	newGradeHarness(t)
	addGeneratedChoiceTask(t, "")
	if field := pickC2Field(t); field.IsMultipleChoice() {
		t.Fatalf("no answer key yet, but choices = %+v", field.Choices)
	}
}

func TestQuarterlySalesGeneratedChoices(t *testing.T) {
	h := newGradeHarness(t)
	tasksDir = filepath.Join("..", "..", "examples", "variants")
	const name = "quarterly-sales-summary"
	workDir, err := resolveWorkDir(name)
	if err != nil {
		t.Fatal(err)
	}
	var previous []scenario.AnswerChoice
	for _, seed := range []string{"4242", "7777"} {
		if out, err := h.run(newStartCmd(), name, "--seed", seed); err != nil {
			t.Fatalf("start seed %s: %v\n%s", seed, err, out)
		}
		ex, err := resolveAnswerExercise([]string{name})
		if err != nil {
			t.Fatal(err)
		}
		fields := ex.Spec.Answers.Fields
		field := fields[1]
		if field.Key != "target_units" || len(field.Choices) != 4 || slices.Equal(previous, field.Choices) {
			t.Fatalf("seed %s: expected four fresh choices, got %+v", seed, field)
		}
		previous = field.Choices
		question, err := os.ReadFile(filepath.Join(workDir, workspaceQuestionFile))
		if err != nil {
			t.Fatal(err)
		}
		if out, err := h.run(newStartCmd(), name); err != nil {
			t.Fatalf("resume seed %s: %v\n%s", seed, err, out)
		}
		resumed, err := os.ReadFile(filepath.Join(workDir, workspaceQuestionFile))
		if err != nil || string(resumed) != string(question) {
			t.Fatalf("seed %s: question changed on resume: %v\n%s", seed, err, resumed)
		}
		panel, _ := cockpit.NewModel(cockpit.Config{Exercise: ex}).Update(tea.WindowSizeMsg{Width: 200, Height: 60})
		panel, _ = panel.Update(tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
		view := panel.View().Content
		form := answerform.New(name, fields, nil).View().Content
		for _, c := range field.Choices {
			if !strings.Contains(string(question), "**"+c.Key+"** "+c.Text) ||
				!strings.Contains(view, c.Key+"  "+c.Text) || !strings.Contains(form, c.Key+"  "+c.Text) {
				t.Fatalf("missing choice %+v\n%s\n%s\n%s", c, question, view, form)
			}
		}
		solution := solveQuarterlySalesForTest(t, filepath.Join(workDir, workspaceArtifactsDir))
		for line := range strings.Lines(solution) {
			key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
			t.Setenv("ANSWER_"+strings.ToUpper(key), value)
		}
		correct, ok := field.MatchChoice(os.Getenv(field.EnvVar()))
		if !ok {
			t.Fatalf("no choice matches the ledger: %+v", field.Choices)
		}
		wrong := field.Choices[0]
		if wrong == correct {
			wrong = field.Choices[1]
		}
		t.Setenv(field.EnvVar(), wrong.Key)
		if out, err := h.run(newGradeCmd(), name); err == nil || !strings.Contains(out, "4/5") {
			t.Fatalf("wrong letter: %v\n%s", err, out)
		}
		t.Setenv(field.EnvVar(), correct.Key)
		if out, err := h.run(newGradeCmd(), name); err != nil || !strings.Contains(out, "5/5") {
			t.Fatalf("right letter: %v\n%s", err, out)
		}
	}
}

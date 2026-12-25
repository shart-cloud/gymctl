package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gymctl/internal/progress"
	"gymctl/internal/scenario"
	"gymctl/internal/telemetry"
)

const failingScriptTaskYAML = `apiVersion: gym.jerry.io/v1
kind: Exercise
metadata:
  name: write-rule
  title: Write a rule
  track: zz-practice
  order: 8
spec:
  difficulty: beginner
  estimatedTime: 5m
  points: 10
  description: write local.rules
  environment:
    type: local
  checks:
    - name: rule fires
      type: script
      script: "false"
  hints:
    - cost: 0
      content: hint
`

func checkFailEvents(t *testing.T, gymDir string) []telemetry.Event {
	t.Helper()
	file, err := telemetry.Load(gymDir)
	if err != nil {
		t.Fatal(err)
	}
	var fails []telemetry.Event
	for _, ev := range file.Events {
		if ev.Kind == telemetry.EventCheckFail {
			fails = append(fails, ev)
		}
	}
	return fails
}

func TestCheckWithoutAnswersRecordsNoFailure(t *testing.T) {
	h := newGradeHarness(t)

	out, err := h.run(newCheckCmd(), "grade-me")
	if err == nil || err.Error() != "nothing to grade yet" {
		t.Fatalf("err = %v, want nothing to grade yet\n%s", err, out)
	}
	if !strings.Contains(out, "Nothing to grade yet") || strings.Contains(out, "NOT YET") || strings.Contains(out, "Exercise not complete") {
		t.Fatalf("an unanswered check must not read as a failure:\n%s", out)
	}
	if fails := checkFailEvents(t, h.gymDir); len(fails) != 0 {
		t.Fatalf("unanswered check recorded failures: %+v", fails)
	}
	if pf, err := progress.Load(h.progress); err != nil || len(pf.AttemptLog) != 0 {
		t.Fatalf("unanswered check recorded an attempt: %+v, %v", pf, err)
	}

	outputFormat = "json"
	out, err = h.run(newCheckCmd(), "grade-me")
	var resp struct {
		AllPassed      bool
		NothingToGrade bool
	}
	if err == nil || json.NewDecoder(strings.NewReader(out)).Decode(&resp) != nil || resp.AllPassed || !resp.NothingToGrade {
		t.Fatalf("json check: %v\n%s", err, out)
	}
	outputFormat = "table"

	// A wrong answer is a real failed attempt and stays recorded.
	t.Setenv("ANSWER_C2_DOMAIN", "wrong.example")
	out, err = h.run(newGradeCmd(), "grade-me")
	if err == nil || !strings.Contains(err.Error(), "checks failed") {
		t.Fatalf("err = %v, want checks failed\n%s", err, out)
	}
	fails := checkFailEvents(t, h.gymDir)
	if len(fails) != 1 || fails[0].Exercise != "grade-me" || len(fails[0].FailedChecks) != 2 {
		t.Fatalf("wrong answer should record one failure with both failed checks: %+v", fails)
	}
}

func TestCheckCountsWorkspaceFilesAsWork(t *testing.T) {
	h := newPracticeHarness(t)
	dir := filepath.Join(tasksDir, "write-rule")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "task.yaml"), []byte(failingScriptTaskYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	workDir, err := resolveWorkDir("write-rule")
	if err != nil {
		t.Fatal(err)
	}
	// What start stages, an archived earlier attempt, tool state and an empty
	// file are not the learner's work on this attempt.
	for _, sub := range []string{workspaceArtifactsDir, workspacePreviousDir} {
		if err := os.MkdirAll(filepath.Join(workDir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, data := range map[string]string{
		filepath.Join(workspaceArtifactsDir, "capture.pcap"): "pcap",
		filepath.Join(workspacePreviousDir, "local.rules"):   "alert old",
		workspaceQuestionFile:                                "# question",
		".bash_history":                                      "ls",
		"local.rules":                                        "",
	} {
		if err := os.WriteFile(filepath.Join(workDir, name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if out, err := h.run(newCheckCmd(), "write-rule"); err == nil || err.Error() != "nothing to grade yet" {
		t.Fatalf("err = %v, want nothing to grade yet\n%s", err, out)
	}
	if fails := checkFailEvents(t, h.gymDir); len(fails) != 0 {
		t.Fatalf("check without work recorded failures: %+v", fails)
	}

	if err := os.WriteFile(filepath.Join(workDir, "local.rules"), []byte("alert tcp any any -> any any (sid:1;)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := h.run(newCheckCmd(), "write-rule"); err == nil || err.Error() != "checks failed" {
		t.Fatalf("err = %v, want checks failed once a rule file exists\n%s", err, out)
	}
	if fails := checkFailEvents(t, h.gymDir); len(fails) != 1 || fails[0].Exercise != "write-rule" {
		t.Fatalf("a failed attempt with work must be recorded: %+v", fails)
	}
}

func TestStartBriefPlanShowsDescriptionOnce(t *testing.T) {
	tests := []struct {
		name        string
		brief       *scenario.Brief
		interactive bool
		wantBrief   bool
		wantIntro   bool
	}{
		{name: "terminal, no brief", interactive: true, wantBrief: true},
		{name: "terminal, brief repeats description", brief: &scenario.Brief{Description: "find the beacon"}, interactive: true, wantBrief: true},
		{name: "pipe, no brief", wantIntro: true},
		{name: "pipe, brief with summary only", brief: &scenario.Brief{Summary: "Beacon hunt"}, wantIntro: true},
		{name: "pipe, brief repeats description", brief: &scenario.Brief{Description: "find the beacon"}, wantIntro: true},
		{name: "pipe, brief has its own text", brief: &scenario.Brief{Description: "short pitch"}, wantBrief: true, wantIntro: true},
		{name: "terminal, brief has its own text", brief: &scenario.Brief{Description: "short pitch"}, interactive: true, wantBrief: true, wantIntro: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ex := &scenario.Exercise{Spec: scenario.ExerciseSpec{Description: "find the beacon", Brief: tt.brief}}
			showBrief, intro := startBriefPlan(ex, tt.interactive)
			if showBrief != tt.wantBrief || (intro != "") != tt.wantIntro {
				t.Fatalf("startBriefPlan = (%t, %q), want brief %t and intro description %t", showBrief, intro, tt.wantBrief, tt.wantIntro)
			}
			if !showBrief && intro == "" {
				t.Fatal("the description would not be shown at all")
			}
		})
	}
}

func TestStartPrintsDescriptionOnceWhenPiped(t *testing.T) {
	h := newGradeHarness(t)
	out, err := h.run(newStartCmd(), "grade-me")
	if err != nil {
		t.Fatalf("start: %v\n%s", err, out)
	}
	if got := strings.Count(out, "answer two questions"); got != 1 {
		t.Fatalf("description printed %d times, want once:\n%s", got, out)
	}
}

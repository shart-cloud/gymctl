package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAuthorVerifyPackCollectsIssues(t *testing.T) {
	dir := writePreviewFixture(t, map[string]string{
		"pack.yaml":                    "metadata:\n  name: fixture\nspec:\n  tasksDir: lessons\n",
		"ignored/task.yaml":            "{",
		"lessons/a/task.yaml":          gradeTaskYAML,
		"lessons/b/task.yaml":          gradeTaskYAML,
		"lessons/bad/task.yaml":        "{",
		"lessons/unfinished/task.yaml": strings.NewReplacer("grade-me", "unfinished", "  difficulty:", "  implementationStatus: scaffold\n  difficulty:").Replace(gradeTaskYAML),
		"lessons/good/task.yaml":       strings.ReplaceAll(gradeTaskYAML, "grade-me", "good"),
	})
	old := outputFormat
	outputFormat = "json"
	t.Cleanup(func() { outputFormat = old })
	cmd := newAuthorVerifyCmd()
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	cmd.SetArgs([]string{filepath.Join(dir, "pack.yaml")})
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	if err := cmd.Execute(); err == nil {
		t.Fatal("broken pack passed")
	}
	var report verificationReport
	if err := json.Unmarshal(buf.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Total != 5 || report.Failed != 3 || report.Skipped != 1 || report.Passed != 1 || strings.Count(buf.String(), "duplicate exercise name") != 2 {
		t.Fatalf("unexpected report: %s", buf.String())
	}
	if _, err := verifyExercises(t.Context(), t.TempDir()); err == nil {
		t.Fatal("empty directory passed")
	}
	outside := writePreviewFixture(t, map[string]string{"pack.yaml": "spec:\n  tasksDir: ../other\n"})
	if _, err := verifyExercises(t.Context(), outside); err == nil || !strings.Contains(err.Error(), "inside the pack") {
		t.Fatalf("out-of-pack path: %v", err)
	}
}

func TestAuthorVerifyDoesNotRunCommands(t *testing.T) {
	markers := t.TempDir()
	t.Setenv("MARKER_DIR", markers)
	dir := writePreviewFixture(t, map[string]string{
		"example/task.yaml": previewSecretTask, "outside.md": "hint",
	})
	report, err := verifyExercises(t.Context(), filepath.Join(dir, "example"))
	if err != nil || report.Passed != 1 || report.NeedsRuntime != 1 {
		t.Fatalf("report: %+v %v", report, err)
	}
	entries, err := os.ReadDir(markers)
	if err != nil || len(entries) > 0 {
		t.Fatalf("unexpected command execution: %v %v", entries, err)
	}
}

func TestAuthorVerifyStaticAnswerKey(t *testing.T) {
	spec := strings.Replace(gradeTaskYAML, "  answers:", "  answers:\n    answerKey: answers.json", 1)
	spec = strings.Replace(spec, "value: B", "fromKey: .choice", 1)
	for _, tc := range []struct {
		name, key string
		pass      bool
	}{
		{"correct", `{"choice":"B"}`, true},
		{"missing", `{}`, false},
		{"unreachable", `{"choice":"PRIVATE-EXPECTED-VALUE"}`, false},
		{"invalid", "{", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := writePreviewFixture(t, map[string]string{"task.yaml": spec, "answers.json": tc.key})
			r, err := verifyExercises(t.Context(), filepath.Join(dir, "task.yaml"))
			if err != nil || (r.Passed == 1) != tc.pass || strings.Contains(strings.Join(r.Exercises[0].Issues, " "), "PRIVATE-EXPECTED-VALUE") {
				t.Fatalf("report: %+v %v", r, err)
			}
		})
	}
}

func TestAuthorVerifySeededVariants(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "examples", "variants", "quarterly-sales-summary", "task.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, broken := range []bool{false, true} {
		spec := string(data)
		if broken {
			spec = strings.Replace(spec, `fromKey: ".target_region"`, `fromKey: ".absent"`, 1)
		}
		dir := writePreviewFixture(t, map[string]string{"task.yaml": spec})
		r, err := verifyExercises(t.Context(), dir)
		if err != nil || len(r.Exercises) != 1 || len(r.Exercises[0].Seeds) != 3 || (r.Failed == 1) != broken {
			t.Fatalf("broken=%v: %+v %v", broken, r, err)
		}
	}
}

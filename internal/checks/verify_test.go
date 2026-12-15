package checks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gymctl/internal/scenario"
)

func TestVerifyDefinition(t *testing.T) {
	ex := &scenario.Exercise{}
	ex.Spec.Environment.Type = "docker"
	ex.Spec.Environment.Docker = &scenario.DockerSpec{CopyFiles: []scenario.CopyFile{{From: "missing.txt"}}}
	ex.Spec.Checks = []scenario.Check{
		{Name: "constant", Type: "script", Script: "exit 0"},
		{Name: "syntax", Type: "script", Script: "if SECRET-CONTENT; then"},
		{Name: "wrong environment", Type: "jsonpath"},
		{Name: "invalid pattern", Type: "file", Timeout: "0s", ExpectOutput: &scenario.ExpectOutput{Regex: "["}},
	}
	issues := strings.Join(VerifyDefinition(t.Context(), t.TempDir(), ex), "\n")
	for _, want := range []string{"missing.txt", "constant", "Bash syntax", "needs Kubernetes", "invalid check timeout", "invalid output regex", "missing file path"} {
		if !strings.Contains(issues, want) {
			t.Errorf("missing %q in %s", want, issues)
		}
	}
	if strings.Contains(issues, "SECRET-CONTENT") {
		t.Fatal("printed script body")
	}
}

func TestVerifyQuiz(t *testing.T) {
	dir := t.TempDir()
	lab := "```mcq id=q1\n- [ ] One\n- [ ] Two\n```\n"
	write := func(data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "lab.md"), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(lab)
	q := scenario.MCQCheck{ID: "q1", AnswerHash: scenario.HashMCQAnswer("q1", "B")}
	if issues := verifyQuiz(dir, []scenario.MCQCheck{q}); len(issues) > 0 {
		t.Fatal(issues)
	}
	write(strings.Replace(lab, "[ ]", "[x]", 1) + lab + strings.Replace(lab, "q1", "q2", 1))
	q.AnswerHash = scenario.HashMCQAnswer("q1", "C")
	issues := strings.Join(verifyQuiz(dir, []scenario.MCQCheck{q, q, {ID: "q3"}}), "\n")
	for _, want := range []string{"clear selections", "duplicate question in lab.md", "duplicate question in checks.yaml", "no available option", "q2: missing from checks.yaml", "q3: missing from lab.md"} {
		if !strings.Contains(issues, want) {
			t.Errorf("missing %q in %s", want, issues)
		}
	}
}

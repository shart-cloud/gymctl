package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckShowsScriptReasonWithoutCommand(t *testing.T) {
	h := newPracticeHarness(t)
	dir := filepath.Join(tasksDir, "write-rule")
	spec := strings.Replace(failingScriptTaskYAML, `script: "false"`, `script: "echo 'local.rules: no alert on the attack capture'; exit 1"`, 1)
	writeGymFile(t, filepath.Join(dir, "task.yaml"), spec)
	workDir, err := resolveWorkDir("write-rule")
	if err != nil {
		t.Fatal(err)
	}
	writeGymFile(t, filepath.Join(workDir, "local.rules"), "alert tcp any any -> any any (sid:1;)\n")

	out, err := h.run(newCheckCmd(), "write-rule")
	if err == nil || !strings.Contains(out, "rule fires - local.rules: no alert on the attack capture") || strings.Contains(out, "bash -c") {
		t.Fatalf("plain check: %v\n%s", err, out)
	}
	check := newCheckCmd()
	if err := check.Flags().Set("verbose", "true"); err != nil {
		t.Fatal(err)
	}
	if out, err = h.run(check, "write-rule"); err == nil || !strings.Contains(out, "bash -c") {
		t.Fatalf("verbose check: %v\n%s", err, out)
	}
}

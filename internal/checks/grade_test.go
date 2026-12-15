package checks

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"gymctl/internal/scenario"
)

func TestEvaluateRequiresEvidence(t *testing.T) {
	paths := Paths{TaskDir: t.TempDir()}
	ex := &scenario.Exercise{}
	if r, err := Evaluate(t.Context(), ex, paths); err == nil || r.AllPassed() {
		t.Fatalf("empty checks: %+v %v", r, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Evaluate(ctx, ex, paths); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: %v", err)
	}
	if err := os.WriteFile(filepath.Join(paths.TaskDir, "checks.yaml"), []byte("mcqs:\n  - id: q1\n    answer_hash: "+scenario.HashMCQAnswer("q1", "A")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(paths.TaskDir, "lab.md"), []byte("```mcq id=q1\n- [ ] One\n- [x] Two\n```\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := Evaluate(t.Context(), ex, paths)
	if err != nil || r.AllPassed() || r.PracticalCount != 0 || len(r.FailedNames) != 1 || r.FailedNames[0] != "q1" {
		t.Fatalf("quiz only: %+v %v", r, err)
	}
}

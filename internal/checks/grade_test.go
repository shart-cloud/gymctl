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

// An answer whose grader cannot run keeps the exercise from passing, but it
// is listed apart from what the learner got wrong.
func TestEvaluateSeparatesUngradedFromFailed(t *testing.T) {
	f := newGraderFixture(t)
	ex := &scenario.Exercise{}
	ex.Metadata.Name = "drill"
	ex.Spec.Environment.Type = "local"
	wrong := scenario.AnswerField{Key: "count", Prompt: "Packets", Type: "int", Expect: &scenario.AnswerExpect{Value: 3}}
	ex.Spec.Answers = &scenario.AnswerSpec{Fields: []scenario.AnswerField{f.field, wrong}}

	grade := func(filter, count string) Report {
		t.Helper()
		if err := os.WriteFile(filepath.Join(f.paths.Workspace, "answer.txt"), []byte(f.field.Key+"="+filter+"\ncount="+count+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		report, err := Evaluate(context.Background(), ex, f.paths)
		if err != nil {
			t.Fatal(err)
		}
		return report
	}

	report := grade("crash", "3")
	if report.AllPassed() || !report.OnlyUngraded() || len(report.FailedNames) != 0 || len(report.UngradedNames) != 1 {
		t.Fatalf("only a grader failed: %+v", report)
	}
	report = grade("crash", "4")
	if report.OnlyUngraded() || len(report.FailedNames) != 1 || report.FailedNames[0] != "count (Packets)" || len(report.UngradedNames) != 1 {
		t.Fatalf("a wrong answer beside a failed grader: %+v", report)
	}
}

// A reason shared by checks that all need the same file is reported once.
// Two typed answers a grader rejects with the same words are separate
// mistakes and each keeps its reason.
func TestEvaluateMarksBlockedChecks(t *testing.T) {
	f := newGraderFixture(t)
	ex := &scenario.Exercise{}
	ex.Metadata.Name = "drill"
	ex.Spec.Environment.Type = "local"
	second := f.field
	second.Key, second.Prompt = "ack_filter", "Second filter"
	ex.Spec.Answers = &scenario.AnswerSpec{Fields: []scenario.AnswerField{f.field, second}}
	for _, name := range []string{"loads", "fires", "silent"} {
		ex.Spec.Checks = append(ex.Spec.Checks, scenario.Check{Name: name, Type: "script", Script: "echo 'rules file holds 2 rules'; exit 1"})
	}
	if err := os.WriteFile(filepath.Join(f.paths.Workspace, "answer.txt"), []byte("syn_filter=tcp[13] & 2 != 0\nack_filter=tcp[13] & 2 != 0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	paths := f.paths
	paths.CheckDir = f.paths.Workspace
	report, err := Evaluate(context.Background(), ex, paths)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Results) != 5 || len(report.FailedNames) != 5 {
		t.Fatalf("results: %+v", report)
	}
	for i, want := range []string{"", "", "", "loads", "loads"} {
		if got := report.Results[i].BlockedBy; got != want {
			t.Errorf("%s: BlockedBy = %q, want %q", report.Results[i].Name, got, want)
		}
		if report.Results[i].Message == "" {
			t.Errorf("%s lost its reason", report.Results[i].Name)
		}
	}
	if report.Results[0].Message != report.Results[1].Message {
		t.Fatalf("the two answers should share a grader reason: %+v", report.Results[:2])
	}
}

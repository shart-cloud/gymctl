package exam

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadExamFileAndResolveOverride(t *testing.T) {
	examsDir := t.TempDir()
	examSubdir := filepath.Join(examsDir, "gx-ih")
	if err := os.MkdirAll(examSubdir, 0o755); err != nil {
		t.Fatal(err)
	}

	content := `apiVersion: gym.jerry.io/v1
kind: Exam
metadata:
  id: gx-ih
  name: "GIAC Experienced Incident Handler"
spec:
  format: cyberlive
  durationMinutes: 240
  targetChallenges: 25
  passingScorePercent: 71
  defaultBackend: local
  allowedTracks: [gx-ih, sec504]
  objectiveAliases:
    "sec504:2": "1"
  domains:
    - id: "1"
      name: "Incident Containment"
      weight: 50
      objectives:
        - id: "1.1"
          title: "Identify persistence mechanism"
          targetMinutes: 15
    - id: "2"
      name: "Memory Triage"
      weight: 50
`
	if err := os.WriteFile(filepath.Join(examSubdir, "exam.yaml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	def, ok := Resolve("gx-ih", []string{examsDir})
	if !ok {
		t.Fatalf("expected gx-ih to resolve from exam.yaml")
	}
	if def.Name != "GIAC Experienced Incident Handler" {
		t.Fatalf("unexpected name: %q", def.Name)
	}
	if def.DefaultDuration != 240 || def.PassingScorePercent != 71 || def.TargetChallenges != 25 {
		t.Fatalf("unexpected spec values: %+v", def)
	}
	if id, ok := def.AliasDomainID("sec504", "2.3"); !ok || id != "1" {
		t.Fatalf("expected alias sec504:2.3 -> 1, got %q (%v)", id, ok)
	}
	if len(def.Domains) != 2 || len(def.Domains[0].Objectives) != 1 {
		t.Fatalf("unexpected domains: %+v", def.Domains)
	}

	// Built-in fallback still works.
	if _, ok := Resolve("cka", []string{examsDir}); !ok {
		t.Fatalf("expected built-in cka fallback to resolve")
	}
}

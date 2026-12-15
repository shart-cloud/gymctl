package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gymctl/internal/checks"
	"gymctl/internal/scenario"
)

func TestJITProceduralGeneratorAndPrivateKey(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	packRoot := t.TempDir()
	taskDir := filepath.Join(packRoot, "tasks", "gx-ia", "demo-jit")
	if err := os.MkdirAll(taskDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packRoot, "pack.yaml"), []byte("apiVersion: gym.jerry.io/v1\nkind: Pack\nmetadata:\n  name: demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ex := &scenario.Exercise{
		Metadata: scenario.ExerciseMeta{
			Name:  "demo-jit",
			Title: "JIT Demo",
			Track: "gx-ia",
		},
		Spec: scenario.ExerciseSpec{
			Difficulty:  "intermediate",
			Description: "Inspect the generated artifact.",
			Environment: scenario.EnvironmentSpec{Type: "local"},
			Generator: &scenario.GeneratorSpec{
				Command: []string{
					"sh", "-c",
					`printf 'seed=%s\n' "$GYM_SEED" > "$GYM_GEN_OUT/sample.pcap" && printf '{"seed_val":"%s"}\n' "$GYM_SEED" > "$GYM_GEN_OUT/sample.answer-key.json"`,
				},
				AnswerKey: "sample.answer-key.json",
			},
			Answers: &scenario.AnswerSpec{
				File:   "answer.txt",
				Format: "kv",
				Fields: []scenario.AnswerField{
					{
						Key:    "seed_val",
						Prompt: "The generated seed value",
						Type:   "string",
						Expect: &scenario.AnswerExpect{FromKey: ".seed_val"},
					},
				},
			},
		},
	}

	// Start with seed 12345
	ws, err := prepareLocalWorkspaceWithOptions(context.Background(), ex, taskDir, localWorkspaceOptions{Fresh: true, Seed: 12345})
	if err != nil {
		t.Fatalf("prepareLocalWorkspaceWithOptions(12345): %v", err)
	}

	// Workspace must have sample.pcap and MUST NOT contain answer key!
	pcapBytes, err := os.ReadFile(filepath.Join(ws, "artifacts", "sample.pcap"))
	if err != nil {
		t.Fatalf("missing generated artifact: %v", err)
	}
	if strings.TrimSpace(string(pcapBytes)) != "seed=12345" {
		t.Fatalf("unexpected artifact contents: %q", string(pcapBytes))
	}
	if _, err := os.Stat(filepath.Join(ws, "artifacts", "sample.answer-key.json")); err == nil {
		t.Fatalf("answer key leaked into student workspace!")
	}

	// Private key resolves outside workspace.
	keyPath := resolveExerciseAnswerKey(ex, taskDir)
	if keyPath == "" || strings.HasPrefix(keyPath, ws) {
		t.Fatalf("expected private answer key outside workspace, got %q", keyPath)
	}

	// Correct answer for seed 12345 passes.
	if err := os.WriteFile(filepath.Join(ws, "answer.txt"), []byte("seed_val=12345\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, passed := checks.RunAnswerChecks(ex, ws, keyPath); !passed {
		t.Fatalf("expected seed 12345 answer to pass")
	}

	// Re-seeding with 99999 archives old answer.txt and rotates private key!
	ws2, err := prepareLocalWorkspaceWithOptions(context.Background(), ex, taskDir, localWorkspaceOptions{Fresh: true, Seed: 99999})
	if err != nil {
		t.Fatalf("prepareLocalWorkspaceWithOptions(99999): %v", err)
	}
	pcapBytes2, _ := os.ReadFile(filepath.Join(ws2, "artifacts", "sample.pcap"))
	if strings.TrimSpace(string(pcapBytes2)) != "seed=99999" {
		t.Fatalf("expected regenerated seed=99999, got %q", string(pcapBytes2))
	}

	// Stale answer 12345 fails against seed 99999; 99999 passes.
	if err := os.WriteFile(filepath.Join(ws2, "answer.txt"), []byte("seed_val=12345\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	keyPath2 := resolveExerciseAnswerKey(ex, taskDir)
	if _, passed := checks.RunAnswerChecks(ex, ws2, keyPath2); passed {
		t.Fatalf("stale answer 12345 should not pass for seed 99999")
	}
	if err := os.WriteFile(filepath.Join(ws2, "answer.txt"), []byte("seed_val=99999\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, passed := checks.RunAnswerChecks(ex, ws2, keyPath2); !passed {
		t.Fatalf("expected seed 99999 answer to pass")
	}
}

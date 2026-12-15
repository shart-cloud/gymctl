package cli

import (
	"context"
	"fmt"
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

func TestVariantWorkspaceResume(t *testing.T) {
	tempGymHome(t)
	dir := filepath.Join("..", "..", "examples", "variants", "quarterly-sales-summary")
	ex, err := scenario.LoadExerciseFile(filepath.Join(dir, "task.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	ws, err := prepareLocalWorkspaceWithOptions(context.Background(), ex, dir, localWorkspaceOptions{Seed: 4242})
	if err != nil {
		t.Fatal(err)
	}
	state, err := loadAttemptState(ex.Metadata.Name)
	if err != nil || state == nil || state.Seed != 4242 {
		t.Fatalf("seeded workspace: %+v, %v", state, err)
	}
	read := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	csv := filepath.Join(ws, "artifacts", "sales.csv")
	data, key := read(csv), read(state.AnswerKeyPath)
	if err := os.Remove(state.AnswerKeyPath); err != nil {
		t.Fatal(err)
	}
	if _, err := prepareLocalWorkspace(ex, dir, false); err != nil {
		t.Fatal(err)
	}
	if read(csv) != data || read(state.AnswerKeyPath) != key {
		t.Fatal("resume changed the generated problem or key")
	}
}

func TestDeclarativeGeneratorReproducibilityPrivateKeyAndGrading(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	examplePath := filepath.Join("..", "..", "examples", "variants", "quarterly-sales-summary", "task.yaml")
	ex, err := scenario.LoadExerciseFile(examplePath)
	if err != nil {
		t.Fatalf("LoadExerciseFile(%s): %v", examplePath, err)
	}
	taskDir := filepath.Dir(examplePath)

	ws1 := t.TempDir()
	artDir1 := filepath.Join(ws1, workspaceArtifactsDir)
	st1, err := runExerciseGenerator(context.Background(), ex, taskDir, artDir1, 4242, nil)
	if err != nil {
		t.Fatalf("runExerciseGenerator(4242): %v", err)
	}
	if !st1.Generated || st1.Seed != 4242 {
		t.Fatalf("unexpected attempt state: %+v", st1)
	}
	if st1.AnswerKeyPath == "" || strings.HasPrefix(st1.AnswerKeyPath, ws1) {
		t.Fatalf("expected private answer key outside workspace, got %q", st1.AnswerKeyPath)
	}
	if info, err := os.Stat(st1.AnswerKeyPath); err != nil {
		t.Fatalf("stat private answer key: %v", err)
	} else if info.Mode().Perm() != 0o600 {
		t.Fatalf("private answer key permissions = %o, want 0600", info.Mode().Perm())
	}

	// Ensure no answer key file leaked into the learner workspace.
	entries, err := os.ReadDir(artDir1)
	if err != nil {
		t.Fatalf("read artifacts dir: %v", err)
	}
	for _, entry := range entries {
		if isAnswerKeyFile(entry.Name()) {
			t.Fatalf("answer key leaked into learner workspace: %s", entry.Name())
		}
	}

	// Re-running with the same seed reproduces identical artifacts and key.
	keyBytes1, err := os.ReadFile(st1.AnswerKeyPath)
	if err != nil {
		t.Fatal(err)
	}
	sales1, err := os.ReadFile(filepath.Join(artDir1, "sales.csv"))
	if err != nil {
		t.Fatal(err)
	}
	brief1, err := os.ReadFile(filepath.Join(artDir1, "brief.txt"))
	if err != nil {
		t.Fatal(err)
	}

	wsSame := t.TempDir()
	artDirSame := filepath.Join(wsSame, workspaceArtifactsDir)
	stSame, err := runExerciseGenerator(context.Background(), ex, taskDir, artDirSame, 4242, nil)
	if err != nil {
		t.Fatalf("runExerciseGenerator(4242) repeat: %v", err)
	}
	salesSame, _ := os.ReadFile(filepath.Join(artDirSame, "sales.csv"))
	briefSame, _ := os.ReadFile(filepath.Join(artDirSame, "brief.txt"))
	keyBytesSame, _ := os.ReadFile(stSame.AnswerKeyPath)
	if string(sales1) != string(salesSame) || string(brief1) != string(briefSame) || string(keyBytes1) != string(keyBytesSame) {
		t.Fatalf("same seed did not reproduce identical artifacts and private answer key")
	}

	// Private key resolves via resolveExerciseAnswerKey and grades learner answers.
	keyPath := resolveExerciseAnswerKey(ex, taskDir)
	if keyPath != stSame.AnswerKeyPath {
		t.Fatalf("resolveExerciseAnswerKey = %q, want %q", keyPath, stSame.AnswerKeyPath)
	}

	// Solve strictly from workspace artifacts and verify full grading passes.
	ans4242 := solveQuarterlySalesForTest(t, artDir1)
	if err := os.WriteFile(filepath.Join(ws1, "answer.txt"), []byte(ans4242), 0o644); err != nil {
		t.Fatal(err)
	}
	if results, passed := checks.RunAnswerChecks(ex, ws1, keyPath); !passed {
		t.Fatalf("expected seed 4242 answers to pass, got %+v", results)
	}

	// Wrong answer fails without leaking expected answer.
	if err := os.WriteFile(filepath.Join(ws1, "answer.txt"), []byte("target_region=nowhere\ntarget_units=1\ntotal_revenue=1\navg_region_units=1\nfeatured_regions=nowhere\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if results, passed := checks.RunAnswerChecks(ex, ws1, keyPath); passed {
		t.Fatalf("expected wrong answers to fail")
	} else {
		for _, r := range results {
			if r.Passed {
				t.Fatalf("unexpected passing check on wrong answers: %+v", r)
			}
		}
	}

	// Re-seeding rotates the private answer key and invalidates stale answers.
	ws2 := t.TempDir()
	artDir2 := filepath.Join(ws2, workspaceArtifactsDir)
	if _, err := runExerciseGenerator(context.Background(), ex, taskDir, artDir2, 7777, nil); err != nil {
		t.Fatalf("runExerciseGenerator(7777): %v", err)
	}
	keyPath2 := resolveExerciseAnswerKey(ex, taskDir)
	if err := os.WriteFile(filepath.Join(ws2, "answer.txt"), []byte(ans4242), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, passed := checks.RunAnswerChecks(ex, ws2, keyPath2); passed {
		t.Fatalf("stale seed 4242 answer should not pass for seed 7777")
	}
	ans7777 := solveQuarterlySalesForTest(t, artDir2)
	if err := os.WriteFile(filepath.Join(ws2, "answer.txt"), []byte(ans7777), 0o644); err != nil {
		t.Fatal(err)
	}
	if results, passed := checks.RunAnswerChecks(ex, ws2, keyPath2); !passed {
		t.Fatalf("expected seed 7777 answer to pass, got %+v", results)
	}
}

func TestDeclarativeGeneratorSafetyErrorsPreserveExistingArtifacts(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	dst := filepath.Join(t.TempDir(), workspaceArtifactsDir)
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(dst, "existing.txt")
	if err := os.WriteFile(sentinel, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}

	badEx := &scenario.Exercise{
		Metadata: scenario.ExerciseMeta{Name: "bad-declarative"},
		Spec: scenario.ExerciseSpec{
			Environment: scenario.EnvironmentSpec{Type: "local"},
			Generator: &scenario.GeneratorSpec{
				Mode: scenario.GeneratorModeDeclarative,
				Variants: &scenario.VariantSpec{
					Choices: []scenario.VariantChoice{
						{Name: "p", Values: []any{"../escape.txt"}},
					},
					Artifacts: []scenario.VariantArtifact{
						{Path: "{{ .choices.p }}", Template: "bad"},
					},
				},
			},
		},
	}

	if _, err := runExerciseGenerator(context.Background(), badEx, t.TempDir(), dst, 123, nil); err == nil {
		t.Fatalf("expected escaping path error")
	}
	if raw, err := os.ReadFile(sentinel); err != nil || string(raw) != "keep" {
		t.Fatalf("failed generator run corrupted existing artifacts: err=%v content=%q", err, string(raw))
	}
}

func TestGeneratorFallbackStaticDefaults(t *testing.T) {
	trueVal := true
	falseVal := false

	cmdGen := &scenario.GeneratorSpec{Command: []string{"echo", "ok"}}
	if !generatorFallbackStatic(cmdGen) {
		t.Fatalf("expected script generator to default fallbackStatic=true")
	}
	cmdNoFallback := &scenario.GeneratorSpec{Command: []string{"echo", "ok"}, FallbackStatic: &falseVal}
	if generatorFallbackStatic(cmdNoFallback) {
		t.Fatalf("expected explicit fallbackStatic=false to be honored for command generator")
	}

	declGen := &scenario.GeneratorSpec{Variants: &scenario.VariantSpec{}}
	if generatorFallbackStatic(declGen) {
		t.Fatalf("expected declarative generator to default fallbackStatic=false")
	}
	declExplicit := &scenario.GeneratorSpec{Variants: &scenario.VariantSpec{}, FallbackStatic: &trueVal}
	if !generatorFallbackStatic(declExplicit) {
		t.Fatalf("expected explicit fallbackStatic=true to be honored for declarative generator")
	}
}

func solveQuarterlySalesForTest(t *testing.T, artDir string) string {
	t.Helper()

	briefBytes, err := os.ReadFile(filepath.Join(artDir, "brief.txt"))
	if err != nil {
		t.Fatalf("read brief.txt: %v", err)
	}
	var targetRegion, featuredRegions string
	for _, line := range strings.Split(string(briefBytes), "\n") {
		if v, ok := strings.CutPrefix(line, "Target Region: "); ok {
			targetRegion = strings.TrimSpace(v)
		}
		if v, ok := strings.CutPrefix(line, "Featured Regions: "); ok {
			featuredRegions = strings.TrimSpace(v)
		}
	}

	csvBytes, err := os.ReadFile(filepath.Join(artDir, "sales.csv"))
	if err != nil {
		t.Fatalf("read sales.csv: %v", err)
	}
	regionUnits := map[string]int64{}
	var totalUnits, totalRevenue int64
	for i, line := range strings.Split(strings.TrimSpace(string(csvBytes)), "\n") {
		if i == 0 {
			continue
		}
		parts := strings.Split(line, ",")
		if len(parts) != 4 {
			t.Fatalf("unexpected csv line %q", line)
		}
		var units, price int64
		if _, err := fmt.Sscanf(parts[2], "%d", &units); err != nil {
			t.Fatalf("parse units %q: %v", parts[2], err)
		}
		if _, err := fmt.Sscanf(parts[3], "%d", &price); err != nil {
			t.Fatalf("parse price %q: %v", parts[3], err)
		}
		regionUnits[parts[0]] += units
		totalUnits += units
		totalRevenue += units * price
	}

	return fmt.Sprintf(
		"target_region=%s\ntarget_units=%d\ntotal_revenue=%d\navg_region_units=%.2f\nfeatured_regions=%s\n",
		targetRegion,
		regionUnits[targetRegion],
		totalRevenue,
		float64(totalUnits)/4.0,
		featuredRegions,
	)
}

package variants

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"gymctl/internal/checks"
	"gymctl/internal/scenario"
)

func intPtr(v int) *int       { return &v }
func int64Ptr(v int64) *int64 { return &v }

func TestGenerateReproducibilityAndVariation(t *testing.T) {
	spec := &scenario.VariantSpec{
		Choices: []scenario.VariantChoice{
			{Name: "region", Values: []any{"north", "south", "east", "west"}},
			{Name: "picked", Values: []any{"a", "b", "c", "d", "e"}, Count: intPtr(3)},
			{Name: "qty", Range: &scenario.VariantIntRange{Min: 100, Max: 500, Step: int64Ptr(25)}},
			{Name: "ids", Range: &scenario.VariantIntRange{Min: 1000, Max: 1000000, Step: int64Ptr(1)}, Count: intPtr(4)},
			{Name: "bundle", Values: []any{
				map[string]any{"code": "NA", "tax": 1000000.0},
				map[string]any{"code": "EU", "tax": 2000000.0},
			}},
		},
		Artifacts: []scenario.VariantArtifact{
			{
				Path: "data.txt",
				Template: "seed={{ .seed }}\nregion={{ .choices.region }}\npicked={{ join .choices.picked \",\" }}\n" +
					"qty={{ .choices.qty }}\nids={{ join .choices.ids \",\" }}\ncode={{ .choices.bundle.code }}\ntax={{ .choices.bundle.tax }}\n",
			},
		},
		AnswerKey: map[string]any{
			"region":    "{{ .choices.region }}",
			"qty_times": "{{ mul .choices.qty 2 }}",
			"data_hash": `{{ index .artifacts "data.txt" | sha256 }}`,
		},
	}

	r1, err := Generate(spec, Options{ExerciseName: "demo", Seed: 12345})
	if err != nil {
		t.Fatalf("Generate(12345) first run: %v", err)
	}
	r2, err := Generate(spec, Options{ExerciseName: "demo", Seed: 12345})
	if err != nil {
		t.Fatalf("Generate(12345) second run: %v", err)
	}

	if !bytes.Equal(r1.Artifacts[0].Content, r2.Artifacts[0].Content) {
		t.Fatalf("same seed produced different artifact:\n%s\nvs\n%s", r1.Artifacts[0].Content, r2.Artifacts[0].Content)
	}
	if !bytes.Equal(r1.AnswerKeyJSON, r2.AnswerKeyJSON) {
		t.Fatalf("same seed produced different answer key:\n%s\nvs\n%s", r1.AnswerKeyJSON, r2.AnswerKeyJSON)
	}

	// Large integer float64 from YAML/JSON must format as integer, not scientific notation.
	if strings.Contains(string(r1.Artifacts[0].Content), "e+") {
		t.Fatalf("unexpected scientific notation in artifact:\n%s", r1.Artifacts[0].Content)
	}

	// Verify distinct sampling without replacement for both values and range choices.
	for _, key := range []string{"picked", "ids"} {
		items, ok := r1.Choices[key].([]any)
		if !ok {
			t.Fatalf("choice %q expected []any, got %T", key, r1.Choices[key])
		}
		seen := map[string]bool{}
		for _, item := range items {
			s := fmt.Sprint(item)
			if seen[s] {
				t.Fatalf("choice %q returned duplicate item %q in %v", key, s, items)
			}
			seen[s] = true
		}
	}

	// Different seed should vary output.
	r3, err := Generate(spec, Options{ExerciseName: "demo", Seed: 54321})
	if err != nil {
		t.Fatalf("Generate(54321): %v", err)
	}
	if bytes.Equal(r1.Artifacts[0].Content, r3.Artifacts[0].Content) {
		t.Fatalf("expected different seed to produce different output")
	}
}

func TestGenerateRejectsAnswerKeyAccessInArtifactTemplate(t *testing.T) {
	spec := &scenario.VariantSpec{
		Choices: []scenario.VariantChoice{
			{Name: "x", Values: []any{"secret"}},
		},
		Artifacts: []scenario.VariantArtifact{
			{Path: "leak.txt", Template: "{{ .answerKey.x }}"},
		},
		AnswerKey: map[string]any{
			"x": "{{ .choices.x }}",
		},
	}

	if _, err := Generate(spec, Options{ExerciseName: "demo", Seed: 42}); err == nil {
		t.Fatalf("expected error when artifact template accesses .answerKey")
	}
}

func TestGenerateRejectsTemplatedPathEscapeAndCollision(t *testing.T) {
	t.Run("templated path traversal", func(t *testing.T) {
		spec := &scenario.VariantSpec{
			Choices: []scenario.VariantChoice{
				{Name: "p", Values: []any{"../escape.txt"}},
			},
			Artifacts: []scenario.VariantArtifact{
				{Path: "{{ .choices.p }}", Template: "nope"},
			},
		}
		_, err := Generate(spec, Options{ExerciseName: "demo", Seed: 1})
		if err == nil || !strings.Contains(err.Error(), "escapes target directory") {
			t.Fatalf("expected escape error, got %v", err)
		}
	})

	t.Run("templated path reserved answer-key name", func(t *testing.T) {
		spec := &scenario.VariantSpec{
			Choices: []scenario.VariantChoice{
				{Name: "p", Values: []any{"sub/data.answer-key.json"}},
			},
			Artifacts: []scenario.VariantArtifact{
				{Path: "{{ .choices.p }}", Template: "{}"},
			},
		}
		_, err := Generate(spec, Options{ExerciseName: "demo", Seed: 1})
		if err == nil || !strings.Contains(err.Error(), "reserved answer-key naming") {
			t.Fatalf("expected reserved answer-key error, got %v", err)
		}
	})

	t.Run("templated path collision", func(t *testing.T) {
		spec := &scenario.VariantSpec{
			Choices: []scenario.VariantChoice{
				{Name: "name", Values: []any{"report"}},
			},
			Artifacts: []scenario.VariantArtifact{
				{Path: "{{ .choices.name }}.csv", Template: "a"},
				{Path: "Report.csv", Template: "b"},
			},
		}
		_, err := Generate(spec, Options{ExerciseName: "demo", Seed: 1})
		if err == nil || !strings.Contains(err.Error(), "output path collision") {
			t.Fatalf("expected collision error, got %v", err)
		}
	})

	t.Run("templated file vs directory collision", func(t *testing.T) {
		spec := &scenario.VariantSpec{
			Choices: []scenario.VariantChoice{
				{Name: "dir", Values: []any{"batch"}},
			},
			Artifacts: []scenario.VariantArtifact{
				{Path: "{{ .choices.dir }}/a.csv", Template: "a"},
				{Path: "{{ .choices.dir }}", Template: "b"},
			},
		}
		_, err := Generate(spec, Options{ExerciseName: "demo", Seed: 1})
		if err == nil || !strings.Contains(err.Error(), "output path collision") {
			t.Fatalf("expected file/dir collision error, got %v", err)
		}
	})
}

func TestGenerateTemplateFileConfinement(t *testing.T) {
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("TOP-SECRET"), 0o644); err != nil {
		t.Fatal(err)
	}

	taskDir := t.TempDir()
	tmplDir := filepath.Join(taskDir, "templates")
	if err := os.MkdirAll(tmplDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmplDir, "ok.tmpl"), []byte("val={{ .choices.v }}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(tmplDir, "escape.tmpl")); err != nil {
		t.Fatal(err)
	}

	goodSpec := &scenario.VariantSpec{
		Choices: []scenario.VariantChoice{{Name: "v", Values: []any{"hello"}}},
		Artifacts: []scenario.VariantArtifact{
			{Path: "out.txt", TemplateFile: "templates/ok.tmpl"},
		},
	}
	res, err := Generate(goodSpec, Options{ExerciseName: "demo", TaskDir: taskDir, Seed: 7})
	if err != nil {
		t.Fatalf("expected confined templateFile to succeed, got %v", err)
	}
	if string(res.Artifacts[0].Content) != "val=hello\n" {
		t.Fatalf("unexpected content %q", res.Artifacts[0].Content)
	}

	badSpec := &scenario.VariantSpec{
		Choices: []scenario.VariantChoice{{Name: "v", Values: []any{"hello"}}},
		Artifacts: []scenario.VariantArtifact{
			{Path: "out.txt", TemplateFile: "templates/escape.tmpl"},
		},
	}
	if _, err := Generate(badSpec, Options{ExerciseName: "demo", TaskDir: taskDir, Seed: 7}); err == nil || !strings.Contains(err.Error(), "escapes task directory") {
		t.Fatalf("expected symlink templateFile escape error, got %v", err)
	}
}

func TestWriteArtifactsRefusesSymlinks(t *testing.T) {
	outside := t.TempDir()
	dst := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dst, "linked")); err != nil {
		t.Fatal(err)
	}

	err := WriteArtifacts(dst, []Artifact{
		{RelPath: "linked/pwn.txt", Content: []byte("bad")},
	})
	if err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("expected symlink traversal rejection, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(outside, "pwn.txt")); statErr == nil {
		t.Fatalf("file was written outside dst through symlink")
	}
}

func TestTemplateMathAndHelpers(t *testing.T) {
	spec := &scenario.VariantSpec{
		Choices: []scenario.VariantChoice{
			{Name: "a", Values: []any{15}},
			{Name: "b", Values: []any{4}},
			{Name: "tags", Values: []any{[]any{"zeta", "alpha"}}},
		},
		Artifacts: []scenario.VariantArtifact{
			{
				Path: "calc.txt",
				Template: "add={{ add .choices.a .choices.b }} sub={{ sub .choices.a .choices.b }} " +
					"mul={{ mul .choices.a .choices.b }} div={{ div .choices.a .choices.b }} " +
					"mod={{ mod .choices.a .choices.b }} min={{ min .choices.a .choices.b }} " +
					"max={{ max .choices.a .choices.b }} round={{ round (div .choices.a .choices.b) 1 }} " +
					"sorted={{ join (sortStrings .choices.tags) \",\" }} up={{ upper \"ok\" }}",
			},
		},
	}

	res, err := Generate(spec, Options{ExerciseName: "math", Seed: 1})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	want := "add=19 sub=11 mul=60 div=3.75 mod=3 min=4 max=15 round=3.8 sorted=alpha,zeta up=OK"
	if got := string(res.Artifacts[0].Content); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	divZero := &scenario.VariantSpec{
		Choices:   []scenario.VariantChoice{{Name: "a", Values: []any{10}}},
		Artifacts: []scenario.VariantArtifact{{Path: "x.txt", Template: "{{ div .choices.a 0 }}"}},
	}
	if _, err := Generate(divZero, Options{ExerciseName: "math", Seed: 1}); err == nil || !strings.Contains(err.Error(), "division by zero") {
		t.Fatalf("expected division by zero error, got %v", err)
	}
}

func TestWorkedExampleSameSeedAndActualGrading(t *testing.T) {
	examplePath := filepath.Join("..", "..", "examples", "variants", "quarterly-sales-summary", "task.yaml")
	ex, err := scenario.LoadExerciseFile(examplePath)
	if err != nil {
		t.Fatalf("LoadExerciseFile: %v", err)
	}

	// Same seed produces identical artifacts and answer key.
	resA1, err := Generate(ex.Spec.Generator.Variants, Options{
		ExerciseName: ex.Metadata.Name,
		TaskDir:      filepath.Dir(examplePath),
		Seed:         202604,
	})
	if err != nil {
		t.Fatalf("Generate(202604) #1: %v", err)
	}
	resA2, err := Generate(ex.Spec.Generator.Variants, Options{
		ExerciseName: ex.Metadata.Name,
		TaskDir:      filepath.Dir(examplePath),
		Seed:         202604,
	})
	if err != nil {
		t.Fatalf("Generate(202604) #2: %v", err)
	}
	if len(resA1.Artifacts) != 2 {
		t.Fatalf("expected 2 artifacts, got %d", len(resA1.Artifacts))
	}
	for i := range resA1.Artifacts {
		if resA1.Artifacts[i].RelPath != resA2.Artifacts[i].RelPath || !bytes.Equal(resA1.Artifacts[i].Content, resA2.Artifacts[i].Content) {
			t.Fatalf("artifact %d differed for same seed", i)
		}
	}
	if !bytes.Equal(resA1.AnswerKeyJSON, resA2.AnswerKeyJSON) {
		t.Fatalf("answer key differed for same seed")
	}

	// Write learner artifacts into workspace and private key into separate state dir.
	ws := t.TempDir()
	artDir := filepath.Join(ws, "artifacts")
	if err := WriteArtifacts(artDir, resA1.Artifacts); err != nil {
		t.Fatalf("WriteArtifacts: %v", err)
	}
	privateDir := t.TempDir()
	keyPath := filepath.Join(privateDir, "answer-key.json")
	if err := os.WriteFile(keyPath, resA1.AnswerKeyJSON, 0o600); err != nil {
		t.Fatal(err)
	}

	// Solve strictly from the learner artifacts (never reading the answer key).
	answerContent := solveSalesSummaryFromWorkspace(t, artDir)
	if err := os.WriteFile(filepath.Join(ws, "answer.txt"), []byte(answerContent), 0o644); err != nil {
		t.Fatal(err)
	}

	results, passed := checks.RunAnswerChecks(ex, ws, keyPath)
	if !passed {
		t.Fatalf("expected worked example grading to pass, got %+v", results)
	}

	// Verify another seed changes the key so the old answer fails grading.
	resB, err := Generate(ex.Spec.Generator.Variants, Options{
		ExerciseName: ex.Metadata.Name,
		TaskDir:      filepath.Dir(examplePath),
		Seed:         999123,
	})
	if err != nil {
		t.Fatalf("Generate(999123): %v", err)
	}
	keyPathB := filepath.Join(privateDir, "answer-key-b.json")
	if err := os.WriteFile(keyPathB, resB.AnswerKeyJSON, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, passedB := checks.RunAnswerChecks(ex, ws, keyPathB); passedB {
		t.Fatalf("stale answer from seed 202604 should not pass seed 999123")
	}
}

func solveSalesSummaryFromWorkspace(t *testing.T, artDir string) string {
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
	if targetRegion == "" || featuredRegions == "" {
		t.Fatalf("failed to parse brief.txt:\n%s", briefBytes)
	}

	csvBytes, err := os.ReadFile(filepath.Join(artDir, "sales.csv"))
	if err != nil {
		t.Fatalf("read sales.csv: %v", err)
	}
	rows, err := csv.NewReader(bytes.NewReader(csvBytes)).ReadAll()
	if err != nil {
		t.Fatalf("parse sales.csv: %v", err)
	}

	regionUnits := map[string]int64{}
	var totalUnits, totalRevenue int64
	for _, row := range rows[1:] {
		region := row[0]
		units, err := strconv.ParseInt(row[2], 10, 64)
		if err != nil {
			t.Fatalf("parse units %q: %v", row[2], err)
		}
		price, err := strconv.ParseInt(row[3], 10, 64)
		if err != nil {
			t.Fatalf("parse unit_price %q: %v", row[3], err)
		}
		regionUnits[region] += units
		totalUnits += units
		totalRevenue += units * price
	}

	avg := float64(totalUnits) / 4.0
	return fmt.Sprintf(
		"target_region=%s\ntarget_units=%d\ntotal_revenue=%d\navg_region_units=%.2f\nfeatured_regions=%s\n",
		targetRegion,
		regionUnits[targetRegion],
		totalRevenue,
		avg,
		featuredRegions,
	)
}

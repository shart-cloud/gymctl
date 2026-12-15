package scenario

import (
	"path/filepath"
	"strings"
	"testing"
)

func baseExerciseYAML(envType, generatorBlock string) []byte {
	var b strings.Builder
	b.WriteString("apiVersion: gym.jerry.io/v1\n")
	b.WriteString("kind: Exercise\n")
	b.WriteString("metadata:\n")
	b.WriteString("  name: demo-variants\n")
	b.WriteString("  title: Demo Variants\n")
	b.WriteString("  track: data-ops\n")
	b.WriteString("spec:\n")
	b.WriteString("  difficulty: beginner\n")
	b.WriteString("  description: Aggregate the generated data.\n")
	b.WriteString("  environment:\n")
	b.WriteString("    type: " + envType + "\n")
	if generatorBlock != "" {
		b.WriteString(generatorBlock)
	}
	b.WriteString("  answers:\n")
	b.WriteString("    file: answer.txt\n")
	b.WriteString("    format: kv\n")
	b.WriteString("    fields:\n")
	b.WriteString("      - key: total\n")
	b.WriteString("        type: int\n")
	b.WriteString("        expect:\n")
	b.WriteString("          fromKey: \".total\"\n")
	b.WriteString("  hints:\n")
	b.WriteString("    - cost: 10\n")
	b.WriteString("      content: Sum the rows.\n")
	return []byte(b.String())
}

func TestValidateExerciseYAMLGeneratorModes(t *testing.T) {
	tests := []struct {
		name      string
		envType   string
		generator string
		wantErr   string
	}{
		{
			name:      "adaptive difficulty needs a generator",
			envType:   "local",
			generator: "  adaptive: true\n",
			wantErr:   "adaptive difficulty requires",
		},
		{
			name:    "legacy script command without explicit mode",
			envType: "local",
			generator: `  generator:
    command: ["python3", "gen.py", "--seed", "$GYM_SEED"]
    answerKey: "sample.answer-key.json"
`,
		},
		{
			name:    "explicit command mode",
			envType: "local",
			generator: `  generator:
    mode: command
    command: ["sh", "-c", "echo ok"]
`,
		},
		{
			name:    "declarative mode without explicit mode",
			envType: "local",
			generator: `  generator:
    variants:
      choices:
        - name: region
          values: ["north", "south"]
        - name: count_val
          range: {min: 10, max: 30, step: 5}
      artifacts:
        - path: "data.txt"
          template: "region={{ .choices.region }}\n"
      answerKey:
        total: "{{ .choices.count_val }}"
`,
		},
		{
			name:    "declarative mode with explicit mode",
			envType: "local",
			generator: `  generator:
    mode: declarative
    variants:
      choices:
        - name: item
          values: ["a", "b", "c"]
          count: 2
      artifacts:
        - path: "reports/summary.txt"
          template: "{{ join .choices.item \",\" }}\n"
`,
		},
		{
			name:    "both command and variants rejected",
			envType: "local",
			generator: `  generator:
    command: ["sh", "-c", "echo hi"]
    variants:
      choices:
        - name: x
          values: ["a"]
      artifacts:
        - path: "a.txt"
          template: "hi"
`,
			wantErr: "schema validation failed",
		},
		{
			name:    "empty generator rejected",
			envType: "local",
			generator: `  generator: {}
`,
			wantErr: "schema validation failed",
		},
		{
			name:    "mode declarative with command rejected",
			envType: "local",
			generator: `  generator:
    mode: declarative
    command: ["sh", "-c", "echo hi"]
`,
			wantErr: "requires variants",
		},
		{
			name:    "mode command with variants rejected",
			envType: "local",
			generator: `  generator:
    mode: command
    variants:
      choices:
        - name: x
          values: ["a"]
      artifacts:
        - path: "a.txt"
          template: "hi"
`,
			wantErr: "requires non-empty command",
		},
		{
			name:    "declarative variants on non-local environment rejected",
			envType: "docker",
			generator: `  generator:
    mode: declarative
    variants:
      choices:
        - name: x
          values: ["a"]
      artifacts:
        - path: "a.txt"
          template: "hi"
`,
			wantErr: "only supported for local exercises",
		},
		{
			name:    "duplicate choice name rejected",
			envType: "local",
			generator: `  generator:
    variants:
      choices:
        - name: region
          values: ["north"]
        - name: region
          values: ["south"]
      artifacts:
        - path: "a.txt"
          template: "{{ .choices.region }}"
`,
			wantErr: "duplicate choice name",
		},
		{
			name:    "null element in choice values rejected",
			envType: "local",
			generator: `  generator:
    variants:
      choices:
        - name: region
          values: ["north", null]
      artifacts:
        - path: "a.txt"
          template: "{{ .choices.region }}"
`,
			wantErr: "must not be null",
		},
		{
			name:    "range min greater than max rejected",
			envType: "local",
			generator: `  generator:
    variants:
      choices:
        - name: qty
          range: {min: 50, max: 10}
      artifacts:
        - path: "a.txt"
          template: "{{ .choices.qty }}"
`,
			wantErr: "min (50) must be <= max (10)",
		},
		{
			name:    "choice count exceeding available values rejected",
			envType: "local",
			generator: `  generator:
    variants:
      choices:
        - name: regions
          count: 3
          values: ["north", "south"]
      artifacts:
        - path: "a.txt"
          template: "{{ join .choices.regions \",\" }}"
`,
			wantErr: "exceeds available options",
		},
		{
			name:    "choice count exceeding range cardinality rejected",
			envType: "local",
			generator: `  generator:
    variants:
      choices:
        - name: nums
          count: 4
          range: {min: 10, max: 20, step: 5}
      artifacts:
        - path: "a.txt"
          template: "{{ join .choices.nums \",\" }}"
`,
			wantErr: "exceeds available options (3)",
		},
		{
			name:    "escaping artifact path rejected",
			envType: "local",
			generator: `  generator:
    variants:
      choices:
        - name: x
          values: ["a"]
      artifacts:
        - path: "../escape.txt"
          template: "bad"
`,
			wantErr: "escapes target directory",
		},
		{
			name:    "absolute artifact path rejected",
			envType: "local",
			generator: `  generator:
    variants:
      choices:
        - name: x
          values: ["a"]
      artifacts:
        - path: "/tmp/escape.txt"
          template: "bad"
`,
			wantErr: "must be relative",
		},
		{
			name:    "reserved answer-key artifact filename rejected",
			envType: "local",
			generator: `  generator:
    variants:
      choices:
        - name: x
          values: ["a"]
      artifacts:
        - path: "data.answer-key.json"
          template: "{}"
`,
			wantErr: "reserved answer-key naming",
		},
		{
			name:    "escaping templateFile rejected",
			envType: "local",
			generator: `  generator:
    variants:
      choices:
        - name: x
          values: ["a"]
      artifacts:
        - path: "out.txt"
          templateFile: "../../etc/passwd"
`,
			wantErr: "escapes target directory",
		},
		{
			name:    "duplicate normalized artifact path collision rejected",
			envType: "local",
			generator: `  generator:
    variants:
      choices:
        - name: x
          values: ["a"]
      artifacts:
        - path: "sales.csv"
          template: "a"
        - path: "./Sales.csv"
          template: "b"
`,
			wantErr: "output path collision",
		},
		{
			name:    "file vs directory prefix collision rejected",
			envType: "local",
			generator: `  generator:
    variants:
      choices:
        - name: x
          values: ["a"]
      artifacts:
        - path: "reports"
          template: "a"
        - path: "reports/q1.csv"
          template: "b"
`,
			wantErr: "output path collision",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateExerciseYAML(baseExerciseYAML(tc.envType, tc.generator))
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("expected valid exercise, got error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.wantErr)
			}
		})
	}
}

func TestWorkedExampleValidates(t *testing.T) {
	examplePath := filepath.Join("..", "..", "examples", "variants", "quarterly-sales-summary", "task.yaml")
	ex, err := LoadExerciseFile(examplePath)
	if err != nil {
		t.Fatalf("LoadExerciseFile(%s): %v", examplePath, err)
	}
	if ex.Metadata.Name != "quarterly-sales-summary" {
		t.Fatalf("unexpected exercise name %q", ex.Metadata.Name)
	}
	if ex.Spec.Generator == nil || !ex.Spec.Generator.IsDeclarative() {
		t.Fatalf("expected declarative generator, got %+v", ex.Spec.Generator)
	}
	if ex.Spec.Generator.ResolvedMode() != GeneratorModeDeclarative {
		t.Fatalf("ResolvedMode = %q, want %q", ex.Spec.Generator.ResolvedMode(), GeneratorModeDeclarative)
	}
}

func TestValidateArtifactRelPathEdgeCases(t *testing.T) {
	bad := []string{
		"",
		"   ",
		" leadingspace.txt",
		"trailingspace.txt ",
		".",
		"..",
		"../a.txt",
		"a/../../b.txt",
		"a/../b.txt",
		"/etc/passwd",
		"C:/Windows/win.ini",
		`a\b.txt`,
		"dir/",
		"bad\x00name.txt",
		"answer-key.json",
		"sub/my_answer_key.txt",
		"sub/secret.key.yaml",
		"answer-key/nested.txt",
	}
	for _, p := range bad {
		if got, err := ValidateArtifactRelPath(p); err == nil {
			t.Errorf("ValidateArtifactRelPath(%q) = %q, want error", p, got)
		}
	}

	good := map[string]string{
		"sales.csv":          "sales.csv",
		"./sales.csv":        "sales.csv",
		"reports/q1/out.csv": "reports/q1/out.csv",
		"reports//q1.csv":    "reports/q1.csv",
	}
	for in, want := range good {
		got, err := ValidateArtifactRelPath(in)
		if err != nil {
			t.Errorf("ValidateArtifactRelPath(%q) unexpected error: %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("ValidateArtifactRelPath(%q) = %q, want %q", in, got, want)
		}
	}
}

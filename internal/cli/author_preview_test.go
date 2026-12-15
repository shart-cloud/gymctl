package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writePreviewFixture(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for rel, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const previewSecretTask = `apiVersion: gym.jerry.io/v1
kind: Exercise
metadata:
  name: secret-ex
  title: Secret Exercise
  track: demo
spec:
  difficulty: beginner
  description: Find the flag.
  environment:
    type: local
    customSetup:
      - type: script
        script: touch "$MARKER_DIR/setup-ran"
  generator:
    command: ["sh", "-c", "touch \"$MARKER_DIR/generator-ran\""]
  answers:
    answerKey: answer-key.json
    fields:
      - key: flag
        prompt: The flag
        expect:
          fromKey: .flag
      - key: literal
        expect:
          value: LITERAL-SECRET-VALUE
  checks:
    - name: script check
      type: script
      script: echo CHECK-SCRIPT-SECRET; touch "$MARKER_DIR/check-ran"
  hints:
    - cost: 5
      content: HINT-TEXT-ONE
    - cost: 7
      file: ../outside.md
  successMessage: SUCCESS-SECRET
`

func TestAuthorPreviewHidesGradingData(t *testing.T) {
	markerDir := t.TempDir()
	t.Setenv("MARKER_DIR", markerDir)
	dir := writePreviewFixture(t, map[string]string{
		"task.yaml":                         previewSecretTask,
		"answer-key.json":                   `{"flag":"KEY-SECRET-FLAG"}`,
		"artifacts/evidence.txt":            "data",
		"artifacts/run.answer-key.json":     `{"flag":"ARTIFACT-KEY-SECRET"}`,
		"artifacts/nested/more-evidence.md": "more",
	})

	for _, format := range []string{"table", "json"} {
		t.Run(format, func(t *testing.T) {
			prev := outputFormat
			outputFormat = format
			defer func() { outputFormat = prev }()

			cmd := newAuthorPreviewCmd()
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetArgs([]string{dir})
			if err := cmd.Execute(); err != nil {
				t.Fatalf("preview: %v", err)
			}
			text := out.String()
			for _, secret := range []string{"KEY-SECRET-FLAG", "ARTIFACT-KEY-SECRET", "LITERAL-SECRET-VALUE", "CHECK-SCRIPT-SECRET", "SUCCESS-SECRET", "HINT-TEXT-ONE", "fromKey", "answer-key.json", "touch"} {
				if strings.Contains(text, secret) {
					t.Fatalf("preview exposed %q:\n%s", secret, text)
				}
			}
			for _, want := range []string{"Secret Exercise", "Find the flag.", "artifacts/evidence.txt", "artifacts/nested/more-evidence.md"} {
				if !strings.Contains(text, want) {
					t.Fatalf("preview missing %q:\n%s", want, text)
				}
			}
		})
	}

	entries, _ := os.ReadDir(markerDir)
	if len(entries) > 0 {
		t.Fatalf("preview ran code: %v", entries[0].Name())
	}
}

func TestAuthorPreviewHintsAndNotes(t *testing.T) {
	dir := writePreviewFixture(t, map[string]string{
		"task.yaml":       previewSecretTask,
		"answer-key.json": `{"flag":"x"}`,
		"../outside.md":   "OUTSIDE-HINT",
	})
	result, err := buildAuthorPreview(filepath.Join(dir, "task.yaml"), true)
	if err != nil {
		t.Fatalf("buildAuthorPreview: %v", err)
	}
	ex := result.Exercise
	if ex.Hints[0].Text != "HINT-TEXT-ONE" {
		t.Fatalf("hint 1 text = %q", ex.Hints[0].Text)
	}
	if strings.Contains(ex.Hints[1].Text, "OUTSIDE-HINT") || !strings.Contains(ex.Hints[1].Text, "outside the exercise") {
		t.Fatalf("hint outside exercise should not be read, got %q", ex.Hints[1].Text)
	}
	if !ex.Hidden.AnswerKey || !ex.Hidden.Generator || ex.Hidden.Checks != 1 || ex.Hidden.SetupSteps != 1 {
		t.Fatalf("hidden summary = %+v", ex.Hidden)
	}
	if len(ex.Notes) != 1 || !strings.Contains(ex.Notes[0], "literal") {
		t.Fatalf("expected literal expect.value note, got %v", ex.Notes)
	}
	data, _ := json.Marshal(result)
	if strings.Contains(string(data), "LITERAL-SECRET-VALUE") {
		t.Fatal("literal answer leaked into JSON")
	}
}

func TestAuthorPreviewGeneratedPack(t *testing.T) {
	parent := t.TempDir()
	var out bytes.Buffer
	if err := runCreatePack(&out, "logs", &createPackOptions{dir: parent}); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(parent, "logs")

	tests := []struct {
		name     string
		path     string
		wantKind string
	}{
		{name: "pack root", path: root, wantKind: "pack"},
		{name: "tasks dir", path: filepath.Join(root, "tasks"), wantKind: "pack"},
		{name: "exercise dir", path: filepath.Join(root, "tasks", "logs-first-steps"), wantKind: "exercise"},
		{name: "task file", path: filepath.Join(root, "tasks", "logs-first-steps", "task.yaml"), wantKind: "exercise"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := buildAuthorPreview(tt.path, false)
			if err != nil {
				t.Fatalf("buildAuthorPreview: %v", err)
			}
			if result.Kind != tt.wantKind {
				t.Fatalf("kind = %s, want %s", result.Kind, tt.wantKind)
			}
			if result.Pack != nil && (len(result.Pack.Exercises) != 1 || result.Pack.Exercises[0].Name != "logs-first-steps") {
				t.Fatalf("pack exercises = %+v", result.Pack.Exercises)
			}
			if ex := result.Exercise; ex != nil {
				if len(ex.Issues) > 0 {
					t.Fatalf("generated exercise has issues: %v", ex.Issues)
				}
				if strings.Join(ex.Files, ",") != "artifacts/auth.log" {
					t.Fatalf("files = %v", ex.Files)
				}
				if ex.Hints[0].Text != "" {
					t.Fatal("hint text shown without --hints")
				}
			}
		})
	}
}

func TestAuthorPreviewErrors(t *testing.T) {
	empty := t.TempDir()
	if _, err := buildAuthorPreview(empty, false); err == nil {
		t.Fatal("expected error for directory without exercises")
	}
	if _, err := buildAuthorPreview(filepath.Join(empty, "missing"), false); err == nil {
		t.Fatal("expected error for missing path")
	}
	bad := writePreviewFixture(t, map[string]string{"task.yaml": "kind: Exercise\n"})
	if _, err := buildAuthorPreview(bad, false); err == nil {
		t.Fatal("expected schema validation error")
	}
}

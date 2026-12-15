package author

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gymctl/internal/pack"
	"gymctl/internal/scenario"
)

func TestValidateName(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{name: "simple", input: "log-basics"},
		{name: "digits", input: "sec503-01"},
		{name: "single char", input: "a"},
		{name: "empty", input: "", wantErr: true},
		{name: "uppercase", input: "Log", wantErr: true},
		{name: "path traversal", input: "../evil", wantErr: true},
		{name: "slash", input: "a/b", wantErr: true},
		{name: "leading hyphen", input: "-a", wantErr: true},
		{name: "trailing hyphen", input: "a-", wantErr: true},
		{name: "double hyphen", input: "a--b", wantErr: true},
		{name: "too long", input: strings.Repeat("a", MaxNameLength+1), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateName("exercise", tt.input)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ValidateName(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
			}
		})
	}
}

func TestHumanizeName(t *testing.T) {
	if got := HumanizeName("log-basics-first-steps"); got != "Log Basics First Steps" {
		t.Fatalf("HumanizeName = %q", got)
	}
}

func TestWriteTreeCreatesFiles(t *testing.T) {
	root := filepath.Join(t.TempDir(), "parent", "pack")
	files, err := WriteTree(root, map[string][]byte{"a.txt": []byte("a"), "sub/b.txt": []byte("b")})
	if err != nil {
		t.Fatalf("WriteTree: %v", err)
	}
	if strings.Join(files, ",") != "a.txt,sub/b.txt" {
		t.Fatalf("files = %v", files)
	}
	info, err := os.Stat(filepath.Join(root, "sub", "b.txt"))
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Fatalf("mode = %v, want 0644", info.Mode().Perm())
	}
}

func TestWriteTreeAcceptsEmptyDirectory(t *testing.T) {
	root := t.TempDir()
	if _, err := WriteTree(root, map[string][]byte{"a.txt": []byte("a")}); err != nil {
		t.Fatalf("WriteTree into empty dir: %v", err)
	}
}

func TestWriteTreeRefusesNonEmptyDestination(t *testing.T) {
	root := t.TempDir()
	existing := filepath.Join(root, "keep.txt")
	if err := os.WriteFile(existing, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := WriteTree(root, map[string][]byte{"keep.txt": []byte("overwritten")})
	if !errors.Is(err, ErrDestinationExists) {
		t.Fatalf("err = %v, want ErrDestinationExists", err)
	}
	data, _ := os.ReadFile(existing)
	if string(data) != "mine" {
		t.Fatalf("existing file changed: %q", data)
	}
}

func TestWriteTreeRefusesFileDestination(t *testing.T) {
	root := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(root, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteTree(root, map[string][]byte{"a": nil}); !errors.Is(err, ErrDestinationExists) {
		t.Fatalf("err = %v, want ErrDestinationExists", err)
	}
}

func TestWriteTreeRejectsEscapingPaths(t *testing.T) {
	tests := []struct {
		name string
		rel  string
	}{
		{name: "parent", rel: "../outside.txt"},
		{name: "nested parent", rel: "a/../../outside.txt"},
		{name: "absolute", rel: "/tmp/outside.txt"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base := t.TempDir()
			root := filepath.Join(base, "root")
			if _, err := WriteTree(root, map[string][]byte{tt.rel: []byte("x")}); err == nil {
				t.Fatal("expected error")
			}
			if _, err := os.Stat(root); !os.IsNotExist(err) {
				t.Fatalf("root should not be created, stat err = %v", err)
			}
			if _, err := os.Stat(filepath.Join(base, "outside.txt")); !os.IsNotExist(err) {
				t.Fatal("file written outside root")
			}
		})
	}
}

func TestWriteTreeCleansUpOnFailure(t *testing.T) {
	root := filepath.Join(t.TempDir(), "root")
	// "a" as a file and "a/b" as a nested file cannot both exist.
	_, err := WriteTree(root, map[string][]byte{"a": []byte("x"), "a/b": []byte("y")})
	if err == nil {
		t.Fatal("expected error")
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("root should be removed after failure, stat err = %v", err)
	}
}

func TestPackFilesLoadAsPackAndCatalog(t *testing.T) {
	root := filepath.Join(t.TempDir(), "log-basics")
	files := PackFiles(PackTemplate{
		Name:     "log-basics",
		Title:    `Quotes "and": colons`,
		Exercise: &ExerciseTemplate{Name: "log-basics-first-steps"},
	})
	if _, err := WriteTree(root, files); err != nil {
		t.Fatalf("WriteTree: %v", err)
	}

	m, err := pack.LoadManifest(root)
	if err != nil {
		t.Fatalf("LoadManifest: %v", err)
	}
	if m.Metadata.Name != "log-basics" || m.Metadata.Title != `Quotes "and": colons` || m.Kind != "Pack" {
		t.Fatalf("unexpected manifest: %+v", m.Metadata)
	}

	entries, err := scenario.LoadCatalog(pack.ResolvePackTasksDir(root, m))
	if err != nil {
		t.Fatalf("LoadCatalog: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(entries))
	}
	ex := entries[0].Exercise
	if ex.Metadata.Name != "log-basics-first-steps" || ex.Metadata.Track != "log-basics" {
		t.Fatalf("unexpected exercise metadata: %+v", ex.Metadata)
	}
	if ex.Spec.Environment.Type != "local" || ex.Spec.Difficulty != "beginner" {
		t.Fatalf("expected local beginner exercise, got %+v", ex.Spec.Environment)
	}
	if ex.Spec.Answers == nil || ex.Spec.Answers.AnswerKey != AnswerKeyFile {
		t.Fatalf("expected answers with private key, got %+v", ex.Spec.Answers)
	}
	for _, h := range ex.Spec.Hints {
		if _, err := os.Stat(filepath.Join(entries[0].Dir, h.File)); err != nil {
			t.Fatalf("hint file missing: %s", h.File)
		}
	}
}

func TestTemplatePreservesScalarNames(t *testing.T) {
	root := t.TempDir()
	files := PackFiles(PackTemplate{Name: "on", Exercise: &ExerciseTemplate{Name: "007"}})
	if _, err := WriteTree(root, files); err != nil {
		t.Fatal(err)
	}
	m, err := pack.LoadManifest(root)
	if err != nil || m.Metadata.Name != "on" {
		t.Fatalf("pack name changed: %+v, %v", m, err)
	}
	ex, err := scenario.LoadExerciseFile(filepath.Join(root, "tasks", "007", "task.yaml"))
	if err != nil || ex.Metadata.Name != "007" || ex.Metadata.Track != "on" {
		t.Fatalf("exercise identity changed: %+v, %v", ex, err)
	}
}

func TestPackFilesEmpty(t *testing.T) {
	files := PackFiles(PackTemplate{Name: "empty"})
	for rel := range files {
		if strings.HasPrefix(rel, "tasks/") {
			t.Fatalf("empty pack should not include %s", rel)
		}
	}
}

func TestExerciseFilesKeepAnswerKeyOutOfArtifacts(t *testing.T) {
	for rel := range ExerciseFiles(ExerciseTemplate{Name: "x"}) {
		if strings.HasPrefix(rel, "artifacts/") && strings.Contains(rel, "answer") {
			t.Fatalf("answer data must not live under artifacts/: %s", rel)
		}
	}
}

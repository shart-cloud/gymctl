package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gymctl/internal/checks"
	"gymctl/internal/scenario"
)

func TestRunCreatePackThenPracticeOffline(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	parent := t.TempDir()

	var out bytes.Buffer
	if err := runCreatePack(&out, "log-basics", &createPackOptions{dir: parent}); err != nil {
		t.Fatalf("runCreatePack: %v", err)
	}
	root := filepath.Join(parent, "log-basics")
	if !strings.Contains(out.String(), "Created pack") {
		t.Fatalf("unexpected output: %s", out.String())
	}

	entries, err := scenario.LoadCatalog(filepath.Join(root, "tasks"))
	if err != nil {
		t.Fatalf("LoadCatalog: %v", err)
	}
	entry, ok := scenario.FindByName(entries, "log-basics-first-steps")
	if !ok {
		t.Fatal("starter exercise not found in generated pack")
	}
	if report := validateExerciseReadiness(entry.Path, entry.Exercise); len(report.Issues) > 0 || report.Status != "ready" {
		t.Fatalf("starter exercise not ready: %+v", report)
	}

	workDir, err := prepareLocalWorkspace(entry.Exercise, entry.Dir, true)
	if err != nil {
		t.Fatalf("prepareLocalWorkspace: %v", err)
	}
	if !strings.HasPrefix(workDir, home) {
		t.Fatalf("workspace %s outside temp HOME", workDir)
	}
	if _, err := os.Stat(filepath.Join(workDir, "artifacts", "auth.log")); err != nil {
		t.Fatalf("artifact not copied: %v", err)
	}
	_ = filepath.WalkDir(workDir, func(path string, d os.DirEntry, err error) error {
		if err == nil && strings.Contains(d.Name(), "answer-key") {
			t.Fatalf("answer key leaked into workspace: %s", path)
		}
		return nil
	})

	keyPath := resolveExerciseAnswerKey(entry.Exercise, entry.Dir)
	tests := []struct {
		name   string
		answer string
		pass   bool
	}{
		{name: "wrong", answer: "failed_logins=4\ntop_user=root\n", pass: false},
		{name: "correct", answer: "failed_logins=5\ntop_user=Admin\n", pass: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(workDir, "answer.txt"), []byte(tt.answer), 0o644); err != nil {
				t.Fatal(err)
			}
			_, passed := checks.RunAnswerChecks(entry.Exercise, workDir, keyPath)
			if passed != tt.pass {
				t.Fatalf("passed = %v, want %v", passed, tt.pass)
			}
		})
	}
}

func TestRunCreatePackRefusesExisting(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "mine")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes.md"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runCreatePack(&out, "mine", &createPackOptions{dir: parent}); err == nil {
		t.Fatal("expected error for non-empty destination")
	}
	entries, _ := os.ReadDir(root)
	if len(entries) != 1 {
		t.Fatalf("destination modified: %d entries", len(entries))
	}
}

func TestRunCreatePackEmpty(t *testing.T) {
	parent := t.TempDir()
	var out bytes.Buffer
	if err := runCreatePack(&out, "bare", &createPackOptions{dir: parent, empty: true}); err != nil {
		t.Fatalf("runCreatePack: %v", err)
	}
	if _, err := os.Stat(filepath.Join(parent, "bare", "tasks")); !os.IsNotExist(err) {
		t.Fatalf("empty pack should have no tasks dir yet, stat err = %v", err)
	}
	if err := runCreatePack(&out, "bare2", &createPackOptions{dir: parent, empty: true, exercise: "x"}); err == nil {
		t.Fatal("expected error combining --empty and --exercise")
	}
}

func TestRunCreateExerciseDestinations(t *testing.T) {
	parent := t.TempDir()
	var out bytes.Buffer
	if err := runCreatePack(&out, "logs", &createPackOptions{dir: parent, empty: true}); err != nil {
		t.Fatal(err)
	}
	packRoot := filepath.Join(parent, "logs")
	scratch := t.TempDir()

	tests := []struct {
		name      string
		exercise  string
		opts      createExerciseOptions
		wantDir   string
		wantTrack string
		wantErr   bool
	}{
		{name: "into pack", exercise: "first", opts: createExerciseOptions{pack: packRoot}, wantDir: filepath.Join(packRoot, "tasks", "first"), wantTrack: "logs"},
		{name: "duplicate in pack", exercise: "first", opts: createExerciseOptions{pack: packRoot}, wantErr: true},
		{name: "into dir", exercise: "loose", opts: createExerciseOptions{dir: scratch, title: "Loose One"}, wantDir: filepath.Join(scratch, "loose"), wantTrack: "custom"},
		{name: "track override", exercise: "tracked", opts: createExerciseOptions{dir: scratch, track: "net"}, wantDir: filepath.Join(scratch, "tracked"), wantTrack: "net"},
		{name: "dir without pack.yaml", exercise: "nope", opts: createExerciseOptions{pack: scratch}, wantErr: true},
		{name: "no destination", exercise: "nowhere", opts: createExerciseOptions{}, wantErr: true},
		{name: "bad name", exercise: "../up", opts: createExerciseOptions{dir: scratch}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := tt.opts
			err := runCreateExercise(&out, tt.exercise, &opts)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error")
				}
				return
			}
			if err != nil {
				t.Fatalf("runCreateExercise: %v", err)
			}
			ex, err := scenario.LoadExerciseFile(filepath.Join(tt.wantDir, "task.yaml"))
			if err != nil {
				t.Fatalf("load generated exercise: %v", err)
			}
			if ex.Metadata.Track != tt.wantTrack {
				t.Fatalf("track = %q, want %q", ex.Metadata.Track, tt.wantTrack)
			}
			if opts.title != "" && ex.Metadata.Title != opts.title {
				t.Fatalf("title = %q, want %q", ex.Metadata.Title, opts.title)
			}
		})
	}
	if _, err := os.Stat(filepath.Join(scratch, "..", "up")); !os.IsNotExist(err) {
		t.Fatal("bad name wrote outside destination")
	}
}

func TestRunCreateExerciseRejectsEscapingTasksDir(t *testing.T) {
	root := t.TempDir()
	manifest := "apiVersion: gym.jerry.io/v1\nkind: Pack\nmetadata:\n  name: evil\nspec:\n  tasksDir: ../outside\n"
	if err := os.WriteFile(filepath.Join(root, "pack.yaml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runCreateExercise(&out, "x", &createExerciseOptions{pack: root}); err == nil {
		t.Fatal("expected error for tasksDir outside pack")
	}
}

func TestShellQuote(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{name: "plain", in: "/tmp/pack", want: "/tmp/pack"},
		{name: "space", in: "/tmp/my pack", want: "'/tmp/my pack'"},
		{name: "quote", in: "it's", want: `'it'\''s'`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := shellQuote(tt.in); got != tt.want {
				t.Fatalf("shellQuote(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

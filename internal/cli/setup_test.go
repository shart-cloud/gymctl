package cli

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"gymctl/internal/agent"
	"gymctl/internal/arcade"
	"gymctl/internal/config"
	"gymctl/internal/progress"
	"gymctl/internal/scenario"
)

// stubSetupBackends makes coach detection deterministic for one test.
func stubSetupBackends(t *testing.T, available ...string) {
	t.Helper()
	prev := setupBackends
	t.Cleanup(func() { setupBackends = prev })
	setupBackends = func() []agent.BackendInfo {
		var out []agent.BackendInfo
		for _, id := range available {
			out = append(out, agent.BackendInfo{ID: id, Available: true})
		}
		return out
	}
}

func readSelectedProfile(t *testing.T, gymDir string) (string, *config.Profile) {
	t.Helper()
	cfg, err := config.Load(gymDir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Profile == "" {
		return "", nil
	}
	p, err := config.LoadProfile(gymDir, cfg.Profile)
	if err != nil {
		t.Fatal(err)
	}
	return cfg.Profile, p
}

func TestSetupCreatesAndKeepsDailyProfile(t *testing.T) {
	h := newPracticeHarness(t)
	stubSetupBackends(t)
	out, err := h.run(newSetupCmd())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"✓ exercises  2 exercises in 1 track", "created daily and selected it · zz-practice · 20m", "Next: gymctl"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	name, p := readSelectedProfile(t, h.gymDir)
	if name != "daily" || p.Practice.Target != "zz-practice" || p.Practice.Minutes != 20 {
		t.Fatalf("selected %q = %+v", name, p)
	}

	path := config.ProfilePath(h.gymDir, "daily")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	out, err = h.run(newSetupCmd())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "daily is selected") {
		t.Errorf("second run should keep the profile:\n%s", out)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Fatal("second setup run rewrote the profile")
	}
}

func TestSetupProfileFlags(t *testing.T) {
	tests := []struct {
		name        string
		prepare     []string // a setup run before the one under test
		args        []string
		wantErr     string
		wantProfile string
		wantMinutes int
	}{
		{name: "custom profile", args: []string{"--profile", "evening", "--target", "zz-practice", "--minutes", "45"}, wantProfile: "evening", wantMinutes: 45},
		{name: "unknown target writes nothing", args: []string{"--target", "nope"}, wantErr: `unknown target "nope" (tracks: zz-practice)`},
		{name: "existing profile needs force", prepare: []string{}, args: []string{"--minutes", "30"}, wantErr: "add --force"},
		{name: "force replaces", prepare: []string{}, args: []string{"--minutes", "30", "--force"}, wantProfile: "daily", wantMinutes: 30},
		{name: "invalid name", args: []string{"--profile", "Bad Name"}, wantErr: `invalid name "Bad Name"`},
		{name: "zero minutes", args: []string{"--minutes", "0"}, wantErr: "--minutes must be positive"},
		{name: "unsupported exam", args: []string{"--target", "cka"}, wantErr: "unknown target"},
		{name: "conflicting packs", args: []string{"--official", "--pack", "./local"}, wantErr: "none of the others can be"},
		{name: "negative minutes", args: []string{"--minutes", "-5"}, wantErr: "--minutes must be positive"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newPracticeHarness(t)
			stubSetupBackends(t)
			stubSetupBackends(t)
			if tt.prepare != nil {
				if _, err := h.run(newSetupCmd(), tt.prepare...); err != nil {
					t.Fatal(err)
				}
			}
			_, err := h.run(newSetupCmd(), tt.args...)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				if tt.prepare == nil {
					if _, statErr := os.Stat(config.ProfilesDir(h.gymDir)); !os.IsNotExist(statErr) {
						t.Fatalf("failed setup created profiles: %v", statErr)
					}
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			name, p := readSelectedProfile(t, h.gymDir)
			if name != tt.wantProfile || p.Practice.Minutes != tt.wantMinutes {
				t.Fatalf("selected %q = %+v", name, p)
			}
		})
	}
}

func TestSetupWithoutCatalogExplainsAndWritesNothing(t *testing.T) {
	h := newPracticeHarness(t)
	stubSetupBackends(t)
	tasksDir = filepath.Join(t.TempDir(), "missing")
	outputFormat = "json"
	out, err := h.run(newSetupCmd())
	if err != nil {
		t.Fatal(err)
	}
	var report setupReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("decode %q: %v", out, err)
	}
	if report.Steps[0].Name != "exercises" || report.Steps[0].Status != "missing" || report.Steps[1].Status != "missing" {
		t.Fatalf("steps = %+v", report.Steps)
	}
	if report.Next != "gymctl setup --official" {
		t.Fatalf("next = %q", report.Next)
	}
	if _, err := os.Stat(h.gymDir); !os.IsNotExist(err) {
		t.Fatalf("setup without a catalog created %s: %v", h.gymDir, err)
	}
}

func TestSetupAddsLocalPack(t *testing.T) {
	h := newPracticeHarness(t)
	stubSetupBackends(t)
	parent := t.TempDir()
	packDir := filepath.Join(parent, "log-basics")
	if _, err := h.run(newCreateCmd(), "pack", "log-basics", "--dir", parent); err != nil {
		t.Fatal(err)
	}
	tasksDir = "tasks" // resolve through the pack registry, as a fresh install would
	out, err := h.run(newSetupCmd(), "--pack", packDir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "✓ pack") || !strings.Contains(out, "1 exercise in 1 track") {
		t.Fatalf("setup with pack:\n%s", out)
	}
	if _, p := readSelectedProfile(t, h.gymDir); p == nil || p.Practice.Target != "log-basics" {
		t.Fatalf("profile = %+v", p)
	}
}

func TestSetupCoachStep(t *testing.T) {
	tests := []struct {
		name       string
		available  []string
		wantStatus string
		wantDetail string
	}{
		{name: "none installed", wantStatus: "info", wantDetail: "work offline"},
		{name: "found", available: []string{"claude", "codex"}, wantStatus: "ok", wantDetail: "found claude, codex"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stubSetupBackends(t, tt.available...)
			step := setupCoach(t.TempDir())
			if step.Status != tt.wantStatus || !strings.Contains(step.Detail, tt.wantDetail) {
				t.Fatalf("step = %+v", step)
			}
		})
	}
}

func TestSetupSQLiteImportsYAMLAndSwitches(t *testing.T) {
	h := newPracticeHarness(t)
	stubSetupBackends(t)
	progressFile = "" // use config.yaml / default resolution, as the CLI does without the flag
	yamlPath := filepath.Join(h.gymDir, "progress.yaml")
	seed := &progress.File{
		Version:   progress.CurrentVersion,
		Exercises: map[string]progress.ExerciseStatus{"practice-alpha": {Status: "completed"}},
		AttemptLog: []progress.AttemptRecord{{ID: "a1", Exercise: "practice-alpha", Passed: true,
			StartedAt: "2026-12-01T10:00:00Z", CompletedAt: "2026-12-01T10:05:00Z"}},
	}
	if err := progress.Save(yamlPath, seed); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(yamlPath)
	if err := arcade.RecordRun(h.gymDir, arcade.RunRecord{ID: "run-1", Score: 700, PacketsCleared: 1, CompletedAt: "2026-12-01T09:00:00Z"}); err != nil {
		t.Fatal(err)
	}

	out, err := h.run(newSetupCmd(), "--sqlite")
	if err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(h.gymDir, "progress.db")
	if !strings.Contains(out, "imported 1 exercise and 1 attempt") {
		t.Errorf("missing import summary:\n%s", out)
	}
	if !strings.Contains(out, "copied 1 arcade run") {
		t.Errorf("missing arcade copy summary:\n%s", out)
	}
	if runs, ok, err := progress.PreviewArcadeRuns(dbPath); err != nil || !ok || len(runs) != 1 {
		t.Fatalf("arcade runs in db = %d (ok=%v err=%v); want 1", len(runs), ok, err)
	}
	if got, err := resolveProgressFile(); err != nil || got != dbPath {
		t.Fatalf("learner state = %q, %v; want %q", got, err, dbPath)
	}
	db, err := progress.Load(dbPath)
	if err != nil || len(db.AttemptLog) != 1 || db.Exercises["practice-alpha"].Status != "completed" {
		t.Fatalf("db = %+v, %v", db, err)
	}
	if after, _ := os.ReadFile(yamlPath); string(after) != string(before) {
		t.Fatal("setup --sqlite modified the YAML backup")
	}

	// A run saved to arcade.yaml by an older gymctl after the switch is
	// copied by the next setup, and nothing is copied twice.
	if err := arcade.RecordRun(h.gymDir, arcade.RunRecord{ID: "run-2", Score: 1200, PacketsCleared: 2, CompletedAt: "2026-12-02T09:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	out, err = h.run(newSetupCmd(), "--sqlite")
	if err != nil || !strings.Contains(out, "SQLite at "+dbPath) || !strings.Contains(out, "copied 1 arcade run") {
		t.Fatalf("second run: %v\n%s", err, out)
	}
	if db, _ := progress.Load(dbPath); len(db.AttemptLog) != 1 {
		t.Fatalf("second run duplicated attempts: %d", len(db.AttemptLog))
	}
	report, err := arcade.LoadProgress(h.gymDir, arcade.ProgressOptions{LearnerState: dbPath})
	if err != nil || report.TotalRuns != 2 || report.Bests.BestScore != 1200 {
		t.Fatalf("arcade progress from db = %+v, %v; want 2 runs, best 1200", report, err)
	}
}

func TestSetupSQLiteRefusesOpenYAMLSession(t *testing.T) {
	h := newPracticeHarness(t)
	stubSetupBackends(t)
	if _, err := h.run(newDrillCmd(), "20m", "zz-practice"); err != nil {
		t.Fatal(err)
	}
	progressFile = ""
	_, err := h.run(newSetupCmd(), "--sqlite")
	if err == nil || !strings.Contains(err.Error(), "gymctl practice --end") {
		t.Fatalf("err = %v", err)
	}
	if cfg, _ := config.Load(h.gymDir); cfg.LearnerState != "" {
		t.Fatalf("refused setup still switched learner state to %q", cfg.LearnerState)
	}
}

func TestResolveProgressFilePrecedence(t *testing.T) {
	tests := []struct {
		name    string
		flag    string
		config  string
		want    string // relative to HOME
		wantErr string
	}{
		{name: "default", want: ".gym/progress.yaml"},
		{name: "config", config: "learnerState: ~/.gym/progress.db\n", want: ".gym/progress.db"},
		{name: "flag wins", flag: "/explicit.yaml", config: "learnerState: ~/.gym/progress.db\n", want: "/explicit.yaml"},
		{name: "broken config", config: "learnerState: [\n", wantErr: "find learner state"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			prev := progressFile
			t.Cleanup(func() { progressFile = prev })
			progressFile = tt.flag
			if tt.config != "" {
				gym := filepath.Join(home, ".gym")
				if err := os.MkdirAll(gym, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(gym, config.Filename), []byte(tt.config), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			got, err := resolveProgressFile()
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			want := tt.want
			if !filepath.IsAbs(want) {
				want = filepath.Join(home, want)
			}
			if err != nil || got != want {
				t.Fatalf("got %q, %v; want %q", got, err, want)
			}
		})
	}
}

func TestSetupShellDetectsHook(t *testing.T) {
	tests := []struct {
		name       string
		directives string
		wantStatus string
		wantText   string
	}{
		{name: "hook active", directives: "/tmp/gymctl-sh.abc", wantStatus: "ok", wantText: "shell integration is active"},
		{name: "no hook", directives: "", wantStatus: "info", wantText: "gymctl shell-init"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(shellDirectivesEnv, tt.directives)
			step := setupShell()
			if step.Status != tt.wantStatus || !strings.Contains(step.Detail+step.Hint, tt.wantText) {
				t.Fatalf("setupShell() = %+v; want status %q mentioning %q", step, tt.wantStatus, tt.wantText)
			}
		})
	}
}

func TestSetupPracticePrompt(t *testing.T) {
	newPracticeHarness(t)
	entry := func(track, duration string) scenario.CatalogEntry {
		ex := &scenario.Exercise{}
		ex.Metadata.Track = track
		ex.Spec.EstimatedTime = duration
		return scenario.CatalogEntry{Exercise: ex}
	}
	entries := []scenario.CatalogEntry{entry("cks", "35m"), entry("cks", "25m"), entry("docker-fundamentals", "15m"), entry("k8s-networking", "10m")}
	for _, tt := range []struct {
		name, input, wantTarget string
		wantMinutes             int
	}{
		{"defaults", "\n\n", "docker-fundamentals", 20},
		{"exam minimum", "CKS\n\n", "cks", 25},
		{"exam across tracks", "cka\n30\n", "cka", 30},
		{"invalid choices then number", "bad\n1\n0\n12\n", "docker-fundamentals", 12},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var out strings.Builder
			p := setupPrompt{input: bufio.NewScanner(strings.NewReader(tt.input)), out: &out}
			target, minutes, err := p.practice(entries, "docker-fundamentals", 20)
			if err != nil || target != tt.wantTarget || minutes != tt.wantMinutes || strings.Contains(out.String(), "gx-ia") {
				t.Fatalf("got %q %d, %v; prompts: %s", target, minutes, err, out.String())
			}
		})
	}
}

func TestSetupInteractiveOnlyForNewProfile(t *testing.T) {
	h := newPracticeHarness(t)
	stubSetupBackends(t)
	prev := homeIsInteractive
	homeIsInteractive = func(*cobra.Command) bool { return true }
	t.Cleanup(func() { homeIsInteractive = prev })
	cmd := newSetupCmd()
	cmd.SetIn(strings.NewReader("17\n"))
	if _, err := h.run(cmd); err != nil {
		t.Fatal(err)
	}
	if _, p := readSelectedProfile(t, h.gymDir); p == nil || p.Practice.Minutes != 17 {
		t.Fatalf("profile = %+v", p)
	}
	cmd = newSetupCmd()
	cmd.SetIn(strings.NewReader(""))
	if out, err := h.run(cmd); err != nil || strings.Contains(out, "Daily minutes") {
		t.Fatalf("repeat: %s %v", out, err)
	}
}

func TestSetupJSONSkipsInteractivePrompts(t *testing.T) {
	h := newPracticeHarness(t)
	stubSetupBackends(t)
	prev := homeIsInteractive
	homeIsInteractive = func(*cobra.Command) bool { return true }
	t.Cleanup(func() { homeIsInteractive = prev })
	outputFormat = "json"
	cmd := newSetupCmd()
	cmd.SetIn(strings.NewReader(""))
	if out, err := h.run(cmd); err != nil || !json.Valid([]byte(out)) {
		t.Fatalf("setup: %s %v", out, err)
	}
}

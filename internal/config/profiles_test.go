package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPracticeSurvivesInvalidCoachEdit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, Filename)
	writeFile(t, path, "agent: {backend: gemini}\n")
	var tracker CoachTracker
	if _, _, err := tracker.Current(dir, Selection{}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, "practice: {minutes: 17}\nagent: {backend: typo}\n")
	coach, warning, err := tracker.Current(dir, Selection{})
	if err != nil || warning == nil || coach.Backend != "gemini" {
		t.Fatalf("expected previous coach and warning, got %+v, %v, %v", coach, warning, err)
	}
	writeFile(t, ProfilePath(dir, "daily"), "agent: missing\n")
	r, err := ResolvePractice(dir, "daily")
	if err != nil || r.Practice.Minutes != 17 {
		t.Fatalf("offline practice lost its settings: %+v, %v", r, err)
	}
}

func TestValidateName(t *testing.T) {
	for _, tc := range []struct {
		name string
		ok   bool
	}{
		{"gx-night", true},
		{"cka_2", true},
		{"", false},
		{"../etc", false},
		{"Upper", false},
		{"a/b", false},
		{".hidden", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateName(tc.name); (err == nil) != tc.ok {
				t.Fatalf("ValidateName(%q) err=%v, want ok=%v", tc.name, err, tc.ok)
			}
		})
	}
}

func TestResolvePrecedence(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, Filename), `
agent: {backend: codex, model: legacy-model, customCommand: [my-acp]}
practice: {target: cka, minutes: 35, cockpit: true}
profile: night
coach: terse
`)
	writeFile(t, ProfilePath(dir, "night"), `
description: Night shift
practice: {target: gx-ia, cockpit: false}
agent: socratic
`)
	writeFile(t, ProfilePath(dir, "bare"), "practice: {minutes: 10}\n")
	writeFile(t, AgentPath(dir, "terse"), "backend: claude\ninstructions: Be terse.\n")
	writeFile(t, AgentPath(dir, "socratic"), "model: deep\ninstructions: Ask more questions.\n")

	tests := []struct {
		name     string
		sel      Selection
		practice PracticeConfig
		coach    Coach
	}{
		{
			name:     "selected profile overrides config and picks its coach",
			practice: PracticeConfig{Target: "gx-ia", Minutes: 35, Cockpit: boolPtr(false)},
			coach:    Coach{Name: "socratic", Source: SourceProfile, Backend: "codex", Model: "deep", CustomCommand: []string{"my-acp"}, Instructions: "Ask more questions."},
		},
		{
			name:     "flag profile without coach falls back to selected coach",
			sel:      Selection{Profile: "bare"},
			practice: PracticeConfig{Target: "cka", Minutes: 10, Cockpit: boolPtr(true)},
			coach:    Coach{Name: "terse", Source: SourceConfig, Backend: "claude", Model: "legacy-model", CustomCommand: []string{"my-acp"}, Instructions: "Be terse."},
		},
		{
			name:     "flag agent beats profile agent",
			sel:      Selection{Agent: "terse"},
			practice: PracticeConfig{Target: "gx-ia", Minutes: 35, Cockpit: boolPtr(false)},
			coach:    Coach{Name: "terse", Source: SourceFlag, Backend: "claude", Model: "legacy-model", CustomCommand: []string{"my-acp"}, Instructions: "Be terse."},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r, err := Resolve(dir, tc.sel)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(r.Practice, tc.practice) {
				t.Errorf("practice = %+v, want %+v", r.Practice, tc.practice)
			}
			if !reflect.DeepEqual(r.Coach, tc.coach) {
				t.Errorf("coach = %+v, want %+v", r.Coach, tc.coach)
			}
		})
	}
}

func TestResolveLegacyConfig(t *testing.T) {
	dir := t.TempDir()
	r, err := Resolve(dir, Selection{})
	if err != nil {
		t.Fatal(err)
	}
	if r.Profile != nil || r.Coach.Name != "" || r.Coach.Backend != "auto" {
		t.Fatalf("defaults: profile=%v coach=%+v", r.Profile, r.Coach)
	}

	writeFile(t, filepath.Join(dir, Filename), "agent: {backend: gemini, model: m1}\n")
	r, err = Resolve(dir, Selection{})
	if err != nil {
		t.Fatal(err)
	}
	if r.Coach.Backend != "gemini" || r.Coach.Model != "m1" || r.Coach.Source != SourceConfig {
		t.Fatalf("legacy agent block not honored: %+v", r.Coach)
	}
}

func TestResolveErrors(t *testing.T) {
	tests := []struct {
		name    string
		files   map[string]string
		sel     Selection
		wantErr string
	}{
		{"missing selected profile", map[string]string{Filename: "profile: gone\n"}, Selection{}, "profile use --clear"},
		{"missing selected coach", map[string]string{Filename: "coach: gone\n"}, Selection{}, "agent use --clear"},
		{"unknown field", map[string]string{"profiles/p.yaml": "practice: {minuts: 5}\n"}, Selection{Profile: "p"}, "minuts"},
		{"name mismatch", map[string]string{"profiles/p.yaml": "name: other\n"}, Selection{Profile: "p"}, "does not match"},
		{"bad backend", map[string]string{"agents/a.yaml": "backend: skynet\n"}, Selection{Agent: "a"}, "unknown backend"},
		{"custom without command", map[string]string{"agents/a.yaml": "backend: custom\n"}, Selection{Agent: "a"}, "customCommand"},
		{"traversal", nil, Selection{Profile: "../config"}, "invalid name"},
		{"too long instructions", map[string]string{"agents/a.yaml": "instructions: " + strings.Repeat("x", MaxInstructionsLen+1) + "\n"}, Selection{Agent: "a"}, "exceed"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for rel, body := range tc.files {
				writeFile(t, filepath.Join(dir, rel), body)
			}
			_, err := Resolve(dir, tc.sel)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want containing %q", err, tc.wantErr)
			}
		})
	}
}

func TestListProfilesFlagsInvalid(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, ProfilePath(dir, "good"), "description: ok\n")
	writeFile(t, ProfilePath(dir, "bad"), "practice: [\n")
	writeFile(t, filepath.Join(ProfilesDir(dir), "notes.txt"), "ignored")
	items, err := ListProfiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].Name != "bad" || items[0].Err == nil || items[1].Name != "good" || items[1].Err != nil {
		t.Fatalf("unexpected listing: %+v", items)
	}
	agents, err := ListAgents(dir)
	if err != nil || len(agents) != 0 {
		t.Fatalf("missing agents dir should list empty: %v %v", agents, err)
	}
	if _, err := LoadProfile(dir, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestCoachTrackerKeepsLastValid(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, Filename), "coach: terse\n")
	agentPath := AgentPath(dir, "terse")
	var tr CoachTracker

	if _, _, err := (&CoachTracker{}).Current(filepath.Join(dir, "missing"), Selection{Agent: "terse"}); err == nil {
		t.Fatal("expected error with no prior valid coach")
	}

	writeFile(t, agentPath, "backend: claude\ninstructions: v1\n")
	c, warn, err := tr.Current(dir, Selection{})
	if err != nil || warn != nil || c.Instructions != "v1" {
		t.Fatalf("initial: %+v %v %v", c, warn, err)
	}

	writeFile(t, agentPath, "backend: claude\ninstructions: v2\n")
	if c, _, _ = tr.Current(dir, Selection{}); c.Instructions != "v2" {
		t.Fatalf("edit not picked up: %+v", c)
	}

	writeFile(t, agentPath, "backend: [broken\n")
	c, warn, err = tr.Current(dir, Selection{})
	if err != nil || warn == nil || c.Instructions != "v2" {
		t.Fatalf("invalid edit should keep last valid with warning: %+v %v %v", c, warn, err)
	}

	writeFile(t, agentPath, "backend: gemini\ninstructions: v3\n")
	c, warn, err = tr.Current(dir, Selection{})
	if err != nil || warn != nil || c.Backend != "gemini" || c.Instructions != "v3" {
		t.Fatalf("recovery: %+v %v %v", c, warn, err)
	}
}

func TestSavePreservesSelections(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, Filename), "agent: {backend: claude}\nprofile: night\ncoach: terse\npractice: {minutes: 15}\n")
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Agent.Model = "x"
	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	got, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.Profile != "night" || got.Coach != "terse" || got.Practice.Minutes != 15 || got.Agent.Backend != "claude" || got.Agent.Model != "x" {
		t.Fatalf("round trip lost data: %+v", got)
	}
}

func boolPtr(b bool) *bool { return &b }

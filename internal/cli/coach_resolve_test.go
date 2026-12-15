package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fatih/color"
	"github.com/spf13/cobra"

	"gymctl/internal/agent"
	"gymctl/internal/config"
	internalexam "gymctl/internal/exam"
	"gymctl/internal/practice"
)

// fakeLookup is a fake provider: every known backend resolves except those in missing.
func fakeLookup(missing ...string) func(string, []string) (agent.BackendInfo, error) {
	return func(pref string, _ []string) (agent.BackendInfo, error) {
		for _, m := range missing {
			if m == pref {
				return agent.BackendInfo{}, errors.New("configured backend \"" + pref + "\" is not available on PATH")
			}
		}
		if pref == "auto" {
			pref = "claude"
		}
		return agent.BackendInfo{ID: pref, Kind: "cli", Available: true}, nil
	}
}

func coachTestGymDir(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".gym")
	for _, sub := range []string{config.AgentsDirName, config.ProfilesDirName} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func writeCoachFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func testResolver(dir string, sel config.Selection, backend, model string, missing ...string) *coachResolver {
	r := newCoachResolver(dir, sel, backend, model)
	r.lookup = fakeLookup(missing...)
	return r
}

func TestCoachResolverLiveReloadKeepsLastValid(t *testing.T) {
	dir := coachTestGymDir(t)
	agentPath := config.AgentPath(dir, "terse")
	writeCoachFile(t, agentPath, "backend: claude\ninstructions: Be brief.\n")
	r := testResolver(dir, config.Selection{Agent: "terse"}, "", "")

	steps := []struct {
		name          string
		body          string
		wantLabel     string
		wantWarn      bool
		wantRecovered bool
		wantChanged   bool
		wantInstr     string
	}{
		{name: "first valid", wantLabel: "terse · claude", wantInstr: "Be brief."},
		{name: "invalid edit", body: "backend: [oops\n", wantLabel: "terse · claude", wantWarn: true, wantInstr: "Be brief."},
		{name: "still invalid", body: "backend: nope\n", wantLabel: "terse · claude", wantWarn: true, wantInstr: "Be brief."},
		{name: "fixed with new backend", body: "backend: gemini\ninstructions: Ask one question.\n", wantLabel: "terse · gemini", wantRecovered: true, wantChanged: true, wantInstr: "Ask one question."},
		{name: "persona edit", body: "backend: gemini\ninstructions: Use analogies.\n", wantLabel: "terse · gemini", wantChanged: true, wantInstr: "Use analogies."},
		{name: "unchanged", wantLabel: "terse · gemini", wantInstr: "Use analogies."},
	}
	for _, step := range steps {
		if step.body != "" {
			writeCoachFile(t, agentPath, step.body)
		}
		res, err := r.ForTurn()
		if err != nil {
			t.Fatalf("%s: unexpected error: %v", step.name, err)
		}
		if got := res.Label(); got != step.wantLabel {
			t.Errorf("%s: label = %q, want %q", step.name, got, step.wantLabel)
		}
		if (res.Warning != nil) != step.wantWarn {
			t.Errorf("%s: warning = %v, want %v", step.name, res.Warning, step.wantWarn)
		}
		if res.Recovered != step.wantRecovered || res.Changed != step.wantChanged {
			t.Errorf("%s: recovered=%v changed=%v, want %v/%v", step.name, res.Recovered, res.Changed, step.wantRecovered, step.wantChanged)
		}
		if res.Coach.Instructions != step.wantInstr {
			t.Errorf("%s: instructions = %q, want %q", step.name, res.Coach.Instructions, step.wantInstr)
		}
	}
}

func TestCoachResolverExplicitOverridesSurviveReload(t *testing.T) {
	dir := coachTestGymDir(t)
	agentPath := config.AgentPath(dir, "terse")
	writeCoachFile(t, agentPath, "backend: gemini\nmodel: file-model\ninstructions: One.\n")
	r := testResolver(dir, config.Selection{Agent: "terse"}, "codex", "flag-model")

	res, err := r.ForTurn()
	if err != nil {
		t.Fatal(err)
	}
	if res.Backend.ID != "codex" || res.Coach.Model != "flag-model" {
		t.Fatalf("overrides lost: backend=%q model=%q", res.Backend.ID, res.Coach.Model)
	}
	writeCoachFile(t, agentPath, "backend: claude\nmodel: other\ninstructions: Two.\n")
	res, err = r.ForTurn()
	if err != nil {
		t.Fatal(err)
	}
	if res.Backend.ID != "codex" || res.Coach.Model != "flag-model" {
		t.Fatalf("overrides lost after edit: backend=%q model=%q", res.Backend.ID, res.Coach.Model)
	}
	if res.Coach.Instructions != "Two." || !res.Changed {
		t.Fatalf("persona edit not applied: %+v", res)
	}
}

func TestCoachResolverFirstFailureIsError(t *testing.T) {
	dir := coachTestGymDir(t)
	r := testResolver(dir, config.Selection{Agent: "ghost"}, "", "")
	_, err := r.ForTurn()
	if err == nil || !isCoachSettingsError(err) {
		t.Fatalf("want coach settings error, got %v", err)
	}

	r = testResolver(dir, config.Selection{}, "gemini", "", "gemini")
	_, err = r.ForTurn()
	if err == nil || isCoachSettingsError(err) {
		t.Fatalf("want backend error, got %v", err)
	}
}

func TestCoachResolverMissingBackendKeepsLastValid(t *testing.T) {
	dir := coachTestGymDir(t)
	agentPath := config.AgentPath(dir, "terse")
	writeCoachFile(t, agentPath, "backend: claude\n")
	r := testResolver(dir, config.Selection{Agent: "terse"}, "", "", "gemini")
	if _, err := r.ForTurn(); err != nil {
		t.Fatal(err)
	}
	writeCoachFile(t, agentPath, "backend: gemini\n")
	res, err := r.ForTurn()
	if err != nil {
		t.Fatal(err)
	}
	if res.Warning == nil || res.Backend.ID != "claude" {
		t.Fatalf("want warning and last valid claude, got %+v", res)
	}
}

func TestCoachResolverStrictExamLocksEachTurn(t *testing.T) {
	dir := coachTestGymDir(t)
	r := testResolver(dir, config.Selection{}, "", "")
	if _, err := r.ForTurn(); err != nil {
		t.Fatalf("unlocked turn: %v", err)
	}
	sess := &internalexam.Session{
		ID:         "exam-test",
		Mode:       internalexam.ModeStrict,
		Status:     internalexam.StatusActive,
		DeadlineAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
	}
	if err := internalexam.SaveSession(dir, sess); err != nil {
		t.Fatal(err)
	}
	if err := internalexam.SetActiveSession(dir, sess.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ForTurn(); err == nil || !strings.Contains(err.Error(), "coaching is locked") {
		t.Fatalf("want strict exam lock, got %v", err)
	}
	if _, err := r.Settings(); err != nil {
		t.Fatalf("Settings should not check the lock: %v", err)
	}
}

func TestPrintCoachResolution(t *testing.T) {
	prev := color.NoColor
	color.NoColor = true
	t.Cleanup(func() { color.NoColor = prev })

	base := coachSettings{Coach: config.Coach{Name: "terse"}, Backend: agent.BackendInfo{ID: "claude"}}
	tests := []struct {
		name string
		res  coachResolution
		want []string
	}{
		{name: "quiet", res: coachResolution{coachSettings: base}},
		{name: "warning", res: coachResolution{coachSettings: base, Warning: errors.New("parse agent: bad")}, want: []string{"⚠", "last valid coach terse · claude", "parse agent: bad", "fix the file"}},
		{name: "recovered", res: coachResolution{coachSettings: base, Recovered: true}, want: []string{"valid again", "terse · claude"}},
		{name: "changed", res: coachResolution{coachSettings: base, Changed: true}, want: []string{"reloaded", "terse · claude"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			printCoachResolution(&buf, tt.res)
			if len(tt.want) == 0 && buf.Len() != 0 {
				t.Fatalf("expected no output, got %q", buf.String())
			}
			for _, w := range tt.want {
				if !strings.Contains(buf.String(), w) {
					t.Errorf("output %q missing %q", buf.String(), w)
				}
			}
		})
	}
}

func TestPinPracticeSelection(t *testing.T) {
	dir := coachTestGymDir(t)
	prevProgress := progressFile
	t.Cleanup(func() { progressFile = prevProgress })

	sessProgress := filepath.Join(dir, "practice-progress.yaml")
	sess, err := practice.New(practice.Options{Target: "gx-ia", Minutes: 20, Profile: "night", ProgressFile: sessProgress},
		[]practice.Item{{Exercise: "ex-one"}, {Exercise: "ex-two"}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := practice.Save(dir, sess); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name         string
		exercise     string
		profile      string
		wantProfile  string
		wantProgress string
		wantErr      bool
	}{
		{name: "other exercise untouched", exercise: "ex-two", wantProfile: ""},
		{name: "current item pins profile and progress", exercise: "ex-one", wantProfile: "night", wantProgress: sessProgress},
		{name: "matching explicit profile", exercise: "ex-one", profile: "night", wantProfile: "night", wantProgress: sessProgress},
		{name: "conflicting explicit profile", exercise: "ex-one", profile: "quick", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			progressFile = ""
			sel := config.Selection{Profile: tt.profile}
			err := pinPracticeSelection(&cobra.Command{}, dir, tt.exercise, &sel)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected conflict error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if sel.Profile != tt.wantProfile || progressFile != tt.wantProgress {
				t.Fatalf("profile=%q progress=%q, want %q/%q", sel.Profile, progressFile, tt.wantProfile, tt.wantProgress)
			}
		})
	}
}

func TestCoachTUIApplySettingsShowsWarningAndRecovery(t *testing.T) {
	m := testCoachTUIModel()
	base := coachSettings{Coach: config.Coach{Name: "terse"}, Backend: agent.BackendInfo{ID: "claude"}}

	m.applySettings(coachResolution{coachSettings: base, Warning: errors.New("parse agent: bad")})
	if !m.settingsWarn || !strings.Contains(m.status, "last valid coach terse · claude") {
		t.Fatalf("warning not visible: warn=%v status=%q", m.settingsWarn, m.status)
	}
	if m.backendID != "terse · claude" {
		t.Fatalf("header label = %q", m.backendID)
	}
	turn := m.deck.Turns[len(m.deck.Turns)-1]
	if len(turn.Notices) == 0 || !strings.Contains(turn.Notices[0], "parse agent: bad") {
		t.Fatalf("deck notice missing: %+v", turn.Notices)
	}

	m.applySettings(coachResolution{coachSettings: base, Recovered: true})
	if m.settingsWarn || !strings.Contains(m.status, "valid again") {
		t.Fatalf("recovery not visible: warn=%v status=%q", m.settingsWarn, m.status)
	}
}

package home

import (
	"regexp"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func sessionSnapshot() *Snapshot {
	s := baseSnapshot()
	s.Session = &Session{ID: "practice-20261214", TargetName: "Certified Kubernetes Security Specialist",
		Exercise: "audit-policy-with-a-very-long-exercise-name", Position: 2, Total: 4,
		ProgressFile: "/home/learner/.gym/some/deeply/nested/progress.db", Reason: "rusty after nine days without practice",
		RemainingMinutes: 18, PlannedMinutes: 30, Passed: 1, Launched: true}
	s.Readiness.Weakest = "Supply Chain Security"
	s.Notes = []string{"profile weekend is pinned by the session"}
	s.Decide("")
	return s
}

func press(m Model, keys ...string) (Model, tea.Cmd) {
	var cmd tea.Cmd
	for _, k := range keys {
		var next tea.Model
		next, cmd = m.handleKey(k)
		m = next.(Model)
	}
	return m, cmd
}

func TestModelKeyboard(t *testing.T) {
	tests := []struct {
		name       string
		keys       []string
		wantCursor int
		wantChosen string
		wantQuit   bool
	}{
		{"enter runs primary", []string{"enter"}, 0, ActionResume, true},
		{"down then enter", []string{"down", "enter"}, 1, ActionSummary, true},
		{"vim keys wrap", []string{"k"}, 3, "", false},
		{"j wraps forward", []string{"j", "j", "j", "j"}, 0, "", false},
		{"G goes last", []string{"G"}, 3, "", false},
		{"digit picks", []string{"3"}, 2, ActionProgress, true},
		{"out of range digit ignored", []string{"9"}, 0, "", false},
		{"q quits without choice", []string{"q"}, 0, "", true},
		{"esc quits without choice", []string{"down", "esc"}, 1, "", true},
		{"help swallows next key", []string{"?", "enter"}, 0, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, cmd := press(NewModel(sessionSnapshot(), NewTheme(true)), tt.keys...)
			if m.Cursor() != tt.wantCursor {
				t.Fatalf("cursor = %d, want %d", m.Cursor(), tt.wantCursor)
			}
			got, ok := m.Chosen()
			if (tt.wantChosen != "") != ok || got.ID != tt.wantChosen {
				t.Fatalf("chosen = %q (%v), want %q", got.ID, ok, tt.wantChosen)
			}
			quit := cmd != nil && isQuit(cmd)
			if quit != tt.wantQuit {
				t.Fatalf("quit = %v, want %v", quit, tt.wantQuit)
			}
		})
	}
}

func isQuit(cmd tea.Cmd) bool {
	_, ok := cmd().(tea.QuitMsg)
	return ok
}

func TestModelWindowSizeAndView(t *testing.T) {
	next, _ := NewModel(sessionSnapshot(), NewTheme(false)).Update(tea.WindowSizeMsg{Width: 40, Height: 20})
	m := next.(Model)
	v := m.View()
	if !v.AltScreen || !strings.Contains(v.Content, "Resume") {
		t.Fatalf("view = %+v", v)
	}
}

func TestRenderFitsWidth(t *testing.T) {
	for _, width := range []int{24, 40, 55, 56, 80, 140} {
		for _, noColor := range []bool{true, false} {
			m := NewModel(sessionSnapshot(), NewTheme(noColor))
			m.width = width
			for _, help := range []bool{false, true} {
				m.help = help
				for i, line := range strings.Split(m.Render(), "\n") {
					if w := lipgloss.Width(line); w > max(width, 22) {
						t.Errorf("width %d noColor=%v help=%v: line %d is %d cells: %q", width, noColor, help, i, w, line)
					}
				}
			}
		}
	}
}

var colorSeq = regexp.MustCompile(`\x1b\[[0-9;]*(3[0-9]|4[0-9]|9[0-7]|10[0-7])[;m]`)

func TestNoColorTheme(t *testing.T) {
	m := NewModel(sessionSnapshot(), NewTheme(true))
	if out := m.Render(); colorSeq.MatchString(out) {
		t.Fatalf("NO_COLOR render contains color escapes: %q", out)
	}
	colored := NewModel(sessionSnapshot(), NewTheme(false)).Render()
	if !colorSeq.MatchString(colored) {
		t.Fatal("color theme rendered without color; the NO_COLOR test proves nothing")
	}
}

func TestRenderShowsOneClearNextStep(t *testing.T) {
	m := NewModel(sessionSnapshot(), NewTheme(true))
	out := ansi.Strip(m.Render())
	for _, want := range []string{"NEXT", "Resume audit-policy", "$ gymctl resume", "Readiness", "weakest Supply Chain Security", "pinned by the session", "? help"} {
		if !strings.Contains(out, want) {
			t.Errorf("render missing %q:\n%s", want, out)
		}
	}
	if strings.Count(out, "NEXT") != 1 {
		t.Errorf("expected exactly one NEXT card:\n%s", out)
	}
}

func TestRenderSetupRunsSetup(t *testing.T) {
	s := &Snapshot{Notes: []string{"tasks directory not found."}}
	s.Decide("")
	m := NewModel(s, NewTheme(true))
	out := ansi.Strip(m.Render())
	if !strings.Contains(out, "Set up gymctl") || !strings.Contains(out, "$ gymctl setup") {
		t.Fatalf("setup render:\n%s", out)
	}
	m2, _ := press(m, "enter")
	if a, ok := m2.Chosen(); !ok || !a.Runnable() || a.Command != "gymctl setup" {
		t.Fatalf("setup choice = %+v %v", a, ok)
	}
}

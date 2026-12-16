package home

import (
	"regexp"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"gymctl/internal/learning"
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

func TestHomeViewportAndDetails(t *testing.T) {
	s := sessionSnapshot()
	s.Activity = &Activity{Passes: 3, Streak: 1}
	s.Activity.Days[6].Passes = 3
	s.Readiness.Domains = []Domain{{Name: "Containers", Pct: 60}, {Name: "Observability", Pct: 35}}
	s.Plan = []PlanItem{{Exercise: "multi", Title: "配置 " + strings.Repeat("e\u0301 界 ", 18) + "final", Reason: strings.Repeat("reason ", 40) + "last reason", Minutes: 10}}
	for _, theme := range []Theme{NewTheme(true), palette(true), palette(false)} {
		m := NewModel(s, theme)
		m, _ = press(m, "G")
		for _, size := range [][2]int{{80, 24}, {40, 16}, {24, 8}, {18, 5}, {10, 3}, {120, 32}, {80, 24}} {
			width, height := size[0], size[1]
			next, _ := m.Update(tea.WindowSizeMsg{Width: width, Height: height})
			m = next.(Model)
			for _, key := range []string{"", "?", "p", "d"} {
				view, _ := press(m, key)
				body := view.Render()
				if lipgloss.Height(body) > height || lipgloss.Width(body) > width {
					t.Fatalf("size %v key %q overflow:\n%s", size, key, body)
				}
				if key == "" && !strings.Contains(ansi.Strip(body), "▸") && !strings.Contains(ansi.Strip(body), "›") {
					t.Fatalf("selection missing: %s", body)
				}
				if key != "" {
					closed, _ := press(view, "enter")
					if _, ok := closed.Chosen(); ok || closed.Cursor() != m.Cursor() || closed.detail != "" {
						t.Fatalf("detail side effect: %+v", closed)
					}
				}
			}
		}
	}
	m := NewModel(s, NewTheme(true))
	m.width, m.height = 40, 9
	m, _ = press(m, "p")
	for range 40 {
		m, _ = press(m, "down")
	}
	if !strings.Contains(ansi.Strip(m.Render()), "last reason") {
		t.Fatalf("cannot reach plan tail: %s", m.Render())
	}
}

func TestDashboardFirstPractice(t *testing.T) {
	s := baseSnapshot()
	s.Activity = &Activity{}
	s.Plan = []PlanItem{{Exercise: "first", Title: "First exercise", Outcomes: []string{"Understand layer caching"}}}
	s.Primary = Action{ID: ActionPractice, Label: "Start practice", Command: "gymctl practice"}
	view := ansi.Strip(NewModel(s, NewTheme(true)).Render())
	for _, want := range []string{"Understand layer caching", "gymctl check", "gymctl hint", "starts a streak"} {
		if !strings.Contains(view, want) {
			t.Errorf("missing %q in:\n%s", want, view)
		}
	}
}

func TestNextCardCentersJerry(t *testing.T) {
	for _, theme := range []Theme{NewTheme(true), palette(true), palette(false)} {
		for _, tc := range []struct{ width, space, height int }{{68, 18, 6}, {78, 18, 6}, {92, 23, 8}} {
			s := sessionSnapshot()
			s.Primary.Label = strings.Repeat("遠い", 50)
			m := NewModel(s, theme)
			for _, streak := range []int{0, 4} {
				s.Activity = &Activity{Streak: streak}
				rows := m.hero(tc.width, tc.space)
				if len(rows) != tc.height {
					t.Fatalf("got %d rows, want %d: %q", len(rows), tc.height, rows)
				}
				for _, row := range rows {
					if lipgloss.Width(row) != tc.width {
						t.Fatalf("expected %d cells in %q", tc.width, row)
					}
				}
				top := (tc.height - 4) / 2
				for i, edge := range []string{"╭", "│", "│", "╰"} {
					line := ansi.Strip(rows[top+i])
					left, _, ok := strings.Cut(line, "    "+edge)
					if !ok || lipgloss.Width(left) != tc.width-19 {
						t.Fatalf("misaligned sprite at width %d: %q", tc.width, line)
					}
				}
			}
		}
	}
}

func TestSkillDetail(t *testing.T) {
	s := sessionSnapshot()
	s.Skills = []learning.Skill{{Name: "storage", Level: "demonstrated", Total: 3, Attempted: 1, Current: 1, Next: "volume-mount", NextMinutes: 15}}
	m := NewModel(s, NewTheme(true))
	m.width, m.height = 80, 22
	m, _ = press(m, "s")
	view := m.Render()
	for _, want := range []string{"Skill mastery", "storage", "demonstrated", "1/3 tried", "volume-mount"} {
		if !strings.Contains(view, want) {
			t.Errorf("missing %q in %s", want, view)
		}
	}
	m, _ = press(m, "esc")
	if m.detail != "" {
		t.Fatal("skill view still open")
	}
}

func TestPreviewAndPaletteKeepActionSelection(t *testing.T) {
	s := sessionSnapshot()
	s.Activity = &Activity{}
	s.Plan = []PlanItem{{Title: "Build the service", Minutes: 10}}
	s.Skills = []learning.Skill{{Name: "Deployment", Level: "learning"}}
	m := NewModel(s, NewTheme(true))
	m.width, m.height = 112, 30
	m, _ = press(m, "down", "right")
	if !strings.Contains(m.Render(), "SKILL MASTERY") || m.cursor != 1 {
		t.Fatal(m.Render())
	}
	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyF2})
	for _, r := range "plan" {
		next, _ = next.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	next, _ = next.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(Model)
	if m.detail != "p" || m.cursor != 1 || m.chosen != nil {
		t.Fatal("preview ran an action or moved selection")
	}
	m, _ = press(m, "esc")
	next, _ = m.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
	for _, r := range "progress" {
		next, _ = next.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	next, _ = next.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if action, ok := next.(Model).Chosen(); !ok || action.ID != ActionProgress {
		t.Fatal(action)
	}
}

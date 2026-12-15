package tui

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bloomfx.dev/bloom"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func bloomTestModel(t *testing.T) Model {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	m := NewModel(testCatalog(t), testProgress(), "tasks", filepath.Join(t.TempDir(), "progress.yaml"))
	m.width = 120
	m.height = 36
	return m
}

func TestBloomHomeLayoutAndHelpOverlay(t *testing.T) {
	m := bloomTestModel(t)
	rendered := ansi.Strip(bloom.Render(120, 36, m.bloomLayout()))
	for _, want := range []string{"mission control", "tracks", "jerry", "enter", "browse"} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("home layout missing %q:\n%s", want, rendered)
		}
	}

	// Help opens as a modal layer and closes again.
	next, _ := m.Update(tea.KeyPressMsg{Code: '?', Text: "?"})
	m = next.(Model)
	if !m.helpOpen {
		t.Fatalf("expected ? to open help")
	}
	m.helpPresence.Advance(time.Now().Add(time.Second))
	help := ansi.Strip(bloom.Render(120, 36, m.bloomLayout()))
	if !strings.Contains(help, "gymctl shell") || !strings.Contains(help, "NAVIGATION") {
		t.Fatalf("expected help modal content (open=%v visible=%v progress=%.2f):\n%s", m.helpOpen, m.helpPresence.Visible(), m.helpPresence.Progress(), help)
	}
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m = next.(Model)
	if m.helpOpen {
		t.Fatalf("expected esc to close help")
	}
}

func TestBloomMinSizeNote(t *testing.T) {
	m := bloomTestModel(t)
	m.width, m.height = 40, 12
	got := ansi.Strip(bloom.Render(40, 12, m.bloomScreen()))
	if !strings.Contains(got, "window too small") {
		t.Fatalf("expected min-size note, got:\n%s", got)
	}
}

func TestBloomMouseClickTrackRow(t *testing.T) {
	m := bloomTestModel(t)
	_ = m.ui.View(120, 36, m.bloomLayout())
	cmd, ok := m.ui.Click(trackRowID(0))
	if !ok {
		t.Fatalf("track row has no clickable rect in frame")
	}
	if cmd == nil {
		t.Fatalf("expected click command")
	}
	msg := cmd()
	pick, ok := msg.(trackPickMsg)
	if !ok {
		t.Fatalf("expected trackPickMsg, got %T", msg)
	}
	next, _ := m.Update(pick)
	m = next.(Model)
	if m.view != viewExerciseList || m.selectedTrack == "" {
		t.Fatalf("expected track pick to open exercise list, view=%v track=%q", m.view, m.selectedTrack)
	}
}

func TestBloomAllViewsRenderAtWidth(t *testing.T) {
	m := bloomTestModel(t)
	m.view = viewTrackSelect
	m.selectedTrack = "docker"
	m.exerciseCursor = 0
	cases := []struct {
		name string
		set  func(*Model)
		want string
	}{
		{"home", func(m *Model) { m.view = viewHome }, "mission control"},
		{"tracks", func(m *Model) { m.view = viewTrackSelect }, "select a track"},
		{"list", func(m *Model) {
			m.view = viewExerciseList
			m.selectedTrack = "docker"
		}, "docker"},
		{"detail", func(m *Model) {
			m.view = viewExerciseDetail
			m.selectedTrack = "docker"
			m.selectedEx = m.catalog[0].Exercise
			m.selectedExPath = m.catalog[0].Dir
		}, "brief"},
		{"hint", func(m *Model) {
			m.view = viewHintPeek
			m.selectedEx = m.catalog[0].Exercise
			m.hintContent = "free hint"
		}, "free hint"},
		{"start", func(m *Model) {
			m.view = viewStartConfirm
			m.selectedEx = m.catalog[0].Exercise
		}, "Start Exercise"},
		{"check", func(m *Model) {
			m.view = viewCheckRun
			m.selectedEx = m.catalog[0].Exercise
			m.checkOutput = []string{"checking foo", "checking bar"}
			m.checkRunning = true
		}, "running check"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clone := m
			tc.set(&clone)
			rendered := ansi.Strip(bloom.Render(110, 32, clone.bloomLayout()))
			if !strings.Contains(rendered, tc.want) {
				t.Fatalf("%s view missing %q:\n%s", tc.name, tc.want, rendered)
			}
			for i, line := range strings.Split(rendered, "\n") {
				if w := ansi.StringWidth(line); w > 110 {
					t.Fatalf("%s line %d width %d > 110: %q", tc.name, i, w, line)
				}
			}
		})
	}
}

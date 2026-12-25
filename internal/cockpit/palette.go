package cockpit

import (
	"os"

	tea "charm.land/bubbletea/v2"

	"gymctl/internal/ui"
)

func (m Model) openPalette() (tea.Model, tea.Cmd) {
	items := []ui.Command{
		{ID: "brief", Label: "Read exercise brief", Shortcut: "Ctrl+B"},
		{ID: "answers", Label: "Edit answers", Shortcut: "Ctrl+A"},
		{ID: "check", Label: "Check solution", Shortcut: "Ctrl+K"},
	}
	if m.canDemo() {
		for i, c := range m.demoChoices() {
			item := ui.Command{ID: "demo " + c.Skill, Label: "Demo · " + c.Label}
			if i == 0 {
				item.Shortcut = "F8"
			}
			items = append(items, item)
		}
	}
	if m.cfg.Observe {
		label := "Mute observation nudges"
		if m.observation.quiet {
			label = "Enable observation nudges"
		}
		items = append(items, ui.Command{ID: "timeline", Label: "Practice timeline", Shortcut: ":timeline"}, ui.Command{ID: "quiet", Label: label, Shortcut: ":quiet"})
	}
	if !m.cfg.StrictLocked {
		items = append(items, ui.Command{ID: "hints", Label: "Preview hints", Shortcut: "Ctrl+G"}, ui.Command{ID: "coach", Label: "Ask the coach", Shortcut: "Ctrl+T"})
	}
	if m.drawerOpen {
		items = append(items, ui.Command{ID: "zen", Label: "Focus terminal", Shortcut: ":zen"})
	} else {
		items = append(items, ui.Command{ID: "split", Label: "Dock side panel", Shortcut: ":split"})
	}
	if m.hasActiveExam() {
		items = append(items, ui.Command{ID: "status", Label: "Exam navigator", Shortcut: ":status"}, ui.Command{ID: "flag", Label: "Toggle question flag", Shortcut: ":flag"})
	}
	items = append(items, ui.Command{ID: "help", Label: "Keyboard shortcuts", Shortcut: "?"})
	var cmd tea.Cmd
	m.palette, cmd = ui.OpenPalette(items, os.Getenv("NO_COLOR") != "")
	return m, cmd
}

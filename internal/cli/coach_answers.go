package cli

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"gymctl/internal/cockpit"
)

func (m coachTUIModel) answerCommand(line string) (tea.Model, tea.Cmd) {
	if line == "/answers check" {
		return m.runCheck()
	}
	entry, err := (liveMCPBackend{}).resolveExercise(m.name)
	if err != nil {
		m.status = err.Error()
		return m, nil
	}
	dir, err := resolveWorkDir(m.name)
	if err != nil {
		m.status = err.Error()
		return m, nil
	}
	ex := entry.Exercise
	if m.answers == nil {
		editor := cockpit.NewAnswerEditor(ex, nil, func(values map[string]string) error {
			if _, err := answerFilePath(ex); err != nil {
				return err
			}
			return saveExerciseAnswers(ex, dir, values)
		})
		// A save merges the form's edits onto the file as it is then.
		editor.SetLoader(func() map[string]string { return loadExerciseAnswers(ex, dir) })
		m.answers = &editor
	}
	// Pick up answers written from the shell since the form was last open.
	m.answers.Reload(loadExerciseAnswers(ex, dir))
	m.status = ""
	if line == "/answers" {
		m.showAnswers = true
	} else {
		m.status = m.answers.Set(strings.TrimPrefix(line, "/answers "))
	}
	return m, nil
}

func (m coachTUIModel) answerKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+q":
		return m, tea.Quit
	case "esc", "ctrl+a":
		m.showAnswers = false
		m.status = ""
	case "ctrl+k":
		if err := m.answers.Save(); err != nil {
			m.status = err.Error()
			return m, nil
		}
		return m.runCheck()
	default:
		m.status = m.answers.Key(msg)
	}
	return m, nil
}

func (m coachTUIModel) runCheck() (tea.Model, tea.Cmd) {
	if m.check == nil || m.checking {
		return m, nil
	}
	m.checking = true
	m.status = "Running checks…"
	fn := m.check
	return m, func() tea.Msg {
		p, t, err := fn()
		return coachTUICheckMsg{passed: p, total: t, err: err}
	}
}

func (m coachTUIModel) answerView() tea.View {
	w := max(20, m.width-2)
	lines := []string{coachCyanStyle.Render(ansi.Truncate(" ◆ "+m.title, w, "…")),
		m.answers.View(w, max(5, m.height-4), true),
		coachAmberStyle.Render(ansi.Truncate(m.status, w, "…")),
		coachDimStyle.Render(ansi.Truncate(" Tab move · Enter save & next · Ctrl+S save · Ctrl+K grade · Esc back", w, "…"))}
	v := tea.NewView(strings.Join(lines, "\n"))
	v.AltScreen = true
	return v
}

package cockpit

import (
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
)

// ShellShortcut holds a possible app command only at the start of a line.
// An unmatched prefix is released to the PTY without changing its bytes.
type ShellShortcut struct {
	pending string
	busy    bool
}

func (s ShellShortcut) Pending() string { return s.pending }

func IsAnswersCommand(line string) bool {
	return line == "/answers" || strings.HasPrefix(line, "/answers ")
}

func (s *ShellShortcut) Input(raw []byte) ([]byte, string) {
	key := string(raw)
	if key == "\r" && (s.pending == "/tutor" || IsAnswersCommand(s.pending)) {
		command := strings.TrimSpace(s.pending)
		*s = ShellShortcut{}
		return nil, command
	}
	if s.pending != "" {
		switch key {
		case "\x7f":
			s.pending = dropLastRune(s.pending)
			return nil, ""
		case "\x03", "\x15", "\x1b":
			s.pending = ""
			return nil, ""
		}
	}
	if !s.busy && len(raw) > 0 {
		line := s.pending + key
		if strings.HasPrefix("/tutor", line) || strings.HasPrefix("/answers", line) || IsAnswersCommand(line) {
			if strings.IndexFunc(key, unicode.IsControl) < 0 {
				s.pending = line
			}
			return nil, ""
		}
	}
	if s.pending != "" {
		raw = append([]byte(s.pending), raw...)
		s.pending = ""
	}
	if len(raw) > 0 {
		s.busy = key != "\r" && key != "\x03" && key != "\x15"
	}
	return raw, ""
}

// Passthrough releases any held prefix ahead of input for a full-screen
// program such as vim or less, where a leading slash is a search, not an app
// command. The shell line state is unchanged.
func (s *ShellShortcut) Passthrough(raw []byte) []byte {
	raw = append([]byte(s.pending), raw...)
	s.pending = ""
	return raw
}

// PasteRefused is shown when pasted lines begin with an app command.
const PasteRefused = "Paste one /answers line at a time, then press Enter"

// Paste returns the held prefix to write ahead of pasted text that must reach
// the PTY unchanged, such as text with line breaks. Lines that begin with an
// app command at the prompt are refused so they never run as shell commands.
func (s *ShellShortcut) Paste(text string, fullScreen bool) (held []byte, refused bool) {
	if !fullScreen && !s.busy && IsAnswersCommand(s.pending+text) {
		return nil, true
	}
	held = []byte(s.pending)
	s.pending = ""
	if !fullScreen {
		s.busy = !strings.HasSuffix(text, "\n") && !strings.HasSuffix(text, "\r")
	}
	return held, false
}

// IsMultilinePaste reports pasted text that cannot be an app command.
func IsMultilinePaste(text string) bool {
	return strings.IndexFunc(text, unicode.IsControl) >= 0
}

func (m Model) terminalPaste(text string) (tea.Model, tea.Cmd) {
	if m.cfg.Terminal == nil {
		return m, nil
	}
	fullScreen := m.cfg.Terminal.AltScreen()
	if !IsMultilinePaste(text) && !fullScreen {
		return m.terminalText([]byte(text))
	}
	held, refused := m.shellShortcut.Paste(text, fullScreen)
	if refused {
		m.statusNotice = PasteRefused
		return m, nil
	}
	if m.cfg.Terminal.IsScrolledUp() {
		_ = m.cfg.Terminal.ScrollBottom()
	}
	if len(held) > 0 {
		_, _ = m.cfg.Terminal.WriteInput(held)
	}
	_, _ = m.cfg.Terminal.Paste([]byte(text))
	return m, nil
}

func (m Model) terminalText(raw []byte) (tea.Model, tea.Cmd) {
	if m.cfg.Terminal == nil {
		return m, nil
	}
	var command string
	if m.cfg.Terminal.AltScreen() {
		raw = m.shellShortcut.Passthrough(raw)
	} else {
		raw, command = m.shellShortcut.Input(raw)
	}
	if command == "/tutor" {
		return m.openCoach()
	}
	if IsAnswersCommand(command) {
		return m.answerCommand(command)
	}
	if len(raw) > 0 {
		if m.cfg.Terminal.IsScrolledUp() {
			_ = m.cfg.Terminal.ScrollBottom()
		}
		_, _ = m.cfg.Terminal.WriteInput(raw)
	}
	return m, nil
}

func (m Model) answerCommand(line string) (tea.Model, tea.Cmd) {
	switch line {
	case "/answers":
		return m.openTab(TabAnswers, ModePanel)
	case "/answers check":
		return m.executeCommand("check")
	default:
		m.reloadAnswers()
		m.statusNotice = m.answerNotice(m.answers.Set(strings.TrimPrefix(line, "/answers ")))
		return m, nil
	}
}

// answerNotice words a save for the exam in progress: a strict exam grades
// nothing until it is submitted, so the notice does not offer a check.
func (m *Model) answerNotice(notice string) string {
	if strings.HasPrefix(notice, "Saved") && m.examLock("checks are") != "" {
		return "Saved · graded when the exam is submitted"
	}
	return notice
}

// reloadAnswers picks up answers the learner wrote from the shell.
func (m *Model) reloadAnswers() {
	if m.cfg.LoadAnswers != nil {
		m.answers.Reload(m.cfg.LoadAnswers())
	}
}

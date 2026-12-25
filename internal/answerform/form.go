// Package answerform is the full-screen form for typing or picking an
// exercise's declared answers.
package answerform

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"gymctl/internal/scenario"
)

var (
	titleStyle    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("220"))
	labelStyle    = lipgloss.NewStyle().Bold(true)
	focusStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("86")).Bold(true)
	dimStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	selectedStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("86"))
	errorStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("203"))
)

// Model edits one value per input field. Text fields take typed input;
// choice fields are picked with the arrow keys or the choice's key.
type Model struct {
	title     string
	fields    []scenario.AnswerField
	values    map[string]string
	focus     int
	submitted bool
	message   string
	width     int
}

// New builds a form for the fields that take input, prefilled from values.
// Choice values are normalized to the choice key.
func New(title string, fields []scenario.AnswerField, values map[string]string) Model {
	m := Model{title: title, values: map[string]string{}}
	for _, f := range fields {
		if !f.TakesInput() {
			continue
		}
		m.fields = append(m.fields, f)
		v := strings.TrimSpace(values[f.Key])
		if f.IsMultipleChoice() {
			if c, ok := f.MatchChoice(v); ok {
				v = c.Key
			} else {
				v = ""
			}
		}
		m.values[f.Key] = v
	}
	return m
}

// Values returns the edited answers keyed by field key.
func (m Model) Values() map[string]string {
	out := make(map[string]string, len(m.values))
	for k, v := range m.values {
		out[k] = strings.TrimSpace(v)
	}
	return out
}

// Submitted reports whether the learner saved the form (Enter on the last
// field or ctrl+s) rather than cancelling it.
func (m Model) Submitted() bool { return m.submitted }

func (m Model) Init() tea.Cmd { return nil }

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if len(m.fields) == 0 {
		return m, tea.Quit
	}
	field := m.fields[m.focus]
	m.message = ""
	switch msg.String() {
	case "ctrl+c", "esc":
		return m, tea.Quit
	case "ctrl+s":
		m.submitted = true
		return m, tea.Quit
	case "tab", "down":
		if field.IsMultipleChoice() && msg.String() == "down" {
			m.moveChoice(field, 1)
			return m, nil
		}
		m.focus = (m.focus + 1) % len(m.fields)
		return m, nil
	case "shift+tab", "up":
		if field.IsMultipleChoice() && msg.String() == "up" {
			m.moveChoice(field, -1)
			return m, nil
		}
		m.focus = (m.focus - 1 + len(m.fields)) % len(m.fields)
		return m, nil
	case "enter":
		if m.focus == len(m.fields)-1 {
			m.submitted = true
			return m, tea.Quit
		}
		m.focus++
		return m, nil
	}

	if field.IsMultipleChoice() {
		if c, ok := field.MatchChoice(msg.Text); ok && msg.Text != "" {
			m.values[field.Key] = c.Key
		} else if msg.Text != "" {
			m.message = "pick " + strings.Join(field.AcceptedChoiceInputs(), ", ") + " or use ↑/↓"
		}
		return m, nil
	}
	switch msg.String() {
	case "backspace":
		r := []rune(m.values[field.Key])
		if len(r) > 0 {
			m.values[field.Key] = string(r[:len(r)-1])
		}
	case "ctrl+u":
		m.values[field.Key] = ""
	default:
		if msg.Text != "" {
			m.values[field.Key] += msg.Text
		}
	}
	return m, nil
}

// moveChoice selects the next or previous choice, starting from the first.
func (m *Model) moveChoice(field scenario.AnswerField, delta int) {
	n := len(field.Choices)
	idx := -1
	for i, c := range field.Choices {
		if c.Key == m.values[field.Key] {
			idx = i
		}
	}
	if idx < 0 {
		idx = 0
		if delta < 0 {
			idx = n - 1
		}
	} else {
		idx = (idx + delta + n) % n
	}
	m.values[field.Key] = field.Choices[idx].Key
}

func (m Model) View() tea.View {
	var b strings.Builder
	b.WriteString(titleStyle.Render(m.title) + "\n")
	b.WriteString(dimStyle.Render("tab/shift+tab move · ↑/↓ or a letter picks a choice · enter next · ctrl+s save · esc cancel") + "\n\n")
	for i, f := range m.fields {
		focused := i == m.focus
		marker := "  "
		label := labelStyle.Render(f.Key)
		if focused {
			marker = focusStyle.Render("› ")
			label = focusStyle.Render(f.Key)
		}
		line := marker + label
		if p := strings.TrimSpace(f.Prompt); p != "" {
			line += dimStyle.Render("  " + p)
		}
		b.WriteString(line + "\n")
		if f.IsMultipleChoice() {
			for _, c := range f.Choices {
				box := "( )"
				text := c.Line()
				if m.values[f.Key] == c.Key {
					box = "(•)"
					text = selectedStyle.Render(text)
				}
				b.WriteString("    " + box + " " + text + "\n")
			}
		} else {
			value := m.values[f.Key]
			cursor := ""
			if focused {
				cursor = focusStyle.Render("▏")
			}
			if value == "" && !focused {
				value = dimStyle.Render("—")
			}
			b.WriteString("    " + value + cursor + "\n")
			if hint := f.InputHint(); hint != "" && focused {
				b.WriteString("    " + dimStyle.Render(hint) + "\n")
			}
		}
		b.WriteString("\n")
	}
	if m.message != "" {
		b.WriteString(errorStyle.Render(m.message) + "\n")
	}
	v := tea.NewView(b.String())
	v.AltScreen = true
	return v
}

// Run shows the form and returns the answers, and false if it was cancelled.
func Run(title string, fields []scenario.AnswerField, values map[string]string) (map[string]string, bool, error) {
	final, err := tea.NewProgram(New(title, fields, values)).Run()
	if err != nil {
		return nil, false, err
	}
	m, ok := final.(Model)
	if !ok || !m.Submitted() {
		return nil, false, nil
	}
	return m.Values(), true, nil
}

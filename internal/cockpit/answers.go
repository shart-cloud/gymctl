package cockpit

import (
	"fmt"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"gymctl/internal/scenario"
)

// AnswerEditor is shared by the cockpit drawer and standalone coach.
type AnswerEditor struct {
	// Inline answer form state
	answerFields []scenario.AnswerField
	answerValues map[string]string
	answerCursor int
	save         func(map[string]string) error
	// load reads the answers on disk. The shell (`/answers key=value`,
	// `gymctl answer --set`) and the tutor write the same file, so the form
	// is never the only writer. Nil means the form's values are all there is.
	load func() map[string]string
	// edited holds the fields changed in the form and not on disk yet.
	edited map[string]bool
}

func NewAnswerEditor(ex *scenario.Exercise, initialKV map[string]string, save func(map[string]string) error) AnswerEditor {
	var fields []scenario.AnswerField
	if ex != nil && ex.Spec.Answers != nil {
		for _, f := range ex.Spec.Answers.Fields {
			if f.TakesInput() {
				fields = append(fields, f)
			}
		}
	}
	vals := map[string]string{}
	for k, v := range initialKV {
		vals[k] = v
	}

	return AnswerEditor{answerFields: fields, answerValues: vals, save: save, edited: map[string]bool{}}
}

// SetLoader tells the editor how to read the answers on disk, so that a save
// merges the learner's edits onto what is there instead of replacing it.
func (m *AnswerEditor) SetLoader(load func() map[string]string) { m.load = load }

// Dirty reports whether the form holds edits that are not on disk yet.
func (m *AnswerEditor) Dirty() bool { return len(m.edited) > 0 }

func (m *AnswerEditor) edit(key, value string) {
	m.answerValues[key] = value
	if m.edited == nil {
		m.edited = map[string]bool{}
	}
	m.edited[key] = true
}

// Save writes pending edits. Only the fields the learner changed in the form
// are written, onto the answers that are on disk at this moment: a value
// saved from the shell or by the tutor while the form was open is kept, not
// replaced by what the form showed when it loaded. An untouched form never
// rewrites the file.
func (m *AnswerEditor) Save() error {
	if len(m.answerFields) == 0 || !m.Dirty() {
		return nil
	}
	if m.save == nil {
		return fmt.Errorf("answer storage unavailable")
	}
	values := m.merged()
	if err := m.save(values); err != nil {
		return err
	}
	m.answerValues = values
	clear(m.edited)
	return nil
}

// merged is the answers on disk with the form's pending edits applied.
func (m *AnswerEditor) merged() map[string]string {
	values := map[string]string{}
	source := m.answerValues
	if m.load != nil {
		source = m.load()
	}
	for k, v := range source {
		values[k] = v
	}
	for key := range m.edited {
		values[key] = m.answerValues[key]
	}
	return values
}

// Reload adopts the values on disk. Fields with unsaved edits keep what the
// learner typed.
func (m *AnswerEditor) Reload(values map[string]string) {
	next := map[string]string{}
	for k, v := range values {
		next[k] = v
	}
	for key := range m.edited {
		next[key] = m.answerValues[key]
	}
	m.answerValues = next
}

// Set saves one declared answer. Everything after the first equals sign is literal.
func (m *AnswerEditor) Set(input string) string {
	if len(m.answerFields) == 0 {
		return "This exercise uses checks only"
	}
	key, value, ok := strings.Cut(input, "=")
	key, value = strings.TrimSpace(key), strings.TrimSpace(value)
	if !ok || value == "" || strings.IndexFunc(input, unicode.IsControl) >= 0 {
		return "Use /answers key=value"
	}
	for i, f := range m.answerFields {
		if f.Key != key {
			continue
		}
		if f.IsMultipleChoice() {
			c, ok := f.MatchChoice(value)
			if !ok {
				return "Choose " + strings.Join(f.AcceptedChoiceInputs(), ", ")
			}
			value = c.Key
		}
		old, wasEdited := m.answerValues[key], m.edited[key]
		m.edit(key, value)
		if err := m.Save(); err != nil {
			m.answerValues[key] = old
			if !wasEdited {
				delete(m.edited, key)
			}
			return "Save failed: " + err.Error()
		}
		m.answerCursor = i
		return "Saved " + key + " · /answers check to grade"
	}
	return "Unknown field · open /answers to see the keys"
}

func (m *AnswerEditor) Paste(text string) string {
	if len(m.answerFields) == 0 {
		return "This exercise uses checks only"
	}
	f := m.answerFields[m.answerCursor]
	if strings.IndexFunc(text, unicode.IsControl) >= 0 {
		return "Enter one line per field"
	}
	if f.IsMultipleChoice() {
		c, ok := f.MatchChoice(text)
		if !ok {
			return "Choose " + strings.Join(f.AcceptedChoiceInputs(), ", ")
		}
		m.edit(f.Key, c.Key)
	} else {
		m.edit(f.Key, m.answerValues[f.Key]+text)
	}
	return ""
}

func (m *AnswerEditor) Key(msg tea.KeyPressMsg) string {
	if len(m.answerFields) == 0 {
		return "This exercise uses checks only"
	}
	key := m.answerFields[m.answerCursor].Key
	switch msg.String() {
	case "up", "shift+tab":
		m.answerCursor = (m.answerCursor + len(m.answerFields) - 1) % len(m.answerFields)
	case "down", "tab":
		m.answerCursor = (m.answerCursor + 1) % len(m.answerFields)
	case "ctrl+u":
		if m.answerValues[key] != "" {
			m.edit(key, "")
		}
	case "backspace":
		if v := m.answerValues[key]; v != "" {
			m.edit(key, dropLastRune(v))
		}
	case "ctrl+s", "enter":
		if err := m.Save(); err != nil {
			return "Save failed: " + err.Error()
		}
		if msg.String() == "enter" {
			m.answerCursor = (m.answerCursor + 1) % len(m.answerFields)
		}
		return "Saved · Ctrl+K to grade"
	case "space":
		return m.Paste(" ")
	default:
		if msg.Text != "" {
			return m.Paste(msg.Text)
		}
	}
	return ""
}

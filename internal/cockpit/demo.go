package cockpit

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"gymctl/internal/instruction"
	"gymctl/internal/termemu"
)

// DemoChoice is one worked example the cockpit can open.
type DemoChoice struct {
	Skill string
	Label string
}

// BuiltinDemoChoices lists the worked examples that ship with gymctl.
func BuiltinDemoChoices() []DemoChoice {
	var choices []DemoChoice
	for _, s := range instruction.BuiltinSkills() {
		choices = append(choices, DemoChoice{Skill: s.ID, Label: s.Label})
	}
	return choices
}

// demoChoices are the examples offered for this exercise. Without a
// configured list only the built-in ones exist.
func (m Model) demoChoices() []DemoChoice {
	if m.cfg.Demos != nil {
		return m.cfg.Demos
	}
	return BuiltinDemoChoices()
}

// offersDemo reports whether the palette and the coach may offer a demo for
// the skill. A demo an agent queued through the hooks is resolved separately.
func (m Model) offersDemo(skill string) bool {
	return slices.ContainsFunc(m.demoChoices(), func(c DemoChoice) bool { return c.Skill == skill })
}

// resolveDemo looks the skill's commands up. Nothing typed by a coach or sent
// over the hook bridge reaches the demo shell: only the skill id does.
func (m Model) resolveDemo(skill string) (instruction.Demo, error) {
	if m.cfg.ResolveDemo != nil {
		return m.cfg.ResolveDemo(skill)
	}
	if d, ok := instruction.BuiltinDemo(skill); ok {
		return d, nil
	}
	return instruction.Demo{}, fmt.Errorf("no demo for %s", skill)
}

func (m Model) canDemo() bool {
	return m.cfg.Terminal != nil && termemu.Available() && m.cfg.ExamSession == nil && !m.cfg.StrictLocked
}

func (m Model) demoSize() (uint16, uint16) {
	return uint16(m.leftPaneWidth() - 4), uint16(max(5, m.height-8))
}

func (m *Model) startDemo(skill string) error {
	if !m.canDemo() {
		return fmt.Errorf("demos require an embedded practice terminal outside exams")
	}
	if m.demo != nil {
		if m.demo.Skill != skill {
			return fmt.Errorf("focus the open demo and press F9 before switching")
		}
		return nil
	}
	cols, rows := m.demoSize()
	spec, err := m.resolveDemo(skill)
	var demo *instruction.DemoTerminal
	if err == nil {
		demo, err = instruction.StartDemoTerminal(spec, cols, rows)
	}
	if err != nil {
		if m.cfg.Hooks != nil {
			m.cfg.Hooks.EndDemo()
		}
		return err
	}
	m.demo = demo
	m.coaching.demoSeen = false
	if m.cfg.Observe {
		m.observation.add(m.currentQuestionElapsedSec(), "demo · "+skill)
	}
	return nil
}

// demoUnavailable says why no worked example can open, or "".
func (m *Model) demoUnavailable() string {
	switch {
	case m.examLock("worked examples are") != "":
		return "Worked examples are locked until the exam ends"
	case m.cfg.ExamSession != nil:
		return "Worked examples are unavailable during an exam"
	case !m.canDemo():
		return "Worked examples need the embedded terminal (make build-ghostty)"
	}
	return ""
}

func (m Model) openDemo(skill string) (tea.Model, tea.Cmd) {
	if why := m.demoUnavailable(); why != "" {
		m.statusNotice = why
		return m, nil
	}
	if skill == "" {
		if m.demo != nil {
			skill = m.demo.Skill
		} else if m.cfg.Hooks != nil {
			skill = m.cfg.Hooks.Demo()
		}
		if skill == "" {
			skill = m.coaching.offer
		}
		if choices := m.demoChoices(); skill == "" && len(choices) > 0 {
			skill = choices[0].Skill
		}
		if skill == "" {
			m.statusNotice = "No worked example is available for this exercise"
			return m, nil
		}
	}
	// The learner opens it now. A demo that is already open, or one an agent
	// queued through gym_demo_run, was counted when it was started.
	opened := m.demo == nil
	if h := m.cfg.Hooks; h != nil && m.demo == nil {
		state := h.State()
		opened = state.Demo == ""
		if state.Demo == "" {
			if err := h.ReserveDemo(state.Session, skill); err != nil {
				m.statusNotice = err.Error()
				return m, nil
			}
		} else if state.Demo != skill {
			m.statusNotice = "Press F8 to view the queued demo"
			return m, nil
		}
	}
	if err := m.startDemo(skill); err != nil {
		m.statusNotice = err.Error()
		return m, nil
	}
	notice := ""
	if opened {
		notice = m.recordDemo(skill)
	}
	m.drawerOpen = true
	next, cmd := m.openTab(TabDemo, ModePanel)
	if model, ok := next.(Model); ok && notice != "" {
		model.statusNotice = notice
		next = model
	}
	return next, cmd
}

// recordDemo counts a worked example the learner has just opened as
// assistance, the way `gymctl learn --demo` and gym_demo_run do: the open
// repetition on the skill and the current exercise are no longer unassisted.
// It returns the notice to show.
func (m *Model) recordDemo(skill string) string {
	m.demoAssist = ""
	if m.cfg.RecordDemo == nil {
		return ""
	}
	marked, err := m.cfg.RecordDemo(skill)
	notice := ""
	if len(marked) > 0 {
		m.demoAssist = "counts as assistance"
		notice = "Worked example counts as assistance: " + strings.Join(marked, ", ")
	}
	if err != nil {
		if m.demoAssist == "" {
			m.demoAssist = "assistance not recorded"
		}
		notice = strings.TrimPrefix(notice+" · could not record the worked example: "+err.Error(), " · ")
	}
	return notice
}

func (m Model) demoKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "f9":
		m.CloseDemo()
		m.demo = nil
		m.demoAssist = ""
		return m.openTab(TabBrief, ModeTerminal)
	case "f8", "esc":
		m.mode = ModeTerminal
	case "shift+pgup":
		_ = m.demo.ScrollDelta(-5)
	case "shift+pgdown":
		_ = m.demo.ScrollDelta(5)
	default:
		if raw := EncodeKey(msg); len(raw) > 0 {
			_ = m.demo.ScrollBottom()
			if _, err := m.demo.WriteInput(raw); err != nil {
				m.statusNotice = "Demo ended · F9 closes"
			} else if msg.String() == "enter" {
				m.demoAdvanced(m.demo.Skill)
			}
		}
	}
	return m, nil
}

func (m Model) CloseDemo() {
	if m.demo != nil {
		m.demo.Close()
		if m.cfg.Hooks != nil {
			m.cfg.Hooks.EndDemo()
		}
	}
}

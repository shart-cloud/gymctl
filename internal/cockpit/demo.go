package cockpit

import (
	"fmt"

	tea "charm.land/bubbletea/v2"

	"gymctl/internal/instruction"
	"gymctl/internal/termemu"
)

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
	demo, err := instruction.StartDemo(skill, cols, rows)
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

func (m Model) openDemo(skill string) (tea.Model, tea.Cmd) {
	if !m.canDemo() {
		m.statusNotice = "Demos need an embedded terminal outside exams"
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
		if skill == "" {
			skill = "row-filtering"
		}
	}
	if h := m.cfg.Hooks; h != nil && m.demo == nil {
		state := h.State()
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
	m.drawerOpen = true
	return m.openTab(TabDemo, ModePanel)
}

func (m Model) demoKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "f9":
		m.CloseDemo()
		m.demo = nil
		return m.openTab(TabBrief, ModeTerminal)
	case "f8", "esc":
		m.mode = ModeTerminal
	case "shift+pgup":
		_ = m.demo.ScrollDelta(-5)
	case "shift+pgdown":
		_ = m.demo.ScrollDelta(5)
	default:
		if raw := encodeKey(msg); len(raw) > 0 {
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

package cockpit

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"gymctl/internal/mcpserver"
	"gymctl/internal/ui"
)

type hintPanel struct {
	previousTab         Tab
	previousMode        InputMode
	previousModal       bool
	snapshot            *mcpserver.HintSnapshot
	loading, confirming bool
	// locked is the exam's refusal to show hints.
	locked string
	err    error
	scroll int
	lines  map[int][]string
}

type hintResult struct {
	unlocked   bool
	generation uint64
	snapshot   *mcpserver.HintSnapshot
	err        error
}

func (m Model) openHints() (tea.Model, tea.Cmd) {
	m.hints.previousTab, m.hints.previousMode, m.hints.previousModal = m.activeTab, m.mode, m.modalOpen
	if m.mode == ModeCommand {
		m.hints.previousMode = ModeNormal
	}
	m.statusNotice = ""
	m.activeTab, m.mode = TabHints, ModePanel
	m.modalOpen, m.modalHelp = !m.drawerOpen, false
	m.hints.confirming = false
	return m.fetchHints(nil)
}

func (m Model) fetchHints(preview *mcpserver.HintSnapshot) (tea.Model, tea.Cmd) {
	if m.hints.loading {
		return m, nil
	}
	// Asked on every look and every unlock: the exam may have started or
	// ended since the drawer was last open.
	if m.hints.locked = m.examLock("hints are"); m.hints.locked != "" {
		m.hints.snapshot, m.hints.err = nil, nil
		return m, nil
	}
	if m.cfg.Hints == nil || m.cfg.Context == nil {
		return m, nil
	}
	m.hints.loading, m.hints.err, m.hints.snapshot = true, nil, nil
	name, load, generation := m.cfg.Context.Name, m.cfg.Hints, m.generation
	return m, func() tea.Msg {
		snapshot, err := load(name, preview)
		return hintResult{generation: generation, snapshot: snapshot, err: err, unlocked: err == nil && preview != nil && snapshot != nil && snapshot.HintsUsed > preview.HintsUsed}
	}
}

func (m Model) hintKey(key string) (tea.Model, tea.Cmd) {
	h := &m.hints
	if key == "esc" || key == "ctrl+g" {
		if h.confirming {
			h.confirming = false
			return m, nil
		}
		m.activeTab, m.modalOpen, m.mode = h.previousTab, h.previousModal, h.previousMode
		return m, nil
	}
	if h.confirming {
		h.confirming = false
		if key == "y" {
			return m.fetchHints(h.snapshot)
		}
		return m, nil
	}
	switch key {
	case "enter":
		h.confirming = h.snapshot != nil && h.snapshot.HintsRemaining > 0
	case "up", "k":
		h.scroll = max(0, h.scroll-1)
	case "down", "j":
		h.scroll++
	}
	return m, nil
}

func (m Model) renderHints(width, height int) string {
	h := m.hints
	switch {
	case h.locked != "":
		return lockedPanel(h.locked, width)
	case h.loading:
		return "Reading hints…"
	case h.err != nil:
		return ansi.Wrap(h.err.Error(), width, "")
	case h.snapshot == nil:
		return "Hints unavailable."
	}
	s := h.snapshot
	total := s.HintsUsed + s.HintsRemaining
	if total == 0 {
		return "No hints for this exercise."
	}
	title := fmt.Sprintf("HINTS   %d / %d unlocked", s.HintsUsed, total)
	prompt := "All hints unlocked"
	if s.HintsRemaining > 0 {
		prompt = fmt.Sprintf("Enter  Reveal #%d · %d pts", s.HintsUsed+1, s.NextHintCost)
		if h.confirming {
			prompt = fmt.Sprintf("Spend %d pts?  y / Esc", s.NextHintCost)
		}
	}
	lines, ok := h.lines[width]
	if !ok {
		var b strings.Builder
		for i := len(s.UnlockedHints) - 1; i >= 0; i-- {
			fmt.Fprintf(&b, "**Hint %d**\n\n%s\n\n", i+1, s.UnlockedHints[i])
		}
		if b.Len() == 0 {
			b.WriteString("Start with a small clue. You can reread unlocked hints without spending more points.")
		}
		lines = strings.Split(ui.Markdown(b.String(), width), "\n")
		h.lines[width] = lines
	}
	n := max(1, height-5)
	start := min(h.scroll, max(0, len(lines)-n))
	return accent.Render(title) + "\n" + meter(s.HintsUsed, total, width) + "\n\n" + amber.Render(prompt) + "\n\n" + strings.Join(lines[start:min(len(lines), start+n)], "\n")
}

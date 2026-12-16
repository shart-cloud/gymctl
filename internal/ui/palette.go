package ui

import (
	"fmt"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Command is a local action. Search text is never executed.
type Command struct {
	ID, Label, Shortcut string
}

type Palette struct {
	items  []Command
	query  string
	cursor int
	*Entrance
	mono bool
}

// Entrance slides a new surface into place for three frames, then stops.
type Entrance struct{ remaining int }
type EntranceFrame struct{ owner *Entrance }

func OpenPalette(items []Command, mono bool) (*Palette, tea.Cmd) {
	entrance, cmd := StartEntrance(mono)
	return &Palette{items: items, mono: mono, Entrance: entrance}, cmd
}

func StartEntrance(mono bool) (*Entrance, tea.Cmd) {
	if mono || os.Getenv("GYMCTL_REDUCED_MOTION") != "" {
		return nil, nil
	}
	e := &Entrance{remaining: 3}
	return e, e.tick()
}

func (e *Entrance) Offset() int {
	if e == nil {
		return 0
	}
	return e.remaining
}

func (e *Entrance) tick() tea.Cmd {
	return tea.Tick(40*time.Millisecond, func(time.Time) tea.Msg { return EntranceFrame{e} })
}

func (e *Entrance) Advance(msg EntranceFrame) tea.Cmd {
	if e == nil || e != msg.owner || e.remaining == 0 {
		return nil
	}
	e.remaining--
	if e.remaining > 0 {
		return e.tick()
	}
	return nil
}

func (p *Palette) matches() []Command {
	words := strings.Fields(strings.ToLower(p.query))
	var matches []Command
	for _, item := range p.items {
		search := strings.ToLower(item.ID + " " + item.Label + " " + item.Shortcut)
		found := true
		for _, word := range words {
			if !strings.Contains(search, word) {
				found = false
				break
			}
		}
		if found {
			matches = append(matches, item)
		}
	}
	return matches
}

// Key returns a selected ID or an empty string on dismissal.
func (p *Palette) Key(msg tea.KeyPressMsg) (id string, closePanel bool) {
	items := p.matches()
	switch msg.String() {
	case "esc", "f2", "ctrl+c":
		return "", true
	case "up", "shift+tab":
		if len(items) > 0 {
			p.cursor = (p.cursor + len(items) - 1) % len(items)
		}
	case "down", "tab":
		if len(items) > 0 {
			p.cursor = (p.cursor + 1) % len(items)
		}
	case "enter":
		if len(items) > 0 {
			return items[p.cursor].ID, true
		}
	case "backspace":
		_, n := utf8.DecodeLastRuneInString(p.query)
		p.query = p.query[:len(p.query)-n]
		p.cursor = 0
	case "ctrl+u":
		p.query = ""
		p.cursor = 0
	default:
		if msg.Text != "" {
			p.query += msg.Text
			p.cursor = 0
		}
	}
	return "", false
}

func (p *Palette) Overlay(base string, w, h int) string {
	if w < 22 || h < 8 {
		label := "No matches"
		if items := p.matches(); len(items) > 0 {
			label = items[p.cursor].Label
		}
		rows := []string{ansi.Truncate("› "+label, w, "…")}
		if h > 1 {
			rows = append(rows, ansi.Truncate("Find "+p.query, w, "…"))
		}
		if h > 2 {
			rows = append(rows, ansi.Truncate("Esc back", w, "…"))
		}
		return strings.Join(rows, "\n")
	}
	title := lipgloss.NewStyle().Bold(true)
	focus := title.Reverse(true)
	border := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(0, 1)
	if !p.mono {
		title = title.Foreground(lipgloss.Color("86"))
		focus = title.Reverse(false).Foreground(lipgloss.Color("17")).Background(lipgloss.Color("86"))
		border = border.BorderForeground(lipgloss.Color("86"))
	}
	width := min(60, w-2)
	inner := width - 4
	items := p.matches()
	limit := min(7, h-7, max(1, len(items)))
	query := p.query
	if query == "" {
		query = "Find a command"
	}
	query = ansi.TruncateLeft(query, max(0, lipgloss.Width(query)-inner+3), "")
	rows := []string{title.Render(fmt.Sprintf("COMMANDS  %d", len(items))), "› " + query + "▏", strings.Repeat("─", inner)}
	start := min(max(0, p.cursor-limit/2), max(0, len(items)-limit))
	for i := start; i < start+limit; i++ {
		if i >= len(items) {
			rows = append(rows, "No matches")
			continue
		}
		item := items[i]
		key := item.Shortcut
		if inner < 26 {
			key = ""
		}
		name := ansi.Truncate(item.Label, inner-4-lipgloss.Width(key), "…")
		row := name + strings.Repeat(" ", inner-3-lipgloss.Width(name)-lipgloss.Width(key)) + key + " "
		if i == p.cursor {
			row = focus.Render("› " + row)
		} else {
			row = "  " + row
		}
		rows = append(rows, row)
	}
	rows = append(rows, ansi.Truncate("Esc back   ↑↓ move   Enter select", inner, "…"))
	box := border.Width(width).Render(strings.Join(rows, "\n"))
	y := max(0, (h-6-min(7, len(p.items)))/3)
	y += min(h-y-lipgloss.Height(box), p.Offset())
	base = lipgloss.Place(w, h, lipgloss.Left, lipgloss.Top, base)
	return lipgloss.NewCompositor(lipgloss.NewLayer(base), lipgloss.NewLayer(box).X((w-width)/2).Y(y).Z(1)).Render()
}

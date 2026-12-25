package cli

import (
	"context"
	"fmt"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/sahilm/fuzzy"

	"gymctl/internal/scenario"
)

type coachPicker struct {
	entries               []scenario.CatalogEntry
	search                []string
	matches               []int
	query, selected       string
	cursor, width, height int
}

func pickCoachExercise(ctx context.Context, entries []scenario.CatalogEntry) (string, error) {
	if len(entries) == 0 {
		return "", fmt.Errorf("no exercises available for coaching")
	}
	m := newCoachPicker(entries)
	_, err := tea.NewProgram(m, tea.WithContext(ctx)).Run()
	return m.selected, err
}

func newCoachPicker(entries []scenario.CatalogEntry) *coachPicker {
	m := &coachPicker{entries: entries, width: 80, height: 24}
	for _, entry := range entries {
		ex := entry.Exercise
		m.search = append(m.search, ex.Metadata.Name+" "+ex.Metadata.DisplayTitle()+" "+strings.Join(ex.Spec.Tags, " "))
	}
	m.filter()
	return m
}

func (m *coachPicker) filter() {
	m.matches = nil
	m.cursor = 0
	if strings.TrimSpace(m.query) == "" {
		for i := range m.search {
			m.matches = append(m.matches, i)
		}
		return
	}
	for _, match := range fuzzy.Find(strings.TrimSpace(m.query), m.search) {
		m.matches = append(m.matches, match.Index)
	}
}

func (m *coachPicker) Init() tea.Cmd { return nil }

func (m *coachPicker) rows() int { return max(1, (m.height-7)/2) }

func (m *coachPicker) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	old := m.query
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.PasteMsg:
		m.query += strings.Map(func(r rune) rune {
			if unicode.IsPrint(r) {
				return r
			}
			return -1
		}, msg.Content)
	case tea.KeyPressMsg:
		switch msg.String() {
		case "esc", "ctrl+c", "ctrl+q":
			return m, tea.Quit
		case "enter":
			if len(m.matches) > 0 {
				m.selected = m.entries[m.matches[m.cursor]].Exercise.Metadata.Name
				return m, tea.Quit
			}
		case "up", "ctrl+p":
			m.cursor--
		case "down", "ctrl+n":
			m.cursor++
		case "pgup":
			m.cursor -= m.rows()
		case "pgdown":
			m.cursor += m.rows()
		case "home":
			m.cursor = 0
		case "end":
			m.cursor = len(m.matches) - 1
		case "ctrl+u":
			m.query = ""
		case "backspace":
			if r := []rune(m.query); len(r) > 0 {
				m.query = string(r[:len(r)-1])
			}
		case "space":
			m.query += " "
		default:
			m.query += msg.Text
		}
	}
	if m.query != old {
		m.filter()
	}
	m.cursor = max(0, min(m.cursor, len(m.matches)-1))
	return m, nil
}

func (m *coachPicker) View() tea.View {
	w := max(1, m.width-4)
	lines := []string{}
	add := func(s string) { lines = append(lines, "  "+ansi.Truncate(s, w, "…")) }
	add(coachCyanStyle.Render("◆ GYMCTL COACH") + "   Choose an exercise")
	add(coachDimStyle.Render("Search by name, title or tag  ·  This session only"))
	q := ansi.TruncateLeft(m.query, max(0, lipgloss.Width(m.query)-max(1, w-6)), "")
	add(coachAmberStyle.Render("› ") + q + "▏")
	add(coachDimStyle.Render(strings.Repeat("─", w)))
	start := max(0, min(m.cursor-m.rows()/2, len(m.matches)-m.rows()))
	if len(m.matches) == 0 {
		add("No matches. Press Ctrl+U to clear the search.")
	}
	for i := start; i < min(len(m.matches), start+m.rows()); i++ {
		ex := m.entries[m.matches[i]].Exercise
		prefix := "  "
		style := coachTextStyle
		if i == m.cursor {
			prefix = "❯ "
			style = coachAmberStyle
		}
		add(style.Render(prefix+ex.Metadata.Name) + "   " + coachDimStyle.Render(ex.Spec.Difficulty+" · "+ex.Spec.EstimatedTime))
		add(coachDimStyle.Render("  " + ex.Metadata.DisplayTitle()))
	}
	for len(lines) < m.height-2 {
		add("")
	}
	add(coachCyanStyle.Render(fmt.Sprintf("%d / %d", len(m.matches), len(m.entries))) + "   ↑↓ move   Enter select   Esc cancel   Ctrl+U clear")
	v := tea.NewView(strings.Join(lines[:min(len(lines), max(1, m.height))], "\n"))
	v.AltScreen = true
	return v
}

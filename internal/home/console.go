package home

import (
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"gymctl/internal/ui"
)

type previewPage struct{ key, title string }

func (m Model) pages() []previewPage {
	var pages []previewPage
	if len(m.snap.Plan) > 0 {
		pages = append(pages, previewPage{"p", "Practice plan"})
	}
	if len(m.snap.Skills) > 0 {
		pages = append(pages, previewPage{"s", "Skill mastery"})
	}
	if r := m.snap.Readiness; r != nil && len(r.Domains) > 0 {
		pages = append(pages, previewPage{"d", "Readiness by domain"})
	}
	return pages
}

func (m Model) wide(w, h int) bool {
	return w >= 92 && h >= 26 && len(m.pages()) > 0 && m.snap.Readiness != nil && m.snap.Activity != nil && len(m.actions) <= h-20
}

func (m Model) openPalette() (tea.Model, tea.Cmd) {
	m.preview = nil
	var items []ui.Command
	for _, p := range m.pages() {
		items = append(items, ui.Command{ID: p.key, Label: p.title, Shortcut: p.key})
	}
	for i, a := range m.actions {
		items = append(items, ui.Command{ID: a.ID, Label: a.Label, Shortcut: strconv.Itoa(i + 1)})
	}
	var cmd tea.Cmd
	m.palette, cmd = ui.OpenPalette(items, m.theme.NoColor)
	return m, cmd
}

func (m Model) previewRows(w, limit int) []string {
	t, s := m.theme, m.snap
	pages := m.pages()
	page := pages[m.page]
	var rows []string
	switch page.key {
	case "p":
		for i, item := range s.Plan {
			name := item.Title
			if name == "" {
				name = item.Exercise
			}
			rows = append(rows, pair(t.Key.Render(fmt.Sprintf("%02d  ", i+1))+name, t.Dim.Render(minutesArg(item.Minutes)), w))
		}
	case "d":
		for _, d := range s.Readiness.Domains {
			rows = append(rows, pair(d.Name, meter(t, 12, d.Pct, 100)+fmt.Sprintf(" %3d%%", d.Pct), w))
		}
	case "s":
		for _, skill := range s.Skills {
			rows = append(rows, pair(skill.Name, t.Label.Render(skill.Level), w))
		}
	}
	title := pair(t.Label.Render(strings.ToUpper(page.title)), t.Key.Render(page.key+" expand"), w)
	if len(rows) > limit-1 {
		rows = append(rows[:limit-2], t.Dim.Render(fmt.Sprintf("+ %d more", len(rows)-limit+2)))
	}
	return append([]string{title}, rows...)
}

// console keeps action selection independent of the read-only preview.
func (m Model) console(w, h int, header string) []string {
	t := m.theme
	lines := []string{header, ""}
	lines = append(lines, m.hero(w, 18)...)
	lines = append(lines, "")
	notes := 0
	if len(m.snap.Notes) > 0 {
		notes = 1
	}
	available := h - len(lines) - notes - 5
	n := max(5, len(m.actions)+1)
	stats := m.stats(w, min(14, available-n+4), true)
	lines = append(lines, stats...)
	lines = append(lines, "", t.Dim.Render(strings.Repeat("─", w)))
	left := (w - 3) / 2
	right := w - left - 3
	height := min(9, h-len(lines)-notes-3)
	menu := []string{t.Label.Render("ACTIONS")}
	for i, a := range m.actions {
		label := a.Label
		if a.ID == ActionPractice {
			label = "Start practice"
		}
		row := fmt.Sprintf("  %d   %s", i+1, label)
		if i == m.cursor {
			row = t.Select.Render(padRight(truncate("▸"+row[1:], left), left))
		}
		menu = append(menu, row)
	}
	shift := m.preview.Offset()
	preview := m.previewRows(right-shift, height)
	for i := 0; i < height; i++ {
		a, b := "", ""
		if i < len(menu) {
			a = menu[i]
		}
		if i < len(preview) {
			b = strings.Repeat(" ", shift) + preview[i]
		}
		lines = append(lines, padRight(truncate(a, left), left)+t.Dim.Render(" │ ")+b)
	}
	a := m.actions[m.cursor]
	if m.cursor == 0 {
		lines = append(lines, t.Dim.Render("Choose an action or press F2 to search."))
	} else {
		lines = append(lines, pair(t.Brand.Render("$ ")+a.Command, t.Dim.Render(truncate(a.Why, w/2)), w))
	}
	if notes > 0 {
		lines = append(lines, t.Warn.Render("! "+strings.Join(m.snap.Notes, " · ")))
	}
	return append(lines, "", t.Key.Render("↑↓")+" actions    "+t.Key.Render("←→")+" preview    "+t.Key.Render("Enter")+" run    "+t.Key.Render("F2")+" commands    "+t.Dim.Render("? help    q quit"))
}

func (m Model) overlay(body string) string {
	if m.palette == nil {
		return body
	}
	return m.palette.Overlay(body, max(m.width, lipgloss.Width(body)), max(m.height, lipgloss.Height(body)))
}

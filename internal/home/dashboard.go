package home

import (
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"gymctl/internal/pet"
)

func pair(left, right string, w int) string {
	if lipgloss.Width(right)+3 >= w {
		return truncate(left, w)
	}
	n := w - lipgloss.Width(right)
	return padRight(truncate(left, n-1), n) + right
}

func (m Model) size() (int, int) {
	w, h := m.width, m.height
	if w <= 0 {
		w = defaultWidth
	}
	if h <= 0 {
		h = 30
	}
	return min(maxWidth, max(1, w-2)), h
}

// Render reserves room for the selected action and keys before adding detail.
func (m Model) Render() string {
	w, h := m.size()
	var lines []string
	switch {
	case m.help:
		lines = strings.Split(m.helpView(w), "\n")
		lines = append(lines[:min(h-1, len(lines))], m.theme.Dim.Render("any key to close help"))
	case m.detail != "":
		lines = m.detailView(w, h)
	default:
		lines = m.dashboard(w, h)
	}
	body := clamp(strings.Join(lines[:min(h, len(lines))], "\n"), w)
	left := max(0, (m.width-w)/2)
	if m.width == 0 {
		left = 1
	}
	if left == 0 {
		return body
	}
	margin := strings.Repeat(" ", left)
	return margin + strings.ReplaceAll(body, "\n", "\n"+margin)
}

func (m Model) dashboard(w, h int) []string {
	t, s := m.theme, m.snap
	selected := m.actions[m.cursor]
	if h < 5 || w < 17 {
		return []string{t.Select.Render("› " + selected.Label), selected.Command, "↵ run · q quit"}
	}
	header := t.Brand.Render("JERRY’S GYM") + t.Dim.Render("  /  ") + t.Text.Bold(true).Render("Daily practice")
	if w < narrowWidth {
		header = t.Brand.Render("gymctl")
	}
	account := profileLine(s.Profile)
	if at, err := time.Parse(time.RFC3339, s.GeneratedAt); err == nil && w >= 74 {
		account = at.Format("Mon 02 Jan") + "   ·   " + account
	}
	lines := []string{pair(header, t.Dim.Render(account), w)}
	if m.wide(w, h) {
		return m.console(w, h, lines[0])
	}
	menu := m.actionRows(w)
	footer := m.footer(w)
	if len(menu) > h-3 {
		start := max(0, m.cursor-(h-4))
		menu = menu[start:min(len(menu), start+h-3)]
	}
	space := h - len(menu) - 2
	var notes []string
	if len(s.Notes) > 0 && space > 1 {
		notes = []string{t.Warn.Render("! " + strings.Join(s.Notes, " · "))}
		space--
	}
	if space > 0 {
		hero := m.hero(w, space)
		if len(hero) > space {
			hero = []string{t.Dim.Render("$ " + selected.Command)}
		}
		space -= len(hero)
		stats := m.stats(w, space, false)
		space -= len(stats)
		if space >= 5 {
			lines = append(lines, "")
			space--
		}
		lines = append(lines, hero...)
		if space > 1 && len(stats) > 0 {
			lines = append(lines, "")
			space--
		}
		lines = append(lines, stats...)
		if space > 0 {
			lines = append(lines, "")
			space--
		}
		if space > 0 {
			hint := selected.Why
			if m.cursor == 0 {
				hint = ""
				if s.Session != nil && s.Session.Verified && len(s.Plan) > 0 {
					hint = "Up next  " + s.Plan[0].Title + "  ·  " + minutesArg(s.Plan[0].Minutes)
				} else if len(s.Plan) > 1 {
					hint = "Then  " + s.Plan[1].Title + "  ·  " + minutesArg(s.Plan[1].Minutes)
				}
			}
			if w < narrowWidth {
				hint = ""
			}
			lines = append(lines, pair(t.Label.Render("ACTIONS"), t.Dim.Render(truncate(hint, w-10)), w))
			space--
		}
	}
	lines = append(lines, menu...)
	lines = append(lines, notes...)
	if space > 0 {
		lines = append(lines, "")
	}
	return append(lines, footer)
}

func (m Model) hero(w, space int) []string {
	t, s := m.theme, m.snap
	p := s.Primary
	badge := t.Accent.Render("NEXT")
	if m.cursor == 0 {
		badge = t.Select.Render(" NEXT ")
	}
	title, why := p.Label, p.Why
	meta := ""
	if s.Session != nil && s.CatalogReady {
		meta = fmt.Sprintf("Session %s  ·  %dm left", positionLabel(s.Session), s.Session.RemainingMinutes)
		if s.Session.Reason != "" && !s.Session.Verified {
			why = s.Session.Reason
		}
	} else if p.ID == ActionPractice && len(s.Plan) > 0 {
		item := s.Plan[0]
		title, why = item.Title, item.Reason
		if title == "" {
			title = item.Exercise
		}
		meta = fmt.Sprintf("%s  ·  %dm planned", countNoun(len(s.Plan), "exercise"), s.Budget.PlanMinutes)
	}
	cmd := t.Good.Render("$ ") + t.Dim.Render(p.Command)
	if w < narrowWidth {
		if m.cursor != 0 {
			cmd = t.Good.Render("$ ") + t.Dim.Render(m.actions[m.cursor].Command)
		}
		rows := []string{badge + "  " + meta}
		extra := min(2, max(0, space-10))
		for _, line := range []struct {
			text  string
			style lipgloss.Style
		}{{title, t.Text.Bold(true)}, {why, t.Dim}} {
			parts := strings.Split(wrap(line.text, w), "\n")
			if len(parts) > 1 && extra > 0 {
				rows = append(rows, line.style.Render(parts[0]), line.style.Render(truncate(strings.Join(parts[1:], " "), w)))
				extra--
			} else {
				rows = append(rows, line.style.Render(truncate(line.text, w)))
			}
		}
		return append(rows, cmd)
	}
	card := t.Card
	if m.cursor == 0 && !t.NoColor {
		card = card.BorderForeground(t.Brand.GetForeground())
	}
	heading := badge + "  " + t.Dim.Render(meta)
	title = t.Text.Bold(true).Render(title)
	why = t.Dim.Render(why)
	rows := []string{heading, title, why, cmd}
	// Leave the chart and actions intact on a 24-row terminal.
	if space >= 22 {
		rows = []string{heading, "", title, why, "", cmd}
	}
	inner := w - card.GetHorizontalFrameSize()
	const gap = 4
	var jerry string
	if w >= 68 {
		mood := pet.Happy
		switch {
		case !s.CatalogReady:
			mood = pet.Nervous
		case s.Session != nil && s.Session.Verified, s.Activity != nil && s.Activity.Streak >= 3:
			mood = pet.Celebrate
		}
		// Reserve room for the sparkle even when Jerry is resting.
		const spriteWidth = 12
		inner -= spriteWidth + gap
		jerry = t.Accent.Width(spriteWidth).Render(strings.Join(pet.Sprite(mood, 0), "\n"))
	}
	for i, line := range rows {
		rows[i] = truncate(line, inner)
	}
	content := strings.Join(rows, "\n")
	if jerry != "" {
		content = lipgloss.JoinHorizontal(lipgloss.Center, lipgloss.NewStyle().Width(inner+gap).Render(content), jerry)
	}
	return strings.Split(card.Width(w).Render(content), "\n")
}

func (m Model) actionRows(w int) []string {
	t := m.theme
	rows := make([]string, len(m.actions))
	for i, a := range m.actions {
		label := a.Label
		if a.ID == ActionPractice && len(m.snap.Plan) > 0 {
			label = "Start practice"
		}
		key := itoa(i + 1)
		name := "  " + key + "  " + label
		if i == m.cursor {
			name = "▸ " + key + "  " + label
		}
		cmd := ""
		if w >= narrowWidth {
			cmd = truncate(a.Command, w/2)
		}
		if i == m.cursor {
			rows[i] = t.Select.Render(pair(name, cmd+" ", w))
		} else {
			rows[i] = pair(t.Dim.Render("  "+key+"  ")+t.Text.Render(label), t.Dim.Render(cmd+" "), w)
		}
	}
	return rows
}

func (m Model) footer(w int) string {
	t := m.theme
	if w < 42 {
		if w >= 32 && len(m.snap.Plan) > 0 && m.snap.Readiness != nil && len(m.snap.Readiness.Domains) > 0 {
			return t.Dim.Render("↑↓  ↵ run  p plan  d domains  q")
		}
		return t.Dim.Render("↑↓  ↵ run  ?  q quit")
	}
	keys := []string{"↑↓ move", "enter run"}
	if w >= 86 {
		keys = append(keys, "F2 commands")
	}
	if w >= 58 && len(m.snap.Plan) > 0 {
		keys = append(keys, "p plan")
	}
	if w >= 64 && m.snap.Readiness != nil && len(m.snap.Readiness.Domains) > 0 {
		keys = append(keys, "d domains")
	}
	if w >= 74 && len(m.snap.Skills) > 0 {
		keys = append(keys, "s skills")
	}
	keys = append(keys, "? help", "q quit")
	for i, key := range keys {
		k, desc, _ := strings.Cut(key, " ")
		keys[i] = t.Key.Render(k) + " " + t.Dim.Render(desc)
	}
	return strings.Join(keys, "   ")
}

func (m Model) detailCount() int {
	if m.detail == "s" {
		return len(m.snap.Skills)
	}
	if m.detail == "p" {
		return len(m.snap.Plan)
	}
	if m.snap.Readiness != nil {
		return len(m.snap.Readiness.Domains)
	}
	return 0
}

func (m Model) detailLines(w int) []string {
	t := m.theme
	var lines []string
	if m.detail == "s" {
		lines = append(lines, strings.Split(styledIndent(t.Dim, "Mastery takes two different exercises solved independently and on pace. Use gymctl placement to sample your skills.", w, 0), "\n")...)
		for _, skill := range m.snap.Skills {
			style := t.Dim
			switch skill.Level {
			case "mastered":
				style = t.Good
			case "review":
				style = t.Warn
			case "demonstrated", "learning":
				style = t.Accent
			}
			lines = append(lines, "", pair(t.Text.Bold(true).Render(skill.Name), style.Render(skill.Level), w))
			evidence := fmt.Sprintf("%d/%d tried · %d current", skill.Attempted, skill.Total, skill.Current)
			if skill.Due > 0 {
				evidence += fmt.Sprintf(" · %d due", skill.Due)
			}
			lines = append(lines, t.Dim.Render(evidence))
			if skill.Next != "" {
				lines = append(lines, pair(t.Brand.Render("→ ")+skill.Next, t.Dim.Render(minutesArg(skill.NextMinutes)), w))
			}
		}
		return lines
	}
	if m.detail == "p" {
		for i, item := range m.snap.Plan {
			name := item.Title
			if name == "" {
				name = item.Exercise
			}
			lines = append(lines, "")
			title := strings.Split(wrap(name, max(1, w-11)), "\n")
			for j, part := range title {
				line := "    " + t.Text.Bold(true).Render(part)
				if j == 0 {
					num := t.Accent.Render(fmt.Sprintf("%02d  ", i+1))
					line = pair(num+t.Text.Bold(true).Render(part), t.Brand.Render(minutesArg(item.Minutes)), w)
				}
				lines = append(lines, line)
			}
			if name != item.Exercise {
				lines = append(lines, strings.Split("    "+styledIndent(t.Dim, item.Exercise, w-4, 4), "\n")...)
			}
			lines = append(lines, strings.Split("    "+styledIndent(t.Text, item.Reason, w-4, 4), "\n")...)
		}
		if sess := m.snap.Session; sess != nil {
			lines = append(lines, "", t.Dim.Render("Pinned: "+sess.ProgressFile))
		}
		return append(lines, "", t.Brand.Render("$ ")+m.snap.Primary.Command)
	}
	r := m.snap.Readiness
	for _, d := range r.Domains {
		lines = append(lines, "")
		title := t.Text.Bold(true).Render(d.Name)
		delta := m.delta(d.Pct, d.WeekAgoPct)
		if lipgloss.Width(title)+lipgloss.Width(delta)+1 > w {
			lines = append(lines, strings.Split(styledIndent(t.Text.Bold(true), d.Name, w, 0), "\n")...)
			if delta != "" {
				lines = append(lines, delta)
			}
		} else {
			lines = append(lines, pair(title, delta, w))
		}
		lines = append(lines, meter(t, w-6, d.Pct, 100)+fmt.Sprintf(" %3d%%", d.Pct))
	}
	if len(r.Changes) > 0 {
		lines = append(lines, "", t.Label.Render("Exercise changes  ·  7 days"))
		for _, change := range r.Changes {
			style := t.Good
			if change.To == "rusty" {
				style = t.Warn
			}
			lines = append(lines, pair(change.Title, style.Render(change.From+" → "+change.To), w))
		}
	}
	if r.WeekAgoPct != nil {
		lines = append(lines, "", t.Dim.Render("7d changes are estimates from recorded attempts."))
	}
	return lines
}

func (m Model) detailView(w, h int) []string {
	t := m.theme
	title := "Practice plan"
	switch m.detail {
	case "d":
		title = "Readiness by domain"
	case "s":
		title = "Skill mastery"
	}
	rows := m.detailLines(w)
	height := max(0, h-2)
	start := min(m.offset, max(0, len(rows)-height))
	lines := []string{pair(t.Brand.Render(title), t.Dim.Render(profileLine(m.snap.Profile)), w)}
	lines = append(lines, rows[start:min(len(rows), start+height)]...)
	keys := "esc back   q quit"
	if len(rows) > height {
		keys = "↑↓ scroll   " + keys
	}
	return append(lines, t.Dim.Render(keys))
}

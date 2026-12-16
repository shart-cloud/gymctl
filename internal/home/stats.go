package home

import (
	"fmt"
	"strings"
	"time"
)

func meter(t Theme, w, pct, total int) string {
	w = max(1, w)
	filled := min(w, max(0, (pct*w+total/2)/max(1, total)))
	return t.Good.Render(strings.Repeat("█", filled)) + t.Dim.Render(strings.Repeat("░", w-filled))
}

func (m Model) delta(pct int, prev *int) string {
	if prev == nil {
		return ""
	}
	color := m.theme.Good
	if pct < *prev {
		color = m.theme.Warn
	}
	if pct == *prev {
		return m.theme.Dim.Render("steady / 7d")
	}
	return color.Render(fmt.Sprintf("≈ %+d pts / 7d", pct-*prev))
}

func (m Model) stats(w, space int, preview bool) []string {
	r, a, t := m.snap.Readiness, m.snap.Activity, m.theme
	if space < 1 || r == nil {
		return nil
	}
	if space < 6 || w < 68 || a == nil {
		rows := []string{t.Label.Render("Readiness ") + fmt.Sprintf("%d%% / %d%%", r.OverallPct, r.PassingPct)}
		if w > 39 {
			rows[0] += "  " + meter(t, min(26, w-25), r.OverallPct, 100)
		}
		if r.Weakest != "" {
			rows = append(rows, fmt.Sprintf("weakest %s · %d%%", r.Weakest, r.WeakestPct))
		}
		if a != nil {
			rows = append(rows, t.Brand.Render(todayText(a, m.snap.Budget.Minutes)), fmt.Sprintf("%s in 7d · %dd streak", passCount(a.Passes), a.Streak))
			if w >= 32 {
				rows = append(rows, m.weekChart(32, 1)...)
			}
		}
		return rows[:min(space, len(rows))]
	}
	right := min(42, (w-3)/2)
	left := w - right - 3
	height := min(10, max(6, space-4))
	l := []string{
		pair(t.Label.Render("Readiness  ")+t.Text.Bold(true).Render(itoa(r.OverallPct)+"%"), m.delta(r.OverallPct, r.WeekAgoPct), left),
		meter(t, left-13, r.OverallPct, 100) + t.Dim.Render(fmt.Sprintf("  goal %3d%%", r.PassingPct)),
		fmt.Sprintf("%d ready · %d rusty · %d learning", r.Ready, r.Rusty, r.Learning),
	}
	if height > 6 {
		l = append(l, "")
	}
	if (a.Passes == 0 || preview) && len(m.snap.Plan) > 0 && len(m.snap.Plan[0].Outcomes) > 0 {
		l = append(l, t.Label.Render("What you’ll practice"))
		for _, outcome := range m.snap.Plan[0].Outcomes {
			l = append(l, strings.Split("• "+styledIndent(t.Text, outcome, left-2, 2), "\n")...)
		}
	} else if len(r.Domains) > 1 {
		l = append(l, t.Label.Render("Domains"))
		for _, d := range r.Domains[:min(len(r.Domains), height-len(l))] {
			style := t.Accent
			if d.Pct >= r.PassingPct {
				style = t.Good
			}
			value := style.Render(fmt.Sprintf("%3d%%", d.Pct))
			if left >= 41 && d.WeekAgoPct != nil {
				change := d.Pct - *d.WeekAgoPct
				dir := "·"
				if change > 0 {
					dir = t.Good.Render("↑")
				} else if change < 0 {
					dir = t.Warn.Render("↓")
				}
				value = dir + " " + value
			}
			l = append(l, pair(d.Name, value, left))
		}
	} else {
		l = append(l, t.Dim.Render(fmt.Sprintf("%d unseen · %d exercises", r.Unseen, r.Total)))
		if !preview && len(m.snap.Plan) > 0 {
			l = append(l, "", t.Label.Render("Practice plan"))
			for _, item := range m.snap.Plan {
				l = append(l, pair(item.Title, minutesArg(item.Minutes), left))
				if len(l) >= height {
					break
				}
			}
		}
		if r.Weakest != "" {
			l = append(l, "weakest "+r.Weakest)
		}
	}
	goal := m.snap.Budget.Minutes
	streak := fmt.Sprintf("%d-day streak", a.Streak)
	if a.Streak == 0 {
		streak = "Start a streak"
	}
	activity := []string{pair(t.Label.Render("Last 7 days"), t.Accent.Render(streak), right)}
	if a.Passes == 0 {
		activity = append(activity, "", "A pass today starts a streak.")
		if height >= 9 && m.snap.Primary.ID == ActionPractice && len(m.snap.Plan) > 0 {
			activity = append(activity, "", t.Label.Render("In the workspace"),
				pair("Check your solution", t.Brand.Render("gymctl check"), right),
				pair("Get a hint", t.Brand.Render("gymctl hint"), right))
		}
		for len(activity) < height-2 {
			activity = append(activity, "")
		}
	} else {
		activity = append(activity, m.weekChart(right, height-4)...)
	}
	activity = append(activity, fmt.Sprintf("%s · %d independent", passCount(a.Passes), a.Independent))
	today := todayText(a, goal)
	if goal > 0 && a.Days[6].Seconds > 0 {
		today = pair(t.Brand.Render(today), meter(t, right-22, int(a.Days[6].Seconds), goal*60), right)
	}
	activity = append(activity, today)
	var rows []string
	for i, line := range activity {
		cell := ""
		if i < len(l) {
			cell = truncate(l[i], left)
		}
		rows = append(rows, padRight(cell, left)+t.Dim.Render(" │ ")+truncate(line, right))
	}
	return rows
}

func todayText(a *Activity, goal int) string {
	d := a.Days[6]
	if d.Passes > 0 && d.Seconds == 0 {
		return fmt.Sprintf("Today  %d passed · untimed", d.Passes)
	}
	mins := fmt.Sprintf("%dm", d.Seconds/60)
	if d.Seconds > 0 && d.Seconds < 60 {
		mins = "<1m"
	}
	if goal <= 0 {
		return "Today  " + mins
	}
	s := fmt.Sprintf("Today  %s / %dm", mins, goal)
	if d.Seconds >= int64(goal)*60 {
		s += "  ✓"
	}
	return s
}

func (m Model) weekChart(w, height int) []string {
	a, t := m.snap.Activity, m.theme
	peak := 1
	for _, d := range a.Days {
		peak = max(peak, d.Passes)
	}
	rows := make([]string, height+1)
	for i, d := range a.Days {
		style := t.Label
		if i == 6 {
			style = t.Accent
		}
		width := (w*(i+1))/7 - w*i/7
		level := float64(d.Passes*height) / float64(peak)
		showCounts := height >= 4
		if showCounts {
			level = float64(d.Passes*(height-1)) / float64(peak)
		}
		for j := 0; j < height; j++ {
			value := level - float64(height-1-j)
			cell := ""
			switch {
			case showCounts && value <= 0 && value > -1 && d.Passes > 0:
				cell = t.Dim.Render(fmt.Sprintf("%2d", d.Passes))
			case value >= 1:
				cell = style.Render("███")
			case value > 0:
				cell = style.Render(strings.Repeat(string([]rune("▁▂▃▄▅▆▇█")[int(value*8)]), 3))
			case j == height-1:
				cell = t.Dim.Render("───")
			}
			rows[j] += padRight(cell, width)
		}
		date, _ := time.Parse(time.DateOnly, d.Date)
		label := date.Format("Mon")
		if i == 6 {
			label = t.Accent.Render(label)
		} else {
			label = t.Dim.Render(label)
		}
		rows[height] += padRight(label, width)
	}
	return rows
}

func passCount(n int) string {
	if n == 1 {
		return "1 pass"
	}
	return itoa(n) + " passes"
}

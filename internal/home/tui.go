package home

import (
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	defaultWidth = 80
	maxWidth     = 84
	narrowWidth  = 56
)

// Theme holds dashboard styles. With NoColor only weight and reverse video
// are used, honoring https://no-color.org.
type Theme struct {
	NoColor bool
	Brand   lipgloss.Style
	Accent  lipgloss.Style
	Dim     lipgloss.Style
	Text    lipgloss.Style
	Good    lipgloss.Style
	Warn    lipgloss.Style
	Label   lipgloss.Style
	Card    lipgloss.Style
	Select  lipgloss.Style
	Key     lipgloss.Style
}

// NewTheme returns the color theme, or a monochrome one when noColor is set.
func NewTheme(noColor bool) Theme {
	plain := lipgloss.NewStyle()
	if noColor {
		return Theme{
			NoColor: true,
			Brand:   plain.Bold(true),
			Accent:  plain.Bold(true),
			Dim:     plain,
			Text:    plain,
			Good:    plain.Bold(true),
			Warn:    plain.Bold(true),
			Label:   plain.Bold(true),
			Card:    plain.Border(lipgloss.NormalBorder()).Padding(0, 1),
			Select:  plain.Reverse(true),
			Key:     plain.Bold(true),
		}
	}
	amber, cyan := lipgloss.Color("220"), lipgloss.Color("86")
	return Theme{
		Brand:  plain.Bold(true).Foreground(cyan),
		Accent: plain.Bold(true).Foreground(amber),
		Dim:    plain.Foreground(lipgloss.Color("244")),
		Text:   plain.Foreground(lipgloss.Color("252")),
		Good:   plain.Bold(true).Foreground(lipgloss.Color("82")),
		Warn:   plain.Bold(true).Foreground(lipgloss.Color("214")),
		Label:  plain.Foreground(lipgloss.Color("244")),
		Card:   plain.Border(lipgloss.RoundedBorder()).BorderForeground(amber).Padding(0, 1),
		Select: plain.Bold(true).Foreground(lipgloss.Color("235")).Background(amber),
		Key:    plain.Bold(true).Foreground(amber),
	}
}

// Model is the interactive home dashboard. It only reads its snapshot; the
// caller runs the chosen action after the program exits.
type Model struct {
	snap    *Snapshot
	actions []Action
	theme   Theme
	cursor  int
	width   int
	height  int
	help    bool
	chosen  *Action
}

// NewModel builds the dashboard for a snapshot.
func NewModel(s *Snapshot, theme Theme) Model {
	return Model{snap: s, actions: s.All(), theme: theme}
}

// Chosen returns the action the learner picked, if any.
func (m Model) Chosen() (Action, bool) {
	if m.chosen == nil {
		return Action{}, false
	}
	return *m.chosen, true
}

// Cursor is the highlighted action index.
func (m Model) Cursor() int { return m.cursor }

func (m Model) Init() tea.Cmd { return nil }

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.KeyPressMsg:
		return m.handleKey(msg.String())
	}
	return m, nil
}

func (m Model) handleKey(key string) (tea.Model, tea.Cmd) {
	if m.help {
		switch key {
		case "ctrl+c", "q":
			return m, tea.Quit
		}
		m.help = false
		return m, nil
	}
	last := len(m.actions) - 1
	switch key {
	case "ctrl+c", "q", "esc":
		return m, tea.Quit
	case "?":
		m.help = true
	case "up", "k", "shift+tab":
		m.cursor = (m.cursor + last) % (last + 1)
	case "down", "j", "tab":
		m.cursor = (m.cursor + 1) % (last + 1)
	case "home", "g":
		m.cursor = 0
	case "end", "G":
		m.cursor = last
	case "enter", "space":
		return m.choose(m.cursor)
	default:
		if n, err := strconv.Atoi(key); err == nil && n >= 1 && n <= len(m.actions) {
			return m.choose(n - 1)
		}
	}
	return m, nil
}

func (m Model) choose(i int) (tea.Model, tea.Cmd) {
	m.cursor = i
	a := m.actions[i]
	m.chosen = &a
	return m, tea.Quit
}

func (m Model) View() tea.View {
	v := tea.NewView(m.Render())
	v.AltScreen = true
	v.WindowTitle = "gymctl home"
	return v
}

func (m Model) contentWidth() int {
	w := m.width
	if w <= 0 {
		w = defaultWidth
	}
	return max(min(w-2, maxWidth), 20)
}

// Render draws the dashboard at the current size.
func (m Model) Render() string {
	w := m.contentWidth()
	narrow := w < narrowWidth
	var sections []string

	sections = append(sections, m.header(w))
	sections = append(sections, m.primaryCard(w, narrow))
	if details := m.details(w, narrow); details != "" {
		sections = append(sections, details)
	}
	if m.help {
		sections = append(sections, m.helpView(w))
	} else {
		sections = append(sections, m.actionList(w, narrow))
	}
	if notes := m.notes(w); notes != "" {
		sections = append(sections, notes)
	}
	sections = append(sections, m.footer(narrow))

	body := clamp(strings.Join(sections, "\n\n"), w)
	return lipgloss.NewStyle().Padding(0, 1).Render(body)
}

func (m Model) header(w int) string {
	t := m.theme
	left := t.Brand.Render("gymctl") + t.Dim.Render(" ▸ ") + t.Accent.Render("home")
	right := t.Dim.Render(profileLine(m.snap.Profile))
	gap := w - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 2 {
		return left + "\n" + t.Dim.Render(truncate(profileLine(m.snap.Profile), w))
	}
	return left + strings.Repeat(" ", gap) + right
}

func (m Model) primaryCard(w int, narrow bool) string {
	t := m.theme
	p := m.snap.Primary
	inner := w - 4
	if narrow {
		inner = w
	}
	title := t.Accent.Render("NEXT") + "  " + t.Text.Bold(true).Render(p.Label)
	if m.cursor == 0 {
		title = t.Select.Render(" NEXT ") + " " + t.Text.Bold(true).Render(p.Label)
	}
	lines := []string{wrap(title, inner)}
	if p.Why != "" {
		lines = append(lines, t.Text.Render(wrap(p.Why, inner)))
	}
	if p.Runnable() {
		lines = append(lines, t.Good.Render("$ ")+t.Text.Render(truncate(p.Command, inner-2)))
	}
	content := strings.Join(lines, "\n")
	if narrow {
		return content
	}
	return t.Card.Width(w).Render(content)
}

func (m Model) details(w int, narrow bool) string {
	t := m.theme
	var rows []string
	for _, d := range detailLines(m.snap) {
		text := d.text
		if d.label == "Readiness" && m.snap.Readiness != nil {
			text = readinessBar(t, m.snap.Readiness) + " " + text
		}
		if narrow {
			rows = append(rows, t.Label.Render(d.label), t.Text.Render(wrap(text, w)))
			continue
		}
		label := t.Label.Render(padRight(d.label, 10))
		rows = append(rows, label+" "+styledIndent(t.Text, text, w-11, 11))
	}
	return strings.Join(rows, "\n")
}

func readinessBar(t Theme, r *Readiness) string {
	const cells = 10
	filled := min(max(r.OverallPct*cells/100, 0), cells)
	bar := strings.Repeat("▰", filled) + strings.Repeat("▱", cells-filled)
	if r.OverallPct >= r.PassingPct && r.PassingPct > 0 {
		return t.Good.Render(bar)
	}
	return t.Warn.Render(bar)
}

func (m Model) actionList(w int, narrow bool) string {
	t := m.theme
	rows := []string{t.Label.Render("ACTIONS")}
	for i, a := range m.actions {
		num := strconv.Itoa(i + 1)
		label := truncate(a.Label, w-6)
		var line string
		if i == m.cursor {
			line = t.Select.Render("▸" + num + " " + label)
		} else {
			line = t.Key.Render(" "+num) + " " + t.Text.Render(label)
		}
		if !narrow && a.Runnable() {
			cmd := truncate(a.Command, max(w-lipgloss.Width(line)-3, 0))
			if gap := w - lipgloss.Width(line) - lipgloss.Width(cmd); gap > 1 && cmd != "" {
				line += strings.Repeat(" ", gap) + t.Dim.Render(cmd)
			}
		}
		rows = append(rows, line)
	}
	if narrow {
		if sel := m.actions[m.cursor]; sel.Runnable() {
			rows = append(rows, t.Dim.Render(wrap("$ "+sel.Command, w)))
		}
	}
	return strings.Join(rows, "\n")
}

func (m Model) notes(w int) string {
	if len(m.snap.Notes) == 0 {
		return ""
	}
	t := m.theme
	var rows []string
	for _, n := range m.snap.Notes {
		rows = append(rows, t.Warn.Render("! ")+styledIndent(t.Dim, n, w-2, 2))
	}
	return strings.Join(rows, "\n")
}

func (m Model) helpView(w int) string {
	t := m.theme
	keys := [][2]string{
		{"↑ ↓  k j", "move between actions"},
		{"enter", "leave home and run the highlighted command"},
		{"1-" + strconv.Itoa(len(m.actions)), "run an action by number"},
		{"g G", "first / last action"},
		{"q esc", "leave without running anything"},
	}
	rows := []string{t.Label.Render("KEYS")}
	for _, k := range keys {
		rows = append(rows, t.Key.Render(padRight(k[0], 10))+" "+styledIndent(t.Text, k[1], w-11, 11))
	}
	rows = append(rows, "", t.Dim.Render(wrap("Home only reads your state. Every action runs an existing gymctl command.", w)))
	return strings.Join(rows, "\n")
}

func (m Model) footer(narrow bool) string {
	t := m.theme
	if m.help {
		return t.Dim.Render("any key to close help")
	}
	parts := []string{"↑↓ move", "enter run", "? help", "q quit"}
	if narrow {
		parts = []string{"↑↓", "enter", "?", "q"}
	}
	return t.Dim.Render(strings.Join(parts, " · "))
}

func padRight(s string, n int) string {
	if gap := n - lipgloss.Width(s); gap > 0 {
		return s + strings.Repeat(" ", gap)
	}
	return s
}

func truncate(s string, n int) string {
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if lipgloss.Width(s) <= n {
		return s
	}
	if n == 1 {
		return "…"
	}
	for len(r) > 0 && lipgloss.Width(string(r))+1 > n {
		r = r[:len(r)-1]
	}
	return string(r) + "…"
}

func wrap(s string, n int) string {
	return lipgloss.Wrap(s, max(n, 10), " ")
}

// styledIndent wraps s to n cells and styles each line on its own, so
// continuation lines can be indented without padding the first line.
func styledIndent(st lipgloss.Style, s string, n, indent int) string {
	lines := strings.Split(wrap(s, n), "\n")
	for i, line := range lines {
		lines[i] = st.Render(line)
	}
	return strings.Join(lines, "\n"+strings.Repeat(" ", indent))
}

// clamp guarantees no line exceeds w cells, whatever the content.
func clamp(s string, w int) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		if lipgloss.Width(line) > w {
			lines[i] = ansi.Truncate(line, w, "…")
		}
	}
	return strings.Join(lines, "\n")
}

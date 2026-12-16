package home

import (
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"gymctl/internal/ui"
)

const (
	defaultWidth = 80
	maxWidth     = 112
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
			Card:    plain.Border(lipgloss.NormalBorder()).Padding(0, 2),
			Select:  plain.Reverse(true),
			Key:     plain.Bold(true),
		}
	}
	return palette(true)
}

func palette(dark bool) Theme {
	plain := lipgloss.NewStyle()
	mint, gold, lilac, dim, rule := "#5CE1C6", "#FFBB71", "#BCA7FF", "#99A6BC", "#48536B"
	if !dark {
		mint, gold, lilac, dim, rule = "#006D5B", "#974400", "#6842AF", "#4A576E", "#95A1B4"
	}
	cyan, amber := lipgloss.Color(mint), lipgloss.Color(gold)
	return Theme{
		Brand:  plain.Bold(true).Foreground(cyan),
		Accent: plain.Bold(true).Foreground(amber),
		Dim:    plain.Foreground(lipgloss.Color(dim)),
		Text:   plain,
		Good:   plain.Bold(true).Foreground(lipgloss.Color(mint)),
		Warn:   plain.Bold(true).Foreground(lipgloss.Color(gold)),
		Label:  plain.Bold(true).Foreground(lipgloss.Color(lilac)),
		Card:   plain.Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color(rule)).Padding(0, 2),
		Select: plain.Bold(true).Foreground(lipgloss.Color("#101923")).Background(lipgloss.Color("#5CE1C6")),
		Key:    plain.Bold(true).Foreground(amber),
	}
}

// Model is the interactive home dashboard. It only reads its snapshot; the
// caller runs the chosen action after the program exits.
type Model struct {
	preview *ui.Entrance
	palette *ui.Palette
	page    int
	snap    *Snapshot
	actions []Action
	theme   Theme
	cursor  int
	width   int
	height  int
	help    bool
	detail  string
	offset  int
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

func (m Model) Init() tea.Cmd {
	if m.theme.NoColor {
		return nil
	}
	return tea.RequestBackgroundColor
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		if !m.theme.NoColor {
			m.theme = palette(msg.IsDark())
		}
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.clampOffset()
	case ui.EntranceFrame:
		if m.palette != nil {
			return m, m.palette.Advance(msg)
		}
		return m, m.preview.Advance(msg)
	case tea.KeyPressMsg:
		if m.palette != nil {
			id, closed := m.palette.Key(msg)
			if closed {
				m.palette = nil
			}
			if id == "" {
				return m, nil
			}
			for i, a := range m.actions {
				if a.ID == id {
					return m.choose(i)
				}
			}
			return m.handleKey(id)
		}
		return m.handleKey(msg.String())
	}
	return m, nil
}

func (m *Model) clampOffset() {
	if m.detail != "" {
		w, h := m.size()
		m.offset = min(m.offset, max(0, len(m.detailLines(w))-max(0, h-2)))
	}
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
	if m.detail != "" {
		switch key {
		case "q", "ctrl+c":
			return m, tea.Quit
		case "j", "down":
			m.offset++
		case "k", "up":
			m.offset = max(0, m.offset-1)
		default:
			m.detail = ""
		}
		m.clampOffset()
		return m, nil
	}
	last := len(m.actions) - 1
	switch key {
	case "ctrl+c", "q", "esc":
		return m, tea.Quit
	case "f2", "/":
		return m.openPalette()
	case "left", "right":
		if m.wide(m.size()) {
			n := len(m.pages())
			step := 1
			if key == "left" {
				step = -1
			}
			m.page = (m.page + n + step) % n
			var cmd tea.Cmd
			m.preview, cmd = ui.StartEntrance(m.theme.NoColor)
			return m, cmd
		}
	case "?":
		m.help = true
	case "p", "d", "s":
		m.detail, m.offset = key, 0
		if m.detailCount() == 0 {
			m.detail = ""
		}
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
	v := tea.NewView(m.overlay(m.Render()))
	v.AltScreen = true
	v.WindowTitle = "gymctl home"
	return v
}

func (m Model) helpView(w int) string {
	t := m.theme
	keys := [][2]string{
		{"F2 /", "search commands"},
		{"← →", "cycle previews on wide screens"},
		{"↑ ↓  k j", "move between actions"},
		{"enter", "leave home and run the highlighted command"},
		{"1-" + strconv.Itoa(len(m.actions)), "run an action by number"},
		{"g G", "first / last action"},
		{"p / d", "practice plan / readiness by domain"},
		{"s", "skill mastery and next exercises"},
		{"esc", "close details without running anything"},
		{"q esc", "leave without running anything"},
	}
	rows := []string{t.Label.Render("KEYS")}
	for _, k := range keys {
		rows = append(rows, t.Key.Render(padRight(k[0], 10))+" "+styledIndent(t.Text, k[1], w-11, 11))
	}
	rows = append(rows, "", t.Dim.Render(wrap("Home only reads your state. Every action runs an existing gymctl command.", w)))
	return strings.Join(rows, "\n")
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
	return ansi.Truncate(s, n, "…")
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

package cockpit

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	internalexam "gymctl/internal/exam"
	"gymctl/internal/mcpserver"
	"gymctl/internal/scenario"
	"gymctl/internal/termemu"
)

type Tab int

const (
	TabBrief Tab = iota
	TabAnswers
	TabChecks
	TabCoach
)

type InputMode int

const (
	ModeTerminal InputMode = iota // Typing directly into embedded libghostty-vt PTY
	ModeNormal                    // Vim control & scrollback mode (Ctrl+\ or Ctrl+Space)
	ModeCommand                   // Vim `:` command bar (:brief, :answers, :check, :coach, :zen, :q)
	ModePanel                     // Typing inside Answers form or Coach input (Esc -> Normal)
)

type Config struct {
	Exercise     *scenario.Exercise
	Context      *mcpserver.ExerciseContext
	WorkDir      string
	ExamSession  *internalexam.Session
	Terminal     termemu.Terminal // nil when built without -tags ghostty
	InitialKV    map[string]string
	StrictLocked bool
	SaveAnswers  func(values map[string]string) error
	RunCheck     func(ctx context.Context) (*mcpserver.CheckSummary, error)
	AskCoach     func(ctx context.Context, question string, snap *termemu.Snapshot, escalate bool) (string, int, error)
}

type tickMsg struct{}
type checkResultMsg struct {
	summary *mcpserver.CheckSummary
	err     error
}
type coachReplyMsg struct {
	reply string
	tier  int
	err   error
}

type Model struct {
	cfg          Config
	width        int
	height       int
	mode         InputMode
	drawerOpen   bool
	activeTab    Tab
	startTime    time.Time
	statusNotice string
	cmdInput     string

	// Brief scrolling
	briefScroll int

	// Inline answer form state
	answerFields []scenario.AnswerField
	answerValues map[string]string
	answerCursor int

	// Checks state
	checkSummary *mcpserver.CheckSummary
	checkRunning bool
	checkErr     error

	// Coach pane state
	coachTier    int
	coachInput   string
	coachHistory []string
	coachRunning bool
}

func NewModel(cfg Config) Model {
	var fields []scenario.AnswerField
	if cfg.Exercise != nil && cfg.Exercise.Spec.Answers != nil {
		for _, f := range cfg.Exercise.Spec.Answers.Fields {
			if f.Type != "file_sha256" {
				fields = append(fields, f)
			}
		}
	}
	vals := map[string]string{}
	for k, v := range cfg.InitialKV {
		vals[k] = v
	}
	tier := 1
	if cfg.Context != nil && cfg.Context.CoachTier > 0 {
		tier = cfg.Context.CoachTier
	}

	initialMode := ModeNormal
	if cfg.Terminal != nil {
		initialMode = ModeTerminal
	}

	return Model{
		cfg:          cfg,
		mode:         initialMode,
		drawerOpen:   true,
		activeTab:    TabBrief,
		startTime:    time.Now(),
		answerFields: fields,
		answerValues: vals,
		coachTier:    tier,
	}
}

func tickCmd() tea.Cmd {
	return tea.Tick(40*time.Millisecond, func(time.Time) tea.Msg { return tickMsg{} })
}

func (m Model) Init() tea.Cmd {
	return tickCmd()
}

func (m *Model) syncTermSize() {
	if m.cfg.Terminal == nil {
		return
	}
	cols, rows := m.termDimensions()
	_ = m.cfg.Terminal.Resize(cols, rows)
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.syncTermSize()
		return m, nil

	case tickMsg:
		return m, tickCmd()

	case tea.MouseWheelMsg:
		mouse := msg.Mouse()
		leftEdge := 0
		if m.drawerOpen {
			leftEdge = m.leftPaneWidth() + 2
		}
		overLeft := m.drawerOpen && mouse.X < leftEdge
		switch mouse.Button {
		case tea.MouseWheelUp:
			if overLeft && m.activeTab == TabBrief {
				if m.briefScroll > 0 {
					m.briefScroll = max(0, m.briefScroll-3)
				}
			} else if m.cfg.Terminal != nil {
				_ = m.cfg.Terminal.ScrollDelta(-3)
			}
		case tea.MouseWheelDown:
			if overLeft && m.activeTab == TabBrief {
				m.briefScroll += 3
			} else if m.cfg.Terminal != nil {
				_ = m.cfg.Terminal.ScrollDelta(3)
			}
		}
		return m, nil

	case checkResultMsg:
		m.checkRunning = false
		m.checkErr = msg.err
		if msg.summary != nil {
			m.checkSummary = msg.summary
			if msg.summary.AllPassed {
				m.statusNotice = fmt.Sprintf("All %d/%d checks passed!", msg.summary.PassedCount, msg.summary.TotalCount)
			} else {
				m.statusNotice = fmt.Sprintf("Checks: %d/%d passing", msg.summary.PassedCount, msg.summary.TotalCount)
			}
		}
		return m, nil

	case coachReplyMsg:
		m.coachRunning = false
		if msg.err != nil {
			m.coachHistory = append(m.coachHistory, "error: "+msg.err.Error())
		} else {
			if msg.tier > 0 {
				m.coachTier = msg.tier
			}
			m.coachHistory = append(m.coachHistory, fmt.Sprintf("coach (L%d): %s", m.coachTier, strings.TrimSpace(msg.reply)))
		}
		return m, nil

	case tea.KeyPressMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	// Always-available global shortcuts.
	switch key {
	case "ctrl+q":
		return m, tea.Quit
	case "ctrl+\\", "ctrl+space", "ctrl+@":
		if m.mode == ModeNormal {
			if m.cfg.Terminal != nil {
				m.mode = ModeTerminal
			}
		} else {
			m.mode = ModeNormal
			m.cmdInput = ""
		}
		return m, nil
	case "ctrl+b":
		return m.openTab(TabBrief, ModeNormal)
	case "ctrl+a":
		return m.openTab(TabAnswers, ModePanel)
	case "ctrl+k":
		m.drawerOpen = true
		m.activeTab = TabChecks
		m.syncTermSize()
		return m, m.triggerCheck()
	case "ctrl+t":
		return m.openTab(TabCoach, ModePanel)
	}

	switch m.mode {
	case ModeTerminal:
		return m.handleTerminalKey(msg)
	case ModeNormal:
		return m.handleNormalKey(msg)
	case ModeCommand:
		return m.handleCommandKey(msg)
	case ModePanel:
		return m.handlePanelKey(msg)
	}
	return m, nil
}

func (m Model) openTab(tab Tab, targetMode InputMode) (tea.Model, tea.Cmd) {
	m.drawerOpen = true
	m.activeTab = tab
	m.mode = targetMode
	m.syncTermSize()
	return m, nil
}

func (m Model) handleTerminalKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.cfg.Terminal == nil {
		m.mode = ModeNormal
		return m, nil
	}
	key := msg.String()
	_, rows := m.termDimensions()
	half := max(3, int(rows)/2)

	// Allow Shift+PgUp / Shift+PgDn scrolling right inside Terminal mode.
	switch key {
	case "shift+pgup":
		_ = m.cfg.Terminal.ScrollDelta(-half)
		return m, nil
	case "shift+pgdown":
		_ = m.cfg.Terminal.ScrollDelta(half)
		return m, nil
	}

	if raw := encodeKey(msg); len(raw) > 0 {
		if m.cfg.Terminal.IsScrolledUp() {
			_ = m.cfg.Terminal.ScrollBottom()
		}
		_, _ = m.cfg.Terminal.WriteInput(raw)
	}
	return m, nil
}

func (m Model) handleNormalKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	_, rows := m.termDimensions()
	half := max(3, int(rows)/2)
	page := max(5, int(rows)-2)

	switch key {
	case ":":
		m.mode = ModeCommand
		m.cmdInput = ""
		return m, nil
	case "i", "a", "enter", "esc":
		if m.cfg.Terminal != nil {
			if key == "i" || key == "a" {
				_ = m.cfg.Terminal.ScrollBottom()
			}
			m.mode = ModeTerminal
		}
		return m, nil
	case "z":
		m.drawerOpen = !m.drawerOpen
		m.syncTermSize()
		if m.drawerOpen {
			m.statusNotice = "Split drawer shown"
		} else {
			m.statusNotice = "Zen full-width terminal (:brief to pop out)"
		}
		return m, nil
	case "b":
		return m.openTab(TabBrief, ModeNormal)
	case "A":
		return m.openTab(TabAnswers, ModePanel)
	case "c":
		return m.openTab(TabCoach, ModePanel)
	case "K", "r":
		m.drawerOpen = true
		m.activeTab = TabChecks
		m.syncTermSize()
		return m, m.triggerCheck()
	case "h":
		if !m.drawerOpen {
			m.drawerOpen = true
			m.syncTermSize()
		}
		if m.activeTab == TabAnswers || m.activeTab == TabCoach {
			m.mode = ModePanel
		}
		return m, nil
	case "l":
		if m.cfg.Terminal != nil {
			m.mode = ModeTerminal
		}
		return m, nil

	// Vim scrollback motions (scrolls libghostty-vt terminal history!).
	case "k", "up":
		if m.cfg.Terminal != nil {
			_ = m.cfg.Terminal.ScrollDelta(-1)
		} else if m.briefScroll > 0 {
			m.briefScroll--
		}
		return m, nil
	case "j", "down":
		if m.cfg.Terminal != nil {
			_ = m.cfg.Terminal.ScrollDelta(1)
		} else {
			m.briefScroll++
		}
		return m, nil
	case "ctrl+u":
		if m.cfg.Terminal != nil {
			_ = m.cfg.Terminal.ScrollDelta(-half)
		} else {
			m.briefScroll = max(0, m.briefScroll-half)
		}
		return m, nil
	case "ctrl+d":
		if m.cfg.Terminal != nil {
			_ = m.cfg.Terminal.ScrollDelta(half)
		} else {
			m.briefScroll += half
		}
		return m, nil
	case "pgup":
		if m.cfg.Terminal != nil {
			_ = m.cfg.Terminal.ScrollDelta(-page)
		}
		return m, nil
	case "pgdown", "ctrl+f":
		if m.cfg.Terminal != nil {
			_ = m.cfg.Terminal.ScrollDelta(page)
		}
		return m, nil
	case "g":
		if m.cfg.Terminal != nil {
			_ = m.cfg.Terminal.ScrollTop()
		} else {
			m.briefScroll = 0
		}
		return m, nil
	case "G":
		if m.cfg.Terminal != nil {
			_ = m.cfg.Terminal.ScrollBottom()
		}
		return m, nil
	case "[":
		if m.drawerOpen && m.activeTab == TabBrief && m.briefScroll > 0 {
			m.briefScroll = max(0, m.briefScroll-5)
		}
		return m, nil
	case "]":
		if m.drawerOpen && m.activeTab == TabBrief {
			m.briefScroll += 5
		}
		return m, nil
	case "?":
		m.statusNotice = ":brief :answers :check :coach :zen :split :top :bottom :q  |  k/j Ctrl+U/D g/G scroll"
		return m, nil
	}
	return m, nil
}

func (m Model) handleCommandKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	switch key {
	case "esc":
		m.cmdInput = ""
		m.mode = ModeNormal
		return m, nil
	case "backspace":
		if len(m.cmdInput) > 0 {
			m.cmdInput = m.cmdInput[:len(m.cmdInput)-1]
		} else {
			m.mode = ModeNormal
		}
		return m, nil
	case "space":
		m.cmdInput += " "
		return m, nil
	case "enter":
		raw := strings.TrimSpace(m.cmdInput)
		m.cmdInput = ""
		return m.executeCommand(raw)
	default:
		if msg.Text != "" {
			m.cmdInput += msg.Text
		}
	}
	return m, nil
}

// executeCommand handles Vim-style `:` commands.
func (m Model) executeCommand(raw string) (tea.Model, tea.Cmd) {
	if raw == "" {
		m.mode = ModeNormal
		return m, nil
	}
	fields := strings.Fields(raw)
	verb := strings.ToLower(fields[0])
	rest := strings.TrimSpace(strings.TrimPrefix(raw, fields[0]))

	switch verb {
	case "q", "quit", "wq", "exit":
		return m, tea.Quit

	case "brief", "b":
		if m.drawerOpen && m.activeTab == TabBrief {
			m.drawerOpen = false
			m.syncTermSize()
			m.statusNotice = "Brief tucked away (full-width terminal)"
			if m.cfg.Terminal != nil {
				m.mode = ModeTerminal
			} else {
				m.mode = ModeNormal
			}
			return m, nil
		}
		m.drawerOpen = true
		m.activeTab = TabBrief
		m.mode = ModeNormal
		m.syncTermSize()
		m.statusNotice = "Brief popped out (j/k or [/] scroll, :brief to close)"
		return m, nil

	case "answers", "answer", "ans", "a":
		return m.openTab(TabAnswers, ModePanel)

	case "check", "checks", "k":
		m.drawerOpen = true
		m.activeTab = TabChecks
		m.mode = ModeNormal
		m.syncTermSize()
		return m, m.triggerCheck()

	case "coach", "tutor", "c":
		m.drawerOpen = true
		m.activeTab = TabCoach
		m.mode = ModePanel
		m.syncTermSize()
		if rest != "" {
			return m.submitCoachQuestion(rest)
		}
		return m, nil

	case "zen", "hide", "close":
		m.drawerOpen = false
		m.syncTermSize()
		if m.cfg.Terminal != nil {
			m.mode = ModeTerminal
		} else {
			m.mode = ModeNormal
		}
		m.statusNotice = "Full-width terminal (:brief / :split to restore drawer)"
		return m, nil

	case "split", "open", "show":
		m.drawerOpen = true
		m.syncTermSize()
		m.mode = ModeNormal
		m.statusNotice = "Split drawer shown"
		return m, nil

	case "top":
		if m.cfg.Terminal != nil {
			_ = m.cfg.Terminal.ScrollTop()
		}
		m.mode = ModeNormal
		return m, nil

	case "bottom", "bot", "tail":
		if m.cfg.Terminal != nil {
			_ = m.cfg.Terminal.ScrollBottom()
		}
		if m.cfg.Terminal != nil {
			m.mode = ModeTerminal
		} else {
			m.mode = ModeNormal
		}
		return m, nil

	case "help", "h":
		m.mode = ModeNormal
		m.statusNotice = "Commands: :brief :answers :check :coach [q] :zen :split :top :bottom :q"
		return m, nil

	default:
		m.mode = ModeNormal
		m.statusNotice = fmt.Sprintf("Unknown command :%s (try :help)", verb)
		return m, nil
	}
}

func (m Model) triggerCheck() tea.Cmd {
	if m.cfg.RunCheck == nil || m.checkRunning {
		return nil
	}
	m.checkRunning = true
	m.statusNotice = "Running checks..."
	fn := m.cfg.RunCheck
	return func() tea.Msg {
		sum, err := fn(context.Background())
		return checkResultMsg{summary: sum, err: err}
	}
}

func (m Model) submitCoachQuestion(q string) (tea.Model, tea.Cmd) {
	if m.cfg.StrictLocked {
		m.statusNotice = "Strict exam active — coach locked until `gymctl exam submit`"
		return m, nil
	}
	if q == "" || m.coachRunning || m.cfg.AskCoach == nil {
		return m, nil
	}
	escalate := false
	if strings.EqualFold(q, "/deeper") || strings.EqualFold(q, "/d") {
		escalate = true
		q = "I need the next coaching level based on my current terminal output and checks."
	}
	m.coachHistory = append(m.coachHistory, "you: "+q)
	m.coachInput = ""
	m.coachRunning = true
	askFn := m.cfg.AskCoach
	term := m.cfg.Terminal
	return m, func() tea.Msg {
		var snap *termemu.Snapshot
		if term != nil {
			if s, err := term.Snapshot(80); err == nil && s.Active {
				snap = &s
			}
		}
		reply, tier, err := askFn(context.Background(), q, snap, escalate)
		return coachReplyMsg{reply: reply, tier: tier, err: err}
	}
}

func (m Model) handlePanelKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	if key == "esc" {
		m.mode = ModeNormal
		return m, nil
	}

	switch m.activeTab {
	case TabBrief:
		switch key {
		case "up", "k":
			if m.briefScroll > 0 {
				m.briefScroll--
			}
		case "down", "j":
			m.briefScroll++
		}

	case TabAnswers:
		if len(m.answerFields) == 0 {
			return m, nil
		}
		curKey := m.answerFields[m.answerCursor].Key
		switch key {
		case "up":
			if m.answerCursor > 0 {
				m.answerCursor--
			}
		case "down", "tab":
			m.answerCursor = (m.answerCursor + 1) % len(m.answerFields)
		case "backspace":
			val := m.answerValues[curKey]
			if len(val) > 0 {
				m.answerValues[curKey] = val[:len(val)-1]
			}
		case "enter":
			if m.cfg.SaveAnswers != nil {
				if err := m.cfg.SaveAnswers(m.answerValues); err != nil {
					m.statusNotice = "save error: " + err.Error()
				} else {
					m.statusNotice = "Saved answer.txt — run :check or Ctrl+K to grade"
				}
			}
			m.answerCursor = (m.answerCursor + 1) % len(m.answerFields)
		case "space":
			m.answerValues[curKey] += " "
		default:
			if msg.Text != "" {
				m.answerValues[curKey] += msg.Text
			}
		}

	case TabChecks:
		if key == "enter" || key == "r" {
			return m, m.triggerCheck()
		}

	case TabCoach:
		if m.cfg.StrictLocked {
			return m, nil
		}
		switch key {
		case "backspace":
			if len(m.coachInput) > 0 {
				m.coachInput = m.coachInput[:len(m.coachInput)-1]
			}
		case "space":
			m.coachInput += " "
		case "enter":
			return m.submitCoachQuestion(strings.TrimSpace(m.coachInput))
		default:
			if msg.Text != "" {
				m.coachInput += msg.Text
			}
		}
	}
	return m, nil
}

func (m Model) leftPaneWidth() int {
	w := m.width
	if w < 60 {
		w = 110
	}
	leftW := (w * 38) / 100
	if leftW < 34 {
		leftW = 34
	}
	return leftW
}

func (m Model) termDimensions() (uint16, uint16) {
	w, h := m.width, m.height
	if w < 60 {
		w = 110
	}
	if h < 16 {
		h = 32
	}
	cols := w - 4
	if m.drawerOpen {
		cols = w - m.leftPaneWidth() - 6
	}
	rows := h - 5
	if cols < 20 {
		cols = 20
	}
	if rows < 6 {
		rows = 6
	}
	return uint16(cols), uint16(rows)
}

func (m Model) View() tea.View {
	w, h := m.width, m.height
	if w < 60 {
		w = 110
	}
	if h < 16 {
		h = 32
	}

	header := m.renderHeader(w)
	bodyH := h - 4
	if bodyH < 10 {
		bodyH = 10
	}

	termFocused := m.mode == ModeTerminal
	leftBorderColor := lipgloss.Color("240")
	rightBorderColor := lipgloss.Color("240")
	switch m.mode {
	case ModeTerminal:
		rightBorderColor = lipgloss.Color("86")
	case ModeNormal, ModeCommand:
		rightBorderColor = lipgloss.Color("220")
		leftBorderColor = lipgloss.Color("220")
	case ModePanel:
		leftBorderColor = lipgloss.Color("212")
	}

	var rightContent string
	if m.cfg.Terminal != nil {
		rendered, err := m.cfg.Terminal.RenderANSI(termFocused)
		if err != nil {
			rightContent = fmt.Sprintf("terminal render error: %v", err)
		} else {
			rightContent = rendered
		}
	} else {
		rightContent = strings.Join([]string{
			"",
			"  Embedded libghostty-vt terminal is disabled in this pure-Go build.",
			"",
			"  Rebuild with `make build-ghostty` (or `-tags ghostty`) to enable",
			"  the live split-pane PTY shell right here.",
			"",
			"  Workspace: " + m.cfg.WorkDir,
			"  Use :brief, :answers, :check, :coach, :zen, :q in Normal mode.",
		}, "\n")
	}

	var body string
	if m.drawerOpen {
		leftW := m.leftPaneWidth()
		rightW := w - leftW - 4
		if rightW < 24 {
			rightW = 24
		}
		leftContent := m.renderLeftPanel(leftW-4, bodyH-2)
		leftPane := lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(leftBorderColor).
			Width(leftW).
			Height(bodyH).
			Padding(0, 1).
			Render(leftContent)

		rightPane := lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(rightBorderColor).
			Width(rightW).
			Height(bodyH).
			Render(rightContent)

		body = lipgloss.JoinHorizontal(lipgloss.Top, leftPane, rightPane)
	} else {
		rightPane := lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(rightBorderColor).
			Width(w - 2).
			Height(bodyH).
			Render(rightContent)
		body = rightPane
	}

	footer := m.renderFooter(w)
	content := header + "\n" + body + "\n" + footer

	v := tea.NewView(content)
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.WindowTitle = "gymctl cockpit"
	if m.cfg.Exercise != nil {
		v.WindowTitle = "gymctl cockpit: " + m.cfg.Exercise.Metadata.Name
	}
	return v
}

func (m Model) renderHeader(width int) string {
	title := "gymctl cockpit"
	if m.cfg.Exercise != nil {
		title = m.cfg.Exercise.Metadata.Name
	}
	clock := fmt.Sprintf("elapsed %s", time.Since(m.startTime).Truncate(time.Second))
	if m.cfg.ExamSession != nil {
		q := m.cfg.ExamSession.Questions[m.cfg.ExamSession.CurrentIndex]
		flag := ""
		if q.Flagged {
			flag = " ★"
		}
		clock = fmt.Sprintf("EXAM %s · Q%d/%d%s · %s left",
			strings.ToUpper(m.cfg.ExamSession.ExamID),
			q.Index,
			len(m.cfg.ExamSession.Questions),
			flag,
			m.cfg.ExamSession.Remaining(time.Now().UTC()),
		)
	}
	checkBadge := ""
	if m.checkSummary != nil {
		checkBadge = fmt.Sprintf("  |  checks %d/%d", m.checkSummary.PassedCount, m.checkSummary.TotalCount)
	}
	scrollBadge := ""
	if m.cfg.Terminal != nil && m.cfg.Terminal.IsScrolledUp() {
		scrollBadge = "  |  [SCROLLBACK · G bottom]"
	}
	bar := fmt.Sprintf(" %s  |  %s%s%s", title, clock, checkBadge, scrollBadge)
	return lipgloss.NewStyle().
		Bold(true).
		Foreground(lipgloss.Color("230")).
		Background(lipgloss.Color("62")).
		Width(width).
		Render(bar)
}

func (m Model) renderLeftPanel(innerW, innerH int) string {
	tabLabels := []struct {
		t    Tab
		name string
	}{
		{TabBrief, "Brief"},
		{TabAnswers, "Answers"},
		{TabChecks, "Checks"},
		{TabCoach, "Coach"},
	}
	var tabs []string
	for _, tl := range tabLabels {
		st := lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
		if m.activeTab == tl.t {
			st = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("212")).Underline(true)
		}
		tabs = append(tabs, st.Render(tl.name))
	}
	header := strings.Join(tabs, "  ") + "\n" + strings.Repeat("─", max(10, innerW)) + "\n"

	var body string
	switch m.activeTab {
	case TabBrief:
		var b strings.Builder
		if m.cfg.Context != nil {
			fmt.Fprintf(&b, "%s\n", m.cfg.Context.Title)
			if m.cfg.Context.Objective != "" {
				fmt.Fprintf(&b, "Objective %s · %s\n\n", m.cfg.Context.Objective, m.cfg.Context.Difficulty)
			}
			b.WriteString(strings.TrimSpace(m.cfg.Context.Description) + "\n")
			if len(m.cfg.Context.WorkspaceFiles) > 0 {
				b.WriteString("\nArtifacts:\n")
				for _, f := range m.cfg.Context.WorkspaceFiles {
					fmt.Fprintf(&b, "  • %s\n", f)
				}
			}
		}
		lines := wrapLines(b.String(), innerW)
		start := m.briefScroll
		if start >= len(lines) {
			start = max(0, len(lines)-1)
		}
		end := min(len(lines), start+max(4, innerH-3))
		body = strings.Join(lines[start:end], "\n")

	case TabAnswers:
		if len(m.answerFields) == 0 {
			body = "This exercise does not declare spec.answers fields.\nWrite answers in the terminal pane directly."
		} else {
			var b strings.Builder
			b.WriteString("Up/Down select · Type value · Enter saves · Esc -> Normal\n\n")
			for i, f := range m.answerFields {
				prefix := "  "
				if i == m.answerCursor && m.mode == ModePanel {
					prefix = "▸ "
				}
				val := m.answerValues[f.Key]
				fmt.Fprintf(&b, "%s%s: %s\n", prefix, f.Key, val)
				if f.Prompt != "" {
					fmt.Fprintf(&b, "    %s\n", lipgloss.NewStyle().Foreground(lipgloss.Color("244")).Render(f.Prompt))
				}
			}
			body = b.String()
		}

	case TabChecks:
		if m.checkRunning {
			body = "Running checks..."
		} else if m.checkErr != nil {
			body = "Check error: " + m.checkErr.Error()
		} else if m.checkSummary == nil {
			body = "Run :check (or Ctrl+K) to grade."
		} else {
			var b strings.Builder
			fmt.Fprintf(&b, "Passed: %d/%d\n\n", m.checkSummary.PassedCount, m.checkSummary.TotalCount)
			for _, c := range m.checkSummary.Checks {
				mark := "✗"
				if c.Passed {
					mark = "✓"
				}
				if c.Message != "" {
					fmt.Fprintf(&b, "[%s] %s — %s\n", mark, c.Name, c.Message)
				} else {
					fmt.Fprintf(&b, "[%s] %s\n", mark, c.Name)
				}
			}
			body = b.String()
		}

	case TabCoach:
		if m.cfg.StrictLocked {
			body = "Strict exam mode is active.\nCoaching is locked until `gymctl exam submit`."
		} else {
			var b strings.Builder
			fmt.Fprintf(&b, "Socratic Coach (L%d) · sees live terminal · /deeper escalates · Esc -> Normal\n\n", m.coachTier)
			if len(m.coachHistory) == 0 {
				b.WriteString("Ask a question below and press Enter.\n")
			} else {
				wrapped := wrapLines(strings.Join(m.coachHistory, "\n\n"), innerW)
				maxHist := max(4, innerH-7)
				if len(wrapped) > maxHist {
					wrapped = wrapped[len(wrapped)-maxHist:]
				}
				b.WriteString(strings.Join(wrapped, "\n") + "\n")
			}
			if m.coachRunning {
				b.WriteString("\n[thinking...]\n")
			}
			fmt.Fprintf(&b, "\nyou> %s█", m.coachInput)
			body = b.String()
		}
	}

	return header + body
}

func (m Model) renderFooter(width int) string {
	if m.mode == ModeCommand {
		return lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("220")).
			Width(width).
			Render(":" + m.cmdInput + "█")
	}

	modeBadge := ""
	help := ""
	switch m.mode {
	case ModeTerminal:
		modeBadge = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("86")).Render(" [TERMINAL] ")
		help = "Ctrl+\\ / Ctrl+Space Normal+Scroll  ·  Wheel / Shift+PgUp/Dn Scroll  ·  Ctrl+Q Quit"
	case ModeNormal:
		modeBadge = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("220")).Render(" [NORMAL] ")
		help = ":cmd (:brief :answers :check :coach :zen :q)  ·  k/j Ctrl+U/D g/G Scroll  ·  z Zen  ·  i Terminal"
	case ModePanel:
		modeBadge = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("212")).Render(" [PANEL] ")
		help = "Esc Normal  ·  Ctrl+\\ Normal  ·  Ctrl+K Check  ·  Ctrl+Q Quit"
	}

	notice := ""
	if m.statusNotice != "" {
		notice = "  |  " + m.statusNotice
	}
	return modeBadge + lipgloss.NewStyle().Foreground(lipgloss.Color("248")).Render(help+notice)
}

func wrapLines(text string, width int) []string {
	if width < 10 {
		width = 40
	}
	var out []string
	for _, rawLine := range strings.Split(text, "\n") {
		if len(rawLine) <= width {
			out = append(out, rawLine)
			continue
		}
		words := strings.Fields(rawLine)
		cur := ""
		for _, w := range words {
			if cur == "" {
				cur = w
			} else if len(cur)+1+len(w) <= width {
				cur += " " + w
			} else {
				out = append(out, cur)
				cur = w
			}
		}
		if cur != "" {
			out = append(out, cur)
		}
	}
	return out
}

func encodeKey(msg tea.KeyPressMsg) []byte {
	switch msg.String() {
	case "enter":
		return []byte{'\r'}
	case "backspace":
		return []byte{0x7f}
	case "tab":
		return []byte{'\t'}
	case "esc":
		return []byte{0x1b}
	case "up":
		return []byte("\x1b[A")
	case "down":
		return []byte("\x1b[B")
	case "right":
		return []byte("\x1b[C")
	case "left":
		return []byte("\x1b[D")
	case "home":
		return []byte("\x1b[H")
	case "end":
		return []byte("\x1b[F")
	case "delete":
		return []byte("\x1b[3~")
	case "pgup":
		return []byte("\x1b[5~")
	case "pgdown":
		return []byte("\x1b[6~")
	case "ctrl+c":
		return []byte{0x03}
	case "ctrl+d":
		return []byte{0x04}
	case "ctrl+l":
		return []byte{0x0c}
	case "ctrl+r":
		return []byte{0x12}
	case "ctrl+u":
		return []byte{0x15}
	case "ctrl+w":
		return []byte{0x17}
	case "ctrl+z":
		return []byte{0x1a}
	case "space":
		return []byte{' '}
	}
	if msg.Text != "" {
		return []byte(msg.Text)
	}
	return nil
}

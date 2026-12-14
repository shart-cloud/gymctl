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
	focusTerm    bool
	activeTab    Tab
	startTime    time.Time
	statusNotice string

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

	return Model{
		cfg:          cfg,
		focusTerm:    cfg.Terminal != nil,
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

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		if m.cfg.Terminal != nil {
			cols, rows := m.termDimensions()
			_ = m.cfg.Terminal.Resize(cols, rows)
		}
		return m, nil

	case tickMsg:
		return m, tickCmd()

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
		key := msg.String()
		switch key {
		case "ctrl+q":
			return m, tea.Quit
		case "ctrl+\\":
			if m.cfg.Terminal != nil {
				m.focusTerm = !m.focusTerm
			}
			return m, nil
		case "ctrl+b":
			m.activeTab = TabBrief
			m.focusTerm = false
			return m, nil
		case "ctrl+a":
			m.activeTab = TabAnswers
			m.focusTerm = false
			return m, nil
		case "ctrl+k":
			m.activeTab = TabChecks
			return m, m.triggerCheck()
		case "ctrl+t":
			m.activeTab = TabCoach
			m.focusTerm = false
			return m, nil
		}

		if m.focusTerm && m.cfg.Terminal != nil {
			if raw := encodeKey(msg); len(raw) > 0 {
				_, _ = m.cfg.Terminal.WriteInput(raw)
			}
			return m, nil
		}

		return m.handlePanelKey(msg)
	}
	return m, nil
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

func (m Model) handlePanelKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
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
					m.statusNotice = "Saved answer.txt — press Ctrl+K to grade"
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
			q := strings.TrimSpace(m.coachInput)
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
		default:
			if msg.Text != "" {
				m.coachInput += msg.Text
			}
		}
	}
	return m, nil
}

func (m Model) termDimensions() (uint16, uint16) {
	w, h := m.width, m.height
	if w < 60 {
		w = 100
	}
	if h < 16 {
		h = 30
	}
	leftW := (w * 40) / 100
	if leftW < 34 {
		leftW = 34
	}
	cols := w - leftW - 6
	rows := h - 6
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
	leftW := (w * 40) / 100
	if leftW < 34 {
		leftW = 34
	}
	rightW := w - leftW - 4
	bodyH := h - 5
	if bodyH < 10 {
		bodyH = 10
	}

	leftBorderColor := lipgloss.Color("240")
	rightBorderColor := lipgloss.Color("240")
	if m.focusTerm {
		rightBorderColor = lipgloss.Color("86")
	} else {
		leftBorderColor = lipgloss.Color("212")
	}

	leftContent := m.renderLeftPanel(leftW-4, bodyH-2)
	leftPane := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(leftBorderColor).
		Width(leftW).
		Height(bodyH).
		Padding(0, 1).
		Render(leftContent)

	var rightContent string
	if m.cfg.Terminal != nil {
		rendered, err := m.cfg.Terminal.RenderANSI(m.focusTerm)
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
			"  You can still use Brief (Ctrl+B), Answers (Ctrl+A),",
			"  Checks (Ctrl+K), and Coach (Ctrl+T) on the left pane.",
		}, "\n")
	}

	rightPane := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(rightBorderColor).
		Width(rightW).
		Height(bodyH).
		Render(rightContent)

	footer := m.renderFooter(w)
	content := header + "\n" + lipgloss.JoinHorizontal(lipgloss.Top, leftPane, rightPane) + "\n" + footer

	v := tea.NewView(content)
	v.AltScreen = true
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
	bar := fmt.Sprintf(" %s  |  %s%s", title, clock, checkBadge)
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
			b.WriteString("Up/Down select · Type value · Enter saves answer.txt\n\n")
			for i, f := range m.answerFields {
				prefix := "  "
				if i == m.answerCursor && !m.focusTerm {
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
			body = "Press Ctrl+K (or 'r') to run checks."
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
			fmt.Fprintf(&b, "Socratic Coach (L%d) · reads live terminal screen · /deeper escalates\n\n", m.coachTier)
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
	focus := "PANEL"
	if m.focusTerm {
		focus = "TERMINAL"
	}
	notice := m.statusNotice
	if notice != "" {
		notice = "  |  " + notice
	}
	line := fmt.Sprintf(" [%s]  Ctrl+\\ Focus  Ctrl+B Brief  Ctrl+A Answers  Ctrl+K Check  Ctrl+T Coach  Ctrl+Q Quit%s", focus, notice)
	return lipgloss.NewStyle().
		Foreground(lipgloss.Color("248")).
		Width(width).
		Render(line)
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
	case "ctrl+c":
		return []byte{0x03}
	case "ctrl+d":
		return []byte{0x04}
	case "ctrl+l":
		return []byte{0x0c}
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

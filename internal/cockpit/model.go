package cockpit

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"gymctl/internal/coachui"
	internalexam "gymctl/internal/exam"
	"gymctl/internal/instruction"
	"gymctl/internal/learner"
	"gymctl/internal/mcpserver"
	"gymctl/internal/scenario"
	"gymctl/internal/termemu"
	"gymctl/internal/ui"
)

type Tab int

const (
	TabBrief Tab = iota
	TabAnswers
	TabChecks
	TabCoach
	TabHints
	TabExam
	TabTimeline
	TabDemo
)

type InputMode int

const (
	ModeTerminal InputMode = iota // Typing directly into embedded libghostty-vt PTY
	ModeNormal                    // Vim control & scrollback mode (Ctrl+\ or Ctrl+Space)
	ModeCommand                   // Vim `:` command bar (:brief, :answers, :check, :coach, :zen, :next, :prev, :goto, :flag, :status, :submit, :q)
	ModePanel                     // Typing inside Answers form or Coach input (Esc -> Normal)
)

// QuestionPayload carries refreshed exercise, workspace, and terminal state
// when hot-swapping questions inside an active exam cockpit.
type QuestionPayload struct {
	Exercise      *scenario.Exercise
	Context       *mcpserver.ExerciseContext
	WorkDir       string
	ExamSession   *internalexam.Session
	Terminal      termemu.Terminal
	InitialKV     map[string]string
	TargetSeconds int64
}

type Config struct {
	// Demos lists the worked examples offered for the exercise; nil means the
	// built-in ones. ResolveDemo turns a skill id into its fixed commands.
	Demos             []DemoChoice
	ResolveDemo       func(skill string) (instruction.Demo, error)
	Teaching          learner.Patterns
	AutoCoach         bool
	SelectMove        SelectMove
	Hooks             *termemu.Hooks
	Observe           bool
	ShareObservations bool
	Hints             func(string, *mcpserver.HintSnapshot) (*mcpserver.HintSnapshot, error)
	Exercise          *scenario.Exercise
	Context           *mcpserver.ExerciseContext
	WorkDir           string
	ExamSession       *internalexam.Session
	Terminal          termemu.Terminal // nil when built without -tags ghostty
	InitialKV         map[string]string
	StrictLocked      bool
	// ExamLock asks whether a strict exam locks a feature right now and
	// returns its refusal, or nil. feature completes "<feature> locked until
	// the exam ends", for example "hints are". Nil means StrictLocked decides.
	ExamLock func(feature string) error
	// RecordDemo counts a worked example the learner opened as assistance
	// and returns what it marked: open repetitions and the exercise.
	RecordDemo         func(skill string) ([]string, error)
	TargetSeconds      int64 // Per-question pace target (e.g. 576s = 9m36s for 25Q/240m GX-IA)
	SaveAnswers        func(values map[string]string) error
	LoadAnswers        func() map[string]string // re-reads the answer file; optional
	RunCheck           func(ctx context.Context, elapsedSec int64) (*mcpserver.CheckSummary, string, error)
	AskCoach           func(ctx context.Context, question string, snap *termemu.Snapshot, escalate bool, observations string) (string, int, error)
	SwitchExamQuestion func(ctx context.Context, targetIndex int, cols, rows uint16) (*QuestionPayload, error)
	ToggleExamFlag     func(targetIndex int) (*internalexam.Session, string, error)
	SubmitExam         func(ctx context.Context) (*internalexam.Session, string, error)
}

type tickMsg struct{}
type checkResultMsg struct {
	debrief string
	summary *mcpserver.CheckSummary
	err     error
}
type coachReplyMsg struct {
	reply string
	tier  int
	err   error
}

// VTEventMsg carries a structured effect from the embedded libghostty-vt
// terminal (OSC 9;4 progress, OSC 777 notification, bell, or prompt command end).
type VTEventMsg struct {
	Event termemu.Event
}
type examSwitchMsg struct {
	payload *QuestionPayload
	err     error
}
type examSubmitMsg struct {
	session   *internalexam.Session
	scorecard string
	err       error
}

type Model struct {
	shellShortcut     ShellShortcut
	demo              *instruction.DemoTerminal
	coaching          coaching
	observation       observation
	palette           *ui.Palette
	hints             hintPanel
	generation        uint64
	cfg               Config
	width             int
	height            int
	mode              InputMode
	drawerOpen        bool
	activeTab         Tab
	startTime         time.Time
	questionStartTime time.Time
	statusNotice      string
	cmdInput          string

	// Brief / Exam panel scrolling
	briefScroll int
	briefLines  map[int][]string // docked and floating widths for the current exercise
	examScroll  int

	// Floating modal overlay (Lip Gloss v2 Compositor over Zen terminal)
	modalOpen bool
	modalHelp bool

	answers AnswerEditor

	// Checks state
	checkSummary *mcpserver.CheckSummary
	checkDebrief string
	checkScroll  int
	checkRunning bool
	checkErr     error
	// checkLocked is the exam's refusal to check this exercise.
	checkLocked string

	// Coach pane state
	coachTier    int
	coachInput   string
	coachHistory []string
	coachRunning bool
	coachUI      coachui.Model
	// coachLocked is the exam's refusal to coach, shown in place of the chat.
	coachLocked string
	// demoAssist says how the open worked example was counted.
	demoAssist string

	// Embedded VT feedback state (driven by libghostty-vt effect callbacks and
	// by cockpit-initiated checks). Drives terminal-pane flashes and toasts.
	vtFlashTicks int
	vtFlashState string // pass | fail | warn | ""
	vtToast      string
	vtToastTicks int
	vtToastState string // pass | fail | info | warn | ""
	vtPhase      int

	// Exam hot-swap & submission state
	examSwitching  bool
	examSubmitting bool
	examScorecard  string
	// scorecardLines caches the rendered scorecard for each panel width.
	scorecardLines map[int][]string
}

func NewModel(cfg Config) Model {
	if cfg.ExamSession != nil || cfg.StrictLocked {
		cfg.Hooks = nil
		cfg.Observe = false
		cfg.AutoCoach = false
		cfg.Teaching = nil
	} else if cfg.AutoCoach {
		cfg.Observe = true
	}
	now := time.Now()
	initialMode := ModeNormal
	if cfg.Terminal != nil {
		initialMode = ModeTerminal
	}
	m := Model{
		cfg:               cfg,
		mode:              initialMode,
		drawerOpen:        true,
		activeTab:         TabBrief,
		startTime:         now,
		questionStartTime: now,
	}
	m.loadExerciseState(cfg.Exercise, cfg.Context, cfg.InitialKV)
	return m
}

func (m *Model) loadExerciseState(ex *scenario.Exercise, exCtx *mcpserver.ExerciseContext, initialKV map[string]string) {
	m.palette = nil
	m.generation++
	m.shellShortcut = ShellShortcut{}
	m.hints = hintPanel{}
	m.briefLines = make(map[int][]string)
	m.answers = NewAnswerEditor(ex, initialKV, m.cfg.SaveAnswers)
	m.answers.SetLoader(m.cfg.LoadAnswers)
	tier := 1
	if exCtx != nil && exCtx.CoachTier > 0 {
		tier = exCtx.CoachTier
	}
	m.briefScroll = 0
	m.checkSummary = nil
	m.checkDebrief = ""
	m.checkScroll = 0
	m.checkErr = nil
	m.checkLocked = ""
	m.checkRunning = false
	m.coachLocked = ""
	m.coachTier = tier
	m.coachInput = ""
	m.coachHistory = nil
	m.coachRunning = false
	m.coachUI = coachui.NewModel()
	m.questionStartTime = time.Now()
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
	case ui.EntranceFrame:
		if m.palette != nil {
			return m, m.palette.Advance(msg)
		}
		return m, nil
	case hintResult:
		if msg.generation == m.generation {
			if m.cfg.Observe && msg.unlocked {
				m.observation.hints++
				m.observation.add(m.currentQuestionElapsedSec(), "hint unlocked")
			}
			m.hints.snapshot, m.hints.err, m.hints.loading = msg.snapshot, msg.err, false
			if lock := lockedMessage(msg.err); lock != "" {
				m.hints.locked, m.hints.err = lock, nil
			}
			m.hints.scroll, m.hints.lines = 0, make(map[int][]string)
		}
		return m, nil
	case tea.WindowSizeMsg:
		if m.width != msg.Width {
			clear(m.hints.lines)
			m.briefLines = make(map[int][]string)
		}
		m.width = msg.Width
		m.height = msg.Height
		if m.demo != nil {
			_ = m.demo.Resize(m.demoSize())
		}
		m.syncTermSize()
		return m, nil

	case tickMsg:
		if m.cfg.Hooks != nil && m.demo == nil && m.canDemo() {
			if skill := m.cfg.Hooks.Demo(); skill != "" {
				if err := m.startDemo(skill); err != nil {
					m.statusNotice = err.Error()
				}
			}
		}
		m.coachUI.Step()
		m.vtPhase++
		if m.vtFlashTicks > 0 {
			m.vtFlashTicks--
			if m.vtFlashTicks == 0 {
				m.vtFlashState = ""
			}
		}
		if m.vtToastTicks > 0 {
			m.vtToastTicks--
			if m.vtToastTicks == 0 {
				m.vtToast = ""
				m.vtToastState = ""
			}
		}
		return m, tickCmd()

	case coachui.EventMsg:
		m.coachUI.ApplyEvent(msg.Event)
		return m, nil

	case moveMsg:
		if m.coaching.cancel != nil && msg.request == m.coaching.requests {
			m.showMove(msg.move)
		}
		return m, nil
	case VTEventMsg:
		previous := m.observation.commands
		m.applyVTEvent(msg.Event)
		if previous != m.observation.commands {
			cmd := m.coachCommand()
			return m, cmd
		}
		return m, nil

	case tea.MouseWheelMsg:
		if m.palette != nil {
			return m, nil
		}
		mouse := msg.Mouse()
		overPanel := m.modalOpen && !m.modalHelp
		if !overPanel && m.drawerOpen {
			overPanel = mouse.X < m.leftPaneWidth()+2
		}
		if overPanel && m.activeTab == TabHints {
			switch mouse.Button {
			case tea.MouseWheelUp:
				m.hints.scroll = max(0, m.hints.scroll-3)
			case tea.MouseWheelDown:
				m.hints.scroll += 3
			}
			return m, nil
		}
		switch mouse.Button {
		case tea.MouseWheelUp:
			if overPanel && m.activeTab == TabBrief {
				if m.briefScroll > 0 {
					m.briefScroll = max(0, m.briefScroll-3)
				}
			} else if overPanel && m.activeTab == TabExam {
				if m.examScroll > 0 {
					m.examScroll = max(0, m.examScroll-3)
				}
			} else if overPanel && m.activeTab == TabChecks {
				m.checkScroll = max(0, m.checkScroll-3)
			} else if overPanel && m.activeTab == TabCoach {
				m.coachUI.ScrollBy(3)
			} else if m.cfg.Terminal != nil {
				_ = m.cfg.Terminal.ScrollDelta(-3)
			}
		case tea.MouseWheelDown:
			if overPanel && m.activeTab == TabBrief {
				m.briefScroll += 3
			} else if overPanel && m.activeTab == TabExam {
				m.examScroll += 3
			} else if overPanel && m.activeTab == TabChecks {
				m.checkScroll += 3
			} else if overPanel && m.activeTab == TabCoach {
				m.coachUI.ScrollBy(-3)
			} else if m.cfg.Terminal != nil {
				_ = m.cfg.Terminal.ScrollDelta(3)
			}
		}
		return m, nil

	case checkResultMsg:
		var auto tea.Cmd
		m.checkRunning = false
		m.checkErr, m.checkLocked = msg.err, ""
		m.checkDebrief = msg.debrief
		m.checkScroll = 0
		if lock := lockedMessage(msg.err); lock != "" {
			// The exam refuses to check this exercise. That is not an error.
			m.checkErr, m.checkLocked, m.checkSummary = nil, lock, nil
			m.statusNotice = "Checking this exercise is locked until the exam ends"
			return m, nil
		}
		if msg.err != nil {
			m.statusNotice = "The check could not run · see the Checks tab"
		}
		if msg.summary != nil && msg.summary.GradedAtExamSubmit {
			// A strict exam saves the work and shows no verdict of any kind.
			m.checkSummary = msg.summary
			m.statusNotice = "Saved · graded when the exam is submitted"
			return m, nil
		}
		if msg.summary != nil {
			// A grader that could not run says nothing about the learner:
			// it is neither a setback to coach on nor a failed check. Nor is
			// a check that found none of the learner's work yet.
			harness := onlyUngraded(msg.summary)
			if msg.err == nil && !harness && !msg.summary.NothingToGrade {
				auto = m.coachCheck(msg.summary.PassedCount, msg.summary.TotalCount, msg.summary.AllPassed)
			}
			m.checkSummary = msg.summary
			if m.cfg.Observe && msg.err == nil {
				m.observation.checks++
				m.observation.add(m.currentQuestionElapsedSec(), fmt.Sprintf("check · %d/%d", msg.summary.PassedCount, msg.summary.TotalCount))
				m.checkDebrief = strings.TrimSpace(m.checkDebrief + "\n" + m.ObservationSummary())
			}
			if msg.summary.AllPassed {
				m.statusNotice = fmt.Sprintf("All %d/%d checks passed!", msg.summary.PassedCount, msg.summary.TotalCount)
				m.triggerVTDrama("pass", fmt.Sprintf("✓ %d/%d checks passed", msg.summary.PassedCount, msg.summary.TotalCount))
			} else if harness {
				m.statusNotice = "Could not grade: a grader failed to run · not counted as a failed attempt"
			} else if msg.summary.NothingToGrade {
				m.statusNotice = "Nothing to grade yet · not counted as a failed attempt"
			} else {
				m.statusNotice = fmt.Sprintf("Checks: %d/%d passing", msg.summary.PassedCount, msg.summary.TotalCount)
				m.triggerVTDrama("fail", fmt.Sprintf("✗ %d/%d checks passing", msg.summary.PassedCount, msg.summary.TotalCount))
			}
		}
		return m, auto

	case coachReplyMsg:
		m.coachRunning = false
		if lock := lockedMessage(msg.err); lock != "" {
			// The exam began while the question was on its way.
			m.coachLocked = lock
			m.statusNotice = "Coaching is locked until the exam ends"
			m.coachUI.FinishTurn("", msg.tier, nil)
			return m, nil
		}
		m.coachUI.FinishTurn(msg.reply, msg.tier, msg.err)
		if msg.err != nil {
			m.coachHistory = append(m.coachHistory, "error: "+msg.err.Error())
		} else {
			if msg.tier > 0 {
				m.coachTier = msg.tier
			}
			m.coachHistory = append(m.coachHistory, fmt.Sprintf("coach (L%d): %s", m.coachTier, strings.TrimSpace(msg.reply)))
		}
		return m, nil

	case examSwitchMsg:
		m.examSwitching = false
		if msg.err != nil {
			m.statusNotice = "exam switch error: " + msg.err.Error()
			return m, nil
		}
		if msg.payload != nil {
			m.cfg.Exercise = msg.payload.Exercise
			m.cfg.Context = msg.payload.Context
			m.cfg.WorkDir = msg.payload.WorkDir
			m.cfg.ExamSession = msg.payload.ExamSession
			if msg.payload.Terminal != nil {
				m.cfg.Terminal = msg.payload.Terminal
			}
			if msg.payload.TargetSeconds > 0 {
				m.cfg.TargetSeconds = msg.payload.TargetSeconds
			}
			m.loadExerciseState(msg.payload.Exercise, msg.payload.Context, msg.payload.InitialKV)
			m.activeTab = TabBrief
			m.syncTermSize()
			if m.cfg.ExamSession != nil {
				q := m.cfg.ExamSession.Questions[m.cfg.ExamSession.CurrentIndex]
				m.statusNotice = fmt.Sprintf("Switched to Q%d/%d: %s", q.Index, len(m.cfg.ExamSession.Questions), q.Exercise)
			}
			if m.cfg.Terminal != nil {
				m.mode = ModeTerminal
			}
		}
		return m, nil

	case examSubmitMsg:
		m.examSubmitting = false
		if msg.err != nil {
			m.statusNotice = "exam submit error: " + msg.err.Error()
			return m, nil
		}
		if msg.session != nil {
			m.cfg.ExamSession = msg.session
		}
		m.cfg.StrictLocked = false
		m.coachLocked, m.hints.locked, m.checkLocked = "", "", ""
		if m.checkSummary != nil && m.checkSummary.GradedAtExamSubmit {
			m.checkSummary = nil
		}
		m.examScorecard = msg.scorecard
		m.scorecardLines = make(map[int][]string)
		m.examScroll = 0
		m.drawerOpen = true
		m.activeTab = TabExam
		m.mode = ModeNormal
		m.syncTermSize()
		if msg.session != nil {
			verdict := "FAIL"
			if msg.session.Passed {
				verdict = "PASS"
			}
			m.statusNotice = fmt.Sprintf("Exam submitted: %s (%d%%) — coach unlocked!", verdict, msg.session.TotalScorePercent)
		} else {
			m.statusNotice = "Exam submitted — coach unlocked!"
		}
		return m, nil

	case tea.PasteMsg:
		if m.mode == ModePanel && m.activeTab == TabAnswers && m.palette == nil && !m.modalHelp {
			m.statusNotice = m.answers.Paste(msg.Content)
			return m, nil
		}
		if m.mode == ModeTerminal && m.palette == nil && !m.modalHelp {
			return m.terminalPaste(msg.Content)
		}
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	if m.palette != nil && key != "ctrl+q" {
		id, closed := m.palette.Key(msg)
		if closed {
			m.palette = nil
		}
		switch id {
		case "":
			return m, nil
		case "brief":
			return m.openTab(TabBrief, ModePanel)
		default:
			return m.executeCommand(id)
		}
	}
	if (key == "f2" || (key == "/" && m.mode == ModeNormal)) && !m.modalHelp && m.mode != ModeCommand && m.activeTab != TabHints {
		return m.openPalette()
	}
	if m.activeTab == TabBrief && m.mode == ModeNormal && m.drawerOpen && !m.modalHelp {
		switch key {
		case "up":
			m.briefScroll = max(0, m.briefScroll-1)
			return m, nil
		case "down":
			m.briefScroll++
			return m, nil
		}
	}
	if m.activeTab == TabChecks && (m.mode == ModePanel || m.mode == ModeNormal) && (m.drawerOpen || m.modalOpen) && !m.modalHelp {
		switch key {
		case "up", "k":
			m.checkScroll = max(0, m.checkScroll-1)
			return m, nil
		case "down", "j":
			m.checkScroll++
			return m, nil
		}
	}

	if m.activeTab == TabHints && m.mode == ModePanel && (key == "ctrl+g" || !strings.HasPrefix(key, "ctrl+")) {
		return m.hintKey(key)
	}
	if m.cfg.Hooks != nil && key == "f7" {
		m.cfg.Hooks.Dismiss()
		m.statusNotice = "Suggestion dismissed"
		return m, nil
	}
	if key == "f8" && !m.modalHelp && m.mode != ModeCommand {
		if m.activeTab == TabDemo && m.mode == ModePanel && m.demo != nil {
			return m.demoKey(msg)
		}
		return m.openDemo("")
	}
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
	case "ctrl+g":
		return m.openHints()
	case "ctrl+b":
		return m.toggleBriefView()
	case "ctrl+a":
		return m.openTab(TabAnswers, ModePanel)
	case "ctrl+k":
		if m.activeTab == TabAnswers && m.mode == ModePanel && len(m.answers.answerFields) > 0 {
			if err := m.answers.Save(); err != nil {
				m.statusNotice = err.Error()
				return m, nil
			}
		}
		if !m.drawerOpen {
			m.modalOpen = true
			m.modalHelp = false
		}
		m.activeTab = TabChecks
		m.mode = ModeNormal
		m.syncTermSize()
		return m.triggerCheck()
	case "ctrl+t":
		if m.activeTab == TabCoach && m.mode == ModePanel && m.cfg.Terminal != nil {
			m.modalOpen = false
			m.mode = ModeTerminal
			m.activeTab = TabBrief
			return m, nil
		}
		return m.openCoach()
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
	m.modalHelp = false
	if !m.drawerOpen {
		// In Zen full-width mode, float the requested tab as a z-indexed modal
		// directly over the live terminal without resizing the PTY!
		m.modalOpen = true
	} else {
		m.modalOpen = false
	}
	if tab == TabAnswers {
		m.reloadAnswers()
	}
	m.activeTab = tab
	m.statusNotice = ""
	m.mode = targetMode
	m.syncTermSize()
	return m, nil
}

// openCoach opens the coach tab. During a strict exam it shows the exam's
// refusal there instead of a chat that cannot answer.
func (m Model) openCoach() (tea.Model, tea.Cmd) {
	m.coachLocked = m.examLock("coaching is")
	return m.openTab(TabCoach, ModePanel)
}

func (m Model) toggleBriefView() (tea.Model, tea.Cmd) {
	m.modalHelp = false
	if !m.drawerOpen {
		// Zen mode: toggle centered floating Brief modal over the live PTY!
		if m.modalOpen && m.activeTab == TabBrief {
			m.modalOpen = false
			m.statusNotice = "Floating brief closed"
			if m.cfg.Terminal != nil {
				m.mode = ModeTerminal
			} else {
				m.mode = ModeNormal
			}
			return m, nil
		}
		m.modalOpen = true
		m.activeTab = TabBrief
		m.mode = ModeNormal
		m.statusNotice = "Floating brief popped out (j/k scroll · Esc close · :split to dock)"
		return m, nil
	}
	if m.activeTab == TabBrief {
		m.drawerOpen = false
		m.modalOpen = false
		m.syncTermSize()
		m.statusNotice = "Zen full-width terminal (:brief floats over PTY)"
		if m.cfg.Terminal != nil {
			m.mode = ModeTerminal
		} else {
			m.mode = ModeNormal
		}
		return m, nil
	}
	m.activeTab = TabBrief
	m.mode = ModeNormal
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
	case "f6":
		if m.cfg.Hooks != nil && m.cfg.Hooks.State().Pending != "" {
			_ = m.cfg.Terminal.ScrollBottom()
			_, _ = m.cfg.Terminal.WriteInput([]byte("\x1b[17~"))
		}
		return m, nil
	case "shift+home":
		_ = m.cfg.Terminal.ScrollTop()
		return m, nil
	case "shift+end":
		_ = m.cfg.Terminal.ScrollBottom()
		return m, nil
	case "shift+pgup":
		_ = m.cfg.Terminal.ScrollDelta(-half)
		return m, nil
	case "shift+pgdown":
		_ = m.cfg.Terminal.ScrollDelta(half)
		return m, nil
	}

	return m.terminalText(EncodeKey(msg))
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
		if m.modalOpen {
			m.modalOpen = false
			m.modalHelp = false
			m.statusNotice = "Modal closed"
			if m.cfg.Terminal != nil {
				m.mode = ModeTerminal
			}
			return m, nil
		}
		if m.cfg.Terminal != nil {
			if key == "i" || key == "a" {
				_ = m.cfg.Terminal.ScrollBottom()
			}
			m.mode = ModeTerminal
		}
		return m, nil
	case "q":
		if m.modalOpen {
			m.modalOpen = false
			m.modalHelp = false
			m.statusNotice = "Modal closed"
			if m.cfg.Terminal != nil {
				m.mode = ModeTerminal
			}
			return m, nil
		}
		return m, nil
	case "z":
		m.modalOpen = false
		m.modalHelp = false
		m.drawerOpen = !m.drawerOpen
		m.syncTermSize()
		if m.drawerOpen {
			m.statusNotice = "Split drawer shown"
		} else {
			m.statusNotice = "Zen full-width terminal (:brief floats modal over PTY)"
		}
		return m, nil
	case "b":
		return m.toggleBriefView()
	case "y":
		return m.yankContext()
	case "A":
		return m.openTab(TabAnswers, ModePanel)
	case "c":
		return m.openCoach()
	case "K", "r":
		if !m.drawerOpen {
			m.modalOpen = true
			m.modalHelp = false
		}
		m.activeTab = TabChecks
		m.syncTermSize()
		return m.triggerCheck()
	case "h":
		if !m.drawerOpen && !m.modalOpen {
			m.drawerOpen = true
			m.syncTermSize()
		}
		if m.activeTab == TabAnswers || m.activeTab == TabCoach {
			m.mode = ModePanel
		}
		return m, nil
	case "l":
		m.modalOpen = false
		m.modalHelp = false
		if m.cfg.Terminal != nil {
			m.mode = ModeTerminal
		}
		return m, nil

	// Vim scrollback motions (scrolls floating modal if open, else libghostty-vt history!).
	case "k", "up":
		if m.modalOpen && !m.modalHelp {
			if m.activeTab == TabBrief && m.briefScroll > 0 {
				m.briefScroll--
			} else if m.activeTab == TabExam && m.examScroll > 0 {
				m.examScroll--
			}
		} else if m.cfg.Terminal != nil {
			_ = m.cfg.Terminal.ScrollDelta(-1)
		} else if m.briefScroll > 0 {
			m.briefScroll--
		}
		return m, nil
	case "j", "down":
		if m.modalOpen && !m.modalHelp {
			switch m.activeTab {
			case TabBrief:
				m.briefScroll++
			case TabExam:
				m.examScroll++
			}
		} else if m.cfg.Terminal != nil {
			_ = m.cfg.Terminal.ScrollDelta(1)
		} else {
			m.briefScroll++
		}
		return m, nil
	case "ctrl+u":
		if m.modalOpen && !m.modalHelp {
			switch m.activeTab {
			case TabBrief:
				m.briefScroll = max(0, m.briefScroll-half)
			case TabExam:
				m.examScroll = max(0, m.examScroll-half)
			}
		} else if m.cfg.Terminal != nil {
			_ = m.cfg.Terminal.ScrollDelta(-half)
		} else {
			m.briefScroll = max(0, m.briefScroll-half)
		}
		return m, nil
	case "ctrl+d":
		if m.modalOpen && !m.modalHelp {
			switch m.activeTab {
			case TabBrief:
				m.briefScroll += half
			case TabExam:
				m.examScroll += half
			}
		} else if m.cfg.Terminal != nil {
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
		} else if m.drawerOpen && m.activeTab == TabExam && m.examScroll > 0 {
			m.examScroll = max(0, m.examScroll-5)
		}
		return m, nil
	case "]":
		if m.drawerOpen && m.activeTab == TabBrief {
			m.briefScroll += 5
		} else if m.drawerOpen && m.activeTab == TabExam {
			m.examScroll += 5
		}
		return m, nil
	case ">":
		if m.hasActiveExam() {
			return m.triggerExamStep(+1)
		}
		return m, nil
	case "<":
		if m.hasActiveExam() {
			return m.triggerExamStep(-1)
		}
		return m, nil
	case "f":
		if m.hasActiveExam() {
			return m.toggleExamFlag(m.cfg.ExamSession.CurrentIndex)
		}
		return m, nil
	case "e":
		if m.cfg.ExamSession != nil || m.examScorecard != "" {
			return m.openTab(TabExam, ModeNormal)
		}
		return m, nil
	case "?":
		m.modalOpen = !m.modalOpen || !m.modalHelp
		m.modalHelp = m.modalOpen
		if m.modalOpen {
			m.statusNotice = "Help overlay shown (Esc or q to close)"
		}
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
			m.cmdInput = dropLastRune(m.cmdInput)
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

	case "hints", "hint":
		return m.openHints()
	case "brief", "b":
		return m.toggleBriefView()

	case "pop", "float":
		m.drawerOpen = false
		m.modalOpen = true
		m.modalHelp = false
		m.syncTermSize()
		m.mode = ModeNormal
		if m.activeTab == TabAnswers || m.activeTab == TabCoach {
			m.mode = ModePanel
		}
		m.statusNotice = "Floating panel over Zen terminal (Esc close · :split dock)"
		return m, nil

	case "yank", "y":
		m.mode = ModeNormal
		return m.yankContext()

	case "answers", "answer", "ans", "a":
		return m.openTab(TabAnswers, ModePanel)

	case "check", "checks", "k":
		m.modalHelp = false
		if !m.drawerOpen {
			m.modalOpen = true
		}
		m.activeTab = TabChecks
		m.mode = ModeNormal
		m.syncTermSize()
		return m.triggerCheck()

	case "coach", "tutor", "c":
		m.modalHelp = false
		if !m.drawerOpen {
			m.modalOpen = true
		}
		m.activeTab = TabCoach
		m.mode = ModePanel
		m.syncTermSize()
		m.statusNotice = ""
		m.coachLocked = m.examLock("coaching is")
		if rest != "" {
			return m.submitCoachQuestion(rest)
		}
		return m, nil

	case "zen", "hide", "close":
		m.drawerOpen = false
		m.modalOpen = false
		m.modalHelp = false
		m.syncTermSize()
		if m.cfg.Terminal != nil {
			m.mode = ModeTerminal
		} else {
			m.mode = ModeNormal
		}
		m.statusNotice = "Zen full-width terminal (:brief floats modal · :split docks drawer)"
		return m, nil

	case "split", "open", "show", "dock":
		m.drawerOpen = true
		m.modalOpen = false
		m.modalHelp = false
		m.syncTermSize()
		m.mode = ModeNormal
		m.statusNotice = "Split drawer docked"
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

	case "next", "n":
		m.mode = ModeNormal
		return m.triggerExamStep(+1)

	case "prev", "previous", "p":
		m.mode = ModeNormal
		return m.triggerExamStep(-1)

	case "goto", "go":
		m.mode = ModeNormal
		if !m.hasActiveExam() {
			m.statusNotice = "No active exam session (start with `gymctl exam start <exam-id> --cockpit`)"
			return m, nil
		}
		if rest == "" {
			m.statusNotice = fmt.Sprintf("Usage: :goto <1..%d>", len(m.cfg.ExamSession.Questions))
			return m, nil
		}
		n, err := strconv.Atoi(rest)
		if err != nil || n < 1 || n > len(m.cfg.ExamSession.Questions) {
			m.statusNotice = fmt.Sprintf("Invalid question %q (1..%d)", rest, len(m.cfg.ExamSession.Questions))
			return m, nil
		}
		return m.triggerExamSwitch(n - 1)

	case "flag", "f":
		m.mode = ModeNormal
		if !m.hasActiveExam() {
			m.statusNotice = "No active exam session"
			return m, nil
		}
		idx := m.cfg.ExamSession.CurrentIndex
		if rest != "" {
			n, err := strconv.Atoi(rest)
			if err != nil || n < 1 || n > len(m.cfg.ExamSession.Questions) {
				m.statusNotice = fmt.Sprintf("Invalid question %q (1..%d)", rest, len(m.cfg.ExamSession.Questions))
				return m, nil
			}
			idx = n - 1
		}
		return m.toggleExamFlag(idx)

	case "demo":
		m.mode = ModeNormal
		return m.openDemo(rest)
	case "timeline", "quiet":
		if !m.cfg.Observe {
			m.mode = ModeNormal
			m.statusNotice = "Start cockpit with --observe outside an exam"
			return m, nil
		}
		if verb == "quiet" {
			m.observation.quiet = !m.observation.quiet
			m.coaching.clear()
			if m.mode == ModeCommand {
				m.mode = ModeNormal
			}
			m.statusNotice = "Observation nudges enabled"
			if m.observation.quiet {
				m.statusNotice = "Observation nudges muted"
			}
			return m, nil
		}
		return m.openTab(TabTimeline, ModeNormal)

	case "status", "exam", "e":
		if m.cfg.ExamSession == nil && m.examScorecard == "" {
			m.mode = ModeNormal
			m.statusNotice = "No exam session active"
			return m, nil
		}
		return m.openTab(TabExam, ModeNormal)

	case "submit":
		m.mode = ModeNormal
		if !m.hasActiveExam() {
			m.statusNotice = "No active exam session to submit"
			return m, nil
		}
		m.statusNotice = fmt.Sprintf("Confirm grading all %d questions: type :submit! to finish exam", len(m.cfg.ExamSession.Questions))
		return m, nil

	case "submit!":
		m.mode = ModeNormal
		return m.triggerExamSubmit()

	case "help", "h":
		m.mode = ModeNormal
		m.modalOpen = true
		m.modalHelp = true
		m.statusNotice = "Help overlay shown (Esc or q to close)"
		return m, nil

	default:
		m.mode = ModeNormal
		m.statusNotice = fmt.Sprintf("Unknown command :%s (try :help)", verb)
		return m, nil
	}
}

// yankContext copies the most relevant path or output to the OS clipboard via
// Bubble Tea v2.3 native OSC 52 SetClipboard.
func (m Model) yankContext() (tea.Model, tea.Cmd) {
	var text, label string
	switch {
	case m.activeTab == TabCoach && (m.coachUI.LatestText() != "" || len(m.coachHistory) > 0):
		text = m.coachUI.LatestText()
		if text == "" {
			text = m.coachHistory[len(m.coachHistory)-1]
		}
		label = "latest coach message"
	case m.activeTab == TabChecks && m.checkSummary != nil && !m.checkSummary.GradedAtExamSubmit:
		var lines []string
		for _, c := range m.checkSummary.Checks {
			kind, reason := describeCheck(c)
			mark := map[checkOutcomeKind]string{checkFailed: "FAIL", checkPassed: "PASS", checkUngraded: "NOT GRADED"}[kind]
			lines = append(lines, strings.TrimSpace(fmt.Sprintf("[%s] %s %s", mark, c.Name, reason)))
		}
		text = strings.Join(lines, "\n")
		label = "check results"
	case m.cfg.Context != nil && len(m.cfg.Context.WorkspaceFiles) > 0:
		chosen := m.cfg.Context.WorkspaceFiles[0]
		for _, f := range m.cfg.Context.WorkspaceFiles {
			low := strings.ToLower(f)
			if strings.HasSuffix(low, ".pcap") || strings.HasSuffix(low, ".pcapng") || strings.HasSuffix(low, ".rw") {
				chosen = f
				break
			}
		}
		text = chosen
		label = chosen
	default:
		text = m.cfg.WorkDir
		label = m.cfg.WorkDir
	}
	if strings.TrimSpace(text) == "" {
		m.statusNotice = "Nothing to yank"
		return m, nil
	}
	m.statusNotice = "Yanked (OSC 52): " + trimRunes(label, 42)
	return m, tea.SetClipboard(text)
}

func (m Model) hasActiveExam() bool {
	return m.cfg.ExamSession != nil &&
		m.cfg.ExamSession.Status == internalexam.StatusActive &&
		len(m.cfg.ExamSession.Questions) > 0
}

func (m Model) currentQuestionElapsedSec() int64 {
	since := int64(time.Since(m.questionStartTime).Seconds())
	if since < 0 {
		since = 0
	}
	if m.hasActiveExam() && m.cfg.ExamSession.CurrentIndex >= 0 && m.cfg.ExamSession.CurrentIndex < len(m.cfg.ExamSession.Questions) {
		return m.cfg.ExamSession.Questions[m.cfg.ExamSession.CurrentIndex].ActiveSeconds + since
	}
	return since
}

func (m Model) effectiveTargetSec() int64 {
	if m.cfg.TargetSeconds > 0 {
		return m.cfg.TargetSeconds
	}
	if m.hasActiveExam() && m.cfg.ExamSession.DurationMinutes > 0 && len(m.cfg.ExamSession.Questions) > 0 {
		return int64(m.cfg.ExamSession.DurationMinutes*60) / int64(len(m.cfg.ExamSession.Questions))
	}
	return 0
}

func (m Model) triggerExamStep(delta int) (tea.Model, tea.Cmd) {
	if !m.hasActiveExam() {
		m.statusNotice = "No active exam session"
		return m, nil
	}
	n := len(m.cfg.ExamSession.Questions)
	target := (m.cfg.ExamSession.CurrentIndex + delta + n) % n
	return m.triggerExamSwitch(target)
}

func (m Model) triggerExamSwitch(targetIdx int) (tea.Model, tea.Cmd) {
	if !m.hasActiveExam() {
		m.statusNotice = "No active exam session"
		return m, nil
	}
	if m.cfg.SwitchExamQuestion == nil {
		m.statusNotice = "Exam hot-swap unavailable in this view"
		return m, nil
	}
	if m.examSwitching || m.examSubmitting {
		return m, nil
	}
	if targetIdx < 0 || targetIdx >= len(m.cfg.ExamSession.Questions) {
		return m, nil
	}
	// Save any unsaved inline answers before leaving this question.
	if m.cfg.SaveAnswers != nil && len(m.answers.answerFields) > 0 {
		if err := m.answers.Save(); err != nil {
			m.statusNotice = "Save failed: " + err.Error()
			return m, nil
		}
	}
	m.examSwitching = true
	m.statusNotice = fmt.Sprintf("Switching to Q%d/%d...", targetIdx+1, len(m.cfg.ExamSession.Questions))
	switchFn := m.cfg.SwitchExamQuestion
	cols, rows := m.termDimensions()
	return m, func() tea.Msg {
		payload, err := switchFn(context.Background(), targetIdx, cols, rows)
		return examSwitchMsg{payload: payload, err: err}
	}
}

func (m Model) toggleExamFlag(targetIdx int) (tea.Model, tea.Cmd) {
	if !m.hasActiveExam() || m.cfg.ToggleExamFlag == nil {
		m.statusNotice = "No active exam session"
		return m, nil
	}
	sess, notice, err := m.cfg.ToggleExamFlag(targetIdx)
	if err != nil {
		m.statusNotice = "flag error: " + err.Error()
		return m, nil
	}
	if sess != nil {
		m.cfg.ExamSession = sess
	}
	m.statusNotice = notice
	return m, nil
}

func (m Model) triggerExamSubmit() (tea.Model, tea.Cmd) {
	if !m.hasActiveExam() || m.cfg.SubmitExam == nil {
		m.statusNotice = "No active exam session"
		return m, nil
	}
	if m.examSubmitting || m.examSwitching {
		return m, nil
	}
	if m.cfg.SaveAnswers != nil && len(m.answers.answerFields) > 0 {
		if err := m.answers.Save(); err != nil {
			m.statusNotice = "Save failed: " + err.Error()
			return m, nil
		}
	}
	m.examSubmitting = true
	m.statusNotice = fmt.Sprintf("Grading all %d exam questions...", len(m.cfg.ExamSession.Questions))
	submitFn := m.cfg.SubmitExam
	return m, func() tea.Msg {
		sess, card, err := submitFn(context.Background())
		return examSubmitMsg{session: sess, scorecard: card, err: err}
	}
}

func (m Model) triggerCheck() (tea.Model, tea.Cmd) {
	if m.cfg.RunCheck == nil || m.checkRunning {
		return m, nil
	}
	m.checkRunning = true
	m.statusNotice = "Running checks..."
	fn := m.cfg.RunCheck
	elapsed := m.currentQuestionElapsedSec()
	return m, func() tea.Msg {
		sum, debrief, err := fn(context.Background(), elapsed)
		return checkResultMsg{summary: sum, debrief: debrief, err: err}
	}
}

func (m Model) submitCoachQuestion(q string) (tea.Model, tea.Cmd) {
	if IsAnswersCommand(q) {
		m.coachInput = ""
		return m.answerCommand(q)
	}
	if lock := m.examLock("coaching is"); lock != "" {
		m.coachLocked = lock
		m.statusNotice = "Coaching is locked until the exam ends"
		return m, nil
	}
	m.coachLocked = ""
	if q == "" || m.coachRunning || m.cfg.AskCoach == nil {
		return m, nil
	}
	escalate := false
	if strings.EqualFold(q, "/deeper") || strings.EqualFold(q, "/d") {
		escalate = true
		q = "I need the next coaching level based on my current terminal output and checks."
	}
	m.coachHistory = append(m.coachHistory, "you: "+q)
	m.coachUI.StartTurn(q)
	m.coachInput = ""
	m.coaching.clear()
	m.coachRunning = true
	var observations string
	if m.cfg.Observe {
		if m.cfg.ShareObservations {
			observations = m.observation.evidence()
		}
		m.observation.questions++
		m.observation.add(m.currentQuestionElapsedSec(), "coach requested")
	}
	askFn := m.cfg.AskCoach
	term := m.cfg.Terminal
	return m, func() tea.Msg {
		var snap *termemu.Snapshot
		if term != nil {
			if s, err := term.Snapshot(80); err == nil && s.Active {
				snap = &s
			}
		}
		reply, tier, err := askFn(context.Background(), q, snap, escalate, observations)
		return coachReplyMsg{reply: reply, tier: tier, err: err}
	}
}

func (m Model) handlePanelKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.activeTab == TabDemo && m.demo != nil {
		return m.demoKey(msg)
	}
	key := msg.String()
	if key == "esc" {
		if (m.activeTab == TabCoach || m.activeTab == TabAnswers) && m.cfg.Terminal != nil {
			m.modalOpen = false
			m.mode = ModeTerminal
			m.activeTab = TabBrief
			return m, nil
		}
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

	case TabExam:
		switch key {
		case "up", "k":
			if m.examScroll > 0 {
				m.examScroll--
			}
		case "down", "j":
			m.examScroll++
		}

	case TabAnswers:
		m.statusNotice = m.answerNotice(m.answers.Key(msg))
		return m, nil

	case TabChecks:
		if key == "enter" || key == "r" {
			return m.triggerCheck()
		}

	case TabCoach:
		if m.coachLocked != "" {
			// Nothing can be asked; Enter looks again in case the exam ended.
			if key == "enter" {
				m.coachLocked = m.examLock("coaching is")
			}
			return m, nil
		}
		switch key {
		case "ctrl+o":
			m.coachUI.ToggleThoughts()
			return m, nil
		case "up":
			m.coachUI.ScrollBy(3)
			return m, nil
		case "down":
			m.coachUI.ScrollBy(-3)
			return m, nil
		case "pgup":
			m.coachUI.PageBy(1)
			return m, nil
		case "pgdown":
			m.coachUI.PageBy(-1)
			return m, nil
		case "end":
			m.coachUI.Scroll = 0
			return m, nil
		case "backspace":
			if len(m.coachInput) > 0 {
				m.coachInput = dropLastRune(m.coachInput)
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
	cols := w - 2
	if m.drawerOpen {
		cols = w - m.leftPaneWidth() - 3
	}
	rows := h - 6
	if cols < 20 {
		cols = 20
	}
	if rows < 6 {
		rows = 6
	}
	return uint16(cols), uint16(rows)
}

func (m *Model) triggerVTDrama(state, msg string) {
	m.vtFlashState = state
	m.vtFlashTicks = 18
	m.vtToastState = state
	if strings.TrimSpace(msg) != "" {
		m.vtToast = msg
	}
	m.vtToastTicks = max(m.vtToastTicks, 74)
	switch state {
	case "pass":
		m.statusNotice = "✓ checks passed — nice work"
	case "fail":
		m.statusNotice = "✗ not quite — check the failed items"
	}
}

func (m *Model) applyVTEvent(ev termemu.Event) {
	switch ev.Kind {
	case termemu.EventProgress:
		switch ev.ProgressState {
		case "indeterminate":
			m.statusNotice = "running checks in terminal…"
		case "set":
			if ev.Progress >= 100 {
				m.triggerVTDrama("pass", "✓ checks passed")
			}
		case "error":
			m.triggerVTDrama("fail", "✗ checks failed")
		}
	case termemu.EventNotification:
		text := strings.TrimSpace(ev.Body)
		if strings.TrimSpace(ev.Title) != "" {
			if text != "" {
				text = strings.TrimSpace(ev.Title) + " · " + text
			} else {
				text = strings.TrimSpace(ev.Title)
			}
		}
		if text != "" {
			m.vtToast = text
			m.vtToastTicks = max(m.vtToastTicks, 80)
			if m.vtToastState == "" {
				m.vtToastState = "info"
			}
		}
	case termemu.EventBell:
		m.vtFlashState = "warn"
		m.vtFlashTicks = max(m.vtFlashTicks, 10)
	case termemu.EventCommandEnd:
		if m.cfg.Observe {
			m.observation.command(m.currentQuestionElapsedSec(), ev)
		}
	}
}

func (m Model) vtColors() (flash, toast string) {
	flash, toast = "240", "240"
	if m.vtFlashState == "pass" || m.vtToastState == "pass" {
		flash, toast = "82", "82"
	}
	if m.vtFlashState == "fail" || m.vtToastState == "fail" {
		flash, toast = "196", "196"
	}
	if m.vtFlashState == "warn" || m.vtToastState == "warn" {
		flash, toast = "220", "220"
	}
	if m.vtToastState == "info" && m.vtFlashState == "" {
		toast = "86"
	}
	// pulse between a bright and a dim tone while active
	if m.vtPhase%8 >= 4 {
		switch toast {
		case "82":
			toast = "46"
		case "196":
			toast = "203"
		case "220":
			toast = "214"
		case "86":
			toast = "45"
		}
	}
	switch flash {
	case "82":
		if m.vtPhase%6 >= 3 {
			flash = "78"
		}
	case "196":
		if m.vtPhase%6 >= 3 {
			flash = "203"
		}
	case "220":
		if m.vtPhase%6 >= 3 {
			flash = "214"
		}
	}
	return flash, toast
}

func (m Model) vtToastBox() (string, bool) {
	if m.vtToastTicks <= 0 || strings.TrimSpace(m.vtToast) == "" {
		return "", false
	}
	_, toastCol := m.vtColors()
	badgeText := "✦ NOTICE"
	switch m.vtToastState {
	case "pass":
		badgeText = "✓ PASS"
	case "fail":
		badgeText = "✗ FAIL"
	case "warn":
		badgeText = "▲ HEADS UP"
	}
	boxW := min(max(40, m.width*42/100), max(40, m.width-8))
	if boxW < 30 {
		boxW = 30
	}
	innerW := max(12, boxW-4)
	body := strings.Join(wrapLines(m.vtToast, innerW), "\n")
	badge := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("16")).Background(lipgloss.Color(toastCol)).Padding(0, 1).Render(badgeText)
	inner := badge + "\n" + lipgloss.NewStyle().Foreground(lipgloss.Color("252")).Render(body)
	box := lipgloss.NewStyle().
		Border(lipgloss.DoubleBorder()).
		BorderForeground(lipgloss.Color(toastCol)).
		Background(lipgloss.Color("235")).
		Padding(0, 1).
		Width(boxW).
		Render(inner)
	return box, true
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
	if m.vtFlashTicks > 0 {
		flashCol, _ := m.vtColors()
		rightBorderColor = lipgloss.Color(flashCol)
		if m.mode == ModeTerminal {
			leftBorderColor = lipgloss.Color("212")
		}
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
		rightW := w - leftW - 1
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

		body = lipgloss.JoinHorizontal(lipgloss.Top, leftPane, " ", rightPane)
	} else {
		rightPane := lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(rightBorderColor).
			Width(w).
			Height(bodyH).
			Render(rightContent)
		body = rightPane
	}

	footer := m.renderFooter(w)
	content := header + "\n" + body + "\n" + footer

	// Lip Gloss v2.1 Compositor: float a centered z-indexed modal directly over
	// the live terminal without resizing or reflowing the embedded PTY!
	if m.modalOpen {
		modalW := min(max(56, (w*68)/100), w-6)
		modalH := min(max(14, (h*72)/100), h-6)
		var modalInner string
		var modalTitle string
		if m.modalHelp {
			modalTitle = "gymctl cockpit — Vim & Exam Commands (Esc/q to close)"
			modalInner = m.renderHelpModal()
		} else {
			modalTitle = "Floating Drawer — Esc close · :split dock"
			modalInner = m.renderLeftPanel(modalW-6, modalH-4)
		}
		modalHeader := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("220")).Render(modalTitle) + "\n"
		modalBox := lipgloss.NewStyle().
			Border(lipgloss.DoubleBorder()).
			BorderForeground(lipgloss.Color("212")).
			Background(lipgloss.Color("235")).
			Width(modalW).
			Height(modalH).
			Padding(0, 1).
			Render(modalHeader + modalInner)

		mx := max(1, (w-modalW)/2)
		my := max(1, (h-modalH)/2)
		comp := lipgloss.NewCompositor(
			lipgloss.NewLayer(content).ID("base").Z(0),
			lipgloss.NewLayer(modalBox).ID("modal").X(mx).Y(my).Z(10),
		)
		content = comp.Render()
	}

	// Feedback toast from embedded VT hooks / checks (double-border, pulsing).
	if toastBox, ok := m.vtToastBox(); ok {
		tw := lipgloss.Width(toastBox)
		th := lipgloss.Height(toastBox)
		tx := max(1, w-tw-2)
		ty := max(2, h-th-2)
		comp := lipgloss.NewCompositor(
			lipgloss.NewLayer(content).ID("base").Z(0),
			lipgloss.NewLayer(toastBox).ID("vt-toast").X(tx).Y(ty).Z(20),
		)
		content = comp.Render()
	}

	if m.palette != nil {
		content = m.palette.Overlay(content, w, h)
	}
	v := tea.NewView(content)
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	title := "gymctl cockpit"
	if m.cfg.Exercise != nil {
		title = "gymctl cockpit: " + m.cfg.Exercise.Metadata.Name
	}
	v.WindowTitle = title

	// Bubble Tea v2.3 native terminal progress bar (OSC 9;4) & program status (OSC 7501).
	v.ProgressBar = m.buildProgressBar()
	v.ProgramStatus = m.buildProgramStatus(title)
	return v
}

func (m Model) buildProgressBar() *tea.ProgressBar {
	if m.checkRunning || m.coachRunning || m.examSubmitting || m.examSwitching {
		return tea.NewProgressBar(tea.ProgressBarIndeterminate, 0)
	}
	targetSec := m.effectiveTargetSec()
	if targetSec <= 0 {
		return nil
	}
	elapsedSec := m.currentQuestionElapsedSec()
	pct := int((elapsedSec * 100) / targetSec)
	if pct < 1 {
		pct = 1
	}
	if pct > 100 {
		pct = 100
	}
	switch {
	case elapsedSec > targetSec:
		return tea.NewProgressBar(tea.ProgressBarError, 100)
	case pct >= 75:
		return tea.NewProgressBar(tea.ProgressBarWarning, pct)
	default:
		return tea.NewProgressBar(tea.ProgressBarDefault, pct)
	}
}

func (m Model) buildProgramStatus(title string) *tea.ProgramStatus {
	switch {
	case m.checkRunning:
		return &tea.ProgramStatus{State: tea.ProgramStateWorking, App: "gymctl", Title: title, Message: "Running checks"}
	case m.coachRunning:
		return &tea.ProgramStatus{State: tea.ProgramStateWorking, App: "gymctl", Title: title, Message: "Socratic coach thinking"}
	case m.examSubmitting:
		return &tea.ProgramStatus{State: tea.ProgramStateWorking, App: "gymctl", Title: title, Message: "Grading exam"}
	case m.checkSummary != nil && m.checkSummary.AllPassed:
		return &tea.ProgramStatus{State: tea.ProgramStateDone, App: "gymctl", Title: title, Message: "All checks passed"}
	default:
		return &tea.ProgramStatus{State: tea.ProgramStateIdle, App: "gymctl", Title: title}
	}
}

func (m Model) renderHelpModal() string {
	lines := []string{
		"",
		"    F2                    Search commands",
		"  Modes:",
		"    Ctrl+\\ / Ctrl+Space   Toggle [TERMINAL] <-> [NORMAL]",
		"    i / a / Enter / Esc   Return to [TERMINAL] (or close floating modal)",
		"    :                     Open Vim [COMMAND] bar",
		"",
		"  Layout & Pop-Out Modals:",
		"    z / :zen              Full-width Zen terminal (no side drawer)",
		"    :hints / Ctrl+G       Preview hints and point costs",
		"    b / :brief / Ctrl+B   Toggle Brief (floats as modal in Zen mode!)",
		"    :pop                  Float active tab over full-width terminal",
		"    :split                Dock side-by-side split drawer",
		"    y / :yank             Copy artifact path / coach / check output (OSC 52)",
		"",
		"  Scrollback (libghostty-vt):",
		"    k/j · Ctrl+U/D · g/G  Line / half-page / top / bottom in Normal mode",
		"    Mouse Wheel / Shift+PgUp/Dn  Scroll directly inside Terminal mode",
		"",
		"  Exam Navigation (active exam session):",
		"    :next / :prev / </>   Hot-swap next / previous question workspace",
		"    :goto <n>             Jump to question N (1-based)",
		"    :flag [n] / f         Toggle ★ review flag",
		"    :status / e           Open Exam navigator & scorecard tab",
		"    :submit -> :submit!   Grade all questions & unlock coach",
	}
	return strings.Join(lines, "\n")
}

func (m Model) renderHeader(width int) string {
	title := "gymctl cockpit"
	if m.cfg.Exercise != nil {
		title = m.cfg.Exercise.Metadata.Name
	}

	elapsedSec := m.currentQuestionElapsedSec()
	targetSec := m.effectiveTargetSec()
	paceBadge := formatPaceBadge(elapsedSec, targetSec)

	clock := paceBadge
	if m.hasActiveExam() {
		q := m.cfg.ExamSession.Questions[m.cfg.ExamSession.CurrentIndex]
		flag := ""
		if q.Flagged {
			flag = " ★"
		}
		clock = fmt.Sprintf("EXAM %s · Q%d/%d%s · %s left  |  %s",
			strings.ToUpper(m.cfg.ExamSession.ExamID),
			q.Index,
			len(m.cfg.ExamSession.Questions),
			flag,
			m.cfg.ExamSession.Remaining(time.Now().UTC()),
			paceBadge,
		)
	}
	checkBadge := ""
	if m.checkSummary != nil && !m.checkSummary.GradedAtExamSubmit {
		checkBadge = fmt.Sprintf("  |  checks %d/%d", m.checkSummary.PassedCount, m.checkSummary.TotalCount)
	}
	scrollBadge := ""
	if m.cfg.Terminal != nil && m.cfg.Terminal.IsScrolledUp() {
		scrollBadge = "  |  [SCROLLBACK · Shift+End live]"
	}
	brand := selected.Render(" ◆ GYM ")
	right := clock + checkBadge + scrollBadge
	if !m.hasActiveExam() && width >= 96 && targetSec > 0 {
		right = meter(int(elapsedSec), int(targetSec), 16) + "  " + right
	}
	right = ansi.Truncate(right, width-lipgloss.Width(brand)-3, "…")
	room := width - lipgloss.Width(brand) - lipgloss.Width(right) - 3
	label := ansi.Truncate(title, room, "…")
	return brand + "  " + lipgloss.NewStyle().Bold(true).Render(label) + strings.Repeat(" ", room-lipgloss.Width(label)) + " " + right
}

func formatMMSS(sec int64) string {
	if sec < 0 {
		sec = 0
	}
	return fmt.Sprintf("%02d:%02d", sec/60, sec%60)
}

func formatPaceBadge(elapsedSec, targetSec int64) string {
	if targetSec <= 0 {
		return fmt.Sprintf("elapsed %s", formatMMSS(elapsedSec))
	}
	ratio := float64(elapsedSec) / float64(targetSec)
	label := fmt.Sprintf("pace %s/%s", formatMMSS(elapsedSec), formatMMSS(targetSec))
	switch {
	case ratio > 1.0:
		return lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("231")).Background(lipgloss.Color("160")).Render(" OVER " + formatMMSS(elapsedSec) + "/" + formatMMSS(targetSec) + " ")
	case ratio >= 0.75:
		return lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("226")).Render(label)
	default:
		return lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("120")).Render(label)
	}
}

func (m Model) renderLeftPanel(innerW, innerH int) string {
	tabLabels := []struct {
		t    Tab
		name string
	}{
		{TabBrief, "Assignment"},
		{TabAnswers, "Answers"},
		{TabChecks, "Checks"},
		{TabCoach, "Coach"},
		{TabHints, "Hints"},
	}
	if m.cfg.ExamSession != nil || m.examScorecard != "" {
		tabLabels = append(tabLabels, struct {
			t    Tab
			name string
		}{TabExam, "Exam"})
	}
	if m.activeTab == TabTimeline {
		tabLabels = []struct {
			t    Tab
			name string
		}{{TabTimeline, "Timeline · newest first"}}
	}
	if m.activeTab == TabDemo && m.demo != nil {
		tabLabels = []struct {
			t    Tab
			name string
		}{{TabDemo, "Jerry · " + m.demo.Skill}}
		if m.demoAssist != "" {
			tabLabels[0].name += " · " + m.demoAssist
		}
	}
	var tabs []string
	for _, tl := range tabLabels {
		if tl.t == m.activeTab {
			tabs = append(tabs, selected.Render(" "+tl.name+" "))
		} else if innerW >= 48 {
			tabs = append(tabs, muted.Render(tl.name))
		}
	}
	header := strings.Join(tabs, " ") + "\n" + muted.Render(strings.Repeat("─", innerW)) + "\n"

	var body string
	switch m.activeTab {
	case TabDemo:
		if m.demo != nil {
			body, _ = m.demo.RenderANSI(m.mode == ModePanel)
		}
	case TabExam:
		var raw string
		var lines []string
		if m.examScorecard != "" {
			lines = m.scorecard(innerW)
		} else if m.cfg.ExamSession != nil {
			var b strings.Builder
			s := m.cfg.ExamSession
			flagged := 0
			visited := 0
			for _, q := range s.Questions {
				if q.Flagged {
					flagged++
				}
				if q.Visited {
					visited++
				}
			}
			fmt.Fprintf(&b, "%s (%s mode)\n", s.ExamName, s.Mode)
			fmt.Fprintf(&b, "Visited: %d/%d · Flagged: %d · Pace target: %s/Q\n",
				visited, len(s.Questions), flagged, formatMMSS(m.effectiveTargetSec()))
			b.WriteString("Commands: :next :prev :goto <n> :flag [n] :submit!\n\n")
			for i, q := range s.Questions {
				cur := " "
				if i == s.CurrentIndex {
					cur = "▸"
				}
				vis := "○"
				if q.Visited {
					vis = "●"
				}
				flg := " "
				if q.Flagged {
					flg = "★"
				}
				sec := q.ActiveSeconds
				if i == s.CurrentIndex && s.Status == internalexam.StatusActive {
					sec = m.currentQuestionElapsedSec()
				}
				fmt.Fprintf(&b, "%s Q%-2d %s %s %-24s %s\n",
					cur, q.Index, vis, flg, trimRunes(q.Exercise, 24), formatMMSS(sec))
			}
			raw = b.String()
		} else {
			raw = "No exam session active."
		}
		if lines == nil {
			lines = wrapLines(raw, innerW)
		}
		start := m.examScroll
		if start >= len(lines) {
			start = max(0, len(lines)-1)
		}
		end := min(len(lines), start+max(4, innerH-3))
		body = strings.Join(lines[start:end], "\n")

	case TabBrief:
		lines := m.brief(innerW)
		n := max(1, innerH-2)
		if len(lines) > n {
			n--
		}
		start := min(m.briefScroll, max(0, len(lines)-n))
		body = strings.Join(lines[start:min(len(lines), start+n)], "\n")
		if len(lines) > n {
			body += muted.Render(fmt.Sprintf("\n↕  %d–%d / %d", start+1, start+n, len(lines)))
		}
	case TabTimeline:
		body = m.renderTimeline(innerW, innerH-2)
	case TabHints:
		body = m.renderHints(innerW, innerH-2)
	case TabAnswers:
		body = m.answers.View(innerW, innerH-2, m.mode == ModePanel)
	case TabChecks:
		if m.checkRunning {
			body = "Running checks..."
		} else if m.checkLocked != "" {
			body = lockedPanel(m.checkLocked, innerW)
		} else if m.checkErr != nil {
			body = ansi.Wrap("Check error: "+m.checkErr.Error(), innerW, "")
		} else if m.checkSummary == nil {
			body = "Run :check (or Ctrl+K) to grade."
		} else if m.checkSummary.GradedAtExamSubmit {
			// Neither a pass nor a failure: no mark, no count, no colour of either.
			note := m.checkSummary.Note
			if note == "" {
				note = "Saved; graded when the exam is submitted."
			}
			body = neutral.Render("SAVED · NOT GRADED YET") + "\n\n" + ansi.Wrap(note, innerW, "")
		} else {
			var b strings.Builder
			verdict := amber.Render("TRY AGAIN")
			if m.checkSummary.AllPassed {
				verdict = accent.Render("PASSED")
			} else if onlyUngraded(m.checkSummary) {
				verdict = amber.Render("COULD NOT GRADE")
			} else if m.checkSummary.NothingToGrade {
				verdict = amber.Render("NOTHING TO GRADE YET")
			}
			fmt.Fprintf(&b, "%s   %d/%d checks\n%s\n", verdict, m.checkSummary.PassedCount, m.checkSummary.TotalCount, meter(m.checkSummary.PassedCount, m.checkSummary.TotalCount, innerW))
			if m.checkDebrief != "" {
				fmt.Fprintln(&b, m.checkDebrief)
			}
			for _, c := range m.checkSummary.Checks {
				kind, reason := describeCheck(c)
				mark := amber.Render("✗")
				switch kind {
				case checkPassed:
					mark = accent.Render("✓")
				case checkUngraded:
					mark = amber.Render("!")
				}
				if reason != "" {
					fmt.Fprintf(&b, "%s  %s — %s\n", mark, c.Name, reason)
				} else {
					fmt.Fprintf(&b, "%s  %s\n", mark, c.Name)
				}
			}
			lines := strings.Split(ansi.Wrap(strings.TrimRight(b.String(), "\n"), innerW, ""), "\n")
			height := max(1, innerH-3)
			start := min(m.checkScroll, max(0, len(lines)-height))
			body = strings.Join(lines[start:min(len(lines), start+height)], "\n")
			if len(lines) > height {
				body += "\n↑/↓ scroll checks"
			}
		}

	case TabCoach:
		if m.coachLocked != "" {
			body = lockedPanel(m.coachLocked, innerW)
		} else {
			body = m.coachUI.ViewSize(innerW, max(4, innerH-4)) + "\n" + muted.Render(strings.Repeat("─", innerW)) + "\n" + accent.Render("› ") + tail(m.coachInput+"▏", innerW-2)
		}
	}

	return header + body
}

// scorecard is the submitted exam's report as the panel shows it. The report
// is Markdown: rendered, its headings and tables read as such instead of as
// rows of asterisks and pipes.
func (m Model) scorecard(width int) []string {
	if lines, ok := m.scorecardLines[width]; ok {
		return lines
	}
	lines := strings.Split(ui.Markdown(m.examScorecard, width), "\n")
	if m.scorecardLines != nil {
		m.scorecardLines[width] = lines
	}
	return lines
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
		help = "/answers or Ctrl+A   Ctrl+K Check   Ctrl+B Brief   F2 Commands   Ctrl+Q Quit"
		if !m.cfg.StrictLocked {
			help = "/tutor or Ctrl+T   " + help
		}
		if pending := m.shellShortcut.Pending(); pending != "" {
			help = tail(pending+"▏", width-lipgloss.Width(modeBadge))
		}
	case ModeNormal:
		modeBadge = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("220")).Render(" [NORMAL] ")
		if m.hasActiveExam() {
			help = ":next :prev :goto :flag :status :submit! :brief :answers :zen :q  ·  </> Nav  ·  f Flag  ·  i Term"
		} else {
			help = "F2 Commands   i Terminal   ↑↓ Brief   j/k History   z Zen   : Command   ? Help   q Quit"
		}
	case ModePanel:
		modeBadge = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("212")).Render(" [PANEL] ")
		help = "Esc Normal  ·  Ctrl+\\ Normal  ·  Ctrl+K Check  ·  Ctrl+Q Quit"
	}

	if m.mode == ModeNormal && m.activeTab == TabChecks {
		help = "↑↓ Review   r Recheck   i Terminal   Ctrl+B Brief   Ctrl+Q Quit"
		if m.checkLocked != "" || m.checkSummary != nil && m.checkSummary.GradedAtExamSubmit {
			help = "i Terminal   Ctrl+A Answers   Ctrl+B Brief   Ctrl+Q Quit"
		}
	}
	if m.mode == ModePanel {
		switch m.activeTab {
		case TabAnswers:
			help = "Tab Next   Enter Save   Ctrl+K Grade   Esc Back"
			if m.cfg.StrictLocked {
				help = "Tab Next   Enter Save   Esc Back   ·   graded when the exam is submitted"
			}
		case TabHints:
			help = "↑↓ Read   Esc Back   Ctrl+Q Quit"
			if m.hints.locked != "" {
				help = "Esc Back   Ctrl+Q Quit"
			}
		case TabCoach:
			help = "Enter Ask   ↑↓ Scroll   Ctrl+O Details   Esc Normal"
			if m.cfg.Terminal != nil {
				help = "Enter Ask   Esc Terminal   ↑↓ Scroll   Ctrl+O Details"
			}
			if m.coachLocked != "" {
				help = "Esc Back   Ctrl+Q Quit"
			}
		}
	}
	if m.cfg.AutoCoach {
		if m.coaching.cue != "" {
			help = "Jerry · " + m.coaching.cue + "  F2 Timeline"
		} else if m.observation.quiet {
			help = "Jerry muted · " + help
		} else {
			help = "Jerry on · " + help
		}
	} else if m.cfg.Observe && m.activeTab != TabTimeline && !m.observation.quiet && m.observation.streak >= 3 && m.mode == ModeTerminal {
		help = "Repeated nonzero exits · F2 Timeline   " + help
	}
	if m.statusNotice != "" && m.coaching.cue == "" && m.shellShortcut.Pending() == "" {
		help = m.statusNotice + "   ·   " + help
	}
	if m.cfg.Hooks != nil {
		if pending := m.cfg.Hooks.State().Pending; pending != "" {
			help = "F6 Load in empty Bash · F7 Dismiss · " + pending
		} else {
			help = "Agent hooks · " + help
		}
	}
	if m.demo != nil {
		if m.activeTab == TabDemo && m.mode == ModePanel {
			help = "Enter Step · F8 Exercise · F9 Delete demo · Shift+PgUp Scroll"
		} else {
			help = "F8 Jerry’s demo · " + help
		}
	}
	return modeBadge + muted.Render(ansi.Truncate(help, width-lipgloss.Width(modeBadge), "…"))
}

func dropLastRune(s string) string {
	_, size := utf8.DecodeLastRuneInString(s)
	return s[:len(s)-size]
}

// trimRunes shortens s to at most maxLen characters, never inside one.
func trimRunes(s string, maxLen int) string {
	r := []rune(s)
	if len(r) <= maxLen {
		return s
	}
	if maxLen <= 1 {
		return string(r[:max(0, maxLen)])
	}
	return string(r[:maxLen-1]) + "…"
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

// EncodeKey translates a Bubble Tea key press into terminal input.
func EncodeKey(msg tea.KeyPressMsg) []byte {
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
	case "shift+tab":
		return []byte("\x1b[Z")
	case "insert":
		return []byte("\x1b[2~")
	}
	if msg.Text != "" {
		return []byte(msg.Text)
	}
	return encodeModifiedKey(msg.Key())
}

// functionKeys are the sequences xterm sends for F1 to F12.
var functionKeys = map[rune]string{
	tea.KeyF1: "\x1bOP", tea.KeyF2: "\x1bOQ", tea.KeyF3: "\x1bOR", tea.KeyF4: "\x1bOS",
	tea.KeyF5: "\x1b[15~", tea.KeyF6: "\x1b[17~", tea.KeyF7: "\x1b[18~", tea.KeyF8: "\x1b[19~",
	tea.KeyF9: "\x1b[20~", tea.KeyF10: "\x1b[21~", tea.KeyF11: "\x1b[23~", tea.KeyF12: "\x1b[24~",
}

// cursorKeys are the final bytes of the arrow, Home and End sequences.
var cursorKeys = map[rune]byte{
	tea.KeyUp: 'A', tea.KeyDown: 'B', tea.KeyRight: 'C', tea.KeyLeft: 'D', tea.KeyHome: 'H', tea.KeyEnd: 'F',
}

// encodeModifiedKey covers the keys a shell and its editors rely on that
// carry no text: Ctrl with a letter (Ctrl+E, Ctrl+X, Ctrl+O), Alt with a
// character (Alt+B, Alt+.), function keys and arrows held with a modifier.
// The cockpit takes its own shortcuts before a key reaches here.
func encodeModifiedKey(key tea.Key) []byte {
	ctrl, alt, shift := key.Mod&tea.ModCtrl != 0, key.Mod&tea.ModAlt != 0, key.Mod&tea.ModShift != 0
	if key.Mod&^(tea.ModCtrl|tea.ModAlt|tea.ModShift) != 0 {
		return nil
	}
	if seq, ok := functionKeys[key.Code]; ok && key.Mod == 0 {
		return []byte(seq)
	}
	if final, ok := cursorKeys[key.Code]; ok && key.Mod != 0 {
		// xterm: 1 + shift(1) + alt(2) + ctrl(4).
		mod := 1
		if shift {
			mod++
		}
		if alt {
			mod += 2
		}
		if ctrl {
			mod += 4
		}
		return fmt.Appendf(nil, "\x1b[1;%d%c", mod, final)
	}
	var raw []byte
	switch {
	case alt && !ctrl && key.Code == tea.KeyBackspace:
		raw = []byte{0x7f}
	case ctrl && !shift:
		b, ok := controlByte(key.Code)
		if !ok {
			return nil
		}
		raw = []byte{b}
	case alt && !ctrl && key.Code >= ' ' && key.Code < utf8.RuneSelf:
		c := key.Code
		if key.ShiftedCode != 0 && shift {
			c = key.ShiftedCode
		}
		raw = []byte(string(c))
	default:
		return nil
	}
	if alt {
		raw = append([]byte{0x1b}, raw...)
	}
	return raw
}

// controlByte is the C0 control character a terminal sends for Ctrl held
// with the key.
func controlByte(code rune) (byte, bool) {
	switch {
	case code >= 'a' && code <= 'z':
		return byte(code-'a') + 1, true
	case code >= '[' && code <= '_':
		return byte(code-'[') + 0x1b, true
	case code == '@' || code == ' ':
		return 0, true
	case code == '?':
		return 0x7f, true
	}
	return 0, false
}

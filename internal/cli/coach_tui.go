package cli

import (
	"context"
	"fmt"
	"strings"
	"time"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/anim"
	"bloomfx.dev/bloom/fx"
	"bloomfx.dev/bloom/on"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/spf13/cobra"

	"gymctl/internal/agent"
	"gymctl/internal/coachui"
	"gymctl/internal/cockpit"
	"gymctl/internal/mcpserver"
	"gymctl/internal/termemu"
	"gymctl/internal/ui"
)

type coachTUITickMsg struct{}

// coachShareProbeFrames is how many 70ms frames pass between two looks at
// who serves the terminal snapshot (about three seconds).
const coachShareProbeFrames = 43

type coachTUIReplyMsg struct {
	reply string
	tier  int
	err   error
}
type coachTUICheckMsg struct {
	passed int
	total  int
	err    error
}
type coachUIHelpMsg struct{}

// coachTUISettingsMsg reports the coach a question is about to run with.
type coachTUISettingsMsg struct{ res coachResolution }
type coachUIScrollMsg struct{ dy int }

type coachTUIModel struct {
	answers               *cockpit.AnswerEditor
	showAnswers, checking bool
	shortcut              cockpit.ShellShortcut
	brief                 string
	briefLines            []string
	briefOffset           int
	hideBrief             bool
	term                  termemu.Terminal
	// shell hands the open terminal to the snapshot bridge; share says who
	// can read its screen.
	shell *coachShell
	share *coachShare
	// probeShare re-reads which surface readers currently see, so the
	// footer follows a cockpit that starts or exits while the deck is open.
	probeShare          tea.Cmd
	inTerminal, opening bool
	openTerminal        tea.Cmd
	packet              coachPacket
	deck                coachui.Model
	input               string
	width               int
	height              int
	frame               int
	running             bool
	tier                int
	solved              bool
	title               string
	name                string
	backendID           string
	status              string
	// settingsWarn is set while the last valid coach stands in for invalid files.
	settingsWarn bool

	ask      func(question string, packet coachPacket) (string, int, error)
	escalate func() int
	reset    func() int
	check    func() (int, int, error)

	ui           *bloom.Root
	focus        *bloom.Focus
	phase        *anim.Sequence
	helpPresence *anim.Presence
	toast        *anim.Presence
	helpOpen     bool
	toastText    string
}

var (
	coachBrandStyle = lipgloss.NewStyle().Bold(true)
	coachAmberStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("220"))
	coachCyanStyle  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("86"))
	coachDimStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	coachTextStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("252"))
	coachGreenStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("82"))
	coachInputStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("220")).
			Background(lipgloss.Color("235")).
			Padding(0, 1)
	coachKeyStyle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("220")).Background(lipgloss.Color("237")).Padding(0, 1)
	coachToastStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("86")).
			Background(lipgloss.Color("235")).
			Padding(0, 1)
	coachHelpStyle = lipgloss.NewStyle().
			Border(lipgloss.DoubleBorder()).
			BorderForeground(lipgloss.Color("86")).
			Background(lipgloss.Color("235")).
			Padding(1, 2)
)

func coachTUITick() tea.Cmd {
	return tea.Tick(70*time.Millisecond, func(time.Time) tea.Msg { return coachTUITickMsg{} })
}

func (m coachTUIModel) Init() tea.Cmd {
	cmds := []tea.Cmd{coachTUITick()}
	if m.opening {
		cmds = append(cmds, m.openTerminal)
	}
	if m.ui != nil {
		cmds = append(cmds, m.ui.Init())
	}
	if m.phase != nil {
		cmds = append(cmds, m.phase.Loop())
	}
	return tea.Batch(cmds...)
}

func (m coachTUIModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd
	if m.ui != nil {
		cmds = append(cmds, m.ui.Update(msg))
	}
	var anims []anim.Animation
	if m.phase != nil {
		anims = append(anims, m.phase)
	}
	if m.helpPresence != nil {
		anims = append(anims, m.helpPresence)
	}
	if m.toast != nil {
		anims = append(anims, m.toast)
	}
	if len(anims) > 0 {
		cmds = append(cmds, anim.Update(msg, anims...))
	}
	next, cmd := m.updateModel(msg)
	if cmd != nil {
		cmds = append(cmds, cmd)
	}
	if nextModel, ok := next.(coachTUIModel); ok && nextModel.status != "" && nextModel.status != m.status {
		if toastCmd := nextModel.notify(nextModel.status); toastCmd != nil {
			cmds = append(cmds, toastCmd)
		}
		next = nextModel
	}
	return next, tea.Batch(cmds...)
}

func (m *coachTUIModel) notify(text string) tea.Cmd {
	m.toastText = text
	if m.toast == nil {
		return nil
	}
	return m.toast.ShowFor(3 * time.Second)
}

func (m *coachTUIModel) showHelp() tea.Cmd {
	m.helpOpen = true
	if m.helpPresence == nil {
		return nil
	}
	return m.helpPresence.Show()
}

func (m *coachTUIModel) hideHelp() tea.Cmd {
	m.helpOpen = false
	if m.helpPresence == nil {
		return nil
	}
	return m.helpPresence.Hide()
}

func (m coachTUIModel) updateModel(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		if m.width != msg.Width && m.brief != "" {
			m.briefLines = strings.Split(ui.Markdown(m.brief, max(10, msg.Width-6)), "\n")
			m.briefOffset = 0
		}
		m.width, m.height = msg.Width, msg.Height
		m.briefOffset = min(m.briefOffset, max(0, len(m.briefLines)-max(1, m.cardHeight()-2)))
		m.resizeTerminal()
		return m, nil
	case coachTerminalReady:
		m.opening = false
		m.shortcut = cockpit.ShellShortcut{}
		if msg.err != nil {
			m.status = "Terminal: " + msg.err.Error()
			return m, nil
		}
		m.term, m.packet, m.inTerminal, m.status = msg.term, msg.packet, true, ""
		m.shell.set(msg.term)
		m.resizeTerminal()
		return m, nil
	case tea.PasteMsg:
		if m.opening {
			return m, nil
		}
		if m.showAnswers {
			m.status = m.answers.Paste(msg.Content)
		} else if m.inTerminal {
			return m.terminalPaste(msg.Content)
		} else if !m.helpOpen {
			m.input += strings.Join(strings.Fields(msg.Content), " ")
		}
		return m, nil
	case coachTUITickMsg:
		if m.term != nil {
			select {
			case <-m.term.Done():
				m.term.Close()
				m.shell.set(nil)
				m.term, m.inTerminal, m.status = nil, false, "Shell exited · F4 to reopen"
			default:
			}
		}
		m.frame++
		m.deck.Step()
		if m.probeShare != nil && m.frame%coachShareProbeFrames == 0 {
			return m, tea.Batch(coachTUITick(), m.probeShare)
		}
		return m, coachTUITick()
	case coachui.EventMsg:
		m.deck.ApplyEvent(msg.Event)
		return m, nil
	case coachUIScrollMsg:
		m.deck.ScrollBy(msg.dy)
		return m, nil
	case coachUIHelpMsg:
		if m.helpOpen {
			return m, m.hideHelp()
		}
		return m, m.showHelp()
	case tea.MouseWheelMsg:
		if m.inTerminal {
			var delta int
			switch msg.Button {
			case tea.MouseWheelUp:
				delta = -3
			case tea.MouseWheelDown:
				delta = 3
			default:
				return m, nil
			}
			if h := m.cardHeight(); h > 0 && msg.Y <= h {
				m.briefOffset = max(0, min(m.briefOffset+delta, len(m.briefLines)-(h-2)))
			} else {
				_ = m.term.ScrollDelta(delta)
			}
			return m, nil
		}
		switch msg.Button {
		case tea.MouseWheelUp:
			m.deck.ScrollBy(3)
		case tea.MouseWheelDown:
			m.deck.ScrollBy(-3)
		}
		return m, nil
	case coachTUISettingsMsg:
		m.applySettings(msg.res)
		return m, nil
	case coachTUIReplyMsg:
		m.running = false
		if refusal, ok := examRefusal(msg.err); ok {
			// The exam's rule, said plainly: not a failed turn.
			m.deck.FinishTurn("", msg.tier, nil)
			m.deck.PushNotice(refusal)
			m.status = refusal
			return m, nil
		}
		m.deck.FinishTurn(msg.reply, msg.tier, msg.err)
		if msg.tier > 0 {
			m.tier = msg.tier
		}
		if msg.err != nil {
			m.status = "coach error: " + msg.err.Error()
		} else {
			m.status = ""
		}
		return m, nil
	case coachTUICheckMsg:
		m.checking = false
		if refusal, ok := examRefusal(msg.err); ok {
			// A strict exam saves the work or locks the check. Neither is
			// an error, and neither is a result.
			m.status = refusal
			m.deck.PushNotice(refusal)
		} else if msg.err != nil {
			m.status = "check error: " + msg.err.Error()
		} else {
			m.status = fmt.Sprintf("Checks: %d/%d passing", msg.passed, msg.total)
			m.deck.PushNotice(fmt.Sprintf("check run · %d/%d passing", msg.passed, msg.total))
		}
		return m, nil
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m coachTUIModel) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	if m.opening && key != "ctrl+q" && key != "ctrl+c" {
		return m, nil
	}
	if m.showAnswers {
		return m.answerKey(msg)
	}
	if !m.helpOpen && key == "ctrl+k" {
		return m.runCheck()
	}
	if !m.helpOpen && key == "ctrl+a" {
		return m.answerCommand("/answers")
	}
	if m.helpOpen {
		switch key {
		case "ctrl+c", "ctrl+q":
			return m, tea.Quit
		case "?", "esc", "q":
			return m, m.hideHelp()
		}
		return m, nil
	}
	switch key {
	case "esc":
		if m.term != nil && !m.inTerminal {
			return m.toggleTerminal()
		}
	case "ctrl+space", "ctrl+@", "ctrl+\\", "f4":
		return m.toggleTerminal()
	}
	if m.inTerminal {
		return m.terminalKey(msg)
	}
	switch key {
	case "?":
		if m.input != "" {
			m.input += "?"
			return m, nil
		}
		return m, m.showHelp()
	case "f1":
		return m, m.showHelp()
	case "ctrl+c", "ctrl+q":
		return m, tea.Quit
	case "ctrl+o":
		m.deck.ToggleThoughts()
		return m, nil
	case "up":
		m.deck.ScrollBy(3)
		return m, nil
	case "down":
		m.deck.ScrollBy(-3)
		return m, nil
	case "pgup":
		m.deck.PageBy(1)
		return m, nil
	case "pgdown":
		m.deck.PageBy(-1)
		return m, nil
	case "end":
		m.deck.Scroll = 0
		return m, nil
	case "backspace":
		r := []rune(m.input)
		if len(r) > 0 {
			m.input = string(r[:len(r)-1])
		}
		return m, nil
	case "space":
		m.input += " "
		return m, nil
	case "enter":
		return m.submit()
	}
	if msg.Text != "" {
		m.input += msg.Text
	}
	return m, nil
}

func (m coachTUIModel) submit() (tea.Model, tea.Cmd) {
	q := strings.TrimSpace(m.input)
	if q == "" {
		return m, nil
	}
	if cockpit.IsAnswersCommand(q) {
		m.input = ""
		return m.answerCommand(q)
	}
	lower := strings.ToLower(q)
	switch lower {
	case "/quit", "/exit", "quit", "exit":
		return m, tea.Quit
	case "/deeper", "/d":
		m.input = ""
		m.tier = m.escalate()
		m.status = fmt.Sprintf("Escalated to Socratic L%d", m.tier)
		return m, nil
	case "/reset":
		m.input = ""
		m.tier = m.reset()
		m.status = "Reset coaching tier to L1"
		return m, nil
	case "/check":
		m.input = ""
		return m.runCheck()
	case "/help", "/?":
		m.input = ""
		return m, m.showHelp()
	}
	if m.running {
		m.status = "Still streaming — wait for the coach or press Ctrl+C to quit"
		return m, nil
	}
	m.input = ""
	m.deck.StartTurn(q)
	m.running = true
	m.status = ""
	fn := m.ask
	return m, func() tea.Msg {
		reply, tier, err := fn(q, m.packet)
		return coachTUIReplyMsg{reply: reply, tier: tier, err: err}
	}
}

// applySettings updates the header label and shows any warning, recovery or
// switch both as a toast and as a notice on the running turn.
func (m *coachTUIModel) applySettings(res coachResolution) {
	m.backendID = res.Label()
	m.settingsWarn = res.Warning != nil
	text, detail, severity := coachResolutionNotice(res)
	if text == "" {
		return
	}
	if severity == "warning" {
		m.status = "⚠ " + text
	} else {
		m.status = "↻ " + text
	}
	m.deck.ApplyEvent(agent.Event{Kind: agent.EventNotice, Severity: severity, Text: text, Detail: detail})
}

func coachGradient(text string, frame int) string {
	runes := []rune(text)
	if len(runes) == 0 {
		return ""
	}
	palette := lipgloss.Blend1D(max(4, len(runes)), lipgloss.Color("86"), lipgloss.Color("177"), lipgloss.Color("82"))
	if len(palette) == 0 {
		return coachBrandStyle.Render(text)
	}
	offset := frame / 6
	var b strings.Builder
	for i, r := range runes {
		c := palette[(i+offset)%len(palette)]
		b.WriteString(lipgloss.NewStyle().Bold(true).Foreground(c).Render(string(r)))
	}
	return b.String()
}

func (m coachTUIModel) phaseFloat() float64 {
	if m.phase == nil {
		return 0
	}
	return m.phase.Float()
}

func (m coachTUIModel) headerNode() bloom.Child {
	mode := fmt.Sprintf("Socratic L%d", m.tier)
	if m.solved {
		mode = "Post-Solve Debrief"
	}
	brand := coachGradient("◆ GYMCTL COACH", m.frame)
	status := ""
	if m.running {
		status = "  " + coachAmberStyle.Render(spinnerFrame(m.frame)+" ACP LIVE")
	} else {
		status = "  " + coachGreenStyle.Render("ready")
	}
	if m.settingsWarn {
		status += "  " + coachAmberStyle.Render("⚠ last valid coach")
	}
	label := ""
	if m.title != "" {
		label = trimPlainText(m.title, 44) + "  ·  "
	}
	return bloom.Box(lipgloss.NewStyle().Padding(0, 1), bloom.Row(
		bloom.Auto(bloom.Text(brand).Truncate()),
		bloom.Space(),
		bloom.Auto(bloom.Text(coachDimStyle.Render(label+mode+" · "+m.backendID)+status).Style(lipgloss.NewStyle().Padding(0, 1)).Truncate()),
	))
}

func (m coachTUIModel) keyChip(key, label string, clickable bool) bloom.Child {
	chip := bloom.Text(key).Style(coachKeyStyle)
	if clickable {
		chip = chip.On(on.Click(on.Msg(coachUIHelpMsg{})))
	}
	return bloom.Row(
		bloom.Auto(chip),
		bloom.Auto(bloom.Text(" "+label).Style(coachDimStyle).Truncate()),
	)
}

func (m coachTUIModel) footerNode() bloom.Child {
	chips := []bloom.Child{
		m.keyChip("enter", "send", false),
		m.keyChip("F4", "terminal", false),
		m.keyChip("ctrl+o", "thoughts", false),
		m.keyChip("↑↓/pg", "scroll", false),
		m.keyChip("/deeper", "escalate", false),
		m.keyChip("/check", "checks", false),
		m.keyChip("/reset", "tier", false),
		m.keyChip("?", "help", true),
	}
	status := m.status
	if status == "" {
		status = "ACP stream → plans · thoughts · tool cards · markdown · gym_ui components"
		if note := m.share.state().label(); note != "" {
			status = note + "  ·  " + status
		}
	}
	row := bloom.Wrap(append([]bloom.Child{bloom.Text(" ")}, chips...)...).Gap(2, 0)
	return bloom.Column(
		bloom.Box(lipgloss.NewStyle().Padding(0, 1), row),
		bloom.Text("  "+trimPlainText(status, max(24, m.width-4))).Style(coachDimStyle).Truncate(),
	)
}

func (m coachTUIModel) deckNode() bloom.Child {
	return bloom.LayoutFunc(func(ctx bloom.Context) bloom.Child {
		w := ctx.Width()
		h := ctx.Height()
		if w < 20 {
			w = 20
		}
		if h < 4 {
			h = 4
		}
		lines := m.packet.lines(w-2, h-4)
		for i := range lines {
			lines[i] = "  " + lines[i]
		}
		lines = append(lines, m.deck.ViewSize(w, h-len(lines)))
		return bloom.Text(strings.Join(lines, "\n")).NoWrap()
	})
}

func (m coachTUIModel) inputNode() bloom.Child {
	input := ansi.TruncateLeft(m.input, max(0, lipgloss.Width(m.input)-max(1, m.width-14)), "")
	line := coachAmberStyle.Render("you › ") + coachTextStyle.Render(input+"▏")
	box := bloom.Box(coachInputStyle, bloom.Text(line).NoWrap().
		Style(lipgloss.NewStyle().Background(lipgloss.Color("235"))))
	if m.running {
		box = box.Edge(bloom.Top, bloom.End, bloom.Text(" streaming ").Style(coachAmberStyle)).
			BorderFx(m.phaseFloat(), fx.Comet{Color: lipgloss.Color("220"), Length: 10})
	} else {
		box = box.Edge(bloom.Top, bloom.End, bloom.Text(" enter send ").Style(coachDimStyle))
	}
	return box
}

func (m coachTUIModel) layout() bloom.Child {
	base := bloom.Column(
		bloom.Auto(m.headerNode()),
		bloom.Fill(m.deckNode()),
		bloom.Auto(bloom.Box(lipgloss.NewStyle().Padding(0, 1), m.inputNode())),
		bloom.Auto(m.footerNode()),
	)

	ambient := bloom.Transition(1, base, fx.Drift{
		Time:   time.Duration(m.frame) * 70 * time.Millisecond,
		Color:  lipgloss.Color("86"),
		Amount: 0.07,
		Cover:  0.07,
		Scale:  30,
		Speed:  0.4,
		Seed:   11,
	})

	var layers []bloom.LayerNode
	if m.helpPresence != nil && m.helpPresence.Visible() {
		layers = append(layers, bloom.Layer(m.helpNode()).
			ID(bloom.ID("coach-help")).
			Size(70, 0).
			Modal().
			Backdrop(fx.Dim{Amount: 0.55}).
			Shadow(1, 1, fx.Dim{Amount: 0.35}).
			Presence(*m.helpPresence, fx.Fade{}, fx.Slide{From: bloom.Bottom, Cells: 6}))
	}
	if m.toast != nil && m.toast.Visible() {
		toast := bloom.Box(coachToastStyle, bloom.Text(trimPlainText(m.toastText, 56)).Style(coachTextStyle).Truncate())
		layers = append(layers, bloom.Layer(toast).
			ID(bloom.ID("coach-toast")).
			Anchor(bloom.End, bloom.End).
			Margin(1).
			Presence(*m.toast, fx.Fade{}, fx.Slide{From: bloom.Right, Cells: 10}))
	}
	if len(layers) == 0 {
		return ambient
	}
	return bloom.Overlay(ambient, layers...)
}

func (m coachTUIModel) screen() bloom.Child {
	return bloom.MinSize(64, 18, m.layout())
}

func (m coachTUIModel) helpNode() bloom.Child {
	row := func(key, desc string) bloom.Child {
		return bloom.Row(
			bloom.Auto(bloom.Text(key).Style(coachKeyStyle)),
			bloom.Auto(bloom.Text(" "+desc).Style(coachTextStyle)),
		)
	}
	section := func(s string) bloom.Child {
		return bloom.Row(bloom.Text(s).Style(coachCyanStyle))
	}
	line := func(s string, st lipgloss.Style) bloom.Child {
		return bloom.Row(bloom.Text(s).Style(st))
	}
	rows := []bloom.Child{
		line("◆ GYMCTL COACH", coachCyanStyle),
		line("Live ACP session stream as an animated Bubble Tea deck.", coachTextStyle),
		line(" ", coachTextStyle),
		section("STREAM"),
		row("plan", "checklist with live progress meter"),
		row("thoughts", "collapsible violet reasoning ribbon (Ctrl+O)"),
		row("tools", "live tool cards with spinners and results"),
		row("gym_ui", "model-authored cards, ladders, checklists, meters"),
		row("usage", "context / cost meter"),
		line(" ", coachTextStyle),
		section("COMMANDS"),
		row("enter", "send the question"),
		row("↑↓ / PgUp / PgDn", "scroll the transcript · End follows tail"),
		row("/deeper", "escalate Socratic tier (L1 → L4)"),
		row("/answers", "edit answers · Ctrl+K saves and grades"),
		row("/check", "run exercise checks now"),
		row("/reset", "reset Socratic tier to L1"),
		row("/quit", "leave the coach deck"),
		row("?", "toggle this help"),
		line(" ", coachTextStyle),
		section("TERMINAL"),
		row("Ctrl+Space / F4", "switch between coach and shell"),
		row("shell output", m.share.state().help()),
		line("Bloom drives layout, layers, focus, backdrop, and motion.", coachDimStyle),
		line(" ", coachTextStyle),
		bloom.Row(
			bloom.Auto(bloom.Text("esc").Style(coachKeyStyle).On(on.Click(on.Msg(coachUIHelpMsg{})))),
			bloom.Auto(bloom.Text(" or ").Style(coachDimStyle)),
			bloom.Auto(bloom.Text("?").Style(coachKeyStyle).On(on.Click(on.Msg(coachUIHelpMsg{})))),
			bloom.Auto(bloom.Text(" close help").Style(coachDimStyle)),
		),
	}
	return bloom.Box(coachHelpStyle.Width(70), bloom.Column(rows...).Gap(0))
}

func (m coachTUIModel) View() tea.View {
	if m.showAnswers {
		return m.answerView()
	}
	if m.inTerminal || m.opening {
		return m.terminalView()
	}
	w, h := m.width, m.height
	if w <= 0 {
		w = 112
	}
	if h <= 0 {
		h = 34
	}
	if m.ui == nil {
		v := tea.NewView("gymctl coach — bloom root not initialized")
		v.AltScreen = true
		return v
	}
	v := m.ui.View(w, h, m.screen())
	v.AltScreen = true
	v.ReportFocus = true
	v.WindowTitle = "gymctl coach · " + m.name
	if m.running {
		v.ProgressBar = tea.NewProgressBar(tea.ProgressBarIndeterminate, 0)
		v.ProgramStatus = &tea.ProgramStatus{State: tea.ProgramStateWorking, App: "gymctl-coach", Title: "gymctl coach", Message: "ACP streaming"}
	} else {
		v.ProgramStatus = &tea.ProgramStatus{State: tea.ProgramStateIdle, App: "gymctl-coach", Title: "gymctl coach", Message: fmt.Sprintf("Socratic L%d", m.tier)}
	}
	return v
}

var coachSpinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func spinnerFrame(frame int) string {
	return coachSpinnerFrames[(frame/2)%len(coachSpinnerFrames)]
}

func trimPlainText(s string, maxLen int) string {
	r := []rune(s)
	if len(r) <= maxLen {
		return s
	}
	if maxLen <= 1 {
		return string(r[:maxLen])
	}
	return string(r[:maxLen-1]) + "…"
}

func runCoachTUI(
	cmd *cobra.Command,
	ec *mcpserver.ExerciseContext,
	packet coachPacket,
	coachLabel string,
	tier int,
	shareShell bool,
	share *coachShare,
	askTurn func(question string, packet coachPacket, onSettings func(coachResolution), onEvent func(agent.Event), onChunk func(string)) (string, int, error),
	escalate func() int,
	reset func() int,
	check func() (int, int, error),
) error {
	var program *tea.Program

	askStream := func(question string, packet coachPacket) (string, int, error) {
		onSettings := func(res coachResolution) {
			if program != nil {
				program.Send(coachTUISettingsMsg{res: res})
			}
		}
		return askTurn(question, packet, onSettings, func(ev agent.Event) {
			if program != nil {
				program.Send(coachui.EventMsg{Event: ev})
			}
		}, nil)
	}

	title, name := "", ""
	if ec != nil {
		title, name = ec.Title, ec.Name
	}

	focus := &bloom.Focus{}
	phase := anim.NewLoop(6 * time.Second)
	helpPresence := anim.NewPresence(anim.Duration(180*time.Millisecond), anim.Ease(anim.OutCubic))
	toast := anim.NewPresence(anim.Duration(200*time.Millisecond), anim.Ease(anim.OutCubic))

	ctx, cancel := context.WithCancel(cmd.Context())
	defer cancel()
	shell := &coachShell{}
	var probeShare tea.Cmd
	share.setOwn(sharePrivate)
	if !termemu.Available() {
		share.setOwn(shareNone)
	} else if shareShell {
		gymDir, err := resolveGymDir()
		if err != nil {
			return err
		}
		bridge, own := startCoachBridge(gymDir, shell)
		defer bridge.Close()
		share.setOwn(own)
		probeShare = func() tea.Msg {
			if snap, err := termemu.FetchSnapshot(ctx, gymDir, 1); err == nil {
				share.observe(snap)
			}
			return nil
		}
		probeShare()
	}
	m := coachTUIModel{
		shell:        shell,
		share:        share,
		probeShare:   probeShare,
		openTerminal: func() tea.Msg { return openCoachTerminal(ctx, name) },
		opening:      termemu.Available(),
		packet:       packet,
		deck:         coachui.NewModel(),
		tier:         tier,
		solved:       ec != nil && ec.Solved,
		title:        title,
		name:         name,
		backendID:    coachLabel,
		ask:          askStream,
		escalate:     escalate,
		reset:        reset,
		check:        check,
		focus:        focus,
		phase:        &phase,
		helpPresence: &helpPresence,
		toast:        &toast,
	}
	if ec != nil {
		m.brief = ec.Description
	}
	m.ui = bloom.New(
		bloom.WithFocus(focus),
		bloom.WithColors(lipgloss.Color("252"), lipgloss.Color("235")),
		bloom.WithFPS(60),
		bloom.WithUnfocusedFPS(20),
	)
	program = tea.NewProgram(m)
	final, err := program.Run()
	if model, ok := final.(coachTUIModel); ok && model.term != nil {
		model.term.Close()
	}
	return err
}

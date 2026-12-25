package cli

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"gymctl/internal/cockpit"
	"gymctl/internal/termemu"
)

// coachShell is the coach deck's current embedded shell, read by the
// snapshot bridge from another goroutine.
type coachShell struct {
	mu   sync.Mutex
	term termemu.Terminal
}

func (s *coachShell) set(term termemu.Terminal) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.term = term
	s.mu.Unlock()
}

func (s *coachShell) snapshot(maxLines int) (termemu.Snapshot, error) {
	s.mu.Lock()
	term := s.term
	s.mu.Unlock()
	if term == nil {
		return termemu.Snapshot{Active: false}, nil
	}
	return term.Snapshot(maxLines)
}

// coachShellShare says who can read the coach deck's shell.
type coachShellShare int

const (
	// shareNone: this build has no embedded shell.
	shareNone coachShellShare = iota
	// sharePrivate: the screen stays local (--private-shell).
	sharePrivate
	// shareCoach: questions and gym_terminal_snapshot see the screen.
	shareCoach
	// shareCockpit: a running cockpit serves snapshots too. Readers prefer
	// its terminal, so the coach reads that one and not this shell.
	shareCockpit
	// shareOtherDeck: another coach deck already shares its shell for this
	// gym directory, so this one stays local.
	shareOtherDeck
	// shareFailed: the snapshot bridge could not start.
	shareFailed
)

func (s coachShellShare) label() string {
	switch s {
	case shareCoach:
		return "◉ shell shared with coach"
	case sharePrivate:
		return "○ shell private"
	case shareCockpit:
		return "○ shell private · coach reads the running cockpit"
	case shareOtherDeck:
		return "○ shell private · another coach deck shares its shell"
	case shareFailed:
		return "○ shell private · snapshot bridge unavailable"
	}
	return ""
}

func (s coachShellShare) help() string {
	switch s {
	case shareCoach:
		return "sent to the coach with each question · --private-shell keeps it local"
	case sharePrivate:
		return "kept local (--private-shell) · the coach cannot see it"
	case shareCockpit:
		return "kept local · a running cockpit is sharing its own terminal"
	case shareOtherDeck:
		return "kept local · another coach deck is sharing its shell · close it to share this one"
	case shareFailed:
		return "kept local · the snapshot bridge could not start"
	}
	return "no embedded shell in this build · run make install-ghostty"
}

// prompt tells the coach what it can see of the learner's shell. It is
// empty when there is no shell to speak of or the learner kept it private.
func (s coachShellShare) prompt() string {
	switch s {
	case shareCoach:
		return coachShellSharedPrompt
	case shareCockpit:
		return coachShellCockpitPrompt
	case shareOtherDeck, shareFailed:
		return coachShellUnsharedPrompt
	}
	return ""
}

// coachShare is the live sharing state of the coach deck's shell. The deck
// sets what became of its own bridge; every snapshot the coach reads says
// whether a cockpit currently stands in front of it. The footer and the
// coach's system prompt both read it, so they describe the same state.
type coachShare struct {
	mu      sync.Mutex
	own     coachShellShare
	cockpit bool
}

func newCoachShare(own coachShellShare) *coachShare { return &coachShare{own: own} }

func (s *coachShare) setOwn(own coachShellShare) {
	s.mu.Lock()
	s.own = own
	s.mu.Unlock()
}

// observe records which surface a snapshot read for this gym directory came from.
func (s *coachShare) observe(snap termemu.Snapshot) {
	s.mu.Lock()
	s.cockpit = snap.Active && snap.Source == string(termemu.RoleCockpit)
	s.mu.Unlock()
}

func (s *coachShare) state() coachShellShare {
	if s == nil {
		return shareNone
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch s.own {
	case shareCoach, shareOtherDeck, shareFailed:
		if s.cockpit {
			return shareCockpit
		}
	}
	return s.own
}

// readable reports whether a snapshot may go into a question of this deck.
// The screen of another coach deck is not this deck's shell.
func (s *coachShare) readable(snap termemu.Snapshot) bool {
	if !snap.Active {
		return false
	}
	if snap.Source != string(termemu.RoleCoach) {
		return true
	}
	return s.state() != shareOtherDeck
}

// startCoachBridge serves the coach deck's shell on a snapshot socket of
// its own, so the coach's question and its gym_terminal_snapshot tool read
// it the way they read a cockpit. A cockpit keeps its own socket whichever
// surface starts or exits first. A second coach deck does not add a second
// shell for readers to confuse with the first: it stays local and says so.
func startCoachBridge(gymDir string, shell *coachShell) (*termemu.Bridge, coachShellShare) {
	if termemu.Live(gymDir, termemu.RoleCoach) {
		return nil, shareOtherDeck
	}
	bridge, err := termemu.StartBridgeAs(gymDir, termemu.RoleCoach, shell.snapshot, nil)
	if err != nil {
		return nil, shareFailed
	}
	return bridge, shareCoach
}

type coachTerminalReady struct {
	term   termemu.Terminal
	packet coachPacket
	err    error
}

func openCoachTerminal(ctx context.Context, name string) coachTerminalReady {
	entry, err := (liveMCPBackend{}).resolveExercise(name)
	if err != nil {
		return coachTerminalReady{err: err}
	}
	dir, err := resolveWorkDir(name)
	if err != nil {
		return coachTerminalReady{err: err}
	}
	ex := entry.Exercise
	if ex.Spec.Environment.Type == "local" {
		// Resume existing work without refreshing artifacts or moving learner files.
		if _, statErr := os.Stat(dir); os.IsNotExist(statErr) {
			entries, loadErr := loadCatalogEntries()
			if loadErr != nil {
				return coachTerminalReady{err: loadErr}
			}
			dir, err = prepareLocalWorkspaceWithOptions(ctx, ex, entry.Dir, localWorkspaceOptions{Entries: entries})
		} else if statErr == nil {
			err = ensureCaptureAccess(dir)
		} else {
			err = statErr
		}
	} else {
		err = os.MkdirAll(dir, 0o755)
	}
	if err != nil {
		return coachTerminalReady{err: err}
	}
	term, err := startCockpitTerminal(ctx, ex, dir, 80, 24, nil, false, nil)
	if err != nil {
		return coachTerminalReady{err: err}
	}
	// Also covers a late start after the user quit while preparing the workspace.
	context.AfterFunc(ctx, term.Close)
	return coachTerminalReady{term: term, packet: loadCoachPacket(entry, dir)}
}

func (m coachTUIModel) toggleTerminal() (tea.Model, tea.Cmd) {
	if m.term != nil {
		m.inTerminal = !m.inTerminal
		return m, nil
	}
	if !termemu.Available() {
		m.status = "Terminal unavailable · run make install-ghostty"
		return m, nil
	}
	if m.opening {
		return m, nil
	}
	m.opening = true
	m.status = "Opening exercise terminal…"
	return m, m.openTerminal
}

func (m *coachTUIModel) resizeTerminal() {
	if m.term != nil {
		if err := m.term.Resize(uint16(max(10, m.width)), uint16(max(3, m.height-2-m.cardHeight()))); err != nil {
			m.status = err.Error()
		}
	}
}

func (m coachTUIModel) terminalPaste(text string) (tea.Model, tea.Cmd) {
	fullScreen := m.term.AltScreen()
	if !cockpit.IsMultilinePaste(text) && !fullScreen {
		return m.terminalInput([]byte(text))
	}
	held, refused := m.shortcut.Paste(text, fullScreen)
	if refused {
		m.status = cockpit.PasteRefused
		return m, nil
	}
	if m.term.IsScrolledUp() {
		_ = m.term.ScrollBottom()
	}
	_, err := m.term.WriteInput(held)
	if err == nil {
		_, err = m.term.Paste([]byte(text))
	}
	if err != nil {
		m.inTerminal = false
		m.status = err.Error()
	}
	return m, nil
}

func (m coachTUIModel) terminalInput(raw []byte) (tea.Model, tea.Cmd) {
	var command string
	if m.term.AltScreen() {
		raw = m.shortcut.Passthrough(raw)
	} else {
		raw, command = m.shortcut.Input(raw)
	}
	if command == "/tutor" {
		m.inTerminal = false
		m.status = ""
		return m, nil
	}
	if command != "" {
		return m.answerCommand(command)
	}
	if len(raw) == 0 {
		return m, nil
	}
	if !m.checking {
		m.status = ""
	}
	if m.term.IsScrolledUp() {
		_ = m.term.ScrollBottom()
	}
	if _, err := m.term.WriteInput(raw); err != nil {
		m.inTerminal = false
		m.status = err.Error()
	}
	return m, nil
}

func (m coachTUIModel) terminalKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+q":
		return m, tea.Quit
	case "ctrl+b":
		m.hideBrief = !m.hideBrief
		m.resizeTerminal()
	case "shift+pgup", "shift+pgdown":
		page := max(1, m.cardHeight()-2)
		if msg.String() == "shift+pgup" {
			m.briefOffset = max(0, m.briefOffset-page)
		} else {
			m.briefOffset = min(max(0, len(m.briefLines)-page), m.briefOffset+page)
		}
	case "shift+home":
		_ = m.term.ScrollTop()
	case "shift+end":
		_ = m.term.ScrollBottom()
	case "pgup":
		_ = m.term.ScrollDelta(-max(1, m.height/2))
	case "pgdown":
		_ = m.term.ScrollDelta(max(1, m.height/2))
	default:
		return m.terminalInput(cockpit.EncodeKey(msg))
	}
	return m, nil
}

func (m coachTUIModel) cardHeight() int {
	if m.hideBrief || len(m.briefLines) == 0 || m.height < 12 || m.width < 24 {
		return 0
	}
	return min(len(m.briefLines)+2, m.height/3)
}

func (m coachTUIModel) assignmentCard() string {
	h := m.cardHeight()
	if h == 0 {
		return ""
	}
	n := h - 2
	start := min(m.briefOffset, len(m.briefLines)-n)
	lines := m.briefLines[start : start+n]
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("86")).Padding(0, 2).Width(m.width).Render(strings.Join(lines, "\n")) + "\n"
}

func (m coachTUIModel) terminalView() tea.View {
	screen := "  Opening exercise terminal…"
	var err error
	if m.term != nil {
		screen, err = m.term.RenderANSI(true)
	}
	if err != nil {
		screen = fmt.Sprintf("Terminal error: %v", err)
	}
	header := coachCyanStyle.Render(" ◆ ASSIGNMENT  ") + m.title
	if h := m.cardHeight(); h > 0 && len(m.briefLines) > h-2 {
		header += coachDimStyle.Render(fmt.Sprintf("   %d–%d/%d", m.briefOffset+1, min(len(m.briefLines), m.briefOffset+h-2), len(m.briefLines)))
	}
	footer := " /answers  form   /tutor  chat   Wheel/PgUp/PgDn  scroll   Ctrl+B  brief   Ctrl+Q  quit"
	if m.running {
		footer = " F4  tutor is replying    Ctrl+Q  quit"
	}
	if m.term != nil && m.term.IsScrolledUp() {
		footer = " SCROLLBACK   Shift+End  live output   Wheel/PgUp/PgDn  scroll"
	}
	if note := m.share.state().label(); note != "" && !m.running {
		footer = " " + note + "  " + footer
	}
	if m.status != "" {
		footer = " " + m.status
	}
	if pending := m.shortcut.Pending(); pending != "" {
		footer = " " + ansi.TruncateLeft(pending, max(0, lipgloss.Width(pending)-m.width+4), "…") + "▏"
	}
	w := max(1, m.width)
	rows := strings.Split(screen, "\n")
	for i := range rows {
		rows[i] = ansi.Truncate(rows[i], w, "")
	}
	v := tea.NewView(ansi.Truncate(header, w, "…") + "\n" + m.assignmentCard() + strings.Join(rows, "\n") + "\n" + coachDimStyle.Render(ansi.Truncate(footer, w, "…")))
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.WindowTitle = "gymctl terminal · " + m.name
	return v
}

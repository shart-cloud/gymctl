package cli

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"gymctl/internal/cockpit"
	"gymctl/internal/termemu"
)

type coachTestTerm struct {
	termemu.Terminal
	input  strings.Builder
	done   chan struct{}
	closed bool
	alt    bool
	offset int
}

func (t *coachTestTerm) IsScrolledUp() bool               { return t.offset < 0 }
func (t *coachTestTerm) ScrollDelta(d int) error          { t.offset += d; return nil }
func (t *coachTestTerm) ScrollBottom() error              { t.offset = 0; return nil }
func (t *coachTestTerm) RenderANSI(bool) (string, error)  { return "shell", nil }
func (t *coachTestTerm) WriteInput(b []byte) (int, error) { return t.input.Write(b) }
func (t *coachTestTerm) Paste(b []byte) (int, error)      { return t.input.Write(b) }
func (t *coachTestTerm) AltScreen() bool                  { return t.alt }
func (t *coachTestTerm) Done() <-chan struct{}            { return t.done }
func (t *coachTestTerm) Close()                           { t.closed = true }
func (t *coachTestTerm) Resize(uint16, uint16) error      { return nil }

func TestCoachTerminalToggle(t *testing.T) {
	term := &coachTestTerm{done: make(chan struct{})}
	m := testCoachTUIModel()
	m.helpOpen = false
	m.input = "draft"
	m.deck.StartTurn("question")
	send := func(msg tea.Msg) {
		next, _ := m.updateModel(msg)
		m = next.(coachTUIModel)
	}
	send(coachTerminalReady{term: term})
	send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	send(tea.KeyPressMsg{Code: '?', Text: "?"})
	send(tea.KeyPressMsg{Code: tea.KeyEnter})
	send(tea.KeyPressMsg{Code: tea.KeyF4})
	if term.input.String() != "\x03?\r" || m.inTerminal || m.input != "draft" || len(m.deck.Turns) != 1 || term.closed {
		t.Fatalf("terminal switch lost state: %q %q", term.input.String(), m.input)
	}
	send(tea.KeyPressMsg{Code: tea.KeySpace, Mod: tea.ModCtrl})
	if !m.inTerminal || m.term != term {
		t.Fatal("expected the same shell")
	}
	close(term.done)
	send(coachTUITickMsg{})
	if m.inTerminal || m.term != nil || !term.closed {
		t.Fatal("expected shell cleanup on exit")
	}
}

func TestCoachAssignmentAndTutor(t *testing.T) {
	m := testCoachTUIModel()
	m.helpOpen = false
	m.brief = "Read the capture and identify the protocol."
	term := &coachTestTerm{done: make(chan struct{})}
	send := func(msg tea.Msg) { next, _ := m.updateModel(msg); m = next.(coachTUIModel) }
	send(tea.WindowSizeMsg{Width: 85, Height: 24})
	send(coachTerminalReady{term: term})
	if !m.inTerminal || !strings.Contains(m.assignmentCard(), "Read the capture") {
		t.Fatal("expected visible assignment and focused terminal")
	}
	send(tea.PasteMsg{Content: "/tutor"})
	send(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.inTerminal || m.running || len(m.deck.Turns) != 0 || term.input.Len() != 0 {
		t.Fatal("tutor should open without starting an agent turn or sending shell input")
	}
	send(tea.KeyPressMsg{Code: tea.KeyEsc})
	if !m.inTerminal || m.term != term {
		t.Fatal("expected original shell")
	}
}

func TestCoachTerminalScroll(t *testing.T) {
	term := &coachTestTerm{}
	m := coachTUIModel{term: term, inTerminal: true, width: 80, height: 24, briefLines: make([]string, 20)}
	send := func(msg tea.Msg) { next, _ := m.updateModel(msg); m = next.(coachTUIModel) }
	if m.View().MouseMode != tea.MouseModeCellMotion {
		t.Fatal("terminal view must enable mouse events")
	}
	send(tea.MouseWheelMsg{Y: 2, Button: tea.MouseWheelDown})
	if m.briefOffset != 3 || term.offset != 0 {
		t.Fatal("wheel over assignment should scroll only the assignment")
	}
	send(tea.MouseWheelMsg{Y: 15, Button: tea.MouseWheelUp})
	if term.offset != -3 || !strings.Contains(m.View().Content, "SCROLLBACK") {
		t.Fatal("expected terminal scrollback")
	}
	send(tea.KeyPressMsg{Code: tea.KeyEnd, Mod: tea.ModShift})
	if term.offset != 0 || term.input.Len() != 0 {
		t.Fatal("Shift+End should return to live output without shell input")
	}
}

func TestCoachAnswersFromTerminalAndChat(t *testing.T) {
	newGradeHarness(t)
	term := &coachTestTerm{}
	m := coachTUIModel{name: "grade-me", term: term, inTerminal: true}
	send := func(msg tea.Msg) { next, _ := m.updateModel(msg); m = next.(coachTUIModel) }
	command := func(line string) { send(tea.PasteMsg{Content: line}); send(tea.KeyPressMsg{Code: tea.KeyEnter}) }
	command("/answers c2_domain=sample=value")
	saved := gradeAnswerFile(t)
	if !strings.Contains(saved, "c2_domain=sample=value") {
		t.Fatal(saved)
	}
	for _, line := range []string{"/answers unknown=bad", "/answers scan_type=invalid", "/answers c2_domain=one\nscan_type=A"} {
		command(line)
		if got := gradeAnswerFile(t); got != saved {
			t.Fatalf("%s modified answers: %q", line, got)
		}
	}
	command("/answers")
	if !m.showAnswers || !strings.Contains(m.answers.View(70, 16, true), "sample=value") {
		t.Fatal("missing saved answer")
	}
	send(tea.KeyPressMsg{Code: tea.KeyTab})
	send(tea.PasteMsg{Content: "SYN scan"})
	send(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	send(tea.KeyPressMsg{Code: tea.KeyEsc})
	if !m.inTerminal || !strings.Contains(gradeAnswerFile(t), "scan_type=B") {
		t.Fatal("choice was not saved")
	}
	command("/tutor")
	command("/answers scan_type=A")
	if !strings.Contains(gradeAnswerFile(t), "scan_type=A") || len(m.deck.Turns) > 0 || strings.Contains(term.input.String(), "/answers") {
		t.Fatal("answer command escaped into shell or tutor")
	}
}

// The coach deck's answer form is open while the learner, in another
// terminal, saves a different answer. Saving the form keeps both.
func TestCoachAnswerFormKeepsOutsideWrites(t *testing.T) {
	newGradeHarness(t)
	m := coachTUIModel{name: "grade-me", term: &coachTestTerm{}, inTerminal: true}
	send := func(msg tea.Msg) { next, _ := m.updateModel(msg); m = next.(coachTUIModel) }
	command := func(line string) { send(tea.PasteMsg{Content: line}); send(tea.KeyPressMsg{Code: tea.KeyEnter}) }

	command("/answers")
	if !m.showAnswers {
		t.Fatal("the answer form did not open")
	}
	// Field A is edited in the form...
	send(tea.PasteMsg{Content: "evil.example"})
	// ...and field B is written elsewhere (`gymctl answer --set`, the tutor).
	workDir, err := resolveWorkDir("grade-me")
	if err != nil {
		t.Fatal(err)
	}
	entry, err := (liveMCPBackend{}).resolveExercise("grade-me")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := answerFilePath(entry.Exercise); err != nil {
		t.Fatal(err)
	}
	if err := saveExerciseAnswers(entry.Exercise, workDir, map[string]string{"scan_type": "A"}); err != nil {
		t.Fatal(err)
	}
	send(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	saved := gradeAnswerFile(t)
	if !strings.Contains(saved, "c2_domain=evil.example") || !strings.Contains(saved, "scan_type=A") {
		t.Fatalf("saving the form lost an answer:\n%s", saved)
	}
	if view := m.answers.View(70, 16, true); !strings.Contains(view, "evil.example") {
		t.Fatalf("form after the save:\n%s", view)
	}
}

func TestCoachTerminalFullScreenAndPaste(t *testing.T) {
	term := &coachTestTerm{done: make(chan struct{})}
	m := testCoachTUIModel()
	m.helpOpen = false
	send := func(msg tea.Msg) {
		next, _ := m.updateModel(msg)
		m = next.(coachTUIModel)
	}
	typed := func(text string) {
		for _, r := range text {
			send(tea.KeyPressMsg{Code: r, Text: string(r)})
		}
		send(tea.KeyPressMsg{Code: tea.KeyEnter})
	}
	send(coachTerminalReady{term: term})

	// A search inside vim or less is not the tutor command.
	term.alt = true
	typed("/tutor")
	if term.input.String() != "/tutor\r" || !m.inTerminal {
		t.Fatalf("full-screen search intercepted: %q inTerminal=%v", term.input.String(), m.inTerminal)
	}
	term.alt = false
	term.input.Reset()

	// Pasted lines reach the shell in one piece.
	send(tea.PasteMsg{Content: "echo one\necho two\n"})
	if term.input.String() != "echo one\necho two\n" {
		t.Fatalf("multi-line paste lost: %q", term.input.String())
	}
	term.input.Reset()

	// Lines that start with an app command are refused with a reason.
	send(tea.PasteMsg{Content: "/answers user=root\necho done\n"})
	if term.input.Len() != 0 || m.status != cockpit.PasteRefused {
		t.Fatalf("command paste: forwarded %q status %q", term.input.String(), m.status)
	}

	typed("/tutor")
	if term.input.Len() != 0 || m.inTerminal {
		t.Fatalf("tutor command at the prompt: forwarded %q inTerminal=%v", term.input.String(), m.inTerminal)
	}
}

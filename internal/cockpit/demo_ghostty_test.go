//go:build ghostty

package cockpit

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"gymctl/internal/instruction"
	"gymctl/internal/termemu"
)

func demoTestTerminal(t *testing.T) termemu.Terminal {
	t.Helper()
	terminal, err := termemu.Start(termemu.Options{Dir: t.TempDir(), Command: "bash", Args: []string{"--noprofile", "--norc", "-i"}, CleanEnv: true, Env: []string{"HISTFILE=/dev/null"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(terminal.Close)
	return terminal
}

// A worked example the learner opens with F8 or from the palette is
// assistance, recorded through the same hook as `gymctl learn --demo` and
// gym_demo_run. It is counted when the demo opens: not when the key or the
// palette entry is merely on offer, and not again when F8 only switches
// between the two terminals.
func TestLearnerOpenedDemoIsRecordedAsAssistance(t *testing.T) {
	var recorded []string
	m := NewModel(Config{
		Terminal: demoTestTerminal(t),
		RecordDemo: func(skill string) ([]string, error) {
			recorded = append(recorded, skill)
			return []string{"repetition ledger/total", "exercise ledger"}, nil
		},
	})
	m.width, m.height = 160, 50
	defer func() { m.CloseDemo() }()

	// The palette lists the demo with its F8 shortcut. Nothing is counted.
	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyF2})
	if screen := ansi.Strip(next.View().Content); !strings.Contains(screen, "Demo · Filter rows") {
		t.Fatalf("the palette does not offer the demo:\n%s", screen)
	}
	next, _ = next.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if len(recorded) != 0 {
		t.Fatalf("offering a demo counted as assistance: %v", recorded)
	}

	// F8 opens it: counted once, and the tab says so.
	next, _ = next.Update(tea.KeyPressMsg{Code: tea.KeyF8})
	m = next.(Model)
	if m.demo == nil || !slices.Equal(recorded, []string{instruction.SkillRowFiltering}) {
		t.Fatalf("recorded = %v, status %q", recorded, m.statusNotice)
	}
	if panel := ansi.Strip(m.renderLeftPanel(80, 30)); !strings.Contains(panel, "Jerry · "+instruction.SkillRowFiltering+" · counts as assistance") {
		t.Fatalf("the demo tab does not say it counts as assistance:\n%s", panel)
	}
	if !strings.Contains(m.statusNotice, "Worked example counts as assistance: repetition ledger/total, exercise ledger") {
		t.Fatalf("status = %q", m.statusNotice)
	}

	// F8 back to the exercise and to the demo again: the same demo.
	for range 2 {
		next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyF8})
		m = next.(Model)
	}
	if len(recorded) != 1 {
		t.Fatalf("switching terminals counted again: %v", recorded)
	}

	// F9 disposes of it. Opening another one from the palette is a new demo.
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyF9})
	m = next.(Model)
	if m.demo != nil || m.demoAssist != "" {
		t.Fatal("F9 left the demo open")
	}
	next, _ = m.executeCommand("demo " + instruction.SkillWeightedTotals)
	m = next.(Model)
	if !slices.Equal(recorded, []string{instruction.SkillRowFiltering, instruction.SkillWeightedTotals}) {
		t.Fatalf("recorded = %v, status %q", recorded, m.statusNotice)
	}
}

// A demo an agent queued with gym_demo_run was counted by that tool. F8 on
// it must not count it a second time.
func TestAgentQueuedDemoIsNotCountedTwice(t *testing.T) {
	hooks, err := termemu.NewHooks("ledger")
	if err != nil {
		t.Fatal(err)
	}
	defer hooks.Close()
	hooks.AllowDemos(instruction.IsBuiltinSkill)
	recorded := 0
	m := NewModel(Config{
		Terminal:   demoTestTerminal(t),
		Hooks:      hooks,
		RecordDemo: func(string) ([]string, error) { recorded++; return []string{"exercise ledger"}, nil },
	})
	m.width, m.height = 160, 50
	defer func() { m.CloseDemo() }()
	if err := hooks.ReserveDemo(hooks.State().Session, instruction.SkillRowFiltering); err != nil {
		t.Fatal(err)
	}
	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyF8})
	m = next.(Model)
	if m.demo == nil || recorded != 0 {
		t.Fatalf("demo %v, recorded %d, status %q", m.demo != nil, recorded, m.statusNotice)
	}
	// Once that one is closed, the next is the learner's own.
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyF9})
	next, _ = next.Update(tea.KeyPressMsg{Code: tea.KeyF8})
	m = next.(Model)
	if m.demo == nil || recorded != 1 {
		t.Fatalf("demo %v, recorded %d, status %q", m.demo != nil, recorded, m.statusNotice)
	}
}

// A strict exam that begins while the cockpit is open locks demos too.
func TestStrictExamLocksDemoWithTerminal(t *testing.T) {
	exam := &strictExam{on: true}
	recorded := 0
	m := NewModel(Config{
		Terminal:   demoTestTerminal(t),
		ExamLock:   exam.lock,
		RecordDemo: func(string) ([]string, error) { recorded++; return nil, nil },
	})
	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyF8})
	if got := next.(Model); got.demo != nil || recorded != 0 || got.statusNotice != "Worked examples are locked until the exam ends" {
		t.Fatalf("demo %v, recorded %d, status %q", got.demo != nil, recorded, got.statusNotice)
	}
}

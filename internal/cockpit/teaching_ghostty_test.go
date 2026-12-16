//go:build ghostty

package cockpit

import (
	"testing"

	"gymctl/internal/instruction"
	"gymctl/internal/learner"
	"gymctl/internal/mcpserver"
	"gymctl/internal/termemu"
)

func TestRememberedDemoOffer(t *testing.T) {
	ex, err := (instruction.Design{Skill: "weighted-totals", Theme: "garden", Layout: "comma", Rows: 6}).Exercise()
	if err != nil {
		t.Fatal(err)
	}
	terminal, err := termemu.Start(termemu.Options{Dir: t.TempDir(), Command: "bash", Args: []string{"--noprofile", "--norc", "-i"}, CleanEnv: true, Env: []string{"HISTFILE=/dev/null"}})
	if err != nil {
		t.Fatal(err)
	}
	defer terminal.Close()
	history := learner.Patterns{{PromptCounts: learner.PromptCounts{Context: "checks", Move: "demo-weighted-totals", Shown: 2, Progress: 2}, Sessions: 2}}
	m := NewModel(Config{Exercise: ex, AutoCoach: true, Teaching: history, Terminal: terminal})
	for range 2 {
		deliver(&m, checkResultMsg{summary: &mcpserver.CheckSummary{TotalCount: 3}})
	}
	if m.coaching.offer != "weighted-totals" || m.demo != nil {
		t.Fatal("expected optional weighted demo")
	}
	updated, _ := m.openDemo("")
	m = updated.(Model)
	defer m.CloseDemo()
	if m.demo == nil || m.demo.Skill != "weighted-totals" {
		t.Fatal(m.statusNotice)
	}
}

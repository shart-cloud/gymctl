package cockpit

import (
	tea "charm.land/bubbletea/v2"
	"context"
	"strings"
	"testing"

	"gymctl/internal/agent"
	internalexam "gymctl/internal/exam"
	"gymctl/internal/mcpserver"
	"gymctl/internal/scenario"
	"gymctl/internal/termemu"
)

func TestExamCommandsHotSwapFlagAndSubmit(t *testing.T) {
	sess := &internalexam.Session{
		ID:              "gx-ia-test",
		ExamID:          "gx-ia",
		ExamName:        "GIAC Experienced Intrusion Analyst",
		Mode:            internalexam.ModeStrict,
		DurationMinutes: 240,
		Status:          internalexam.StatusActive,
		CurrentIndex:    0,
		Questions: []internalexam.QuestionState{
			{Index: 1, Exercise: "q1-ex", Title: "Q1", Domain: "Protocol Analysis"},
			{Index: 2, Exercise: "q2-ex", Title: "Q2", Domain: "Network Forensics"},
		},
	}

	switchedTo := -1
	submitted := false

	m := NewModel(Config{
		Exercise:      &scenario.Exercise{Metadata: scenario.ExerciseMeta{Name: "q1-ex", Title: "Q1"}},
		Context:       &mcpserver.ExerciseContext{Name: "q1-ex", Title: "Q1"},
		ExamSession:   sess,
		StrictLocked:  true,
		TargetSeconds: 576,
		SwitchExamQuestion: func(ctx context.Context, targetIdx int, cols, rows uint16) (*QuestionPayload, error) {
			switchedTo = targetIdx
			sess.CurrentIndex = targetIdx
			q := sess.Questions[targetIdx]
			return &QuestionPayload{
				Exercise:      &scenario.Exercise{Metadata: scenario.ExerciseMeta{Name: q.Exercise, Title: q.Title}},
				Context:       &mcpserver.ExerciseContext{Name: q.Exercise, Title: q.Title},
				ExamSession:   sess,
				TargetSeconds: 576,
			}, nil
		},
		ToggleExamFlag: func(targetIdx int) (*internalexam.Session, string, error) {
			sess.Questions[targetIdx].Flagged = !sess.Questions[targetIdx].Flagged
			return sess, "flagged", nil
		},
		SubmitExam: func(ctx context.Context) (*internalexam.Session, string, error) {
			submitted = true
			sess.Status = internalexam.StatusSubmitted
			sess.TotalScorePercent = 100
			sess.Passed = true
			return sess, "# Exam Scorecard\nPASS 100%", nil
		},
	})

	// :flag toggles flag on Q1
	next, _ := m.executeCommand("flag")
	m = next.(Model)
	if !sess.Questions[0].Flagged {
		t.Fatalf("expected Q1 to be flagged")
	}

	// :next triggers SwitchExamQuestion to index 1
	next, cmd := m.executeCommand("next")
	m = next.(Model)
	if cmd == nil {
		t.Fatalf("expected tea.Cmd for :next")
	}
	msg := cmd()
	next, _ = m.Update(msg)
	m = next.(Model)
	if switchedTo != 1 || m.cfg.Exercise.Metadata.Name != "q2-ex" {
		t.Fatalf("expected switch to q2-ex (idx 1), got idx=%d ex=%s", switchedTo, m.cfg.Exercise.Metadata.Name)
	}

	// :submit requires confirmation (:submit!)
	next, cmd = m.executeCommand("submit")
	m = next.(Model)
	if cmd != nil || submitted {
		t.Fatalf("plain :submit should ask for confirmation before grading")
	}

	// :submit! grades exam and unlocks strict mode
	next, cmd = m.executeCommand("submit!")
	m = next.(Model)
	if cmd == nil {
		t.Fatalf("expected tea.Cmd for :submit!")
	}
	next, _ = m.Update(cmd())
	m = next.(Model)
	if !submitted || m.cfg.StrictLocked || m.activeTab != TabExam || !strings.Contains(m.examScorecard, "PASS") {
		t.Fatalf("expected submitted unlocked scorecard in TabExam, got submitted=%v locked=%v tab=%v", submitted, m.cfg.StrictLocked, m.activeTab)
	}
}

func TestPaceBadgeFormatting(t *testing.T) {
	if got := formatMMSS(576); got != "09:36" {
		t.Fatalf("expected 09:36, got %s", got)
	}
	over := formatPaceBadge(600, 576)
	if !strings.Contains(over, "OVER") {
		t.Fatalf("expected OVER pace badge when exceeding target, got %q", over)
	}
}

func TestFloatingModalCompositorProgressBarAndYank(t *testing.T) {
	m := NewModel(Config{
		Exercise: &scenario.Exercise{Metadata: scenario.ExerciseMeta{Name: "gx-ia-ipv6-ext-ndp-001", Title: "IPv6 Test"}},
		Context: &mcpserver.ExerciseContext{
			Name:           "gx-ia-ipv6-ext-ndp-001",
			Title:          "IPv6 Test",
			Description:    "Inspect the IPv6 extension header chain.",
			WorkspaceFiles: []string{"artifacts/ipv6-ext-ndp-77.pcap"},
		},
		WorkDir:       "/tmp/work",
		TargetSeconds: 600,
	})
	m.width = 120
	m.height = 36

	// Switch to Zen full-width mode, then :brief floats a centered modal over it.
	next, _ := m.executeCommand("zen")
	m = next.(Model)
	if m.drawerOpen || m.modalOpen {
		t.Fatalf("expected Zen mode with drawer=false modal=false")
	}

	next, _ = m.executeCommand("brief")
	m = next.(Model)
	if m.drawerOpen || !m.modalOpen || m.activeTab != TabBrief {
		t.Fatalf("expected floating Brief modal over Zen terminal, got drawer=%v modal=%v tab=%v", m.drawerOpen, m.modalOpen, m.activeTab)
	}

	v := m.View()
	if !strings.Contains(v.Content, "Floating Drawer") || !strings.Contains(v.Content, "Inspect the IPv6") {
		t.Fatalf("expected Lip Gloss Compositor floating modal in View")
	}
	if v.ProgressBar == nil || v.ProgramStatus == nil {
		t.Fatalf("expected Bubble Tea v2.3 ProgressBar and ProgramStatus on View")
	}

	// :yank returns an OSC 52 SetClipboard tea.Cmd
	next, cmd := m.executeCommand("yank")
	m = next.(Model)
	if cmd == nil || !strings.Contains(m.statusNotice, "OSC 52") {
		t.Fatalf("expected OSC 52 SetClipboard command from :yank, got notice=%q", m.statusNotice)
	}
}

func TestCoachStreamingEventsRenderGenerativeUI(t *testing.T) {
	m := NewModel(Config{
		Exercise: &scenario.Exercise{Metadata: scenario.ExerciseMeta{Name: "gx-ia-test", Title: "Test"}},
		Context:  &mcpserver.ExerciseContext{Name: "gx-ia-test", Title: "Test"},
		AskCoach: func(_ context.Context, _ string, _ *termemu.Snapshot, _ bool, _ string) (string, int, error) {
			return "Start with `frame.protocols`.", 2, nil
		},
	})
	m.width = 130
	m.height = 36
	m.activeTab = TabCoach
	m.mode = ModePanel

	// Start a streaming coach turn.
	m.coachInput = "why is my filter empty?"
	next, cmd := m.handlePanelKey(nilKey("enter"))
	m = next.(Model)
	if cmd == nil || !m.coachRunning {
		t.Fatalf("expected coach turn to start")
	}

	// Simulate ACP session events pushed via p.Send.
	m.coachUI.ApplyEvent(agent.Event{Kind: agent.EventPlan, Plan: []agent.PlanItem{
		{Content: "Inspect checks", Status: "in_progress"},
	}})
	m.coachUI.ApplyEvent(agent.Event{Kind: agent.EventToolCall, Tool: &agent.ToolCall{
		ID: "t1", Name: "gym_check", Kind: "execute", Status: "completed",
	}})
	raw := []byte(`{"kind":"callout","title":"Hint","body":"Check frame.protocols first","tone":"hint"}`)
	m.coachUI.ApplyEvent(agent.Event{Kind: agent.EventToolCall, Tool: &agent.ToolCall{
		ID: "ui1", Name: "gym_ui", RawInput: raw,
	}})
	m.coachUI.ApplyEvent(agent.Event{Kind: agent.EventMessage, Text: "Start with `frame.protocols`."})

	next, _ = m.Update(coachReplyMsg{reply: "Start with `frame.protocols`.", tier: 2})
	m = next.(Model)
	if m.coachRunning {
		t.Fatalf("expected coach running false after reply")
	}
	view := m.View().Content
	for _, want := range []string{"PLAN 0/1", "gym_check", "Check frame.protocols first", "frame.protocols"} {
		if !strings.Contains(view, want) {
			t.Fatalf("expected cockpit coach view to contain %q", want)
		}
	}

	// Thought toggle key and clipboard yank use the coach UI text.
	m.coachUI.ToggleThoughts()
	m.coachUI.ApplyEvent(agent.Event{Kind: agent.EventThought, Text: "private reasoning"})
	m.statusNotice = ""
	next, _ = m.handlePanelKey(nilKey("ctrl+o"))
	m = next.(Model)
	if m.coachUI.ShowThoughts {
		t.Fatalf("expected ctrl+o to toggle thoughts off")
	}
}

func nilKey(s string) tea.KeyPressMsg {
	if len(s) == 1 {
		return tea.KeyPressMsg{Code: rune(s[0]), Text: s}
	}
	switch s {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "ctrl+o":
		return tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl}
	default:
		return tea.KeyPressMsg{}
	}
}

func TestVTEventHooksDriveToastAndFlash(t *testing.T) {
	m := NewModel(Config{
		Exercise: &scenario.Exercise{Metadata: scenario.ExerciseMeta{Name: "vt-demo", Title: "VT Demo"}},
		Context:  &mcpserver.ExerciseContext{Name: "vt-demo", Title: "VT Demo"},
	})
	m.width, m.height = 120, 40

	// OSC 9;4 progress set 100 (emitted by `gymctl check` on pass) -> pass drama.
	m.applyVTEvent(termemu.Event{Kind: termemu.EventProgress, ProgressState: "set", Progress: 100})
	if m.vtFlashState != "pass" || m.vtFlashTicks == 0 {
		t.Fatalf("expected pass flash state, got %q ticks=%d", m.vtFlashState, m.vtFlashTicks)
	}
	box, ok := m.vtToastBox()
	if !ok {
		t.Fatal("expected toast box for pass event")
	}
	if !strings.Contains(box, "PASS") {
		t.Fatalf("expected PASS in toast, got %q", box)
	}

	// OSC 777 notification surfaces the body text.
	m.vtFlashState, m.vtFlashTicks, m.vtToast, m.vtToastTicks, m.vtToastState = "", 0, "", 0, ""
	m.applyVTEvent(termemu.Event{Kind: termemu.EventNotification, Title: "gymctl quiz", Body: "CORRECT · q1"})
	if m.vtToast != "gymctl quiz · CORRECT · q1" || m.vtToastTicks == 0 {
		t.Fatalf("unexpected notification toast: %q ticks=%d", m.vtToast, m.vtToastTicks)
	}

	// OSC 9;4 error -> fail drama, and BEL -> warn flash.
	m.applyVTEvent(termemu.Event{Kind: termemu.EventProgress, ProgressState: "error"})
	if m.vtFlashState != "fail" {
		t.Fatalf("expected fail flash, got %q", m.vtFlashState)
	}
	m.vtFlashTicks = 0
	m.applyVTEvent(termemu.Event{Kind: termemu.EventBell})
	if m.vtFlashState != "warn" || m.vtFlashTicks == 0 {
		t.Fatalf("expected warn flash after bell, got %q ticks=%d", m.vtFlashState, m.vtFlashTicks)
	}
}

func TestCheckDebriefPanel(t *testing.T) {
	m := NewModel(Config{RunCheck: func(context.Context, int64) (*mcpserver.CheckSummary, string, error) {
		return &mcpserver.CheckSummary{AllPassed: true, PassedCount: 1, TotalCount: 1, Checks: []mcpserver.SafeCheckOutcome{{Name: "service responds", Passed: true}}}, "Score 90/100\nNext review tomorrow\nNext: gymctl home\n", nil
	}})
	m.activeTab = TabChecks
	next, run := m.triggerCheck()
	m = next.(Model)
	if _, again := m.triggerCheck(); again != nil {
		t.Fatal("started concurrent checks")
	}
	next, _ = m.Update(run())
	m = next.(Model)
	if panel := m.renderLeftPanel(28, 7); !strings.Contains(panel, "Score 90/100") || !strings.Contains(panel, "scroll checks") {
		t.Fatalf("narrow panel: %s", panel)
	}
	if panel := m.renderLeftPanel(80, 20); !strings.Contains(panel, "service responds") || !strings.Contains(panel, "Next review") {
		t.Fatalf("full panel: %s", panel)
	}
	next, _ = m.Update(checkResultMsg{summary: &mcpserver.CheckSummary{AllPassed: false}})
	if panel := next.(Model).renderLeftPanel(80, 20); strings.Contains(panel, "Score") {
		t.Fatalf("stale feedback: %s", panel)
	}
}

func TestBriefMarkdownChangesWithExercise(t *testing.T) {
	m := NewModel(Config{Context: &mcpserver.ExerciseContext{
		Title: "First", Description: "Inspect **both** rows in `sales.csv`.",
	}})
	first := m.renderLeftPanel(44, 24)
	if !strings.Contains(first, "sales.csv") || strings.Contains(first, "**both**") || strings.Contains(first, "`sales.csv`") {
		t.Fatalf("brief contains unrendered Markdown or missing path: %q", first)
	}
	next, _ := m.Update(examSwitchMsg{payload: &QuestionPayload{
		Exercise: &scenario.Exercise{},
		Context:  &mcpserver.ExerciseContext{Title: "Second", Description: "Read `brief.txt`."},
	}})
	second := next.(Model).renderLeftPanel(44, 24)
	if !strings.Contains(second, "brief.txt") || strings.Contains(second, "sales.csv") {
		t.Fatalf("stale brief: %q", second)
	}
}

func TestHintsPreviewConfirmAndSwitch(t *testing.T) {
	charges := 0
	m := NewModel(Config{
		Context: &mcpserver.ExerciseContext{Name: "ledger"},
		Hints: func(name string, preview *mcpserver.HintSnapshot) (*mcpserver.HintSnapshot, error) {
			if preview != nil {
				charges++
				return &mcpserver.HintSnapshot{Exercise: name, HintsUsed: 1, UnlockedHints: []string{"Inspect **units**."}}, nil
			}
			return &mcpserver.HintSnapshot{Exercise: name, HintsRemaining: 1, NextHintCost: 12}, nil
		},
	})
	key := tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl}
	next, load := m.Update(key)
	next, _ = next.Update(load())
	if panel := next.(Model).renderLeftPanel(36, 18); !strings.Contains(panel, "12 pts") || charges != 0 {
		t.Fatal(panel)
	}
	next, _ = next.Update(nilKey("enter"))
	next, _ = next.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	next, cmd := next.Update(nilKey("y"))
	if cmd != nil || charges != 0 {
		t.Fatal("cancelled hint charged")
	}
	next, _ = next.Update(nilKey("enter"))
	next, unlock := next.Update(nilKey("y"))
	next, cmd = next.Update(nilKey("y"))
	if cmd != nil {
		t.Fatal("second unlock during request")
	}
	result := unlock()
	next, _ = next.Update(result)
	if panel := next.(Model).renderLeftPanel(36, 18); !strings.Contains(panel, "units") || charges != 1 {
		t.Fatal(panel)
	}
	next, _ = next.Update(examSwitchMsg{payload: &QuestionPayload{Context: &mcpserver.ExerciseContext{Name: "other"}}})
	next, _ = next.Update(result)
	if next.(Model).hints.snapshot != nil {
		t.Fatal("late hint leaked across exercises")
	}
	m.cfg.StrictLocked = true
	next, cmd = m.Update(key)
	if cmd != nil || !strings.Contains(next.(Model).renderLeftPanel(36, 18), "locked") {
		t.Fatal("strict exam requested hints")
	}
}

func TestPaletteFocusAndStrictExam(t *testing.T) {
	m := NewModel(Config{StrictLocked: true})
	m.activeTab, m.mode, m.coachInput = TabAnswers, ModePanel, "preserve"
	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyF2})
	for _, r := range "coach" {
		next, _ = next.Update(nilKey(string(r)))
	}
	if !strings.Contains(next.View().Content, "No matches") {
		t.Fatal("locked coach shown")
	}
	next, _ = next.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	m = next.(Model)
	if m.palette != nil || m.mode != ModePanel || m.activeTab != TabAnswers || m.coachInput != "preserve" {
		t.Fatal("lost original focus")
	}
	m.mode = ModeNormal
	m.cfg.StrictLocked = false
	next, _ = m.Update(nilKey("/"))
	for _, r := range "coach" {
		next, _ = next.Update(nilKey(string(r)))
	}
	next, _ = next.Update(nilKey("enter"))
	m = next.(Model)
	if m.palette != nil || m.activeTab != TabCoach || m.mode != ModePanel || m.coachInput != "preserve" {
		t.Fatal("coach focus or input incorrect")
	}
}

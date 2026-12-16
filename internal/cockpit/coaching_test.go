package cockpit

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"gymctl/internal/exam"
	"gymctl/internal/learner"
	"gymctl/internal/mcpserver"
	"gymctl/internal/scenario"
	"gymctl/internal/termemu"
)

func coachingEvent(code int) VTEventMsg {
	return VTEventMsg{Event: termemu.Event{Kind: termemu.EventCommandEnd, HasExitCode: true, Group: "filter", ExitCode: code, Body: "private input"}}
}

func deliver(m *Model, msg tea.Msg) tea.Cmd {
	updated, cmd := m.Update(msg)
	*m = updated.(Model)
	return cmd
}

func TestLocalCoaching(t *testing.T) {
	m := NewModel(Config{AutoCoach: true})
	m.mode = ModeTerminal
	for range 2 {
		deliver(&m, coachingEvent(1))
	}
	if m.coaching.shown != 0 {
		t.Fatal("premature prompt")
	}
	deliver(&m, coachingEvent(1))
	if !strings.Contains(m.renderFooter(120), "Expected no matches") || m.mode != ModeTerminal {
		t.Fatal(m.renderFooter(120))
	}
	deliver(&m, coachingEvent(0))
	if m.coaching.recovered != 1 || m.coaching.cue != "" {
		t.Fatal(m.ObservationSummary())
	}
	for range 4 {
		deliver(&m, coachingEvent(1))
	}
	if m.coaching.shown != 1 {
		t.Fatal("ignored cooldown")
	}
	m.questionStartTime = m.questionStartTime.Add(-time.Minute)
	deliver(&m, coachingEvent(1))
	if m.coaching.lastMove != "predict" {
		t.Fatal("repeated same move")
	}
	for range 3 {
		deliver(&m, coachingEvent(1))
	}
	if m.coaching.unchanged != 1 || strings.Contains(m.renderTimeline(120, 30), "private input") {
		t.Fatal(m.ObservationSummary())
	}
}

func TestCoachingChecks(t *testing.T) {
	m := NewModel(Config{AutoCoach: true})
	check := func(passed int) {
		deliver(&m, checkResultMsg{summary: &mcpserver.CheckSummary{PassedCount: passed, TotalCount: 3, AllPassed: passed == 3}})
	}
	check(0)
	check(1)
	if m.coaching.shown != 0 {
		t.Fatal("interrupted improvement")
	}
	check(1)
	if m.coaching.lastMove != "compare" {
		t.Fatal(m.renderFooter(120))
	}
	check(3)
	if m.coaching.improved != 1 || m.coaching.cue != "" || !strings.Contains(m.checkDebrief, "higher check scores") {
		t.Fatal(m.checkDebrief)
	}
}

func TestAutomaticSelection(t *testing.T) {
	for _, tc := range []struct{ name, reply, want string }{
		{"valid", "predict", "predict"}, {"invalid", "run a command", "match"}, {"abstain", "quiet", ""}, {"muted", "isolate", ""}, {"recovered", "isolate", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var seen context.Context
			m := NewModel(Config{AutoCoach: true, SelectMove: func(ctx context.Context, s CoachingSignal) (string, error) {
				seen = ctx
				if s != (CoachingSignal{Trigger: "shell", Group: "filter", Streak: 3}) {
					t.Fatal(s)
				}
				return tc.reply, nil
			}})
			for range 2 {
				deliver(&m, coachingEvent(1))
			}
			cmd := deliver(&m, coachingEvent(1))
			if cmd == nil || deliver(&m, coachingEvent(1)) != nil {
				t.Fatal("selection count")
			}
			reply := cmd()
			switch tc.name {
			case "muted":
				updated, _ := m.executeCommand("quiet")
				m = updated.(Model)
			case "recovered":
				deliver(&m, coachingEvent(0))
			}
			deliver(&m, reply)
			if seen.Err() == nil || m.coaching.lastMove != tc.want || m.observation.questions != 0 {
				t.Fatal(m.renderFooter(120))
			}
		})
	}
}

func TestNoAutomaticCoaching(t *testing.T) {
	for _, cfg := range []Config{{Observe: true}, {AutoCoach: true, StrictLocked: true}, {AutoCoach: true, ExamSession: &exam.Session{}}} {
		m := NewModel(cfg)
		for range 5 {
			deliver(&m, coachingEvent(1))
		}
		if m.coaching.requests != 0 {
			t.Fatal("unexpected request")
		}
	}
}

func TestRememberedMove(t *testing.T) {
	history := learner.Patterns{{PromptCounts: learner.PromptCounts{Context: "filter", Move: "predict", Shown: 2, Progress: 2}, Sessions: 2}}
	m := NewModel(Config{Exercise: &scenario.Exercise{}, AutoCoach: true, Teaching: history, SelectMove: func(context.Context, CoachingSignal) (string, error) {
		t.Fatal("unexpected agent call")
		return "", nil
	}})
	for range 3 {
		if cmd := deliver(&m, coachingEvent(1)); cmd != nil {
			t.Fatal("selector invoked")
		}
	}
	if m.coaching.lastMove != "predict" {
		t.Fatal(m.coaching.lastMove)
	}
	deliver(&m, coachingEvent(0))
	got := m.SessionCounts(time.Now()).Teaching
	if len(got) != 1 || got[0].Progress != 1 || got[0].Shown != 1 || got[0].Move != "predict" {
		t.Fatal(got)
	}
}

func TestDemoTeachingCounts(t *testing.T) {
	m := NewModel(Config{AutoCoach: true, Exercise: &scenario.Exercise{}})
	check := func(n int) {
		deliver(&m, checkResultMsg{summary: &mcpserver.CheckSummary{PassedCount: n, TotalCount: 3}})
	}
	check(0)
	check(0)
	m.demoAdvanced("weighted-totals")
	m.demoAdvanced("weighted-totals")
	check(2)
	got := m.SessionCounts(time.Now()).Teaching
	if len(got) != 2 || got[0].Progress+got[0].Setbacks != 0 || got[1].Shown != 1 || got[1].Move != "demo-weighted-totals" || got[1].Progress != 1 {
		t.Fatal(got)
	}
}

package cockpit

import (
	"context"
	"strings"
	"testing"

	"gymctl/internal/exam"
	"gymctl/internal/mcpserver"
	"gymctl/internal/termemu"
)

func TestObservationTimeline(t *testing.T) {
	m := NewModel(Config{Observe: true})
	m.mode = ModeTerminal
	submit := func(group string, status int) {
		updated, _ := m.Update(VTEventMsg{Event: termemu.Event{Kind: termemu.EventCommandEnd, Group: group, HasExitCode: true, ExitCode: status}})
		m = updated.(Model)
	}
	submit("private data", 1)
	m.applyVTEvent(termemu.Event{Kind: termemu.EventCommandEnd, Group: "inspect"})
	if m.ObservationSummary() != "" {
		t.Fatal("accepted unclassified or incomplete submission")
	}
	for range 2 {
		submit("inspect", 1)
	}
	if strings.Contains(m.renderFooter(100), "nonzero") {
		t.Fatal("premature nudge")
	}
	submit("filter", 1)
	if !strings.Contains(m.renderFooter(100), "nonzero") {
		t.Fatal("missing nudge")
	}
	updated, _ := m.executeCommand("quiet")
	m = updated.(Model)
	if strings.Contains(m.renderFooter(100), "nonzero") || m.mode != ModeTerminal {
		t.Fatal("mute interrupted terminal")
	}
	updated, _ = m.executeCommand("timeline")
	m = updated.(Model)
	panel := m.renderLeftPanel(55, 20)
	for _, want := range []string{"Timeline", "empty match", "filter · nonzero", "inspect · nonzero"} {
		if !strings.Contains(panel, want) {
			t.Fatalf("missing %q in %s", want, panel)
		}
	}
	submit("transform", 0)
	updated, _ = m.Update(checkResultMsg{summary: &mcpserver.CheckSummary{PassedCount: 1, TotalCount: 2}, debrief: "focus next"})
	m = updated.(Model)
	if !strings.Contains(m.checkDebrief, "focus next") || !strings.Contains(m.checkDebrief, "returns to zero 1") || m.observation.streak != 0 {
		t.Fatal(m.checkDebrief)
	}
	if !strings.Contains(m.ObservationSummary(), "What changed") {
		t.Fatal(m.ObservationSummary())
	}
	for range 20 {
		submit("edit", 0)
	}
	if len(m.observation.recent) != 16 || m.observation.commands != 24 {
		t.Fatal("timeline bounds or lifetime count")
	}
}

func TestObservationConsent(t *testing.T) {
	for _, tc := range []struct {
		name                                       string
		observe, share, exam, wantLocal, wantShare bool
	}{
		{"default", false, true, false, false, false},
		{"local", true, false, false, true, false},
		{"shared", true, true, false, true, true},
		{"exam", true, true, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got string
			cfg := Config{Observe: tc.observe, ShareObservations: tc.share, AskCoach: func(_ context.Context, _ string, _ *termemu.Snapshot, _ bool, s string) (string, int, error) {
				got = s
				return "", 1, nil
			}}
			if tc.exam {
				cfg.ExamSession = &exam.Session{Status: exam.StatusActive}
			}
			m := NewModel(cfg)
			m.applyVTEvent(termemu.Event{Kind: termemu.EventCommandEnd, Group: "inspect", HasExitCode: true, Body: "private data"})
			if (m.ObservationSummary() != "") != tc.wantLocal {
				t.Fatal(m.ObservationSummary())
			}
			_, ask := m.submitCoachQuestion("help")
			ask()
			if strings.Contains(got, "private data") || strings.Contains(got, "inspect") != tc.wantShare {
				t.Fatalf("unexpected evidence: %q", got)
			}
		})
	}
}

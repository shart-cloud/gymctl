package coachui

import (
	"encoding/json"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"gymctl/internal/agent"
)

func TestCoachUIRendersACPStreamAndGenerativeComponents(t *testing.T) {
	m := NewModel()
	m.SetSize(72, 40)
	m.StartTurn("why is my tshark filter empty?")

	m.ApplyEvent(agent.Event{Kind: agent.EventThought, Text: "First I should inspect the check results and the live terminal snapshot."})
	m.ApplyEvent(agent.Event{Kind: agent.EventPlan, Plan: []agent.PlanItem{
		{Content: "Read check results", Status: "completed"},
		{Content: "Probe live terminal", Status: "in_progress"},
		{Content: "Ask one focused question", Status: "pending"},
	}})
	m.ApplyEvent(agent.Event{Kind: agent.EventToolCall, Tool: &agent.ToolCall{
		ID: "t1", Name: "gym_check", Kind: "execute", Title: "Run checks", Status: "completed",
		RawOutput: json.RawMessage(`{"passedCount":1,"totalCount":4}`),
	}})
	uiSpec := map[string]any{
		"kind":  "ladder",
		"title": "Protocol ladder",
		"tone":  "hint",
		"items": []map[string]any{
			{"label": "Ethernet II", "value": "14 B", "state": "done"},
			{"label": "IPv4", "value": "IHL x 4", "state": "doing", "detail": "watch the low nibble"},
			{"label": "TCP", "value": "DataOff x 4", "state": "todo"},
		},
	}
	raw, _ := json.Marshal(uiSpec)
	name := "gym_ui"
	m.ApplyEvent(agent.Event{Kind: agent.EventToolCall, Tool: &agent.ToolCall{
		ID: "ui1", Name: name, Title: "gym_ui", RawInput: raw,
	}})
	m.ApplyEvent(agent.Event{Kind: agent.EventUsage, Usage: &agent.Usage{Used: 21000, Size: 200000, Cost: 0.0042, Currency: "USD"}})
	m.ApplyEvent(agent.Event{Kind: agent.EventMessage, Text: "Check the **display filter** first.\n\n- Inspect `frame.protocols`\n- Try ``http.request``\n\n```bash\ntshark -r $PCAP -Y http\n```\n"})
	m.FinishTurn("", 2, nil)

	// Animation frames should not break layout.
	m.Step()
	m.Step()
	view := m.ViewSize(72, 40)
	for _, want := range []string{"YOU", "COACH", "PLAN 1/3", "THINKING", "gym_check", "Protocol ladder", "Ethernet II", "watch the low nibble", "Check the display filter first", "tshark -r $PCAP -Y http", "ctx"} {
		if !strings.Contains(ansi.Strip(view), want) {
			t.Fatalf("expected view to contain %q\n%s", want, view)
		}
	}
	for i, line := range strings.Split(view, "\n") {
		if w := lipgloss.Width(line); w > 72 {
			t.Fatalf("line %d exceeds width 72 (%d): %q", i, w, line)
		}
	}

	m.ToggleThoughts()
	if !strings.Contains(m.ViewSize(72, 40), "t collapse") {
		t.Fatalf("expected expanded thoughts toggle label")
	}

	// Tool updates merge into the existing card rather than duplicating it.
	m.ApplyEvent(agent.Event{Kind: agent.EventToolUpdate, Tool: &agent.ToolCall{ID: "t1", Status: "failed", RawOutput: json.RawMessage(`{"error":"timeout"}`)}})
	if got := m.Turns[0].Tools[0].Call.Status; got != "failed" {
		t.Fatalf("expected tool status update to failed, got %q", got)
	}
	if len(m.Turns[0].Tools) != 1 {
		t.Fatalf("expected tool update to merge, got %d cards", len(m.Turns[0].Tools))
	}
	if len(m.Turns[0].UI) != 1 {
		t.Fatalf("expected one generative UI block, got %d", len(m.Turns[0].UI))
	}
}

func TestCoachUIMetersChecklistKVMeterCodeCard(t *testing.T) {
	m := NewModel()
	m.StartTurn("show me all the widgets")
	kinds := []map[string]any{
		{"kind": "callout", "title": "Heads up", "body": "This is a callout", "tone": "warn"},
		{"kind": "checklist", "title": "Steps", "items": []map[string]any{{"label": "done", "state": "done"}, {"label": "doing", "state": "doing"}}},
		{"kind": "kv", "title": "Fields", "items": []map[string]any{{"label": "ttl", "value": "64"}, {"label": "proto", "value": "6"}}},
		{"kind": "code", "title": "Command", "code": "tshark -r x.pcap", "lang": "bash"},
		{"kind": "meter", "title": "Readiness", "percent": 73, "body": "almost there"},
		{"kind": "card", "title": "Summary", "body": "plain card", "footer": "note"},
	}
	for i, spec := range kinds {
		raw, _ := json.Marshal(spec)
		m.ApplyEvent(agent.Event{Kind: agent.EventToolCall, Tool: &agent.ToolCall{
			ID: "ui" + string(rune('a'+i)), Name: "gym_ui", RawInput: raw,
		}})
	}
	m.ApplyEvent(agent.Event{Kind: agent.EventMessage, Text: "done"})
	m.FinishTurn("", 1, nil)
	for i := 0; i < 24; i++ {
		m.Step()
	}
	view := m.ViewSize(80, 80)
	for _, want := range []string{"Heads up", "This is a callout", "Steps", "Fields", "tshark -r x.pcap", "Readiness", "73%", "Summary", "note"} {
		if !strings.Contains(ansi.Strip(view), want) {
			t.Fatalf("expected %q in view\n%s", want, view)
		}
	}
	for i, line := range strings.Split(view, "\n") {
		if w := lipgloss.Width(line); w > 80 {
			t.Fatalf("line %d exceeds width 80 (%d): %q", i, w, line)
		}
	}
}

func TestStreamingMarkdownReflow(t *testing.T) {
	m := NewModel()
	m.StartTurn("Which rows?")
	m.ApplyEvent(agent.Event{Kind: agent.EventMessage, Text: "**Units**\n\n```sh\ncat artifacts/"})
	m.ViewSize(64, 20)
	m.ApplyEvent(agent.Event{Kind: agent.EventMessage, Text: "quarterly-sales-summary.csv\n```"})
	for _, width := range []int{32, 80, 32} {
		view := m.ViewSize(width, 20)
		plain := ansi.Strip(view)
		if strings.Contains(plain, "**") || !strings.Contains(plain, "Units") || !strings.Contains(plain, ".csv") {
			t.Fatal(plain)
		}
		for line := range strings.SplitSeq(view, "\n") {
			if lipgloss.Width(line) > width {
				t.Fatalf("width %d overflow: %q", width, line)
			}
		}
	}
}

func TestACPCalloutDelivery(t *testing.T) {
	for _, tt := range []struct {
		name    string
		call    agent.ToolCall
		updates []string
	}{
		{
			name:    "Claude streams arguments after an empty call",
			call:    agent.ToolCall{ID: "ui", Name: "mcp__gymctl__gym_ui", Title: "gymctl: gym_ui", Status: "pending", RawInput: json.RawMessage(`{}`)},
			updates: []string{`{"kind":"callout"}`, `{"kind":"callout","title":"Cache","body":"Watch the layers"}`},
		},
		{
			name: "Codex sends a title and wrapped arguments",
			call: agent.ToolCall{ID: "ui", Title: "gymctl: gym_ui", Status: "in_progress", RawInput: json.RawMessage(`{"server":"gymctl","tool":"gym_ui","arguments":{"kind":"callout","title":"Cache","body":"Watch the layers"}}`)},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := NewModel()
			m.StartTurn("Docker caching")
			m.ApplyEvent(agent.Event{Kind: agent.EventToolCall, Tool: &tt.call})
			for _, input := range tt.updates {
				m.ApplyEvent(agent.Event{Kind: agent.EventToolUpdate, Tool: &agent.ToolCall{ID: "ui", RawInput: json.RawMessage(input)}})
			}
			m.ApplyEvent(agent.Event{Kind: agent.EventToolUpdate, Tool: &agent.ToolCall{ID: "ui", Status: "completed", RawInput: json.RawMessage("null")}})
			turn := m.Turns[0]
			if len(turn.UI) != 1 || len(turn.Tools) != 0 || len(turn.Notices) != 0 {
				t.Fatalf("expected one component, got UI=%v tools=%v notices=%v", turn.UI, turn.Tools, turn.Notices)
			}
			if spec := turn.UI[0].Spec; spec.Kind != "callout" || spec.Title != "Cache" || spec.Body != "Watch the layers" {
				t.Fatalf("unexpected component: %+v", spec)
			}
		})
	}
}

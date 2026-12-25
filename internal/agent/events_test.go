package agent

import (
	"encoding/json"
	"testing"

	acp "github.com/coder/acp-go-sdk"
)

func TestEventsFromUpdateMapsStructuredACPUpdates(t *testing.T) {
	name := "gym_ui"
	title := "gym_ui"
	desc := "heads up"
	events := eventsFromUpdate(acp.SessionUpdate{
		AgentMessageChunk: &acp.SessionUpdateAgentMessageChunk{
			Content: acp.TextBlock("hello"),
		},
	})
	if len(events) != 1 || events[0].Kind != EventMessage || events[0].Text != "hello" {
		t.Fatalf("message chunk mapping failed: %+v", events)
	}

	thought := eventsFromUpdate(acp.SessionUpdate{
		AgentThoughtChunk: &acp.SessionUpdateAgentThoughtChunk{
			Content: acp.TextBlock("thinking hard"),
		},
	})
	if len(thought) != 1 || thought[0].Kind != EventThought || thought[0].Text != "thinking hard" {
		t.Fatalf("thought mapping failed: %+v", thought)
	}

	tool := eventsFromUpdate(acp.SessionUpdate{
		ToolCall: &acp.SessionUpdateToolCall{
			ToolCallId: "c1",
			Title:      "Draw card",
			Name:       &name,
			Kind:       acp.ToolKindOther,
			Status:     acp.ToolCallStatusInProgress,
			RawInput:   json.RawMessage(`{"kind":"card","title":"Ladder"}`),
		},
	})
	if len(tool) != 1 || tool[0].Kind != EventToolCall || tool[0].Tool == nil || tool[0].Tool.Name != "gym_ui" || tool[0].Tool.ID != "c1" {
		t.Fatalf("tool call mapping failed: %+v", tool)
	}

	upd := eventsFromUpdate(acp.SessionUpdate{
		ToolCallUpdate: &acp.SessionToolCallUpdate{
			ToolCallId: "c1",
			Status:     acp.PatchSet(acp.ToolCallStatusCompleted),
			RawOutput:  acp.PatchSet(json.RawMessage(`{"ok":true}`)),
		},
	})
	if len(upd) != 1 || upd[0].Kind != EventToolUpdate || upd[0].Tool == nil || upd[0].Tool.Status != "completed" || len(upd[0].Tool.RawOutput) == 0 {
		t.Fatalf("tool update mapping failed: %+v", upd)
	}
	_ = title

	plan := eventsFromUpdate(acp.SessionUpdate{
		Plan: &acp.SessionUpdatePlan{
			Entries: []acp.PlanEntry{
				{Content: "Inspect", Status: acp.PlanEntryStatusCompleted, Priority: acp.PlanEntryPriorityHigh},
				{Content: "Probe", Status: acp.PlanEntryStatusInProgress, Priority: acp.PlanEntryPriorityMedium},
			},
		},
	})
	if len(plan) != 1 || plan[0].Kind != EventPlan || len(plan[0].Plan) != 2 || plan[0].Plan[0].Status != "completed" {
		t.Fatalf("plan mapping failed: %+v", plan)
	}

	usage := eventsFromUpdate(acp.SessionUpdate{
		UsageUpdate: &acp.SessionUsageUpdate{
			Used: 1200,
			Size: 200000,
			Cost: &acp.Cost{Amount: 0.012, Currency: "USD"},
		},
	})
	if len(usage) != 1 || usage[0].Kind != EventUsage || usage[0].Usage == nil || usage[0].Usage.Used != 1200 || usage[0].Usage.Cost != 0.012 {
		t.Fatalf("usage mapping failed: %+v", usage)
	}

	notice := eventsFromUpdate(acp.SessionUpdate{
		Notice: &acp.SessionUpdateNotice{
			Title:       "Compacted",
			Description: &desc,
			Severity:    acp.NoticeSeverityInfo,
		},
	})
	if len(notice) != 1 || notice[0].Kind != EventNotice || notice[0].Text != "Compacted" || notice[0].Detail != "heads up" {
		t.Fatalf("notice mapping failed: %+v", notice)
	}
}

func TestACPMessageAfterTool(t *testing.T) {
	var chunks, messages string
	client := sandboxedACPClient{
		onChunk: func(s string) { chunks += s },
		onEvent: func(ev Event) {
			if ev.Kind == EventMessage {
				messages += ev.Text
			}
		},
	}
	message := func(text string) acp.SessionUpdate {
		return acp.SessionUpdate{AgentMessageChunk: &acp.SessionUpdateAgentMessageChunk{Content: acp.TextBlock(text)}}
	}
	for _, update := range []acp.SessionUpdate{
		message("Checking."),
		{ToolCall: &acp.SessionUpdateToolCall{ToolCallId: "ctx", Title: "gymctl: gym_context"}},
		message("Which "), message("layer?"),
	} {
		if err := client.SessionUpdate(t.Context(), acp.SessionNotification{Update: update}); err != nil {
			t.Fatal(err)
		}
	}
	const want = "Checking.\n\nWhich layer?"
	if chunks != want || messages != want || client.buf.String() != want {
		t.Fatalf("chunks=%q messages=%q reply=%q", chunks, messages, client.buf.String())
	}
}

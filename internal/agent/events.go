package agent

import (
	"encoding/json"
	"strings"

	acp "github.com/coder/acp-go-sdk"
)

// EventKind identifies a structured ACP session update rendered by the coach UI.
type EventKind string

const (
	EventMessage    EventKind = "message"
	EventThought    EventKind = "thought"
	EventToolCall   EventKind = "tool_call"
	EventToolUpdate EventKind = "tool_update"
	EventPlan       EventKind = "plan"
	EventUsage      EventKind = "usage"
	EventMode       EventKind = "mode"
	EventNotice     EventKind = "notice"
	EventDone       EventKind = "done"
)

// ToolContent is one piece of content attached to a tool call.
type ToolContent struct {
	Type    string `json:"type,omitempty"`
	Text    string `json:"text,omitempty"`
	Path    string `json:"path,omitempty"`
	OldText string `json:"oldText,omitempty"`
	NewText string `json:"newText,omitempty"`
}

// ToolCall is the normalized tool-call view used by the UI. ToolUpdate events
// carry a sparse ToolCall with only the changed fields set.
type ToolCall struct {
	ID        string          `json:"id"`
	Name      string          `json:"name,omitempty"`
	Title     string          `json:"title,omitempty"`
	Kind      string          `json:"kind,omitempty"`
	Status    string          `json:"status,omitempty"`
	RawInput  json.RawMessage `json:"rawInput,omitempty"`
	RawOutput json.RawMessage `json:"rawOutput,omitempty"`
	Content   []ToolContent   `json:"content,omitempty"`
	Locations []string        `json:"locations,omitempty"`
}

// PlanItem is one entry in the agent's execution plan.
type PlanItem struct {
	Content  string `json:"content"`
	Priority string `json:"priority,omitempty"`
	Status   string `json:"status"`
}

// Usage reports context-window usage and optional cumulative cost.
type Usage struct {
	Used     int64   `json:"used"`
	Size     int64   `json:"size"`
	Cost     float64 `json:"cost,omitempty"`
	Currency string  `json:"currency,omitempty"`
}

// Event is a normalized ACP session update streamed to UI consumers.
type Event struct {
	Kind      EventKind  `json:"kind"`
	Text      string     `json:"text,omitempty"`
	Detail    string     `json:"detail,omitempty"`
	MessageID string     `json:"messageId,omitempty"`
	Tool      *ToolCall  `json:"tool,omitempty"`
	Plan      []PlanItem `json:"plan,omitempty"`
	Usage     *Usage     `json:"usage,omitempty"`
	Severity  string     `json:"severity,omitempty"`
}

func contentBlockText(block acp.ContentBlock) string {
	if block.Text != nil {
		return block.Text.Text
	}
	if block.ResourceLink != nil {
		label := block.ResourceLink.Name
		if block.ResourceLink.Title != nil && strings.TrimSpace(*block.ResourceLink.Title) != "" {
			label = *block.ResourceLink.Title
		}
		if label != "" {
			return "[" + label + "](" + block.ResourceLink.Uri + ")"
		}
		return block.ResourceLink.Uri
	}
	if block.Resource != nil {
		if block.Resource.Resource.TextResourceContents != nil {
			return block.Resource.Resource.TextResourceContents.Text
		}
	}
	return ""
}

func convertToolContent(content []acp.ToolCallContent) []ToolContent {
	var out []ToolContent
	for _, c := range content {
		switch {
		case c.Content != nil:
			out = append(out, ToolContent{
				Type: "text",
				Text: contentBlockText(c.Content.Content),
			})
		case c.Diff != nil:
			old := ""
			if c.Diff.OldText != nil {
				old = *c.Diff.OldText
			}
			out = append(out, ToolContent{
				Type:    "diff",
				Path:    c.Diff.Path,
				OldText: old,
				NewText: c.Diff.NewText,
			})
		case c.Terminal != nil:
			out = append(out, ToolContent{Type: "terminal", Text: "terminal " + string(c.Terminal.TerminalId)})
		}
	}
	return out
}

func toolCallFromNew(u *acp.SessionUpdateToolCall) *ToolCall {
	tc := &ToolCall{
		ID:        string(u.ToolCallId),
		Title:     u.Title,
		Kind:      string(u.Kind),
		Status:    string(u.Status),
		RawInput:  append(json.RawMessage(nil), u.RawInput...),
		RawOutput: append(json.RawMessage(nil), u.RawOutput...),
		Content:   convertToolContent(u.Content),
	}
	if u.Name != nil {
		tc.Name = *u.Name
	}
	for _, loc := range u.Locations {
		if strings.TrimSpace(loc.Path) != "" {
			tc.Locations = append(tc.Locations, loc.Path)
		}
	}
	return tc
}

func toolCallFromUpdate(u *acp.SessionToolCallUpdate) *ToolCall {
	tc := &ToolCall{ID: string(u.ToolCallId)}
	if v, ok := u.Title.Value(); ok {
		tc.Title = v
	}
	if v, ok := u.Kind.Value(); ok {
		tc.Kind = string(v)
	}
	if v, ok := u.Status.Value(); ok {
		tc.Status = string(v)
	}
	if v, ok := u.Name.Value(); ok {
		tc.Name = v
	}
	if v, ok := u.RawInput.Value(); ok {
		tc.RawInput = append(json.RawMessage(nil), v...)
	}
	if v, ok := u.RawOutput.Value(); ok {
		tc.RawOutput = append(json.RawMessage(nil), v...)
	}
	if v, ok := u.Content.Value(); ok {
		tc.Content = convertToolContent(v)
	}
	if v, ok := u.Locations.Value(); ok {
		for _, loc := range v {
			if strings.TrimSpace(loc.Path) != "" {
				tc.Locations = append(tc.Locations, loc.Path)
			}
		}
	}
	return tc
}

// eventsFromUpdate converts one ACP SessionUpdate into zero or more UI events.
func eventsFromUpdate(u acp.SessionUpdate) []Event {
	var events []Event
	if u.UserMessageChunk != nil {
		if text := contentBlockText(u.UserMessageChunk.Content); text != "" {
			events = append(events, Event{Kind: EventMessage, Text: text})
		}
	}
	if u.AgentMessageChunk != nil {
		msgID := ""
		if u.AgentMessageChunk.MessageId != nil {
			msgID = string(*u.AgentMessageChunk.MessageId)
		}
		if text := contentBlockText(u.AgentMessageChunk.Content); text != "" {
			events = append(events, Event{Kind: EventMessage, Text: text, MessageID: msgID})
		}
	}
	if u.AgentThoughtChunk != nil {
		msgID := ""
		if u.AgentThoughtChunk.MessageId != nil {
			msgID = string(*u.AgentThoughtChunk.MessageId)
		}
		if text := contentBlockText(u.AgentThoughtChunk.Content); text != "" {
			events = append(events, Event{Kind: EventThought, Text: text, MessageID: msgID})
		}
	}
	if u.ToolCall != nil {
		events = append(events, Event{Kind: EventToolCall, Tool: toolCallFromNew(u.ToolCall)})
	}
	if u.ToolCallUpdate != nil {
		events = append(events, Event{Kind: EventToolUpdate, Tool: toolCallFromUpdate(u.ToolCallUpdate)})
	}
	if u.Plan != nil {
		items := make([]PlanItem, 0, len(u.Plan.Entries))
		for _, e := range u.Plan.Entries {
			items = append(items, PlanItem{
				Content:  e.Content,
				Priority: string(e.Priority),
				Status:   string(e.Status),
			})
		}
		events = append(events, Event{Kind: EventPlan, Plan: items})
	}
	if u.UsageUpdate != nil {
		usage := &Usage{Used: u.UsageUpdate.Used, Size: u.UsageUpdate.Size}
		if u.UsageUpdate.Cost != nil {
			usage.Cost = u.UsageUpdate.Cost.Amount
			usage.Currency = u.UsageUpdate.Cost.Currency
		}
		events = append(events, Event{Kind: EventUsage, Usage: usage})
	}
	if u.CurrentModeUpdate != nil {
		events = append(events, Event{Kind: EventMode, Text: string(u.CurrentModeUpdate.CurrentModeId)})
	}
	if u.Notice != nil {
		desc := ""
		if u.Notice.Description != nil {
			desc = *u.Notice.Description
		}
		events = append(events, Event{
			Kind:     EventNotice,
			Text:     u.Notice.Title,
			Detail:   desc,
			Severity: string(u.Notice.Severity),
		})
	}
	if u.SessionInfoUpdate != nil {
		if title, ok := u.SessionInfoUpdate.Title.Value(); ok && strings.TrimSpace(title) != "" {
			events = append(events, Event{Kind: EventNotice, Text: "session: " + title})
		}
	}
	return events
}

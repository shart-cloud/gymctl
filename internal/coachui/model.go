// Package coachui renders streaming ACP session updates as a live, animated
// Bubble Tea "agent stage": thoughts, plans, tool-call timelines, markdown
// answers, usage meters, and model-authored generative UI components (gym_ui).
package coachui

import (
	"encoding/json"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"gymctl/internal/agent"
	"gymctl/internal/gymui"
)

// EventMsg delivers one structured ACP event to the Bubble Tea model.
type EventMsg struct {
	Event agent.Event
}

// Tool is a live tool-call card in a coach turn.
type Tool struct {
	Call         agent.ToolCall
	CreatedFrame int
	UpdatedFrame int
}

// UIBlock is a generative UI component emitted by the model through gym_ui.
type UIBlock struct {
	Spec         gymui.Spec
	CreatedFrame int
	ToolID       string
}

// Turn is one learner question + streamed coach response.
type Turn struct {
	User  string
	Tier  int
	Done  bool
	Err   string
	Frame int

	StartedFrame int
	DoneFrame    int

	Thought             strings.Builder
	ThoughtUpdatedFrame int
	Message             strings.Builder
	MessageUpdatedFrame int

	// Reuse the rendered reply while the animation clock advances.
	renderedSource string
	renderedWidth  int
	renderedLines  []string

	Plan      []agent.PlanItem
	PlanFrame int

	Tools    []Tool
	UI       []UIBlock
	uiByTool map[string]int
	skipTool map[string]bool

	Notices      []string
	Mode         string
	Usage        *agent.Usage
	UsageFrame   int
	LastActivity int
}

// Model is the Bubble Tea component state for the coach transcript.
type Model struct {
	Turns        []Turn
	Frame        int
	Width        int
	Height       int
	ShowThoughts bool
	Scroll       int // lines scrolled up from the bottom (0 = follow tail)
	Active       bool
}

// NewModel creates an empty coach UI component.
func NewModel() Model {
	return Model{Width: 56, Height: 24}
}

// SetSize updates the default viewport size.
func (m *Model) SetSize(w, h int) {
	if w > 0 {
		m.Width = w
	}
	if h > 0 {
		m.Height = h
	}
}

// Step advances the animation frame.
func (m *Model) Step() {
	m.Frame++
}

// StartTurn appends a learner question and opens a new streaming coach turn.
func (m *Model) StartTurn(question string) {
	m.Turns = append(m.Turns, Turn{
		User:         question,
		Frame:        m.Frame,
		StartedFrame: m.Frame,
		uiByTool:     map[string]int{},
		skipTool:     map[string]bool{},
		LastActivity: m.Frame,
	})
	m.Active = true
	m.Scroll = 0
}

func (m *Model) ensureTurn() *Turn {
	if len(m.Turns) == 0 {
		m.Turns = append(m.Turns, Turn{
			Frame:        m.Frame,
			StartedFrame: m.Frame,
			uiByTool:     map[string]int{},
			skipTool:     map[string]bool{},
		})
	}
	t := &m.Turns[len(m.Turns)-1]
	if t.uiByTool == nil {
		t.uiByTool = map[string]int{}
	}
	if t.skipTool == nil {
		t.skipTool = map[string]bool{}
	}
	// A late event arriving after FinishTurn should still land in the turn it
	// belongs to; only start a fresh turn if the previous one had a different
	// question and is already marked done with a streaming chunk.
	return t
}

// ApplyEvent merges one ACP event into the active turn.
func (m *Model) ApplyEvent(ev agent.Event) {
	t := m.ensureTurn()
	t.LastActivity = m.Frame
	switch ev.Kind {
	case agent.EventMessage:
		if ev.Text != "" {
			t.Message.WriteString(ev.Text)
			t.MessageUpdatedFrame = m.Frame
		}
	case agent.EventThought:
		if ev.Text != "" {
			t.Thought.WriteString(ev.Text)
			t.ThoughtUpdatedFrame = m.Frame
		}
	case agent.EventToolCall:
		if ev.Tool == nil {
			return
		}
		m.applyToolCall(t, *ev.Tool)
	case agent.EventToolUpdate:
		if ev.Tool == nil {
			return
		}
		m.applyToolUpdate(t, *ev.Tool)
	case agent.EventPlan:
		t.Plan = append([]agent.PlanItem(nil), ev.Plan...)
		t.PlanFrame = m.Frame
	case agent.EventUsage:
		if ev.Usage != nil {
			u := *ev.Usage
			t.Usage = &u
			t.UsageFrame = m.Frame
		}
	case agent.EventMode:
		t.Mode = ev.Text
	case agent.EventNotice:
		line := strings.TrimSpace(ev.Text)
		if ev.Detail != "" {
			if line != "" {
				line += " — " + strings.TrimSpace(ev.Detail)
			} else {
				line = strings.TrimSpace(ev.Detail)
			}
		}
		if line != "" {
			t.Notices = append(t.Notices, line)
		}
	case agent.EventDone:
		t.Done = true
		t.DoneFrame = m.Frame
		m.Active = false
	}
}

func cloneRaw(b json.RawMessage) json.RawMessage {
	if len(b) == 0 {
		return nil
	}
	return append(json.RawMessage(nil), b...)
}

func cloneToolCall(tc agent.ToolCall) agent.ToolCall {
	out := tc
	out.RawInput = cloneRaw(tc.RawInput)
	out.RawOutput = cloneRaw(tc.RawOutput)
	out.Content = append([]agent.ToolContent(nil), tc.Content...)
	out.Locations = append([]string(nil), tc.Locations...)
	return out
}

func mergeToolCall(dst *agent.ToolCall, patch agent.ToolCall) {
	if patch.ID != "" {
		dst.ID = patch.ID
	}
	if patch.Name != "" {
		dst.Name = patch.Name
	}
	if patch.Title != "" {
		dst.Title = patch.Title
	}
	if patch.Kind != "" {
		dst.Kind = patch.Kind
	}
	if patch.Status != "" {
		dst.Status = patch.Status
	}
	if len(patch.RawInput) > 0 {
		dst.RawInput = cloneRaw(patch.RawInput)
	}
	if len(patch.RawOutput) > 0 {
		dst.RawOutput = cloneRaw(patch.RawOutput)
	}
	if len(patch.Content) > 0 {
		dst.Content = append([]agent.ToolContent(nil), patch.Content...)
	}
	if len(patch.Locations) > 0 {
		dst.Locations = append([]string(nil), patch.Locations...)
	}
}

func (m *Model) applyToolCall(t *Turn, tc agent.ToolCall) {
	if tc.ID == "" {
		tc.ID = fmt.Sprintf("tool-%d", len(t.Tools)+1)
	}
	if gymui.IsUICall(tc.Name, tc.Title) {
		if spec, err := gymui.Parse(tc.RawInput); err == nil {
			if idx, ok := t.uiByTool[tc.ID]; ok {
				t.UI[idx].Spec = spec
			} else {
				t.UI = append(t.UI, UIBlock{Spec: spec, CreatedFrame: m.Frame, ToolID: tc.ID})
				t.uiByTool[tc.ID] = len(t.UI) - 1
			}
		} else {
			t.Notices = append(t.Notices, "gym_ui component could not be decoded")
		}
		t.skipTool[tc.ID] = true
		return
	}
	for i := range t.Tools {
		if t.Tools[i].Call.ID == tc.ID {
			mergeToolCall(&t.Tools[i].Call, tc)
			t.Tools[i].UpdatedFrame = m.Frame
			return
		}
	}
	t.Tools = append(t.Tools, Tool{
		Call:         cloneToolCall(tc),
		CreatedFrame: m.Frame,
		UpdatedFrame: m.Frame,
	})
}

func (m *Model) applyToolUpdate(t *Turn, patch agent.ToolCall) {
	if patch.ID == "" {
		return
	}
	if idx, ok := t.uiByTool[patch.ID]; ok {
		if len(patch.RawInput) > 0 {
			if spec, err := gymui.Parse(patch.RawInput); err == nil {
				t.UI[idx].Spec = spec
				t.UI[idx].CreatedFrame = m.Frame
			}
		}
		return
	}
	if t.skipTool[patch.ID] {
		return
	}
	for i := range t.Tools {
		if t.Tools[i].Call.ID == patch.ID {
			mergeToolCall(&t.Tools[i].Call, patch)
			t.Tools[i].UpdatedFrame = m.Frame
			return
		}
	}
	t.Tools = append(t.Tools, Tool{
		Call:         cloneToolCall(patch),
		CreatedFrame: m.Frame,
		UpdatedFrame: m.Frame,
	})
}

// FinishTurn marks the latest turn complete. If no streamed message chunks
// arrived, reply is used as a fallback body.
func (m *Model) FinishTurn(reply string, tier int, err error) {
	m.Active = false
	if len(m.Turns) == 0 {
		return
	}
	t := &m.Turns[len(m.Turns)-1]
	t.Done = true
	t.DoneFrame = m.Frame
	t.LastActivity = m.Frame
	if tier > 0 {
		t.Tier = tier
	}
	if err != nil {
		t.Err = err.Error()
		return
	}
	if strings.TrimSpace(t.Message.String()) == "" && strings.TrimSpace(reply) != "" {
		t.Message.WriteString(reply)
		t.MessageUpdatedFrame = m.Frame
	}
}

// ScrollBy scrolls the transcript. Positive deltas move toward older content.
func (m *Model) ScrollBy(delta int) {
	if delta == 0 {
		return
	}
	m.Scroll += delta
	if m.Scroll < 0 {
		m.Scroll = 0
	}
}

// PageBy scrolls one viewport page up (dir > 0) or down.
func (m *Model) PageBy(dir int) {
	page := m.Height - 4
	if page < 4 {
		page = 4
	}
	if dir > 0 {
		m.ScrollBy(page)
	} else {
		m.ScrollBy(-page)
	}
}

// ToggleThoughts expands or collapses the reasoning ribbon.
func (m *Model) ToggleThoughts() {
	m.ShowThoughts = !m.ShowThoughts
}

// LatestText returns the most recent coach message text (for clipboard yank).
func (m Model) LatestText() string {
	for i := len(m.Turns) - 1; i >= 0; i-- {
		if s := strings.TrimSpace(m.Turns[i].Message.String()); s != "" {
			return s
		}
	}
	return ""
}

// Update lets the component own EventMsg delivery when embedded directly.
func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	switch msg := msg.(type) {
	case EventMsg:
		m.ApplyEvent(msg.Event)
		return m, nil
	case tea.KeyPressMsg:
		switch msg.String() {
		case "t":
			m.ToggleThoughts()
		case "up", "k":
			m.ScrollBy(3)
		case "down", "j":
			m.ScrollBy(-3)
		case "pgup":
			m.PageBy(1)
		case "pgdown":
			m.PageBy(-1)
		case "end", "G":
			m.Scroll = 0
		}
	}
	return m, nil
}

// PushNotice appends a system notice line to the latest turn (creating one if
// needed) for out-of-band info such as /check results.
func (m *Model) PushNotice(text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	if len(m.Turns) == 0 {
		m.StartTurn("")
		m.Active = false
		t := &m.Turns[0]
		t.Done = true
		t.DoneFrame = m.Frame
	}
	t := &m.Turns[len(m.Turns)-1]
	t.Notices = append(t.Notices, text)
	t.LastActivity = m.Frame
}

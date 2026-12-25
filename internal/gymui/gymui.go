// Package gymui defines the schema for generative UI components that the coach
// model can emit through the gym_ui MCP tool. The same types are decoded from
// ACP tool calls and rendered by internal/coachui inside Bubble Tea.
package gymui

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Component kinds supported by the coach UI renderer.
const (
	KindCard      = "card"
	KindCallout   = "callout"
	KindChecklist = "checklist"
	KindKV        = "kv"
	KindCode      = "code"
	KindMeter     = "meter"
	KindLadder    = "ladder"
)

// Tones map onto the coachui palette.
const (
	ToneInfo    = "info"
	ToneHint    = "hint"
	ToneSuccess = "success"
	ToneWarn    = "warn"
	ToneDanger  = "danger"
)

// Item is one row in a checklist, key/value grid, or protocol ladder.
type Item struct {
	Label  string `json:"label,omitempty" jsonschema:"Short row label"`
	Value  string `json:"value,omitempty" jsonschema:"Short value or right-hand text"`
	Detail string `json:"detail,omitempty" jsonschema:"Optional secondary explanation"`
	State  string `json:"state,omitempty" jsonschema:"Checklist/ladder state: todo, doing, done, warn, fail"`
}

// Spec is a typed generative UI component the model asks the client to draw.
type Spec struct {
	Kind    string `json:"kind" jsonschema:"Component: card, callout, checklist, kv, code, meter, or ladder"`
	Title   string `json:"title,omitempty" jsonschema:"Component heading"`
	Body    string `json:"body,omitempty" jsonschema:"Concise prose body (no answer spoilers)"`
	Tone    string `json:"tone,omitempty" jsonschema:"Visual tone: info, hint, success, warn, or danger"`
	Items   []Item `json:"items,omitempty" jsonschema:"Rows for checklist, kv, or ladder"`
	Code    string `json:"code,omitempty" jsonschema:"Code or command snippet for code components"`
	Lang    string `json:"lang,omitempty" jsonschema:"Optional label for a code block (bash, tshark, json, ...)"`
	Percent int    `json:"percent,omitempty" jsonschema:"0-100 fill for meter components"`
	Footer  string `json:"footer,omitempty" jsonschema:"Optional short caption"`
}

// Normalize applies safe defaults and bounds to a model-authored component.
func Normalize(s Spec) Spec {
	s.Kind = strings.ToLower(strings.TrimSpace(s.Kind))
	switch s.Kind {
	case KindCard, KindCallout, KindChecklist, KindKV, KindCode, KindMeter, KindLadder:
	default:
		s.Kind = KindCard
	}
	s.Tone = strings.ToLower(strings.TrimSpace(s.Tone))
	switch s.Tone {
	case ToneInfo, ToneHint, ToneSuccess, ToneWarn, ToneDanger:
	default:
		s.Tone = ToneInfo
	}
	if s.Percent < 0 {
		s.Percent = 0
	}
	if s.Percent > 100 {
		s.Percent = 100
	}
	if len(s.Items) > 12 {
		s.Items = s.Items[:12]
	}
	return s
}

// Validate checks that a spec has enough content to render usefully.
func Validate(s Spec) error {
	s = Normalize(s)
	if s.Kind == KindCode && strings.TrimSpace(s.Code) == "" {
		return fmt.Errorf("gym_ui code component requires code")
	}
	if (s.Kind == KindChecklist || s.Kind == KindKV || s.Kind == KindLadder) && len(s.Items) == 0 {
		return fmt.Errorf("gym_ui %s component requires items", s.Kind)
	}
	return nil
}

// Parse decodes raw JSON from an ACP tool call. It tolerates both a flat args
// object and an object nested under "arguments" / "input".
func Parse(raw json.RawMessage) (Spec, error) {
	if len(strings.TrimSpace(string(raw))) == 0 {
		return Spec{}, fmt.Errorf("empty gym_ui payload")
	}
	var spec Spec
	if err := json.Unmarshal(raw, &spec); err == nil && (spec.Kind != "" || spec.Title != "" || spec.Body != "" || len(spec.Items) > 0 || spec.Code != "") {
		return Normalize(spec), nil
	}
	var wrapper struct {
		Arguments json.RawMessage `json:"arguments"`
		Input     json.RawMessage `json:"input"`
	}
	if err := json.Unmarshal(raw, &wrapper); err == nil {
		for _, nested := range []json.RawMessage{wrapper.Arguments, wrapper.Input} {
			if len(nested) > 0 {
				if err := json.Unmarshal(nested, &spec); err == nil {
					return Normalize(spec), nil
				}
			}
		}
	}
	return Spec{}, fmt.Errorf("could not decode gym_ui payload")
}

// IsUICall reports whether an ACP tool call is a gym_ui generative component
// call (checking both the programmatic name and the display title).
func IsUICall(name, title string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	t := strings.ToLower(strings.TrimSpace(title))
	return n == "gym_ui" || strings.Contains(n, "gym_ui") || t == "gymctl: gym_ui" || strings.HasPrefix(t, "gym_ui")
}

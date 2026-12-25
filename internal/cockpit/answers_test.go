package cockpit

import (
	"strings"
	"testing"

	"gymctl/internal/scenario"
)

func TestAnswerPanelListsEveryAcceptedChoiceValue(t *testing.T) {
	ex := &scenario.Exercise{}
	ex.Spec.Answers = &scenario.AnswerSpec{Fields: []scenario.AnswerField{{Key: "scan_type", Prompt: "Scan type", Type: "choice", Choices: []scenario.AnswerChoice{
		{Key: "A", Text: "TCP connect scan", Value: "connect"}, {Key: "B", Text: "SYN scan", Value: "syn"},
	}}}}
	editor := NewAnswerEditor(ex, nil, func(map[string]string) error { return nil })
	view := editor.View(60, 20, true)
	for _, want := range []string{"A  TCP connect scan  (or connect)", "B  SYN scan  (or syn)"} {
		if !strings.Contains(view, want) {
			t.Fatalf("answers panel does not show %q:\n%s", want, view)
		}
	}
	if msg := editor.Set("scan_type=udp"); !strings.Contains(msg, "A (connect / TCP connect scan)") || !strings.Contains(msg, "B (syn / SYN scan)") {
		t.Fatalf("rejection = %q", msg)
	}
	if msg := editor.Set("scan_type=syn"); !strings.HasPrefix(msg, "Saved") || editor.answerValues["scan_type"] != "B" {
		t.Fatalf("value input: %q %v", msg, editor.answerValues)
	}
}

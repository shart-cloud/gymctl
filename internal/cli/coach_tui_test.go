package cli

import (
	"strings"
	"testing"

	"bloomfx.dev/bloom"
	"github.com/charmbracelet/x/ansi"

	"gymctl/internal/coachui"
)

func testCoachTUIModel() coachTUIModel {
	focus := &bloom.Focus{}
	m := coachTUIModel{
		deck:      coachui.NewModel(),
		tier:      1,
		title:     "Decode the header fields by hand",
		name:      "gx-ia-decode-fields-001",
		backendID: "claude",
		focus:     focus,
		helpOpen:  true,
	}
	m.ui = bloom.New(bloom.WithFocus(focus))
	return m
}

func TestCoachTUILayoutAndHelpModal(t *testing.T) {
	m := testCoachTUIModel()
	m.width, m.height = 110, 32
	rendered := ansi.Strip(bloom.Render(110, 32, m.layout()))
	for _, want := range []string{"GYMCTL COACH", "/deeper", "enter"} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("coach layout missing %q:\n%s", want, rendered)
		}
	}
	help := ansi.Strip(bloom.Render(100, 32, m.helpNode()))
	for _, want := range []string{"GYMCTL COACH", "STREAM", "COMMANDS", "gym_ui", "close help"} {
		if !strings.Contains(help, want) {
			t.Fatalf("coach help missing %q:\n%s", want, help)
		}
	}
}

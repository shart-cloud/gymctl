package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

func TestPaletteSearchAndSize(t *testing.T) {
	p, _ := OpenPalette([]Command{{ID: "check", Label: "Check solution", Shortcut: "Ctrl+K"}, {ID: "coach", Label: "Ask the coach", Shortcut: "Ctrl+T"}}, true)
	p.Key(tea.KeyPressMsg{Code: tea.KeyUp})
	if id, closed := p.Key(tea.KeyPressMsg{Code: tea.KeyEnter}); !closed || id != "coach" {
		t.Fatal(id)
	}
	for _, query := range []string{"missing", "界", "SOL check"} {
		p.Key(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
		for _, r := range query {
			p.Key(tea.KeyPressMsg{Code: r, Text: string(r)})
		}
		for _, size := range [][2]int{{12, 4}, {22, 8}, {40, 11}, {80, 24}} {
			w, h := size[0], size[1]
			body := p.Overlay("", w, h)
			if lipgloss.Width(body) > w || lipgloss.Height(body) > h {
				t.Fatalf("%dx%d overflow: %q", w, h, body)
			}
		}
		id, closed := p.Key(tea.KeyPressMsg{Code: tea.KeyEnter})
		if query == "SOL check" {
			if !closed || id != "check" {
				t.Fatalf("search: %s", id)
			}
		} else if closed || id != "" || !strings.Contains(p.Overlay("", 80, 24), "No matches") {
			t.Fatalf("query %q id %q closed %v overlay %q", query, id, closed, p.Overlay("", 80, 24))
		}
	}
}

func TestEntranceStops(t *testing.T) {
	t.Setenv("GYMCTL_REDUCED_MOTION", "")
	e, _ := StartEntrance(false)
	if e.Advance(EntranceFrame{&Entrance{}}) != nil || e.Offset() != 3 {
		t.Fatal("stale frame advanced animation")
	}
	for range 3 {
		e.Advance(EntranceFrame{e})
	}
	if e.Offset() != 0 || e.Advance(EntranceFrame{e}) != nil {
		t.Fatal("animation did not settle")
	}
	t.Setenv("GYMCTL_REDUCED_MOTION", "1")
	if e, cmd := StartEntrance(false); cmd != nil || e.Offset() != 0 {
		t.Fatal("motion enabled")
	}
}

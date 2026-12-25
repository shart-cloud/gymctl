package cli

import (
	"io"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"gymctl/internal/scenario"
)

func TestChooseCoachExercise(t *testing.T) {
	names := []string{"jerry-broken-layers", "gx-ia-tls", "gx-ia-smtp"}
	for _, tt := range []struct{ name, input, want string }{
		{"filtered number", "GX-IA\n2\n", "gx-ia-smtp"},
		{"retry", "missing\ntls\n1\n", "gx-ia-tls"},
		{"exact", "gx-ia-tls\n", "gx-ia-tls"},
		{"cancel", "\n", ""},
		{"eof", "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := choosePlainCoachExercise(strings.NewReader(tt.input), io.Discard, names)
			if err != nil || got != tt.want {
				t.Fatalf("got %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func TestCoachPickerFuzzyNavigation(t *testing.T) {
	var entries []scenario.CatalogEntry
	for _, name := range []string{"other", "gx-ia-decode-fields", "gx-ia-decode-options"} {
		ex := &scenario.Exercise{}
		ex.Metadata.Name = name
		entries = append(entries, scenario.CatalogEntry{Exercise: ex})
	}
	entries[0].Exercise.Metadata.Title = "Traffic analysis"
	entries[0].Exercise.Spec.Tags = []string{"packet"}
	m := newCoachPicker(entries)
	m.Update(tea.WindowSizeMsg{Width: 48, Height: 12})
	m.Update(tea.PasteMsg{Content: "gxiadc"})
	if len(m.matches) != 2 {
		t.Fatalf("unexpected matches %v", m.matches)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	want := entries[m.matches[1]].Exercise.Metadata.Name
	if !strings.Contains(m.View().Content, want) {
		t.Fatal("selection off screen")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.selected != want {
		t.Fatalf("selected %q, want %q", m.selected, want)
	}
	for _, query := range []string{"trffc", "pckt", "zzz"} {
		m := newCoachPicker(entries)
		m.Update(tea.PasteMsg{Content: query})
		m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		if (query == "zzz" && m.selected != "") || (query != "zzz" && m.selected != "other") {
			t.Fatalf("%q selected %q", query, m.selected)
		}
	}
}

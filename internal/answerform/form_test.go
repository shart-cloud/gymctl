package answerform

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"gymctl/internal/scenario"
)

func formFields() []scenario.AnswerField {
	return []scenario.AnswerField{
		{Key: "c2_domain", Type: "text"},
		{Key: "scan_type", Type: "choice", Choices: []scenario.AnswerChoice{
			{Key: "A", Text: "connect"}, {Key: "B", Text: "syn"}, {Key: "C", Text: "udp"},
		}},
		{Key: "proof", Type: "file_sha256", FilePath: "x.bin"},
	}
}

func press(m Model, keys ...tea.KeyPressMsg) Model {
	for _, k := range keys {
		next, _ := m.Update(k)
		m = next.(Model)
	}
	return m
}

func typed(s string) []tea.KeyPressMsg {
	var keys []tea.KeyPressMsg
	for _, r := range s {
		keys = append(keys, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	return keys
}

var (
	enter     = tea.KeyPressMsg{Code: tea.KeyEnter}
	down      = tea.KeyPressMsg{Code: tea.KeyDown}
	up        = tea.KeyPressMsg{Code: tea.KeyUp}
	backspace = tea.KeyPressMsg{Code: tea.KeyBackspace}
	esc       = tea.KeyPressMsg{Code: tea.KeyEscape}
)

func TestFormTypesTextAndPicksChoices(t *testing.T) {
	m := New("t", formFields(), map[string]string{"scan_type": "syn"})
	if len(m.fields) != 2 {
		t.Fatalf("file fields must be skipped, got %d fields", len(m.fields))
	}
	if m.values["scan_type"] != "B" {
		t.Fatalf("prefilled choice = %q, want B", m.values["scan_type"])
	}

	m = press(m, typed("evil.exampleX")...)
	m = press(m, backspace, enter)
	if m.values["c2_domain"] != "evil.example" || m.focus != 1 {
		t.Fatalf("after typing: value=%q focus=%d", m.values["c2_domain"], m.focus)
	}

	m = press(m, down)
	if m.values["scan_type"] != "C" {
		t.Fatalf("down from B = %q, want C", m.values["scan_type"])
	}
	m = press(m, up, up)
	if m.values["scan_type"] != "A" {
		t.Fatalf("up twice from C = %q, want A", m.values["scan_type"])
	}
	m = press(m, typed("b")...)
	if m.values["scan_type"] != "B" {
		t.Fatalf("typing b = %q, want B", m.values["scan_type"])
	}
	m = press(m, typed("z")...)
	if m.values["scan_type"] != "B" || m.message == "" {
		t.Fatalf("an unknown letter must keep B and explain: value=%q message=%q", m.values["scan_type"], m.message)
	}

	m = press(m, enter)
	if !m.Submitted() {
		t.Fatal("enter on the last field should submit")
	}
	if got := m.Values(); got["c2_domain"] != "evil.example" || got["scan_type"] != "B" {
		t.Fatalf("Values() = %v", got)
	}
}

func TestFormEscapeCancels(t *testing.T) {
	m := press(New("t", formFields(), nil), typed("x")...)
	m = press(m, esc)
	if m.Submitted() {
		t.Fatal("esc must cancel, not submit")
	}
}

func TestFormListsEveryAcceptedChoiceValue(t *testing.T) {
	fields := []scenario.AnswerField{{Key: "scan_type", Type: "choice", Choices: []scenario.AnswerChoice{
		{Key: "A", Text: "TCP connect scan", Value: "connect"}, {Key: "B", Text: "SYN scan", Value: "syn"},
	}}}
	m := New("t", fields, nil)
	view := m.View().Content
	for _, want := range []string{"A  TCP connect scan  (or connect)", "B  SYN scan  (or syn)"} {
		if !strings.Contains(view, want) {
			t.Fatalf("form does not show %q:\n%s", want, view)
		}
	}
	m = press(m, typed("z")...)
	if !strings.Contains(m.message, "A (connect / TCP connect scan)") || !strings.Contains(m.message, "B (syn / SYN scan)") {
		t.Fatalf("message = %q", m.message)
	}
}

func TestFormShowsAcceptedFormsForTypedFields(t *testing.T) {
	fields := []scenario.AnswerField{
		{Key: "first_contact_utc", Type: scenario.TypeUTCTimestamp},
		{Key: "c2_domain", Type: scenario.TypeHostname},
		{Key: "note", Type: "text"},
	}
	m := New("t", fields, nil)
	view := m.View().Content
	if !strings.Contains(view, "YYYY-MM-DDTHH:MM:SSZ") || strings.Contains(view, "trailing dot") {
		t.Fatalf("the focused field's hint, and only that one, should show:\n%s", view)
	}
	m = press(m, typed("2025-11-02 02:30:14")...)
	m = press(m, enter)
	if view = m.View().Content; !strings.Contains(view, "trailing dot") {
		t.Fatalf("the host name hint should show once that field is focused:\n%s", view)
	}
	m = press(m, typed("Evil.Example.")...)
	m = press(m, enter, enter)
	if got := m.Values(); !m.Submitted() || got["first_contact_utc"] != "2025-11-02 02:30:14" || got["c2_domain"] != "Evil.Example." {
		t.Fatalf("values = %+v submitted = %v", got, m.Submitted())
	}
}

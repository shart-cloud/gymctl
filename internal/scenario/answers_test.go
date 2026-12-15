package scenario

import (
	"strings"
	"testing"
)

func TestAnswerEnvVar(t *testing.T) {
	tests := []struct{ key, want string }{
		{"c2_domain", "ANSWER_C2_DOMAIN"},
		{"tcp-window.scale", "ANSWER_TCP_WINDOW_SCALE"},
		{" ip_id ", "ANSWER_IP_ID"},
	}
	for _, tt := range tests {
		if got := AnswerEnvVar(tt.key); got != tt.want {
			t.Errorf("AnswerEnvVar(%q) = %q, want %q", tt.key, got, tt.want)
		}
	}
}

func TestMatchChoice(t *testing.T) {
	f := AnswerField{Type: "choice", Choices: []AnswerChoice{
		{Key: "A", Text: "TCP connect scan", Value: "connect"},
		{Key: "B", Text: "SYN scan", Value: "syn"},
	}}
	for _, in := range []string{"b", " B ", "syn", "SYN scan"} {
		if c, ok := f.MatchChoice(in); !ok || c.Key != "B" {
			t.Errorf("MatchChoice(%q) = %+v, %v; want B", in, c, ok)
		}
	}
	if _, ok := f.MatchChoice("udp"); ok {
		t.Error("MatchChoice(udp) matched a choice")
	}
}

func TestValidateAnswerSpec(t *testing.T) {
	two := []AnswerChoice{{Key: "A", Text: "yes"}, {Key: "B", Text: "no"}}
	tests := []struct {
		name    string
		fields  []AnswerField
		wantErr string
	}{
		{name: "valid", fields: []AnswerField{{Key: "df", Type: "choice", Choices: two, Expect: &AnswerExpect{Value: "yes"}}, {Key: "ttl", Type: "int"}}},
		{name: "duplicate key", fields: []AnswerField{{Key: "a"}, {Key: "a"}}, wantErr: "duplicate key"},
		{name: "same env var", fields: []AnswerField{{Key: "ip-id"}, {Key: "ip_id"}}, wantErr: "both map to ANSWER_IP_ID"},
		{name: "unknown type", fields: []AnswerField{{Key: "a", Type: "float"}}, wantErr: "unknown type"},
		{name: "one choice", fields: []AnswerField{{Key: "a", Type: "choice", Choices: two[:1]}}, wantErr: "at least 2"},
		{name: "choices without type", fields: []AnswerField{{Key: "a", Choices: two}}, wantErr: "need type: choice"},
		{name: "expected not a choice", fields: []AnswerField{{Key: "a", Type: "choice", Choices: two, Expect: &AnswerExpect{Value: "C"}}}, wantErr: "not one of the choices"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateAnswerSpec(&AnswerSpec{Fields: tt.fields})
			if tt.wantErr == "" && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("err = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

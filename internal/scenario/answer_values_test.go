package scenario

import (
	"strings"
	"testing"
)

func TestParseAnswerInt(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		want    int64
		wantErr bool
	}{
		{name: "decimal", in: "53972", want: 53972},
		{name: "hex lower", in: "0xd2d4", want: 53972},
		{name: "hex upper", in: " 0XD2D4 ", want: 53972},
		{name: "negative decimal", in: "-4", want: -4},
		{name: "negative hex", in: "-0x10", want: -16},
		{name: "leading zero stays decimal", in: "010", want: 10},
		{name: "zero", in: "0", want: 0},
		{name: "bare prefix", in: "0x", wantErr: true},
		{name: "hex digits without prefix", in: "d2d4", wantErr: true},
		{name: "binary prefix", in: "0b101", wantErr: true},
		{name: "float", in: "1.5", wantErr: true},
		{name: "empty", in: "  ", wantErr: true},
		{name: "underscores", in: "0x_ff", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseAnswerInt(tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ParseAnswerInt(%q) error = %v, wantErr %t", tt.in, err, tt.wantErr)
			}
			if !tt.wantErr && got != tt.want {
				t.Fatalf("ParseAnswerInt(%q) = %d, want %d", tt.in, got, tt.want)
			}
		})
	}
}

func TestNormalizeAnswer(t *testing.T) {
	yesNo := AnswerField{Key: "is_scan", Type: "choice", Choices: []AnswerChoice{
		{Key: "A", Value: "yes", Text: "Yes"},
		{Key: "B", Value: "no", Text: "No, ordinary traffic"},
	}}
	if got, err := yesNo.NormalizeAnswer(" no "); err != nil || got != "B" {
		t.Fatalf("NormalizeAnswer(no) = %q, %v; want B", got, err)
	}
	_, err := yesNo.NormalizeAnswer("maybe")
	if err == nil {
		t.Fatal("expected an unknown choice to be rejected")
	}
	for _, want := range []string{"is_scan", `"maybe"`, "A (yes)", "B (no / No, ordinary traffic)"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q is missing %q", err, want)
		}
	}

	ipID := AnswerField{Key: "ip_id", Type: "int"}
	if got, err := ipID.NormalizeAnswer("0xd2d4"); err != nil || got != "0xd2d4" {
		t.Fatalf("NormalizeAnswer(0xd2d4) = %q, %v; want the value as typed", got, err)
	}
	if _, err := ipID.NormalizeAnswer("d2d4"); err == nil || !strings.Contains(err.Error(), "0x prefix") || !strings.HasPrefix(err.Error(), "ip_id: ") {
		t.Fatalf("NormalizeAnswer(d2d4) error = %v, want the field and a hint about the 0x prefix", err)
	}
	if strings.Contains(err.Error(), "53972") || strings.Contains(err.Error(), "0xd2d4") {
		t.Fatalf("NormalizeAnswer(d2d4) error = %v cites example values that look like answers", err)
	}
	if got, err := (AnswerField{Key: "note"}).NormalizeAnswer(" free text "); err != nil || got != "free text" {
		t.Fatalf("NormalizeAnswer(text) = %q, %v", got, err)
	}
}

func TestChoiceLineShowsEveryAcceptedInput(t *testing.T) {
	for _, tt := range []struct {
		choice AnswerChoice
		want   string
	}{
		{AnswerChoice{Key: "A", Text: "TCP connect scan", Value: "connect"}, "A  TCP connect scan  (or connect)"},
		{AnswerChoice{Key: "B", Text: "SYN scan"}, "B  SYN scan"},
		{AnswerChoice{Key: "C", Text: "udp", Value: "UDP"}, "C  udp"},
		{AnswerChoice{Key: "D", Text: "none", Value: "d"}, "D  none"},
	} {
		if got := tt.choice.Line(); got != tt.want {
			t.Errorf("Line(%+v) = %q, want %q", tt.choice, got, tt.want)
		}
	}
}

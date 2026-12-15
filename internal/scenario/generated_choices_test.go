package scenario

import (
	"encoding/json"
	"strings"
	"testing"
)

func silkKey(t *testing.T) any {
	t.Helper()
	var key any
	raw := `{"seed": 73377016, "scenario": "silk-flags-beacon",
		"ssh_attacker_ip": "203.0.113.50", "ssh_victim_ip": "10.0.0.22",
		"beacon_host_ip": "10.0.0.31", "beacon_c2_ip": "198.51.100.7",
		"ssh_attempt_count": 40, "decoys": {"c2": ["192.0.2.99", "192.0.2.98"]},
		"ipv6_src": "2001:db8::10", "ipv6_dst": "2001:db8::20", "label": "alpha"}`
	if err := json.Unmarshal([]byte(raw), &key); err != nil {
		t.Fatal(err)
	}
	return key
}

func choiceValues(f AnswerField) []string {
	var out []string
	for _, c := range f.Choices {
		out = append(out, c.Value)
	}
	return out
}

func countValue(values []string, want string) int {
	n := 0
	for _, v := range values {
		if v == want {
			n++
		}
	}
	return n
}

func TestResolveGeneratedChoices(t *testing.T) {
	key := silkKey(t)
	tests := []struct {
		name      string
		field     AnswerField
		want      string
		wantCount int
		check     func(t *testing.T, values []string)
	}{
		{
			name:      "ipv4 draws other addresses from the key",
			field:     AnswerField{Key: "ssh_attacker_ip", Expect: &AnswerExpect{FromKey: ".ssh_attacker_ip"}, Distractors: &AnswerDistractors{}},
			want:      "203.0.113.50",
			wantCount: 4,
			check: func(t *testing.T, values []string) {
				for _, v := range values {
					if valueKind(v) != kindIPv4 {
						t.Errorf("option %q is not an IPv4 address", v)
					}
				}
			},
		},
		{
			name:      "fromKey distractors come first",
			field:     AnswerField{Key: "beacon_c2_ip", Expect: &AnswerExpect{FromKey: ".beacon_c2_ip"}, Distractors: &AnswerDistractors{FromKey: ".decoys.c2", Count: 2}},
			want:      "198.51.100.7",
			wantCount: 3,
			check: func(t *testing.T, values []string) {
				if countValue(values, "192.0.2.99") != 1 || countValue(values, "192.0.2.98") != 1 {
					t.Errorf("options %v do not include both decoys", values)
				}
			},
		},
		{
			name:      "int gets near misses, not other numbers in the key",
			field:     AnswerField{Key: "ssh_attempt_count", Expect: &AnswerExpect{FromKey: ".ssh_attempt_count"}, Distractors: &AnswerDistractors{}},
			want:      "40",
			wantCount: 4,
			check: func(t *testing.T, values []string) {
				if countValue(values, "73377016") != 0 {
					t.Errorf("options %v include the seed", values)
				}
			},
		},
		{
			name:      "ipv6 uses the other address and near misses",
			field:     AnswerField{Key: "ipv6_src", Expect: &AnswerExpect{FromKey: ".ipv6_src"}, Distractors: &AnswerDistractors{}},
			want:      "2001:db8::10",
			wantCount: 4,
			check: func(t *testing.T, values []string) {
				if countValue(values, "2001:db8::20") != 1 {
					t.Errorf("options %v miss the other IPv6 address", values)
				}
			},
		},
		{
			name:      "text without decoys stays a typed answer",
			field:     AnswerField{Key: "label", Expect: &AnswerExpect{FromKey: ".label"}, Distractors: &AnswerDistractors{}},
			wantCount: 0,
		},
		{
			name:      "missing key value stays a typed answer",
			field:     AnswerField{Key: "nope", Expect: &AnswerExpect{FromKey: ".nope"}, Distractors: &AnswerDistractors{}},
			wantCount: 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.field.Type = "choice"
			got := ResolveGeneratedChoices([]AnswerField{tt.field}, key, 42)[0]
			values := choiceValues(got)
			if len(values) != tt.wantCount {
				t.Fatalf("got %d options %v, want %d", len(values), values, tt.wantCount)
			}
			if tt.wantCount == 0 {
				if got.IsMultipleChoice() {
					t.Fatal("field without options reports multiple choice")
				}
				return
			}
			if countValue(values, tt.want) != 1 {
				t.Fatalf("options %v hold the answer %q %d times", values, tt.want, countValue(values, tt.want))
			}
			seen := map[string]bool{}
			for i, c := range got.Choices {
				if c.Key != string(rune('A'+i)) {
					t.Errorf("choice %d key = %q", i, c.Key)
				}
				if seen[c.Value] {
					t.Errorf("duplicate option %q", c.Value)
				}
				seen[c.Value] = true
			}
			if tt.check != nil {
				tt.check(t, values)
			}
		})
	}
}

func TestResolveGeneratedChoicesIsStable(t *testing.T) {
	key := silkKey(t)
	field := AnswerField{Key: "ssh_attacker_ip", Type: "choice", Expect: &AnswerExpect{FromKey: ".ssh_attacker_ip"}, Distractors: &AnswerDistractors{}}
	first := strings.Join(choiceValues(ResolveGeneratedChoices([]AnswerField{field}, key, 7)[0]), ",")
	for range 5 {
		again := strings.Join(choiceValues(ResolveGeneratedChoices([]AnswerField{field}, key, 7)[0]), ",")
		if again != first {
			t.Fatalf("same seed gave %s then %s", first, again)
		}
	}
	if field.Choices != nil {
		t.Fatal("ResolveGeneratedChoices changed its input")
	}
}

func TestValidateDistractors(t *testing.T) {
	fromKey := &AnswerExpect{FromKey: ".ip"}
	tests := []struct {
		name    string
		field   AnswerField
		wantErr string
	}{
		{name: "valid", field: AnswerField{Key: "ip", Type: "choice", Expect: fromKey, Distractors: &AnswerDistractors{Count: 3}}},
		{name: "needs choice type", field: AnswerField{Key: "ip", Expect: fromKey, Distractors: &AnswerDistractors{}}, wantErr: "need type: choice"},
		{name: "needs fromKey", field: AnswerField{Key: "ip", Type: "choice", Expect: &AnswerExpect{Value: "x"}, Distractors: &AnswerDistractors{}}, wantErr: "need expect.fromKey"},
		{name: "not with choices", field: AnswerField{Key: "ip", Type: "choice", Expect: fromKey, Distractors: &AnswerDistractors{}, Choices: []AnswerChoice{{Key: "A", Text: "a"}, {Key: "B", Text: "b"}}}, wantErr: "not both"},
		{name: "count too high", field: AnswerField{Key: "ip", Type: "choice", Expect: fromKey, Distractors: &AnswerDistractors{Count: 12}}, wantErr: "count must be"},
		{name: "bad jq", field: AnswerField{Key: "ip", Type: "choice", Expect: fromKey, Distractors: &AnswerDistractors{FromKey: ".["}}, wantErr: "invalid jq"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateAnswerSpec(&AnswerSpec{Fields: []AnswerField{tt.field}})
			if tt.wantErr == "" && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("err = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestMatchChoiceNormalizesIPv6(t *testing.T) {
	f := AnswerField{Type: "choice", Choices: []AnswerChoice{
		{Key: "A", Text: "2001:db8::10", Value: "2001:db8::10"},
		{Key: "B", Text: "2001:db8::20", Value: "2001:db8::20"},
	}}
	if c, ok := f.MatchChoice("2001:0DB8:0:0:0:0:0:0020"); !ok || c.Key != "B" {
		t.Fatalf("MatchChoice(long form) = %+v, %v; want B", c, ok)
	}
}

package scenario

import (
	"strings"
	"testing"
)

func TestUTCTimeMatches(t *testing.T) {
	tests := []struct {
		name        string
		want, got   string
		ok          bool
		wantProblem string
	}{
		{name: "identical", want: "2025-11-02T02:30:14Z", got: "2025-11-02T02:30:14Z", ok: true},
		{name: "zeek-cut -u offset", want: "2025-11-02T02:30:14Z", got: "2025-11-02T02:30:14+0000", ok: true},
		{name: "colon offset", want: "2025-11-02T02:30:14Z", got: "2025-11-02T02:30:14+00:00", ok: true},
		{name: "space and no zone", want: "2025-11-02T02:30:14Z", got: "2025-11-02 02:30:14", ok: true},
		{name: "space and UTC", want: "2025-11-02T02:30:14Z", got: "2025-11-02 02:30:14 UTC", ok: true},
		{name: "lower case", want: "2025-11-02T02:30:14Z", got: "2025-11-02t02:30:14z", ok: true},
		{name: "extra fraction is cut", want: "2025-11-02T02:30:14Z", got: "2025-11-02T02:30:14.987654Z", ok: true},
		{name: "epoch seconds", want: "2025-11-02T02:30:14Z", got: "1762050614", ok: true},
		{name: "epoch with fraction", want: "2025-11-02T02:30:14Z", got: "1762050614.532", ok: true},
		{name: "other offset, same instant", want: "2025-11-02T02:30:14Z", got: "2025-11-01T21:30:14-05:00", ok: true},
		{name: "one second off", want: "2025-11-02T02:30:14Z", got: "2025-11-02T02:30:15Z"},
		{name: "local time without conversion", want: "2025-11-02T02:30:14Z", got: "2025-11-02T02:30:14-05:00"},
		{name: "time of day for a full instant", want: "2025-11-02T02:30:14Z", got: "02:30:14", wantProblem: "date"},
		{name: "fraction kept when expected has one", want: "2025-11-02T02:30:14.532Z", got: "2025-11-02 02:30:14.532901", ok: true},
		{name: "fraction differs", want: "2025-11-02T02:30:14.532Z", got: "2025-11-02T02:30:14.533Z"},
		{name: "fraction missing", want: "2025-11-02T02:30:14.532Z", got: "2025-11-02T02:30:14Z", wantProblem: "fractional"},
		{name: "trailing zeros left out", want: "2025-11-02T02:30:14.500000Z", got: "2025-11-02T02:30:14.5Z", ok: true},
		{name: "expected zeek offset form", want: "2025-11-02T02:30:14+0000", got: "2025-11-02T02:30:14Z", ok: true},
		{name: "time of day", want: "02:30:14", got: "02:30:14", ok: true},
		{name: "time of day with Z and fraction", want: "02:30:14", got: "02:30:14.25Z", ok: true},
		{name: "full instant for a time of day", want: "02:30:14", got: "2025-11-02T02:30:14Z", ok: true},
		{name: "time of day wrong", want: "02:30:14", got: "02:30:41"},
		{name: "minute precision", want: "02:30", got: "02:30:59", ok: true},
		{name: "seconds missing", want: "02:30:14", got: "02:30", wantProblem: "seconds"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			want, err := ParseUTCTime(tc.want)
			if err != nil {
				t.Fatalf("ParseUTCTime(%q): %v", tc.want, err)
			}
			got, err := ParseUTCTime(tc.got)
			if err != nil {
				t.Fatalf("ParseUTCTime(%q): %v", tc.got, err)
			}
			ok, problem := want.Matches(got)
			if ok != tc.ok {
				t.Fatalf("Matches = %v (%q), want %v", ok, problem, tc.ok)
			}
			if tc.wantProblem == "" && problem != "" || !strings.Contains(problem, tc.wantProblem) {
				t.Fatalf("problem = %q, want it to mention %q", problem, tc.wantProblem)
			}
		})
	}
}

func TestParseUTCTimeRejects(t *testing.T) {
	for _, raw := range []string{"", "yesterday", "2025-13-02T02:30:14Z", "2025-02-30T02:30:14Z", "2025-11-02", "25:00:00", "02:61:00", "2025-11-02T02:30:14 PST", "Nov  2 02:30:14", "12345"} {
		if got, err := ParseUTCTime(raw); err == nil {
			t.Errorf("ParseUTCTime(%q) = %+v, want an error", raw, got)
		}
	}
}

func TestNormalizeHostname(t *testing.T) {
	for raw, want := range map[string]string{
		"evil.example":       "evil.example",
		"Evil.Example.":      "evil.example",
		"  UPDATE.cdn.test ": "update.cdn.test",
		"localhost":          "localhost",
	} {
		if got, err := NormalizeHostname(raw); err != nil || got != want {
			t.Errorf("NormalizeHostname(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{"", ".", "http://evil.example", "evil.example/path", "evil.example:8080", "evil example", `"evil.example"`} {
		if got, err := NormalizeHostname(raw); err == nil {
			t.Errorf("NormalizeHostname(%q) = %q, want an error", raw, got)
		}
	}
	// Only one trailing dot is dropped.
	if got, _ := NormalizeHostname("evil.example.."); got != "evil.example." {
		t.Errorf("two trailing dots normalized to %q", got)
	}
}

func TestNormalizeAnswerTolerantTypes(t *testing.T) {
	when := AnswerField{Key: "first_contact_utc", Type: TypeUTCTimestamp}
	if got, err := when.NormalizeAnswer(" 2025-11-02T02:30:14+0000 "); err != nil || got != "2025-11-02T02:30:14+0000" {
		t.Fatalf("NormalizeAnswer = %q, %v; want the value as typed", got, err)
	}
	_, err := when.NormalizeAnswer("around half two")
	if err == nil || !strings.HasPrefix(err.Error(), "first_contact_utc: ") || !strings.Contains(err.Error(), "YYYY-MM-DDTHH:MM:SSZ") {
		t.Fatalf("error = %v, want the field and the accepted form", err)
	}
	host := AnswerField{Key: "c2_domain", Type: TypeHostname}
	if got, err := host.NormalizeAnswer("Evil.Example."); err != nil || got != "Evil.Example." {
		t.Fatalf("NormalizeAnswer = %q, %v; want the value as typed", got, err)
	}
	if _, err := host.NormalizeAnswer("http://evil.example/"); err == nil || !strings.Contains(err.Error(), "c2_domain") || !strings.Contains(err.Error(), "scheme") {
		t.Fatalf("error = %v, want the field and what to leave out", err)
	}
	for _, f := range []AnswerField{when, host, {Key: "n", Type: "int"}} {
		if f.InputHint() == "" {
			t.Errorf("%s has no input hint", f.Type)
		}
	}
	if (AnswerField{Key: "note"}).InputHint() != "" {
		t.Error("free text needs no input hint")
	}
}

func TestValidateAnswerSpecTolerantTypes(t *testing.T) {
	spec := func(fieldType string, value any) *AnswerSpec {
		return &AnswerSpec{Fields: []AnswerField{{Key: "k", Type: fieldType, Expect: &AnswerExpect{Value: value}}}}
	}
	for _, ok := range []*AnswerSpec{
		spec(TypeUTCTimestamp, "2025-11-02T02:30:14Z"),
		spec(TypeUTCTimestamp, "02:30:14"),
		spec(TypeHostname, "evil.example"),
		{Fields: []AnswerField{{Key: "k", Type: TypeUTCTimestamp, Expect: &AnswerExpect{FromKey: ".first"}}}},
	} {
		if err := ValidateAnswerSpec(ok); err != nil {
			t.Errorf("ValidateAnswerSpec(%+v) = %v", ok.Fields[0], err)
		}
	}
	for _, bad := range []*AnswerSpec{
		spec(TypeUTCTimestamp, "soon"),
		spec(TypeHostname, "http://evil.example"),
		{Fields: []AnswerField{{Key: "k", Type: TypeHostname, Contains: true, Expect: &AnswerExpect{Value: "evil.example"}}}},
		{Fields: []AnswerField{{Key: "k", Type: TypeUTCTimestamp, Choices: []AnswerChoice{{Key: "A", Text: "a"}, {Key: "B", Text: "b"}}, Expect: &AnswerExpect{Value: "02:30:14"}}}},
	} {
		if err := ValidateAnswerSpec(bad); err == nil {
			t.Errorf("ValidateAnswerSpec(%+v) passed", bad.Fields[0])
		}
	}
}

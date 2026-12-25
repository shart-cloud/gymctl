package checks

import (
	"context"
	"strings"
	"testing"

	"gymctl/internal/scenario"
)

func gradeField(t *testing.T, f scenario.AnswerField, key any, value string) Result {
	t.Helper()
	return GradeTypedAnswer(context.Background(), f, value, key, Paths{})
}

func TestUTCTimestampField(t *testing.T) {
	key := map[string]any{"first_contact_utc": "2025-11-02T02:30:14Z", "beacon_time": "02:30:14"}
	f := scenario.AnswerField{Key: "first_contact_utc", Type: scenario.TypeUTCTimestamp, Expect: &scenario.AnswerExpect{FromKey: ".first_contact_utc"}}
	for _, value := range []string{"2025-11-02T02:30:14Z", "2025-11-02T02:30:14+0000", "2025-11-02 02:30:14", "2025-11-02T02:30:14.000000Z", "2025-11-02 02:30:14.735", "1762050614.735"} {
		if res := gradeField(t, f, key, value); !res.Passed {
			t.Errorf("%q should pass: %+v", value, res)
		}
	}
	res := gradeField(t, f, key, "2025-11-02T02:30:15Z")
	if res.Passed || res.Message != "incorrect value for first_contact_utc" || res.Shape {
		t.Errorf("wrong instant: %+v", res)
	}
	res = gradeField(t, f, key, "02:30:14")
	if res.Passed || !res.Shape || !strings.Contains(res.Message, "date") {
		t.Errorf("time of day for a full instant: %+v", res)
	}
	res = gradeField(t, f, key, "Nov 2 02:30")
	if res.Passed || !res.Shape || !strings.Contains(res.Message, "is not a UTC time") || !strings.Contains(res.Message, "YYYY-MM-DD") {
		t.Errorf("unreadable time: %+v", res)
	}

	tod := scenario.AnswerField{Key: "beacon_time", Type: scenario.TypeUTCTimestamp, Expect: &scenario.AnswerExpect{FromKey: ".beacon_time"}}
	for _, value := range []string{"02:30:14", "02:30:14Z", "02:30:14.9", "2025-11-02T02:30:14Z"} {
		if res := gradeField(t, tod, key, value); !res.Passed {
			t.Errorf("time of day %q should pass: %+v", value, res)
		}
	}
	if res := gradeField(t, tod, key, "02:30:41"); res.Passed {
		t.Errorf("wrong time of day passed: %+v", res)
	}

	literal := scenario.AnswerField{Key: "when", Type: scenario.TypeUTCTimestamp, Expect: &scenario.AnswerExpect{Value: "2025-11-02T02:30:14+0000"}}
	if res := gradeField(t, literal, nil, "2025-11-02T02:30:14Z"); !res.Passed {
		t.Errorf("literal expectation: %+v", res)
	}
}

func TestHostnameField(t *testing.T) {
	key := map[string]any{"c2_domain": "update.cdn-sync.example"}
	f := scenario.AnswerField{Key: "c2_domain", Type: scenario.TypeHostname, Expect: &scenario.AnswerExpect{FromKey: ".c2_domain"}}
	for _, value := range []string{"update.cdn-sync.example", "UPDATE.CDN-Sync.Example", "update.cdn-sync.example."} {
		if res := gradeField(t, f, key, value); !res.Passed {
			t.Errorf("%q should pass: %+v", value, res)
		}
	}
	if res := gradeField(t, f, key, "cdn-sync.example"); res.Passed || res.Message != "incorrect value for c2_domain" {
		t.Errorf("wrong name: %+v", res)
	}
	res := gradeField(t, f, key, "http://update.cdn-sync.example/")
	if res.Passed || !res.Shape || !strings.Contains(res.Message, "is not a host name") {
		t.Errorf("a URL is the wrong shape: %+v", res)
	}
	if strings.Contains(strings.TrimPrefix(res.Message, `c2_domain: "http://update.cdn-sync.example/"`), "cdn-sync") {
		t.Errorf("the reason repeats the expected name: %s", res.Message)
	}
}

// A string field is compared exactly as before. What changes is the reason:
// when only the way the value is written is wrong, it says so.
func TestStringFieldComparisonUnchangedWithShapeHints(t *testing.T) {
	when := scenario.AnswerField{Key: "first_contact_utc", Type: "string", CaseInsensitive: true, Expect: &scenario.AnswerExpect{Value: "2025-11-02T02:30:14Z"}}
	domain := scenario.AnswerField{Key: "c2_domain", Type: "string", Expect: &scenario.AnswerExpect{Value: "evil.example"}}
	tests := []struct {
		name   string
		field  scenario.AnswerField
		value  string
		passed bool
		hint   string
	}{
		{name: "exact", field: when, value: "2025-11-02T02:30:14Z", passed: true},
		{name: "case-insensitive still passes", field: when, value: "2025-11-02t02:30:14z", passed: true},
		{name: "equivalent spelling still fails", field: when, value: "2025-11-02T02:30:14+0000", hint: "compared as text"},
		{name: "not a time", field: when, value: "half past two", hint: "date and time"},
		{name: "time of day only", field: when, value: "02:30:14", hint: "date"},
		{name: "another instant", field: when, value: "2025-11-02T02:31:14Z"},
		{name: "quoted", field: domain, value: `"evil.example"`, hint: "quotation marks"},
		{name: "case differs", field: domain, value: "Evil.Example", hint: "upper and lower case"},
		{name: "trailing dot", field: domain, value: "evil.example.", hint: "trailing dot"},
		{name: "plain wrong", field: domain, value: "good.example"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res := gradeField(t, tc.field, nil, tc.value)
			if res.Passed != tc.passed {
				t.Fatalf("Passed = %v, want %v: %+v", res.Passed, tc.passed, res)
			}
			if tc.passed {
				return
			}
			if tc.hint == "" {
				if res.Message != "incorrect value for "+tc.field.Key || res.Shape {
					t.Fatalf("a plain wrong answer got a format hint: %+v", res)
				}
				return
			}
			if !res.Shape || !strings.Contains(res.Message, tc.hint) {
				t.Fatalf("message %q should mention %q", res.Message, tc.hint)
			}
			// The hint must not hand over the expected value.
			if expected, _ := tc.field.Expect.Value.(string); tc.value != expected && !strings.EqualFold(strings.Trim(tc.value, `".`), expected) && strings.Contains(res.Message, expected) {
				t.Fatalf("the reason reveals the expected value: %s", res.Message)
			}
		})
	}
}

func TestShapeMessagesNameFieldAndForm(t *testing.T) {
	count := scenario.AnswerField{Key: "exfil_bytes", Type: "int", Expect: &scenario.AnswerExpect{Value: 48211}}
	res := gradeField(t, count, nil, "48 KB")
	if res.Passed || !res.Shape || !strings.HasPrefix(res.Message, `exfil_bytes: "48 KB" is not an integer`) || !strings.Contains(res.Message, "0x prefix") {
		t.Errorf("not an integer: %+v", res)
	}
	if strings.Contains(res.Message, "48211") || strings.Contains(res.Message, "53972") {
		t.Errorf("the reason cites a value: %s", res.Message)
	}
	dwell := scenario.AnswerField{Key: "dwell_seconds", Type: "number", Expect: &scenario.AnswerExpect{Value: 12.5}}
	if res := gradeField(t, dwell, nil, "12.5s"); res.Passed || !res.Shape || !strings.Contains(res.Message, "is not a number") {
		t.Errorf("not a number: %+v", res)
	}
	scan := scenario.AnswerField{Key: "scan_type", Type: "choice", Choices: []scenario.AnswerChoice{{Key: "A", Text: "connect"}, {Key: "B", Text: "SYN"}}, Expect: &scenario.AnswerExpect{Value: "B"}}
	if res := gradeField(t, scan, nil, "fin"); res.Passed || !res.Shape || !strings.Contains(res.Message, "is not one of the choices") {
		t.Errorf("not a choice: %+v", res)
	}
	if res := gradeField(t, scan, nil, "A"); res.Passed || res.Shape {
		t.Errorf("a wrong choice is not a format problem: %+v", res)
	}
}

func TestVerifyTolerantFields(t *testing.T) {
	key := map[string]any{"when": "2025-11-02T02:30:14Z", "host": "Evil.Example.", "bad_when": "soon", "bad_host": "http://x/"}
	field := func(fieldType, from string) scenario.AnswerField {
		return scenario.AnswerField{Key: "k", Type: fieldType, Expect: &scenario.AnswerExpect{FromKey: from}}
	}
	for _, f := range []scenario.AnswerField{field(scenario.TypeUTCTimestamp, ".when"), field(scenario.TypeHostname, ".host")} {
		if err := VerifyAnswerField(f, key, false); err != nil {
			t.Errorf("VerifyAnswerField(%s) = %v", f.Type, err)
		}
	}
	for _, f := range []scenario.AnswerField{field(scenario.TypeUTCTimestamp, ".bad_when"), field(scenario.TypeHostname, ".bad_host")} {
		err := VerifyAnswerField(f, key, false)
		if err == nil {
			t.Errorf("VerifyAnswerField(%s) accepted a key value of the wrong shape", f.Type)
		} else if strings.Contains(err.Error(), "soon") || strings.Contains(err.Error(), "http://x/") {
			t.Errorf("the verify error repeats the key value: %v", err)
		}
	}
}

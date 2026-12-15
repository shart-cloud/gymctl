package checks

import (
	"os"
	"path/filepath"
	"testing"

	"gymctl/internal/scenario"
)

func TestRunAnswerChecksChoiceAndText(t *testing.T) {
	keyPath := filepath.Join(t.TempDir(), "key.json")
	if err := os.WriteFile(keyPath, []byte(`{"scan_type":"syn","c2":"Evil.Example"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ex := &scenario.Exercise{Spec: scenario.ExerciseSpec{Answers: &scenario.AnswerSpec{Fields: []scenario.AnswerField{
		{Key: "scan_type", Type: "choice", Choices: []scenario.AnswerChoice{
			{Key: "A", Text: "TCP connect scan", Value: "connect"},
			{Key: "B", Text: "SYN (half-open) scan", Value: "syn"},
		}, Expect: &scenario.AnswerExpect{FromKey: ".scan_type"}},
		{Key: "proto", Type: "choice", Choices: []scenario.AnswerChoice{
			{Key: "A", Text: "UDP"}, {Key: "B", Text: "TCP"},
		}, Expect: &scenario.AnswerExpect{Value: "B"}},
		{Key: "c2", Type: "text", CaseInsensitive: true, Expect: &scenario.AnswerExpect{FromKey: ".c2"}},
	}}}}

	tests := []struct {
		name    string
		answers string
		want    map[string]bool
	}{
		{name: "letters", answers: "scan_type=b\nproto=B\nc2=evil.example\n",
			want: map[string]bool{"scan_type": true, "proto": true, "c2": true}},
		{name: "value and text", answers: "scan_type=syn\nproto=tcp\nc2=EVIL.EXAMPLE\n",
			want: map[string]bool{"scan_type": true, "proto": true, "c2": true}},
		{name: "wrong picks", answers: "scan_type=A\nproto=udp\nc2=good.example\n",
			want: map[string]bool{"scan_type": false, "proto": false, "c2": false}},
		{name: "not a choice", answers: "scan_type=Z\nproto=B\nc2=evil.example\n",
			want: map[string]bool{"scan_type": false, "proto": true, "c2": true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ws := t.TempDir()
			if err := os.WriteFile(filepath.Join(ws, "answer.txt"), []byte(tt.answers), 0o644); err != nil {
				t.Fatal(err)
			}
			results, _ := RunAnswerChecks(ex, ws, keyPath)
			for i, f := range ex.Spec.Answers.Fields {
				if results[i].Passed != tt.want[f.Key] {
					t.Errorf("%s passed=%v, want %v (%s)", f.Key, results[i].Passed, tt.want[f.Key], results[i].Message)
				}
			}
		})
	}
}

func TestRunAnswerChecksContainsAndTolerancePercent(t *testing.T) {
	keyPath := filepath.Join(t.TempDir(), "key.json")
	if err := os.WriteFile(keyPath, []byte(`{"payload":"' OR 1=1","bytes":4400}`), 0o600); err != nil {
		t.Fatal(err)
	}
	pct := 10.0
	ex := &scenario.Exercise{Spec: scenario.ExerciseSpec{Answers: &scenario.AnswerSpec{Fields: []scenario.AnswerField{
		{Key: "payload", Type: "text", Contains: true, CaseInsensitive: true, Expect: &scenario.AnswerExpect{FromKey: ".payload"}},
		{Key: "bytes", Type: "number", TolerancePercent: &pct, Expect: &scenario.AnswerExpect{FromKey: ".bytes"}},
	}}}}
	tests := []struct {
		name    string
		answers string
		want    [2]bool
	}{
		{name: "within", answers: "payload=id=5' or 1=1--\nbytes=4800\n", want: [2]bool{true, true}},
		{name: "outside", answers: "payload=id=5 UNION\nbytes=4900\n", want: [2]bool{false, false}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ws := t.TempDir()
			if err := os.WriteFile(filepath.Join(ws, "answer.txt"), []byte(tt.answers), 0o644); err != nil {
				t.Fatal(err)
			}
			results, _ := RunAnswerChecks(ex, ws, keyPath)
			for i := range tt.want {
				if results[i].Passed != tt.want[i] {
					t.Errorf("%s passed=%v, want %v (%s)", results[i].Name, results[i].Passed, tt.want[i], results[i].Message)
				}
			}
		})
	}
}

func TestRunAnswerChecksChoiceWithoutOptions(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "key.json")
	if err := os.WriteFile(keyPath, []byte(`{"c2_ip":"198.51.100.7"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ex := &scenario.Exercise{Spec: scenario.ExerciseSpec{Answers: &scenario.AnswerSpec{Fields: []scenario.AnswerField{
		{Key: "c2_ip", Type: "choice", Distractors: &scenario.AnswerDistractors{}, Expect: &scenario.AnswerExpect{FromKey: ".c2_ip"}},
	}}}}
	tests := []struct {
		answer string
		want   bool
	}{
		{answer: "198.51.100.7", want: true},
		{answer: "198.51.100.8", want: false},
	}
	for _, tt := range tests {
		if err := os.WriteFile(filepath.Join(dir, "answer.txt"), []byte("c2_ip="+tt.answer+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		results, _ := RunAnswerChecks(ex, dir, keyPath)
		if results[0].Passed != tt.want {
			t.Errorf("answer %s passed = %v, want %v (%s)", tt.answer, results[0].Passed, tt.want, results[0].Message)
		}
	}
}

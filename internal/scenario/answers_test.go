package scenario

import (
	"strings"
	"testing"
	"time"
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
		{name: "grader", fields: []AnswerField{{Key: "f", Type: "text", Grader: &AnswerGrader{Command: []string{"python3", "${PACK_DIR}/grade.py"}, Timeout: "45s"}}}},
		{name: "grader and expect", fields: []AnswerField{{Key: "f", Grader: &AnswerGrader{Command: []string{"sh"}}, Expect: &AnswerExpect{Value: "tcp"}}}, wantErr: "either expect or grader"},
		{name: "grader on int", fields: []AnswerField{{Key: "f", Type: "int", Grader: &AnswerGrader{Command: []string{"sh"}}}}, wantErr: "grader only applies to text fields"},
		{name: "grader with contains", fields: []AnswerField{{Key: "f", Contains: true, Grader: &AnswerGrader{Command: []string{"sh"}}}}, wantErr: "the grader decides"},
		{name: "grader without command", fields: []AnswerField{{Key: "f", Grader: &AnswerGrader{}}}, wantErr: "needs a program"},
		{name: "grader blank program", fields: []AnswerField{{Key: "f", Grader: &AnswerGrader{Command: []string{" "}}}}, wantErr: "needs a program"},
		{name: "grader bad timeout", fields: []AnswerField{{Key: "f", Grader: &AnswerGrader{Command: []string{"sh"}, Timeout: "-1s"}}}, wantErr: "not a positive duration"},
		{name: "grader long timeout", fields: []AnswerField{{Key: "f", Grader: &AnswerGrader{Command: []string{"sh"}, Timeout: "10m"}}}, wantErr: "longer than"},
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

func TestBuildsOnFieldOrSkill(t *testing.T) {
	field := func(key, skill, buildsOn string) AnswerField {
		return AnswerField{Key: key, Skill: skill, BuildsOn: buildsOn, Expect: &AnswerExpect{FromKey: "." + key}}
	}
	for _, tc := range []struct {
		name    string
		fields  []AnswerField
		wantErr string
		skill   string
	}{
		{name: "earlier field", fields: []AnswerField{field("ttl", "header-ip", ""), field("mss", "header-tcp", "ttl")}},
		{name: "skill from another exercise", fields: []AnswerField{field("ttl", "header-ip", "tshark-fields")}, skill: "tshark-fields"},
		{name: "later field", fields: []AnswerField{field("mss", "header-tcp", "ttl"), field("ttl", "header-ip", "")}, wantErr: "earlier field"},
		{name: "itself", fields: []AnswerField{field("ttl", "header-ip", "ttl")}, wantErr: "earlier field"},
		{name: "own skill", fields: []AnswerField{field("ttl", "header-ip", "header-ip")}, wantErr: "own skill"},
		{name: "not an id", fields: []AnswerField{field("ttl", "header-ip", "Reading Headers")}, wantErr: "skill id"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := &AnswerSpec{Fields: tc.fields}
			err := ValidateAnswerSpec(spec)
			if tc.wantErr == "" && err != nil || tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("got %v, want %q", err, tc.wantErr)
			}
			if err == nil {
				if got := spec.BuildsOnSkill(tc.fields[len(tc.fields)-1]); got != tc.skill {
					t.Fatalf("builds on skill %q, want %q", got, tc.skill)
				}
			}
		})
	}
}

func TestUnresolvedBuildsOn(t *testing.T) {
	exercise := func(name string, fields ...AnswerField) *Exercise {
		return &Exercise{Metadata: ExerciseMeta{Name: name}, Spec: ExerciseSpec{Answers: &AnswerSpec{Fields: fields}}}
	}
	pack := []*Exercise{
		exercise("triage", AnswerField{Key: "agent", Skill: "tshark-fields"}),
		exercise("decode", AnswerField{Key: "ttl", Skill: "header-ip", BuildsOn: "tshark-fields"}, AnswerField{Key: "mss", BuildsOn: "ttl"}),
		exercise("offsets", AnswerField{Key: "byte", Skill: "bpf-byte-offsets", BuildsOn: "tcpdump-output"}),
		exercise("static"),
	}
	issues := UnresolvedBuildsOn(pack)
	if len(issues) != 1 || len(issues["offsets"]) != 1 || !strings.Contains(issues["offsets"][0], "tcpdump-output") {
		t.Fatalf("unexpected issues: %v", issues)
	}
}

func TestGraderTimeoutAndSchema(t *testing.T) {
	var none *AnswerGrader
	for _, tt := range []struct {
		grader *AnswerGrader
		want   time.Duration
	}{
		{none, 30 * time.Second},
		{&AnswerGrader{}, 30 * time.Second},
		{&AnswerGrader{Timeout: "90s"}, 90 * time.Second},
		{&AnswerGrader{Timeout: "bogus"}, 30 * time.Second},
	} {
		if got := tt.grader.TimeoutDuration(); got != tt.want {
			t.Errorf("TimeoutDuration(%+v) = %s, want %s", tt.grader, got, tt.want)
		}
	}

	const head = `apiVersion: gym.jerry.io/v1
kind: Exercise
metadata: {name: g, title: g, track: t}
spec:
  difficulty: beginner
  estimatedTime: 5m
  points: 10
  description: d
  environment: {type: local}
  hints: [{cost: 0, content: h}]
  answers:
    fields:
      - key: f
        prompt: Filter
`
	if err := ValidateExerciseYAML([]byte(head + "        grader: {command: [sh, grade.sh], timeout: 20s}\n")); err != nil {
		t.Fatalf("valid grader rejected: %v", err)
	}
	for _, bad := range []string{
		"        grader: {timeout: 20s}\n",
		"        grader: {command: []}\n",
		"        grader: {command: \"sh grade.sh\"}\n",
		"        grader: {command: [sh], script: \"true\"}\n",
	} {
		if err := ValidateExerciseYAML([]byte(head + bad)); err == nil {
			t.Errorf("schema accepted %q", bad)
		}
	}
}

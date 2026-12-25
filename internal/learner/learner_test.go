package learner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gymctl/internal/focus"
)

func TestScopedHistory(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "my state.yaml")
	if rows, err := History(ctx, path, ""); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	if err := Save(ctx, path, Session{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(memoryPath(path)); !os.IsNotExist(err) {
		t.Fatal("created memory on preview or empty session")
	}
	for i := range 22 {
		s := Session{Exercise: "a", Ended: time.Unix(int64(i), 0), Commands: 5, Nonzero: 3, Longest: 3, FilterNonzero: 2}
		if err := Save(ctx, path, s); err != nil {
			t.Fatal(err)
		}
	}
	if err := Save(ctx, path, Session{Exercise: "b", Checks: 1, Ended: time.Now()}); err != nil {
		t.Fatal(err)
	}
	rows, err := History(ctx, path, "a")
	if err != nil || len(rows) != 20 || rows[0].Ended.Unix() != 21 || rows[19].Ended.Unix() != 2 {
		t.Fatal(rows, err)
	}
	if !strings.Contains(Reflection(rows), "filter") || Reflection(rows[:1]) != "" {
		t.Fatal("unexpected pattern")
	}
	if Reflection(append(make([]Session, 4), rows...)) != "" {
		t.Fatal("old pattern persisted")
	}
	if err := Forget(ctx, path, "a"); err != nil {
		t.Fatal(err)
	}
	if rows, err := History(ctx, path, ""); err != nil || len(rows) != 1 || rows[0].Exercise != "b" {
		t.Fatal(rows, err)
	}
}

func TestLessonProgression(t *testing.T) {
	now := time.Now()
	fields := []Field{
		{Exercise: "a", Key: "count", Skill: "filter"},
		{Exercise: "a", Key: "total", Skill: "sum", BuildsOn: "count", Evidence: &focus.Evidence{Stage: "practice", Misses: 2}},
		{Exercise: "b", Key: "tickets", Skill: "filter"},
		{Exercise: "b", Key: "receipts", Skill: "sum", BuildsOn: "tickets"},
	}
	expect := func(kind, key string) {
		t.Helper()
		step := Plan(fields, nil, now).Next
		if step == nil || step.Kind != kind || step.Field != key {
			t.Fatalf("wanted %s %s, got %+v", kind, key, step)
		}
	}
	expect("foundation", "count")
	due := now.Add(time.Hour)
	fields[0].Evidence = &focus.Evidence{Stage: "scheduled", Due: &due}
	expect("repeat", "total")
	fields[1].Evidence = &focus.Evidence{Stage: "reviewed"}
	expect("transfer", "tickets")
	now = due
	expect("review", "count")
	fields[2].Active = true
	expect("resume", "tickets")
}

func TestSkillCountsDistinctExercises(t *testing.T) {
	now := time.Now()
	reviewed := &focus.Evidence{Stage: "reviewed"}
	fields := []Field{
		{Exercise: "x", Key: "rows", Skill: "filter"},
		{Exercise: "x", Key: "a", Skill: "sum", BuildsOn: "rows", Evidence: reviewed},
		{Exercise: "x", Key: "b", Skill: "sum", BuildsOn: "rows", Evidence: reviewed},
		{Exercise: "y", Key: "a", Skill: "sum", Evidence: &focus.Evidence{Stage: "scheduled", Due: &now}},
	}
	skills := Plan(fields, nil, now).Skills
	if len(skills) != 2 || len(skills[1].Prerequisites) != 1 || len(skills[1].FirstTry) != 2 || len(skills[1].Reviewed) != 1 || len(skills[1].Due) != 1 {
		t.Fatal(skills)
	}
}

func TestSkillLadderAcrossExercises(t *testing.T) {
	now := time.Now()
	passed := &focus.Evidence{Stage: "scheduled"}
	ladder := func() []Field {
		return []Field{
			{Exercise: "decode", Key: "ttl", Skill: "header-ip", BuildsOn: "tshark-fields", BuildsOnSkill: "tshark-fields"},
			{Exercise: "decode", Key: "mss", Skill: "header-tcp", BuildsOn: "ttl"},
			{Exercise: "offsets", Key: "byte", Skill: "bpf-byte-offsets", BuildsOn: "header-tcp", BuildsOnSkill: "header-tcp"},
			{Exercise: "triage", Key: "agent", Skill: "tshark-fields"},
		}
	}
	for _, tc := range []struct {
		name           string
		change         func([]Field) []Field
		kind, exercise string
		field          string
	}{
		{"an unpracticed skill starts where it is taught", func(f []Field) []Field { return f }, "foundation", "triage", "agent"},
		{"a pass in any exercise satisfies the skill", func(f []Field) []Field { f[3].Evidence = passed; return f }, "baseline", "decode", "ttl"},
		{"a skill no exercise in scope teaches is not enforced", func(f []Field) []Field { return f[2:] }, "baseline", "offsets", "byte"},
		{"a chain descends to its lowest unpracticed step", func(f []Field) []Field {
			f[0].Evidence, f[3].Evidence = passed, passed
			f[2].Evidence = &focus.Evidence{Stage: "practice", Misses: 1}
			return f
		}, "foundation", "decode", "mss"},
		{"a due review outranks prerequisites", func(f []Field) []Field {
			f[2].Evidence = &focus.Evidence{Stage: "scheduled", Due: &now}
			return f
		}, "review", "offsets", "byte"},
		{"a cycle of skills still terminates", func(f []Field) []Field {
			f[3].BuildsOn, f[3].BuildsOnSkill = "header-ip", "header-ip"
			return f
		}, "foundation", "triage", "agent"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			step := Plan(tc.change(ladder()), nil, now).Next
			if step == nil || step.Kind != tc.kind || step.Exercise != tc.exercise || step.Field != tc.field {
				t.Fatalf("wanted %s %s/%s, got %+v", tc.kind, tc.exercise, tc.field, step)
			}
		})
	}
	skills := Plan(ladder(), nil, now).Skills
	want := map[string]string{"bpf-byte-offsets": "header-tcp", "header-ip": "tshark-fields", "header-tcp": "header-ip", "tshark-fields": ""}
	if len(skills) != len(want) {
		t.Fatal(skills)
	}
	for _, s := range skills {
		if strings.Join(s.Prerequisites, ",") != want[s.Name] {
			t.Errorf("%s builds on %v, want %q", s.Name, s.Prerequisites, want[s.Name])
		}
	}
}

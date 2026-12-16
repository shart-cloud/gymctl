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

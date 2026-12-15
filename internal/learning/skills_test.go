package learning

import (
	"reflect"
	"testing"
	"time"

	"gymctl/internal/progress"
	"gymctl/internal/scenario"
)

func TestMasteryRequiresDistinctCurrentEvidence(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	a := makeEntry("a", "lab", 1, 1, "10m", withTags("ignore"))
	a.Exercise.Spec.Skills = []string{" Storage ", "storage"}
	b := makeEntry("b", "lab", 1, 2, "10m", withTags("Storage"))
	in := Input{Entries: []scenario.CatalogEntry{a, b, makeEntry("draft", "lab", 1, 3, "10m", withImplStatus("draft")), makeEntry("outside", "other", 1, 1, "10m")}, Progress: &progress.File{}, Now: now, Scope: Scope{Tracks: []string{"lab"}}}
	check := func(level string, current int) {
		t.Helper()
		got := Evaluate(in).Mastery(in)
		if len(got) != 1 || got[0].Name != "storage" || got[0].Total != 2 || got[0].Level != level || got[0].Current != current {
			t.Fatalf("want %s (%d), got %+v", level, current, got)
		}
	}
	record := func(name string, sec int64, hints, coach int, passed bool) {
		in.Now = in.Now.Add(time.Minute)
		progress.RecordAttempt(in.Progress, progress.AttemptRecord{Exercise: name, DurationSeconds: sec, Passed: passed, HintsUsed: hints, CoachTierUsed: coach, CompletedAt: in.Now.Format(time.RFC3339)}, 600)
	}
	check("unassessed", 0)
	record("b", 120, 0, 1, true)
	check("learning", 0)
	record("a", 300, 0, 0, true)
	record("a", 250, 0, 0, true)
	check("demonstrated", 1)
	if next := Evaluate(in).Mastery(in)[0].Next; next != "b" {
		t.Fatalf("next: %q", next)
	}
	record("b", 180, 0, 0, true)
	check("mastered", 2)
	record("b", 180, 1, 0, true)
	check("demonstrated", 1)
	record("b", 0, 0, 0, true)
	check("demonstrated", 1)
	record("b", 800, 0, 0, true)
	check("demonstrated", 1)
	record("b", 100, 0, 0, false)
	check("demonstrated", 1)
	in.Now = in.Now.AddDate(1, 0, 0)
	check("review", 0)
}

func TestPlacementCoverage(t *testing.T) {
	var ranked []Recommendation
	add := func(name, domain, skill string, mins int) {
		ranked = append(ranked, Recommendation{Entry: makeEntry(name, "lab", 1, 1, "10m", withTags(skill)), Domain: domain, EstimatedMinutes: mins, Readiness: progress.ReadinessUnseen})
	}
	add("a", "one", "fs", 5)
	add("repeat", "one", "fs", 5)
	add("another", "one", "io", 5)
	add("second", "two", "net", 7)
	add("long", "two", "processes", 60)
	for range 2 {
		plan := Placement(ranked, 17)
		var got []string
		for _, r := range plan {
			got = append(got, r.Entry.Exercise.Metadata.Name)
		}
		if !reflect.DeepEqual(got, []string{"a", "second", "another"}) {
			t.Fatalf("plan: %v", got)
		}
	}
	if got := Placement(ranked, 4); len(got) != 0 {
		t.Fatal("over budget")
	}
}

func TestTypedHintLimit(t *testing.T) {
	ex := makeEntry("a", "lab", 1, 1, "10m", withTags("storage", "network")).Exercise
	ex.Spec.Hints = make([]scenario.Hint, 3)
	for _, tt := range []struct {
		level string
		want  int
	}{
		{"unassessed", -1}, {"learning", -1}, {"review", -1},
		{"demonstrated", 2}, {"mastered", 0},
	} {
		t.Run(tt.level, func(t *testing.T) {
			got := TypedHintLimit(ex, []Skill{{Name: "storage", Level: tt.level}, {Name: "network", Level: "mastered"}})
			if tt.want < 0 {
				if got != nil {
					t.Fatalf("expected guided practice, got %d hints", *got)
				}
			} else if got == nil || *got != tt.want {
				t.Fatalf("expected typed practice with %d hints, got %v", tt.want, got)
			}
		})
	}
}

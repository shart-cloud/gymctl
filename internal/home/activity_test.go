package home

import (
	"testing"
	"time"

	"gymctl/internal/learning"
	"gymctl/internal/progress"
	"gymctl/internal/scenario"
)

func TestPracticeActivityLocalDays(t *testing.T) {
	zone := time.FixedZone("CST", -6*3600)
	now := time.Date(2026, 12, 15, 0, 15, 0, 0, zone)
	var log []progress.AttemptRecord
	for i := 1; i <= 8; i++ {
		at := now.AddDate(0, 0, -i).Add(23 * time.Hour)
		log = append(log, progress.AttemptRecord{CompletedAt: at.UTC().Format(time.RFC3339), Passed: true, ColdSolve: true, DurationSeconds: 600})
	}
	log = append(log, progress.AttemptRecord{CompletedAt: "broken", Passed: true},
		progress.AttemptRecord{CompletedAt: now.Add(time.Minute).Format(time.RFC3339), Passed: true},
		progress.AttemptRecord{CompletedAt: now.Format(time.RFC3339), Passed: true, ExamSessionID: "test"},
		progress.AttemptRecord{CompletedAt: now.Format(time.RFC3339), Passed: false})
	a := PracticeActivity(log, now)
	if a.Passes != 6 || a.Independent != 6 || a.Streak != 8 || a.Days[6].Passes != 0 || a.Days[5].Date != "2026-12-14" {
		t.Fatalf("yesterday: %+v", a)
	}
	log = append(log, progress.AttemptRecord{CompletedAt: now.Format(time.RFC3339), Passed: true, HintsUsed: 1, DurationSeconds: 180})
	a = PracticeActivity(log, now)
	if a.Passes != 7 || a.Streak != 9 || a.Independent != 6 || a.Days[6].Seconds != 180 {
		t.Fatalf("today: %+v", a)
	}
	if got := PracticeActivity(log, now.AddDate(0, 0, 2)).Streak; got != 0 {
		t.Fatalf("streak after gap = %d", got)
	}
}

func TestDashboardHistoricalReadiness(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	pf := &progress.File{}
	ex := &scenario.Exercise{Metadata: scenario.ExerciseMeta{Name: "one", Track: "practice"}}
	in := learning.Input{Entries: []scenario.CatalogEntry{{Exercise: ex}}, Progress: pf, Scope: learning.Scope{Target: "practice", Tracks: []string{"practice"}}, Now: now}
	build := func() Readiness {
		r := Readiness{}
		r.AddTrends(in, learning.Evaluate(in))
		return r
	}
	if r := build(); r.WeekAgoPct != nil || len(r.Changes) > 0 {
		t.Fatalf("fabricated baseline: %+v", r)
	}
	progress.RecordAttempt(pf, progress.AttemptRecord{Exercise: "unrelated", CompletedAt: now.AddDate(0, 0, -9).Format(time.RFC3339), Passed: true}, 900)
	if r := build(); r.WeekAgoPct != nil {
		t.Fatal("other track established baseline")
	}
	progress.RecordAttempt(pf, progress.AttemptRecord{Exercise: "one", CompletedAt: now.AddDate(0, 0, -8).Format(time.RFC3339), Passed: true}, 900)
	// A week ago the single cold solve was still waiting for its repeat (65);
	// with the repeat now overdue it has gone rusty (55).
	r := build()
	if r.WeekAgoPct == nil || *r.WeekAgoPct != 65 || len(r.Domains) != 1 || r.Domains[0].Pct != 55 || len(r.Changes) != 1 || r.Changes[0].To != "rusty" {
		t.Fatalf("decay: %+v", r)
	}
	if len(pf.AttemptLog) != 2 || pf.Exercises["one"].Attempts != 1 {
		t.Fatal("changed learner state")
	}
}

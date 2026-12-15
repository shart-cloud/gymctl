package progress

import (
	"testing"
	"time"
)

func TestSkillMemoryLifecycleAndDecay(t *testing.T) {
	f := &File{Version: CurrentVersion, Exercises: map[string]ExerciseStatus{}}
	t0 := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	// 1. Unseen before any attempt.
	if got := ReadinessAt(f.Exercises["ex-1"], t0, 900); got != ReadinessUnseen {
		t.Fatalf("expected unseen, got %q", got)
	}

	// 2. Assisted pass -> learning (not exam-ready).
	RecordAttempt(f, AttemptRecord{
		Exercise:        "ex-1",
		CompletedAt:     t0.Format(time.RFC3339),
		DurationSeconds: 600,
		HintsUsed:       1,
		Passed:          true,
	}, 900)
	if got := ReadinessAt(f.Exercises["ex-1"], t0, 900); got != ReadinessLearning {
		t.Fatalf("expected learning after assisted pass, got %q", got)
	}

	// 3. Fast cold solve -> exam-ready, stability grows.
	t1 := t0.Add(24 * time.Hour)
	RecordAttempt(f, AttemptRecord{
		Exercise:        "ex-1",
		CompletedAt:     t1.Format(time.RFC3339),
		DurationSeconds: 500,
		HintsUsed:       0,
		CoachTierUsed:   0,
		Passed:          true,
	}, 900)
	st := f.Exercises["ex-1"]
	if st.ColdPasses != 1 || st.MedianColdSeconds != 500 {
		t.Fatalf("unexpected cold stats: %+v", st)
	}
	if got := ReadinessAt(st, t1.Add(time.Hour), 900); got != ReadinessExamReady {
		t.Fatalf("expected exam-ready right after fast cold solve, got %q", got)
	}

	// 4. After stability window passes -> decays to rusty!
	tFuture := t1.Add(14 * 24 * time.Hour)
	if got := ReadinessAt(st, tFuture, 900); got != ReadinessRusty {
		t.Fatalf("expected rusty after 14 days, got %q", got)
	}
	if r := Retrievability(st, tFuture); r >= 0.5 {
		t.Fatalf("expected retrievability < 0.5 after decay, got %.2f", r)
	}

	// 5. Failed attempt shrinks stability sharply and drops to learning.
	RecordAttempt(f, AttemptRecord{
		Exercise:        "ex-1",
		CompletedAt:     tFuture.Format(time.RFC3339),
		DurationSeconds: 950,
		Passed:          false,
	}, 900)
	if f.Exercises["ex-1"].StabilityDays >= st.StabilityDays {
		t.Fatalf("expected stability to decrease after failure: before=%.1f after=%.1f",
			st.StabilityDays, f.Exercises["ex-1"].StabilityDays)
	}
}

func TestSkillHistoryAtMatchesRecordedMemory(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	pf := &File{}
	for i, duration := range []int64{200, 800, 300, 1800, 400} {
		rec := AttemptRecord{Exercise: "one", Passed: i != 2, HintsUsed: i % 2, DurationSeconds: duration, CompletedAt: now.AddDate(0, 0, i-4).Format(time.RFC3339)}
		RecordAttempt(pf, rec, 600)
	}
	want := pf.Exercises["one"]
	RecordAttempt(pf, AttemptRecord{Exercise: "one", Passed: false, CompletedAt: now.Add(time.Second).Format(time.RFC3339)}, 600)
	past := SkillHistoryAt(pf.AttemptLog, map[string]int64{"one": 600}, now)
	got := past.Exercises["one"]
	if got.NextReviewAt != want.NextReviewAt || got.ColdPasses != want.ColdPasses || got.Attempts != want.Attempts || got.MedianColdSeconds != want.MedianColdSeconds || got.StabilityDays != want.StabilityDays {
		t.Fatalf("history = %+v, want %+v", got, want)
	}
}

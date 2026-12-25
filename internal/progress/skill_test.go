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

	// 3. Fast cold solve -> still learning until repeated, stability grows.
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
	// One cold solve is not enough: it waits for a repeat.
	if got := ReadinessAt(st, t1.Add(time.Hour), 900); got != ReadinessLearning {
		t.Fatalf("expected learning after a single cold solve, got %q", got)
	}
	if !AwaitingRepeat(st, t1.Add(time.Hour), 900) {
		t.Fatalf("expected a single on-pace cold solve to await its repeat: %+v", st)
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

func TestExamReadyNeedsARepeatedColdSolve(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	cold := func(at time.Time, seconds int64) AttemptRecord {
		return AttemptRecord{Exercise: "ex", CompletedAt: at.Format(time.RFC3339), DurationSeconds: seconds, Passed: true}
	}
	tests := []struct {
		name         string
		attempts     []AttemptRecord
		at           time.Time
		want         string
		wantAwaiting bool
	}{
		{name: "one nine-second solve", attempts: []AttemptRecord{cold(t0, 9)}, at: t0.Add(time.Minute), want: ReadinessLearning, wantAwaiting: true},
		{name: "second fresh attempt the same day", attempts: []AttemptRecord{cold(t0, 9), cold(t0.Add(time.Hour), 12)}, at: t0.Add(2 * time.Hour), want: ReadinessExamReady},
		{name: "repeat on a later day", attempts: []AttemptRecord{cold(t0, 400), cold(t0.Add(72*time.Hour), 500)}, at: t0.Add(73 * time.Hour), want: ReadinessExamReady},
		{name: "single solve whose repeat is overdue", attempts: []AttemptRecord{cold(t0, 400)}, at: t0.Add(6 * 24 * time.Hour), want: ReadinessRusty},
		{name: "single slow solve", attempts: []AttemptRecord{cold(t0, 2000)}, at: t0.Add(time.Minute), want: ReadinessLearning},
		{name: "two solves, both far over pace", attempts: []AttemptRecord{cold(t0, 2000), cold(t0.Add(time.Hour), 2100)}, at: t0.Add(2 * time.Hour), want: ReadinessLearning},
		{name: "assisted then one cold", attempts: []AttemptRecord{{Exercise: "ex", CompletedAt: t0.Format(time.RFC3339), HintsUsed: 1, Passed: true}, cold(t0.Add(time.Hour), 300)}, at: t0.Add(2 * time.Hour), want: ReadinessLearning, wantAwaiting: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &File{Version: CurrentVersion, Exercises: map[string]ExerciseStatus{}}
			for _, a := range tt.attempts {
				RecordAttempt(f, a, 900)
			}
			st := f.Exercises["ex"]
			if got := ReadinessAt(st, tt.at, 900); got != tt.want {
				t.Fatalf("ReadinessAt = %q, want %q (%+v)", got, tt.want, st)
			}
			if got := AwaitingRepeat(st, tt.at, 900); got != tt.wantAwaiting {
				t.Fatalf("AwaitingRepeat = %t, want %t (%+v)", got, tt.wantAwaiting, st)
			}
		})
	}
}

// A pass that came after failed checks is corrected, not first-try: it is
// not a cold solve, so two of them never make an exercise exam-ready.
func TestPassAfterFailedChecksIsNotCold(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	file := &File{Version: CurrentVersion, Exercises: map[string]ExerciseStatus{}}
	for i := range 2 {
		RecordAttempt(file, AttemptRecord{
			Exercise: "ex", CompletedAt: t0.Add(time.Duration(i) * time.Hour).Format(time.RFC3339),
			DurationSeconds: 120, Passed: true, FailedChecks: 2,
		}, 600)
	}
	for _, rec := range file.AttemptLog {
		if rec.ColdSolve || !rec.Corrected() || rec.FirstTry() {
			t.Fatalf("corrected pass recorded as %+v", rec)
		}
	}
	st := file.Exercises["ex"]
	if st.ColdPasses != 0 || st.Readiness != ReadinessLearning {
		t.Fatalf("after two corrected passes: cold=%d readiness=%s", st.ColdPasses, st.Readiness)
	}

	RecordAttempt(file, AttemptRecord{Exercise: "ex", CompletedAt: t0.Add(3 * time.Hour).Format(time.RFC3339), DurationSeconds: 120, Passed: true}, 600)
	first := file.AttemptLog[len(file.AttemptLog)-1]
	if !first.ColdSolve || !first.FirstTry() || first.Corrected() || file.Exercises["ex"].ColdPasses != 1 {
		t.Fatalf("first-try pass recorded as %+v", first)
	}
	assisted := AttemptRecord{Passed: true, HintsUsed: 1}
	if assisted.Corrected() || assisted.FirstTry() {
		t.Fatalf("a hinted pass is neither corrected nor first-try")
	}
	failed := AttemptRecord{Passed: false}
	if failed.Corrected() || failed.FirstTry() {
		t.Fatalf("a failed attempt is neither corrected nor first-try")
	}
}

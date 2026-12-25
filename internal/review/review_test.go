package review

import (
	"strings"
	"testing"
	"time"

	"gymctl/internal/practice"
	"gymctl/internal/progress"
	"gymctl/internal/scenario"
)

var baseTime = time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)

func ts(d time.Duration) string {
	return baseTime.Add(d).Format(time.RFC3339)
}

func catalogEntry(name, track string, order int, est string, prereqs []string) scenario.CatalogEntry {
	return scenario.CatalogEntry{
		Exercise: &scenario.Exercise{
			APIVersion: "gym.jerry.io/v1",
			Kind:       "Exercise",
			Metadata: scenario.ExerciseMeta{
				Name:  name,
				Title: name,
				Track: track,
				Order: order,
			},
			Spec: scenario.ExerciseSpec{
				Difficulty:           "intermediate",
				EstimatedTime:        est,
				ImplementationStatus: "ready",
				Prerequisites:        prereqs,
				Environment:          scenario.EnvironmentSpec{Type: "local"},
			},
		},
	}
}

func TestBuildIndependentVsAssistedAndDuration(t *testing.T) {
	sess := &practice.Session{
		Version:      practice.SchemaVersion,
		ID:           "practice-20261214-090000.000",
		Target:       "gx-ia",
		TargetName:   "GX-IA",
		Minutes:      30,
		Profile:      "night",
		ProgressFile: "/tmp/pinned.db",
		Status:       practice.StatusCompleted,
		StartedAt:    ts(0),
		EndedAt:      ts(24 * time.Minute),
		Cursor:       2,
		Items: []practice.Item{
			{Exercise: "ex-cold", Domain: "Packet Analysis", EstimatedMinutes: 10, LaunchedAt: ts(0), AdvancedAt: ts(6 * time.Minute)},
			{Exercise: "ex-hint", Domain: "Traffic Analysis", EstimatedMinutes: 10, LaunchedAt: ts(6 * time.Minute), AdvancedAt: ts(18 * time.Minute)},
			{Exercise: "ex-coach", Domain: "Detection", EstimatedMinutes: 10, LaunchedAt: ts(18 * time.Minute), AdvancedAt: ts(24 * time.Minute)},
		},
	}

	pf := &progress.File{Version: progress.CurrentVersion, Exercises: map[string]progress.ExerciseStatus{}}
	progress.RecordAttempt(pf, progress.AttemptRecord{
		Exercise:        "ex-cold",
		CompletedAt:     ts(5 * time.Minute),
		DurationSeconds: 270,
		Passed:          true,
	}, 600)
	progress.RecordAttempt(pf, progress.AttemptRecord{
		Exercise:        "ex-hint",
		CompletedAt:     ts(17 * time.Minute),
		DurationSeconds: 720, // 12m > 10m est (over pace + hints)
		HintsUsed:       2,
		Passed:          true,
	}, 600)
	progress.RecordAttempt(pf, progress.AttemptRecord{
		Exercise:        "ex-coach",
		CompletedAt:     ts(23 * time.Minute),
		DurationSeconds: 0, // intentionally unrecorded duration
		CoachTierUsed:   2,
		Passed:          true,
	}, 600)

	d := Build(Input{
		Session:           sess,
		Progress:          pf,
		LearnerStateFound: true,
		Now:               baseTime.Add(25 * time.Minute),
	})

	if !d.Found || d.Passed != 3 || d.IndependentSolves != 1 || d.AssistedSolves != 2 || d.Unfinished != 0 {
		t.Fatalf("counts = %+v", d)
	}
	if d.RecordedSolveSeconds != 990 || d.TimedSolves != 2 {
		t.Fatalf("duration = %ds (%d timed), want 990s (2 timed)", d.RecordedSolveSeconds, d.TimedSolves)
	}
	if d.SessionElapsedSeconds != 24*60 {
		t.Fatalf("session elapsed = %ds, want %ds", d.SessionElapsedSeconds, 24*60)
	}
	if d.TotalHintsUsed != 2 || d.CoachAssistedSolves != 1 || d.OverPaceSolves != 1 {
		t.Fatalf("assistance/pace = hints:%d coach:%d overPace:%d", d.TotalHintsUsed, d.CoachAssistedSolves, d.OverPaceSolves)
	}
	if d.RecordedFailedAttempts != 0 {
		t.Fatalf("should not fabricate failed attempts, got %d", d.RecordedFailedAttempts)
	}

	if d.Items[0].SolveMode != SolveModeIndependent || !d.Items[0].ColdSolve || d.Items[0].OverPace {
		t.Fatalf("item 0 = %+v", d.Items[0])
	}
	if d.Items[1].SolveMode != SolveModeAssisted || !d.Items[1].OverPace || d.Items[1].HintsUsed != 2 {
		t.Fatalf("item 1 = %+v", d.Items[1])
	}
	if d.Items[2].SolveMode != SolveModeAssisted || d.Items[2].DurationRecorded || d.Items[2].CoachTierUsed != 2 {
		t.Fatalf("item 2 = %+v", d.Items[2])
	}

	// Next steps should recommend redoing the two assisted solves cold.
	if len(d.NextSteps) < 2 {
		t.Fatalf("nextSteps = %+v", d.NextSteps)
	}
	if d.NextSteps[0].Kind != NextKindRedoCold || d.NextSteps[0].Exercise != "ex-hint" || !strings.Contains(d.NextSteps[0].Reason, "2 hint(s)") {
		t.Fatalf("step 0 = %+v", d.NextSteps[0])
	}
	if d.NextSteps[1].Kind != NextKindRedoCold || d.NextSteps[1].Exercise != "ex-coach" || !strings.Contains(d.NextSteps[1].Reason, "coach tier 2") {
		t.Fatalf("step 1 = %+v", d.NextSteps[1])
	}
}

func TestBuildExcludesUnrelatedFuturePastAndExamAttempts(t *testing.T) {
	sess := &practice.Session{
		Version:      practice.SchemaVersion,
		ID:           "practice-20261214-090000.000",
		Target:       "cka",
		Minutes:      20,
		ProgressFile: "/tmp/pinned.db",
		Status:       practice.StatusEnded,
		StartedAt:    ts(0),
		EndedAt:      ts(20 * time.Minute),
		Cursor:       1,
		Items: []practice.Item{
			{Exercise: "ex-1", EstimatedMinutes: 10, LaunchedAt: ts(0), AdvancedAt: ts(10 * time.Minute)},
			{Exercise: "ex-2", EstimatedMinutes: 10, LaunchedAt: ts(10 * time.Minute)}, // ended without pass
			{Exercise: "ex-3", EstimatedMinutes: 10},                                   // never launched
		},
	}

	pf := &progress.File{
		Version: progress.CurrentVersion,
		Exercises: map[string]progress.ExerciseStatus{
			"ex-1": {Status: "completed", CompletedAt: ts(5 * time.Minute)},
			"ex-2": {Status: "completed", CompletedAt: ts(15 * time.Minute)},
			"ex-3": {Status: "completed", CompletedAt: ts(12 * time.Minute)},
		},
		AttemptLog: []progress.AttemptRecord{
			// Stale pass before session started: must be ignored.
			{Exercise: "ex-1", CompletedAt: ts(-30 * time.Minute), Passed: true, ColdSolve: true, DurationSeconds: 999},
			// Exam fail + exam pass inside ex-1 window: must be ignored.
			{Exercise: "ex-1", ExamSessionID: "exam-1", CompletedAt: ts(2 * time.Minute), Passed: false, DurationSeconds: 60},
			{Exercise: "ex-1", ExamSessionID: "exam-1", CompletedAt: ts(3 * time.Minute), Passed: true, ColdSolve: true, DurationSeconds: 120},
			// Real practice pass inside ex-1 window: counts!
			{Exercise: "ex-1", CompletedAt: ts(6 * time.Minute), Passed: true, ColdSolve: true, DurationSeconds: 300},
			// Future fail + pass for ex-1 after AdvancedAt: must be ignored.
			{Exercise: "ex-1", CompletedAt: ts(15 * time.Minute), Passed: false, DurationSeconds: 60},
			{Exercise: "ex-1", CompletedAt: ts(16 * time.Minute), Passed: true, HintsUsed: 3, DurationSeconds: 500},
			// Exam pass inside ex-2 window: must be ignored (and must not fall back to Exercises status!).
			{Exercise: "ex-2", ExamSessionID: "exam-2", CompletedAt: ts(15 * time.Minute), Passed: true, ColdSolve: true, DurationSeconds: 200},
			// Unrelated future pass + fail for ex-2 after session EndedAt: must be ignored.
			{Exercise: "ex-2", CompletedAt: ts(2 * time.Hour), Passed: false, DurationSeconds: 50},
			{Exercise: "ex-2", CompletedAt: ts(3 * time.Hour), Passed: true, ColdSolve: true, DurationSeconds: 180},
			// Pass for unlaunched ex-3 during session window: must be ignored.
			{Exercise: "ex-3", CompletedAt: ts(12 * time.Minute), Passed: true, ColdSolve: true, DurationSeconds: 100},
			// Unrelated exercise: must be ignored.
			{Exercise: "other-ex", CompletedAt: ts(5 * time.Minute), Passed: true, ColdSolve: true, DurationSeconds: 100},
		},
	}

	d := Build(Input{
		Session:           sess,
		Progress:          pf,
		LearnerStateFound: true,
		Now:               baseTime.Add(4 * time.Hour),
	})

	if d.Passed != 1 || d.IndependentSolves != 1 || d.AssistedSolves != 0 || d.Unfinished != 2 {
		t.Fatalf("unexpected counts = %+v", d)
	}
	if d.RecordedSolveSeconds != 300 || d.TimedSolves != 1 {
		t.Fatalf("solve time = %ds (%d timed), want 300s (1 timed)", d.RecordedSolveSeconds, d.TimedSolves)
	}
	if d.RecordedFailedAttempts != 0 {
		t.Fatalf("unexpected failed attempts = %d (exam and future fails must be excluded)", d.RecordedFailedAttempts)
	}
	if d.Items[0].State != practice.ResultPassed || d.Items[0].HintsUsed != 0 || d.Items[0].DurationSeconds != 300 {
		t.Fatalf("item 0 = %+v", d.Items[0])
	}
	if d.Items[1].State != practice.ResultSkipped || d.Items[2].State != practice.ResultSkipped {
		t.Fatalf("item 1 & 2 = %+v, %+v", d.Items[1], d.Items[2])
	}

	// History summary must match Build identically.
	h := SummarizeHistoryEntry(sess, pf, true, "")
	if h.Passed != d.Passed || h.IndependentSolves != d.IndependentSolves || h.AssistedSolves != d.AssistedSolves || h.RecordedSolveSeconds != d.RecordedSolveSeconds || h.RecordedFailedAttempts != d.RecordedFailedAttempts {
		t.Fatalf("history mismatch: got %+v vs debrief %+v", h, d)
	}
}

func TestBuildRecordsRealFailureEvidenceWithoutFabrication(t *testing.T) {
	sess := &practice.Session{
		Version:      practice.SchemaVersion,
		ID:           "practice-20261214-090000.000",
		Target:       "cka",
		Minutes:      20,
		ProgressFile: "/tmp/pinned.db",
		Status:       practice.StatusEnded,
		StartedAt:    ts(0),
		EndedAt:      ts(20 * time.Minute),
		Cursor:       1,
		Items: []practice.Item{
			{Exercise: "ex-recovered", EstimatedMinutes: 10, LaunchedAt: ts(0), AdvancedAt: ts(10 * time.Minute)},
			{Exercise: "ex-stuck", EstimatedMinutes: 10, LaunchedAt: ts(10 * time.Minute)},
		},
	}

	// Out-of-order attempt log to test chronological sorting.
	pf := &progress.File{
		Version: progress.CurrentVersion,
		AttemptLog: []progress.AttemptRecord{
			{Exercise: "ex-recovered", CompletedAt: ts(8 * time.Minute), Passed: true, ColdSolve: true, DurationSeconds: 420},
			{Exercise: "ex-recovered", CompletedAt: ts(3 * time.Minute), Passed: false, ChecksPassed: 1, ChecksTotal: 3},
			{Exercise: "ex-stuck", CompletedAt: ts(14 * time.Minute), Passed: false, ChecksPassed: 0, ChecksTotal: 2},
			{Exercise: "ex-stuck", CompletedAt: ts(18 * time.Minute), Passed: false, ChecksPassed: 1, ChecksTotal: 2},
		},
	}

	d := Build(Input{Session: sess, Progress: pf, LearnerStateFound: true, Now: baseTime.Add(25 * time.Minute)})
	if d.RecordedFailedAttempts != 3 {
		t.Fatalf("RecordedFailedAttempts = %d, want 3", d.RecordedFailedAttempts)
	}
	if d.Items[0].State != practice.ResultPassed || d.Items[0].FailedAttempts != 1 || d.Items[0].RecordedAttempts != 2 {
		t.Fatalf("item 0 = %+v", d.Items[0])
	}
	if d.Items[1].State != practice.ResultSkipped || d.Items[1].FailedAttempts != 2 || d.Items[1].RecordedAttempts != 2 {
		t.Fatalf("item 1 = %+v", d.Items[1])
	}
	if len(d.NextSteps) == 0 || d.NextSteps[0].Kind != NextKindRevisitUnfinished || d.NextSteps[0].Exercise != "ex-stuck" {
		t.Fatalf("expected ex-stuck as top next step, got %+v", d.NextSteps)
	}
}

func TestBuildActiveSessionNextSteps(t *testing.T) {
	sess := &practice.Session{
		Version:      practice.SchemaVersion,
		ID:           "practice-20261214-090000.000",
		Target:       "daily",
		Minutes:      20,
		ProgressFile: "/tmp/p.yaml",
		Status:       practice.StatusActive,
		StartedAt:    ts(0),
		Cursor:       0,
		Items: []practice.Item{
			{Exercise: "ex-1", EstimatedMinutes: 10, LaunchedAt: ts(0)},
			{Exercise: "ex-2", EstimatedMinutes: 10},
		},
	}

	// Unverified active item -> resume.
	d := Build(Input{Session: sess, Progress: &progress.File{}, LearnerStateFound: false, Now: baseTime.Add(time.Minute)})
	if d.CurrentVerified || d.RemainingMinutes != 20 || len(d.NextSteps) != 1 || d.NextSteps[0].Kind != NextKindResume || d.NextSteps[0].Command != "gymctl resume" {
		t.Fatalf("unverified active = %+v", d)
	}
	if len(d.Observations) == 0 || !strings.Contains(d.Observations[0], "does not exist yet") {
		t.Fatalf("expected missing state observation, got %v", d.Observations)
	}

	// Verified active item -> advance.
	pf := &progress.File{
		AttemptLog: []progress.AttemptRecord{
			{Exercise: "ex-1", CompletedAt: ts(3 * time.Minute), Passed: true, ColdSolve: true, DurationSeconds: 180},
		},
	}
	d = Build(Input{Session: sess, Progress: pf, LearnerStateFound: true, Now: baseTime.Add(4 * time.Minute)})
	if !d.CurrentVerified || d.RemainingMinutes != 10 || len(d.NextSteps) == 0 || d.NextSteps[0].Kind != NextKindAdvance || d.NextSteps[0].Command != "gymctl practice --next" {
		t.Fatalf("verified active = %+v", d)
	}
}

func TestBuildLegacyV1StatusFallback(t *testing.T) {
	sess := &practice.Session{
		Version:      practice.SchemaVersion,
		ID:           "practice-20261214-090000.000",
		Target:       "daily",
		Minutes:      15,
		ProgressFile: "/tmp/p.yaml",
		Status:       practice.StatusCompleted,
		StartedAt:    ts(0),
		EndedAt:      ts(10 * time.Minute),
		Items: []practice.Item{
			{Exercise: "ex-legacy-cold", EstimatedMinutes: 10, LaunchedAt: ts(0), AdvancedAt: ts(5 * time.Minute)},
			{Exercise: "ex-legacy-hint", EstimatedMinutes: 5, LaunchedAt: ts(5 * time.Minute), AdvancedAt: ts(10 * time.Minute)},
		},
	}
	pf := &progress.File{
		Version: progress.CurrentVersion,
		Exercises: map[string]progress.ExerciseStatus{
			"ex-legacy-cold": {Status: "completed", CompletedAt: ts(4 * time.Minute), TimeSpent: "4m 15s", HintsUsed: 0},
			"ex-legacy-hint": {Status: "completed", CompletedAt: ts(9 * time.Minute), HintsUsed: 1},
		},
	}

	d := Build(Input{Session: sess, Progress: pf, LearnerStateFound: true, Now: baseTime.Add(11 * time.Minute)})
	if d.Passed != 2 || d.IndependentSolves != 1 || d.AssistedSolves != 1 {
		t.Fatalf("legacy counts = %+v", d)
	}
	if !d.Items[0].LegacyFallback || !d.Items[0].DurationRecorded || d.Items[0].DurationSeconds != 255 {
		t.Fatalf("item 0 = %+v", d.Items[0])
	}
	if !d.Items[1].LegacyFallback || d.Items[1].DurationRecorded {
		t.Fatalf("item 1 = %+v", d.Items[1])
	}
}

func TestBuildWithCatalogEnrichesNextSteps(t *testing.T) {
	sess := &practice.Session{
		Version:      practice.SchemaVersion,
		ID:           "practice-20261214-090000.000",
		Target:       "k8s-admin",
		Minutes:      15,
		ProgressFile: "/tmp/p.db",
		Status:       practice.StatusCompleted,
		StartedAt:    ts(0),
		EndedAt:      ts(8 * time.Minute),
		Items: []practice.Item{
			{Exercise: "01-base", EstimatedMinutes: 10, LaunchedAt: ts(0), AdvancedAt: ts(8 * time.Minute)},
		},
	}
	pf := &progress.File{Version: progress.CurrentVersion, Exercises: map[string]progress.ExerciseStatus{}}
	progress.RecordAttempt(pf, progress.AttemptRecord{
		Exercise:        "01-base",
		CompletedAt:     ts(6 * time.Minute),
		DurationSeconds: 360,
		Passed:          true,
	}, 600)
	st := pf.Exercises["01-base"]
	st.Status = "completed"
	st.CompletedAt = ts(6 * time.Minute)
	pf.Exercises["01-base"] = st

	entries := []scenario.CatalogEntry{
		catalogEntry("01-base", "k8s-admin", 1, "10m", nil),
		catalogEntry("02-next", "k8s-admin", 2, "15m", []string{"01-base"}),
		catalogEntry("03-locked", "k8s-admin", 3, "15m", []string{"02-next"}),
	}

	d := Build(Input{
		Session:           sess,
		Progress:          pf,
		LearnerStateFound: true,
		Entries:           entries,
		Now:               baseTime.Add(10 * time.Minute),
	})

	if !d.CatalogAvailable {
		t.Fatal("expected CatalogAvailable=true")
	}
	if len(d.NextSteps) != 1 || d.NextSteps[0].Kind != NextKindRecommendedDrill || d.NextSteps[0].Exercise != "02-next" {
		t.Fatalf("expected adaptive recommendation for 02-next, got %+v", d.NextSteps)
	}
	if !strings.Contains(d.NextSteps[0].Reason, "unlocks 03-locked") {
		t.Fatalf("expected unlock explanation in reason, got %q", d.NextSteps[0].Reason)
	}
}

func TestBuildOverPaceIndependentSolve(t *testing.T) {
	sess := &practice.Session{
		Version:      practice.SchemaVersion,
		ID:           "practice-20261214-090000.000",
		Target:       "daily",
		Minutes:      20,
		ProgressFile: "/tmp/p.yaml",
		Status:       practice.StatusCompleted,
		StartedAt:    ts(0),
		EndedAt:      ts(16 * time.Minute),
		Items: []practice.Item{
			{Exercise: "ex-slow", EstimatedMinutes: 10, LaunchedAt: ts(0), AdvancedAt: ts(16 * time.Minute)},
		},
	}
	pf := &progress.File{Version: progress.CurrentVersion, Exercises: map[string]progress.ExerciseStatus{}}
	progress.RecordAttempt(pf, progress.AttemptRecord{
		Exercise:        "ex-slow",
		CompletedAt:     ts(15 * time.Minute),
		DurationSeconds: 900, // 15m vs 10m est
		Passed:          true,
	}, 600)

	d := Build(Input{Session: sess, Progress: pf, LearnerStateFound: true, Now: baseTime.Add(17 * time.Minute)})
	if d.IndependentSolves != 1 || d.OverPaceSolves != 1 {
		t.Fatalf("unexpected over-pace counts: %+v", d)
	}
	if len(d.NextSteps) != 1 || d.NextSteps[0].Kind != NextKindPracticePace || d.NextSteps[0].Exercise != "ex-slow" {
		t.Fatalf("expected practice_pace step, got %+v", d.NextSteps)
	}
}

func TestBuildReportsCorrectedSolves(t *testing.T) {
	sess := &practice.Session{
		Version: practice.SchemaVersion, ID: "practice-20261214-090000.000", Target: "gx-ia", Minutes: 20,
		Status: practice.StatusCompleted, StartedAt: ts(0), EndedAt: ts(20 * time.Minute), Cursor: 2,
		Items: []practice.Item{
			{Exercise: "ex-first", EstimatedMinutes: 10, LaunchedAt: ts(0), AdvancedAt: ts(6 * time.Minute)},
			{Exercise: "ex-fixed", EstimatedMinutes: 10, LaunchedAt: ts(6 * time.Minute), AdvancedAt: ts(18 * time.Minute)},
		},
	}
	pf := &progress.File{Version: progress.CurrentVersion, Exercises: map[string]progress.ExerciseStatus{}}
	progress.RecordAttempt(pf, progress.AttemptRecord{Exercise: "ex-first", CompletedAt: ts(5 * time.Minute), DurationSeconds: 270, Passed: true}, 600)
	progress.RecordAttempt(pf, progress.AttemptRecord{Exercise: "ex-fixed", CompletedAt: ts(17 * time.Minute), DurationSeconds: 400, Passed: true, FailedChecks: 3}, 600)

	d := Build(Input{Session: sess, Progress: pf, Now: baseTime.Add(time.Hour)})
	if d.IndependentSolves != 1 || d.CorrectedSolves != 1 || d.AssistedSolves != 0 {
		t.Fatalf("independent=%d corrected=%d assisted=%d", d.IndependentSolves, d.CorrectedSolves, d.AssistedSolves)
	}
	if d.Items[0].SolveMode != SolveModeIndependent || d.Items[1].SolveMode != SolveModeCorrected || d.Items[1].ColdSolve {
		t.Fatalf("solve modes: %+v", d.Items)
	}
	redo := false
	for _, step := range d.NextSteps {
		if step.Exercise == "ex-fixed" && step.Kind == NextKindRedoCold && strings.Contains(step.Reason, "first try") {
			redo = true
		}
	}
	if !redo {
		t.Fatalf("a corrected solve should be queued for a first-try repeat: %+v", d.NextSteps)
	}
}

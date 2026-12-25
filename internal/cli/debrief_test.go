package cli

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gymctl/internal/checks"
	"gymctl/internal/progress"
	"gymctl/internal/questions"
	"gymctl/internal/scenario"
)

func TestCheckPracticeDebrief(t *testing.T) {
	for _, ext := range []string{".yaml", ".db"} {
		t.Run(ext, func(t *testing.T) {
			h := newPracticeHarness(t)
			h.now = time.Now().Add(-time.Minute)
			h.progress = filepath.Join(t.TempDir(), "learner"+ext)
			if _, err := h.run(newDrillCmd(), "20m", "zz-practice", "--progress-file", h.progress); err != nil {
				t.Fatal(err)
			}
			item := h.session().Items[0]
			outputFormat = "json"
			for i := 0; i < 2; i++ {
				out, err := h.run(newCheckCmd(), item.Exercise, "--no-cleanup")
				var result struct {
					Score   int
					Debrief *exerciseDebrief
				}
				if err != nil || json.Unmarshal([]byte(out), &result) != nil || result.Score != 10 {
					t.Fatalf("check %d: %v, %s", i, err, out)
				}
				d := result.Debrief
				if i == 1 {
					if d != nil {
						t.Fatalf("recheck claimed another attempt: %s", out)
					}
					continue
				}
				if d == nil || d.Domain == nil || d.Domain.Name != item.Domain || d.Domain.Before != 0 || d.Domain.After != 33 || d.NextCommand != "gymctl practice --next" || d.SolveMode != "independent" || d.NextReviewAt == "" {
					t.Fatalf("unexpected debrief: %s", out)
				}
				if strings.Contains(d.text(), "Time ") || strings.Contains(d.text(), "previous") {
					t.Fatalf("invented timing: %s", d.text())
				}
			}
			pf, err := progress.Load(h.progress)
			if err != nil || len(pf.AttemptLog) != 1 {
				t.Fatalf("state: %+v, %v", pf, err)
			}
		})
	}
}

func TestAssistedExerciseDebrief(t *testing.T) {
	h := newPracticeHarness(t)
	ex := &scenario.Exercise{}
	ex.Metadata.Name = "practice-alpha"
	ex.Spec.Points = 100
	ex.Spec.Hints = []scenario.Hint{{Cost: 10}}
	ex.Spec.LearningOutcomes = []string{"Trace a service selector"}
	ex.Spec.Tags = []string{"fallback"}
	pf := &progress.File{Version: progress.CurrentVersion, Exercises: map[string]progress.ExerciseStatus{}}
	for _, rec := range []progress.AttemptRecord{
		{Passed: true, DurationSeconds: 5},
		{Passed: true, DurationSeconds: 6, HintsUsed: 1, ExamSessionID: "exam"},
		{Passed: false, DurationSeconds: 7, HintsUsed: 1},
		{Passed: true, DurationSeconds: 90, HintsUsed: 1},
		{Passed: true, DurationSeconds: 120, HintsUsed: 1},
	} {
		rec.Exercise = ex.Metadata.Name
		progress.RecordAttempt(pf, rec, 600)
	}
	st := pf.Exercises[ex.Metadata.Name]
	st.HintsUsed = 1
	st.Status = "in_progress"
	pf.Exercises[ex.Metadata.Name] = st
	if err := progress.Save(h.progress, pf); err != nil {
		t.Fatal(err)
	}
	if err := questions.SaveTutorState(h.gymDir, &questions.TutorStateFile{CoachTiers: map[string]int{ex.Metadata.Name: 2}}); err != nil {
		t.Fatal(err)
	}
	score, d, err := markCompleted(ex, checks.Report{Results: []checks.Result{{Passed: true}}, PassedCount: 1}, 60)
	if err != nil || score != 90 || d == nil || d.PreviousBestSeconds != 90 || d.Domain != nil {
		t.Fatalf("got %d %+v %v", score, d, err)
	}
	d.Domain = &domainChange{Name: "Networking", Before: 30, After: 30}
	for _, want := range []string{"Networking readiness unchanged at 30%", "Score 90/100 · assisted · 1 hint · coach L2", "previous assisted best 1m 30s", "new best!", "Trace a service selector", "try without help", "gymctl home"} {
		if !strings.Contains(d.text(), want) {
			t.Errorf("missing %q in %s", want, d.text())
		}
	}
}

func TestFailedCheckHasNoDebrief(t *testing.T) {
	h := newGradeHarness(t)
	outputFormat = "json"
	cmd := newCheckCmd()
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	out, err := h.run(cmd, "grade-me", "--no-cleanup")
	if err == nil || !json.Valid([]byte(out)) || strings.Contains(out, "debrief") {
		t.Fatalf("failed check: %v %s", err, out)
	}
}

func TestCockpitPracticeReopensPreviousSolveOnce(t *testing.T) {
	h := newPracticeHarness(t)
	h.now = time.Now().Add(-time.Minute)
	for _, name := range []string{"practice-alpha", "practice-beta"} {
		h.pass(name)
	}
	pf, err := progress.Load(h.progress)
	if err != nil {
		t.Fatal(err)
	}
	for name, status := range pf.Exercises {
		status.Status = "completed"
		status.CompletedAt = status.LastAttemptAt
		pf.Exercises[name] = status
	}
	if err := progress.Save(h.progress, pf); err != nil {
		t.Fatal(err)
	}
	h.now = time.Now().Add(-time.Second)
	if _, err := h.run(newDrillCmd(), "20m", "zz-practice", "--cockpit"); err != nil {
		t.Fatal(err)
	}
	item := h.session().Items[0]
	out, err := h.run(newCheckCmd(), item.Exercise, "--no-cleanup")
	if err != nil || !strings.Contains(out, "Next: gymctl practice --next") {
		t.Fatalf("new practice pass: %v %s", err, out)
	}
	if _, err := h.run(newResumeCmd()); err == nil || !strings.Contains(err.Error(), "already verified") {
		t.Fatalf("resume should require --next: %v", err)
	}
	_, d, err := markCompleted(&scenario.Exercise{Metadata: scenario.ExerciseMeta{Name: item.Exercise}}, checks.Report{Results: []checks.Result{{Passed: true}}, PassedCount: 1}, 60)
	if err != nil || d != nil {
		t.Fatalf("resume reopened the completed item: %+v %v", d, err)
	}
}

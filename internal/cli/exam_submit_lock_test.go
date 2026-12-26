package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	internalexam "gymctl/internal/exam"
	"gymctl/internal/progress"
	"gymctl/internal/telemetry"
)

func init() {
	lockHelperModes["submit"] = func(arg string) error {
		if arg == "die-after-progress" {
			// As good as a kill: no deferred cleanup runs.
			examSubmitProgressSaved = func() { os.Exit(7) }
		}
		_, _, _, err := submitActiveExam(context.Background(), filepath.Join(os.Getenv("HOME"), ".gym"))
		return err
	}
}

var lockExamQuestions = []string{"lock-q1", "lock-q2"}

// newLockExamHarness adds two exam questions whose grader is an external
// command that counts its runs in $HOME/grader-runs, takes a moment, and
// takes four seconds while $HOME/slow exists.
func newLockExamHarness(t *testing.T) *practiceHarness {
	t.Helper()
	h := newPracticeHarness(t)
	for i, name := range lockExamQuestions {
		spec := fmt.Sprintf(`apiVersion: gym.jerry.io/v1
kind: Exercise
metadata:
  name: %s
  title: %s
  track: zz-practice
  order: %d
spec:
  difficulty: beginner
  estimatedTime: 10m
  points: 10
  description: slow grader
  environment:
    type: local
  checks:
    - name: graded
      type: script
      script: 'echo %s >> "$HOME/grader-runs"; if [ -e "$HOME/slow" ]; then touch "$HOME/grading-started"; sleep 4; else sleep 0.15; fi'
  hints:
    - cost: 0
      content: hint
`, name, name, i+5, name)
		dir := filepath.Join(tasksDir, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "task.yaml"), []byte(spec), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return h
}

func startLockExam(t *testing.T, gymDir, id string) {
	t.Helper()
	now := time.Now().UTC()
	s := &internalexam.Session{
		ID: id, ExamID: "zz-exam", ExamName: "Lock Exam", Mode: internalexam.ModePractice, Backend: "local",
		DurationMinutes: 60, PassingScorePercent: 70, Status: internalexam.StatusActive,
		StartedAt: now.Format(time.RFC3339), DeadlineAt: now.Add(time.Hour).Format(time.RFC3339), LastFocusAt: now.Format(time.RFC3339),
	}
	for i, name := range lockExamQuestions {
		s.Questions = append(s.Questions, internalexam.QuestionState{Index: i + 1, Exercise: name, Domain: "Everything", Visited: true, Seed: int64(i + 1)})
	}
	if err := internalexam.SaveSession(gymDir, s); err != nil {
		t.Fatal(err)
	}
	if err := internalexam.SetActiveSession(gymDir, s.ID); err != nil {
		t.Fatal(err)
	}
}

func graderRuns(t *testing.T) int {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), "grader-runs"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return strings.Count(string(data), "\n")
}

// examRecords returns how often each question of the session is in the
// attempt log, and the number of records that belong to no exam.
func examRecords(t *testing.T, path, sessionID string) (perQuestion map[string]int, others int) {
	t.Helper()
	pf, err := progress.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	perQuestion = map[string]int{}
	for _, rec := range pf.AttemptLog {
		switch rec.ExamSessionID {
		case sessionID:
			perQuestion[rec.Exercise]++
		case "":
			others++
		}
	}
	return perQuestion, others
}

func examEvents(t *testing.T, gymDir string) int {
	t.Helper()
	f, err := telemetry.Load(gymDir)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, ev := range f.Events {
		if ev.Kind == telemetry.EventExamPass || ev.Kind == telemetry.EventExamFail {
			n++
		}
	}
	return n
}

func assertSubmittedOnce(t *testing.T, h *practiceHarness, id string) {
	t.Helper()
	s, err := internalexam.LoadSession(h.gymDir, id)
	if err != nil {
		t.Fatal(err)
	}
	if s.Status != internalexam.StatusSubmitted || s.Submitting != nil || s.SubmittedAt == "" || s.TotalScorePercent != 100 || !s.Passed {
		t.Fatalf("session after submission: %+v", s)
	}
	for _, q := range s.Questions {
		if !q.Passed || q.ChecksPassed != 1 || q.ChecksTotal != 1 {
			t.Fatalf("question result not recorded in the session: %+v", q)
		}
	}
	per, _ := examRecords(t, h.progress, id)
	for _, name := range lockExamQuestions {
		if per[name] != 1 {
			t.Fatalf("%s is recorded %d times in progress, want once: %v", name, per[name], per)
		}
	}
	report, err := os.ReadFile(filepath.Join(internalexam.SessionDir(h.gymDir, id), internalexam.ScorecardFilename))
	if err != nil || !strings.Contains(string(report), "PASS") {
		t.Fatalf("scorecard: %v\n%s", err, report)
	}
	if _, err := internalexam.LoadActiveSession(h.gymDir); err == nil {
		t.Fatal("the exam is still active after submission")
	}
}

// TestConcurrentExamSubmitRecordsOnce: four `gymctl exam submit` processes
// start at the same moment, six exams in a row, while this process keeps
// updating the progress file. Exactly one submission wins each exam; the
// others are refused with a message; the graders run once per question;
// progress and telemetry hold each result once; and none of the progress
// updates made during grading is lost. Before submission was locked, every
// process graded and recorded, and the progress file each had loaded before
// grading replaced whatever was saved meanwhile.
func TestConcurrentExamSubmitRecordsOnce(t *testing.T) {
	const exams, submitters, noise = 6, 4, 12
	h := newLockExamHarness(t)
	for round := range exams {
		id := fmt.Sprintf("lock-exam-%d", round)
		startLockExam(t, h.gymDir, id)

		type result struct {
			err error
			out string
		}
		results := make(chan result, submitters)
		var wg sync.WaitGroup
		for range submitters {
			wg.Go(func() {
				out, err := lockHelper("submit", "").CombinedOutput()
				results <- result{err, string(out)}
			})
		}
		// Meanwhile another gymctl process records attempts of its own.
		wg.Go(func() {
			for n := range noise {
				err := progress.Update(h.progress, func(pf *progress.File) error {
					pf.AttemptLog = append(pf.AttemptLog, progress.AttemptRecord{ID: fmt.Sprintf("noise-%d-%d", round, n), Exercise: "practice-alpha"})
					return nil
				})
				if err != nil {
					results <- result{err, "progress update during submission"}
				}
				time.Sleep(20 * time.Millisecond)
			}
		})
		wg.Wait()
		close(results)

		won := 0
		for r := range results {
			if r.err == nil {
				won++
				continue
			}
			refused := strings.Contains(r.out, "is being submitted by another gymctl process") ||
				strings.Contains(r.out, "was already submitted") || strings.Contains(r.out, "no active exam session")
			if !refused {
				t.Fatalf("exam %d: a submission failed without a clear refusal: %v\n%s", round, r.err, r.out)
			}
		}
		if won != 1 {
			t.Fatalf("exam %d: %d submissions succeeded, want exactly 1", round, won)
		}
		assertSubmittedOnce(t, h, id)
		if _, others := examRecords(t, h.progress, id); others != (round+1)*noise {
			t.Fatalf("exam %d: %d of %d progress updates made by another process survived", round, others, (round+1)*noise)
		}
		if got, want := graderRuns(t), (round+1)*len(lockExamQuestions); got != want {
			t.Fatalf("exam %d: graders ran %d times, want %d: the exam was graded more than once", round, got, want)
		}
		if got, want := examEvents(t, h.gymDir), (round+1)*len(lockExamQuestions); got != want {
			t.Fatalf("exam %d: %d exam events in telemetry, want %d", round, got, want)
		}
	}
}

// TestExamSubmitKilledWhileGrading: a submission that is killed while its
// graders run has recorded nothing, blocks nobody, and is simply repeated.
// While it runs, a second submit, an abort, opening a question, a check and
// a saved answer are refused at once with a message; everything else works.
func TestExamSubmitKilledWhileGrading(t *testing.T) {
	h := newLockExamHarness(t)
	home := os.Getenv("HOME")
	const id = "lock-exam-kill"
	startLockExam(t, h.gymDir, id)
	if err := os.WriteFile(filepath.Join(home, "slow"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	submitter := lockHelper("submit", "")
	if err := submitter.Start(); err != nil {
		t.Fatal(err)
	}
	killed := false
	defer func() {
		if !killed {
			_ = submitter.Process.Kill()
			_ = submitter.Wait()
		}
	}()
	deadline := time.Now().Add(20 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(home, "grading-started")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the submitter never started grading")
		}
		time.Sleep(5 * time.Millisecond)
	}

	// The session is still active and says who is submitting it.
	s, err := internalexam.LoadActiveSession(h.gymDir)
	if err != nil || s.Submitting == nil || s.Submitting.PID != submitter.Process.Pid {
		t.Fatalf("session during grading: %+v %v", s, err)
	}
	var submitting *internalexam.SubmittingError
	refusals := map[string]func() error{
		"second submit": func() error { _, _, _, err := submitActiveExam(t.Context(), h.gymDir); return err },
		"abort":         func() error { _, err := h.run(newExamAbortCmd()); return err },
		"open question": func() error { _, _, err := activateExamQuestion(t.Context(), h.gymDir, s, 1); return err },
		"check":         func() error { _, err := strictExamCheck(lockExamQuestions[0]); return err },
		"finish check":  func() error { return examSubmissionGuard(lockExamQuestions[1]) },
	}
	for name, attempt := range refusals {
		started := time.Now()
		err := attempt()
		if !errors.As(err, &submitting) || !strings.Contains(err.Error(), "is being submitted by another gymctl process") || !strings.Contains(err.Error(), id) {
			t.Fatalf("%s during a submission: %v", name, err)
		}
		if took := time.Since(started); took > time.Second {
			t.Fatalf("%s waited %s before it was refused", name, took)
		}
	}
	// Nothing else hangs behind the submission.
	started := time.Now()
	if err := progress.Update(h.progress, func(pf *progress.File) error {
		pf.AttemptLog = append(pf.AttemptLog, progress.AttemptRecord{ID: "meanwhile", Exercise: "practice-alpha"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := internalexam.UpdateSession(h.gymDir, id, func(s *internalexam.Session) error {
		s.Questions[1].Flagged = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := examSubmissionGuard("practice-alpha"); err != nil {
		t.Fatalf("an exercise outside the exam is refused: %v", err)
	}
	if took := time.Since(started); took > time.Second {
		t.Fatalf("other commands waited %s behind the submission", took)
	}

	if err := submitter.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = submitter.Wait()
	killed = true

	// Killed mid-grading: nothing recorded, the exam is still there.
	if per, _ := examRecords(t, h.progress, id); len(per) != 0 {
		t.Fatalf("a killed submission recorded results: %v", per)
	}
	s, err = internalexam.LoadActiveSession(h.gymDir)
	if err != nil || s.Status != internalexam.StatusActive {
		t.Fatalf("session after the kill: %+v %v", s, err)
	}
	if claim := internalexam.SubmissionInProgress(h.gymDir, s); claim != nil {
		t.Fatalf("the dead submitter still counts as submitting: %+v", claim)
	}
	if err := os.Remove(filepath.Join(home, "slow")); err != nil {
		t.Fatal(err)
	}
	started = time.Now()
	if _, _, _, err := submitActiveExam(t.Context(), h.gymDir); err != nil {
		t.Fatalf("submit after the killed one: %v", err)
	}
	if took := time.Since(started); took > 3*time.Second {
		t.Fatalf("the retry waited %s on the dead process", took)
	}
	assertSubmittedOnce(t, h, id)
	saved, err := internalexam.LoadSession(h.gymDir, id)
	if err != nil || !saved.Questions[1].Flagged {
		t.Fatalf("the flag set during grading was lost: %+v %v", saved, err)
	}
	if _, others := examRecords(t, h.progress, id); others != 1 {
		t.Fatalf("the progress update made during grading was lost (%d other records)", others)
	}
}

// TestExamSubmitKilledAfterProgressSaved: the process dies between saving
// progress and saving the session. The session is not marked submitted; the
// retry reuses the recorded attempts instead of grading and recording again.
func TestExamSubmitKilledAfterProgressSaved(t *testing.T) {
	h := newLockExamHarness(t)
	const id = "lock-exam-halfway"
	startLockExam(t, h.gymDir, id)

	out, err := lockHelper("submit", "die-after-progress").CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 7 {
		t.Fatalf("the submitter should have died halfway: %v\n%s", err, out)
	}
	s, err := internalexam.LoadActiveSession(h.gymDir)
	if err != nil || s.Status != internalexam.StatusActive || s.SubmittedAt != "" {
		t.Fatalf("session marked submitted before it was saved with results: %+v %v", s, err)
	}
	per, _ := examRecords(t, h.progress, id)
	if per[lockExamQuestions[0]] != 1 || per[lockExamQuestions[1]] != 1 {
		t.Fatalf("progress after the interrupted commit: %v", per)
	}
	runs := graderRuns(t)

	if _, _, _, err := submitActiveExam(t.Context(), h.gymDir); err != nil {
		t.Fatalf("retry: %v", err)
	}
	assertSubmittedOnce(t, h, id)
	if got := graderRuns(t); got != runs {
		t.Fatalf("the retry graded recorded questions again (%d grader runs, was %d)", got, runs)
	}
	if got := examEvents(t, h.gymDir); got > len(lockExamQuestions) {
		t.Fatalf("%d exam events for %d questions: a result was counted twice", got, len(lockExamQuestions))
	}
	// A third submit has nothing to do.
	if _, _, _, err := submitActiveExam(t.Context(), h.gymDir); err == nil {
		t.Fatal("a submitted exam was submitted again")
	}
}

// TestStaleSessionCopyCannotUndoSubmission: the cockpit holds its own copy
// of the session. Saving it after another process submitted or aborted the
// exam must not bring the exam back.
func TestStaleSessionCopyCannotUndoSubmission(t *testing.T) {
	h := newLockExamHarness(t)
	const id = "lock-exam-stale"
	startLockExam(t, h.gymDir, id)
	stale, err := internalexam.LoadActiveSession(h.gymDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := submitActiveExam(t.Context(), h.gymDir); err != nil {
		t.Fatal(err)
	}
	stale.Questions[0].Flagged = true
	if err := internalexam.SaveSession(h.gymDir, stale); err == nil || !strings.Contains(err.Error(), "already submitted") {
		t.Fatalf("a stale active copy replaced the submitted session: %v", err)
	}
	if _, _, err := activateExamQuestion(t.Context(), h.gymDir, stale, 1); err == nil || !strings.Contains(err.Error(), "already submitted") {
		t.Fatalf("a question of a submitted exam was opened: %v", err)
	}
	assertSubmittedOnce(t, h, id)
}

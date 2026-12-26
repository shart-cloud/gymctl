package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gymctl/internal/checks"
	internalexam "gymctl/internal/exam"
	"gymctl/internal/mcpserver"
	"gymctl/internal/pack"
	"gymctl/internal/progress"
	"gymctl/internal/questions"
	"gymctl/internal/scenario"
	"gymctl/internal/statefile"
	"gymctl/internal/telemetry"
)

func evaluateExercise(ctx context.Context, ex *scenario.Exercise, dir string) (checks.Report, error) {
	if err := configureExerciseKubeconfigEnv(ctx, ex); err != nil {
		return checks.Report{}, err
	}
	if err := exportCheckEnv(ex, dir); err != nil {
		return checks.Report{}, err
	}
	paths := checks.Paths{TaskDir: dir, PackDir: packRootFor(dir)}
	if ex.Spec.Environment.Type == "docker" || ex.Spec.Answers != nil {
		workspace, err := resolveWorkDir(ex.Metadata.Name)
		if err != nil {
			return checks.Report{}, err
		}
		paths.Workspace = workspace
		paths.AnswerKey = resolveExerciseAnswerKey(ex, dir)
	}
	switch ex.Spec.Environment.Type {
	case "docker":
		paths.CheckDir = paths.Workspace
	case "local":
		paths.CheckDir = dir
	}
	return checks.Evaluate(ctx, ex, paths)
}

// packRootFor returns the root of the pack that holds taskDir, for field
// grader commands. Empty lets the grader assume tasks/<track>/<exercise>.
func packRootFor(taskDir string) string {
	root, _ := pack.FindPackRoot(taskDir)
	return root
}

func checkSummary(name string, r checks.Report) *mcpserver.CheckSummary {
	sum := &mcpserver.CheckSummary{Exercise: name, AllPassed: r.AllPassed(), PassedCount: r.PassedCount, TotalCount: len(r.Results)}
	for _, c := range r.Results {
		sum.Checks = append(sum.Checks, mcpserver.SafeCheckOutcome{Name: c.Name, Passed: c.Passed, Message: c.Message, Ungraded: c.Ungraded, BlockedBy: c.BlockedBy})
	}
	return sum
}

func activeExamQuestion(name string, s *internalexam.Session) (bool, error) {
	if s == nil {
		dir, err := resolveGymDir()
		if err != nil {
			return false, err
		}
		s, err = internalexam.LoadActiveSession(dir)
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("load active exam: %w", err)
		}
	}
	for _, q := range s.Questions {
		if q.Exercise == name {
			return true, nil
		}
	}
	return false, nil
}

type checkCompletion struct {
	focusNote string
	score     int
	debrief   *exerciseDebrief
	exam      bool
	// nothingToGrade marks a failed check that found no learner answers or
	// work product. It is reported as such and never recorded as a failure.
	nothingToGrade bool
	// couldNotGrade marks a check in which nothing was wrong except graders
	// that could not run. That is a harness problem: no failure is recorded.
	couldNotGrade bool
}

// couldNotGradeNote is shown when a grader command could not run.
const couldNotGradeNote = "Could not grade: a grader for this exercise failed to run. That is a problem with the exercise or its tools, not with your answer, and it was not recorded as a failed attempt."

// failedChecksFilename counts the failed check submissions of the attempt in
// progress, beside the attempt state and outside the learner's workspace.
const failedChecksFilename = "failed-checks"

func failedChecksPath(exerciseName string) (string, error) {
	dir, err := resolveAttemptStateDir(exerciseName)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, failedChecksFilename), nil
}

// failedChecks returns how many checks have failed in the current attempt.
func failedChecks(exerciseName string) int {
	path, err := failedChecksPath(exerciseName)
	if err != nil {
		return 0
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// noteFailedCheck records one more failed check for the current attempt, so
// a later pass is known to be corrected, not first-try.
func noteFailedCheck(exerciseName string) error {
	path, err := failedChecksPath(exerciseName)
	if err != nil {
		return err
	}
	// A check from the shell and one from the cockpit or the tutor can fail
	// at the same moment; both must count.
	unlock, err := statefile.Lock(path)
	if err != nil {
		return err
	}
	defer unlock()
	return statefile.WriteAtomic(path, []byte(strconv.Itoa(failedChecks(exerciseName)+1)+"\n"), 0o600)
}

// clearFailedChecks starts the count again for a new attempt.
func clearFailedChecks(exerciseName string) {
	if path, err := failedChecksPath(exerciseName); err == nil {
		_ = os.Remove(path)
	}
}

// nothingToGradeNote is shown instead of a failure verdict when a check runs
// before the learner has answered or produced anything.
const nothingToGradeNote = "Nothing to grade yet: no answers or work files found. This check was not recorded as a failed attempt."

// hasLearnerWork reports whether a check had anything of the learner's to
// grade: a typed answer, a selected multiple-choice option, or a file they
// created in the drill workspace. A failed check without any of these is an
// unanswered question, not a wrong answer, so it must not count as a failed
// attempt in telemetry, focus history or readiness.
//
// Work inside a cluster or container cannot be seen from here, so those
// exercises always count as attempted unless typed answers are their only
// grading and none was given.
func hasLearnerWork(ex *scenario.Exercise, r checks.Report) bool {
	for i, res := range r.Results {
		if res.SubmittedField != "" {
			return true
		}
		if i >= r.PracticalCount && (res.Passed || (res.Message != "no answer selected" && res.Message != "question not found in lab.md")) {
			return true
		}
	}
	if ex.Spec.Environment.Type != "local" && (ex.Spec.Answers == nil || len(ex.Spec.Checks) > 0) {
		return true
	}
	workDir, err := resolveWorkDir(ex.Metadata.Name)
	if err != nil {
		return true
	}
	return workspaceHasLearnerFiles(workDir, ex)
}

// workspaceHasLearnerFiles reports whether the workspace holds anything the
// learner made. The staged artifacts, QUESTION.md, the archive of an earlier
// attempt and the typed-answer file (graded field by field) do not count, and
// neither does a dotfile or an empty file or directory.
func workspaceHasLearnerFiles(workDir string, ex *scenario.Exercise) bool {
	entries, err := os.ReadDir(workDir)
	if err != nil {
		return false
	}
	answerFile := "answer.txt"
	if ex.Spec.Answers != nil && strings.TrimSpace(ex.Spec.Answers.File) != "" {
		answerFile = filepath.Clean(ex.Spec.Answers.File)
	}
	for _, e := range entries {
		switch e.Name() {
		case workspaceArtifactsDir, workspaceQuestionFile, answerFile:
			continue
		}
		if isWorkspaceArchive(e.Name()) {
			continue
		}
		if strings.HasPrefix(e.Name(), ".") {
			// Tool state such as shell history, not an answer.
			continue
		}
		if e.IsDir() {
			if children, err := os.ReadDir(filepath.Join(workDir, e.Name())); err == nil && len(children) > 0 {
				return true
			}
			continue
		}
		if info, err := e.Info(); err == nil && info.Size() > 0 {
			return true
		}
	}
	return false
}

// finishCheck is for explicit learner checks only. Exam attempts belong to
// submission, even when the learner checks a question outside the cockpit.
func finishCheck(ex *scenario.Exercise, r checks.Report, elapsedSec int64, session *internalexam.Session) (checkCompletion, error) {
	inExam, err := activeExamQuestion(ex.Metadata.Name, session)
	if err != nil {
		return checkCompletion{}, err
	}
	if inExam {
		if err := examSubmissionGuard(ex.Metadata.Name); err != nil {
			return checkCompletion{}, err
		}
		// A practice-mode exam shows check results before submission. A miss
		// is remembered so the submitted pass counts as corrected, not as a
		// first try. (A strict exam never gets this far: it shows no results.)
		if !r.AllPassed() && !r.OnlyUngraded() && hasLearnerWork(ex, r) {
			if err := noteFailedCheck(ex.Metadata.Name); err != nil {
				return checkCompletion{}, fmt.Errorf("record failed check: %w", err)
			}
		}
		return checkCompletion{exam: true}, nil
	}
	if !r.AllPassed() && !hasLearnerWork(ex, r) {
		return checkCompletion{nothingToGrade: true, focusNote: nothingToGradeNote}, nil
	}
	if !r.AllPassed() && r.OnlyUngraded() {
		// Nothing shows the learner was wrong, so nothing is recorded.
		return checkCompletion{couldNotGrade: true, focusNote: couldNotGradeNote}, nil
	}
	if !r.AllPassed() {
		// FailedNames leaves out answers whose grader could not run.
		recordExerciseTelemetry(ex, telemetry.EventCheckFail, r.FailedNames, "", 0, elapsedSec)
		if err := noteFailedCheck(ex.Metadata.Name); err != nil {
			return checkCompletion{}, fmt.Errorf("record failed check: %w", err)
		}
		note := observeFocus(ex, r)
		if len(r.UngradedNames) > 0 {
			note = strings.TrimSpace(couldNotGradeNote + "\n" + note)
		}
		return checkCompletion{focusNote: note}, nil
	}
	score, d, err := markCompleted(ex, r, elapsedSec)
	if err != nil {
		return checkCompletion{}, fmt.Errorf("save progress: %w", err)
	}
	recordExerciseTelemetry(ex, telemetry.EventCheckPass, nil, "", 0, elapsedSec)
	return checkCompletion{score: score, debrief: d}, nil
}

func recordGrade(pf *progress.File, report checks.Report, rec progress.AttemptRecord, targetSec int64) {
	rec.Passed = report.AllPassed()
	rec.ChecksPassed = report.PassedCount
	rec.ChecksTotal = len(report.Results)
	progress.RecordAttempt(pf, rec, targetSec)
}

func markCompleted(exercise *scenario.Exercise, report checks.Report, elapsedSec int64) (int, *exerciseDebrief, error) {
	path, err := resolveProgressFile()
	if err != nil {
		return 0, nil, err
	}

	// Held for the load-modify-save cycle: the CLI and the MCP server grade
	// from separate processes.
	unlock, err := progress.Lock(path)
	if err != nil {
		return 0, nil, err
	}
	defer unlock()
	progressFile, err := progress.Load(path)
	if err != nil {
		return 0, nil, err
	}

	entry := progressFile.Exercises[exercise.Metadata.Name]
	if entry.Status == "completed" {
		return entry.Score, nil, nil
	}
	prior := entry
	now := time.Now().UTC()
	entry.Status = "completed"
	entry.CompletedAt = now.Format(time.RFC3339Nano)
	baseScore := defaultPoints(exercise.Spec.Points)
	penalty := 0
	for i := 0; i < entry.HintsUsed && i < len(exercise.Spec.Hints); i++ {
		penalty += exercise.Spec.Hints[i].Cost
	}
	if penalty > baseScore {
		penalty = baseScore
	}
	entry.Score = baseScore - penalty
	durationSec := elapsedSec
	entry.TimeSpent = ""
	if started, err := time.Parse(time.RFC3339, entry.StartedAt); err == nil && started.Before(now) {
		durationSec = int64(now.Sub(started).Round(time.Second).Seconds())
	}
	if durationSec > 0 {
		entry.TimeSpent = formatDuration(time.Duration(durationSec) * time.Second)
	}
	progressFile.Exercises[exercise.Metadata.Name] = entry

	var seed int64
	if st, err := loadAttemptState(exercise.Metadata.Name); err == nil && st != nil {
		seed = st.Seed
	}
	coachTier := 0
	if gymDir, err := resolveGymDir(); err == nil {
		if ts, err := questions.LoadTutorState(gymDir); err == nil {
			coachTier = ts.CoachTiers[exercise.Metadata.Name]
		}
	}

	targetSec := int64(estimatedMinutes(exercise.Spec.EstimatedTime)) * 60
	recordGrade(progressFile, report, progress.AttemptRecord{
		Exercise:        exercise.Metadata.Name,
		Seed:            seed,
		StartedAt:       entry.StartedAt,
		CompletedAt:     entry.CompletedAt,
		DurationSeconds: durationSec,
		HintsUsed:       entry.HintsUsed,
		CoachTierUsed:   coachTier,
		FailedChecks:    failedChecks(exercise.Metadata.Name),
	}, targetSec)
	clearFailedChecks(exercise.Metadata.Name)

	if err := progress.Save(path, progressFile); err != nil {
		return 0, nil, err
	}
	d := buildExerciseDebrief(exercise, progressFile, prior, now, targetSec)
	d.addPracticeContext(path, progressFile, prior, now)
	return entry.Score, d, nil
}

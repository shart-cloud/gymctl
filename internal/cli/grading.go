package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"gymctl/internal/checks"
	internalexam "gymctl/internal/exam"
	"gymctl/internal/mcpserver"
	"gymctl/internal/progress"
	"gymctl/internal/questions"
	"gymctl/internal/scenario"
	"gymctl/internal/telemetry"
)

func evaluateExercise(ctx context.Context, ex *scenario.Exercise, dir string) (checks.Report, error) {
	if err := configureExerciseKubeconfigEnv(ctx, ex); err != nil {
		return checks.Report{}, err
	}
	if err := exportCheckEnv(ex, dir); err != nil {
		return checks.Report{}, err
	}
	paths := checks.Paths{TaskDir: dir}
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

func checkSummary(name string, r checks.Report) *mcpserver.CheckSummary {
	sum := &mcpserver.CheckSummary{Exercise: name, AllPassed: r.AllPassed(), PassedCount: r.PassedCount, TotalCount: len(r.Results)}
	for _, c := range r.Results {
		sum.Checks = append(sum.Checks, mcpserver.SafeCheckOutcome{Name: c.Name, Passed: c.Passed, Message: c.Message})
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
}

// finishCheck is for explicit learner checks only. Exam attempts belong to
// submission, even when the learner checks a question outside the cockpit.
func finishCheck(ex *scenario.Exercise, r checks.Report, elapsedSec int64, session *internalexam.Session) (checkCompletion, error) {
	inExam, err := activeExamQuestion(ex.Metadata.Name, session)
	if err != nil {
		return checkCompletion{}, err
	}
	if inExam {
		return checkCompletion{exam: true}, nil
	}
	if !r.AllPassed() {
		recordExerciseTelemetry(ex, telemetry.EventCheckFail, r.FailedNames, "", 0, elapsedSec)
		return checkCompletion{focusNote: observeFocus(ex, r)}, nil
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
	}, targetSec)

	if err := progress.Save(path, progressFile); err != nil {
		return 0, nil, err
	}
	d := buildExerciseDebrief(exercise, progressFile, prior, now, targetSec)
	d.addPracticeContext(path, progressFile, prior, now)
	return entry.Score, d, nil
}

package checks

import (
	"context"
	"fmt"
	"path/filepath"

	"gymctl/internal/scenario"
)

// Paths separates the learner's workspace from author files and the directory
// used to execute practical checks.
type Paths struct {
	TaskDir, Workspace, CheckDir, AnswerKey string
}

// Report keeps practical checks first, followed by questions in checks.yaml order.
type Report struct {
	Results        []Result
	PracticalCount int
	PassedCount    int
	FailedNames    []string
}

func (r Report) AllPassed() bool { return len(r.Results) > 0 && r.PassedCount == len(r.Results) }

// Evaluate grades every declared check without writing learner progress.
func Evaluate(ctx context.Context, ex *scenario.Exercise, paths Paths) (Report, error) {
	if err := ctx.Err(); err != nil {
		return Report{}, err
	}
	file, _, err := scenario.LoadChecksFileIfExists(paths.TaskDir)
	if err != nil {
		return Report{}, err
	}
	questions, _, err := RunMCQChecks(file, filepath.Join(paths.TaskDir, "lab.md"))
	if err != nil {
		return Report{}, err
	}
	answers, _ := RunAnswerChecks(ex, paths.Workspace, paths.AnswerKey)
	practical, _ := RunExerciseChecks(ctx, ex, paths.CheckDir)
	if err := ctx.Err(); err != nil {
		return Report{}, err
	}
	r := Report{Results: append(answers, practical...), PracticalCount: len(answers) + len(practical)}
	for _, q := range questions {
		r.Results = append(r.Results, Result{Name: q.ID, Passed: q.Passed, Message: q.Message})
	}
	if len(r.Results) == 0 {
		return Report{}, fmt.Errorf("exercise %s has no checks", ex.Metadata.Name)
	}
	for _, result := range r.Results {
		if result.Passed {
			r.PassedCount++
		} else {
			r.FailedNames = append(r.FailedNames, result.Name)
		}
	}
	return r, nil
}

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
	// PackDir is the root of the pack the task belongs to, for field grader
	// commands. Empty means three levels above TaskDir.
	PackDir string
}

// Report keeps practical checks first, followed by questions in checks.yaml order.
type Report struct {
	Results        []Result
	PracticalCount int
	PassedCount    int
	// FailedNames lists the checks the learner got wrong or left out.
	FailedNames []string
	// UngradedNames lists the answers whose grader could not run. They keep
	// the exercise from passing but are a harness problem, not a failure of
	// the learner's, so they are never in FailedNames.
	UngradedNames []string
}

// OnlyUngraded reports whether nothing failed except graders that could not
// run: the learner was not shown to be wrong about anything.
func (r Report) OnlyUngraded() bool {
	return len(r.UngradedNames) > 0 && len(r.FailedNames) == 0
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
	answers, _ := RunAnswerChecksIn(ctx, ex, paths)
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
	reported := map[string]string{}
	for i, result := range r.Results {
		switch {
		case result.Passed:
			r.PassedCount++
		case result.Ungraded:
			r.UngradedNames = append(r.UngradedNames, result.Name)
		default:
			r.FailedNames = append(r.FailedNames, result.Name)
			// One unmet precondition fails every check that needs it with the
			// same words. Questions are independent, and so are two answers
			// the learner typed: when a grader says the same thing about both,
			// each is wrong on its own.
			if i >= r.PracticalCount || result.Message == "" || result.SubmittedField != "" {
				continue
			}
			if first, seen := reported[result.Message]; seen {
				r.Results[i].BlockedBy = first
			} else {
				reported[result.Message] = result.Name
			}
		}
	}
	return r, nil
}

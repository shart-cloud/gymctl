package cli

import (
	"path/filepath"

	"gymctl/internal/learning"
	"gymctl/internal/progress"
	"gymctl/internal/scenario"
)

// prepareAdaptiveAttempt restores the authored exercise and decides how much
// help to offer once, before replacing the previous workspace.
func prepareAdaptiveAttempt(ex *scenario.Exercise, taskDir string, opts localWorkspaceOptions) (*int, error) {
	original, err := scenario.LoadExerciseFile(filepath.Join(taskDir, "task.yaml"))
	if err != nil {
		return nil, err
	}
	*ex = *original
	if opts.Exam {
		return nil, nil
	}
	entries := opts.Entries
	if len(entries) == 0 {
		entries = []scenario.CatalogEntry{{Exercise: ex, Dir: taskDir}}
	}
	path, err := resolveProgressFile()
	if err != nil {
		return nil, err
	}
	file, err := progress.Load(path)
	if err != nil {
		return nil, err
	}
	in := learning.Input{Entries: entries, Progress: file, Now: practiceNow()}
	return learning.TypedHintLimit(ex, learning.Evaluation{}.Mastery(in)), nil
}

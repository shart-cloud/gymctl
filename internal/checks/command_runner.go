package checks

import (
	"context"

	"gymctl/internal/runner"
	"gymctl/internal/scenario"
)

type checkCommandRunner interface {
	Run(ctx context.Context, name string, args ...string) (string, error)
	RunInDir(ctx context.Context, dir string, name string, args ...string) (string, error)
}

type defaultCheckCommandRunner struct{}

func (defaultCheckCommandRunner) Run(ctx context.Context, name string, args ...string) (string, error) {
	return runner.Run(ctx, name, args...)
}

// RunInDir runs a script check. The script comes from the pack, so it runs
// in its own process group: nothing it starts survives a timeout or the check.
func (defaultCheckCommandRunner) RunInDir(ctx context.Context, dir string, name string, args ...string) (string, error) {
	return runner.RunScriptInDir(ctx, dir, runner.GroupOptions{}, name, args...)
}

func newResult(check scenario.Check) Result {
	name := check.Name
	if name == "" {
		name = check.Type
	}
	return Result{Name: name}
}

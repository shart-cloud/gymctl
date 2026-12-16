package runner

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

func Run(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	output, err := cmd.CombinedOutput()
	trimmed := strings.TrimSpace(string(output))
	if err != nil {
		return trimmed, fmt.Errorf("%s %s failed: %w\n%s", name, strings.Join(args, " "), err, trimmed)
	}
	return trimmed, nil
}

func RunInDir(ctx context.Context, dir string, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	output, err := cmd.CombinedOutput()
	trimmed := strings.TrimSpace(string(output))
	if err != nil {
		return trimmed, fmt.Errorf("%s %s failed: %w\n%s", name, strings.Join(args, " "), err, trimmed)
	}
	return trimmed, nil
}

// RunInteractive runs a command with interactive input/output (for shells, etc.)
func RunInteractive(ctx context.Context, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func RunInteractiveInDir(ctx context.Context, dir string, name string, args ...string) error {
	return interactiveInDir(ctx, dir, nil, name, args...)
}

// PracticeShell keeps work in the given directory and avoids appending
// exercise commands to the learner's usual Bash history.
func PracticeShell(ctx context.Context, dir string) error {
	return interactiveInDir(ctx, dir, []string{"HISTFILE=/dev/null", "PROMPT_COMMAND=", "PS1=[learn] $ "}, "bash", "--noprofile", "--norc", "-i")
}

func interactiveInDir(ctx context.Context, dir string, env []string, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	if len(env) > 0 {
		cmd.Env = append(cmd.Environ(), env...)
	}
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// RunStreamingInDir runs a command, piping stdout/stderr directly to the terminal.
// Unlike RunInDir, output is not captured — use this for long-running commands
// (e.g. vagrant up) where the user needs real-time progress.
func RunStreamingInDir(ctx context.Context, dir string, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %s failed: %w", name, strings.Join(args, " "), err)
	}
	return nil
}

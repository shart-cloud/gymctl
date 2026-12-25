package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// groupWaitDelay is how long a finished or killed command may keep its
// output pipes open before they are closed under it. A child the command
// left behind can hold them for as long as it lives.
const groupWaitDelay = 2 * time.Second

// GroupOptions say how RunGroup treats what a command leaves behind.
type GroupOptions struct {
	// KeepChildren leaves processes the command started alive after it
	// exits normally, for a setup script that starts a service on purpose.
	// They are still killed when the command is cancelled or times out.
	KeepChildren bool
}

// RunGroup runs a command supplied by a pack (a grader, a generator, a check
// or setup script) so that nothing it starts can outlive it unnoticed.
//
// The command gets a process group of its own. When its context is cancelled
// or times out the whole group is killed, not just the command, and the same
// happens when gymctl itself is interrupted. Unless KeepChildren is set,
// whatever is left of the group is also killed once the command has exited.
// Output pipes still held by a stray child are closed after a short delay,
// so they cannot hang the wait.
//
// cmd must come from exec.CommandContext. Platforms without process groups
// kill the command alone.
func RunGroup(cmd *exec.Cmd, opts GroupOptions) error {
	isolateGroup(cmd)
	if cmd.WaitDelay == 0 && !opts.KeepChildren {
		cmd.WaitDelay = groupWaitDelay
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	stopRelay := relayInterrupt(cmd.Process.Pid)
	err := cmd.Wait()
	stopRelay()
	if !opts.KeepChildren {
		killGroup(cmd.Process.Pid)
	}
	if errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState != nil && cmd.ProcessState.Success() {
		// The command itself finished cleanly; only a child kept a pipe open.
		return nil
	}
	return err
}

// RunScriptInDir runs a pack-supplied command through RunGroup and returns
// its combined output, like RunInDir.
func RunScriptInDir(ctx context.Context, dir string, opts GroupOptions, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	err := RunGroup(cmd, opts)
	trimmed := strings.TrimSpace(output.String())
	if err != nil {
		return trimmed, fmt.Errorf("%s %s failed: %w\n%s", name, strings.Join(args, " "), err, trimmed)
	}
	return trimmed, nil
}

package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"syscall"

	"github.com/creack/pty"
)

// RunDemo runs a fixed demonstration command in its own terminal and returns
// the transcript. The child has no connection to the learner's shell.
func RunDemo(ctx context.Context, dir, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = []string{"LC_ALL=C", "TERM=dumb", "HOME=" + dir}
	terminal, err := pty.Start(cmd)
	if err != nil {
		return "", fmt.Errorf("start demo terminal: %w", err)
	}
	defer terminal.Close()
	data, readErr := io.ReadAll(terminal)
	if err := cmd.Wait(); err != nil {
		return "", fmt.Errorf("demo %s: %w", name, err)
	}
	// Linux reports EIO on the master when the last slave closes.
	if readErr != nil && !errors.Is(readErr, syscall.EIO) {
		return "", readErr
	}
	return strings.TrimSpace(strings.ReplaceAll(string(data), "\r\n", "\n")), nil
}

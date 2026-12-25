//go:build unix

package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// processGone reports whether pid has exited. A zombie nobody has reaped yet
// still answers signal 0, so it is told apart by its state where /proc exists.
func processGone(pid int) bool {
	if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
		return true
	}
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	_, rest, ok := strings.Cut(string(stat), ") ")
	return ok && strings.HasPrefix(rest, "Z")
}

func waitGone(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !processGone(pid) {
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("process %d is still running", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func childPID(t *testing.T, file string) int {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		data, err := os.ReadFile(file)
		if pid, convErr := strconv.Atoi(strings.TrimSpace(string(data))); err == nil && convErr == nil {
			return pid
		}
		if time.Now().After(deadline) {
			t.Fatalf("the script never recorded its child: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestRunScriptKillsBackgroundedChildren(t *testing.T) {
	for _, tc := range []struct {
		name string
		// script backgrounds a long sleep and records its pid in $1.
		script  string
		timeout time.Duration
		cancel  bool
		opts    GroupOptions
		wantErr bool
		// alive: the child is meant to survive.
		alive bool
	}{
		{name: "timeout while waiting on the child", script: `sleep 300 & echo $! > "$1"; wait`, timeout: 300 * time.Millisecond, wantErr: true},
		{name: "cancelled", script: `sleep 300 & echo $! > "$1"; wait`, cancel: true, wantErr: true},
		{name: "script exits and leaves a child holding its output", script: `sleep 300 & echo $! > "$1"; echo done`},
		{name: "script fails and leaves a child", script: `sleep 300 >/dev/null 2>&1 & echo $! > "$1"; exit 4`, wantErr: true},
		{name: "nested shells", script: `sh -c 'sh -c "sleep 300 & echo \$! > \"$1\"; wait"' nested "$1"`, timeout: 300 * time.Millisecond, wantErr: true},
		{name: "setup keeps its service", script: `sleep 300 >/dev/null 2>&1 & echo $! > "$1"`, opts: GroupOptions{KeepChildren: true}, alive: true},
		{name: "setup timeout ends its service", script: `sleep 300 >/dev/null 2>&1 & echo $! > "$1"; wait`, opts: GroupOptions{KeepChildren: true}, timeout: 300 * time.Millisecond, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pidFile := filepath.Join(t.TempDir(), "child.pid")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.timeout > 0 {
				ctx, cancel = context.WithTimeout(ctx, tc.timeout)
				defer cancel()
			}
			if tc.cancel {
				go func() {
					childPID(t, pidFile)
					cancel()
				}()
			}
			started := time.Now()
			out, err := RunScriptInDir(ctx, t.TempDir(), tc.opts, "sh", "-c", tc.script, "sh", pidFile)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, output %q", err, out)
			}
			if took := time.Since(started); took > 10*time.Second {
				t.Fatalf("the run took %s", took)
			}
			pid := childPID(t, pidFile)
			if tc.alive {
				if processGone(pid) {
					t.Fatal("a setup script's service was killed after a normal exit")
				}
				_ = syscall.Kill(pid, syscall.SIGKILL)
				return
			}
			waitGone(t, pid)
			if strings.Contains(tc.script, "echo done") && out != "done" {
				t.Fatalf("output = %q", out)
			}
		})
	}
}

func TestRunDemoTimeoutKillsItsChildren(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	ctx, cancel := context.WithTimeout(t.Context(), 400*time.Millisecond)
	defer cancel()
	// RunDemo gives the command an empty environment, as a demo step gets.
	path := "PATH=" + os.Getenv("PATH")
	if _, err := RunDemo(ctx, dir, "env", path, "sh", "-c", `sleep 300 & echo $! > "$1"; wait`, "sh", pidFile); err == nil {
		t.Fatal("a demo that never ends reported success")
	}
	waitGone(t, childPID(t, pidFile))

	out, err := RunDemo(t.Context(), dir, "env", path, "sh", "-c", "echo hello")
	if err != nil || out != "hello" {
		t.Fatalf("RunDemo = %q, %v", out, err)
	}
}

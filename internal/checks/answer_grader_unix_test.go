//go:build unix

package checks

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"gymctl/internal/scenario"
)

// leakyGrader backgrounds a long sleep, records its pid, and then either
// waits on it (so the grader times out) or exits with a verdict.
const leakyGrader = `#!/bin/sh
sleep 300 &
echo $! > "$GYM_WORKDIR/child.pid"
case "$GYM_ANSWER_VALUE" in
  hang) wait ;;
  right) echo "correct"; exit 0 ;;
esac
echo "wrong"
exit 1
`

func graderChildGone(t *testing.T, workspace string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(workspace, "child.pid"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return
		}
		// A zombie nobody reaped yet has exited all the same.
		if stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat"); err == nil {
			if _, rest, ok := strings.Cut(string(stat), ") "); ok && strings.HasPrefix(rest, "Z") {
				return
			}
		}
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("the grader's child %d is still running", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A grader's children end with it: on a timeout, and after a verdict too.
func TestFieldGraderLeavesNoChildren(t *testing.T) {
	f := newGraderFixture(t)
	if err := os.WriteFile(filepath.Join(f.paths.TaskDir, "grade.sh"), []byte(leakyGrader), 0o644); err != nil {
		t.Fatal(err)
	}
	field := f.field
	field.Grader = &scenario.AnswerGrader{Command: f.field.Grader.Command, Timeout: "300ms"}

	started := time.Now()
	res := GradeTypedAnswer(t.Context(), field, "hang", nil, f.paths)
	if res.Passed || !res.Ungraded || !strings.Contains(res.Message, "did not finish within 300ms") {
		t.Fatalf("hanging grader: %+v", res)
	}
	if took := time.Since(started); took > 5*time.Second {
		t.Fatalf("the timeout took %s", took)
	}
	graderChildGone(t, f.paths.Workspace)

	// The verdict of a grader that exits stands, whatever it left running.
	field.Grader = &scenario.AnswerGrader{Command: f.field.Grader.Command, Timeout: "20s"}
	res = GradeTypedAnswer(t.Context(), field, "right", nil, f.paths)
	if !res.Passed || res.Ungraded || res.Message != "correct" {
		t.Fatalf("grader that passed and left a child: %+v", res)
	}
	graderChildGone(t, f.paths.Workspace)

	res = GradeTypedAnswer(t.Context(), field, "nope", nil, f.paths)
	if res.Passed || res.Ungraded || res.Message != "wrong" {
		t.Fatalf("grader that failed and left a child: %+v", res)
	}
	graderChildGone(t, f.paths.Workspace)
}

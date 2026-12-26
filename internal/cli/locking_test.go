package cli

import (
	"os"
	"os/exec"
	"testing"
)

// The locking tests run gymctl's writers in separate OS processes, as
// they run for a learner: the CLI in a shell, the cockpit and the MCP server.
// The test binary re-executes itself as each of those processes.

const (
	lockHelperEnv      = "GYMCTL_CLI_LOCK_HELPER"
	lockHelperTasksEnv = "GYMCTL_CLI_LOCK_TASKS"
	lockHelperProgEnv  = "GYMCTL_CLI_LOCK_PROGRESS"
	lockHelperArgEnv   = "GYMCTL_CLI_LOCK_ARG"
)

// lockHelperModes are the roles the re-executed test binary can play. The
// argument comes from the parent test.
var lockHelperModes = map[string]func(arg string) error{}

func TestMain(m *testing.M) {
	mode := os.Getenv(lockHelperEnv)
	if mode == "" {
		os.Exit(m.Run())
	}
	tasksDir = os.Getenv(lockHelperTasksEnv)
	progressFile = os.Getenv(lockHelperProgEnv)
	run, ok := lockHelperModes[mode]
	if !ok {
		_, _ = os.Stderr.WriteString("unknown helper mode " + mode + "\n")
		os.Exit(2)
	}
	if err := run(os.Getenv(lockHelperArgEnv)); err != nil {
		_, _ = os.Stderr.WriteString(err.Error() + "\n")
		os.Exit(2)
	}
	os.Exit(0)
}

func lockHelper(mode, arg string) *exec.Cmd {
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), lockHelperEnv+"="+mode, lockHelperTasksEnv+"="+tasksDir, lockHelperProgEnv+"="+progressFile, lockHelperArgEnv+"="+arg)
	return cmd
}

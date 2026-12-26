package telemetry

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"testing"
)

// TestMain lets the test binary stand in for a second gymctl process.
func TestMain(m *testing.M) {
	if gymDir := os.Getenv("GYMCTL_TELEMETRY_RECORD"); gymDir != "" {
		writer := os.Getenv("GYMCTL_TELEMETRY_WRITER")
		rounds, _ := strconv.Atoi(os.Getenv("GYMCTL_TELEMETRY_ROUNDS"))
		for n := range rounds {
			if err := Record(gymDir, Event{Kind: EventCheckFail, Exercise: fmt.Sprintf("w%s-%d", writer, n)}); err != nil {
				_, _ = os.Stderr.WriteString(err.Error() + "\n")
				os.Exit(1)
			}
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// The CLI, the cockpit and the MCP server record events from separate
// processes, and each rewrites the whole file. Every event must survive.
func TestConcurrentProcessesLoseNoEvent(t *testing.T) {
	const processes, rounds = 4, 25
	gymDir := t.TempDir()
	var wg sync.WaitGroup
	failures := make(chan string, processes)
	for writer := range processes {
		wg.Go(func() {
			cmd := exec.Command(os.Args[0])
			cmd.Env = append(os.Environ(), "GYMCTL_TELEMETRY_RECORD="+gymDir,
				"GYMCTL_TELEMETRY_WRITER="+strconv.Itoa(writer), "GYMCTL_TELEMETRY_ROUNDS="+strconv.Itoa(rounds))
			if out, err := cmd.CombinedOutput(); err != nil {
				failures <- err.Error() + ": " + string(out)
			}
		})
	}
	wg.Wait()
	close(failures)
	for failure := range failures {
		t.Fatal(failure)
	}
	f, err := Load(gymDir)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, ev := range f.Events {
		seen[ev.Exercise] = true
	}
	if len(f.Events) != processes*rounds || len(seen) != processes*rounds {
		t.Fatalf("%d events (%d distinct) survived, want %d", len(f.Events), len(seen), processes*rounds)
	}
}

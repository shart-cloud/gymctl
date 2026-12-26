package statefile

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// bump is one load-modify-save cycle on a counter file.
func bump(path string) error {
	unlock, err := Lock(path)
	if err != nil {
		return err
	}
	defer unlock()
	n := 0
	if data, err := os.ReadFile(path); err == nil {
		if n, err = strconv.Atoi(strings.TrimSpace(string(data))); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	return WriteAtomic(path, []byte(strconv.Itoa(n+1)+"\n"), 0o644)
}

func readCounter(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatalf("state file is torn: %q", data)
	}
	return n
}

// TestMain lets the test binary stand in for a second gymctl process.
func TestMain(m *testing.M) {
	if path := os.Getenv("GYMCTL_STATEFILE_BUMP"); path != "" {
		rounds, _ := strconv.Atoi(os.Getenv("GYMCTL_STATEFILE_ROUNDS"))
		for range rounds {
			if err := bump(path); err != nil {
				_, _ = os.Stderr.WriteString(err.Error() + "\n")
				os.Exit(1)
			}
		}
		os.Exit(0)
	}
	if path := os.Getenv("GYMCTL_STATEFILE_HOLD"); path != "" {
		// Take the lock, say so, and never release it: the parent kills us.
		if _, err := Lock(path); err != nil {
			_, _ = os.Stderr.WriteString(err.Error() + "\n")
			os.Exit(1)
		}
		if err := os.WriteFile(path+".held", nil, 0o644); err != nil {
			os.Exit(1)
		}
		time.Sleep(time.Hour)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// A process that is killed while it holds a lock leaves the lock file
// behind. The lock itself dies with the process, so the next run is not
// blocked and nobody has to delete anything.
func TestLockOfKilledProcessDoesNotBlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "progress.yaml")
	holder := exec.Command(os.Args[0])
	holder.Env = append(os.Environ(), "GYMCTL_STATEFILE_HOLD="+path)
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	killed := false
	defer func() {
		if !killed {
			_ = holder.Process.Kill()
			_ = holder.Wait()
		}
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(path + ".held"); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the holder never took the lock")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, ok, err := TryLock(path); err != nil || ok {
		t.Fatalf("lock of a live holder was taken: ok=%v err=%v", ok, err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	_, err := LockContext(ctx, path)
	cancel()
	var held *HeldError
	if !errors.As(err, &held) || held.LockPath != path+".lock" {
		t.Fatalf("waiting on a live holder: %v", err)
	}

	if err := holder.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = holder.Wait()
	killed = true
	if _, err := os.Stat(path + ".lock"); err != nil {
		t.Fatalf("the killed holder should leave its lock file behind: %v", err)
	}
	started := time.Now()
	unlock, err := Lock(path)
	if err != nil {
		t.Fatalf("lock after the holder was killed: %v", err)
	}
	unlock()
	if took := time.Since(started); took > time.Second {
		t.Fatalf("waited %s for a dead process's lock", took)
	}
}

func TestTryLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "session.yaml")
	unlock, ok, err := TryLock(path)
	if err != nil || !ok {
		t.Fatalf("free lock: ok=%v err=%v", ok, err)
	}
	if _, ok, err := TryLock(path); err != nil || ok {
		t.Fatalf("held lock taken twice: ok=%v err=%v", ok, err)
	}
	unlock()
	again, ok, err := TryLock(path)
	if err != nil || !ok {
		t.Fatalf("released lock: ok=%v err=%v", ok, err)
	}
	again()
}

func TestConcurrentProcessesLoseNoUpdate(t *testing.T) {
	const processes, rounds = 4, 25
	path := filepath.Join(t.TempDir(), "state", "counter.yaml")
	var wg sync.WaitGroup
	failures := make(chan string, processes)
	for range processes {
		wg.Go(func() {
			cmd := exec.Command(os.Args[0])
			cmd.Env = append(os.Environ(), "GYMCTL_STATEFILE_BUMP="+path, "GYMCTL_STATEFILE_ROUNDS="+strconv.Itoa(rounds))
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
	if got := readCounter(t, path); got != processes*rounds {
		t.Fatalf("%d updates survived, want %d", got, processes*rounds)
	}
}

func TestConcurrentGoroutinesLoseNoUpdate(t *testing.T) {
	const workers, rounds = 8, 20
	path := filepath.Join(t.TempDir(), "counter.yaml")
	var wg sync.WaitGroup
	errs := make(chan error, workers*rounds)
	for range workers {
		wg.Go(func() {
			for range rounds {
				if err := bump(path); err != nil {
					errs <- err
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if got := readCounter(t, path); got != workers*rounds {
		t.Fatalf("%d updates survived, want %d", got, workers*rounds)
	}
}

func TestLockTimesOutWithActionableError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "progress.yaml")
	unlock, err := Lock(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, err = LockContext(ctx, path)
	if err == nil {
		t.Fatal("a held lock was taken a second time")
	}
	for _, want := range []string{"progress.yaml", "another gymctl process", "progress.yaml.lock", "run the command again"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not mention %q", err, want)
		}
	}
	if took := time.Since(started); took > 2*time.Second {
		t.Fatalf("waited %s for a lock that was bounded to 100ms", took)
	}
	unlock()
	again, err := LockContext(t.Context(), path)
	if err != nil {
		t.Fatalf("lock after release: %v", err)
	}
	again()
}

func TestWriteAtomic(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "state.yaml")
	for _, content := range []string{"one", "two"} {
		if err := WriteAtomic(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != content {
			t.Fatalf("content = %q, %v", data, err)
		}
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Fatalf("temporary files left behind: %v %v", entries, err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("mode: %v %v", info, err)
	}
}

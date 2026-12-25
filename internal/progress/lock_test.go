package progress

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// The CLI and the MCP server update one progress file from separate
// processes. Every locked cycle must find the previous one's result.
func TestConcurrentUpdatesLoseNothing(t *testing.T) {
	const workers, rounds = 6, 15
	path := filepath.Join(t.TempDir(), "progress.yaml")
	var wg sync.WaitGroup
	errs := make(chan error, workers*rounds)
	for w := range workers {
		wg.Go(func() {
			own := fmt.Sprintf("drill-%d", w)
			for range rounds {
				err := Update(path, func(file *File) error {
					for _, name := range []string{"shared", own} {
						entry := file.Exercises[name]
						entry.HintsUsed++
						entry.Status = "in_progress"
						file.Exercises[name] = entry
					}
					return nil
				})
				if err != nil {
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
	file, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := file.Exercises["shared"].HintsUsed; got != workers*rounds {
		t.Fatalf("shared exercise: %d updates survived, want %d", got, workers*rounds)
	}
	for w := range workers {
		if got := file.Exercises[fmt.Sprintf("drill-%d", w)].HintsUsed; got != rounds {
			t.Fatalf("worker %d: %d updates survived, want %d", w, got, rounds)
		}
	}
	if _, err := os.Stat(path + ".lock"); err != nil {
		t.Fatalf("no lock file beside the progress file: %v", err)
	}
	if leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".*.tmp")); len(leftovers) != 0 {
		t.Fatalf("temporary files left behind: %v", leftovers)
	}
}

func TestUpdateSavesNothingOnError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "progress.yaml")
	failed := errors.New("stop")
	err := Update(path, func(file *File) error {
		file.Exercises["drill"] = ExerciseStatus{Status: "completed"}
		return failed
	})
	if !errors.Is(err, failed) {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("a failed update wrote the progress file: %v", err)
	}
}

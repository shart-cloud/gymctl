package questions

import (
	"fmt"
	"path/filepath"
	"sync"
	"testing"
)

// Quiz results and coach tiers are recorded by the CLI and the MCP server
// against one tutor state file. No record may be dropped.
func TestConcurrentTutorStateUpdatesLoseNothing(t *testing.T) {
	const workers, rounds = 8, 15
	gymDir := filepath.Join(t.TempDir(), ".gym")
	var wg sync.WaitGroup
	errs := make(chan error, workers*rounds)
	for w := range workers {
		wg.Go(func() {
			for r := range rounds {
				err := UpdateTutorState(gymDir, func(st *TutorStateFile) error {
					st.History = append(st.History, QuizAttemptRecord{QuestionID: fmt.Sprintf("q-%d-%d", w, r)})
					st.CoachTiers["shared"]++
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
	st, err := LoadTutorState(gymDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.History) != workers*rounds || st.CoachTiers["shared"] != workers*rounds {
		t.Fatalf("%d quiz records and %d tier updates survived, want %d of each", len(st.History), st.CoachTiers["shared"], workers*rounds)
	}
	seen := map[string]bool{}
	for _, rec := range st.History {
		seen[rec.QuestionID] = true
	}
	if len(seen) != workers*rounds {
		t.Fatalf("%d distinct quiz records, want %d", len(seen), workers*rounds)
	}
}

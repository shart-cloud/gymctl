package cli

import (
	"time"

	"gymctl/internal/agent"
	"gymctl/internal/progress"
)

// coachEvidenceWindow is how many recent attempts feed opt-in coach evidence.
const coachEvidenceWindow = 5

// summarizeAttempts derives coach evidence from the attempt log for one
// exercise. Other exercises' attempts are ignored.
func summarizeAttempts(exercise string, log []progress.AttemptRecord, window int) *agent.AttemptEvidence {
	ev := &agent.AttemptEvidence{Exercise: exercise, Window: window}
	var mine []progress.AttemptRecord
	for _, a := range log {
		if a.Exercise == exercise {
			mine = append(mine, a)
		}
	}
	if len(mine) > window {
		mine = mine[len(mine)-window:]
	}
	for _, a := range mine {
		ev.Attempts++
		if a.Passed {
			ev.Passes++
			if a.DurationSeconds > 0 && (ev.FastestPassSeconds == 0 || a.DurationSeconds < ev.FastestPassSeconds) {
				ev.FastestPassSeconds = a.DurationSeconds
			}
		}
		if a.ColdSolve {
			ev.ColdSolves++
		}
		ev.HintsUsed += a.HintsUsed
		ev.MaxCoachTier = max(ev.MaxCoachTier, a.CoachTierUsed)
	}
	if n := len(mine); n > 0 {
		last := mine[n-1]
		ev.LastPassed = last.Passed
		ev.LastDurationSeconds = last.DurationSeconds
		ev.LastChecksPassed = last.ChecksPassed
		ev.LastChecksTotal = last.ChecksTotal
		if t, err := time.Parse(time.RFC3339Nano, last.CompletedAt); err == nil {
			ev.LastAttemptAt = t
		}
	}
	return ev
}

// loadCoachEvidence reads the learner file without creating or migrating it
// and summarizes one exercise.
func loadCoachEvidence(exercise string) (*agent.AttemptEvidence, error) {
	path, err := resolveProgressFile()
	if err != nil {
		return nil, err
	}
	pf, err := progress.Preview(path)
	if err != nil {
		return nil, err
	}
	return summarizeAttempts(exercise, pf.AttemptLog, coachEvidenceWindow), nil
}

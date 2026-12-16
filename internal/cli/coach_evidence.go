package cli

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"gymctl/internal/agent"
	"gymctl/internal/focus"
	"gymctl/internal/learner"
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
func loadCoachEvidence(ctx context.Context, exercise string) (*agent.AttemptEvidence, error) {
	path, err := resolveProgressFile()
	if err != nil {
		return nil, err
	}
	pf, err := progress.Preview(path)
	if err != nil {
		return nil, err
	}
	ev := summarizeAttempts(exercise, pf.AttemptLog, coachEvidenceWindow)
	if sessions, err := learner.History(ctx, path, exercise); err == nil {
		ev.Reflection = learner.Reflection(sessions)
		var lines []string
		for _, pattern := range learner.SummarizeTeaching(sessions) {
			lines = append(lines, pattern.String())
		}
		ev.Teaching = strings.Join(lines, "\n")
	}
	if b, err := focus.Load(path); err == nil {
		h := b.For(exercise)
		now := practiceNow()
		key := h.Next(slices.Sorted(maps.Keys(h.Fields)), now)
		if h.Active != nil {
			key = h.Active.Field
		} else if key == "" && len(h.Timeline) > 0 {
			key = h.Timeline[len(h.Timeline)-1].Field
		}
		if e := h.Fields[key]; e != nil {
			ev.FocusField = key
			ev.FocusStage = e.Stage
			ev.FocusMisses = e.Misses
			ev.FocusCorrections = e.Corrections
			ev.FocusFirstTry = e.FirstTry
			ev.FocusDue = e.Ready(now)
		}
	}
	return ev, nil
}

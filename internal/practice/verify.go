package practice

import (
	"fmt"
	"time"

	"gymctl/internal/progress"
)

// Result is the outcome of one item, derived from learner state.
type Result struct {
	Exercise         string `json:"exercise"`
	Domain           string `json:"domain,omitempty"`
	EstimatedMinutes int    `json:"estimatedMinutes"`
	State            string `json:"state"` // passed | open | pending | skipped (session ended first)
	ColdSolve        bool   `json:"coldSolve,omitempty"`
	DurationSeconds  int64  `json:"durationSeconds,omitempty"`
	HintsUsed        int    `json:"hintsUsed,omitempty"`
	CompletedAt      string `json:"completedAt,omitempty"`
}

const (
	ResultPassed  = "passed"
	ResultOpen    = "open"
	ResultSkipped = "skipped"
	ResultPending = "pending"
)

// Verify finds the first passing, non-exam attempt for item recorded at or
// after the item was launched (and before it was advanced, when it was).
func Verify(item Item, file *progress.File) (progress.AttemptRecord, bool) {
	if file == nil || item.LaunchedAt == "" {
		return progress.AttemptRecord{}, false
	}
	from, err := time.Parse(time.RFC3339, item.LaunchedAt)
	if err != nil {
		return progress.AttemptRecord{}, false
	}
	var until time.Time
	if item.AdvancedAt != "" {
		if t, err := time.Parse(time.RFC3339, item.AdvancedAt); err == nil {
			until = t
		}
	}
	for _, rec := range file.AttemptLog {
		if rec.Exercise != item.Exercise || !rec.Passed || rec.ExamSessionID != "" {
			continue
		}
		at, err := time.Parse(time.RFC3339, rec.CompletedAt)
		if err != nil || at.Before(from) || (!until.IsZero() && at.After(until)) {
			continue
		}
		return rec, true
	}
	// Older learner state may lack an attempt log; fall back to the status.
	if len(file.AttemptLog) != 0 {
		return progress.AttemptRecord{}, false
	}
	st, ok := file.Exercises[item.Exercise]
	if ok && st.Status == "completed" && st.CompletedAt != "" {
		at, err := time.Parse(time.RFC3339, st.CompletedAt)
		if err == nil && !at.Before(from) && (until.IsZero() || !at.After(until)) {
			return progress.AttemptRecord{
				Exercise:    item.Exercise,
				CompletedAt: st.CompletedAt,
				HintsUsed:   st.HintsUsed,
				Passed:      true,
			}, true
		}
	}
	return progress.AttemptRecord{}, false
}

// Advance moves past the current item once its completion is verified. It
// reports whether the session finished as a result.
func Advance(s *Session, file *progress.File, now time.Time) (bool, error) {
	if !s.Active() {
		return false, ErrNoSession
	}
	item, err := s.Current()
	if err != nil {
		return false, err
	}
	if item.LaunchedAt == "" {
		return false, fmt.Errorf("%s has not been started in this session; run `gymctl resume`", item.Exercise)
	}
	if _, ok := Verify(*item, file); !ok {
		return false, fmt.Errorf("%s is not verified yet; pass `gymctl check` before advancing", item.Exercise)
	}
	stamp := now.UTC().Format(time.RFC3339Nano)
	item.AdvancedAt = stamp
	if s.Cursor+1 >= len(s.Items) {
		s.Status = StatusCompleted
		s.EndedAt = stamp
		return true, nil
	}
	s.Cursor++
	return false, nil
}

// Summary describes a session for display.
type Summary struct {
	ID               string   `json:"id"`
	Target           string   `json:"target"`
	TargetName       string   `json:"targetName,omitempty"`
	Status           string   `json:"status"`
	Profile          string   `json:"profile,omitempty"`
	ProgressFile     string   `json:"progressFile"`
	StartedAt        string   `json:"startedAt"`
	EndedAt          string   `json:"endedAt,omitempty"`
	PlannedMinutes   int      `json:"plannedMinutes"`
	Cursor           int      `json:"cursor"`
	Passed           int      `json:"passed"`
	ColdSolves       int      `json:"coldSolves"`
	Total            int      `json:"total"`
	ActiveSeconds    int64    `json:"activeSeconds"`
	Items            []Result `json:"items"`
	NextExercise     string   `json:"nextExercise,omitempty"`
	CurrentVerified  bool     `json:"currentVerified"`
	RemainingMinutes int      `json:"remainingMinutes"`
}

// Summarize derives per-item results from learner state.
func Summarize(s *Session, file *progress.File) Summary {
	sum := Summary{
		ID:             s.ID,
		Target:         s.Target,
		TargetName:     s.TargetName,
		Status:         s.Status,
		Profile:        s.Profile,
		ProgressFile:   s.ProgressFile,
		StartedAt:      s.StartedAt,
		EndedAt:        s.EndedAt,
		PlannedMinutes: s.Minutes,
		Cursor:         s.Cursor,
		Total:          len(s.Items),
	}
	for i, item := range s.Items {
		if item.AdvancedAt == "" && s.EndedAt != "" {
			item.AdvancedAt = s.EndedAt
		}
		res := Result{Exercise: item.Exercise, Domain: item.Domain, EstimatedMinutes: item.EstimatedMinutes}
		rec, ok := Verify(item, file)
		switch {
		case ok:
			res.State = ResultPassed
			res.ColdSolve = rec.ColdSolve
			res.DurationSeconds = rec.DurationSeconds
			res.HintsUsed = rec.HintsUsed
			res.CompletedAt = rec.CompletedAt
			sum.Passed++
			sum.ActiveSeconds += rec.DurationSeconds
			if rec.ColdSolve {
				sum.ColdSolves++
			}
		case !s.Active():
			res.State = ResultSkipped
		case item.LaunchedAt != "":
			res.State = ResultOpen
		default:
			res.State = ResultPending
		}
		if s.Active() && i == s.Cursor {
			sum.NextExercise = item.Exercise
			sum.CurrentVerified = ok
		}
		if s.Active() && i >= s.Cursor && !ok {
			sum.RemainingMinutes += item.EstimatedMinutes
		}
		sum.Items = append(sum.Items, res)
	}
	return sum
}

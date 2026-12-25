package progress

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

const (
	ReadinessUnseen    = "unseen"
	ReadinessLearning  = "learning"
	ReadinessRusty     = "rusty"
	ReadinessExamReady = "exam-ready"
)

// ExamReadyColdPasses is how many unassisted first-try passes (no hints, no
// coaching, no failed check before the pass), each from its own fresh
// attempt, an exercise needs before it can be exam-ready. A single solve, however quick, leaves it at "learning": the
// repeat is what shows the result was not luck or a remembered answer. The
// first cold pass schedules that repeat through NextReviewAt.
const ExamReadyColdPasses = 2

// RecordAttempt appends an attempt to AttemptLog and updates the exercise's
// FSRS-style retention stability, median cold solve time, and readiness state.
func RecordAttempt(file *File, rec AttemptRecord, targetSeconds int64) {
	if file == nil || strings.TrimSpace(rec.Exercise) == "" {
		return
	}
	if file.Exercises == nil {
		file.Exercises = map[string]ExerciseStatus{}
	}
	if targetSeconds <= 0 {
		targetSeconds = 15 * 60
	}

	now := time.Now().UTC()
	if rec.CompletedAt != "" {
		if parsed, err := time.Parse(time.RFC3339, rec.CompletedAt); err == nil {
			now = parsed
		}
	} else {
		rec.CompletedAt = now.Format(time.RFC3339)
	}
	if rec.ID == "" {
		rec.ID = fmt.Sprintf("att-%d-%d", now.Unix(), len(file.AttemptLog)+1)
	}
	rec.ColdSolve = rec.Passed && rec.HintsUsed == 0 && rec.CoachTierUsed == 0 && rec.FailedChecks == 0

	file.AttemptLog = append(file.AttemptLog, rec)

	st := file.Exercises[rec.Exercise]
	updateMemory(&st, rec, now, targetSeconds)

	// Recompute median cold solve duration from AttemptLog for this exercise.
	var coldDurations []int64
	for _, a := range file.AttemptLog {
		if a.Exercise == rec.Exercise && a.ColdSolve && a.DurationSeconds > 0 {
			coldDurations = append(coldDurations, a.DurationSeconds)
		}
	}
	if len(coldDurations) > 0 {
		sort.Slice(coldDurations, func(i, j int) bool { return coldDurations[i] < coldDurations[j] })
		st.MedianColdSeconds = coldDurations[len(coldDurations)/2]
	}

	st.Readiness = ReadinessAt(st, now, targetSeconds)
	file.Exercises[rec.Exercise] = st
}

func updateMemory(st *ExerciseStatus, rec AttemptRecord, now time.Time, targetSeconds int64) {
	st.Attempts++
	st.LastAttemptAt = rec.CompletedAt

	if rec.ColdSolve {
		st.ColdPasses++
	}

	// Update FSRS-inspired memory stability (in days).
	prev := st.StabilityDays
	switch {
	case rec.ColdSolve && (rec.DurationSeconds <= 0 || rec.DurationSeconds <= targetSeconds):
		if prev < 2 {
			st.StabilityDays = 5.0
		} else {
			st.StabilityDays = math.Min(120.0, math.Round(prev*2.3*10)/10)
		}
	case rec.ColdSolve:
		if prev < 1.5 {
			st.StabilityDays = 3.0
		} else {
			st.StabilityDays = math.Min(60.0, math.Round(prev*1.6*10)/10)
		}
	case rec.Passed:
		if prev < 1 {
			st.StabilityDays = 1.5
		} else {
			st.StabilityDays = math.Min(14.0, math.Round(prev*1.15*10)/10)
		}
	default:
		if prev <= 0 {
			st.StabilityDays = 0.5
		} else {
			st.StabilityDays = math.Max(0.5, math.Round(prev*0.4*10)/10)
		}
	}

	reviewDelay := time.Duration(st.StabilityDays * float64(24*time.Hour))
	st.NextReviewAt = now.Add(reviewDelay).Format(time.RFC3339)
}

// SkillHistoryAt estimates the skill state at a past instant using the current
// catalog's pace targets. Replay only recorded attempts, sorting each exercise's
// independent times once rather than scanning the entire log after every solve.
func SkillHistoryAt(log []AttemptRecord, targets map[string]int64, cutoff time.Time) *File {
	file := &File{Exercises: make(map[string]ExerciseStatus)}
	times := make(map[string][]int64)
	for _, rec := range log {
		target, ok := targets[rec.Exercise]
		if !ok {
			continue
		}
		at, err := time.Parse(time.RFC3339, rec.CompletedAt)
		if err != nil || at.After(cutoff) {
			continue
		}
		st := file.Exercises[rec.Exercise]
		updateMemory(&st, rec, at, target)
		if rec.ColdSolve && rec.DurationSeconds > 0 {
			times[rec.Exercise] = append(times[rec.Exercise], rec.DurationSeconds)
		}
		if rec.Passed && rec.ExamSessionID == "" {
			st.Status = "completed"
			st.CompletedAt = rec.CompletedAt
		}
		file.Exercises[rec.Exercise] = st
	}
	for name, durations := range times {
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		st := file.Exercises[name]
		st.MedianColdSeconds = durations[len(durations)/2]
		file.Exercises[name] = st
	}
	return file
}

// Retrievability returns an exponential retention estimate in [0, 1] at `now`.
// Unseen exercises return 0; freshly reviewed ones approach 1.0; at StabilityDays
// elapsed, retrievability equals 0.5 (half-life).
func Retrievability(st ExerciseStatus, now time.Time) float64 {
	if st.Attempts == 0 && !strings.EqualFold(st.Status, "completed") {
		return 0
	}
	lastRaw := st.LastAttemptAt
	if lastRaw == "" {
		lastRaw = st.CompletedAt
	}
	if lastRaw == "" {
		return 0.5
	}
	last, err := time.Parse(time.RFC3339, lastRaw)
	if err != nil {
		return 0.5
	}
	stability := st.StabilityDays
	if stability <= 0 {
		// Legacy v1 completed exercise without explicit stability: assume 7-day baseline.
		stability = 7.0
	}
	elapsedDays := now.Sub(last).Hours() / 24.0
	if elapsedDays <= 0 {
		return 1.0
	}
	return math.Exp(-math.Ln2 * elapsedDays / stability)
}

// ReadinessAt classifies an exercise's live readiness at `now`, accounting for
// memory decay, cold-solve history, and exam pace vs targetSeconds.
//
// exam-ready needs all of: at least ExamReadyColdPasses cold passes, a median
// cold solve time within 115% of the pace target, and a review that is not
// overdue. An overdue exercise with any cold pass is rusty; everything else
// with history is learning.
func ReadinessAt(st ExerciseStatus, now time.Time, targetSeconds int64) string {
	hasHistory := st.Attempts > 0 || strings.EqualFold(st.Status, "completed") || st.Status == "in_progress" || st.Status == "started"
	if !hasHistory {
		return ReadinessUnseen
	}
	if targetSeconds <= 0 {
		targetSeconds = 15 * 60
	}

	// Legacy v1 entries (completed without v2 AttemptLog): treat as cold-passed if 0 hints.
	coldPasses := st.ColdPasses
	if coldPasses == 0 && st.Attempts == 0 && strings.EqualFold(st.Status, "completed") && st.HintsUsed == 0 {
		coldPasses = 1
	}

	ret := Retrievability(st, now)
	overdue := false
	if st.NextReviewAt != "" {
		if due, err := time.Parse(time.RFC3339, st.NextReviewAt); err == nil && now.After(due) {
			overdue = true
		}
	} else if ret > 0 && ret < 0.5 {
		overdue = true
	}

	if coldPasses > 0 {
		if overdue {
			return ReadinessRusty
		}
		if coldPasses < ExamReadyColdPasses {
			// One unassisted solve shows the exercise can be done once, not
			// that it will be done again under exam conditions.
			return ReadinessLearning
		}
		paceBudget := int64(float64(targetSeconds) * 1.15)
		if st.MedianColdSeconds == 0 || st.MedianColdSeconds <= paceBudget {
			return ReadinessExamReady
		}
		return ReadinessLearning
	}

	if strings.EqualFold(st.Status, "completed") && overdue {
		return ReadinessRusty
	}
	return ReadinessLearning
}

// AwaitingRepeat reports whether an exercise has an on-pace cold pass that is
// still short of ExamReadyColdPasses and whose repeat is not yet due. It is
// "learning", but there is nothing to do until NextReviewAt: repeating a solve
// minutes later mostly tests short-term memory. Once the review is due the
// exercise turns rusty and is recommended again; a cold pass then (or on any
// earlier fresh attempt the learner chooses to make) completes the evidence.
func AwaitingRepeat(st ExerciseStatus, now time.Time, targetSeconds int64) bool {
	if targetSeconds <= 0 {
		targetSeconds = 15 * 60
	}
	coldPasses := st.ColdPasses
	if coldPasses == 0 && st.Attempts == 0 && strings.EqualFold(st.Status, "completed") && st.HintsUsed == 0 {
		coldPasses = 1 // legacy v1 completion without an attempt log
	}
	if coldPasses == 0 || coldPasses >= ExamReadyColdPasses {
		return false
	}
	if st.MedianColdSeconds > targetSeconds {
		return false
	}
	return ReadinessAt(st, now, targetSeconds) == ReadinessLearning
}

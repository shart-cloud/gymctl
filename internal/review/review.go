// Package review builds read-only, evidence-based debriefs for practice sessions.
//
// All outcomes are derived strictly from a session's pinned learner state
// within each exercise's session window. Exam attempts, stale attempts before
// launch, and unrelated future attempts after advancing or ending a session are
// excluded. Missing duration or failure records are never fabricated.
package review

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"gymctl/internal/exam"
	"gymctl/internal/learning"
	"gymctl/internal/practice"
	"gymctl/internal/progress"
	"gymctl/internal/scenario"
)

const (
	// SolveModeIndependent marks a passing solve completed without hints or coach assistance.
	SolveModeIndependent = "independent"
	// SolveModeAssisted marks a passing solve completed with hints and/or coach assistance.
	SolveModeAssisted = "assisted"
	// SolveModeCorrected marks a passing solve without hints or coaching that
	// came after one or more failed checks. Like a corrected focused
	// repetition it is not an independent (first-try) solve.
	SolveModeCorrected = "corrected"

	NextKindAdvance           = "advance"
	NextKindResume            = "resume"
	NextKindRevisitUnfinished = "revisit_unfinished"
	NextKindRedoCold          = "redo_cold"
	NextKindPracticePace      = "practice_pace"
	NextKindRecommendedDrill  = "recommended_drill"
	NextKindCheckReadiness    = "check_readiness"
	NextKindStartPractice     = "start_practice"
)

const maxNextSteps = 4

// Input supplies pure, read-only inputs for building a session debrief.
type Input struct {
	Session           *practice.Session
	Progress          *progress.File
	LearnerStateFound bool
	Entries           []scenario.CatalogEntry
	ExamDef           *exam.Definition
	Now               time.Time
}

// ItemDebrief describes the verified evidence for one planned exercise in a session.
type ItemDebrief struct {
	Exercise         string `json:"exercise"`
	Domain           string `json:"domain,omitempty"`
	EstimatedMinutes int    `json:"estimatedMinutes"`
	State            string `json:"state"`               // passed | open | pending | skipped
	SolveMode        string `json:"solveMode,omitempty"` // independent | corrected | assisted
	ColdSolve        bool   `json:"coldSolve,omitempty"`
	DurationSeconds  int64  `json:"durationSeconds,omitempty"`
	DurationRecorded bool   `json:"durationRecorded,omitempty"`
	OverPace         bool   `json:"overPace,omitempty"`
	HintsUsed        int    `json:"hintsUsed,omitempty"`
	CoachTierUsed    int    `json:"coachTierUsed,omitempty"`
	CompletedAt      string `json:"completedAt,omitempty"`
	LaunchedAt       string `json:"launchedAt,omitempty"`
	AdvancedAt       string `json:"advancedAt,omitempty"`
	RecordedAttempts int    `json:"recordedAttempts,omitempty"`
	FailedAttempts   int    `json:"failedAttempts,omitempty"`
	ChecksPassed     int    `json:"checksPassed,omitempty"`
	ChecksTotal      int    `json:"checksTotal,omitempty"`
	LegacyFallback   bool   `json:"legacyFallback,omitempty"`
	Readiness        string `json:"readiness,omitempty"`
	NextReviewAt     string `json:"nextReviewAt,omitempty"`
}

// NextStep is a concrete, evidence-backed follow-up action.
type NextStep struct {
	Kind     string `json:"kind"`
	Exercise string `json:"exercise,omitempty"`
	Command  string `json:"command"`
	Reason   string `json:"reason"`
}

// Debrief is the full read-only review of one practice session.
type Debrief struct {
	Found                  bool          `json:"found"`
	SessionID              string        `json:"sessionId"`
	Target                 string        `json:"target"`
	TargetName             string        `json:"targetName,omitempty"`
	Status                 string        `json:"status"`
	Profile                string        `json:"profile,omitempty"`
	ProgressFile           string        `json:"progressFile"`
	LearnerStateFound      bool          `json:"learnerStateFound"`
	CatalogAvailable       bool          `json:"catalogAvailable"`
	StartedAt              string        `json:"startedAt"`
	EndedAt                string        `json:"endedAt,omitempty"`
	PlannedMinutes         int           `json:"plannedMinutes"`
	Cursor                 int           `json:"cursor"`
	Total                  int           `json:"total"`
	Passed                 int           `json:"passed"`
	IndependentSolves      int           `json:"independentSolves"`
	AssistedSolves         int           `json:"assistedSolves"`
	CorrectedSolves        int           `json:"correctedSolves"`
	Unfinished             int           `json:"unfinished"`
	RecordedSolveSeconds   int64         `json:"recordedSolveSeconds"`
	TimedSolves            int           `json:"timedSolves"`
	SessionElapsedSeconds  int64         `json:"sessionElapsedSeconds,omitempty"`
	RecordedFailedAttempts int           `json:"recordedFailedAttempts,omitempty"`
	TotalHintsUsed         int           `json:"totalHintsUsed,omitempty"`
	CoachAssistedSolves    int           `json:"coachAssistedSolves,omitempty"`
	OverPaceSolves         int           `json:"overPaceSolves,omitempty"`
	CurrentExercise        string        `json:"currentExercise,omitempty"`
	CurrentVerified        bool          `json:"currentVerified,omitempty"`
	RemainingMinutes       int           `json:"remainingMinutes,omitempty"`
	Items                  []ItemDebrief `json:"items"`
	Observations           []string      `json:"observations,omitempty"`
	NextSteps              []NextStep    `json:"nextSteps"`
}

// EmptyDebrief is the structured response returned when no practice session exists yet.
type EmptyDebrief struct {
	Found     bool       `json:"found"`
	Message   string     `json:"message"`
	NextSteps []NextStep `json:"nextSteps"`
}

// NoSessionResponse builds the empty-state response when no active or archived session exists.
func NoSessionResponse() EmptyDebrief {
	return EmptyDebrief{
		Found:   false,
		Message: "no practice session found",
		NextSteps: []NextStep{
			{
				Kind:    NextKindStartPractice,
				Command: "gymctl practice",
				Reason:  "No active or archived practice sessions found yet.",
			},
		},
	}
}

// HistoryEntry is one concise row in `gymctl review --history`.
type HistoryEntry struct {
	SessionID              string `json:"sessionId"`
	Target                 string `json:"target"`
	TargetName             string `json:"targetName,omitempty"`
	Status                 string `json:"status"`
	Profile                string `json:"profile,omitempty"`
	ProgressFile           string `json:"progressFile"`
	LearnerStateFound      bool   `json:"learnerStateFound"`
	StateError             string `json:"stateError,omitempty"`
	StartedAt              string `json:"startedAt"`
	EndedAt                string `json:"endedAt,omitempty"`
	PlannedMinutes         int    `json:"plannedMinutes"`
	Total                  int    `json:"total"`
	Passed                 int    `json:"passed"`
	IndependentSolves      int    `json:"independentSolves"`
	AssistedSolves         int    `json:"assistedSolves"`
	CorrectedSolves        int    `json:"correctedSolves"`
	RecordedSolveSeconds   int64  `json:"recordedSolveSeconds"`
	TimedSolves            int    `json:"timedSolves"`
	SessionElapsedSeconds  int64  `json:"sessionElapsedSeconds,omitempty"`
	RecordedFailedAttempts int    `json:"recordedFailedAttempts,omitempty"`
}

// HistoryReport is the structured response for `gymctl review --history`.
type HistoryReport struct {
	TotalAvailable int            `json:"totalAvailable"`
	Limit          int            `json:"limit"`
	Sessions       []HistoryEntry `json:"sessions"`
}

// Build computes a complete, deterministic debrief for one practice session.
func Build(in Input) Debrief {
	sess := in.Session
	if sess == nil {
		return Debrief{Items: []ItemDebrief{}, NextSteps: []NextStep{}}
	}
	now := in.Now
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}

	d := Debrief{
		Found:                 true,
		SessionID:             sess.ID,
		Target:                sess.Target,
		TargetName:            sess.TargetName,
		Status:                sess.Status,
		Profile:               sess.Profile,
		ProgressFile:          sess.ProgressFile,
		LearnerStateFound:     in.LearnerStateFound,
		CatalogAvailable:      len(in.Entries) > 0,
		StartedAt:             sess.StartedAt,
		EndedAt:               sess.EndedAt,
		PlannedMinutes:        sess.Minutes,
		Cursor:                sess.Cursor,
		Total:                 len(sess.Items),
		SessionElapsedSeconds: computeSessionElapsedSeconds(sess),
		Items:                 make([]ItemDebrief, 0, len(sess.Items)),
		NextSteps:             []NextStep{},
	}

	items := evaluateItems(sess, in.Progress, now)
	d.Items = items

	for i, it := range items {
		d.RecordedFailedAttempts += it.FailedAttempts
		if it.State == practice.ResultPassed {
			d.Passed++
			switch it.SolveMode {
			case SolveModeIndependent:
				d.IndependentSolves++
			case SolveModeCorrected:
				d.CorrectedSolves++
			default:
				d.AssistedSolves++
			}
			if it.DurationRecorded {
				d.RecordedSolveSeconds += it.DurationSeconds
				d.TimedSolves++
			}
			if it.OverPace {
				d.OverPaceSolves++
			}
			d.TotalHintsUsed += it.HintsUsed
			if it.CoachTierUsed > 0 {
				d.CoachAssistedSolves++
			}
		} else {
			d.Unfinished++
		}
		if sess.Active() && i == sess.Cursor {
			d.CurrentExercise = it.Exercise
			d.CurrentVerified = it.State == practice.ResultPassed
		}
		if sess.Active() && i >= sess.Cursor && it.State != practice.ResultPassed {
			d.RemainingMinutes += it.EstimatedMinutes
		}
	}

	d.Observations = buildObservations(sess, d)
	d.NextSteps = buildNextSteps(sess, d, in, now)
	return d
}

// SummarizeHistoryEntry derives a concise history row using the same evidence
// rules as Build.
func SummarizeHistoryEntry(sess *practice.Session, pf *progress.File, stateFound bool, stateErr string) HistoryEntry {
	if sess == nil {
		return HistoryEntry{}
	}
	entry := HistoryEntry{
		SessionID:             sess.ID,
		Target:                sess.Target,
		TargetName:            sess.TargetName,
		Status:                sess.Status,
		Profile:               sess.Profile,
		ProgressFile:          sess.ProgressFile,
		LearnerStateFound:     stateFound,
		StateError:            stateErr,
		StartedAt:             sess.StartedAt,
		EndedAt:               sess.EndedAt,
		PlannedMinutes:        sess.Minutes,
		Total:                 len(sess.Items),
		SessionElapsedSeconds: computeSessionElapsedSeconds(sess),
	}
	if stateErr != "" {
		return entry
	}
	items := evaluateItems(sess, pf, time.Time{})
	for _, it := range items {
		entry.RecordedFailedAttempts += it.FailedAttempts
		if it.State == practice.ResultPassed {
			entry.Passed++
			switch it.SolveMode {
			case SolveModeIndependent:
				entry.IndependentSolves++
			case SolveModeCorrected:
				entry.CorrectedSolves++
			default:
				entry.AssistedSolves++
			}
			if it.DurationRecorded {
				entry.RecordedSolveSeconds += it.DurationSeconds
				entry.TimedSolves++
			}
		}
	}
	return entry
}

type timedAttempt struct {
	rec progress.AttemptRecord
	at  time.Time
}

func evaluateItems(sess *practice.Session, pf *progress.File, now time.Time) []ItemDebrief {
	out := make([]ItemDebrief, 0, len(sess.Items))
	for i, item := range sess.Items {
		res := ItemDebrief{
			Exercise:         item.Exercise,
			Domain:           item.Domain,
			EstimatedMinutes: item.EstimatedMinutes,
			LaunchedAt:       item.LaunchedAt,
			AdvancedAt:       item.AdvancedAt,
		}

		from, hasFrom := parseRFC3339(item.LaunchedAt)
		until := itemUpperBound(sess, i)

		if !item.Skipped && hasFrom && pf != nil {
			if len(pf.AttemptLog) > 0 {
				applyAttemptLogEvidence(&res, item, pf.AttemptLog, from, until)
			} else {
				applyLegacyStatusFallback(&res, item, pf, from, until)
			}
		}

		if res.State == "" {
			res.State = unfinishedItemState(sess, item)
		}

		if res.State == practice.ResultPassed && res.DurationRecorded && item.EstimatedMinutes > 0 {
			res.OverPace = res.DurationSeconds > int64(item.EstimatedMinutes)*60
		}

		if pf != nil && !now.IsZero() {
			if st, ok := pf.Exercises[item.Exercise]; ok {
				res.Readiness = progress.ReadinessAt(st, now, int64(item.EstimatedMinutes)*60)
				res.NextReviewAt = st.NextReviewAt
			}
		}

		out = append(out, res)
	}
	return out
}

func itemUpperBound(sess *practice.Session, idx int) time.Time {
	item := sess.Items[idx]
	if t, ok := parseRFC3339(item.AdvancedAt); ok {
		return t
	}
	if t, ok := parseRFC3339(sess.EndedAt); ok {
		return t
	}
	for j := idx + 1; j < len(sess.Items); j++ {
		if t, ok := parseRFC3339(sess.Items[j].LaunchedAt); ok {
			return t
		}
	}
	return time.Time{}
}

func applyAttemptLogEvidence(res *ItemDebrief, item practice.Item, log []progress.AttemptRecord, from, until time.Time) {
	var matched []timedAttempt
	for _, rec := range log {
		if rec.Exercise != item.Exercise || rec.ExamSessionID != "" {
			continue
		}
		at, ok := parseRFC3339(rec.CompletedAt)
		if !ok || at.Before(from) || (!until.IsZero() && at.After(until)) {
			continue
		}
		matched = append(matched, timedAttempt{rec: rec, at: at})
	}
	if len(matched) == 0 {
		return
	}

	sort.SliceStable(matched, func(i, j int) bool {
		return matched[i].at.Before(matched[j].at)
	})

	passIdx := -1
	for i, m := range matched {
		if m.rec.Passed {
			passIdx = i
			break
		}
	}

	if passIdx < 0 {
		res.RecordedAttempts = len(matched)
		res.FailedAttempts = len(matched)
		return
	}

	// Only attempts up to and including the first verified pass belong to this item.
	res.RecordedAttempts = passIdx + 1
	for i := 0; i < passIdx; i++ {
		if !matched[i].rec.Passed {
			res.FailedAttempts++
		}
	}

	pass := matched[passIdx].rec
	res.State = practice.ResultPassed
	res.HintsUsed = pass.HintsUsed
	res.CoachTierUsed = pass.CoachTierUsed
	res.CompletedAt = pass.CompletedAt
	res.ChecksPassed = pass.ChecksPassed
	res.ChecksTotal = pass.ChecksTotal
	if pass.DurationSeconds > 0 {
		res.DurationSeconds = pass.DurationSeconds
		res.DurationRecorded = true
	}

	independent := pass.ColdSolve && pass.HintsUsed == 0 && pass.CoachTierUsed == 0
	res.ColdSolve = independent
	switch {
	case independent:
		res.SolveMode = SolveModeIndependent
	case pass.Corrected():
		res.SolveMode = SolveModeCorrected
	default:
		res.SolveMode = SolveModeAssisted
	}
}

func applyLegacyStatusFallback(res *ItemDebrief, item practice.Item, pf *progress.File, from, until time.Time) {
	st, ok := pf.Exercises[item.Exercise]
	if !ok || st.Status != "completed" || st.CompletedAt == "" {
		return
	}
	at, ok := parseRFC3339(st.CompletedAt)
	if !ok || at.Before(from) || (!until.IsZero() && at.After(until)) {
		return
	}
	res.State = practice.ResultPassed
	res.LegacyFallback = true
	res.HintsUsed = st.HintsUsed
	res.CompletedAt = st.CompletedAt
	res.ColdSolve = st.HintsUsed == 0
	if res.ColdSolve {
		res.SolveMode = SolveModeIndependent
	} else {
		res.SolveMode = SolveModeAssisted
	}
	if secs, ok := parseRecordedTimeSpent(st.TimeSpent); ok && secs > 0 {
		res.DurationSeconds = secs
		res.DurationRecorded = true
	}
}

func unfinishedItemState(sess *practice.Session, item practice.Item) string {
	if item.Skipped || !sess.Active() {
		return practice.ResultSkipped
	}
	if item.LaunchedAt != "" {
		return practice.ResultOpen
	}
	return practice.ResultPending
}

func buildObservations(sess *practice.Session, d Debrief) []string {
	var obs []string
	if !d.LearnerStateFound {
		obs = append(obs, "Pinned learner state file does not exist yet; no attempts are recorded.")
		return obs
	}
	if d.Passed == 0 {
		if !sess.Active() {
			obs = append(obs, "No verified passes were recorded during this session.")
		}
		if d.RecordedFailedAttempts > 0 {
			obs = append(obs, fmt.Sprintf("%d failed attempt(s) recorded during this session.", d.RecordedFailedAttempts))
		}
		return obs
	}

	if d.AssistedSolves == 0 && d.OverPaceSolves == 0 && d.TimedSolves > 0 {
		obs = append(obs, "All solved exercises passed independently within estimated pace.")
	} else if d.AssistedSolves == 0 && d.TimedSolves == 0 {
		obs = append(obs, "All solved exercises passed independently (solve duration was not recorded).")
	}
	if d.AssistedSolves > 0 {
		obs = append(obs, fmt.Sprintf("%d of %d solved exercise(s) required hints or coaching.", d.AssistedSolves, d.Passed))
	}
	if d.OverPaceSolves > 0 {
		obs = append(obs, fmt.Sprintf("%d solved exercise(s) exceeded their estimated time.", d.OverPaceSolves))
	}
	if d.RecordedFailedAttempts > 0 {
		obs = append(obs, fmt.Sprintf("%d failed attempt(s) recorded during this session.", d.RecordedFailedAttempts))
	}
	if d.TimedSolves > 0 && d.TimedSolves < d.Passed {
		obs = append(obs, fmt.Sprintf("Solve duration was recorded for %d of %d passed exercise(s).", d.TimedSolves, d.Passed))
	}
	return obs
}

func buildNextSteps(sess *practice.Session, d Debrief, in Input, now time.Time) []NextStep {
	var steps []NextStep
	seenExercises := map[string]bool{}
	seenCommands := map[string]bool{}

	add := func(step NextStep) {
		if len(steps) >= maxNextSteps {
			return
		}
		if step.Exercise != "" && seenExercises[step.Exercise] {
			return
		}
		if seenCommands[step.Command] {
			return
		}
		if step.Exercise != "" {
			seenExercises[step.Exercise] = true
		}
		seenCommands[step.Command] = true
		steps = append(steps, step)
	}

	if sess.Active() {
		if d.CurrentVerified {
			reason := fmt.Sprintf("%s is verified (final exercise); run --next to complete and archive the session", d.CurrentExercise)
			if sess.Cursor+1 < len(sess.Items) {
				nextEx := sess.Items[sess.Cursor+1].Exercise
				reason = fmt.Sprintf("%s is verified; advance to %s (%d/%d)", d.CurrentExercise, nextEx, sess.Cursor+2, len(sess.Items))
			}
			add(NextStep{
				Kind:    NextKindAdvance,
				Command: "gymctl practice --next",
				Reason:  reason,
			})
		} else if d.CurrentExercise != "" {
			reason := fmt.Sprintf("Continue %s (%d/%d in session)", d.CurrentExercise, sess.Cursor+1, len(sess.Items))
			if !d.LearnerStateFound {
				reason = fmt.Sprintf("Resume %s and pass `gymctl check` (learner state file not created yet)", d.CurrentExercise)
			} else if sess.Cursor >= 0 && sess.Cursor < len(d.Items) && d.Items[sess.Cursor].FailedAttempts > 0 {
				reason = fmt.Sprintf("Resume %s (%d recorded failed attempt(s) in this session)", d.CurrentExercise, d.Items[sess.Cursor].FailedAttempts)
			} else if d.RemainingMinutes > 0 {
				reason = fmt.Sprintf("Continue %s (~%dm estimated remaining in session)", d.CurrentExercise, d.RemainingMinutes)
			}
			add(NextStep{
				Kind:     NextKindResume,
				Exercise: d.CurrentExercise,
				Command:  "gymctl resume",
				Reason:   reason,
			})
		}

		// Surface one earlier assisted solve to redo cold after finishing the session.
		for _, it := range d.Items {
			if it.State == practice.ResultPassed && (it.SolveMode == SolveModeAssisted || it.SolveMode == SolveModeCorrected) {
				add(NextStep{
					Kind:     NextKindRedoCold,
					Exercise: it.Exercise,
					Command:  "gymctl start " + it.Exercise,
					Reason:   assistedRedoReason(it) + " (after this session)",
				})
				break
			}
		}
		return steps
	}

	// Closed session (completed or ended): prioritize concrete evidence from this run.
	// 1. Unfinished items with recorded failures first.
	for _, it := range d.Items {
		if it.State != practice.ResultPassed && it.FailedAttempts > 0 {
			add(NextStep{
				Kind:     NextKindRevisitUnfinished,
				Exercise: it.Exercise,
				Command:  "gymctl start " + it.Exercise,
				Reason:   fmt.Sprintf("unfinished with %d recorded failed attempt(s) during this session", it.FailedAttempts),
			})
		}
	}

	// 2. Assisted solves that need an independent (cold) solve.
	for _, it := range d.Items {
		if it.State == practice.ResultPassed && (it.SolveMode == SolveModeAssisted || it.SolveMode == SolveModeCorrected) {
			add(NextStep{
				Kind:     NextKindRedoCold,
				Exercise: it.Exercise,
				Command:  "gymctl start " + it.Exercise,
				Reason:   assistedRedoReason(it),
			})
		}
	}

	// 3. Opened-but-unfinished items (launched without a verified pass).
	for _, it := range d.Items {
		if it.State != practice.ResultPassed && it.LaunchedAt != "" && it.FailedAttempts == 0 {
			add(NextStep{
				Kind:     NextKindRevisitUnfinished,
				Exercise: it.Exercise,
				Command:  "gymctl start " + it.Exercise,
				Reason:   "opened during this session without a verified pass",
			})
		}
	}

	// 4. Independent solves that exceeded estimated pace.
	for _, it := range d.Items {
		if it.State == practice.ResultPassed && it.SolveMode == SolveModeIndependent && it.OverPace {
			add(NextStep{
				Kind:     NextKindPracticePace,
				Exercise: it.Exercise,
				Command:  "gymctl start " + it.Exercise,
				Reason:   fmt.Sprintf("independent solve took %s vs %dm estimate; repeat for exam pace", FormatDuration(it.DurationSeconds), it.EstimatedMinutes),
			})
		}
	}

	// 5. Optional catalog-backed adaptive recommendation evaluated against the pinned state.
	if len(in.Entries) > 0 && len(steps) < maxNextSteps {
		addCatalogNextStep(sess, in, now, seenExercises, add)
	}

	// 6. Fallback when nothing else was added (for example, clean run without a catalog or ended before launch).
	if len(steps) == 0 {
		if d.Unfinished > 0 {
			add(NextStep{
				Kind:    NextKindStartPractice,
				Command: practiceStartCommand(sess),
				Reason:  fmt.Sprintf("%d planned exercise(s) were not completed; start a new session when ready", d.Unfinished),
			})
		} else {
			add(NextStep{
				Kind:    NextKindStartPractice,
				Command: practiceStartCommand(sess),
				Reason:  "Clean independent session; start your next practice block when ready",
			})
		}
	}

	return steps
}

func addCatalogNextStep(sess *practice.Session, in Input, now time.Time, seenExercises map[string]bool, add func(NextStep)) {
	scope, ok := learning.ResolveScope(sess.Target, in.Entries, in.ExamDef, false)
	if !ok {
		return
	}
	eval := learning.Evaluate(learning.Input{
		Entries:         in.Entries,
		Progress:        in.Progress,
		Scope:           scope,
		Now:             now,
		IncludeScaffold: sess.IncludeScaffold,
	})
	for _, rec := range eval.Recommendations {
		if rec.Readiness == progress.ReadinessExamReady {
			continue
		}
		name := rec.Entry.Exercise.Metadata.Name
		if seenExercises[name] {
			continue
		}
		add(NextStep{
			Kind:     NextKindRecommendedDrill,
			Exercise: name,
			Command:  "gymctl start " + name,
			Reason:   rec.Reason,
		})
		return
	}
	if len(eval.Locked) > 0 {
		cmd := "gymctl next"
		if sess.Target != "" {
			cmd = "gymctl next --track " + sess.Target
		}
		add(NextStep{
			Kind:    NextKindCheckReadiness,
			Command: cmd,
			Reason:  fmt.Sprintf("%d exercise(s) in %s remain locked pending prerequisites", len(eval.Locked), eval.Name),
		})
		return
	}
	if eval.Total > 0 && sess.Target != "" {
		add(NextStep{
			Kind:    NextKindCheckReadiness,
			Command: "gymctl readiness " + sess.Target,
			Reason:  fmt.Sprintf("All %d in-scope exercise(s) are exam-ready or waiting for a scheduled repeat", eval.Total),
		})
	}
}

func assistedRedoReason(it ItemDebrief) string {
	switch {
	case it.SolveMode == SolveModeCorrected:
		return "passed after a failed check; redo it and pass on the first try"
	case it.HintsUsed > 0 && it.CoachTierUsed > 0:
		return fmt.Sprintf("solved with %d hint(s) and coach tier %d; redo cold without assistance", it.HintsUsed, it.CoachTierUsed)
	case it.HintsUsed > 0:
		return fmt.Sprintf("solved with %d hint(s); redo cold without hints", it.HintsUsed)
	case it.CoachTierUsed > 0:
		return fmt.Sprintf("solved with coach tier %d; redo cold without coaching", it.CoachTierUsed)
	default:
		return "assisted solve; redo cold for independent mastery"
	}
}

func practiceStartCommand(sess *practice.Session) string {
	parts := []string{"gymctl practice"}
	if sess.Minutes > 0 {
		parts = append(parts, fmt.Sprintf("%dm", sess.Minutes))
	}
	if sess.Target != "" {
		parts = append(parts, sess.Target)
	}
	if sess.Profile != "" {
		parts = append(parts, "--profile", sess.Profile)
	}
	return strings.Join(parts, " ")
}

func computeSessionElapsedSeconds(sess *practice.Session) int64 {
	start, okStart := parseRFC3339(sess.StartedAt)
	end, okEnd := parseRFC3339(sess.EndedAt)
	if !okStart || !okEnd || end.Before(start) {
		return 0
	}
	return int64(end.Sub(start).Seconds())
}

func parseRFC3339(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

func parseRecordedTimeSpent(raw string) (int64, bool) {
	compact := strings.ReplaceAll(strings.TrimSpace(raw), " ", "")
	if compact == "" {
		return 0, false
	}
	d, err := time.ParseDuration(compact)
	if err != nil || d <= 0 {
		return 0, false
	}
	return int64(d.Seconds()), true
}

// FormatDuration formats a positive duration in seconds into concise human text.
func FormatDuration(seconds int64) string {
	if seconds <= 0 {
		return "0s"
	}
	d := time.Duration(seconds) * time.Second
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	s := int(d.Seconds()) % 60
	if h > 0 {
		return fmt.Sprintf("%dh %dm", h, m)
	}
	if m > 0 {
		return fmt.Sprintf("%dm %ds", m, s)
	}
	return fmt.Sprintf("%ds", s)
}

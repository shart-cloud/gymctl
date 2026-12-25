package cli

import (
	"fmt"
	"maps"
	"strings"
	"time"

	"gymctl/internal/exam"
	"gymctl/internal/learning"
	"gymctl/internal/practice"
	"gymctl/internal/progress"
	"gymctl/internal/review"
	"gymctl/internal/scenario"
)

// exerciseDebrief describes one newly saved pass. Rechecking an already
// completed exercise must not turn the old result into a new personal best.
type exerciseDebrief struct {
	Score               int           `json:"score"`
	PointsAvailable     int           `json:"pointsAvailable"`
	SolveMode           string        `json:"solveMode"`
	FailedChecks        int           `json:"failedChecks,omitempty"`
	DurationSeconds     int64         `json:"durationSeconds,omitempty"`
	PreviousBestSeconds int64         `json:"previousBestSeconds,omitempty"`
	HintsUsed           int           `json:"hintsUsed"`
	CoachTierUsed       int           `json:"coachTierUsed,omitempty"`
	Practiced           []string      `json:"practiced,omitempty"`
	ReadinessBefore     string        `json:"readinessBefore"`
	ReadinessAfter      string        `json:"readinessAfter"`
	Domain              *domainChange `json:"domain,omitempty"`
	NextReviewAt        string        `json:"nextReviewAt"`
	NextCommand         string        `json:"nextCommand"`
}

type domainChange struct {
	Name   string `json:"name"`
	Before int    `json:"beforePct"`
	After  int    `json:"afterPct"`
}

func buildExerciseDebrief(ex *scenario.Exercise, pf *progress.File, prior progress.ExerciseStatus, now time.Time, targetSec int64) *exerciseDebrief {
	rec := pf.AttemptLog[len(pf.AttemptLog)-1]
	st := pf.Exercises[rec.Exercise]
	d := &exerciseDebrief{
		Score: st.Score, PointsAvailable: defaultPoints(ex.Spec.Points),
		SolveMode: review.SolveModeAssisted, DurationSeconds: rec.DurationSeconds,
		HintsUsed: rec.HintsUsed, CoachTierUsed: rec.CoachTierUsed,
		Practiced:       ex.Spec.LearningOutcomes,
		ReadinessBefore: progress.ReadinessAt(prior, now, targetSec), ReadinessAfter: st.Readiness,
		NextReviewAt: st.NextReviewAt, NextCommand: "gymctl home",
	}
	if len(d.Practiced) == 0 {
		d.Practiced = ex.Spec.Tags
	}
	switch {
	case rec.ColdSolve:
		d.SolveMode = review.SolveModeIndependent
	case rec.Corrected():
		d.SolveMode = review.SolveModeCorrected
		d.FailedChecks = rec.FailedChecks
	}
	for _, old := range pf.AttemptLog[:len(pf.AttemptLog)-1] {
		independent := old.ColdSolve && old.HintsUsed == 0 && old.CoachTierUsed == 0
		if old.Exercise != rec.Exercise || !old.Passed || old.ExamSessionID != "" || old.DurationSeconds <= 0 || independent != rec.ColdSolve {
			continue
		}
		if d.PreviousBestSeconds == 0 || old.DurationSeconds < d.PreviousBestSeconds {
			d.PreviousBestSeconds = old.DurationSeconds
		}
	}
	return d
}

// Only attribute a domain change to the verified item in the pinned session.
// Both evaluations use the same clock and catalog so decay cannot move the score.
func (d *exerciseDebrief) addPracticeContext(path string, pf *progress.File, prior progress.ExerciseStatus, now time.Time) {
	gymDir, err := resolveGymDir()
	if err != nil {
		return
	}
	sess, err := practice.Load(gymDir)
	if err != nil || !sess.Active() {
		return
	}
	abs, err := absProgressPath(path)
	if err != nil || abs != sess.ProgressFile {
		return
	}
	item, err := sess.Current()
	if err != nil || item.Exercise != pf.AttemptLog[len(pf.AttemptLog)-1].Exercise {
		return
	}
	if verified, ok := practice.Verify(*item, pf); !ok || verified.ID != pf.AttemptLog[len(pf.AttemptLog)-1].ID {
		return
	}
	d.NextCommand = "gymctl practice --next"
	entries, err := loadCatalogEntries()
	if err != nil {
		return
	}
	var def *exam.Definition
	if resolved, ok := exam.Resolve(sess.Target, resolveActiveExamsDirs()); ok {
		def = &resolved
	}
	scope, ok := learning.ResolveScope(sess.Target, entries, def, false)
	if !ok {
		return
	}
	entry, found := scenario.FindByName(entries, item.Exercise)
	if !found || !learning.MatchesScope(entry.Exercise, scope) {
		return
	}
	before := &progress.File{Exercises: maps.Clone(pf.Exercises), AttemptLog: pf.AttemptLog[:len(pf.AttemptLog)-1]}
	before.Exercises[item.Exercise] = prior
	score := func(file *progress.File) (int, bool) {
		eval := learning.Evaluate(learning.Input{Entries: entries, Progress: file, Scope: scope, Now: now, IncludeScaffold: sess.IncludeScaffold})
		for _, domain := range eval.Domains {
			if domain.Domain == item.Domain && domain.Total > 0 {
				return domain.ReadinessPct, true
			}
		}
		return 0, false
	}
	from, ok := score(before)
	to, found := score(pf)
	if ok && found {
		d.Domain = &domainChange{Name: item.Domain, Before: from, After: to}
	}
}

func (d *exerciseDebrief) text() string {
	if d == nil {
		return ""
	}
	var b strings.Builder
	mode := d.SolveMode
	switch {
	case mode == review.SolveModeIndependent:
		mode = "independent, first try"
	case mode == review.SolveModeCorrected && d.FailedChecks > 0:
		mode = fmt.Sprintf("corrected after %s", pluralCount(d.FailedChecks, "failed check"))
	}
	fmt.Fprintf(&b, "Score %d/%d · %s · %s", d.Score, d.PointsAvailable, mode, pluralCount(d.HintsUsed, "hint"))
	if d.CoachTierUsed > 0 {
		fmt.Fprintf(&b, " · coach L%d", d.CoachTierUsed)
	}
	b.WriteByte('\n')
	if d.DurationSeconds > 0 {
		fmt.Fprintf(&b, "Time %s", formatDuration(time.Duration(d.DurationSeconds)*time.Second))
		if d.PreviousBestSeconds > 0 {
			fmt.Fprintf(&b, " · previous %s best %s", d.SolveMode, formatDuration(time.Duration(d.PreviousBestSeconds)*time.Second))
			if d.DurationSeconds < d.PreviousBestSeconds {
				b.WriteString(" · new best!")
			}
		}
		b.WriteByte('\n')
	}
	if d.Domain != nil && d.Domain.Before == d.Domain.After {
		fmt.Fprintf(&b, "%s readiness unchanged at %d%%\n", d.Domain.Name, d.Domain.After)
	} else if d.Domain != nil {
		fmt.Fprintf(&b, "%s readiness %d%% → %d%%\n", d.Domain.Name, d.Domain.Before, d.Domain.After)
	} else if d.ReadinessBefore != d.ReadinessAfter {
		fmt.Fprintf(&b, "Exercise readiness %s → %s\n", d.ReadinessBefore, d.ReadinessAfter)
	} else {
		fmt.Fprintf(&b, "Exercise readiness %s\n", d.ReadinessAfter)
	}
	if due, err := time.Parse(time.RFC3339, d.NextReviewAt); err == nil {
		fmt.Fprintf(&b, "Next review %s", due.Local().Format("Jan 2, 2006 at 15:04 MST"))
		switch {
		case d.SolveMode == review.SolveModeAssisted:
			b.WriteString(" · try without help")
		case d.SolveMode == review.SolveModeCorrected:
			// A pass after a failed check is not evidence for the exam, where
			// there is no grader to try an answer against.
			b.WriteString(" · not counted as a first-try pass; repeat it and pass on the first check")
		case d.ReadinessAfter == progress.ReadinessLearning:
			// One unassisted solve is not exam-ready until it is repeated.
			b.WriteString(" · repeat it unassisted to confirm exam-ready")
		}
		b.WriteByte('\n')
	}
	if len(d.Practiced) > 0 {
		b.WriteString("What you practiced\n")
		for _, topic := range d.Practiced[:min(3, len(d.Practiced))] {
			fmt.Fprintf(&b, "  • %s\n", topic)
		}
	}
	fmt.Fprintf(&b, "Next: %s\n", d.NextCommand)
	return b.String()
}

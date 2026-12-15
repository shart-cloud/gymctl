package home

import (
	"fmt"
	"io"
	"strings"
)

// RenderPlain writes the dashboard as uncolored text for pipes, scripts and
// `gymctl home --plain`.
func RenderPlain(w io.Writer, s *Snapshot) error {
	var b strings.Builder
	fmt.Fprintf(&b, "gymctl home · %s\n\n", profileLine(s.Profile))

	p := s.Primary
	fmt.Fprintf(&b, "Next: %s\n", p.Label)
	if p.Why != "" {
		fmt.Fprintf(&b, "  %s\n", p.Why)
	}
	if p.Runnable() {
		fmt.Fprintf(&b, "  Run: %s\n", p.Command)
	}
	b.WriteString("\n")

	for _, line := range detailLines(s) {
		fmt.Fprintf(&b, "%-10s %s\n", line.label+":", line.text)
	}

	if a := s.Activity; a != nil {
		fmt.Fprintf(&b, "Activity:  %s · %s in 7 days · %d independent · %d-day streak\n", todayText(a, s.Budget.Minutes), passCount(a.Passes), a.Independent, a.Streak)
	}
	if r := s.Readiness; r != nil && r.WeekAgoPct != nil {
		fmt.Fprintf(&b, "Trend:     estimated 7-day change %+d points\n", r.OverallPct-*r.WeekAgoPct)
	}
	if len(s.Plan) > 0 {
		b.WriteString("\nPractice plan:\n")
		for i, item := range s.Plan {
			fmt.Fprintf(&b, "  %d. %s (%dm) — %s\n", i+1, item.Title, item.Minutes, item.Reason)
		}
	}
	if len(s.Actions) > 0 {
		b.WriteString("\nAlso:\n")
		for _, a := range s.Actions {
			fmt.Fprintf(&b, "  %-28s %s\n", a.Command, a.Label)
		}
	}
	if len(s.Notes) > 0 {
		b.WriteString("\nNotes:\n")
		for _, n := range s.Notes {
			fmt.Fprintf(&b, "  ! %s\n", n)
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

type detailLine struct{ label, text string }

// detailLines expands the session, readiness and time budget for plain output.
func detailLines(s *Snapshot) []detailLine {
	var lines []detailLine
	if sess := s.Session; sess != nil {
		state := "open"
		switch {
		case sess.Verified:
			state = "passed"
		case !sess.Launched:
			state = "not opened"
		}
		name := sess.TargetName
		if name == "" {
			name = sess.Target
		}
		text := fmt.Sprintf("%s %d/%d %s (%s)", name, sess.Position, sess.Total, sess.Exercise, state)
		lines = append(lines, detailLine{"Session", strings.TrimSpace(text)})
		lines = append(lines, detailLine{"Pinned", sess.ProgressFile})
	} else if r := s.Recommendation; r != nil && !s.Budget.OverBudget && r.Exercise != "" && r.Exercise != s.Budget.FirstExercise {
		// Shown only when the budget plan starts elsewhere; otherwise the
		// primary action already explains this exercise.
		text := r.Exercise
		if r.EstimatedMinutes > 0 {
			text += fmt.Sprintf(" (%dm)", r.EstimatedMinutes)
		}
		if r.Reason != "" {
			text += " — " + r.Reason
		}
		lines = append(lines, detailLine{"Top pick", text})
	}
	if r := s.Readiness; r != nil {
		lines = append(lines, detailLine{"Readiness", readinessText(r)})
	}
	if t := budgetText(s); t != "" {
		lines = append(lines, detailLine{"Budget", t})
	}
	return lines
}

func profileLine(p Profile) string {
	name := "no profile"
	if p.Name != "" {
		name = "profile " + p.Name
		if p.Source == "flag" {
			name += " (preview)"
		}
	}
	if p.Target != "" {
		name += " · " + p.Target
	}
	return name
}

func readinessText(r *Readiness) string {
	text := fmt.Sprintf("%d%% of %d%% target", r.OverallPct, r.PassingPct)
	if r.Verdict != "" {
		text += " · " + r.Verdict
	}
	text += fmt.Sprintf(" · %d ready, %d rusty, %d learning, %d unseen", r.Ready, r.Rusty, r.Learning, r.Unseen)
	if r.Weakest != "" {
		text += fmt.Sprintf(" · weakest %s %d%%", r.Weakest, r.WeakestPct)
	}
	return text
}

func budgetText(s *Snapshot) string {
	b := s.Budget
	if sess := s.Session; sess != nil {
		return fmt.Sprintf("about %dm left of %dm planned · %d/%d passed", sess.RemainingMinutes, sess.PlannedMinutes, sess.Passed, sess.Total)
	}
	if b.Minutes == 0 {
		return ""
	}
	text := fmt.Sprintf("%dm (%s)", b.Minutes, b.Source)
	switch {
	case b.OverBudget:
		text += fmt.Sprintf(" · shortest available exercise needs %dm", b.MinimumMinutes)
	case b.PlanCount > 0:
		text += fmt.Sprintf(" · fits %s in %dm", countNoun(b.PlanCount, "exercise"), b.PlanMinutes)
	}
	return text
}

func countNoun(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

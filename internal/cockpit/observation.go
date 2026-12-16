package cockpit

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"gymctl/internal/learner"
	"gymctl/internal/termemu"
)

// Session-local only. Keep structured outcomes, never terminal strings.
type observation struct {
	filterNonzero, longest, hints, questions      int
	commands, nonzero, streak, checks, recoveries int
	quiet                                         bool
	lastGroup                                     string
	recent                                        []string
}

func (o *observation) add(elapsed int64, label string) {
	o.recent = append(o.recent, formatMMSS(elapsed)+"  "+label)
	if len(o.recent) > 16 {
		o.recent = o.recent[len(o.recent)-16:]
	}
}

func (o *observation) command(elapsed int64, ev termemu.Event) {
	if !ev.HasExitCode {
		return
	}
	switch ev.Group {
	case "inspect", "filter", "transform", "edit", "other":
	default:
		return
	}
	o.commands++
	o.lastGroup = ev.Group
	outcome := "zero"
	if ev.ExitCode != 0 {
		o.streak++
		o.longest = max(o.longest, o.streak)
		o.nonzero++
		if ev.Group == "filter" {
			o.filterNonzero++
		}
		outcome = "nonzero"
	} else {
		if o.streak > 0 {
			o.recoveries++
		}
		o.streak = 0
	}
	o.add(elapsed, ev.Group+" · "+outcome)
}

func (o observation) summary() string {
	return fmt.Sprintf("Shell submissions %d · nonzero %d · returns to zero %d · checks %d", o.commands, o.nonzero, o.recoveries, o.checks)
}

func (o observation) reflection() string {
	switch {
	case o.streak >= 3 && o.lastGroup == "filter":
		return "Was an empty match expected? Check the input and test the filter on one known row."
	case o.streak >= 3:
		return "Several nonzero exits in a row. Were they expected? Try isolating one step and predicting its output."
	case o.recoveries > 0:
		return "What changed between a nonzero exit and the next zero exit?"
	case o.commands == 0 && o.checks > 0:
		return "What evidence would you check before your next submission?"
	case o.commands > 0:
		return "Which output helped you decide what to do next?"
	default:
		return "Run a shell command to start the timeline."
	}
}

func (o observation) evidence() string {
	if len(o.recent) == 0 {
		return ""
	}
	return "Local practice observations: " + o.summary() + "\nRecent events, oldest first:\n" + strings.Join(o.recent, "\n") + "\nExit status alone does not prove success or failure. Ask what the learner expected before suggesting a change."
}

// ObservationSummary gives the learner a short debrief after the terminal closes.
func (m Model) ObservationSummary() string {
	if !m.cfg.Observe || len(m.observation.recent) == 0 {
		return ""
	}
	summary := m.observation.summary() + "\n" + m.observation.reflection()
	if outcome := m.coaching.summary(); outcome != "" {
		summary += "\n" + outcome
	}
	return summary
}

// SessionCounts excludes the timeline and all terminal content.
func (m Model) SessionCounts(now time.Time) learner.Session {
	if !m.cfg.Observe || m.cfg.Exercise == nil || m.cfg.ExamSession != nil {
		return learner.Session{}
	}
	o := m.observation
	return learner.Session{
		Teaching: m.coaching.outcomes,
		Exercise: m.cfg.Exercise.Metadata.Name, Ended: now,
		Commands: o.commands, Nonzero: o.nonzero, FilterNonzero: o.filterNonzero,
		Longest: o.longest, Recoveries: o.recoveries,
		Checks: o.checks, Hints: o.hints, Questions: o.questions,
	}
}

func (m Model) renderTimeline(w, h int) string {
	o := m.observation
	head := ansi.Wrap(m.ObservationSummary(), max(1, w), "")
	lines := strings.Split(head, "\n")
	if len(lines) >= h {
		return strings.Join(lines[:max(0, h)], "\n")
	}
	for i := len(o.recent) - 1; i >= 0 && len(lines) < h; i-- {
		lines = append(lines, ansi.Truncate(o.recent[i], w, "…"))
	}
	return strings.Join(lines, "\n")
}

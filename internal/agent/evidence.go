package agent

import (
	"fmt"
	"strings"
	"time"
)

// AttemptEvidence is a derived summary of a learner's recent attempts on one
// exercise. It holds counts, field identifiers and timing only: never
// answers, answer keys, seeds, or earlier coach transcripts.
type AttemptEvidence struct {
	Teaching                                     string
	Reflection                                   string
	FocusField                                   string
	FocusStage                                   string
	FocusMisses, FocusCorrections, FocusFirstTry int
	FocusDue                                     bool
	Exercise                                     string
	// Window is the most attempts considered; Attempts is how many were found.
	Window     int
	Attempts   int
	Passes     int
	ColdSolves int

	LastPassed          bool
	LastDurationSeconds int64
	LastChecksPassed    int
	LastChecksTotal     int
	LastAttemptAt       time.Time

	// FastestPassSeconds is zero when no pass has a recorded duration.
	FastestPassSeconds int64
	HintsUsed          int
	MaxCoachTier       int
}

// WithAttemptEvidence appends an evidence block to a coach user prompt. A nil
// or empty summary leaves the prompt unchanged.
func WithAttemptEvidence(userPrompt string, ev *AttemptEvidence) string {
	block := FormatAttemptEvidence(ev)
	if block == "" {
		return userPrompt
	}
	return userPrompt + "\n\n" + block
}

// FormatAttemptEvidence renders the summary for a prompt.
func FormatAttemptEvidence(ev *AttemptEvidence) string {
	if ev == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("Learner's recent attempt evidence for this exercise (derived practice evidence; use it to calibrate pacing and how much scaffolding to give, never to reveal answers):\n")
	if ev.Reflection != "" {
		fmt.Fprintln(&b, ev.Reflection)
	}
	if ev.Teaching != "" {
		fmt.Fprintln(&b, "Recent coaching outcomes on this exercise. These are associations only. Avoid inferring mastery or causation.")
		fmt.Fprintln(&b, ev.Teaching)
	}
	if ev.FocusField != "" {
		fmt.Fprintf(&b, "- Focus field %q: %d missed exercise checks, %d corrected repetitions, %d first-try passes. ", ev.FocusField, ev.FocusMisses, ev.FocusCorrections, ev.FocusFirstTry)
		switch {
		case ev.FocusDue:
			b.WriteString("Delayed review due. Suggest gymctl focus and let the learner try without help.\n")
		case ev.FocusStage == "reviewed":
			b.WriteString("Delayed review passed. Ask how the technique applies to the full task.\n")
		case ev.FocusStage == "scheduled":
			b.WriteString("A later review is scheduled. Let the learner return to the full task.\n")
		default:
			b.WriteString("Ask how the learner approached this field before inferring a cause. Offer gymctl focus for an unscored repetition.\n")
		}
	}
	if ev.Attempts == 0 {
		b.WriteString("- No recorded attempts yet.")
		return b.String()
	}
	fmt.Fprintf(&b, "- Attempts considered: %d (most recent %d at most); passed %d; cold solves %d\n",
		ev.Attempts, ev.Window, ev.Passes, ev.ColdSolves)
	last := "not passed"
	if ev.LastPassed {
		last = "passed"
	}
	fmt.Fprintf(&b, "- Last attempt: %s", last)
	if ev.LastDurationSeconds > 0 {
		fmt.Fprintf(&b, " in %s", formatEvidenceDuration(ev.LastDurationSeconds))
	}
	if ev.LastChecksTotal > 0 {
		fmt.Fprintf(&b, ", checks %d/%d", ev.LastChecksPassed, ev.LastChecksTotal)
	}
	if !ev.LastAttemptAt.IsZero() {
		fmt.Fprintf(&b, ", on %s", ev.LastAttemptAt.UTC().Format("2006-01-02"))
	}
	b.WriteString("\n")
	if ev.FastestPassSeconds > 0 {
		fmt.Fprintf(&b, "- Fastest pass: %s\n", formatEvidenceDuration(ev.FastestPassSeconds))
	}
	fmt.Fprintf(&b, "- Assistance across these attempts: %d hints; highest coach tier L%d", ev.HintsUsed, ev.MaxCoachTier)
	return b.String()
}

func formatEvidenceDuration(sec int64) string {
	return (time.Duration(sec) * time.Second).String()
}

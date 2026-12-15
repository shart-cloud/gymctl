package arcade

import (
	"fmt"
	"io"
	"strings"
	"time"
)

// RenderActivities writes a concise table of available hex arcade activities.
func RenderActivities(w io.Writer, items []ActivityInfo) error {
	var b strings.Builder
	b.WriteString("Arcade Activities (offline)\n\n")
	commands := make([]string, len(items))
	width := len("COMMAND")
	for i, item := range items {
		commands[i] = item.Command
		if item.CompatCommand != "" {
			commands[i] += " (" + item.CompatCommand + ")"
		}
		width = max(width, len(commands[i]))
	}
	fmt.Fprintf(&b, "  %-10s  %-*s  %s\n", "ACTIVITY", width, "COMMAND", "DESCRIPTION")
	for i, item := range items {
		fmt.Fprintf(&b, "  %-10s  %-*s  %s\n", item.ID, width, commands[i], item.Description)
	}
	b.WriteString("\nProgress: gymctl arcade progress (add --json for machine-readable output)\n")
	b.WriteString("Note: Arcade practice is offline and does not count as exercise passes or exam readiness.\n")
	_, err := io.WriteString(w, b.String())
	return err
}

// RenderProgress writes a concise offline summary of arcade personal bests,
// accuracy, and recent practice.
func RenderProgress(w io.Writer, r *ProgressReport) error {
	var b strings.Builder

	header := "Arcade Progress (offline)"
	if r.ActivityFilter != "" {
		header += " · " + r.ActivityFilter
	}
	b.WriteString(header + "\n\n")

	if !r.HasData {
		if r.ActivityFilter != "" {
			fmt.Fprintf(&b, "No arcade runs recorded for %s yet.\n", r.ActivityFilter)
		} else {
			b.WriteString("No arcade runs recorded yet.\n")
		}
		b.WriteString("Play: gymctl arcade  (or gymctl hex)\n")
		b.WriteString("Note: Arcade results are tracked separately from exercise passes and exam readiness.\n")
		_, err := io.WriteString(w, b.String())
		return err
	}

	fmt.Fprintf(&b, "Runs:     %d  ·  Packets cleared: %d  ·  Time: %s\n",
		r.TotalRuns, r.TotalPacketsCleared, formatElapsed(r.TotalSeconds))

	bestScorePart := fmt.Sprintf("score %d", r.Bests.BestScore)
	if r.Bests.BestScoreActivity != "" {
		bestScorePart += fmt.Sprintf(" (%s)", r.Bests.BestScoreActivity)
	}
	if r.Bests.BestScoreSource == SourceHexBest {
		bestScorePart += " [hex_best]"
	}
	comboPart := fmt.Sprintf("combo %d", r.Bests.BestCombo)
	if r.Bests.BestCombo > 0 {
		comboPart = fmt.Sprintf("combo %d (×%d)", r.Bests.BestCombo, comboMultiplier(r.Bests.BestCombo))
	}
	fmt.Fprintf(&b, "Bests:    %s  ·  packets %d  ·  %s  ·  level %d\n",
		bestScorePart, r.Bests.BestPacketsCleared, comboPart, r.Bests.BestLevel)
	fmt.Fprintf(&b, "Accuracy: seams %s  ·  fields %s\n",
		formatAccuracy(r.SeamAccuracy), formatAccuracy(r.FieldAccuracy))

	if t := r.Trend; t != nil {
		fmt.Fprintf(&b, "Trend:    last %d vs previous %d runs  ·  avg score %d → %d (%+d)  ·  seams %s  ·  fields %s\n",
			t.Recent.Runs, t.Previous.Runs, t.Previous.AverageScore, t.Recent.AverageScore,
			t.Recent.AverageScore-t.Previous.AverageScore,
			formatAccuracyChange(t.Previous.SeamAccuracy, t.Recent.SeamAccuracy),
			formatAccuracyChange(t.Previous.FieldAccuracy, t.Recent.FieldAccuracy))
	}

	if len(r.Activities) > 0 {
		b.WriteString("\nActivities:\n")
		fmt.Fprintf(&b, "  %-10s  %4s  %10s  %9s  %-13s  %-13s  %s\n",
			"ACTIVITY", "RUNS", "BEST SCORE", "BEST PKTS", "SEAM ACC", "FIELD ACC", "LAST PLAYED")
		for _, a := range r.Activities {
			fmt.Fprintf(&b, "  %-10s  %4d  %10d  %9d  %-13s  %-13s  %s\n",
				a.ID, a.Runs, a.BestScore, a.BestPackets,
				formatAccuracy(a.SeamAccuracy), formatAccuracy(a.FieldAccuracy),
				formatWhen(a.LastPlayedAt))
		}
	}

	if len(r.Recent) > 0 {
		fmt.Fprintf(&b, "\nRecent practice (showing %d of %d):\n", len(r.Recent), r.TotalRuns)
		fmt.Fprintf(&b, "  %-20s  %-10s  %-10s  %6s  %4s  %-12s  %-12s  %7s  %s\n",
			"WHEN", "ACTIVITY", "TOPIC", "SCORE", "PKTS", "SEAMS", "FIELDS", "TIME", "RESULT")
		for _, run := range r.Recent {
			topic := run.Topic
			if topic == "" {
				if run.PCAP {
					topic = "pcap"
				} else if len(run.Topics) > 0 {
					topic = run.Topics[0]
				} else {
					topic = "—"
				}
			}
			seams := "—"
			if run.SeamAccuracy != nil {
				seams = formatAccuracy(*run.SeamAccuracy)
			}
			fields := "—"
			if run.FieldAccuracy != nil {
				fields = formatAccuracy(*run.FieldAccuracy)
			}
			reason := run.Reason
			if reason == "" {
				reason = "—"
			}
			fmt.Fprintf(&b, "  %-20s  %-10s  %-10s  %6d  %4d  %-12s  %-12s  %7s  %s\n",
				formatWhen(run.CompletedAt), run.Activity, truncate(topic, 10),
				run.Score, run.PacketsCleared, seams, fields,
				formatElapsed(run.ElapsedSeconds), reason)
		}
	}

	if len(r.Notes) > 0 {
		b.WriteString("\nNotes:\n")
		for _, note := range r.Notes {
			fmt.Fprintf(&b, "  ! %s\n", note)
		}
	}

	b.WriteString("\nNote: Arcade results are tracked separately from exercise passes and exam readiness.\n")
	_, err := io.WriteString(w, b.String())
	return err
}

func formatAccuracy(a Accuracy) string {
	if a.Percent == nil || a.Attempts == 0 {
		return "n/a"
	}
	return fmt.Sprintf("%d%% (%d/%d)", *a.Percent, a.Correct, a.Attempts)
}

// formatAccuracyChange shows before → after percentages, or n/a when either
// window has no attempts, so missing data never reads as a change.
func formatAccuracyChange(before, after Accuracy) string {
	if before.Percent == nil || after.Percent == nil {
		return "n/a"
	}
	return fmt.Sprintf("%d%% → %d%% (%+d pts)", *before.Percent, *after.Percent, *after.Percent-*before.Percent)
}

func formatWhen(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "—"
	}
	t := parseTimestamp(raw)
	if t.IsZero() {
		return truncate(raw, 20)
	}
	return t.UTC().Format("2006-01-02 15:04 UTC")
}

func formatElapsed(secs int64) string {
	if secs <= 0 {
		return "0s"
	}
	d := time.Duration(secs) * time.Second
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

func comboMultiplier(combo int) int {
	mult := 1 + combo/2
	if mult > 12 {
		mult = 12
	}
	return mult
}

func truncate(s string, maxLen int) string {
	r := []rune(s)
	if len(r) <= maxLen {
		return s
	}
	if maxLen <= 1 {
		return string(r[:maxLen])
	}
	return string(r[:maxLen-1]) + "…"
}

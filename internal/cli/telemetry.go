package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"gymctl/internal/agent"
	"gymctl/internal/config"
	"gymctl/internal/scenario"
	"gymctl/internal/telemetry"
)

func recordTelemetryEvent(ev telemetry.Event) {
	gymDir, err := resolveGymDir()
	if err != nil {
		return
	}
	_ = telemetry.Record(gymDir, ev)
}

func recordExerciseTelemetry(ex *scenario.Exercise, kind telemetry.EventKind, failedChecks []string, note string, tier int, durSec int64) {
	if ex == nil {
		return
	}
	recordTelemetryEvent(telemetry.Event{
		Kind:            kind,
		Exercise:        ex.Metadata.Name,
		Track:           ex.Metadata.Track,
		Objective:       ex.Metadata.GXObjective,
		Tags:            ex.Spec.Tags,
		FailedChecks:    failedChecks,
		Note:            note,
		Tier:            tier,
		DurationSeconds: durSec,
		TargetSeconds:   int64(estimatedMinutes(ex.Spec.EstimatedTime)) * 60,
	})
}

func loadTelemetryProfile(track string) (*telemetry.Profile, error) {
	gymDir, err := resolveGymDir()
	if err != nil {
		return nil, err
	}
	f, err := telemetry.Load(gymDir)
	if err != nil {
		return nil, err
	}
	return telemetry.BuildProfile(f.Events, track), nil
}

func newTelemetryCmd() *cobra.Command {
	var outFmt string

	cmd := &cobra.Command{
		Use:   "telemetry [track-or-exam]",
		Short: "Show strong and weak topics tracked from checks, hints, coaching, quizzes, and exams",
		Args:  cobra.RangeArgs(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			track := ""
			if len(args) == 1 {
				track = strings.TrimSpace(args[0])
			}
			prof, err := loadTelemetryProfile(track)
			if err != nil {
				return err
			}

			format := strings.ToLower(strings.TrimSpace(outFmt))
			if isJSONOutput() {
				format = "json"
			}
			switch format {
			case "json":
				return writeJSON(cmd.OutOrStdout(), prof)
			case "markdown", "md":
				renderTelemetryMarkdown(cmd.OutOrStdout(), prof)
				return nil
			default:
				renderTelemetryTable(cmd.OutOrStdout(), prof)
				return nil
			}
		},
	}

	cmd.Flags().StringVar(&outFmt, "output", "table", "Output format: table|json|markdown")
	return cmd
}

func newCheatsheetCmd() *cobra.Command {
	var outPath string
	var rawOnly bool
	var backend string
	var model string

	cmd := &cobra.Command{
		Use:     "cheatsheet <exam-or-track>",
		Aliases: []string{"sheet"},
		Short:   "Generate a targeted open-book exam cheat sheet from your weak telemetry topics",
		Long: `Uses your local learning telemetry (failed checks, coach questions, missed
quizzes, slow/rusty objectives) to generate a concise open-book cheat sheet
focused specifically on what you struggle with — skipping topics you already know cold.

Examples:
  gymctl cheatsheet gx-ia
  gymctl cheatsheet gx-ia --out ~/gx-ia-cheatsheet.md
  gymctl cheatsheet gx-ia --raw`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			target := strings.TrimSpace(args[0])
			prof, err := loadTelemetryProfile(target)
			if err != nil {
				return err
			}
			readiness, _, _ := computeReadinessReport(target, false)

			var content string
			if rawOnly {
				var b strings.Builder
				renderTelemetryMarkdown(&b, prof)
				content = b.String()
			} else {
				gymDir, _ := resolveGymDir()
				cfg, _ := config.Load(gymDir)
				backendPref := "auto"
				modelPref := ""
				var customCmd []string
				if cfg != nil {
					backendPref = cfg.Agent.Backend
					modelPref = cfg.Agent.Model
					customCmd = cfg.Agent.CustomCommand
				}
				if strings.TrimSpace(backend) != "" {
					backendPref = backend
				}
				if strings.TrimSpace(model) != "" {
					modelPref = model
				}

				sysPrompt, userPrompt := agent.BuildCheatsheetPrompts(target, prof, readiness)
				exePath, _ := os.Executable()

				var buf strings.Builder
				out := cmd.OutOrStdout()
				if outPath == "" {
					ColorDim.Fprintf(out, "Synthesizing targeted cheat sheet for %s from %d telemetry event(s)...\n\n", target, prof.TotalEvents)
				}
				reply, runErr := agent.Run(ctx, agent.RunRequest{
					Backend:       backendPref,
					Model:         modelPref,
					CustomCommand: customCmd,
					GymctlBin:     exePath,
					TasksDir:      tasksDir,
					SystemPrompt:  sysPrompt,
					UserPrompt:    userPrompt,
					OnChunk: func(chunk string) {
						buf.WriteString(chunk)
						if outPath == "" {
							fmt.Fprint(out, chunk)
						}
					},
				})
				if runErr != nil {
					return fmt.Errorf("generate cheatsheet: %w (tip: use --raw for a non-AI telemetry export)", runErr)
				}
				content = strings.TrimSpace(reply)
				if content == "" {
					content = strings.TrimSpace(buf.String())
				}
				if outPath == "" {
					fmt.Fprintln(out)
					return nil
				}
			}

			if outPath != "" {
				dest := outPath
				if strings.HasPrefix(dest, "~/") {
					if home, err := os.UserHomeDir(); err == nil {
						dest = filepath.Join(home, strings.TrimPrefix(dest, "~/"))
					}
				}
				if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
					return err
				}
				if err := os.WriteFile(dest, []byte(content+"\n"), 0o644); err != nil {
					return err
				}
				ColorSuccess.Fprintf(cmd.OutOrStdout(), "Cheat sheet written to %s\n", dest)
				return nil
			}
			fmt.Fprintln(cmd.OutOrStdout(), content)
			return nil
		},
	}

	cmd.Flags().StringVar(&outPath, "out", "", "Write cheat sheet Markdown to file path")
	cmd.Flags().BoolVar(&rawOnly, "raw", false, "Emit structured telemetry Markdown without calling an AI agent")
	cmd.Flags().StringVar(&backend, "agent", "", "Override AI backend (claude|gemini|claude-acp|codex-acp|codex|auto)")
	cmd.Flags().StringVar(&model, "model", "", "Override AI model")
	return cmd
}

func renderTelemetryTable(out io.Writer, p *telemetry.Profile) {
	scope := "All Tracks"
	if p.Track != "" {
		scope = strings.ToUpper(p.Track)
	}
	ColorHeader.Fprintf(out, "Learning Telemetry — %s (%d events)\n\n", scope, p.TotalEvents)
	if p.TotalEvents == 0 {
		ColorDim.Fprintln(out, "No telemetry recorded yet. Run drills, checks, coaching, or `gymctl quiz` to build your profile.")
		return
	}

	renderGroup := func(title string, items []telemetry.TopicStats) {
		if len(items) == 0 {
			return
		}
		ColorBold.Fprintln(out, title)
		for _, t := range items {
			extra := ""
			if len(t.FailedChecks) > 0 {
				short := make([]string, 0, len(t.FailedChecks))
				for _, fc := range t.FailedChecks {
					if idx := strings.Index(fc, " ("); idx > 0 {
						fc = fc[:idx]
					}
					short = append(short, fc)
				}
				extra = "  failed: " + strings.Join(short, ", ")
			}
			fmt.Fprintf(out, "  %-24s [%s] %3d%%  (pass:%d fail:%d hint:%d coach:%d)%s\n",
				truncateLabel(t.Topic, 24), t.Kind, t.Score, t.Passes, t.Fails, t.HintsUsed, t.CoachTurns, extra)
		}
		fmt.Fprintln(out)
	}

	renderGroup("Weak Topics (high cheat-sheet priority):", p.WeakTopics)
	renderGroup("Developing Topics:", p.DevelopingTopics)
	renderGroup("Strong Topics (skip on cheat sheet):", p.StrongTopics)

	if len(p.RecentCoachTopics) > 0 {
		ColorBold.Fprintln(out, "Recent Coaching Questions:")
		for _, q := range p.RecentCoachTopics {
			fmt.Fprintf(out, "  • %s\n", q)
		}
		fmt.Fprintln(out)
	}
	target := p.Track
	if target == "" {
		target = "gx-ia"
	}
	ColorDim.Fprintf(out, "Build a targeted cheat sheet: gymctl cheatsheet %s --out ~/cheatsheet-%s.md\n", target, target)
}

func renderTelemetryMarkdown(out io.Writer, p *telemetry.Profile) {
	scope := "All Tracks"
	if p.Track != "" {
		scope = strings.ToUpper(p.Track)
	}
	fmt.Fprintf(out, "# Learning Telemetry — %s\n\n", scope)
	fmt.Fprintf(out, "Total recorded signals: **%d**\n\n", p.TotalEvents)

	writeSection := func(heading string, items []telemetry.TopicStats) {
		fmt.Fprintf(out, "## %s\n\n", heading)
		if len(items) == 0 {
			fmt.Fprint(out, "_None recorded._\n\n")
			return
		}
		fmt.Fprintln(out, "| Topic | Kind | Score | Pass | Fail | Hints | Coach | Failed Checks |")
		fmt.Fprintln(out, "|---|---|---:|---:|---:|---:|---:|---|")
		for _, t := range items {
			fmt.Fprintf(out, "| `%s` | %s | %d%% | %d | %d | %d | %d | %s |\n",
				t.Topic, t.Kind, t.Score, t.Passes, t.Fails, t.HintsUsed, t.CoachTurns, strings.Join(t.FailedChecks, ", "))
		}
		fmt.Fprintln(out)
	}

	writeSection("Weak Topics (Cheat-Sheet Priority)", p.WeakTopics)
	writeSection("Developing Topics", p.DevelopingTopics)
	writeSection("Strong Topics (Already Solid)", p.StrongTopics)

	if len(p.RecentCoachTopics) > 0 {
		fmt.Fprint(out, "## Recent Questions Asked to Coach\n\n")
		for _, q := range p.RecentCoachTopics {
			fmt.Fprintf(out, "- %s\n", q)
		}
		fmt.Fprintln(out)
	}
}

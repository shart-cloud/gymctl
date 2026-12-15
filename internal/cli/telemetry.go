package cli

import (
	"context"
	"fmt"
	"html"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"sigs.k8s.io/yaml"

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
	cmd.AddCommand(
		newTelemetrySeedCmd(),
		newTelemetryClearBaselineCmd(),
	)
	return cmd
}

type baselineFileSpec struct {
	Track   string                    `yaml:"track" json:"track"`
	Source  string                    `yaml:"source" json:"source"`
	Ratings []telemetry.BaselineEntry `yaml:"ratings" json:"ratings"`
}

func newTelemetrySeedCmd() *cobra.Command {
	var topics []string
	var domains []string
	var filePath string
	var source string

	cmd := &cobra.Command{
		Use:   "seed <track-or-exam>",
		Short: "Seed baseline strong/weak topics locally from an exam score report (stored only in ~/.gym/telemetry.yaml)",
		Long: `Imports baseline topic or domain star ratings into your local ~/.gym/telemetry.yaml
so adaptive drills, readiness ranking, and open-book cheat sheets immediately target your weak areas.
Re-running with the same --source replaces previous baseline entries for that source idempotently.

Examples:
  gymctl telemetry seed gx-ia --source gcia --topic ipv6=1/5 --topic silk=2/5 --topic tcpdump=5/5
  gymctl telemetry seed gx-ia --file ~/gcia-baseline.yaml`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			track := strings.ToLower(strings.TrimSpace(args[0]))
			var entries []telemetry.BaselineEntry

			if strings.TrimSpace(filePath) != "" {
				data, err := os.ReadFile(filePath)
				if err != nil {
					return fmt.Errorf("read baseline file: %w", err)
				}
				var spec baselineFileSpec
				if err := yaml.Unmarshal(data, &spec); err != nil {
					return fmt.Errorf("parse baseline file: %w", err)
				}
				if source == "" && spec.Source != "" {
					source = spec.Source
				}
				entries = append(entries, spec.Ratings...)
			}

			for _, raw := range topics {
				entry, err := parseBaselineFlag(raw, false)
				if err != nil {
					return err
				}
				entries = append(entries, entry)
			}
			for _, raw := range domains {
				entry, err := parseBaselineFlag(raw, true)
				if err != nil {
					return err
				}
				entries = append(entries, entry)
			}

			if len(entries) == 0 {
				return fmt.Errorf("provide at least one --topic, --domain, or --file baseline entry")
			}
			if strings.TrimSpace(source) == "" {
				source = "baseline"
			}

			gymDir, err := resolveGymDir()
			if err != nil {
				return err
			}
			if err := telemetry.SeedBaseline(gymDir, track, source, entries); err != nil {
				return err
			}

			ColorSuccess.Fprintf(cmd.OutOrStdout(), "Seeded %d baseline rating(s) for %s (source: %s) into %s\n",
				len(entries), strings.ToUpper(track), source, filepath.Join(gymDir, telemetry.Filename))
			prof, err := loadTelemetryProfile(track)
			if err == nil {
				fmt.Fprintln(cmd.OutOrStdout())
				renderTelemetryTable(cmd.OutOrStdout(), prof)
			}
			return nil
		},
	}

	cmd.Flags().StringArrayVar(&topics, "topic", nil, "Topic rating as name=stars[/max] (e.g. ipv6=1/5, repeatable)")
	cmd.Flags().StringArrayVar(&domains, "domain", nil, "Domain rating as name=stars[/max] (repeatable)")
	cmd.Flags().StringVar(&filePath, "file", "", "YAML/JSON file containing baseline ratings")
	cmd.Flags().StringVar(&source, "source", "", "Source identifier for idempotent updates (defaults to file's source or 'baseline')")
	return cmd
}

func newTelemetryClearBaselineCmd() *cobra.Command {
	var source string
	cmd := &cobra.Command{
		Use:   "clear-baseline [track-or-exam]",
		Short: "Remove seeded baseline entries while preserving all real practice telemetry",
		Args:  cobra.RangeArgs(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			track := ""
			if len(args) == 1 {
				track = strings.TrimSpace(args[0])
			}
			gymDir, err := resolveGymDir()
			if err != nil {
				return err
			}
			removed, err := telemetry.ClearBaseline(gymDir, track, source)
			if err != nil {
				return err
			}
			ColorInfo.Fprintf(cmd.OutOrStdout(), "Removed %d baseline telemetry event(s).\n", removed)
			return nil
		},
	}
	cmd.Flags().StringVar(&source, "source", "", "Only remove baseline events from this source")
	return cmd
}

func parseBaselineFlag(raw string, isDomain bool) (telemetry.BaselineEntry, error) {
	parts := strings.SplitN(strings.TrimSpace(raw), "=", 2)
	if len(parts) != 2 {
		return telemetry.BaselineEntry{}, fmt.Errorf("invalid rating %q (expected name=score or name=score/max)", raw)
	}
	name := strings.TrimSpace(parts[0])
	scorePart := strings.TrimSpace(parts[1])
	if name == "" || scorePart == "" {
		return telemetry.BaselineEntry{}, fmt.Errorf("invalid rating %q", raw)
	}
	rating := 0
	maxR := 5
	if slash := strings.SplitN(scorePart, "/", 2); len(slash) == 2 {
		r, err1 := strconv.Atoi(strings.TrimSpace(slash[0]))
		m, err2 := strconv.Atoi(strings.TrimSpace(slash[1]))
		if err1 != nil || err2 != nil || m <= 0 {
			return telemetry.BaselineEntry{}, fmt.Errorf("invalid score %q in %q", scorePart, raw)
		}
		rating, maxR = r, m
	} else {
		r, err := strconv.Atoi(scorePart)
		if err != nil {
			return telemetry.BaselineEntry{}, fmt.Errorf("invalid score %q in %q", scorePart, raw)
		}
		rating = r
	}
	entry := telemetry.BaselineEntry{
		Topic:     name,
		Rating:    rating,
		MaxRating: maxR,
	}
	if isDomain {
		entry.Domain = name
	} else {
		entry.Tags = []string{strings.ToLower(name)}
	}
	return entry, nil
}

func newCheatsheetCmd() *cobra.Command {
	var outPath string
	var format string
	var rawOnly bool
	var backend string
	var model string

	cmd := &cobra.Command{
		Use:     "cheatsheet <exam-or-track>",
		Aliases: []string{"sheet"},
		Short:   "Generate a targeted open-book exam cheat sheet from your weak telemetry topics",
		Long: `Uses your local learning telemetry (failed checks, coach questions, missed
quizzes, slow/rusty objectives, and seeded exam baselines) to generate a concise
open-book cheat sheet focused specifically on what you struggle with — skipping
topics you already know cold.

Examples:
  gymctl cheatsheet gx-ia
  gymctl cheatsheet gx-ia --out ~/gx-ia-cheatsheet.md
  gymctl cheatsheet gx-ia --out ~/gx-ia-binder.html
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
				if outPath == "" && strings.ToLower(strings.TrimSpace(format)) != "html" {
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
						if outPath == "" && strings.ToLower(strings.TrimSpace(format)) != "html" {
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
				if outPath == "" && strings.ToLower(strings.TrimSpace(format)) != "html" {
					fmt.Fprintln(out)
					return nil
				}
			}

			outFmt := strings.ToLower(strings.TrimSpace(format))
			if outFmt == "" && strings.HasSuffix(strings.ToLower(outPath), ".html") {
				outFmt = "html"
			}
			if outFmt == "html" {
				content = renderCheatsheetHTML(strings.ToUpper(target)+" Open-Book Cheat Sheet", content)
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

	cmd.Flags().StringVar(&outPath, "out", "", "Write cheat sheet to file path (.md or .html)")
	cmd.Flags().StringVar(&format, "format", "", "Output format: md|html (auto-detected from --out extension)")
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
			var extras []string
			if t.Baseline != "" {
				extras = append(extras, "base:"+t.Baseline)
			}
			if t.AvgSeconds > 0 {
				if t.TargetSeconds > 0 {
					extras = append(extras, fmt.Sprintf("avg:%s/%s", formatSecondsBrief(t.AvgSeconds), formatSecondsBrief(t.TargetSeconds)))
				} else {
					extras = append(extras, "avg:"+formatSecondsBrief(t.AvgSeconds))
				}
			}
			if len(t.FailedChecks) > 0 {
				short := make([]string, 0, len(t.FailedChecks))
				for _, fc := range t.FailedChecks {
					if idx := strings.Index(fc, " ("); idx > 0 {
						fc = fc[:idx]
					}
					short = append(short, fc)
				}
				extras = append(extras, "failed:"+strings.Join(short, ","))
			}
			extraStr := ""
			if len(extras) > 0 {
				extraStr = "  " + strings.Join(extras, " · ")
			}
			fmt.Fprintf(out, "  %-28s [%s] %3d%%  (pass:%d fail:%d hint:%d coach:%d)%s\n",
				truncateLabel(t.Topic, 28), t.Kind, t.Score, t.Passes, t.Fails, t.HintsUsed, t.CoachTurns, extraStr)
		}
		fmt.Fprintln(out)
	}

	renderGroup("Weak Topics (high cheat-sheet priority):", p.WeakTopics)
	renderGroup("Slow Topics (over exam pace):", p.SlowTopics)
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
	writeSection("Slow Topics (Over Exam Pace)", p.SlowTopics)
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

// renderCheatsheetHTML wraps Markdown cheat-sheet text in a compact, print-ready
// self-contained HTML open-book binder with crisp typography and print CSS.
func renderCheatsheetHTML(title, markdown string) string {
	var body strings.Builder
	lines := strings.Split(markdown, "\n")
	inCode := false
	inList := false
	inTable := false

	closeBlocks := func() {
		if inList {
			body.WriteString("</ul>\n")
			inList = false
		}
		if inTable {
			body.WriteString("</tbody></table>\n")
			inTable = false
		}
	}

	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)

		if strings.HasPrefix(trimmed, "```") {
			closeBlocks()
			if !inCode {
				inCode = true
				body.WriteString("<pre><code>")
			} else {
				inCode = false
				body.WriteString("</code></pre>\n")
			}
			continue
		}
		if inCode {
			body.WriteString(html.EscapeString(line) + "\n")
			continue
		}
		if trimmed == "" {
			closeBlocks()
			continue
		}
		if strings.HasPrefix(trimmed, "|") && strings.HasSuffix(trimmed, "|") {
			cells := splitMDTableRow(trimmed)
			if !inTable {
				closeBlocks()
				inTable = true
				body.WriteString("<table><thead><tr>")
				for _, c := range cells {
					body.WriteString("<th>" + renderInlineMD(c) + "</th>")
				}
				body.WriteString("</tr></thead><tbody>\n")
				// Skip separator row if present next.
				if i+1 < len(lines) && isMDTableSep(lines[i+1]) {
					i++
				}
				continue
			}
			if isMDTableSep(trimmed) {
				continue
			}
			body.WriteString("<tr>")
			for _, c := range cells {
				body.WriteString("<td>" + renderInlineMD(c) + "</td>")
			}
			body.WriteString("</tr>\n")
			continue
		}

		if strings.HasPrefix(trimmed, "### ") {
			closeBlocks()
			body.WriteString("<h3>" + renderInlineMD(strings.TrimPrefix(trimmed, "### ")) + "</h3>\n")
			continue
		}
		if strings.HasPrefix(trimmed, "## ") {
			closeBlocks()
			body.WriteString("<h2>" + renderInlineMD(strings.TrimPrefix(trimmed, "## ")) + "</h2>\n")
			continue
		}
		if strings.HasPrefix(trimmed, "# ") {
			closeBlocks()
			body.WriteString("<h1>" + renderInlineMD(strings.TrimPrefix(trimmed, "# ")) + "</h1>\n")
			continue
		}
		if strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") {
			if inTable {
				closeBlocks()
			}
			if !inList {
				inList = true
				body.WriteString("<ul>\n")
			}
			body.WriteString("<li>" + renderInlineMD(strings.TrimSpace(trimmed[2:])) + "</li>\n")
			continue
		}
		closeBlocks()
		body.WriteString("<p>" + renderInlineMD(trimmed) + "</p>\n")
	}
	if inCode {
		body.WriteString("</code></pre>\n")
	}
	closeBlocks()

	return fmt.Sprintf(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<title>%s</title>
<style>
  @page { margin: 0.45in; size: letter; }
  body { font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif; color: #111; background: #fff; font-size: 11px; line-height: 1.38; max-width: 960px; margin: 0 auto; padding: 16px; }
  h1 { font-size: 18px; border-bottom: 2px solid #111; padding-bottom: 4px; margin: 0 0 10px 0; }
  h2 { font-size: 14px; background: #f2f4f8; border-left: 4px solid #2563eb; padding: 4px 8px; margin: 14px 0 6px 0; page-break-after: avoid; }
  h3 { font-size: 12px; margin: 10px 0 4px 0; color: #1e3a8a; page-break-after: avoid; }
  p, ul { margin: 4px 0 6px 0; }
  ul { padding-left: 18px; }
  code { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; background: #f3f4f6; padding: 1px 3px; border-radius: 3px; font-size: 10.5px; }
  pre { background: #0f172a; color: #e2e8f0; padding: 8px 10px; border-radius: 5px; overflow-x: auto; font-size: 10px; line-height: 1.32; page-break-inside: avoid; }
  pre code { background: transparent; color: inherit; padding: 0; }
  table { border-collapse: collapse; width: 100%%; margin: 6px 0 10px 0; font-size: 10.5px; page-break-inside: avoid; }
  th, td { border: 1px solid #cbd5e1; padding: 4px 6px; text-align: left; vertical-align: top; }
  th { background: #e2e8f0; font-weight: 600; }
</style>
</head>
<body>
%s
</body>
</html>`, html.EscapeString(title), body.String())
}

func splitMDTableRow(line string) []string {
	s := strings.Trim(strings.TrimSpace(line), "|")
	parts := strings.Split(s, "|")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		out = append(out, strings.TrimSpace(p))
	}
	return out
}

func isMDTableSep(line string) bool {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "|") {
		return false
	}
	for _, r := range trimmed {
		if r != '|' && r != '-' && r != ':' && r != ' ' {
			return false
		}
	}
	return strings.Contains(trimmed, "-")
}

func renderInlineMD(s string) string {
	esc := html.EscapeString(s)
	// Inline code `...`
	for {
		start := strings.Index(esc, "`")
		if start < 0 {
			break
		}
		end := strings.Index(esc[start+1:], "`")
		if end < 0 {
			break
		}
		esc = esc[:start] + "<code>" + esc[start+1:start+1+end] + "</code>" + esc[start+2+end:]
	}
	// Bold **...**
	for {
		start := strings.Index(esc, "**")
		if start < 0 {
			break
		}
		end := strings.Index(esc[start+2:], "**")
		if end < 0 {
			break
		}
		esc = esc[:start] + "<strong>" + esc[start+2:start+2+end] + "</strong>" + esc[start+4+end:]
	}
	return esc
}

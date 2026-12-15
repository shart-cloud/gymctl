package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	internalexam "gymctl/internal/exam"
	"gymctl/internal/learning"
	"gymctl/internal/mcpserver"
	"gymctl/internal/progress"
	"gymctl/internal/scenario"
	"gymctl/internal/telemetry"
)

// recommendationNow is a package-local clock hook for deterministic testing.
var recommendationNow = nowUTC

type rankedDrill struct {
	Entry          scenario.CatalogEntry
	Domain         string
	EstimatedMin   int
	Readiness      string
	Retrievability float64
	Priority       float64
	Reason         string
}

func newReadinessCmd() *cobra.Command {
	var outFmt string
	var includeScaffold bool

	cmd := &cobra.Command{
		Use:   "readiness <exam-or-track>",
		Short: "Show honest exam readiness, skill decay, domain heatmap, and highest-ROI drills",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			report, _, err := computeReadinessReport(args[0], includeScaffold)
			if err != nil {
				return err
			}

			format := strings.ToLower(strings.TrimSpace(outFmt))
			if isJSONOutput() {
				format = "json"
			}
			switch format {
			case "json":
				return writeJSON(cmd.OutOrStdout(), report)
			case "markdown", "md":
				renderReadinessMarkdown(cmd.OutOrStdout(), report)
				return nil
			default:
				renderReadinessTable(cmd.OutOrStdout(), report)
				return nil
			}
		},
	}

	cmd.Flags().StringVar(&outFmt, "output", "table", "Output format: table|json|markdown")
	cmd.Flags().BoolVar(&includeScaffold, "include-scaffold", false, "Include scaffolded exercises")
	return cmd
}

func readinessInput(target string, includeScaffold bool) (learning.Input, error) {
	entries, err := loadCatalogEntries()
	if err != nil {
		return learning.Input{}, err
	}
	entries = filterScaffoldEntries(entries, includeScaffold)

	progressPath, err := resolveProgressFile()
	if err != nil {
		return learning.Input{}, err
	}
	pf, err := progress.Preview(progressPath)
	if err != nil {
		return learning.Input{}, err
	}

	examsDirs := resolveActiveExamsDirs()
	var examPtr *internalexam.Definition
	if def, hasExam := internalexam.Resolve(target, examsDirs); hasExam {
		examPtr = &def
	}

	scope, ok := learning.ResolveScope(target, entries, examPtr, false)
	if !ok {
		return learning.Input{}, fmt.Errorf("unknown exam or track %q (exams: %s)", target, strings.Join(internalexam.AllIDs(examsDirs), ", "))
	}

	var telProfile *telemetry.Profile
	if prof, err := loadTelemetryProfile(target); err == nil && prof != nil && prof.TotalEvents > 0 {
		telProfile = prof
	}

	return learning.Input{
		Entries:         entries,
		Progress:        pf,
		Telemetry:       telProfile,
		Scope:           scope,
		Now:             recommendationNow(),
		IncludeScaffold: includeScaffold,
	}, nil
}

func computeReadinessReport(target string, includeScaffold bool) (*mcpserver.ReadinessReport, []rankedDrill, error) {
	in, err := readinessInput(target, includeScaffold)
	if err != nil {
		return nil, nil, err
	}
	eval := learning.Evaluate(in)
	domSummaries := make([]mcpserver.DomainReadiness, 0, len(eval.Domains))
	for _, d := range eval.Domains {
		domSummaries = append(domSummaries, mcpserver.DomainReadiness{
			Domain:       d.Domain,
			Ready:        d.Ready,
			Rusty:        d.Rusty,
			Learning:     d.Learning,
			Unseen:       d.Unseen,
			Total:        d.Total,
			ColdPassPct:  d.ColdPassPct,
			ReadinessPct: d.ReadinessPct,
		})
	}

	candidates := make([]rankedDrill, 0, len(eval.Recommendations))
	for _, rec := range eval.Recommendations {
		candidates = append(candidates, rankedDrill{
			Entry:          rec.Entry,
			Domain:         rec.Domain,
			EstimatedMin:   rec.EstimatedMinutes,
			Readiness:      rec.Readiness,
			Retrievability: rec.Retrievability,
			Priority:       rec.Priority,
			Reason:         rec.Reason,
		})
	}

	topN := min(5, len(candidates))
	recs := make([]mcpserver.DrillRecommendation, 0, topN)
	for i := 0; i < topN; i++ {
		c := candidates[i]
		recs = append(recs, mcpserver.DrillRecommendation{
			Exercise:         c.Entry.Exercise.Metadata.Name,
			Title:            c.Entry.Exercise.Metadata.DisplayTitle(),
			Domain:           c.Domain,
			EstimatedMinutes: c.EstimatedMin,
			Readiness:        c.Readiness,
			Reason:           c.Reason,
		})
	}

	report := &mcpserver.ReadinessReport{
		Target:              eval.Target,
		Name:                eval.Name,
		OverallReadinessPct: eval.OverallReadinessPct,
		PassingTargetPct:    eval.PassingTargetPct,
		Verdict:             eval.Verdict,
		Ready:               eval.Ready,
		Rusty:               eval.Rusty,
		Learning:            eval.Learning,
		Unseen:              eval.Unseen,
		Total:               eval.Total,
		Domains:             domSummaries,
		RecommendedNext:     recs,
	}
	return report, candidates, nil
}

func renderReadinessTable(out io.Writer, r *mcpserver.ReadinessReport) {
	ColorHeader.Fprintf(out, "%s — Exam Readiness\n", r.Name)
	fmt.Fprintf(out, "Overall: %d%% (target %d%%)  |  Verdict: %s\n", r.OverallReadinessPct, r.PassingTargetPct, r.Verdict)
	ColorDim.Fprintf(out, "Skills:  %d ready · %d rusty · %d learning · %d unseen (%d total)\n\n",
		r.Ready, r.Rusty, r.Learning, r.Unseen, r.Total)

	ColorBold.Fprintf(out, "%-36s %5s %5s %5s %6s %7s\n", "Domain", "Ready", "Rusty", "Learn", "Unseen", "Score")
	fmt.Fprintln(out, strings.Repeat("─", 70))
	for _, d := range r.Domains {
		fmt.Fprintf(out, "%-36s %5d %5d %5d %6d %6d%%\n",
			truncateLabel(d.Domain, 36), d.Ready, d.Rusty, d.Learning, d.Unseen, d.ReadinessPct)
	}

	if len(r.RecommendedNext) > 0 {
		fmt.Fprintln(out)
		ColorBold.Fprintln(out, "Highest-ROI Next Drills:")
		for i, rec := range r.RecommendedNext {
			fmt.Fprintf(out, "  %d. %-32s (%2dm)  %s\n", i+1, rec.Exercise, rec.EstimatedMinutes, rec.Reason)
		}
		fmt.Fprintln(out)
		ColorDim.Fprintf(out, "Start a targeted session: gymctl drill 20m %s\n", r.Target)
	} else if r.Total > 0 {
		fmt.Fprintln(out)
		ColorDim.Fprintln(out, "No unlocked drills available — remaining exercises are locked pending prerequisites.")
	}
}

func renderReadinessMarkdown(out io.Writer, r *mcpserver.ReadinessReport) {
	fmt.Fprintf(out, "# %s — Readiness Dashboard\n\n", r.Name)
	fmt.Fprintf(out, "**Overall Readiness:** %d%% (target %d%%) — **%s**\n\n", r.OverallReadinessPct, r.PassingTargetPct, r.Verdict)
	fmt.Fprintf(out, "- **Exam-ready:** %d | **Rusty:** %d | **Learning:** %d | **Unseen:** %d | **Total:** %d\n\n",
		r.Ready, r.Rusty, r.Learning, r.Unseen, r.Total)

	fmt.Fprint(out, "## Domain Breakdown\n\n")
	fmt.Fprintln(out, "| Domain | Ready | Rusty | Learning | Unseen | Cold Pass % | Readiness |")
	fmt.Fprintln(out, "|---|---:|---:|---:|---:|---:|---:|")
	for _, d := range r.Domains {
		fmt.Fprintf(out, "| %s | %d | %d | %d | %d | %d%% | %d%% |\n",
			d.Domain, d.Ready, d.Rusty, d.Learning, d.Unseen, d.ColdPassPct, d.ReadinessPct)
	}

	if len(r.RecommendedNext) > 0 {
		fmt.Fprint(out, "\n## Recommended Next Drills\n\n")
		for i, rec := range r.RecommendedNext {
			fmt.Fprintf(out, "%d. `%s` (%dm) — %s\n", i+1, rec.Exercise, rec.EstimatedMinutes, rec.Reason)
		}
	} else if r.Total > 0 {
		fmt.Fprintln(out, "\n_No unlocked drills available — remaining exercises are locked pending prerequisites._")
	}
}

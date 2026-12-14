package cli

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

type drillOptions struct {
	exam            string
	durationMinutes int
	planOnly        bool
	openCockpit     bool
	includeScaffold bool
}

func newDrillCmd() *cobra.Command {
	opts := &drillOptions{}

	cmd := &cobra.Command{
		Use:   "drill [duration] [exam-or-track]",
		Short: "Start an adaptive, time-boxed drill session targeting your highest-ROI skills",
		Long: `Pick and launch the highest-ROI exercises for your available time window,
prioritizing rusty (decaying) skills, assisted/slow solves, and weak exam domains.

Examples:
  gymctl drill 20m gx-ia
  gymctl drill gx-ia 30m --plan
  gymctl drill 25m gx-ia --cockpit`,
		Args: cobra.RangeArgs(0, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDrill(cmd, args, opts)
		},
	}

	cmd.Flags().StringVar(&opts.exam, "exam", "", "Exam or track to target (e.g. gx-ia, gx-cs, cka)")
	cmd.Flags().IntVar(&opts.durationMinutes, "duration-minutes", 0, "Available minutes (default 20)")
	cmd.Flags().BoolVar(&opts.planOnly, "plan", false, "Print the adaptive drill plan without starting")
	cmd.Flags().BoolVar(&opts.openCockpit, "cockpit", false, "Open the top-picked drill directly in `gymctl cockpit`")
	cmd.Flags().BoolVar(&opts.includeScaffold, "include-scaffold", false, "Include scaffolded exercises")
	return cmd
}

func runDrill(cmd *cobra.Command, args []string, opts *drillOptions) error {
	target := strings.TrimSpace(opts.exam)
	budgetMin := opts.durationMinutes

	// Forgiving positional parsing: allow `drill 20m gx-ia` OR `drill gx-ia 20m`.
	for _, raw := range args {
		if mins, ok := parseDrillDuration(raw); ok && budgetMin == 0 {
			budgetMin = mins
			continue
		}
		if target == "" {
			target = strings.TrimSpace(raw)
		}
	}
	if budgetMin <= 0 {
		budgetMin = 20
	}
	if target == "" {
		// Default to the first available track/exam from the active catalog.
		if entries, err := loadCatalogEntries(); err == nil && len(entries) > 0 {
			target = entries[0].Exercise.Metadata.Track
		}
	}
	if target == "" {
		return fmt.Errorf("specify an exam or track (e.g. `gymctl drill 20m gx-ia`)")
	}

	report, ranked, err := computeReadinessReport(target, opts.includeScaffold)
	if err != nil {
		return err
	}
	if len(ranked) == 0 {
		return fmt.Errorf("no exercises available for %q", target)
	}

	// Greedily fit highest-ROI drills into the available time window (always at least 1).
	var plan []rankedDrill
	usedMin := 0
	for _, c := range ranked {
		if len(plan) == 0 || usedMin+c.EstimatedMin <= budgetMin {
			plan = append(plan, c)
			usedMin += c.EstimatedMin
			if usedMin >= budgetMin {
				break
			}
		}
	}

	out := cmd.OutOrStdout()
	ColorHeader.Fprintf(out, "Adaptive Drill Plan — %s (%dm window · readiness %d%%)\n",
		report.Name, budgetMin, report.OverallReadinessPct)
	fmt.Fprintln(out)
	for i, item := range plan {
		fmt.Fprintf(out, "  %d. %-32s (%2dm)  %s\n", i+1, item.Entry.Exercise.Metadata.Name, item.EstimatedMin, item.Reason)
	}
	fmt.Fprintln(out)

	if opts.planOnly {
		ColorDim.Fprintf(out, "Run without --plan to start drill #1 immediately.\n")
		return nil
	}

	first := plan[0]
	if opts.openCockpit {
		cockpitCmd := newCockpitCmd()
		cockpitCmd.SetOut(cmd.OutOrStdout())
		cockpitCmd.SetErr(cmd.ErrOrStderr())
		cockpitCmd.SetIn(cmd.InOrStdin())
		cockpitCmd.SetArgs([]string{first.Entry.Exercise.Metadata.Name})
		return cockpitCmd.ExecuteContext(cmd.Context())
	}

	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}

	ex := first.Entry.Exercise
	ColorInfo.Fprintf(out, "Launching #1: %s (%s)\n\n", ex.Metadata.Name, first.Reason)
	if ex.Spec.Environment.Type == "local" {
		fresh, err := markStarted(ex)
		if err != nil {
			return err
		}
		if err := writeCurrentExercise(ex.Metadata.Name); err != nil {
			return err
		}
		if err := rememberCurrentTasksDirs(); err != nil {
			return err
		}
		workDir, err := prepareLocalWorkspaceWithOptions(ctx, ex, first.Entry.Dir, localWorkspaceOptions{
			Fresh: fresh,
			OnNotice: func(msg string) {
				ColorWarning.Fprintf(out, "⚠ %s\n", msg)
			},
		})
		if err != nil {
			return err
		}
		printExerciseIntro(cmd, ex)
		printWorkspaceFooter(cmd, ex, workDir)
		return enterWorkspace(ctx, ex, workDir)
	}

	startCmd := newStartCmd()
	startCmd.SetOut(cmd.OutOrStdout())
	startCmd.SetErr(cmd.ErrOrStderr())
	startCmd.SetIn(cmd.InOrStdin())
	startCmd.SetArgs([]string{ex.Metadata.Name})
	return startCmd.ExecuteContext(ctx)
}

func parseDrillDuration(raw string) (int, bool) {
	s := strings.TrimSpace(strings.ToLower(raw))
	if s == "" {
		return 0, false
	}
	if d, err := time.ParseDuration(s); err == nil && d >= time.Minute {
		return int(d.Minutes()), true
	}
	if n, err := strconv.Atoi(s); err == nil && n > 0 {
		return n, true
	}
	return 0, false
}

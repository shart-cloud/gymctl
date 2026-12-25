package cli

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"gymctl/internal/config"
	"gymctl/internal/learning"
	"gymctl/internal/practice"
)

type drillOptions struct {
	placement, skip bool
	skill           string
	exam            string
	durationMinutes int
	planOnly        bool
	openCockpit     bool
	includeScaffold bool
	profile         string
	next            bool
	summary         bool
	end             bool
}

func newDrillCmd() *cobra.Command {
	opts := &drillOptions{}

	cmd := &cobra.Command{
		Use:     "practice [duration] [exam-or-track]",
		Aliases: []string{"drill"},
		Short:   "Plan practice around your skills and available time",
		Long: `Pick and launch the highest-ROI exercises for your available time window,
prioritizing rusty (decaying) skills, assisted/slow solves, and weak exam domains.

Examples:
  gymctl practice
  gymctl practice 20m gx-ia
  gymctl practice gx-ia 30m --plan
  gymctl practice 25m gx-ia --cockpit

Starting practice saves a session. Continue it with ` + "`gymctl resume`" + `, move on
after ` + "`gymctl check`" + ` passes with --next, review it with --summary, or stop it
early with --end. A new session is refused while one is unfinished.`,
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
	cmd.Flags().StringVar(&opts.profile, "profile", "", "Use this practice profile for one run (see `gymctl profile list`)")
	cmd.Flags().StringVar(&opts.skill, "skill", "", "Focus practice on one skill from gymctl skills")
	cmd.Flags().BoolVar(&opts.skip, "skip", false, "Move past an unsolved placement exercise without credit")
	cmd.Flags().BoolVar(&opts.next, "next", false, "Advance the session after the current exercise passes `gymctl check`")
	cmd.Flags().BoolVar(&opts.summary, "summary", false, "Summarize the current or most recent practice session")
	cmd.Flags().BoolVar(&opts.end, "end", false, "End the unfinished practice session and summarize it")
	cmd.MarkFlagsMutuallyExclusive("skip", "next", "summary", "end", "plan")
	return cmd
}

func practiceSettings(cmd *cobra.Command, args []string, opts drillOptions) (drillOptions, error) {
	gymDir, err := resolveGymDir()
	if err != nil {
		return opts, err
	}
	// Precedence: explicit flags/args > selected profile > config.yaml > defaults.
	resolved, err := config.ResolvePractice(gymDir, opts.profile)
	if err != nil {
		return opts, err
	}
	prefs := resolved.Practice
	if resolved.Profile != nil {
		opts.profile = resolved.Profile.Name
	}
	opts.exam = strings.TrimSpace(opts.exam)
	for _, raw := range args {
		if mins, ok := parseDrillDuration(raw); ok {
			if opts.durationMinutes != 0 {
				return opts, fmt.Errorf("specify the practice duration only once")
			}
			opts.durationMinutes = mins
		} else if opts.exam == "" {
			opts.exam = strings.TrimSpace(raw)
		} else {
			return opts, fmt.Errorf("unexpected practice argument %q", raw)
		}
	}
	if opts.exam == "" {
		opts.exam = strings.TrimSpace(prefs.Target)
	}
	if opts.durationMinutes == 0 {
		opts.durationMinutes = prefs.Minutes
	}
	if opts.durationMinutes < 0 {
		return opts, fmt.Errorf("practice minutes must be positive")
	}
	if opts.durationMinutes == 0 {
		opts.durationMinutes = 20
	}
	if !cmd.Flags().Changed("cockpit") {
		opts.openCockpit = practiceCockpit(prefs)
	}
	return opts, nil
}

func runDrill(cmd *cobra.Command, args []string, flags *drillOptions) error {
	if err := strictExamLock("practice sessions are"); err != nil {
		return err
	}
	if flags.skip || flags.next || flags.summary || flags.end {
		if flags.skill != "" || len(args) > 0 || flags.exam != "" || flags.durationMinutes != 0 {
			return fmt.Errorf("--next, --summary and --end act on the saved session; drop the duration, target and skill")
		}
		switch {
		case flags.next, flags.skip:
			return runPracticeNext(cmd, *flags)
		case flags.end:
			return runPracticeEnd(cmd, *flags)
		default:
			return runPracticeSummary(cmd)
		}
	}
	opts, err := practiceSettings(cmd, args, *flags)
	if err != nil {
		return err
	}
	target, budgetMin := opts.exam, opts.durationMinutes
	if target == "" {
		if entries, err := loadCatalogEntries(); err == nil {
			target, _ = defaultCatalogTarget(entries)
		}
	}
	if target == "" {
		return fmt.Errorf("specify an exam or track (e.g. `gymctl drill 20m gx-ia`)")
	}

	if !opts.planOnly {
		gymDir, err := resolveGymDir()
		if err != nil {
			return err
		}
		if err := refuseUnfinishedSession(gymDir); err != nil {
			return err
		}
	}

	report, ranked, err := computeReadinessReport(target, opts.includeScaffold)
	if err != nil {
		return err
	}
	if opts.skill != "" {
		skill := strings.ToLower(strings.TrimSpace(opts.skill))
		ranked = slices.DeleteFunc(ranked, func(r rankedDrill) bool { return !slices.Contains(learning.Skills(r.Entry.Exercise), skill) })
		if len(ranked) == 0 {
			return fmt.Errorf("no unlocked exercises for skill %q; see gymctl skills %s", skill, target)
		}
	}
	if len(ranked) == 0 {
		return fmt.Errorf("no unlocked exercises available for %q; run `gymctl next --track %s` to check prerequisites", target, target)
	}

	plan, minimum := learning.FitBudget(ranked, budgetMin, func(d rankedDrill) int { return d.EstimatedMin })
	out := cmd.OutOrStdout()
	if len(plan) == 0 {
		retry := fmt.Sprintf("gymctl practice %dm %s", minimum, target)
		if opts.skill != "" {
			retry += " --skill " + shellQuoteValue(opts.skill)
		}
		if opts.includeScaffold {
			retry += " --include-scaffold"
		}
		if flags.profile != "" {
			retry += " --profile " + flags.profile
		}
		message := fmt.Sprintf("no unlocked exercise fits %dm for %s. The shortest needs %dm. Try %s", budgetMin, target, minimum, retry)
		if opts.planOnly {
			fmt.Fprintln(out, message)
			return nil
		}
		return errors.New(message)
	}
	ColorHeader.Fprintf(out, "Adaptive Drill Plan — %s (%dm window · readiness %d%%)\n",
		report.Name, budgetMin, report.OverallReadinessPct)
	fmt.Fprintln(out)
	for i, item := range plan {
		fmt.Fprintf(out, "  %d. %-32s (%2dm)  %s\n", i+1, item.Entry.Exercise.Metadata.Name, item.EstimatedMin, item.Reason)
	}
	fmt.Fprintln(out)

	if opts.planOnly {
		ColorDim.Fprintf(out, "Run without --plan to start drill #1 immediately.\n")
		if gymDir, err := resolveGymDir(); err == nil {
			if sess, err := practice.Load(gymDir); err == nil {
				ColorDim.Fprintf(out, "Practice session %s is unfinished; `gymctl resume` continues it.\n", sess.ID)
			}
		}
		return nil
	}

	items := make([]practice.Item, 0, len(plan))
	for _, d := range plan {
		items = append(items, practice.Item{
			Exercise:         d.Entry.Exercise.Metadata.Name,
			Domain:           d.Domain,
			EstimatedMinutes: d.EstimatedMin,
			Reason:           d.Reason,
		})
	}
	return startPracticeSession(cmd, opts, target, report.Name, items)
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

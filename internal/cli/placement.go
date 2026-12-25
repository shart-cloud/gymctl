package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"gymctl/internal/exam"
	"gymctl/internal/learning"
	"gymctl/internal/practice"
	"gymctl/internal/scenario"
)

func newPlacementCmd() *cobra.Command {
	opts := drillOptions{placement: true}
	cmd := &cobra.Command{
		Use:   "placement [duration] [exam-or-track]",
		Short: "Sample your skills with up to five hands-on exercises",
		Long: `Try a spread of unlocked exercises within your practice budget.
Use gymctl check, then gymctl practice --next after a pass. To move on
without credit, run gymctl practice --skip. Resume with gymctl resume.
See results with gymctl practice --summary and gymctl skills.`,
		Args: cobra.RangeArgs(0, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			settings, err := practiceSettings(cmd, args, opts)
			if err != nil {
				return err
			}
			return runPlacement(cmd, settings)
		},
	}
	cmd.Flags().BoolVar(&opts.planOnly, "plan", false, "Preview the assessment without starting it")
	cmd.Flags().StringVar(&opts.profile, "profile", "", "Use this practice profile")
	cmd.Flags().BoolVar(&opts.openCockpit, "cockpit", false, "Open exercises in the cockpit")
	return cmd
}

type placementPlan struct {
	Target    string          `json:"target"`
	Minutes   int             `json:"minutes"`
	Estimated int             `json:"estimatedMinutes"`
	Items     []practice.Item `json:"items"`
}

func runPlacement(cmd *cobra.Command, opts drillOptions) error {
	if !opts.planOnly {
		dir, err := resolveGymDir()
		if err != nil {
			return err
		}
		if err := refuseUnfinishedSession(dir); err != nil {
			return err
		}
		if err := strictExamLockAt(dir, "placement is", nowUTC()); err != nil {
			return err
		}
		if _, err := exam.LoadActiveSession(dir); err == nil {
			return fmt.Errorf("finish the active exam before starting placement")
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	target := opts.exam
	if target == "" {
		entries, err := loadCatalogEntries()
		if err != nil {
			return err
		}
		target, _ = defaultCatalogTarget(entries)
		if target == "" {
			return fmt.Errorf("specify an exam or track for placement")
		}
	}
	in, err := readinessInput(target, false)
	if err != nil {
		return err
	}
	eval := learning.Evaluate(in)
	sample := learning.Placement(eval.Recommendations, opts.durationMinutes)
	if len(sample) == 0 {
		shortest := 0
		for _, r := range eval.Recommendations {
			if scenario.NormalizeImplementationStatus(r.Entry.Exercise.Spec.ImplementationStatus) == scenario.ImplementationStatusReady && (shortest == 0 || r.EstimatedMinutes < shortest) {
				shortest = r.EstimatedMinutes
			}
		}
		if shortest > 0 {
			return fmt.Errorf("shortest unlocked exercise needs %dm; try gymctl placement %dm %s", shortest, shortest, target)
		}
		return fmt.Errorf("no unlocked ready exercises for %s", target)
	}
	plan := placementPlan{Target: target, Minutes: opts.durationMinutes}

	for _, r := range sample {
		ex := r.Entry.Exercise
		labels := learning.Skills(ex)
		reason := strings.Join(labels, ", ")
		plan.Items = append(plan.Items, practice.Item{Exercise: ex.Metadata.Name, Domain: r.Domain, EstimatedMinutes: r.EstimatedMinutes, Skills: labels, Reason: reason})
		plan.Estimated += r.EstimatedMinutes
	}
	out := cmd.OutOrStdout()
	if opts.planOnly && isJSONOutput() {
		return writeJSON(out, plan)
	}
	ColorHeader.Fprintf(out, "Placement · %s · %dm of %dm\n", eval.Name, plan.Estimated, plan.Minutes)
	for i, item := range plan.Items {
		fmt.Fprintf(out, "  %d. %-32s %2dm  %s\n", i+1, item.Exercise, item.EstimatedMinutes, strings.Join(item.Skills, ", "))
	}
	if opts.planOnly {
		return nil
	}
	return startPracticeSession(cmd, opts, target, eval.Name, plan.Items)
}

func newSkillsCmd() *cobra.Command {
	var profile string
	cmd := &cobra.Command{
		Use:   "skills [exam-or-track]",
		Short: "Show skill mastery, evidence, and what to practice next",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			target := ""
			if len(args) > 0 {
				target = args[0]
			} else {
				var err error
				target, _, _, err = resolveNextTarget(&nextOptions{profile: profile})
				if err != nil {
					return err
				}
			}
			if len(args) == 0 && profile == "" && !cmd.Flags().Changed("progress-file") {
				_, sess, err := loadActivePractice()
				if err == nil {
					target = sess.Target
					previous := progressFile
					defer func() { progressFile = previous }()
					progressFile = sess.ProgressFile
				} else if !errors.Is(err, practice.ErrNoSession) {
					return err
				}
			}
			in, err := readinessInput(target, false)
			if err != nil {
				return err
			}
			skills := learning.Evaluate(in).Mastery(in)
			if isJSONOutput() {
				return writeJSON(cmd.OutOrStdout(), skills)
			}
			out := cmd.OutOrStdout()
			ColorHeader.Fprintf(out, "Skill mastery · %s\n", in.Scope.Name)
			ColorDim.Fprintln(out, "Mastery requires two current, independent solves on different exercises within their time estimates.")
			fmt.Fprintf(out, "\n  %-24s %-14s %9s %7s  %s\n", "Skill", "Level", "Tried", "Current", "Next exercise")
			for _, s := range skills {
				next := s.Next
				if next != "" {
					next = fmt.Sprintf("%s (%dm)", next, s.NextMinutes)
				}
				fmt.Fprintf(out, "  %-24s %-14s %9s %7d  %s\n", s.Name, s.Level, fmt.Sprintf("%d/%d", s.Attempted, s.Total), s.Current, next)
			}
			if len(skills) == 0 {
				return fmt.Errorf("no ready exercises in this scope")
			}
			printFieldSkills(out, fieldSkills(cmd.Context(), in))
			if plan, err := scopeSkillPlan(in); err == nil {
				printSkillPlan(out, plan, 12)
			}
			fmt.Fprintln(out, "\nUse gymctl placement to sample skills or gymctl practice --skill <name> to focus.")
			return nil
		},
	}
	cmd.Flags().StringVar(&profile, "profile", "", "Use this practice profile's target")
	return cmd
}

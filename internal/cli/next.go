package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"gymctl/internal/config"
	internalexam "gymctl/internal/exam"
	"gymctl/internal/learning"
	"gymctl/internal/pet"
	"gymctl/internal/practice"
	"gymctl/internal/progress"
	"gymctl/internal/telemetry"
	"gymctl/internal/ui"
)

type nextOptions struct {
	track           string
	profile         string
	includeScaffold bool
}

type nextLockedJSON struct {
	Exercise             string   `json:"exercise"`
	Track                string   `json:"track"`
	MissingPrerequisites []string `json:"missingPrerequisites"`
}

type nextResponseJSON struct {
	Action           string           `json:"action"`
	Target           string           `json:"target,omitempty"`
	TargetSource     string           `json:"targetSource,omitempty"`
	Exercise         string           `json:"exercise,omitempty"`
	Title            string           `json:"title,omitempty"`
	Track            string           `json:"track,omitempty"`
	Domain           string           `json:"domain,omitempty"`
	Readiness        string           `json:"readiness,omitempty"`
	EstimatedMinutes int              `json:"estimatedMinutes,omitempty"`
	Priority         float64          `json:"priority,omitempty"`
	Reason           string           `json:"reason,omitempty"`
	Reasons          []string         `json:"reasons,omitempty"`
	Command          string           `json:"command,omitempty"`
	Locked           []nextLockedJSON `json:"locked,omitempty"`
}

func newNextCmd() *cobra.Command {
	opts := &nextOptions{}

	cmd := &cobra.Command{
		Use:   "next",
		Short: "Show your next recommended exercise",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runNext(cmd, opts)
		},
	}

	cmd.Flags().StringVar(&opts.track, "track", "", "Filter by track or exam target")
	cmd.Flags().StringVar(&opts.profile, "profile", "", "Use this practice profile for target selection")
	cmd.Flags().BoolVar(&opts.includeScaffold, "include-scaffold", false, "Include scaffolded exercises")
	return cmd
}

func resolveNextTarget(opts *nextOptions) (target string, strictTrack bool, source string, err error) {
	if explicit := strings.TrimSpace(opts.track); explicit != "" {
		return explicit, true, config.SourceFlag, nil
	}

	gymDir, err := resolveGymDir()
	if err != nil {
		return "", false, "", err
	}
	resolved, err := config.ResolvePractice(gymDir, opts.profile)
	if err != nil {
		return "", false, "", err
	}
	configured := strings.TrimSpace(resolved.Practice.Target)
	if configured == "" {
		return "", false, "", nil
	}
	src := config.SourceConfig
	if resolved.Profile != nil && strings.TrimSpace(resolved.Profile.Practice.Target) != "" {
		src = config.SourceProfile
	}
	return configured, false, src, nil
}

func runNext(cmd *cobra.Command, opts *nextOptions) error {
	if opts.track == "" && opts.profile == "" && !opts.includeScaffold && !cmd.Flags().Changed("progress-file") {
		_, sess, err := loadActivePractice()
		if err == nil {
			return showPracticeNext(cmd, sess)
		}
		if !errors.Is(err, practice.ErrNoSession) {
			return err
		}
	}
	entries, err := loadCatalogEntries()
	if err != nil {
		return HandleCommandError(cmd, err)
	}
	entries = filterScaffoldEntries(entries, opts.includeScaffold)

	progressPath, err := resolveProgressFile()
	if err != nil {
		return err
	}
	pf, err := progress.Load(progressPath)
	if err != nil {
		return err
	}

	target, strictTrack, targetSource, err := resolveNextTarget(opts)
	if err != nil {
		return err
	}

	var examPtr *internalexam.Definition
	if target != "" {
		examsDirs := resolveActiveExamsDirs()
		if def, hasExam := internalexam.Resolve(target, examsDirs); hasExam {
			examPtr = &def
		}
	}

	scope, _ := learning.ResolveScope(target, entries, examPtr, strictTrack)

	var telProfile *telemetry.Profile
	if prof, err := loadTelemetryProfile(scope.Target); err == nil && prof != nil && prof.TotalEvents > 0 {
		telProfile = prof
	}

	decision := learning.RecommendNext(learning.Input{
		Entries:         entries,
		Progress:        pf,
		Telemetry:       telProfile,
		Scope:           scope,
		Now:             recommendationNow(),
		IncludeScaffold: opts.includeScaffold,
	})

	out := cmd.OutOrStdout()
	if isJSONOutput() {
		return writeJSON(out, buildNextJSON(decision, targetSource))
	}

	switch decision.Action {
	case learning.NextActionResume:
		rec := decision.Recommendation
		ex := rec.Entry.Exercise
		fmt.Fprintln(out)
		ColorInfo.Fprintln(out, "  you have an exercise in progress.")
		if rec.Reason != "" {
			ColorDim.Fprintf(out, "  why: %s\n", rec.Reason)
		}
		if targetSource == config.SourceProfile || targetSource == config.SourceConfig {
			ColorDim.Fprintf(out, "  target: %s (%s)\n", decision.TargetName, targetSource)
		}
		fmt.Fprintln(out)
		ui.RenderBrief(out, ex.Spec.Brief, ex.Metadata.DisplayTitle(), ex.Spec.Description)
		fmt.Fprintln(out)
		pet.RenderCLI(out, ex.Spec.JerryDialog, "onStart", ex.Metadata.Name)
		fmt.Fprintln(out)
		ColorDim.Fprintf(out, "  Run: gymctl check %s\n", ex.Metadata.Name)
		fmt.Fprintln(out)
		return nil

	case learning.NextActionStart:
		rec := decision.Recommendation
		ex := rec.Entry.Exercise
		fmt.Fprintln(out)
		ColorInfo.Fprintln(out, "  next up:")
		if rec.Reason != "" {
			ColorDim.Fprintf(out, "  why: %s\n", rec.Reason)
		}
		if targetSource == config.SourceProfile || targetSource == config.SourceConfig {
			ColorDim.Fprintf(out, "  target: %s (%s)\n", decision.TargetName, targetSource)
		}
		fmt.Fprintln(out)
		ui.RenderBrief(out, ex.Spec.Brief, ex.Metadata.DisplayTitle(), ex.Spec.Description)
		fmt.Fprintln(out)
		pet.RenderCLI(out, ex.Spec.JerryDialog, "onStart", ex.Metadata.Name)
		fmt.Fprintln(out)
		ColorDim.Fprintf(out, "  Run: gymctl start %s\n", ex.Metadata.Name)
		fmt.Fprintln(out)
		return nil

	case learning.NextActionAllComplete:
		fmt.Fprintln(out)
		ColorSuccess.Fprintln(out, "  all exercises complete. nice work.")
		ColorDim.Fprintln(out, "  jerry has been reassigned to another team.")
		if decision.Maintenance != nil {
			m := decision.Maintenance
			ColorDim.Fprintf(out, "  Optional review: gymctl start %s (%s)\n", m.Entry.Exercise.Metadata.Name, m.Reason)
		}
		fmt.Fprintln(out)
		return nil

	case learning.NextActionAllLocked:
		fmt.Fprintln(out)
		ColorWarning.Fprintln(out, "  all available exercises are complete.")
		ColorDim.Fprintf(out, "  %d exercise(s) remain locked pending prerequisites.\n", len(decision.Locked))
		fmt.Fprintln(out)
		for _, le := range decision.Locked {
			ex := le.Entry.Exercise
			ColorDim.Fprintf(out, "  ◌ %s  [needs: %s]\n", ex.Metadata.Name, strings.Join(le.MissingPrerequisites, ", "))
		}
		fmt.Fprintln(out)
		return nil

	default:
		fmt.Fprintln(out)
		if target != "" {
			ColorWarning.Fprintf(out, "  no exercises found for %q.\n", target)
		} else {
			ColorWarning.Fprintln(out, "  no exercises available.")
		}
		fmt.Fprintln(out)
		return nil
	}
}

func showPracticeNext(cmd *cobra.Command, sess *practice.Session) error {
	item, err := sess.Current()
	if err != nil {
		return err
	}
	state, err := loadSessionProgress(sess)
	if err != nil {
		return err
	}
	resp := nextResponseJSON{
		Target: sess.Target, TargetSource: "session", Exercise: item.Exercise,
		Domain: item.Domain, EstimatedMinutes: item.EstimatedMinutes,
		Action: "resume", Command: "gymctl resume", Reason: "Practice session in progress",
	}
	if _, passed := practice.Verify(*item, state); passed {
		resp.Action, resp.Command, resp.Reason = "advance", "gymctl practice --next", "Exercise passed"
	}
	if isJSONOutput() {
		return writeJSON(cmd.OutOrStdout(), resp)
	}
	fmt.Fprintf(cmd.OutOrStdout(), "%s (%d/%d): %s\nRun: %s\n", resp.Reason, sess.Cursor+1, len(sess.Items), item.Exercise, resp.Command)
	return nil
}

func buildNextJSON(decision learning.NextDecision, targetSource string) nextResponseJSON {
	resp := nextResponseJSON{
		Action:       string(decision.Action),
		Target:       decision.Target,
		TargetSource: targetSource,
	}
	if decision.Recommendation != nil {
		rec := decision.Recommendation
		ex := rec.Entry.Exercise
		resp.Exercise = ex.Metadata.Name
		resp.Title = ex.Metadata.DisplayTitle()
		resp.Track = ex.Metadata.Track
		resp.Domain = rec.Domain
		resp.Readiness = rec.Readiness
		resp.EstimatedMinutes = rec.EstimatedMinutes
		resp.Priority = rec.Priority
		resp.Reason = rec.Reason
		resp.Reasons = rec.Reasons
		if decision.Action == learning.NextActionResume {
			resp.Command = "gymctl check " + ex.Metadata.Name
		} else {
			resp.Command = "gymctl start " + ex.Metadata.Name
		}
	}
	if len(decision.Locked) > 0 {
		resp.Locked = make([]nextLockedJSON, 0, len(decision.Locked))
		for _, le := range decision.Locked {
			resp.Locked = append(resp.Locked, nextLockedJSON{
				Exercise:             le.Entry.Exercise.Metadata.Name,
				Track:                le.Entry.Exercise.Metadata.Track,
				MissingPrerequisites: le.MissingPrerequisites,
			})
		}
	}
	return resp
}

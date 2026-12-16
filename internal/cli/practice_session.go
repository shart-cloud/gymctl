package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"gymctl/internal/practice"
	"gymctl/internal/progress"
	"gymctl/internal/scenario"
)

// practiceNow is replaceable in tests.
var practiceNow = func() time.Time { return time.Now().UTC() }

// practiceLauncher opens one exercise; tests replace it to avoid starting shells.
var practiceLauncher = launchPracticeExercise

func absProgressPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolve progress file: %w", err)
	}
	return abs, nil
}

// adoptSessionSettings points this process at the session's learner state and
// rejects explicit flags that would silently change it.
func adoptSessionSettings(cmd *cobra.Command, sess *practice.Session, profile string) error {
	if profile != "" && profile != sess.Profile {
		return fmt.Errorf("practice session %s uses profile %q; finish or end it before switching to %q", sess.ID, sess.Profile, profile)
	}
	if f := cmd.Flags().Lookup("progress-file"); f != nil && f.Changed {
		requested, err := absProgressPath(progressFile)
		if err != nil {
			return err
		}
		if requested != sess.ProgressFile {
			return fmt.Errorf("practice session %s records progress in %s, not %s; finish or end it first", sess.ID, sess.ProgressFile, requested)
		}
	}
	progressFile = sess.ProgressFile
	return nil
}

// A separate check or hint invocation must use the same learner file as the
// active practice item. Unrelated exercises retain their usual settings.
func usePracticeProgress(cmd *cobra.Command, exercise string) error {
	dir, err := resolveGymDir()
	if err != nil {
		return err
	}
	sess, err := practice.Load(dir)
	if errors.Is(err, practice.ErrNoSession) {
		return nil
	}
	if err != nil {
		return err
	}
	item, err := sess.Current()
	if err != nil || item.Exercise != exercise {
		return err
	}
	return adoptSessionSettings(cmd, sess, "")
}

func loadActivePractice() (string, *practice.Session, error) {
	gymDir, err := resolveGymDir()
	if err != nil {
		return "", nil, err
	}
	sess, err := practice.Load(gymDir)
	if errors.Is(err, practice.ErrNoSession) {
		return gymDir, nil, fmt.Errorf("%w; start one with `gymctl practice`", err)
	}
	return gymDir, sess, err
}

// refuseUnfinishedSession keeps a new plan from replacing an unfinished one.
func refuseUnfinishedSession(gymDir string) error {
	sess, err := practice.Load(gymDir)
	if errors.Is(err, practice.ErrNoSession) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%w; fix or remove %s before starting a new session", err, practice.ActivePath(gymDir))
	}
	item, _ := sess.Current()
	name := ""
	if item != nil {
		name = item.Exercise
	}
	return fmt.Errorf("practice session %s is unfinished (%d/%d: %s); continue it with `gymctl resume` or end it with `gymctl practice --end`",
		sess.ID, sess.Cursor+1, len(sess.Items), name)
}

func startPracticeSession(cmd *cobra.Command, opts drillOptions, target, targetName string, items []practice.Item) error {
	gymDir, err := resolveGymDir()
	if err != nil {
		return err
	}
	if err := refuseUnfinishedSession(gymDir); err != nil {
		return err
	}
	path, err := resolveProgressFile()
	if err != nil {
		return err
	}
	path, err = absProgressPath(path)
	if err != nil {
		return err
	}
	sess, err := practice.New(practice.Options{
		Target:          target,
		TargetName:      targetName,
		Minutes:         opts.durationMinutes,
		Profile:         opts.profile,
		ProgressFile:    path,
		Cockpit:         opts.openCockpit,
		IncludeScaffold: opts.includeScaffold,
	}, items, practiceNow())
	if err != nil {
		return err
	}
	sess.Placement = opts.placement
	progressFile = path
	return openCurrentItem(cmd, gymDir, sess, sess.Cockpit)
}

// openCurrentItem stamps and saves the cursor before handing the terminal to
// the exercise, so an interrupted launch is still resumable.
func openCurrentItem(cmd *cobra.Command, gymDir string, sess *practice.Session, cockpit bool) error {
	item, err := sess.Current()
	if err != nil {
		return err
	}
	entries, err := loadCatalogEntries()
	if err != nil {
		return err
	}
	entry, found := scenario.FindByName(entries, item.Exercise)
	if !found {
		return fmt.Errorf("exercise %s from practice session %s is not in the catalog; check --tasks-dir or run `gymctl practice --end`", item.Exercise, sess.ID)
	}
	// The cockpit bypasses start. Open a fresh attempt for a previously
	// completed exercise only on first launch, never on resume.
	fresh := false
	if cockpit && item.LaunchedAt == "" {
		fresh, err = markStarted(entry.Exercise)
		if err != nil {
			return fmt.Errorf("start cockpit practice: %w", err)
		}
	}
	if err := sess.MarkLaunched(practiceNow()); err != nil {
		return err
	}
	if err := practice.Save(gymDir, sess); err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	label := "Practice"
	if sess.Placement {
		label = "Placement"
	}
	ColorInfo.Fprintf(out, "%s %d/%d: %s", label, sess.Cursor+1, len(sess.Items), item.Exercise)
	if item.Reason != "" {
		ColorInfo.Fprintf(out, " (%s)", item.Reason)
	}
	fmt.Fprintln(out)
	if sess.Placement {
		ColorDim.Fprintln(out, "Try independently first. Use gymctl practice --skip to move on without credit.")
	}
	ColorDim.Fprintf(out, "After `gymctl check` passes, run `gymctl practice --next`. Come back later with `gymctl resume`.\n\n")
	return practiceLauncher(cmd, entry, sess.Profile, cockpit, localWorkspaceOptions{Entries: entries, Fresh: fresh && entry.Exercise.Spec.Adaptive})
}

func launchPracticeExercise(cmd *cobra.Command, entry *scenario.CatalogEntry, profile string, cockpit bool, opts localWorkspaceOptions) error {
	ex := entry.Exercise
	if cockpit {
		cockpitCmd := cockpitCmdForAttempt(opts.Fresh)
		cockpitCmd.SetOut(cmd.OutOrStdout())
		cockpitCmd.SetErr(cmd.ErrOrStderr())
		cockpitCmd.SetIn(cmd.InOrStdin())
		cockpitArgs := []string{ex.Metadata.Name}
		if profile != "" {
			cockpitArgs = append(cockpitArgs, "--profile", profile)
		}
		cockpitCmd.SetArgs(cockpitArgs)
		return cockpitCmd.ExecuteContext(cmd.Context())
	}

	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	if ex.Spec.Environment.Type == "local" {
		out := cmd.OutOrStdout()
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
		opts.Fresh = fresh
		opts.OnNotice = func(msg string) {
			ColorWarning.Fprintf(out, "⚠ %s\n", msg)
		}
		workDir, err := prepareLocalWorkspaceWithOptions(ctx, ex, entry.Dir, opts)
		if err != nil {
			return err
		}
		printExerciseIntro(cmd, ex, ex.Spec.Description)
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

func loadSessionProgress(sess *practice.Session) (*progress.File, error) {
	file, err := progress.Load(sess.ProgressFile)
	if err != nil {
		return nil, fmt.Errorf("read learner state for practice session: %w", err)
	}
	return file, nil
}

func runPracticeNext(cmd *cobra.Command, opts drillOptions) error {
	gymDir, sess, err := loadActivePractice()
	if err != nil {
		return err
	}
	if err := adoptSessionSettings(cmd, sess, opts.profile); err != nil {
		return err
	}
	file, err := loadSessionProgress(sess)
	if err != nil {
		return err
	}
	advance := practice.Advance
	if opts.skip {
		advance = practice.Skip
	}
	finished, err := advance(sess, file, practiceNow())
	if err != nil {
		return err
	}
	if finished {
		if err := practice.Save(gymDir, sess); err != nil {
			return err
		}
		return renderPracticeSummary(cmd.OutOrStdout(), practice.Summarize(sess, file))
	}
	cockpit := sess.Cockpit
	if cmd.Flags().Changed("cockpit") {
		cockpit = opts.openCockpit
	}
	return openCurrentItem(cmd, gymDir, sess, cockpit)
}

func runPracticeEnd(cmd *cobra.Command, opts drillOptions) error {
	gymDir, sess, err := loadActivePractice()
	if err != nil {
		return err
	}
	if err := adoptSessionSettings(cmd, sess, opts.profile); err != nil {
		return err
	}
	file, err := loadSessionProgress(sess)
	if err != nil {
		return err
	}
	if err := sess.End(practiceNow()); err != nil {
		return err
	}
	if err := practice.Save(gymDir, sess); err != nil {
		return err
	}
	return renderPracticeSummary(cmd.OutOrStdout(), practice.Summarize(sess, file))
}

func runPracticeSummary(cmd *cobra.Command) error {
	gymDir, err := resolveGymDir()
	if err != nil {
		return err
	}
	sess, err := practice.Load(gymDir)
	if errors.Is(err, practice.ErrNoSession) {
		sess, err = practice.LatestHistory(gymDir)
	}
	if errors.Is(err, practice.ErrNoSession) {
		return fmt.Errorf("%w; start one with `gymctl practice`", err)
	}
	if err != nil {
		return err
	}
	file, err := loadSessionProgress(sess)
	if err != nil {
		return err
	}
	return renderPracticeSummary(cmd.OutOrStdout(), practice.Summarize(sess, file))
}

func renderPracticeSummary(out io.Writer, sum practice.Summary) error {
	if isJSONOutput() {
		return writeJSON(out, sum)
	}
	name := sum.TargetName
	if name == "" {
		name = sum.Target
	}
	label := "Practice"
	if sum.Placement {
		label = "Placement"
	}
	ColorHeader.Fprintf(out, "%s %s — %s (%s)\n", label, sum.ID, name, sum.Status)
	fmt.Fprintf(out, "  Passed %d/%d · cold solves %d · solve time %s · planned %dm\n",
		sum.Passed, sum.Total, sum.ColdSolves, formatDuration(time.Duration(sum.ActiveSeconds)*time.Second), sum.PlannedMinutes)
	if sum.Profile != "" {
		fmt.Fprintf(out, "  Profile: %s\n", sum.Profile)
	}
	fmt.Fprintf(out, "  Learner state: %s\n\n", sum.ProgressFile)
	for i, item := range sum.Items {
		marker := "  "
		if sum.Status == practice.StatusActive && i == sum.Cursor {
			marker = "→ "
		}
		detail := ""
		if item.State == practice.ResultPassed {
			detail = formatDuration(time.Duration(item.DurationSeconds) * time.Second)
			if sum.Placement {
				detail += " " + item.Evidence
			} else if item.ColdSolve {
				detail += " cold"
			} else if item.HintsUsed > 0 {
				detail += fmt.Sprintf(" %d hint(s)", item.HintsUsed)
			}
		}
		if sum.Placement {
			detail += "  " + strings.Join(item.Skills, ", ")
		}
		fmt.Fprintf(out, "%s%d. %-32s %-8s %s\n", marker, i+1, item.Exercise, item.State, detail)
	}
	fmt.Fprintln(out)
	switch {
	case sum.Placement && sum.Status != practice.StatusActive:
		fmt.Fprintf(out, "%d of %d exercises solved independently on pace.\n", sum.OnPace, sum.Total)
		if sum.Focus != "" {
			fmt.Fprintf(out, "Practice next: gymctl practice %dm %s --skill %s --progress-file %s\n", sum.PlannedMinutes, sum.Target, shellQuoteValue(sum.Focus), shellQuoteValue(sum.ProgressFile))
		}
		fmt.Fprintf(out, "See your skill evidence: gymctl skills %s --progress-file %s\n", sum.Target, shellQuoteValue(sum.ProgressFile))
	case sum.Status != practice.StatusActive:
		ColorDim.Fprintln(out, "Session closed. Start another with `gymctl practice`.")
	case sum.CurrentVerified:
		ColorDim.Fprintln(out, "Current exercise is verified: `gymctl practice --next` moves on.")
	default:
		ColorDim.Fprintf(out, "About %dm left. `gymctl resume` reopens %s.\n", sum.RemainingMinutes, sum.NextExercise)
	}
	return nil
}

package cli

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/spf13/cobra"
	"golang.org/x/term"

	"gymctl/internal/checks"
	"gymctl/internal/pet"
	"gymctl/internal/scenario"
)

type watchOptions struct {
	verbose  bool
	interval time.Duration
}

func newWatchCmd() *cobra.Command {
	opts := &watchOptions{}
	cmd := &cobra.Command{
		Use:   "watch [exercise-name]",
		Short: "Re-run checks automatically on file changes or a poll interval",
		Args:  cobra.RangeArgs(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			defer RecoverFromPanic(cmd)

			name := ""
			if len(args) == 1 {
				name = args[0]
			} else {
				current, err := loadCurrentExercise()
				if err != nil {
					return WrapErrorWithHint(
						fmt.Errorf("no exercise specified and no current exercise set"),
						"Start an exercise first or specify one",
						"gymctl start <exercise-name>",
					)
				}
				name = current
			}

			entries, err := loadCatalogEntries()
			if err != nil {
				return err
			}
			entry, found := scenario.FindByName(entries, name)
			if !found {
				return fmt.Errorf("exercise not found: %s", name)
			}

			baseCtx := cmd.Context()
			if baseCtx == nil {
				baseCtx = context.Background()
			}
			if err := usePracticeProgress(cmd, name); err != nil {
				return err
			}
			// Watching is a stream of verdicts, which a strict exam withholds.
			if err := strictExamLock("live checking with `gymctl watch` is"); err != nil {
				return err
			}
			ctx, cancel := signal.NotifyContext(baseCtx, os.Interrupt, syscall.SIGTERM)
			defer cancel()

			switch entry.Exercise.Spec.Environment.Type {
			case "docker":
				workDir, err := resolveWorkDir(entry.Exercise.Metadata.Name)
				if err != nil {
					return err
				}
				return watchDocker(ctx, cmd, entry, workDir, opts)
			case "local":
				// Answers are written in the drill workspace; checks read the
				// task's answer keys, so they run from the task directory.
				workDir, err := resolveWorkDir(entry.Exercise.Metadata.Name)
				if err != nil {
					return err
				}
				if err := os.MkdirAll(workDir, 0o755); err != nil {
					return err
				}
				return watchDocker(ctx, cmd, entry, workDir, opts)
			default:
				return watchKubernetes(ctx, cmd, entry, opts)
			}
		},
	}

	cmd.Flags().BoolVar(&opts.verbose, "verbose", false, "Show check details")
	cmd.Flags().DurationVar(&opts.interval, "interval", 5*time.Second, "Poll interval for Kubernetes exercises")

	return cmd
}

func watchDocker(ctx context.Context, cmd *cobra.Command, entry *scenario.CatalogEntry, watchDir string, opts *watchOptions) error {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return fmt.Errorf("create file watcher: %w", err)
	}
	defer func() { _ = watcher.Close() }()

	// Add watchDir and all existing subdirectories (fsnotify doesn't recurse automatically)
	if err := addDirRecursive(watcher, watchDir); err != nil {
		return fmt.Errorf("watch directory %s: %w", watchDir, err)
	}

	// Quiz answers are edited in the task directory, outside the workspace.
	if _, err := os.Stat(filepath.Join(entry.Dir, "checks.yaml")); err == nil && entry.Dir != watchDir {
		if err := watcher.Add(entry.Dir); err != nil {
			return fmt.Errorf("watch quiz: %w", err)
		}
	}
	// Run initial check before waiting for events
	prevPassCount := -1
	done, prevPassCount, err := runChecksAndRender(ctx, cmd, entry, watchDir, opts, prevPassCount)
	if done || err != nil {
		return err
	}

	// timerCh receives a signal after the debounce delay
	timerCh := make(chan struct{}, 1)
	var debounceTimer *time.Timer

	for {
		select {
		case event, ok := <-watcher.Events:
			if !ok {
				return nil
			}
			if event.Has(fsnotify.Create) || event.Has(fsnotify.Write) || event.Has(fsnotify.Rename) {
				// If a new directory was created, watch it too
				if event.Has(fsnotify.Create) {
					if fi, err := os.Stat(event.Name); err == nil && fi.IsDir() {
						_ = addDirRecursive(watcher, event.Name)
					}
				}
				if debounceTimer != nil {
					debounceTimer.Stop()
				}
				debounceTimer = time.AfterFunc(500*time.Millisecond, func() {
					if ctx.Err() != nil {
						return
					}
					select {
					case timerCh <- struct{}{}:
					default:
					}
				})
			}
		case _, ok := <-watcher.Errors:
			if !ok {
				return nil
			}
			ColorDim.Fprintln(cmd.OutOrStdout(), "  watcher error")
		case <-timerCh:
			var done bool
			done, prevPassCount, err = runChecksAndRender(ctx, cmd, entry, watchDir, opts, prevPassCount)
			if done || err != nil {
				return err
			}
		case <-ctx.Done():
			return nil
		}
	}
}

func watchKubernetes(ctx context.Context, cmd *cobra.Command, entry *scenario.CatalogEntry, opts *watchOptions) error {
	// Run initial check
	prevPassCount := -1
	done, prevPassCount, err := runChecksAndRender(ctx, cmd, entry, "", opts, prevPassCount)
	if done || err != nil {
		return err
	}

	ticker := time.NewTicker(opts.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			var done bool
			done, prevPassCount, err = runChecksAndRender(ctx, cmd, entry, "", opts, prevPassCount)
			if done || err != nil {
				return err
			}
		case <-ctx.Done():
			return nil
		}
	}
}

func runChecksAndRender(ctx context.Context, cmd *cobra.Command, entry *scenario.CatalogEntry, watchDir string, opts *watchOptions, prevPassCount int) (bool, int, error) {
	report, err := evaluateExercise(ctx, entry.Exercise, entry.Dir)
	if ctx.Err() != nil {
		return true, 0, nil
	}
	if err != nil {
		return false, 0, err
	}
	passedCount := report.PassedCount
	out := cmd.OutOrStdout()
	clearScreen(out)
	renderWatchFrame(out, entry, report, time.Now(), watchDir, opts)

	if passedCount > prevPassCount && !report.AllPassed() && prevPassCount >= 0 {
		pet.RenderCLI(out, entry.Exercise.Spec.JerryDialog, "onCheckPass", entry.Exercise.Metadata.Name)
		fmt.Fprintln(out)
	}

	if report.AllPassed() {
		completion, err := finishCheck(entry.Exercise, report, 0, nil)
		if err != nil {
			return false, passedCount, err
		}
		if completion.exam {
			ColorSuccess.Fprintln(out, "Checks passed. Submit the exam to record your result.")
			return true, passedCount, nil
		}
		pet.RenderCLI(out, entry.Exercise.Spec.JerryDialog, "onComplete", entry.Exercise.Metadata.Name)
		fmt.Fprintln(out)
		ColorSuccess.Fprintln(out, "Exercise complete!")
		printSuccessMessage(out, entry.Exercise.Spec.SuccessMessage)
		fmt.Fprint(out, completion.debrief.text())
		cleanupConfig := &CleanupConfig{
			AutoClean:       false,
			SkipClean:       false,
			CleanImages:     true,
			CleanContainers: true,
			CleanVolumes:    true,
			Exercise:        entry.Exercise.Metadata.Name,
		}
		_ = CleanupHook(cmd, entry.Exercise, cleanupConfig) // reports its own failures
		return true, passedCount, nil
	}
	return false, passedCount, nil
}

func renderWatchFrame(w io.Writer, entry *scenario.CatalogEntry, report checks.Report, lastChecked time.Time, watchDir string, opts *watchOptions) {
	ColorHeader.Fprintf(w, "WATCH · %s\n", entry.Exercise.Metadata.Title)

	statusLine := fmt.Sprintf("Last checked: %s", lastChecked.Format("15:04:05"))
	if watchDir != "" {
		statusLine += fmt.Sprintf("  ·  watching %s", watchDir)
	}
	ColorDim.Fprintln(w, statusLine)
	fmt.Fprintln(w)

	fmt.Fprintln(w, ProgressBar(report.PassedCount, len(report.Results), 20))
	fmt.Fprintln(w)
	for _, r := range report.Results {
		fmt.Fprintf(w, "  %s\n", watchResultLine(r, opts.verbose))
	}
	fmt.Fprintln(w)

	if !report.AllPassed() && report.OnlyUngraded() {
		// Nothing is wrong except a grader that could not run.
		ColorWarning.Fprintln(w, couldNotGradeNote)
		fmt.Fprintln(w)
	}
	if !report.AllPassed() {
		pet.RenderCLI(w, entry.Exercise.Spec.JerryDialog, "onCheckFail", entry.Exercise.Metadata.Name)
		fmt.Fprintln(w)
		ColorDim.Fprintln(w, "  Press Ctrl+C to stop watching.")
	}
}

// watchResultLine renders one result the way `gymctl check` does: an answer
// whose grader could not run is a harness problem, not a failure, and a
// check that failed for a reason an earlier check already gave is shown as
// blocked by that check instead of repeating the reason.
func watchResultLine(r checks.Result, verbose bool) string {
	switch {
	case r.Ungraded:
		return fmt.Sprintf("%s %s%s", ColorWarning.Sprintf("[%s]", IconWarning), r.Name, ColorDim.Sprintf(" - %s", r.Message))
	case r.BlockedBy != "" && !r.Passed:
		return FormatCheckResult(r.Name, false, fmt.Sprintf("blocked by the same problem as %q", r.BlockedBy))
	}
	msg := ""
	if verbose {
		msg = r.Message
	}
	return FormatCheckResult(r.Name, r.Passed, msg)
}

func clearScreen(w io.Writer) {
	if term.IsTerminal(int(os.Stdout.Fd())) {
		fmt.Fprint(w, "\033[2J\033[H")
	}
}

// addDirRecursive adds a directory and all its subdirectories to the watcher.
func addDirRecursive(watcher *fsnotify.Watcher, root string) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // skip unreadable paths
		}
		if d.IsDir() {
			return watcher.Add(path)
		}
		return nil
	})
}

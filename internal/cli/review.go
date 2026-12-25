package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	internalexam "gymctl/internal/exam"
	"gymctl/internal/pack"
	"gymctl/internal/practice"
	"gymctl/internal/progress"
	"gymctl/internal/review"
	"gymctl/internal/scenario"
)

// reviewNow is replaceable in tests for deterministic review output.
var reviewNow = func() time.Time { return time.Now().UTC() }

const defaultReviewHistoryLimit = 10

type reviewOptions struct {
	history bool
	limit   int
}

func newReviewCmd() *cobra.Command {
	opts := &reviewOptions{}

	cmd := &cobra.Command{
		Use:   "review [session-id]",
		Short: "Review your active or recent practice session",
		Long: `Show a read-only debrief of your active practice session (or the most recent
archived session when none is active), including independent vs assisted solves,
recorded solve duration, and evidence-backed next steps.

Use --history to list recent sessions, or pass a session ID to inspect one.

Examples:
  gymctl review
  gymctl review --history
  gymctl review --history --limit 5
  gymctl review practice-20261214-090000.000
  gymctl review --json`,
		Args: cobra.RangeArgs(0, 1),
		// Skip root's tasks-dir discovery so review works with no installed catalog
		// and never prompts interactively.
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			if outputJSON {
				outputFormat = "json"
			}
			if strings.TrimSpace(outputFormat) == "" {
				outputFormat = "table"
			}
			outputFormat = strings.ToLower(strings.TrimSpace(outputFormat))
			return validateOutputFormat()
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			return runReview(cmd, args, opts)
		},
	}

	cmd.Flags().BoolVar(&opts.history, "history", false, "Show recent practice sessions")
	cmd.Flags().IntVar(&opts.limit, "limit", defaultReviewHistoryLimit, "Maximum number of sessions to show with --history")
	return cmd
}

func runReview(cmd *cobra.Command, args []string, opts *reviewOptions) error {
	if opts.history && len(args) > 0 {
		return fmt.Errorf("--history cannot be combined with a session ID")
	}
	if cmd.Flags().Changed("limit") && !opts.history {
		return fmt.Errorf("--limit can only be used with --history")
	}
	if opts.history && opts.limit <= 0 {
		return fmt.Errorf("--limit must be positive")
	}

	if opts.history {
		return runReviewHistory(cmd, opts.limit)
	}
	sessionID := ""
	if len(args) == 1 {
		sessionID = strings.TrimSpace(args[0])
	}
	return runReviewSingle(cmd, sessionID)
}

func runReviewSingle(cmd *cobra.Command, sessionID string) error {
	gymDir, err := resolveGymDir()
	if err != nil {
		return err
	}

	var sess *practice.Session
	if sessionID != "" {
		sess, err = practice.LoadByID(gymDir, sessionID)
		if errors.Is(err, practice.ErrNoSession) {
			return fmt.Errorf("practice session %q not found; run `gymctl review --history` to list recent sessions", sessionID)
		}
		if err != nil {
			return err
		}
	} else {
		sess, err = practice.LoadCurrentOrLatest(gymDir)
		if errors.Is(err, practice.ErrNoSession) {
			out := cmd.OutOrStdout()
			if isJSONOutput() {
				return writeJSON(out, review.NoSessionResponse())
			}
			renderReviewEmpty(out)
			return nil
		}
		if err != nil {
			return err
		}
	}

	pf, stateFound, err := loadPinnedLearnerState(sess.ProgressFile)
	if err != nil {
		return err
	}

	entries, examsDirs := loadOptionalReviewCatalog()
	var examPtr *internalexam.Definition
	if sess.Target != "" && len(entries) > 0 {
		if def, ok := internalexam.Resolve(sess.Target, examsDirs); ok {
			examPtr = &def
		}
	}

	debrief := review.Build(review.Input{
		Session:           sess,
		Progress:          pf,
		LearnerStateFound: stateFound,
		Entries:           entries,
		ExamDef:           examPtr,
		Now:               reviewNow(),
	})

	out := cmd.OutOrStdout()
	if isJSONOutput() {
		return writeJSON(out, debrief)
	}
	renderReviewDebrief(out, debrief)
	return nil
}

type cachedLearnerState struct {
	file  *progress.File
	found bool
	err   error
}

func runReviewHistory(cmd *cobra.Command, limit int) error {
	gymDir, err := resolveGymDir()
	if err != nil {
		return err
	}

	var sessions []*practice.Session
	if active, err := practice.Load(gymDir); err == nil {
		sessions = append(sessions, active)
	} else if !errors.Is(err, practice.ErrNoSession) {
		return err
	}

	archived, err := practice.ListHistory(gymDir, 0)
	if err != nil {
		return err
	}
	sessions = append(sessions, archived...)

	totalAvailable := len(sessions)
	if limit > 0 && len(sessions) > limit {
		sessions = sessions[:limit]
	}

	cache := make(map[string]cachedLearnerState)
	rows := make([]review.HistoryEntry, 0, len(sessions))
	for _, sess := range sessions {
		key := strings.TrimSpace(sess.ProgressFile)
		cached, ok := cache[key]
		if !ok {
			pf, found, loadErr := loadPinnedLearnerState(key)
			cached = cachedLearnerState{file: pf, found: found, err: loadErr}
			cache[key] = cached
		}
		stateErr := ""
		if cached.err != nil {
			stateErr = cached.err.Error()
		}
		rows = append(rows, review.SummarizeHistoryEntry(sess, cached.file, cached.found, stateErr))
	}

	report := review.HistoryReport{
		TotalAvailable: totalAvailable,
		Limit:          limit,
		Sessions:       rows,
	}

	out := cmd.OutOrStdout()
	if isJSONOutput() {
		return writeJSON(out, report)
	}
	renderReviewHistory(out, report)
	return nil
}

// loadPinnedLearnerState loads the session's pinned progress file without
// creating missing files or mutating global flags.
func loadPinnedLearnerState(pinnedPath string) (*progress.File, bool, error) {
	path := strings.TrimSpace(pinnedPath)
	if path == "" {
		resolved, err := resolveProgressFile()
		if err != nil {
			return nil, false, err
		}
		path = resolved
	}

	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &progress.File{
				Version:   progress.CurrentVersion,
				Exercises: map[string]progress.ExerciseStatus{},
			}, false, nil
		}
		return nil, false, fmt.Errorf("read learner state %s: %w", path, err)
	}

	pf, err := progress.Preview(path)
	if err != nil {
		return nil, true, fmt.Errorf("read learner state %s: %w", path, err)
	}
	return pf, true, nil
}

// loadOptionalReviewCatalog attempts to load exercise catalog entries and exam
// directories without prompting, failing, or mutating global tasksDir.
func loadOptionalReviewCatalog() ([]scenario.CatalogEntry, []string) {
	if strings.TrimSpace(tasksDir) == "" {
		return nil, nil
	}
	dirs, err := resolveTasksDirectories()
	if err != nil || len(dirs) == 0 {
		return nil, nil
	}
	entries := make([]scenario.CatalogEntry, 0)
	seen := map[string]bool{}
	for _, dir := range dirs {
		loaded, err := scenario.LoadCatalog(dir)
		if err != nil {
			return nil, nil
		}
		for _, entry := range loaded {
			name := entry.Exercise.Metadata.Name
			if seen[name] {
				return nil, nil
			}
			seen[name] = true
			entries = append(entries, entry)
		}
	}
	return entries, reviewExamDirs(dirs)
}

func reviewExamDirs(resolvedTasksDirs []string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(dir string) {
		if strings.TrimSpace(dir) == "" {
			return
		}
		clean := filepath.Clean(dir)
		if seen[clean] {
			return
		}
		if info, err := os.Stat(clean); err == nil && info.IsDir() {
			seen[clean] = true
			out = append(out, clean)
		}
	}

	for _, td := range resolvedTasksDirs {
		if root, m := pack.FindPackRoot(td); root != "" {
			add(pack.ResolvePackExamsDir(root, m))
		}
		if abs, err := filepath.Abs(td); err == nil {
			add(filepath.Join(filepath.Dir(abs), "exams"))
		}
	}
	if gymDir, err := resolveGymDir(); err == nil {
		if packs, err := pack.ListInstalled(gymDir); err == nil {
			for _, p := range packs {
				add(p.ExamsDir)
			}
		}
	}
	return out
}

func renderReviewEmpty(out io.Writer) {
	ColorHeader.Fprintln(out, "Practice Review")
	ColorDim.Fprintln(out, "  No practice sessions recorded yet.")
	ColorDim.Fprintln(out, "  Start one with `gymctl practice` (for example: `gymctl practice 20m <target>`).")
}

func renderReviewDebrief(out io.Writer, d review.Debrief) {
	label := d.TargetName
	if label == "" {
		label = d.Target
	}
	if label == "" {
		label = "Practice"
	}

	ColorHeader.Fprintf(out, "Practice Review — %s (%s)\n", label, d.Status)
	fmt.Fprintf(out, "  Session:       %s\n", d.SessionID)
	startedLine := formatReviewTime(d.StartedAt)
	if d.EndedAt != "" {
		startedLine += fmt.Sprintf("  (ended %s", formatReviewTime(d.EndedAt))
		if d.SessionElapsedSeconds > 0 {
			startedLine += fmt.Sprintf(" · span %s", review.FormatDuration(d.SessionElapsedSeconds))
		}
		startedLine += ")"
	}
	fmt.Fprintf(out, "  Started:       %s\n", startedLine)
	if d.Profile != "" {
		fmt.Fprintf(out, "  Profile:       %s\n", d.Profile)
	}
	stateNote := d.ProgressFile
	if !d.LearnerStateFound {
		stateNote += " (not found — no attempts recorded)"
	}
	fmt.Fprintf(out, "  Learner state: %s\n", stateNote)

	fmt.Fprintln(out)
	ColorBold.Fprintln(out, "Results")
	passedLine := fmt.Sprintf("%d/%d  (%d independent, %d assisted)", d.Passed, d.Total, d.IndependentSolves, d.AssistedSolves)
	if d.CorrectedSolves > 0 {
		passedLine = fmt.Sprintf("%d/%d  (%d independent, %d corrected after a failed check, %d assisted)", d.Passed, d.Total, d.IndependentSolves, d.CorrectedSolves, d.AssistedSolves)
	}
	if d.Unfinished > 0 {
		passedLine += fmt.Sprintf(" · %d unfinished", d.Unfinished)
	}
	fmt.Fprintf(out, "  Passed:        %s\n", passedLine)

	solveTime := "not recorded"
	if d.TimedSolves > 0 {
		solveTime = review.FormatDuration(d.RecordedSolveSeconds) + " recorded"
		if d.TimedSolves < d.Passed {
			solveTime += fmt.Sprintf(" (%d/%d timed)", d.TimedSolves, d.Passed)
		}
	}
	if d.PlannedMinutes > 0 {
		fmt.Fprintf(out, "  Solve time:    %s  (planned %dm)\n", solveTime, d.PlannedMinutes)
	} else {
		fmt.Fprintf(out, "  Solve time:    %s\n", solveTime)
	}

	if d.TotalHintsUsed > 0 || d.CoachAssistedSolves > 0 {
		var assistParts []string
		if d.TotalHintsUsed > 0 {
			assistParts = append(assistParts, fmt.Sprintf("%d hint(s)", d.TotalHintsUsed))
		}
		if d.CoachAssistedSolves > 0 {
			assistParts = append(assistParts, fmt.Sprintf("%d coach-assisted solve(s)", d.CoachAssistedSolves))
		}
		fmt.Fprintf(out, "  Assistance:    %s\n", strings.Join(assistParts, " · "))
	}
	if d.RecordedFailedAttempts > 0 {
		fmt.Fprintf(out, "  Failures:      %d recorded failed attempt(s)\n", d.RecordedFailedAttempts)
	}

	fmt.Fprintln(out)
	ColorBold.Fprintln(out, "Exercises")
	for i, it := range d.Items {
		marker := "  "
		if d.Status == practice.StatusActive && i == d.Cursor {
			marker = "→ "
		}
		mode := "-"
		if it.State == practice.ResultPassed {
			mode = it.SolveMode
		}
		dur := "—"
		if it.DurationRecorded {
			dur = review.FormatDuration(it.DurationSeconds)
			if it.EstimatedMinutes > 0 {
				dur += fmt.Sprintf(" / %dm est", it.EstimatedMinutes)
			}
		} else if it.EstimatedMinutes > 0 && it.State != practice.ResultPassed {
			dur = fmt.Sprintf("%dm est", it.EstimatedMinutes)
		}

		notes := itemNotes(it)
		line := fmt.Sprintf("%s%d. %-28s %-8s %-11s %s", marker, i+1, truncateLabel(it.Exercise, 28), it.State, mode, dur)
		if notes != "" {
			line += "  (" + notes + ")"
		}
		fmt.Fprintln(out, line)
	}

	if len(d.Observations) > 0 {
		fmt.Fprintln(out)
		ColorBold.Fprintln(out, "Takeaways")
		for _, obs := range d.Observations {
			fmt.Fprintf(out, "  • %s\n", obs)
		}
	}

	if len(d.NextSteps) > 0 {
		fmt.Fprintln(out)
		ColorBold.Fprintln(out, "Next Steps")
		for i, step := range d.NextSteps {
			fmt.Fprintf(out, "  %d. %s\n", i+1, step.Command)
			ColorDim.Fprintf(out, "     %s\n", step.Reason)
		}
	}
}

func itemNotes(it review.ItemDebrief) string {
	var notes []string
	if it.OverPace {
		notes = append(notes, "over pace")
	}
	if it.HintsUsed > 0 {
		if it.HintsUsed == 1 {
			notes = append(notes, "1 hint")
		} else {
			notes = append(notes, fmt.Sprintf("%d hints", it.HintsUsed))
		}
	}
	if it.CoachTierUsed > 0 {
		notes = append(notes, fmt.Sprintf("coach tier %d", it.CoachTierUsed))
	}
	if it.FailedAttempts > 0 {
		if it.FailedAttempts == 1 {
			notes = append(notes, "1 failed attempt")
		} else {
			notes = append(notes, fmt.Sprintf("%d failed attempts", it.FailedAttempts))
		}
	}
	if it.LegacyFallback {
		notes = append(notes, "legacy status")
	}
	return strings.Join(notes, " · ")
}

func renderReviewHistory(out io.Writer, report review.HistoryReport) {
	if len(report.Sessions) == 0 {
		ColorHeader.Fprintln(out, "Practice History")
		ColorDim.Fprintln(out, "  No practice sessions recorded yet.")
		ColorDim.Fprintln(out, "  Start one with `gymctl practice`.")
		return
	}

	ColorHeader.Fprintf(out, "Practice History — %d recent session(s)\n\n", len(report.Sessions))
	ColorBold.Fprintf(out, "%-28s %-12s %-10s %-7s %-7s %-11s %s\n",
		"SESSION", "TARGET", "STATUS", "PASSED", "IND/AST", "SOLVE TIME", "STARTED")
	fmt.Fprintln(out, strings.Repeat("─", 96))

	for _, s := range report.Sessions {
		target := s.Target
		if target == "" {
			target = s.TargetName
		}
		if target == "" {
			target = "-"
		}
		passed := fmt.Sprintf("%d/%d", s.Passed, s.Total)
		// A corrected solve is not independent, so it is shown with the assisted ones.
		indAst := fmt.Sprintf("%d/%d", s.IndependentSolves, s.AssistedSolves+s.CorrectedSolves)
		solveTime := "—"
		if s.TimedSolves > 0 {
			solveTime = review.FormatDuration(s.RecordedSolveSeconds)
		}
		started := formatReviewTime(s.StartedAt)
		if s.StateError != "" {
			passed = "err"
			indAst = "-"
			solveTime = "unreadable"
		} else if !s.LearnerStateFound {
			started += " (no state)"
		}
		fmt.Fprintf(out, "%-28s %-12s %-10s %-7s %-7s %-11s %s\n",
			truncateLabel(s.SessionID, 28),
			truncateLabel(target, 12),
			s.Status,
			passed,
			indAst,
			solveTime,
			started,
		)
	}

	fmt.Fprintln(out)
	if report.TotalAvailable > len(report.Sessions) {
		ColorDim.Fprintf(out, "Showing %d of %d session(s). Pass --limit N to see more.\n", len(report.Sessions), report.TotalAvailable)
	}
	ColorDim.Fprintln(out, "Inspect a session: gymctl review <session-id>")
}

func formatReviewTime(raw string) string {
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(raw))
	if err != nil {
		if raw == "" {
			return "-"
		}
		return raw
	}
	return t.UTC().Format("2006-01-02 15:04 UTC")
}

package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	internalexam "gymctl/internal/exam"
	"gymctl/internal/progress"
	"gymctl/internal/scenario"
	"gymctl/internal/telemetry"
)

func nowUTC() time.Time {
	return time.Now().UTC()
}

func newExamStartCmd() *cobra.Command {
	opts := &examOptions{}
	var mode string
	var openCockpit bool

	cmd := &cobra.Command{
		Use:   "start <exam-id>",
		Short: "Start a live timed exam session with per-question seeded workspaces",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			gymDir, err := resolveGymDir()
			if err != nil {
				return err
			}
			if active, err := internalexam.LoadActiveSession(gymDir); err == nil && active != nil {
				return fmt.Errorf("exam session %s is already active (%s remaining) — finish with `gymctl exam submit` or cancel with `gymctl exam abort`",
					active.ID, active.Remaining(nowUTC()))
			}

			examsDirs := resolveActiveExamsDirs()
			def, ok := internalexam.Resolve(args[0], examsDirs)
			if !ok {
				return fmt.Errorf("unknown exam %q (available: %s)", args[0], strings.Join(internalexam.AllIDs(examsDirs), ", "))
			}

			durationMinutes := opts.durationMinutes
			if durationMinutes == 0 {
				durationMinutes = def.DefaultDuration
			}
			if durationMinutes <= 0 {
				return fmt.Errorf("duration must be > 0 minutes")
			}

			backend := strings.ToLower(strings.TrimSpace(opts.backend))
			if backend == "" {
				backend = def.DefaultBackend
			}
			if err := validateExamBackend(def, backend); err != nil {
				return err
			}

			mode = strings.ToLower(strings.TrimSpace(mode))
			if mode == "" {
				mode = internalexam.ModeStrict
			}
			if mode != internalexam.ModeStrict && mode != internalexam.ModePractice {
				return fmt.Errorf("invalid --mode %q (use strict or practice)", mode)
			}

			entries, err := loadCatalogEntries()
			if err != nil {
				return err
			}
			entries = filterScaffoldEntries(entries, opts.includeScaffold)
			candidates := filterExamCandidates(entries, def, backend)
			if len(candidates) == 0 {
				return fmt.Errorf("no exercises found for exam %q with backend %q", def.ID, backend)
			}

			seed := opts.seed
			if seed == 0 {
				seed = generateRandomSeed()
			}

			if opts.count < 0 {
				return fmt.Errorf("count cannot be negative")
			}
			plan := planExam(candidates, def, opts.count, durationMinutes, seed, opts.domainBalanced)
			selected := plan.Selected
			if len(selected) == 0 {
				return fmt.Errorf("failed to build exam session from available exercises")
			}
			// No workspace is touched here. A question is given a clean attempt
			// when it is first opened (activateExamQuestion), after the session
			// is saved, and one that is never opened is never graded.

			now := nowUTC()
			passing := def.PassingScorePercent
			if passing <= 0 {
				passing = 70
			}
			sessionID := fmt.Sprintf("%s-%d", def.ID, now.Unix())

			questions := make([]internalexam.QuestionState, 0, len(selected))
			for i, entry := range selected {
				qSeed := examQuestionSeed(seed, i)
				questions = append(questions, internalexam.QuestionState{
					Index:            i + 1,
					Exercise:         entry.Exercise.Metadata.Name,
					Title:            entry.Exercise.Metadata.DisplayTitle(),
					Domain:           classifyDomain(entry.Exercise, def),
					Difficulty:       entry.Exercise.Spec.Difficulty,
					EstimatedMinutes: estimatedMinutes(entry.Exercise.Spec.EstimatedTime),
					PaceSeconds:      plan.PaceSeconds[i],
					Seed:             qSeed,
				})
			}

			session := &internalexam.Session{
				Version:             2,
				ID:                  sessionID,
				ExamID:              def.ID,
				ExamName:            def.Name,
				Mode:                mode,
				Backend:             backend,
				DurationMinutes:     durationMinutes,
				PassingScorePercent: passing,
				Seed:                seed,
				DomainBalanced:      opts.domainBalanced,
				Status:              internalexam.StatusActive,
				StartedAt:           now.Format(time.RFC3339),
				DeadlineAt:          now.Add(time.Duration(durationMinutes) * time.Minute).Format(time.RFC3339),
				LastFocusAt:         now.Format(time.RFC3339),
				CurrentIndex:        0,
				TargetChallenges:    plan.Target,
				Questions:           questions,
			}

			if err := internalexam.SaveSession(gymDir, session); err != nil {
				return err
			}
			if err := internalexam.SetActiveSession(gymDir, session.ID); err != nil {
				return err
			}
			if err := rememberCurrentTasksDirs(); err != nil {
				return err
			}

			out := cmd.OutOrStdout()
			ColorHeader.Fprintf(out, "Exam Started — %s\n", session.ExamName)
			fmt.Fprintf(out, "  Session:  %s  |  Mode: %s  |  Clock: %dm  |  Questions: %d  |  Seed: %d\n",
				session.ID, session.Mode, session.DurationMinutes, len(session.Questions), session.Seed)
			fmt.Fprintf(out, "  Pace:     %s per question on average  |  Pass mark: %d%%\n", averagePace(plan.PaceSeconds), session.PassingScorePercent)
			fmt.Fprintf(out, "  Domains:  %s\n", examDomainSpread(selected, def))
			if plan.Shortfall != "" {
				ColorWarning.Fprintf(out, "  ⚠ %s\n", capitalizeFirst(plan.Shortfall))
			}
			ColorDim.Fprintf(out, "  Every question starts clean when you first open it: files from earlier practice move to %s/ inside its workspace and are never deleted.\n", examArchiveName(session.ID))
			ColorDim.Fprintln(out, "  Unopened questions score zero and their workspaces are left untouched.")
			if session.Mode == internalexam.ModeStrict {
				ColorDim.Fprintln(out, "  Strict mode active: coaching, hints, quizzes and lessons are locked, and nothing is graded or shown as right or wrong until `gymctl exam submit`.")
			}
			fmt.Fprintln(out)

			if err := switchExamQuestion(ctx, cmd, gymDir, session, 0); err != nil {
				return err
			}
			if openCockpit {
				cockpitCmd := newCockpitCmd()
				cockpitCmd.SetOut(cmd.OutOrStdout())
				cockpitCmd.SetErr(cmd.ErrOrStderr())
				cockpitCmd.SetIn(cmd.InOrStdin())
				cockpitCmd.SetArgs(nil)
				return cockpitCmd.ExecuteContext(ctx)
			}
			return nil
		},
	}

	cmd.Flags().IntVar(&opts.count, "count", 0, "Number of questions (0 = the exam's targetChallenges, else auto-fit by duration)")
	cmd.Flags().IntVar(&opts.durationMinutes, "duration-minutes", 0, "Exam duration in minutes (defaults by exam)")
	cmd.Flags().Int64Var(&opts.seed, "seed", 0, "Master random seed for reproducible exam set + per-question artifacts")
	cmd.Flags().StringVar(&opts.backend, "backend", "", "Backend for this exam run (defaults by exam)")
	cmd.Flags().StringVar(&mode, "mode", internalexam.ModeStrict, "Exam mode: strict (locks coach/hints) or practice")
	cmd.Flags().BoolVar(&openCockpit, "cockpit", false, "Launch directly into `gymctl cockpit` with live exam navigation and pace bar")
	cmd.Flags().BoolVar(&opts.domainBalanced, "domain-balanced", true, "Bias question selection to exam domain spread")
	cmd.Flags().BoolVar(&opts.includeScaffold, "include-scaffold", false, "Include scaffolded exercises")
	return cmd
}

func newExamStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show live exam clock, progress, and question navigator",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			gymDir, err := resolveGymDir()
			if err != nil {
				return err
			}
			session, err := internalexam.LoadActiveSession(gymDir)
			if err != nil {
				return fmt.Errorf("no active exam session (start one with `gymctl exam start <exam-id>`)")
			}
			now := nowUTC()
			session.AccrueCurrentTime(now)
			_ = internalexam.SaveSession(gymDir, session)

			out := cmd.OutOrStdout()
			rem := session.Remaining(now)
			ColorHeader.Fprintf(out, "%s  [%s remaining · %s mode]\n", session.ExamName, formatClock(rem), session.Mode)
			fmt.Fprintf(out, "Session: %s  |  Seed: %d  |  Pass threshold: %d%%\n\n", session.ID, session.Seed, session.PassingScorePercent)

			for i, q := range session.Questions {
				cursor := "  "
				if i == session.CurrentIndex {
					cursor = "▸ "
				}
				flag := " "
				if q.Flagged {
					flag = "★"
				}
				visited := "○"
				if q.Visited {
					visited = "●"
				}
				fmt.Fprintf(out, "%sQ%-2d %s %s  %-30s  %-24s  %s / %s\n",
					cursor, q.Index, visited, flag, q.Exercise, truncateLabel(q.Domain, 24),
					formatSecondsBrief(q.ActiveSeconds), formatSecondsBrief(session.PaceSecondsAt(i)))
			}
			fmt.Fprintln(out)
			ColorDim.Fprintln(out, "Commands: gymctl exam next | prev | goto <n> | flag [n] | submit  ·  or launch `gymctl cockpit`")
			return nil
		},
	}
}

func newExamNextCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "next",
		Short: "Move to the next question in the active exam",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return navigateExamRelative(cmd, +1)
		},
	}
}

func newExamPrevCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "prev",
		Short: "Move to the previous question in the active exam",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return navigateExamRelative(cmd, -1)
		},
	}
}

func newExamGotoCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "goto <question-number>",
		Short: "Jump directly to question N (1-based) in the active exam",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			n, err := strconv.Atoi(args[0])
			if err != nil || n < 1 {
				return fmt.Errorf("invalid question number %q", args[0])
			}
			gymDir, err := resolveGymDir()
			if err != nil {
				return err
			}
			session, err := internalexam.LoadActiveSession(gymDir)
			if err != nil {
				return fmt.Errorf("no active exam session")
			}
			if n > len(session.Questions) {
				return fmt.Errorf("question %d out of range (1..%d)", n, len(session.Questions))
			}
			return switchExamQuestion(cmd.Context(), cmd, gymDir, session, n-1)
		},
	}
}

func newExamFlagCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "flag [question-number]",
		Short: "Toggle the review flag on the current (or numbered) exam question",
		Args:  cobra.RangeArgs(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			gymDir, err := resolveGymDir()
			if err != nil {
				return err
			}
			session, err := internalexam.LoadActiveSession(gymDir)
			if err != nil {
				return fmt.Errorf("no active exam session")
			}
			idx := session.CurrentIndex
			if len(args) == 1 {
				n, err := strconv.Atoi(args[0])
				if err != nil || n < 1 || n > len(session.Questions) {
					return fmt.Errorf("invalid question number %q", args[0])
				}
				idx = n - 1
			}
			session.Questions[idx].Flagged = !session.Questions[idx].Flagged
			if err := internalexam.SaveSession(gymDir, session); err != nil {
				return err
			}
			state := "unflagged"
			if session.Questions[idx].Flagged {
				state = "flagged ★ for review"
			}
			ColorInfo.Fprintf(cmd.OutOrStdout(), "Q%d (%s) %s.\n", session.Questions[idx].Index, session.Questions[idx].Exercise, state)
			return nil
		},
	}
}

func newExamSubmitCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "submit",
		Short: "Grade all exam questions, generate scorecard, and end the exam",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			gymDir, err := resolveGymDir()
			if err != nil {
				return err
			}
			session, scorecard, reportPath, err := submitActiveExam(ctx, gymDir)
			if err != nil {
				return err
			}

			out := cmd.OutOrStdout()
			fmt.Fprintln(out, scorecard)
			ColorInfo.Fprintf(out, "Scorecard saved: %s\n", reportPath)
			printExamPriorWork(out, session)
			return nil
		},
	}
}

// stageExamGrades updates the in-memory snapshot only. A grading error on
// any question discards the entire batch before progress or telemetry is saved.
func stageExamGrades(ctx context.Context, session *internalexam.Session, pf *progress.File, now time.Time) ([]telemetry.Event, error) {
	entries, err := loadCatalogEntries()
	if err != nil {
		return nil, err
	}

	// A prior submission may have saved progress before the session write failed.
	// Reuse its verdicts so a retry cannot count a solve twice.
	saved := make(map[string]progress.AttemptRecord)
	for _, rec := range pf.AttemptLog {
		if rec.ExamSessionID == session.ID {
			saved[rec.ID] = rec
		}
	}
	var events []telemetry.Event

	for i := range session.Questions {
		q := &session.Questions[i]
		id := fmt.Sprintf("exam-%s-%d", session.ID, i)
		if rec, ok := saved[id]; ok {
			q.Passed, q.ChecksPassed, q.ChecksTotal = rec.Passed, rec.ChecksPassed, rec.ChecksTotal
			continue
		}
		if !q.Visited {
			// Never opened in this session, so nothing in its workspace is this
			// session's work. It scores zero and records no attempt.
			q.Passed, q.ChecksPassed, q.ChecksTotal = false, 0, 0
			continue
		}
		entry, ok := scenario.FindByName(entries, q.Exercise)
		if !ok {
			return nil, fmt.Errorf("exam exercise not found: %s", q.Exercise)
		}
		report, err := evaluateExercise(ctx, entry.Exercise, entry.Dir)
		if err != nil {
			return nil, fmt.Errorf("grade exam question %s: %w", q.Exercise, err)
		}
		q.Passed, q.ChecksPassed, q.ChecksTotal = report.AllPassed(), report.PassedCount, len(report.Results)
		if !q.Passed && (!hasLearnerWork(entry.Exercise, report) || report.OnlyUngraded()) {
			// Opened but left blank, or nothing wrong except a grader that
			// could not run: zero on the scorecard, and no failed attempt in
			// progress or telemetry.
			continue
		}
		targetSec := session.PaceSecondsAt(i)
		recordGrade(pf, report, progress.AttemptRecord{
			ID:              id,
			Exercise:        q.Exercise,
			Seed:            q.Seed,
			ExamSessionID:   session.ID,
			CompletedAt:     now.Format(time.RFC3339),
			DurationSeconds: q.ActiveSeconds,
			// Only a practice-mode exam can have these: it shows check
			// results, so a pass after a miss is corrected, not first-try.
			FailedChecks: failedChecks(q.Exercise),
		}, targetSec)
		kind := telemetry.EventExamFail
		if q.Passed {
			kind = telemetry.EventExamPass
		}
		events = append(events, telemetry.Event{
			Kind:            kind,
			Exercise:        q.Exercise,
			Track:           session.ExamID,
			Objective:       entry.Exercise.Metadata.GXObjective,
			Domain:          q.Domain,
			Tags:            entry.Exercise.Spec.Tags,
			FailedChecks:    report.FailedNames,
			DurationSeconds: q.ActiveSeconds,
			TargetSeconds:   targetSec,
		})
	}
	return events, nil
}

func submitActiveExam(ctx context.Context, gymDir string) (*internalexam.Session, string, string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	session, err := internalexam.LoadActiveSession(gymDir)
	if err != nil {
		return nil, "", "", fmt.Errorf("no active exam session")
	}

	now := nowUTC()
	session.AccrueCurrentTime(now)

	progressPath, err := resolveProgressFile()
	if err != nil {
		return nil, "", "", err
	}
	pf, err := progress.Load(progressPath)
	if err != nil {
		return nil, "", "", fmt.Errorf("load exam progress: %w", err)
	}
	events, err := stageExamGrades(ctx, session, pf, now)
	if err != nil {
		return nil, "", "", err
	}
	passedQuestions := 0
	for _, q := range session.Questions {
		if q.Passed {
			passedQuestions++
		}
	}

	pct := 0
	if len(session.Questions) > 0 {
		pct = (passedQuestions * 100) / len(session.Questions)
	}
	session.TotalScorePercent = pct
	session.Passed = pct >= session.PassingScorePercent
	session.Status = internalexam.StatusSubmitted
	session.SubmittedAt = now.Format(time.RFC3339)

	if err := ctx.Err(); err != nil {
		return nil, "", "", err
	}
	scorecard := session.RenderScorecard()
	reportPath := filepath.Join(internalexam.SessionDir(gymDir, session.ID), internalexam.ScorecardFilename)
	if err := os.WriteFile(reportPath, []byte(scorecard), 0o644); err != nil {
		return nil, "", "", fmt.Errorf("write scorecard: %w", err)
	}
	if err := progress.Save(progressPath, pf); err != nil {
		return nil, "", "", fmt.Errorf("save exam progress: %w", err)
	}
	for _, event := range events {
		recordTelemetryEvent(event)
	}
	if err := internalexam.SaveSession(gymDir, session); err != nil {
		return nil, "", "", err
	}
	if err := internalexam.ClearActiveSession(gymDir); err != nil {
		return nil, "", "", err
	}

	return session, scorecard, reportPath, nil
}

func newExamAbortCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "abort",
		Short: "Cancel the active exam session without grading",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			gymDir, err := resolveGymDir()
			if err != nil {
				return err
			}
			session, err := internalexam.LoadActiveSession(gymDir)
			if err != nil {
				return fmt.Errorf("no active exam session")
			}
			session.Status = internalexam.StatusAborted
			_ = internalexam.SaveSession(gymDir, session)
			if err := internalexam.ClearActiveSession(gymDir); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			ColorWarning.Fprintf(out, "Exam session %s aborted. Nothing was graded or recorded.\n", session.ID)
			printExamPriorWork(out, session)
			return nil
		},
	}
}

func navigateExamRelative(cmd *cobra.Command, delta int) error {
	gymDir, err := resolveGymDir()
	if err != nil {
		return err
	}
	session, err := internalexam.LoadActiveSession(gymDir)
	if err != nil {
		return fmt.Errorf("no active exam session")
	}
	next := session.CurrentIndex + delta
	if next < 0 {
		next = len(session.Questions) - 1
	} else if next >= len(session.Questions) {
		next = 0
	}
	return switchExamQuestion(cmd.Context(), cmd, gymDir, session, next)
}

func activateExamQuestion(ctx context.Context, gymDir string, session *internalexam.Session, idx int) (scenario.CatalogEntry, string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if idx < 0 || idx >= len(session.Questions) {
		return scenario.CatalogEntry{}, "", fmt.Errorf("question index %d out of range", idx)
	}
	now := nowUTC()
	session.AccrueCurrentTime(now)
	session.CurrentIndex = idx
	q := &session.Questions[idx]

	entries, err := loadCatalogEntries()
	if err != nil {
		return scenario.CatalogEntry{}, "", err
	}
	entry, found := scenario.FindByName(entries, q.Exercise)
	if !found {
		return scenario.CatalogEntry{}, "", fmt.Errorf("exam question exercise not found: %s", q.Exercise)
	}

	workDir, err := resolveWorkDir(q.Exercise)
	if err != nil {
		return scenario.CatalogEntry{}, "", err
	}
	if !q.Visited {
		// First visit: whatever earlier practice left here is set aside, never
		// deleted, so it cannot be graded as this session's work. The session
		// is already saved, and the move can be repeated: if this is
		// interrupted before Visited is saved, the next visit finishes it.
		archive, err := setAsideForExam(workDir, entry.Exercise, session.ID)
		if err != nil {
			return scenario.CatalogEntry{}, "", fmt.Errorf("set aside earlier work in %s: %w", workDir, err)
		}
		q.PriorWork = archive
		clearFailedChecks(q.Exercise)
	}
	// Only regenerate workspace on first visit so returning to an earlier question
	// preserves in-progress files and answer.txt!
	if entry.Exercise.Spec.Environment.Type == "local" {
		wsOpts := localWorkspaceOptions{Exam: true}
		if !q.Visited {
			wsOpts.Fresh = true
			wsOpts.Seed = q.Seed
		}
		workDir, err = prepareLocalWorkspaceWithOptions(ctx, entry.Exercise, entry.Dir, wsOpts)
		if err != nil {
			return scenario.CatalogEntry{}, "", err
		}
	} else {
		_ = os.MkdirAll(workDir, 0o755)
	}

	q.Visited = true
	if err := internalexam.SaveSession(gymDir, session); err != nil {
		return scenario.CatalogEntry{}, "", err
	}
	if err := writeCurrentExercise(q.Exercise); err != nil {
		return scenario.CatalogEntry{}, "", err
	}
	return *entry, workDir, nil
}

func switchExamQuestion(ctx context.Context, cmd *cobra.Command, gymDir string, session *internalexam.Session, idx int) error {
	_, workDir, err := activateExamQuestion(ctx, gymDir, session, idx)
	if err != nil {
		return err
	}
	now := nowUTC()
	q := session.Questions[idx]

	out := cmd.OutOrStdout()
	flag := ""
	if q.Flagged {
		flag = " ★"
	}
	ColorHeader.Fprintf(out, "Q%d/%d%s — %s  [%s remaining]\n",
		q.Index, len(session.Questions), flag, q.Title, formatClock(session.Remaining(now)))
	fmt.Fprintf(out, "Exercise: %s  |  Domain: %s  |  Pace: %s  |  Seed: %d\n", q.Exercise, q.Domain, formatSecondsBrief(session.PaceSecondsAt(idx)), q.Seed)
	if workDir != "" {
		fmt.Fprintf(out, "Workspace: %s\n", workDir)
	}
	if q.PriorWork != "" {
		ColorDim.Fprintf(out, "Files from earlier practice were moved, not deleted: %s\n", q.PriorWork)
	}
	fmt.Fprintln(out)
	ColorDim.Fprintln(out, "Run `gymctl cockpit` for the split-pane terminal UI, or `gymctl q` / `gymctl answer` / `gymctl exam next`.")
	return nil
}

func formatClock(d time.Duration) string {
	total := int(d.Seconds())
	if total < 0 {
		total = 0
	}
	h := total / 3600
	m := (total % 3600) / 60
	s := total % 60
	return fmt.Sprintf("%02d:%02d:%02d", h, m, s)
}

func formatSecondsBrief(secs int64) string {
	if secs <= 0 {
		return "0s"
	}
	m := secs / 60
	s := secs % 60
	if m > 0 {
		return fmt.Sprintf("%dm%02ds", m, s)
	}
	return fmt.Sprintf("%ds", s)
}

func truncateLabel(s string, max int) string {
	if len(s) <= max {
		return s
	}
	if max <= 3 {
		return s[:max]
	}
	return s[:max-1] + "…"
}

package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/spf13/cobra"
	"golang.org/x/term"

	"gymctl/internal/arcade"
	"gymctl/internal/config"
	internalexam "gymctl/internal/exam"
	"gymctl/internal/focus"
	"gymctl/internal/home"
	"gymctl/internal/learning"
	"gymctl/internal/practice"
	"gymctl/internal/progress"
	"gymctl/internal/scenario"
	"gymctl/internal/telemetry"
)

const defaultPracticeMinutes = 20

type homeOptions struct {
	profile         string
	plain           bool
	includeScaffold bool
}

// homeIsInteractive decides between the dashboard and plain output; tests
// replace it.
var homeIsInteractive = func(cmd *cobra.Command) bool {
	if cmd.OutOrStdout() != os.Stdout || cmd.InOrStdin() != os.Stdin {
		return false
	}
	if os.Getenv("TERM") == "dumb" {
		return false
	}
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
}

// homeRunAction runs the command picked in the dashboard; tests replace it.
var homeRunAction = runHomeAction

// homeCommands are the existing commands the dashboard may hand off to.
var homeCommands = map[string]func() *cobra.Command{
	"practice":  newDrillCmd,
	"resume":    newResumeCmd,
	"review":    newReviewCmd,
	"focus":     newFocusCmd,
	"lesson":    newLessonCmd,
	"learn":     newLearnCmd,
	"progress":  newStatusCmd,
	"readiness": newReadinessCmd,
	"check":     newCheckCmd,
	"arcade":    newArcadeCmd,
	"setup":     newSetupCmd,
}

func newHomeCmd() *cobra.Command {
	opts := &homeOptions{}
	cmd := &cobra.Command{
		Use:   "home",
		Short: "Daily dashboard: profile, saved session, next step, readiness and time budget",
		Long: `Show one useful next action for today, with the reasons behind it.

In an interactive terminal this opens a keyboard dashboard; pick an action and
home exits and runs the matching gymctl command (practice, resume, practice
--next, progress, readiness). Elsewhere, or with --plain, it prints the same
facts as text; --json prints them for scripts. Home only reads learner state.

Running bare ` + "`gymctl`" + ` in an interactive terminal opens this dashboard, unless
the cockpit is the launch mode and work is in progress: then it reopens that
exercise in ` + "`gymctl cockpit`" + `.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runHome(cmd, opts)
		},
	}
	cmd.Flags().StringVar(&opts.profile, "profile", "", "Preview with this practice profile (does not select it)")
	cmd.Flags().BoolVar(&opts.plain, "plain", false, "Print text instead of opening the dashboard")
	cmd.Flags().BoolVar(&opts.includeScaffold, "include-scaffold", false, "Include scaffolded exercises")
	return cmd
}

// runRoot opens home for bare `gymctl` in a terminal and keeps help elsewhere.
func runRoot(cmd *cobra.Command, args []string) error {
	if isJSONOutput() || !homeIsInteractive(cmd) {
		return cmd.Help()
	}
	if launch, ok := pickRootLaunch(); ok {
		return runRootLaunch(cmd, launch)
	}
	return runHome(cmd, &homeOptions{})
}

func runHome(cmd *cobra.Command, opts *homeOptions) error {
	snap := gatherHome(opts)
	out := cmd.OutOrStdout()
	if isJSONOutput() {
		return writeJSON(out, snap)
	}
	if opts.plain || !homeIsInteractive(cmd) {
		return home.RenderPlain(out, snap)
	}

	noColor := os.Getenv("NO_COLOR") != ""
	program := tea.NewProgram(home.NewModel(snap, home.NewTheme(noColor)), tea.WithContext(cmd.Context()))
	final, err := program.Run()
	if err != nil {
		return fmt.Errorf("home dashboard: %w", err)
	}
	m, ok := final.(home.Model)
	if !ok {
		return nil
	}
	action, chosen := m.Chosen()
	if !chosen {
		return nil
	}
	if snap.Session != nil {
		previous := progressFile
		defer func() { progressFile = previous }()
		progressFile = snap.Session.ProgressFile
	}
	return homeRunAction(cmd, action)
}

func runHomeAction(cmd *cobra.Command, action home.Action) error {
	out := cmd.OutOrStdout()
	if !action.Runnable() {
		ColorWarning.Fprintln(out, action.Label)
		if action.Why != "" {
			ColorDim.Fprintln(out, action.Why)
		}
		return nil
	}
	build, ok := homeCommands[action.Args[0]]
	if !ok {
		return fmt.Errorf("home cannot run %q; run `%s` yourself", action.Args[0], action.Command)
	}
	ColorDim.Fprintf(out, "→ %s\n\n", action.Command)
	sub := build()
	sub.SilenceErrors, sub.SilenceUsage = true, true
	sub.SetOut(out)
	sub.SetErr(cmd.ErrOrStderr())
	sub.SetIn(cmd.InOrStdin())
	sub.SetArgs(action.Args[1:])
	return sub.ExecuteContext(cmd.Context())
}

// gatherHome collects dashboard state without writing anything. Problems
// become notes so the dashboard still renders.
func gatherHome(opts *homeOptions) *home.Snapshot {
	now := recommendationNow().Local()
	snap := &home.Snapshot{GeneratedAt: now.Format(time.RFC3339)}
	note := func(format string, a ...any) { snap.Notes = append(snap.Notes, fmt.Sprintf(format, a...)) }

	gymDir, err := resolveGymDir()
	if err != nil {
		note("%v", err)
		snap.Decide("")
		return snap
	}

	sess, err := practice.Load(gymDir)
	switch {
	case errors.Is(err, practice.ErrNoSession):
		sess = nil
	case err != nil:
		note("saved practice session is unreadable (%v); fix or remove %s", err, practice.ActivePath(gymDir))
		sess = nil
	case !sess.Active():
		sess = nil
	}

	profileName, profileFlag := strings.TrimSpace(opts.profile), strings.TrimSpace(opts.profile)
	if sess != nil {
		if profileName != "" && profileName != sess.Profile {
			note("practice session %s is pinned to profile %q; --profile %s applies after it ends", sess.ID, sess.Profile, profileName)
		}
		profileName, profileFlag = sess.Profile, ""
	}
	snap.Profile = homeProfile(gymDir, profileName, note)

	snap.IncludeScaffold = opts.includeScaffold
	if sess != nil {
		snap.IncludeScaffold = sess.IncludeScaffold
	}
	entries, ok := homeCatalog(snap.IncludeScaffold, note)
	snap.CatalogReady = ok
	target := snap.Profile.Target
	if sess != nil && sess.Target != "" {
		target = sess.Target
	}
	if target == "" {
		if t, src := defaultCatalogTarget(entries); t != "" {
			target = t
			snap.Profile.Target, snap.Profile.TargetSource = t, src
		}
	}

	progressPath := ""
	if sess != nil {
		progressPath = sess.ProgressFile // pinned, as in `gymctl next`
	} else if progressPath, err = resolveProgressFile(); err != nil {
		note("%v", err)
	}
	var pf *progress.File
	if progressPath != "" {
		if pf, err = progress.Preview(progressPath); err != nil {
			note("learner state %s is unreadable: %v", progressPath, err)
			pf = nil
		}
	}

	snap.Budget = home.Budget{Minutes: snap.Profile.Minutes, Source: snap.Profile.MinutesSource}
	if sess != nil {
		snap.Session = homeSession(sess, pf, entries, note)
		snap.Budget.SessionMinutes = sess.Minutes
		for i, item := range sess.Items {
			if i < sess.Cursor || (i == sess.Cursor && snap.Session.Verified) {
				continue
			}
			snap.Plan = append(snap.Plan, home.PlanItem{Exercise: item.Exercise, Minutes: item.EstimatedMinutes, Reason: item.Reason})
		}
	}
	if pf != nil {
		snap.Activity = home.PracticeActivity(pf.AttemptLog, now)
	}
	if ok && pf != nil && target != "" {
		homeEvaluate(snap, entries, pf, target, now, note)
	}
	snap.SetPlanTitles(entries)
	snap.Decide(profileFlag)
	if sess != nil {
		snap.AddReview("Review this session")
	} else if _, err := practice.LatestHistory(gymDir); err == nil {
		snap.AddReview("Review last session")
	}
	if ok && progressPath != "" {
		if _, err := internalexam.LoadActiveSession(gymDir); errors.Is(err, os.ErrNotExist) {
			if book, err := focus.Load(progressPath); err != nil {
				note("focus history: %v", err)
			} else {
				addHomeFocus(snap, book, entries, now)
				if book.Goal != nil && book.Goal.Validate() == nil {
					snap.AddLearn(book.Goal.Skill)
				}
				for _, entry := range entries {
					if keys, _ := focusFields(entry.Exercise); len(keys) > 0 {
						if locked, _ := learning.IsLocked(entry.Exercise, pf); !locked {
							snap.AddLesson()
							break
						}
					}
				}
			}
		}
	}
	snap.AddArcade(homeArcadeWhy(gymDir))
	return snap
}

func addHomeFocus(snap *home.Snapshot, book *focus.Book, entries []scenario.CatalogEntry, now time.Time) {
	var name, key, why string
	priority := 0
	for _, entry := range entries {
		ex := entry.Exercise
		h := book.Exercises[ex.Metadata.Name]
		if h == nil {
			continue
		}
		keys, fields := focusFields(ex)
		candidate := h.Next(keys, now)
		rank, reason := 1, "Repeat a missed field on new data."
		if h.Active != nil {
			candidate = h.Active.Field
			rank, reason = 3, "Resume your unfinished repetition."
		} else if h.Fields[candidate].Ready(now) {
			rank, reason = 2, "Your delayed review is due. Try it without help."
		}
		if _, ok := fields[candidate]; ok && rank > priority {
			name, key, why, priority = ex.Metadata.Name, candidate, reason, rank
		}
	}
	if priority > 0 {
		snap.AddFocus(name, key, why)
	}
}

func homeProfile(gymDir, name string, note func(string, ...any)) home.Profile {
	p := home.Profile{Minutes: defaultPracticeMinutes, MinutesSource: config.SourceDefault}
	r, err := config.ResolvePractice(gymDir, name)
	if err != nil {
		note("practice preferences: %v", err)
		return p
	}
	targetSrc, minutesSrc, _ := practiceSources(r)
	if r.Profile != nil {
		p.Name, p.Source, p.Description = r.Profile.Name, r.ProfileSource, r.Profile.Description
	}
	p.Target, p.Cockpit = strings.TrimSpace(r.Practice.Target), practiceCockpit(r.Practice)
	if p.Target != "" {
		p.TargetSource = targetSrc
	}
	if r.Practice.Minutes > 0 {
		p.Minutes, p.MinutesSource = r.Practice.Minutes, minutesSrc
	}
	return p
}

func homeCatalog(include bool, note func(string, ...any)) ([]scenario.CatalogEntry, bool) {
	dirs, err := resolveTasksDirectories()
	if err != nil {
		note("%s", firstLine(err.Error()))
		return nil, false
	}
	tasksDir = strings.Join(dirs, ",")
	entries, err := loadCatalogEntries()
	if err != nil {
		note("exercise catalog: %v", err)
		return nil, false
	}
	entries = filterScaffoldEntries(entries, include)
	return entries, len(entries) > 0
}

func homeSession(sess *practice.Session, pf *progress.File, entries []scenario.CatalogEntry, note func(string, ...any)) *home.Session {
	out := &home.Session{
		ID: sess.ID, Target: sess.Target, TargetName: sess.TargetName, Profile: sess.Profile,
		ProgressFile: sess.ProgressFile, Position: sess.Cursor + 1, Total: len(sess.Items),
		PlannedMinutes: sess.Minutes,
	}
	item, err := sess.Current()
	if err != nil {
		note("practice session %s: %v; end it with `gymctl practice --end`", sess.ID, err)
		return out
	}
	out.Exercise, out.Domain, out.Reason = item.Exercise, item.Domain, item.Reason
	out.EstimatedMinutes, out.Launched = item.EstimatedMinutes, item.LaunchedAt != ""
	if _, found := scenario.FindByName(entries, item.Exercise); entries != nil && !found {
		note("%s from practice session %s is not in the catalog; check --tasks-dir", item.Exercise, sess.ID)
	}
	if pf == nil {
		out.RemainingMinutes = item.EstimatedMinutes
		return out
	}
	sum := practice.Summarize(sess, pf)
	out.Verified, out.Passed, out.RemainingMinutes = sum.CurrentVerified, sum.Passed, sum.RemainingMinutes
	return out
}

func homeEvaluate(snap *home.Snapshot, entries []scenario.CatalogEntry, pf *progress.File, target string, now time.Time, note func(string, ...any)) {
	var examPtr *internalexam.Definition
	if def, ok := internalexam.Resolve(target, resolveActiveExamsDirs()); ok {
		examPtr = &def
	}
	scope, ok := learning.ResolveScope(target, entries, examPtr, false)
	if !ok {
		note("target %q matches no exam or track in the catalog", target)
		return
	}
	var tel *telemetry.Profile
	if prof, err := loadTelemetryProfile(scope.Target); err == nil && prof != nil && prof.TotalEvents > 0 {
		tel = prof
	}
	in := learning.Input{
		Entries: entries, Progress: pf, Telemetry: tel, Scope: scope,
		Now: now, IncludeScaffold: true, // entries are already filtered
	}
	eval := learning.Evaluate(in)
	snap.Skills = eval.Mastery(in)
	snap.Readiness = homeReadiness(eval)
	snap.Readiness.AddTrends(in, eval)

	candidates := make([]home.Candidate, 0, len(eval.Recommendations))
	for _, rec := range eval.Recommendations {
		candidates = append(candidates, home.Candidate{Exercise: rec.Entry.Exercise.Metadata.Name, Minutes: rec.EstimatedMinutes, Reason: rec.Reason})
	}
	if snap.Session == nil {
		snap.ApplyPlan(candidates)
	}

	decision := eval.Next(pf)
	rec := &home.Recommendation{
		Action: string(decision.Action), Locked: len(decision.Locked),
		Completed: decision.Completed, Total: decision.Total,
	}
	if r := decision.Recommendation; r != nil {
		ex := r.Entry.Exercise
		rec.Exercise, rec.Title, rec.Domain = ex.Metadata.Name, ex.Metadata.DisplayTitle(), r.Domain
		rec.Readiness, rec.EstimatedMinutes = r.Readiness, r.EstimatedMinutes
		rec.Reason, rec.Reasons = r.Reason, r.Reasons
	}
	snap.Recommendation = rec
}

func homeReadiness(eval learning.Evaluation) *home.Readiness {
	r := &home.Readiness{
		Target: eval.Target, Name: eval.Name, OverallPct: eval.OverallReadinessPct,
		PassingPct: eval.PassingTargetPct, Verdict: eval.Verdict,
		Ready: eval.Ready, Rusty: eval.Rusty, Learning: eval.Learning, Unseen: eval.Unseen, Total: eval.Total,
	}
	if len(eval.Domains) > 1 {
		weakest, best := -1, -1
		for i, d := range eval.Domains {
			if d.Total == 0 {
				continue
			}
			if weakest < 0 || d.ReadinessPct < eval.Domains[weakest].ReadinessPct {
				weakest = i
			}
			best = max(best, d.ReadinessPct)
		}
		// Naming a weakest domain only helps once the domains differ.
		if weakest >= 0 && eval.Domains[weakest].ReadinessPct < best {
			r.Weakest, r.WeakestPct = eval.Domains[weakest].Domain, eval.Domains[weakest].ReadinessPct
		}
	}
	return r
}

// homeArcadeWhy summarizes arcade personal bests without writing anything.
func homeArcadeWhy(gymDir string) string {
	const fallback = "Offline hex-packet drills; results stay out of readiness."
	// Arcade follows the configured learner state, not a session's pinned file:
	// arcade runs are not part of practice sessions.
	learnerState, _ := resolveProgressFile()
	report, err := arcade.LoadProgress(gymDir, arcade.ProgressOptions{RecentLimit: 1, LearnerState: learnerState})
	if err != nil || report == nil || !report.HasData {
		return fallback
	}
	why := fmt.Sprintf("Best score %d", report.Bests.BestScore)
	if len(report.Recent) > 0 {
		if t, err := time.Parse(time.RFC3339Nano, report.Recent[0].CompletedAt); err == nil {
			why += " · last played " + t.UTC().Format("2006-01-02")
		}
	}
	return why + "; results stay out of readiness."
}

package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"gymctl/internal/exam"
	"gymctl/internal/focus"
	"gymctl/internal/learner"
	"gymctl/internal/learning"
	"gymctl/internal/practice"
	"gymctl/internal/progress"
	"gymctl/internal/scenario"
)

func lessonPath() (string, error) {
	dir, err := resolveGymDir()
	if err != nil {
		return "", err
	}
	if err := strictExamLockAt(dir, "lessons, guided practice and learner evidence are", nowUTC()); err != nil {
		return "", err
	}
	if _, err := exam.LoadActiveSession(dir); err == nil {
		return "", fmt.Errorf("finish the active exam before using learner memory")
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	path, err := resolveProgressFile()
	if err != nil {
		return "", err
	}
	sess, err := practice.Load(dir)
	if errors.Is(err, practice.ErrNoSession) {
		return path, nil
	}
	if err != nil {
		return "", err
	}
	if progressFile != "" {
		abs, err := absProgressPath(path)
		if err != nil {
			return "", err
		}
		if abs != sess.ProgressFile {
			return "", fmt.Errorf("active practice uses another learner file")
		}
	}
	return sess.ProgressFile, nil
}

func learnerReport(ctx context.Context, path, name string) (learner.Report, error) {
	var empty learner.Report
	sessions, err := learner.History(ctx, path, name)
	if err != nil {
		return empty, err
	}
	b, err := focus.Load(path)
	if err != nil {
		return empty, err
	}
	return reportFromBook(path, name, b, sessions)
}

func lessonEntries(b *focus.Book) ([]scenario.CatalogEntry, error) {
	entries, err := loadCatalogEntries()
	if err != nil {
		return nil, err
	}
	for _, design := range b.Designs {
		ex, err := design.Exercise()
		if err != nil {
			return nil, err
		}
		if _, exists := scenario.FindByName(entries, ex.Metadata.Name); exists {
			return nil, fmt.Errorf("duplicate guided exercise %s", ex.Metadata.Name)
		}
		entries = append(entries, scenario.CatalogEntry{Exercise: ex})
	}
	return entries, nil
}

func reportFromBook(path, name string, b *focus.Book, sessions []learner.Session) (learner.Report, error) {
	var empty learner.Report
	pf, err := progress.Preview(path)
	if err != nil {
		return empty, err
	}
	entries, err := lessonEntries(b)
	if err != nil {
		return empty, err
	}
	var fields []learner.Field
	found := name == ""
	for _, entry := range entries {
		ex := entry.Exercise
		if name != "" && name != ex.Metadata.Name {
			continue
		}
		found = true
		if locked, _ := learning.IsLocked(ex, pf); locked || scenario.IsScaffold(ex) {
			continue
		}
		h := b.For(ex.Metadata.Name)
		keys, byKey := focusFields(ex)
		for _, k := range keys {
			f := byKey[k]
			fields = append(fields, learner.Field{Exercise: ex.Metadata.Name, Key: k, Skill: f.Skill, BuildsOn: f.BuildsOn, BuildsOnSkill: ex.Spec.Answers.BuildsOnSkill(f), Evidence: h.Fields[k], Active: h.Active != nil && h.Active.Field == k})
		}
	}
	if !found && len(sessions) == 0 {
		return empty, fmt.Errorf("exercise not found: %s", name)
	}
	return learner.Plan(fields, sessions, practiceNow()), nil
}

// lessonSkillPlan orders skills for `gymctl lesson --plan`.
func lessonSkillPlan(path, track, exercise string) (skillPlan, error) {
	b, err := focus.Load(path)
	if err != nil {
		return skillPlan{}, err
	}
	if track == "" && exercise != "" {
		entries, err := lessonEntries(b)
		if err != nil {
			return skillPlan{}, err
		}
		if entry, ok := scenario.FindByName(entries, exercise); ok {
			track = entry.Exercise.Metadata.Track
		}
	}
	return buildSkillPlan(path, b, track, nil)
}

func printStep(out io.Writer, s *learner.Step) {
	if s == nil {
		fmt.Fprintln(out, "No focused steps available now. Check gymctl focus --due or return to full practice.")
		return
	}
	fmt.Fprintf(out, "%s · %s / %s\n%s\n", s.Kind, s.Exercise, s.Field, s.Reason)
	if s.Question != "" {
		fmt.Fprintln(out, s.Question)
	}
	if s.Reflection != "" {
		fmt.Fprintln(out, s.Reflection)
	}
}

func newLearnerCmd() *cobra.Command {
	var forget bool
	cmd := &cobra.Command{
		Use:   "learner [exercise]",
		Short: "Inspect saved observations, field evidence and the next lesson step",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := ""
			if len(args) > 0 {
				name = args[0]
			}
			path, err := lessonPath()
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if forget {
				if err := learner.Forget(cmd.Context(), path, name); err != nil {
					return err
				}
				if isJSONOutput() {
					return writeJSON(out, map[string]string{"forgotten": name})
				}
				fmt.Fprintln(out, "Cleared saved observation summaries for", name)
				return nil
			}
			r, err := learnerReport(cmd.Context(), path, name)
			if err != nil {
				return err
			}
			if isJSONOutput() {
				return writeJSON(out, r)
			}
			printStep(out, r.Next)
			for _, skill := range r.Skills {
				fmt.Fprintf(out, "%s · first try in %d exercises · delayed review passed in %d · due in %d", skill.Name, len(skill.FirstTry), len(skill.Reviewed), len(skill.Due))
				if len(skill.Prerequisites) > 0 {
					fmt.Fprint(out, " · builds on ", strings.Join(skill.Prerequisites, ", "))
				}
				fmt.Fprintln(out)
			}
			for _, name := range slices.Sorted(maps.Keys(r.Teaching)) {
				fmt.Fprintln(out, "Teaching outcomes ·", name, "· last 10 sessions")
				for _, p := range r.Teaching[name] {
					fmt.Fprintln(out, " ", p)
				}
			}
			fmt.Fprintln(out, "Remembered sessions", len(r.Sessions))
			for _, s := range r.Sessions {
				fmt.Fprintf(out, "%s  %s · %d submissions · %d nonzero (%d filter) · longest run %d · %d returns to zero · %d checks · %d hints · %d coach requests\n", s.Ended.Format(time.RFC3339), s.Exercise, s.Commands, s.Nonzero, s.FilterNonzero, s.Longest, s.Recoveries, s.Checks, s.Hints, s.Questions)
			}
			for _, f := range r.Fields {
				fmt.Fprintf(out, "%s / %s  %s", f.Exercise, f.Key, f.Skill)
				if f.BuildsOn != "" {
					fmt.Fprint(out, " · builds on ", f.BuildsOn)
				}
				if e := f.Evidence; e != nil {
					fmt.Fprintf(out, " · %s · %d misses · %d corrected · %d first try", e.Stage, e.Misses, e.Corrections, e.FirstTry)
					if e.ProbeMisses+e.ProbePasses > 0 {
						fmt.Fprintf(out, " · intermediate checks %d/%d", e.ProbePasses, e.ProbePasses+e.ProbeMisses)
					}
					if e.Due != nil {
						fmt.Fprint(out, " · review ", e.Due.Format(time.RFC3339))
					}
				}
				fmt.Fprintln(out)
			}
			for _, exercise := range slices.Sorted(maps.Keys(r.Reflections)) {
				if r.Next == nil || r.Next.Exercise != exercise {
					fmt.Fprintln(out, exercise, r.Reflections[exercise])
				}
			}
			return nil
		}}
	cmd.Flags().BoolVar(&forget, "forget", false, "Clear observation and teaching counts for the named exercise only")
	return cmd
}

func newLessonCmd() *cobra.Command {
	var plan, check bool
	var track string
	cmd := &cobra.Command{
		Use:   "lesson [exercise]",
		Short: "Choose and launch a focused step from your current evidence",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := ""
			if len(args) > 0 {
				name = args[0]
			}
			path, err := lessonPath()
			if err != nil {
				return err
			}
			r, err := learnerReport(cmd.Context(), path, name)
			if err != nil {
				return err
			}
			if check && name == "" {
				active := 0
				for _, f := range r.Fields {
					if f.Active {
						active++
					}
				}
				if active > 1 {
					return fmt.Errorf("multiple repetitions open; specify an exercise to check")
				}
			}
			if check && (r.Next == nil || r.Next.Kind != "resume") {
				return fmt.Errorf("start a repetition with gymctl lesson first")
			}
			if plan || r.Next == nil {
				// The skill plan covers the named track, or the track of the
				// named exercise, or everything installed.
				skills, err := lessonSkillPlan(path, track, name)
				if err != nil && track != "" {
					return err
				}
				if isJSONOutput() {
					if track != "" {
						return writeJSON(cmd.OutOrStdout(), map[string]any{"next": r.Next, "plan": skills})
					}
					return writeJSON(cmd.OutOrStdout(), r.Next)
				}
				printStep(cmd.OutOrStdout(), r.Next)
				if plan && err == nil {
					printSkillPlan(cmd.OutOrStdout(), skills, 12)
				}
				return nil
			}
			if !isJSONOutput() {
				printStep(cmd.OutOrStdout(), r.Next)
			}
			prev := progressFile
			progressFile = path
			defer func() { progressFile = prev }()
			o := focusOptions{field: r.Next.Field, check: check, lesson: r.Next, scope: name}
			return o.run(cmd, []string{r.Next.Exercise})
		}}
	cmd.Flags().BoolVar(&plan, "plan", false, "Preview the next step without starting it")
	cmd.Flags().BoolVar(&check, "check", false, "Check the active repetition and recommend the next step")
	cmd.Flags().StringVar(&track, "track", "", "With --plan, order this track's skills by prerequisites, evidence, due reviews and weak topics (for example gx-ia)")
	cmd.MarkFlagsMutuallyExclusive("plan", "check")
	return cmd
}

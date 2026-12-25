package cli

import (
	"context"
	"fmt"
	"io"
	"strings"

	"gymctl/internal/focus"
	"gymctl/internal/learner"
	"gymctl/internal/learning"
	"gymctl/internal/scenario"
)

// fieldSkills returns the skills labelled on answer fields of the exercises
// in scope, with the focused-practice evidence recorded for each. Mastery in
// gymctl skills is counted per exercise; this is the finer, per-answer view.
func fieldSkills(ctx context.Context, in learning.Input) []learner.Skill {
	path, err := lessonPath()
	if err != nil {
		return nil
	}
	report, err := learnerReport(ctx, path, "")
	if err != nil {
		return nil
	}
	inScope := map[string]bool{}
	for _, f := range report.Fields {
		if entry, ok := scenario.FindByName(in.Entries, f.Exercise); ok && learning.MatchesScope(entry.Exercise, in.Scope) {
			inScope[f.Skill] = true
		}
	}
	var skills []learner.Skill
	for _, s := range report.Skills {
		if inScope[s.Name] {
			skills = append(skills, s)
		}
	}
	return skills
}

func printFieldSkills(out io.Writer, skills []learner.Skill) {
	if len(skills) == 0 {
		return
	}
	fmt.Fprintln(out, "\nAnswer-field skills · focused practice on fresh data")
	fmt.Fprintf(out, "  %-24s %9s %8s %4s  %s\n", "Skill", "First try", "Reviewed", "Due", "Builds on")
	for _, s := range skills {
		fmt.Fprintf(out, "  %-24s %9d %8d %4d  %s\n", s.Name, len(s.FirstTry), len(s.Reviewed), len(s.Due), strings.Join(s.Prerequisites, ", "))
	}
	fmt.Fprintln(out, "  Counts are exercises. Run gymctl lesson for the next step or gymctl learner for each field.")
}

// scopeSkillPlan orders the answer-field skills of an exam or track scope for
// `gymctl skills`.
func scopeSkillPlan(in learning.Input) (skillPlan, error) {
	path, err := lessonPath()
	if err != nil {
		return skillPlan{}, err
	}
	b, err := focus.Load(path)
	if err != nil {
		return skillPlan{}, err
	}
	names := map[string]bool{}
	for _, entry := range in.Entries {
		if learning.MatchesScope(entry.Exercise, in.Scope) {
			names[entry.Exercise.Metadata.Name] = true
		}
	}
	return buildSkillPlan(path, b, in.Scope.Target, func(exercise string) bool { return names[exercise] })
}

package cli

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"gymctl/internal/focus"
	"gymctl/internal/instruction"
	"gymctl/internal/learner"
	"gymctl/internal/learning"
)

// skillRoute points a goal at focused practice on one skill that an installed
// exercise teaches.
type skillRoute struct {
	Skill         string   `json:"skill"`
	Exercise      string   `json:"exercise"`
	Field         string   `json:"field"`
	Command       string   `json:"command"`
	Prerequisites []string `json:"prerequisites,omitempty"`
	score         int
}

type goalRoute struct {
	Goal    string       `json:"goal"`
	Message string       `json:"message"`
	Skills  []skillRoute `json:"skills"`
}

// goalStopWords carry no information about which skill a goal names.
var goalStopWords = []string{
	"a", "an", "and", "at", "by", "for", "from", "how", "i", "in", "is", "it", "learn", "me", "my",
	"of", "on", "or", "practice", "practise", "teach", "the", "to", "use", "using", "want", "with",
}

func goalTerms(text string) []string {
	var terms []string
	for _, word := range instruction.Words(text) {
		if slices.Contains(goalStopWords, word) {
			continue
		}
		if len(word) > 3 {
			word = strings.TrimSuffix(word, "s")
		}
		terms = append(terms, word)
	}
	return terms
}

// matchGoalSkills ranks skills by the goal words found in the skill id, which
// count double, and in the tags of the exercise that teaches it.
func matchGoalSkills(goal string, fields []learner.Field, skills []learner.Skill, tags map[string][]string) []skillRoute {
	words := goalTerms(goal)
	overlap := func(text string) int {
		n := 0
		for _, term := range goalTerms(text) {
			if slices.Contains(words, term) {
				n++
			}
		}
		return n
	}
	bySkill := map[string]*skillRoute{}
	var routes []*skillRoute
	for _, f := range fields {
		if f.Skill == "" {
			continue
		}
		score := 2*overlap(f.Skill) + overlap(strings.Join(tags[f.Exercise], " "))
		if score == 0 {
			continue
		}
		r := bySkill[f.Skill]
		if r == nil {
			r = &skillRoute{Skill: f.Skill}
			bySkill[f.Skill] = r
			routes = append(routes, r)
		}
		// Authored order breaks ties, so the first exercise teaching it wins.
		if score > r.score {
			r.score, r.Exercise, r.Field = score, f.Exercise, f.Key
			r.Command = fmt.Sprintf("gymctl focus %s --field %s", f.Exercise, f.Key)
		}
	}
	slices.SortStableFunc(routes, func(a, b *skillRoute) int { return cmp.Compare(b.score, a.score) })
	var result []skillRoute
	for _, r := range routes[:min(len(routes), 5)] {
		for _, s := range skills {
			if s.Name == r.Skill {
				r.Prerequisites = s.Prerequisites
			}
		}
		result = append(result, *r)
	}
	return result
}

// routeGoal answers a goal no generated activity covers. It changes nothing:
// the saved goal, if any, stays where it was.
func routeGoal(cmd *cobra.Command, path string, b *focus.Book, goal string, packet bool) error {
	report, err := reportFromBook(path, "", b, nil)
	if err != nil {
		return err
	}
	entries, err := lessonEntries(b)
	if err != nil {
		return err
	}
	tags := map[string][]string{}
	for _, entry := range entries {
		tags[entry.Exercise.Metadata.Name] = learning.Skills(entry.Exercise)
	}
	routes := matchGoalSkills(goal, report.Fields, report.Skills, tags)
	if len(routes) == 0 {
		if packet {
			return fmt.Errorf("no matching activity: generated activities only cover delimited text, and no unlocked exercise labels an answer field with a skill matching this packet goal. Add a pack with gymctl pack add, or check gymctl learner for the skills available")
		}
		return instruction.ErrNoActivity
	}
	route := goalRoute{Goal: goal, Skills: routes, Message: "No generated activity covers this goal. Installed exercises teach matching skills on fresh data."}
	if isJSONOutput() {
		return writeJSON(cmd.OutOrStdout(), route)
	}
	out := cmd.OutOrStdout()
	fmt.Fprintln(out, "Learn ·", goal)
	fmt.Fprintln(out, route.Message)
	for _, r := range routes {
		fmt.Fprintf(out, "  %-24s %s", r.Skill, r.Command)
		if len(r.Prerequisites) > 0 {
			fmt.Fprint(out, "  · builds on ", strings.Join(r.Prerequisites, ", "))
		}
		fmt.Fprintln(out)
	}
	fmt.Fprintf(out, "Start one with gymctl learn %s, or run gymctl lesson --plan to see every skill in teaching order, prerequisites first.\n", routes[0].Skill)
	return nil
}

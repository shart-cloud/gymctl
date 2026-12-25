package learner

import (
	"fmt"
	"slices"
	"strings"

	"gymctl/internal/instruction"
	"gymctl/internal/pack"
)

// PromptCounts holds aggregate results for one kind of intervention. An
// unresolved prompt is shown but has neither a positive nor a negative result.
type PromptCounts struct {
	Context  string `json:"context"`
	Move     string `json:"move"`
	Shown    int    `json:"shown"`
	Progress int    `json:"progress"`
	Setbacks int    `json:"setbacks"`
}

type Teaching []PromptCounts

func (t *Teaching) Counts(context, move string) *PromptCounts {
	for i, p := range *t {
		if p.Context == context && p.Move == move {
			return &(*t)[i]
		}
	}
	*t = append(*t, PromptCounts{Context: context, Move: move})
	return &(*t)[len(*t)-1]
}

func (t Teaching) validate() error {
	seen := map[[2]string]bool{}
	for _, p := range t {
		valid := false
		switch p.Context {
		case "filter", "shell":
			valid = p.Move == "predict" || p.Move == "isolate" || (p.Context == "filter" && p.Move == "match")
		case "checks":
			valid = p.Move == "offer-demo" || p.Move == "compare" || p.Move == "isolate" || demoMove(p.Move)
		}
		key := [2]string{p.Context, p.Move}
		if !valid || seen[key] || p.Shown < 1 || p.Shown > 1_000_000 || p.Progress < 0 || p.Setbacks < 0 || p.Progress > p.Shown || p.Setbacks > p.Shown-p.Progress {
			return fmt.Errorf("invalid teaching counts")
		}
		seen[key] = true
	}
	return nil
}

// demoMove reports whether a move records a worked example: "demo-" and the
// id of a built-in skill or of a skill in a pack's catalog.
func demoMove(move string) bool {
	skill, ok := strings.CutPrefix(move, "demo-")
	return ok && (instruction.IsBuiltinSkill(skill) || pack.ValidSkillID(skill))
}

type Pattern struct {
	PromptCounts
	Sessions int `json:"resolvedSessions"`
}

type Patterns []Pattern

// SummarizeTeaching expects newest first, already scoped to one exercise.
func SummarizeTeaching(history []Session) Patterns {
	var out Patterns
	for _, s := range history[:min(10, len(history))] {
		for _, p := range s.Teaching {
			i := slices.IndexFunc(out, func(a Pattern) bool { return a.Context == p.Context && a.Move == p.Move })
			if i < 0 {
				i = len(out)
				out = append(out, Pattern{PromptCounts: PromptCounts{Context: p.Context, Move: p.Move}})
			}
			out[i].Shown += p.Shown
			out[i].Progress += p.Progress
			out[i].Setbacks += p.Setbacks
			if p.Progress+p.Setbacks > 0 {
				out[i].Sessions++
			}
		}
	}
	return out
}

func (p Pattern) String() string {
	signal := "returns to zero"
	if p.Context == "checks" {
		signal = "higher scores"
	}
	return fmt.Sprintf("%s · %s · %d shown · %d %s · %d repeated setbacks · %d unresolved · %d sessions with outcomes", p.Context, p.Move, p.Shown, p.Progress, signal, p.Setbacks, p.Shown-p.Progress-p.Setbacks, p.Sessions)
}

// Suggest requires resolved observations in multiple sessions. Prefer a
// positive pattern, or rotate away from a repeatedly unproductive prompt.
func (ps Patterns) Suggest(context, previous string, choices []string) string {
	avoid := map[string]bool{}
	best := ""
	var score float64
	for _, p := range ps {
		if p.Context != context || p.Sessions < 2 || !slices.Contains(choices, p.Move) {
			continue
		}
		if p.Setbacks >= 2*p.Progress {
			avoid[p.Move] = true
		}
		if p.Move == previous || p.Progress < 2*p.Setbacks {
			continue
		}
		rate := float64(p.Progress+1) / float64(p.Progress+p.Setbacks+2)
		if rate > score {
			best, score = p.Move, rate
		}
	}
	if best != "" {
		return best
	}
	if len(avoid) > 0 {
		for _, move := range choices {
			if !avoid[move] && move != previous {
				return move
			}
		}
	}
	return ""
}

package learner

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
)

// CatalogSkill is what a pack's skill catalog says about one skill.
type CatalogSkill struct {
	ID            string
	Title         string
	Description   string
	Tool          string
	Prerequisites []string
	CoachNotes    string
	Reference     []string
	Demo          bool
}

// Skill plan statuses, in the order the plan lists them.
const (
	SkillResume   = "resume"
	SkillReview   = "review"
	SkillRepeat   = "repeat"
	SkillNew      = "new"
	SkillTransfer = "transfer"
	SkillBlocked  = "blocked"
	SkillSolid    = "solid"
)

// SkillStep is one skill in the order a tutor should teach it. Exercise and
// Field say where to practise it next; they are empty for a solid skill.
type SkillStep struct {
	Skill       string `json:"skill"`
	Title       string `json:"title,omitempty"`
	Tool        string `json:"tool,omitempty"`
	Description string `json:"description,omitempty"`
	Status      string `json:"status"`
	Reason      string `json:"reason"`
	Exercise    string `json:"exercise,omitempty"`
	Field       string `json:"field,omitempty"`
	// Prerequisites come from the catalog. Unmet lists those with no
	// first-try pass that an installed exercise can practise; Unpractisable
	// lists those no focused repetition covers, which a quiz can still probe.
	Prerequisites []string `json:"prerequisites,omitempty"`
	Unmet         []string `json:"unmetPrerequisites,omitempty"`
	Unpractisable []string `json:"unpractisablePrerequisites,omitempty"`
	// WeakTopics are weak telemetry topics that name this skill or its tool.
	WeakTopics []string `json:"weakTopics,omitempty"`
	FirstTry   []string `json:"firstTry,omitempty"`
	Reviewed   []string `json:"reviewed,omitempty"`
	Due        []string `json:"due,omitempty"`
	Demo       bool     `json:"demo,omitempty"`
	CoachNotes string   `json:"coachNotes,omitempty"`
	Reference  []string `json:"reference,omitempty"`
}

// SkillPlanInput is everything PlanSkills decides from.
type SkillPlanInput struct {
	// Catalog is the installed packs' skills in authored order. A skill that
	// only answer fields name is planned without prerequisites.
	Catalog []CatalogSkill
	// Fields are all unlocked focus fields with their evidence.
	Fields []Field
	// InScope limits the plan to skills practised by these exercises. Evidence
	// from every exercise still satisfies a prerequisite. Nil means all.
	InScope func(exercise string) bool
	// Weak maps a skill to the weak telemetry topics that point at it.
	Weak map[string][]string
	Now  time.Time
}

// PickField chooses where to practise a skill among fields that all teach it:
// an unfinished repetition first, then a due review, a missed field, a field
// never tried and finally extra practice on a passed one. Authored order
// breaks ties. busy names exercises with a repetition open on another field,
// which cannot start a second one.
func PickField(fields []Field, busy map[string]bool, now time.Time) (Field, string, bool) {
	best, bestRank, bestMisses := -1, 0, 0
	kinds := []string{"", "extra", SkillNew, SkillRepeat, SkillReview, SkillResume}
	for i, f := range fields {
		rank, misses := 0, 0
		e := f.Evidence
		switch {
		case f.Active:
			rank = 5
		case busy[f.Exercise]:
			continue
		case e.Ready(now):
			rank = 4
		case e != nil && e.Stage == "practice":
			rank, misses = 3, e.Misses+e.ProbeMisses
		case e == nil:
			rank = 2
		default:
			rank = 1
		}
		if rank > bestRank || rank == bestRank && misses > bestMisses {
			best, bestRank, bestMisses = i, rank, misses
		}
	}
	if best < 0 {
		return Field{}, "", false
	}
	return fields[best], kinds[bestRank], true
}

// ReadyFirst reorders candidate fields so that those whose buildsOn is
// satisfied, or that build on nothing, come before fields that still depend
// on an unpractised field or skill. Authored order is kept within each group,
// so PickField breaks its ties in favour of a field the learner is ready for.
func ReadyFirst(candidates, all []Field) []Field {
	type ref struct{ exercise, key string }
	passed := map[ref]bool{}
	demonstrated := map[string]bool{}
	for _, f := range all {
		if practiced(f) {
			passed[ref{f.Exercise, f.Key}] = true
			demonstrated[f.Skill] = true
		}
	}
	var ready, waiting []Field
	for _, f := range candidates {
		switch {
		case f.BuildsOn == "",
			f.BuildsOnSkill != "" && demonstrated[f.BuildsOnSkill],
			f.BuildsOnSkill == "" && passed[ref{f.Exercise, f.BuildsOn}]:
			ready = append(ready, f)
		default:
			waiting = append(waiting, f)
		}
	}
	return append(ready, waiting...)
}

// BusyExercises names the exercises with an open repetition, which accept no
// second repetition on another field until it is checked or discarded.
func BusyExercises(fields []Field) map[string]bool {
	busy := map[string]bool{}
	for _, f := range fields {
		if f.Active {
			busy[f.Exercise] = true
		}
	}
	return busy
}

// PlanSkills orders the skills a learner can practise: unfinished work, due
// reviews and missed skills first, then new skills whose prerequisites have a
// first-try pass (in catalog prerequisite order), then skills to transfer to a
// second exercise, then skills still blocked by a prerequisite, and solid
// skills last. Within a group, skills that weak telemetry topics point at come
// first.
func PlanSkills(in SkillPlanInput) []SkillStep {
	catalog := map[string]CatalogSkill{}
	for _, s := range in.Catalog {
		if _, dup := catalog[s.ID]; !dup {
			catalog[s.ID] = s
		}
	}
	order := prerequisiteOrder(in.Catalog)
	position := map[string]int{}
	for i, id := range order {
		position[id] = i
	}
	bySkill := map[string][]Field{}
	scoped := map[string][]Field{}
	demonstrated := map[string]bool{}
	var names []string
	for _, f := range in.Fields {
		if f.Skill == "" {
			continue
		}
		bySkill[f.Skill] = append(bySkill[f.Skill], f)
		if practiced(f) {
			demonstrated[f.Skill] = true
		}
		if in.InScope != nil && !in.InScope(f.Exercise) {
			continue
		}
		if _, seen := scoped[f.Skill]; !seen {
			names = append(names, f.Skill)
			if _, known := position[f.Skill]; !known {
				position[f.Skill] = len(position)
			}
		}
		scoped[f.Skill] = append(scoped[f.Skill], f)
	}
	summaries := map[string]Skill{}
	for _, s := range summarizeSkills(in.Fields, in.Now) {
		summaries[s.Name] = s
	}
	busy := BusyExercises(in.Fields)
	rank := map[string]int{SkillResume: 0, SkillReview: 1, SkillRepeat: 2, SkillNew: 3, SkillTransfer: 4, SkillBlocked: 5, SkillSolid: 6}
	steps := make([]SkillStep, 0, len(names))
	for _, name := range names {
		meta := catalog[name]
		sum := summaries[name]
		step := SkillStep{
			Skill: name, Title: meta.Title, Tool: meta.Tool, Description: meta.Description,
			Prerequisites: meta.Prerequisites, WeakTopics: in.Weak[name],
			FirstTry: sum.FirstTry, Reviewed: sum.Reviewed, Due: sum.Due,
			Demo: meta.Demo, CoachNotes: meta.CoachNotes, Reference: meta.Reference,
		}
		if _, known := catalog[name]; !known {
			// Without a catalog entry the only prerequisites are the ones
			// answer fields declare with buildsOn.
			step.Prerequisites = sum.Prerequisites
		}
		for _, p := range step.Prerequisites {
			switch {
			case demonstrated[p]:
			case len(bySkill[p]) > 0:
				step.Unmet = append(step.Unmet, p)
			default:
				step.Unpractisable = append(step.Unpractisable, p)
			}
		}
		scoped[name] = ReadyFirst(scoped[name], in.Fields)
		field, kind, ok := PickField(scoped[name], busy, in.Now)
		if ok && kind == SkillNew && demonstrated[name] {
			// A second field of an exercise already passed is not a new setting.
			kind = "extra"
			for _, f := range scoped[name] {
				if f.Evidence == nil && !busy[f.Exercise] && !slices.Contains(sum.FirstTry, f.Exercise) {
					field, kind = f, SkillTransfer
					break
				}
			}
		}
		if ok {
			step.Exercise, step.Field = field.Exercise, field.Key
		}
		switch {
		case !ok:
			step.Status = SkillBlocked
			step.Reason = "Every exercise that practises this skill has another repetition open. Check or discard it first."
		case kind == SkillResume:
			step.Status, step.Reason = SkillResume, "A repetition is open. Finish it on the same data."
		case kind == SkillReview:
			step.Status, step.Reason = SkillReview, "The delayed review is due. Let the learner try fresh data without help."
		case kind == SkillRepeat:
			step.Status = SkillRepeat
			step.Reason = "Recent misses or a corrected answer. Repeat on fresh data until a first-try pass."
		case kind == SkillTransfer:
			step.Status = SkillTransfer
			step.Reason = fmt.Sprintf("Passed on the first try in %s. Try it in %s, a different setting.", strings.Join(sum.FirstTry, ", "), field.Exercise)
		case kind == SkillNew && len(step.Unmet) > 0:
			step.Status = SkillBlocked
			step.Reason = "Teach " + strings.Join(step.Unmet, ", ") + " first: no first-try pass on it yet."
		case kind == SkillNew:
			step.Status, step.Reason = SkillNew, "Not practised yet and its prerequisites are in place. Establish a first-try baseline."
			if len(step.Unpractisable) > 0 {
				step.Reason += " No drill practises " + strings.Join(step.Unpractisable, ", ") + "; probe it with a question first."
			}
		default:
			step.Status, step.Exercise, step.Field = SkillSolid, "", ""
			step.Reason = "First-try pass recorded and no review is due. Extra practice is optional."
		}
		steps = append(steps, step)
	}
	slices.SortStableFunc(steps, func(a, b SkillStep) int {
		return cmp.Or(
			cmp.Compare(rank[a.Status], rank[b.Status]),
			cmp.Compare(min(len(b.WeakTopics), 1), min(len(a.WeakTopics), 1)),
			cmp.Compare(position[a.Skill], position[b.Skill]),
		)
	})
	return steps
}

// prerequisiteOrder lists catalog ids so that every skill follows its
// prerequisites, otherwise keeping authored order. A cycle is broken where it
// is first met; `gymctl author verify` reports it to the author.
func prerequisiteOrder(catalog []CatalogSkill) []string {
	byID := map[string]CatalogSkill{}
	for _, s := range catalog {
		byID[s.ID] = s
	}
	var order []string
	seen := map[string]bool{}
	var visit func(id string)
	visit = func(id string) {
		if seen[id] {
			return
		}
		seen[id] = true
		for _, p := range byID[id].Prerequisites {
			if _, ok := byID[p]; ok {
				visit(p)
			}
		}
		order = append(order, id)
	}
	for _, s := range catalog {
		visit(s.ID)
	}
	return order
}

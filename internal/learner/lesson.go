package learner

import (
	"fmt"
	"time"

	"gymctl/internal/focus"
)

type Field struct {
	Exercise string          `json:"exercise"`
	Key      string          `json:"field"`
	Skill    string          `json:"skill,omitempty"`
	BuildsOn string          `json:"buildsOn,omitempty"`
	Evidence *focus.Evidence `json:"evidence,omitempty"`
	Active   bool            `json:"active,omitempty"`
}

type Step struct {
	Question   string `json:"question,omitempty"`
	Exercise   string `json:"exercise"`
	Field      string `json:"field"`
	Kind       string `json:"kind"`
	Reason     string `json:"reason"`
	Reflection string `json:"reflection,omitempty"`
}

type Report struct {
	Teaching    map[string]Patterns `json:"teaching,omitempty"`
	Skills      []Skill             `json:"skills,omitempty"`
	Sessions    []Session           `json:"sessions,omitempty"`
	Fields      []Field             `json:"fields,omitempty"`
	Reflections map[string]string   `json:"reflections,omitempty"`
	Next        *Step               `json:"next,omitempty"`
}

// Plan chooses one activity at a time so a retry, correction, or delayed
// review can change the next decision without editing a saved practice plan.
func Plan(fields []Field, sessions []Session, now time.Time) Report {
	r := Report{Teaching: make(map[string]Patterns), Skills: summarizeSkills(fields, now), Sessions: sessions, Fields: fields, Reflections: map[string]string{}}
	grouped := map[string][]Session{}
	for _, s := range sessions {
		grouped[s.Exercise] = append(grouped[s.Exercise], s)
	}
	for name, history := range grouped {
		if patterns := SummarizeTeaching(history); len(patterns) > 0 {
			r.Teaching[name] = patterns
		}
		if q := Reflection(history); q != "" {
			r.Reflections[name] = q
		}
	}
	type id struct{ exercise, key string }
	index := map[id]Field{}
	demonstrated := map[string]string{}
	for _, f := range fields {
		index[id{f.Exercise, f.Key}] = f
		if f.Skill != "" && practiced(f) {
			demonstrated[f.Skill] = f.Exercise
		}
	}
	priority, misses := 0, 0
	for _, f := range fields {
		e := f.Evidence
		rank, n := 0, 0
		var kind, reason string
		switch {
		case f.Active:
			rank, kind, reason = 6, "resume", "Continue the unfinished repetition on the same data."
		case e.Ready(now):
			rank, kind, reason = 5, "review", "The delayed review is due. Try fresh data without help."
		case e != nil && e.Stage == "practice":
			rank, kind, n = 4, "repeat", e.Misses
			reason = fmt.Sprintf("%d missed full checks and %d corrected repetitions. Try a fresh example.", n, e.Corrections)
			if e.ProbeMisses > 0 {
				reason = "An intermediate check missed this field. Try it separately on fresh data."
			} else if n == 0 && e.Corrections == 0 {
				reason = "Try this field on fresh data without assistance."
			}
		case e != nil:
			continue
		case demonstrated[f.Skill] != "" && demonstrated[f.Skill] != f.Exercise:
			rank, kind, reason = 3, "transfer", fmt.Sprintf("You passed %s on the first try in %s. Try it in another setting.", f.Skill, demonstrated[f.Skill])
		case r.Reflections[f.Exercise] != "":
			rank, kind, reason = 2, "reflect", "Test your prediction on a short repetition."
		default:
			rank, kind, reason = 1, "baseline", "Establish a first-try baseline on a new field."
		}
		if rank < priority || rank == priority && n <= misses {
			continue
		}
		question := ""
		if kind == "repeat" && n >= 2 && f.BuildsOn != "" {
			question = fmt.Sprintf("After %d missed checks on %s, can you still solve %s on its own? Compare that result with the combined task.", n, f.Key, f.BuildsOn)
		}
		if rank < 5 {
			for f.BuildsOn != "" {
				base, ok := index[id{f.Exercise, f.BuildsOn}]
				if !ok || practiced(base) {
					break
				}
				rankKey := f.Key
				f = base
				kind, reason = "foundation", fmt.Sprintf("Try %s separately before %s. Does the intermediate result match your prediction?", f.Key, rankKey)
			}
		}
		priority, misses = rank, n
		r.Next = &Step{Question: question, Exercise: f.Exercise, Field: f.Key, Kind: kind, Reason: reason, Reflection: r.Reflections[f.Exercise]}
	}
	return r
}

func practiced(f Field) bool {
	return f.Evidence != nil && (f.Evidence.Stage == "scheduled" || f.Evidence.Stage == "reviewed")
}

package learner

import (
	"maps"
	"slices"
	"time"
)

// Skill keeps the exercise names behind each count. Multiple fields in one
// exercise never create evidence of transfer to another setting.
type Skill struct {
	Name          string   `json:"name"`
	Prerequisites []string `json:"prerequisites,omitempty"`
	FirstTry      []string `json:"firstTry,omitempty"`
	Reviewed      []string `json:"reviewed,omitempty"`
	Due           []string `json:"due,omitempty"`
}

func summarizeSkills(fields []Field, now time.Time) []Skill {
	byName := map[string]*Skill{}
	type ref struct{ exercise, key string }
	labels := map[ref]string{}
	for _, f := range fields {
		labels[ref{f.Exercise, f.Key}] = f.Skill
	}
	for _, f := range fields {
		if f.Skill == "" {
			continue
		}
		s := byName[f.Skill]
		if s == nil {
			s = &Skill{Name: f.Skill}
			byName[f.Skill] = s
		}
		base := f.BuildsOnSkill
		if base == "" {
			base = labels[ref{f.Exercise, f.BuildsOn}]
		}
		if base != "" && base != s.Name {
			s.Prerequisites = append(s.Prerequisites, base)
		}
		if !practiced(f) {
			continue
		}
		s.FirstTry = append(s.FirstTry, f.Exercise)
		if f.Evidence.Ready(now) {
			s.Due = append(s.Due, f.Exercise)
		}
		if f.Evidence.Stage == "reviewed" {
			s.Reviewed = append(s.Reviewed, f.Exercise)
		}
	}
	var result []Skill
	for _, name := range slices.Sorted(maps.Keys(byName)) {
		s := byName[name]
		s.Prerequisites = distinct(s.Prerequisites)
		s.FirstTry = distinct(s.FirstTry)
		s.Due = distinct(s.Due)
		s.Reviewed = distinct(s.Reviewed)
		result = append(result, *s)
	}
	return result
}

func distinct(names []string) []string {
	slices.Sort(names)
	return slices.Compact(names)
}

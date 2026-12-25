package learning

import (
	"slices"
	"sort"
	"strings"
	"time"

	"gymctl/internal/progress"
	"gymctl/internal/scenario"
)

// Skills gives older packs useful groupings without requiring a migration.
func Skills(ex *scenario.Exercise) []string {
	labels := ex.Spec.Skills
	if len(labels) == 0 {
		labels = ex.Spec.Tags
	}
	var skills []string
	for _, raw := range labels {
		name := strings.ToLower(strings.TrimSpace(raw))
		if name != "" && !slices.Contains(skills, name) {
			skills = append(skills, name)
		}
	}
	if len(skills) == 0 {
		skills = []string{strings.ToLower(strings.TrimSpace(ex.Metadata.Track))}
	}
	return skills
}

type Skill struct {
	Name        string `json:"name"`
	Level       string `json:"level"`
	Total       int    `json:"total"`
	Attempted   int    `json:"attempted"`
	Independent int    `json:"independent"`
	Current     int    `json:"current"`
	Due         int    `json:"due"`
	Next        string `json:"next,omitempty"`
	NextMinutes int    `json:"nextMinutes,omitempty"`
}

// Mastery counts at most one current demonstration per exercise. Only the
// latest attempt can demonstrate independence, and its time must be known.
func (eval Evaluation) Mastery(in Input) []Skill {
	pf := in.Progress
	if pf == nil {
		pf = &progress.File{}
	}
	latest := map[string]progress.AttemptRecord{}
	times := map[string]time.Time{}
	for _, a := range pf.AttemptLog {
		at, err := time.Parse(time.RFC3339, a.CompletedAt)
		if err != nil || at.After(in.Now) || at.Before(times[a.Exercise]) {
			continue
		}
		latest[a.Exercise], times[a.Exercise] = a, at
	}
	groups := map[string]*Skill{}
	current := map[string]bool{}
	for _, entry := range in.Entries {
		ex := entry.Exercise
		if ex == nil || !MatchesScope(ex, in.Scope) || scenario.NormalizeImplementationStatus(ex.Spec.ImplementationStatus) != scenario.ImplementationStatusReady {
			continue
		}
		name := ex.Metadata.Name
		rec, attempted := latest[name]
		cold := attempted && rec.Passed && rec.ColdSolve && rec.HintsUsed == 0 && rec.CoachTierUsed == 0
		target := int64(EstimatedMinutes(ex.Spec.EstimatedTime)) * 60
		state := progress.ReadinessAt(pf.Exercises[name], in.Now, target)
		// A skill is demonstrated by distinct exercises, so one fresh on-pace
		// cold pass per exercise is current evidence here even though that
		// exercise alone is not exam-ready until it is repeated.
		fresh := state == progress.ReadinessExamReady || progress.AwaitingRepeat(pf.Exercises[name], in.Now, target)
		current[name] = cold && rec.DurationSeconds > 0 && rec.DurationSeconds <= target && fresh
		for _, label := range Skills(ex) {
			s := groups[label]
			if s == nil {
				s = &Skill{Name: label}
				groups[label] = s
			}
			s.Total++
			if attempted {
				s.Attempted++
			}
			if cold {
				s.Independent++
			}
			if current[name] {
				s.Current++
			}
			if state == progress.ReadinessRusty {
				s.Due++
			}
		}
	}
	for _, r := range eval.Recommendations {
		ex := r.Entry.Exercise
		if _, ok := current[ex.Metadata.Name]; !ok || current[ex.Metadata.Name] {
			continue
		}
		for _, label := range Skills(ex) {
			s := groups[label]
			if s.Next == "" {
				s.Next = ex.Metadata.Name
				s.NextMinutes = r.EstimatedMinutes
			}
		}
	}
	result := make([]Skill, 0, len(groups))
	for _, s := range groups {
		switch {
		case s.Current >= 2:
			s.Level = "mastered"
		case s.Due > 0:
			s.Level = "review"
		case s.Current > 0:
			s.Level = "demonstrated"
		case s.Attempted > 0:
			s.Level = "learning"
		default:
			s.Level = "unassessed"
		}
		result = append(result, *s)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result
}

// Placement samples unlocked exercises across domains and skills. Prefer
// shorter tasks on ties, keeping the adaptive ranking as the final tie break.
func Placement(ranked []Recommendation, budget int) []Recommendation {
	var plan []Recommendation
	domains, skills, used := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for len(plan) < 5 {
		best, score := -1, -1
		for i, r := range ranked {
			ex := r.Entry.Exercise
			if used[ex.Metadata.Name] || r.EstimatedMinutes > budget || scenario.NormalizeImplementationStatus(ex.Spec.ImplementationStatus) != scenario.ImplementationStatusReady {
				continue
			}
			value := 0
			if !domains[r.Domain] {
				value += 4
			}
			for _, label := range Skills(ex) {
				if !skills[label] {
					value += 2
					break
				}
			}
			if r.Readiness == progress.ReadinessUnseen {
				value++
			}
			if value > score || (value == score && r.EstimatedMinutes < ranked[best].EstimatedMinutes) {
				best, score = i, value
			}
		}
		if best < 0 {
			break
		}
		r := ranked[best]
		plan = append(plan, r)
		budget -= r.EstimatedMinutes
		domains[r.Domain] = true
		used[r.Entry.Exercise.Metadata.Name] = true
		for _, label := range Skills(r.Entry.Exercise) {
			skills[label] = true
		}
	}
	return plan
}

// TypedHintLimit returns nil for guided practice. The least advanced skill
// determines the support available on a new attempt.
func TypedHintLimit(ex *scenario.Exercise, skills []Skill) *int {
	limit := 0
	for _, name := range Skills(ex) {
		i := slices.IndexFunc(skills, func(s Skill) bool { return s.Name == name })
		if i < 0 {
			return nil
		}
		switch skills[i].Level {
		case "mastered":
		case "demonstrated":
			limit = max(0, len(ex.Spec.Hints)-1)
		default:
			return nil
		}
	}
	return &limit
}

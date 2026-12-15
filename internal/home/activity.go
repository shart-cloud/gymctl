package home

import (
	"slices"
	"time"

	"gymctl/internal/learning"
	"gymctl/internal/progress"
	"gymctl/internal/scenario"
)

type PlanItem struct {
	Outcomes []string `json:"learningOutcomes,omitempty"`
	Exercise string   `json:"exercise"`
	Title    string   `json:"title,omitempty"`
	Minutes  int      `json:"minutes"`
	Reason   string   `json:"reason,omitempty"`
}

type SkillChange struct {
	Exercise string `json:"exercise"`
	Title    string `json:"title"`
	From     string `json:"from"`
	To       string `json:"to"`
}

type Domain struct {
	Name       string `json:"name"`
	Pct        int    `json:"pct"`
	WeekAgoPct *int   `json:"estimatedWeekAgoPct,omitempty"`
}

type Day struct {
	Date    string `json:"date"`
	Passes  int    `json:"passes"`
	Seconds int64  `json:"seconds"`
}

type Activity struct {
	Days        [7]Day `json:"days"`
	Streak      int    `json:"streak"`
	Passes      int    `json:"passes"`
	Independent int    `json:"independent"`
}

// PracticeActivity uses local calendar days across the learner file. Yesterday's
// streak stays alive until the learner has had all of today to practice.
func PracticeActivity(log []progress.AttemptRecord, now time.Time) *Activity {
	days := make(map[string]Day)
	a := &Activity{}
	start := now.AddDate(0, 0, -6).Format(time.DateOnly)
	for _, rec := range log {
		if !rec.Passed || rec.ExamSessionID != "" {
			continue
		}
		at, err := time.Parse(time.RFC3339, rec.CompletedAt)
		if err != nil || at.After(now) {
			continue
		}
		date := at.In(now.Location()).Format(time.DateOnly)
		d := days[date]
		d.Passes++
		d.Seconds += max(rec.DurationSeconds, 0)
		days[date] = d
		if date >= start {
			a.Passes++
			if rec.ColdSolve && rec.HintsUsed == 0 && rec.CoachTierUsed == 0 {
				a.Independent++
			}
		}
	}
	for i := range a.Days {
		date := now.AddDate(0, 0, i-6).Format(time.DateOnly)
		a.Days[i] = days[date]
		a.Days[i].Date = date
	}
	last := now
	if a.Days[6].Passes == 0 {
		last = last.AddDate(0, 0, -1)
	}
	for days[last.Format(time.DateOnly)].Passes > 0 {
		a.Streak++
		last = last.AddDate(0, 0, -1)
	}
	return a
}

// AddTrends keeps current and historical scores on the same catalog and scope.
// No recorded baseline means no comparison, including for legacy status files.
func (r *Readiness) AddTrends(in learning.Input, current learning.Evaluation) {
	targets := make(map[string]int64)
	for _, e := range in.Entries {
		if learning.MatchesScope(e.Exercise, in.Scope) {
			targets[e.Exercise.Metadata.Name] = int64(learning.EstimatedMinutes(e.Exercise.Spec.EstimatedTime)) * 60
		}
	}
	now, currentFile := in.Now, in.Progress
	in.Now = in.Now.AddDate(0, 0, -7)
	in.Progress = progress.SkillHistoryAt(in.Progress.AttemptLog, targets, in.Now)
	before := make(map[string]int)
	if len(in.Progress.Exercises) > 0 {
		for _, entry := range in.Entries {
			ex := entry.Exercise
			id := ex.Metadata.Name
			pace, ok := targets[id]
			if !ok || currentFile.Exercises[id].Attempts == 0 {
				continue
			}
			from := progress.ReadinessAt(in.Progress.Exercises[id], in.Now, pace)
			to := progress.ReadinessAt(currentFile.Exercises[id], now, pace)
			if from != to && (to == progress.ReadinessExamReady || to == progress.ReadinessRusty) {
				r.Changes = append(r.Changes, SkillChange{Exercise: id, Title: ex.Metadata.DisplayTitle(), From: from, To: to})
			}
		}
		prev := learning.Evaluate(in)
		r.WeekAgoPct = &prev.OverallReadinessPct
		for _, d := range prev.Domains {
			before[d.Domain] = d.ReadinessPct
		}
	}
	for _, d := range current.Domains {
		if d.Total == 0 {
			continue
		}
		row := Domain{Name: d.Domain, Pct: d.ReadinessPct}
		if n, ok := before[d.Domain]; ok {
			row.WeekAgoPct = &n
		}
		r.Domains = append(r.Domains, row)
	}
	slices.SortStableFunc(r.Domains, func(a, b Domain) int { return a.Pct - b.Pct })
}

func (s *Snapshot) SetPlanTitles(entries []scenario.CatalogEntry) {
	for i, item := range s.Plan {
		s.Plan[i].Title = item.Exercise
		if entry, ok := scenario.FindByName(entries, item.Exercise); ok {
			s.Plan[i].Title = entry.Exercise.Metadata.DisplayTitle()
			s.Plan[i].Outcomes = entry.Exercise.Spec.LearningOutcomes
		}
	}
}

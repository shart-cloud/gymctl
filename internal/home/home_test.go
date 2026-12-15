package home

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"gymctl/internal/learning"
)

func baseSnapshot() *Snapshot {
	return &Snapshot{
		CatalogReady: true,
		Profile:      Profile{Name: "cks", Source: "config", Target: "cks", Minutes: 25, MinutesSource: "profile"},
		Budget:       Budget{Minutes: 25, Source: "profile"},
		Readiness:    &Readiness{Target: "cks", Name: "CKS", OverallPct: 40, PassingPct: 67, Verdict: "not yet"},
	}
}

func ids(actions []Action) []string {
	out := make([]string, 0, len(actions))
	for _, a := range actions {
		out = append(out, a.ID)
	}
	return out
}

func TestDecide(t *testing.T) {
	tests := []struct {
		name        string
		mutate      func(*Snapshot)
		profileFlag string
		wantPrimary string
		wantCommand string
		wantActions []string
		wantWhy     string
	}{
		{
			name:        "missing catalog",
			mutate:      func(s *Snapshot) { s.CatalogReady = false },
			wantPrimary: ActionSetup,
			wantCommand: "gymctl setup",
			wantActions: []string{},
			wantWhy:     "adds a pack",
		},
		{
			name: "session open resumes",
			mutate: func(s *Snapshot) {
				s.Session = &Session{ID: "p1", Target: "cks", Exercise: "audit-log", Position: 2, Total: 3, Reason: "rusty skill"}
			},
			wantPrimary: ActionResume,
			wantCommand: "gymctl resume",
			wantActions: []string{ActionSummary, ActionProgress, ActionReady},
			wantWhy:     "Practice 2/3 is waiting: rusty skill.",
		},
		{
			name: "session verified advances",
			mutate: func(s *Snapshot) {
				s.Session = &Session{ID: "p1", Exercise: "audit-log", Position: 1, Total: 3, Verified: true}
			},
			wantPrimary: ActionAdvance,
			wantCommand: "gymctl practice --next",
			wantActions: []string{ActionSummary, ActionProgress, ActionReady},
			wantWhy:     "audit-log passed; move to the next",
		},
		{
			name: "last verified item finishes",
			mutate: func(s *Snapshot) {
				s.Session = &Session{ID: "p1", Exercise: "audit-log", Position: 3, Total: 3, Verified: true}
			},
			wantPrimary: ActionAdvance,
			wantCommand: "gymctl practice --next",
			wantActions: []string{ActionSummary, ActionProgress, ActionReady},
			wantWhy:     "last planned exercise",
		},
		{
			name: "session ignores profile preview flag",
			mutate: func(s *Snapshot) {
				s.Session = &Session{ID: "p1", Exercise: "x", Position: 1, Total: 1}
			},
			profileFlag: "other",
			wantPrimary: ActionResume,
			wantCommand: "gymctl resume",
			wantActions: []string{ActionSummary, ActionProgress, ActionReady},
		},
		{
			name: "recommendation plans practice",
			mutate: func(s *Snapshot) {
				s.Recommendation = &Recommendation{Action: RecStart, Exercise: "rbac", Reason: "unseen foundation"}
				s.ApplyPlan([]Candidate{{"rbac", 10, "unseen foundation"}, {"netpol", 15, "rusty"}})
			},
			wantPrimary: ActionPractice,
			wantCommand: "gymctl practice 25m cks",
			wantActions: []string{ActionProgress, ActionReady},
			wantWhy:     "Up first: rbac — unseen foundation.",
		},
		{
			name: "profile preview is passed through",
			mutate: func(s *Snapshot) {
				s.Recommendation = &Recommendation{Action: RecStart, Exercise: "rbac"}
			},
			profileFlag: "weekend",
			wantPrimary: ActionPractice,
			wantCommand: "gymctl practice 25m cks --profile weekend",
			wantActions: []string{ActionProgress, ActionReady},
		},
		{
			name: "in-progress exercise offers check",
			mutate: func(s *Snapshot) {
				s.Recommendation = &Recommendation{Action: RecInProgress, Exercise: "rbac"}
			},
			wantPrimary: ActionPractice,
			wantCommand: "gymctl practice 25m cks",
			wantActions: []string{ActionCheck, ActionProgress, ActionReady},
		},
		{
			name: "all complete reviews progress",
			mutate: func(s *Snapshot) {
				s.Recommendation = &Recommendation{Action: RecAllComplete}
			},
			wantPrimary: ActionProgress,
			wantCommand: "gymctl progress",
			wantActions: []string{ActionReady},
			wantWhy:     "complete",
		},
		{
			name: "all locked explains",
			mutate: func(s *Snapshot) {
				s.Recommendation = &Recommendation{Action: RecAllLocked, Locked: 2}
			},
			wantPrimary: ActionProgress,
			wantCommand: "gymctl progress",
			wantActions: []string{ActionReady},
			wantWhy:     "2 exercises are still locked",
		},
		{
			name: "unreadable learner state still answers",
			mutate: func(s *Snapshot) {
				s.Readiness = nil
				s.Profile.Target = ""
			},
			wantPrimary: ActionProgress,
			wantCommand: "gymctl progress",
			wantActions: []string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := baseSnapshot()
			tt.mutate(s)
			s.Decide(tt.profileFlag)
			if s.Primary.ID != tt.wantPrimary {
				t.Fatalf("primary = %q, want %q (%+v)", s.Primary.ID, tt.wantPrimary, s.Primary)
			}
			if s.Primary.Command != tt.wantCommand && (tt.wantCommand != "" || s.Primary.Runnable()) {
				t.Fatalf("command = %q, want %q", s.Primary.Command, tt.wantCommand)
			}
			if got := ids(s.Actions); !reflect.DeepEqual(got, tt.wantActions) {
				t.Fatalf("actions = %v, want %v", got, tt.wantActions)
			}
			if !strings.Contains(s.Primary.Why, tt.wantWhy) {
				t.Fatalf("why = %q, want substring %q", s.Primary.Why, tt.wantWhy)
			}
		})
	}
}

func TestFitBudget(t *testing.T) {
	ranked := []Candidate{{"a", 15, ""}, {"b", 10, ""}, {"c", 5, ""}, {"d", 5, ""}}
	tests := []struct {
		name   string
		budget int
		want   []string
	}{
		{"greedy skips what does not fit", 20, []string{"a", "c"}},
		{"stops once full", 30, []string{"a", "b", "c"}},
		{"nothing fits", 3, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			plan, _ := learning.FitBudget(ranked, tt.budget, func(c Candidate) int { return c.Minutes })
			for _, c := range plan {
				got = append(got, c.Exercise)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("plan = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestApplyPlanFlagsOverBudget(t *testing.T) {
	s := baseSnapshot()
	s.Budget.Minutes = 5
	s.Recommendation = &Recommendation{Action: RecStart, Exercise: "big"}
	s.ApplyPlan([]Candidate{{"big", 30, "why"}, {"short", 15, "why"}})
	s.Decide("cks")
	if !s.Budget.OverBudget || s.Budget.PlanCount != 0 || s.Budget.FirstExercise != "" || s.Budget.MinimumMinutes != 15 {
		t.Fatalf("budget = %+v", s.Budget)
	}
	if text := budgetText(s); !strings.Contains(text, "shortest available exercise needs 15m") {
		t.Fatalf("budget text = %q", text)
	}
	if s.Primary.Command != "gymctl practice 15m cks --profile cks" || !strings.Contains(s.Primary.Label, "Extend") {
		t.Fatalf("action = %+v", s.Primary)
	}
}

func TestRenderPlain(t *testing.T) {
	s := baseSnapshot()
	s.Session = &Session{ID: "p1", TargetName: "CKS", Exercise: "audit-log", Position: 2, Total: 3,
		ProgressFile: "/state/p.db", RemainingMinutes: 12, PlannedMinutes: 25, Passed: 1, Launched: true}
	s.Notes = []string{"something odd"}
	s.Decide("")
	var buf bytes.Buffer
	if err := RenderPlain(&buf, s); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{
		"gymctl home · profile cks · cks",
		"Next: Resume audit-log",
		"Run: gymctl resume",
		"Session:   CKS 2/3 audit-log (open)",
		"Pinned:    /state/p.db",
		"Readiness: 40% of 67% target",
		"Budget:    about 12m left of 25m planned · 1/3 passed",
		"gymctl practice --summary",
		"! something odd",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("plain output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\x1b[") {
		t.Errorf("plain output contains ANSI escapes:\n%q", out)
	}
}

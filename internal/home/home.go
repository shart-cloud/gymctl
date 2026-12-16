// Package home builds the daily home dashboard: one snapshot of the learner's
// profile, saved practice session, recommendation, readiness and time budget,
// reduced to a single primary action plus a few secondary ones.
//
// The package is pure: callers gather state and pass it in. Nothing here reads
// or writes learner files, so rendering a snapshot never has side effects.
package home

import (
	"strconv"
	"strings"

	"gymctl/internal/learning"
)

// Action IDs are stable for scripting against `gymctl home --json`.
const (
	ActionResume   = "resume"
	ActionAdvance  = "advance"
	ActionPractice = "practice"
	ActionCheck    = "check"
	ActionSummary  = "summary"
	ActionReview   = "review"
	ActionFocus    = "focus"
	ActionLesson   = "lesson"
	ActionLearn    = "learn"
	ActionProgress = "progress"
	ActionReady    = "readiness"
	ActionSetup    = "setup"
	ActionArcade   = "arcade"
)

// Profile is the effective practice preference set and where it came from.
type Profile struct {
	Name          string `json:"name,omitempty"`
	Source        string `json:"source,omitempty"`
	Description   string `json:"description,omitempty"`
	Target        string `json:"target,omitempty"`
	TargetSource  string `json:"targetSource,omitempty"`
	Minutes       int    `json:"minutes"`
	MinutesSource string `json:"minutesSource,omitempty"`
	Cockpit       bool   `json:"cockpit"`
}

// Session is the saved practice cursor, evaluated against its pinned learner state.
type Session struct {
	ID               string `json:"id"`
	Target           string `json:"target,omitempty"`
	TargetName       string `json:"targetName,omitempty"`
	Profile          string `json:"profile,omitempty"`
	ProgressFile     string `json:"progressFile"`
	Position         int    `json:"position"`
	Total            int    `json:"total"`
	Exercise         string `json:"exercise"`
	Domain           string `json:"domain,omitempty"`
	Reason           string `json:"reason,omitempty"`
	EstimatedMinutes int    `json:"estimatedMinutes,omitempty"`
	Passed           int    `json:"passed"`
	PlannedMinutes   int    `json:"plannedMinutes"`
	RemainingMinutes int    `json:"remainingMinutes"`
	Verified         bool   `json:"verified"`
	Launched         bool   `json:"launched"`
}

// Last reports whether the cursor is on the final planned exercise.
func (s *Session) Last() bool { return s != nil && s.Position >= s.Total }

// Recommendation is the explainable next exercise when no session is saved.
type Recommendation struct {
	Action           string   `json:"action"`
	Exercise         string   `json:"exercise,omitempty"`
	Title            string   `json:"title,omitempty"`
	Domain           string   `json:"domain,omitempty"`
	Readiness        string   `json:"readiness,omitempty"`
	EstimatedMinutes int      `json:"estimatedMinutes,omitempty"`
	Reason           string   `json:"reason,omitempty"`
	Reasons          []string `json:"reasons,omitempty"`
	Locked           int      `json:"locked,omitempty"`
	Completed        int      `json:"completed,omitempty"`
	Total            int      `json:"total,omitempty"`
}

// Recommendation actions mirror `gymctl next --json`.
const (
	RecStart       = "start"
	RecInProgress  = "resume"
	RecAllComplete = "all_complete"
	RecAllLocked   = "all_locked"
	RecEmpty       = "empty"
)

// Readiness summarizes exam or track readiness for the effective target.
type Readiness struct {
	Changes    []SkillChange `json:"changes,omitempty"`
	WeekAgoPct *int          `json:"estimatedWeekAgoPct,omitempty"`
	Domains    []Domain      `json:"domains,omitempty"`
	Target     string        `json:"target"`
	Name       string        `json:"name,omitempty"`
	OverallPct int           `json:"overallPct"`
	PassingPct int           `json:"passingPct"`
	Verdict    string        `json:"verdict,omitempty"`
	Ready      int           `json:"ready"`
	Rusty      int           `json:"rusty"`
	Learning   int           `json:"learning"`
	Unseen     int           `json:"unseen"`
	Total      int           `json:"total"`
	Weakest    string        `json:"weakest,omitempty"`
	WeakestPct int           `json:"weakestPct,omitempty"`
}

// Budget is the practice time window and what fits in it.
type Budget struct {
	Minutes        int    `json:"minutes"`
	Source         string `json:"source"`
	PlanCount      int    `json:"planCount"`
	PlanMinutes    int    `json:"planMinutes"`
	FirstExercise  string `json:"firstExercise,omitempty"`
	FirstReason    string `json:"firstReason,omitempty"`
	FirstMinutes   int    `json:"firstMinutes,omitempty"`
	MinimumMinutes int    `json:"minimumMinutes,omitempty"`
	OverBudget     bool   `json:"overBudget,omitempty"`
	SessionMinutes int    `json:"sessionMinutes,omitempty"`
}

// Action is one thing the learner can do next, expressed as an existing
// gymctl command. Args are the words after `gymctl`; empty Args means the
// action is advice only and nothing runs.
type Action struct {
	ID      string   `json:"id"`
	Label   string   `json:"label"`
	Why     string   `json:"why,omitempty"`
	Args    []string `json:"args,omitempty"`
	Command string   `json:"command,omitempty"`
}

// Runnable reports whether choosing the action launches a command.
func (a Action) Runnable() bool { return len(a.Args) > 0 }

// Snapshot is everything the home dashboard shows.
type Snapshot struct {
	Skills          []learning.Skill `json:"skills,omitempty"`
	Activity        *Activity        `json:"activity,omitempty"`
	Plan            []PlanItem       `json:"plan,omitempty"`
	GeneratedAt     string           `json:"generatedAt"`
	Profile         Profile          `json:"profile"`
	Session         *Session         `json:"session,omitempty"`
	Recommendation  *Recommendation  `json:"recommendation,omitempty"`
	Readiness       *Readiness       `json:"readiness,omitempty"`
	Budget          Budget           `json:"budget"`
	CatalogReady    bool             `json:"catalogReady"`
	IncludeScaffold bool             `json:"includeScaffold,omitempty"`
	Primary         Action           `json:"primary"`
	Actions         []Action         `json:"actions"`
	Notes           []string         `json:"notes,omitempty"`
}

// All returns the primary action followed by the secondary ones.
func (s *Snapshot) All() []Action {
	return append([]Action{s.Primary}, s.Actions...)
}

// Candidate is one ranked exercise for budget planning.
type Candidate struct {
	Exercise string
	Minutes  int
	Reason   string
}

// ApplyPlan records only exercises that fit the requested practice window.
func (s *Snapshot) ApplyPlan(ranked []Candidate) {
	plan, minimum := learning.FitBudget(ranked, s.Budget.Minutes, func(c Candidate) int { return c.Minutes })
	s.Budget.MinimumMinutes = minimum
	s.Budget.OverBudget = minimum > 0
	s.Budget.FirstExercise, s.Budget.FirstReason, s.Budget.FirstMinutes = "", "", 0
	s.Budget.PlanCount, s.Budget.PlanMinutes = len(plan), 0
	s.Plan = nil
	for _, c := range plan {
		s.Plan = append(s.Plan, PlanItem{Exercise: c.Exercise, Minutes: c.Minutes, Reason: c.Reason})
		s.Budget.PlanMinutes += c.Minutes
	}
	if len(plan) > 0 {
		s.Budget.FirstExercise = plan[0].Exercise
		s.Budget.FirstReason = plan[0].Reason
		s.Budget.FirstMinutes = plan[0].Minutes
	}
}

func newAction(id, label, why string, args ...string) Action {
	return Action{ID: id, Label: label, Why: why, Args: args, Command: "gymctl " + strings.Join(args, " ")}
}

// Decide picks the primary action and the secondary actions. A saved session
// always wins; otherwise practice is offered when anything is unlocked.
// profileFlag is passed through to commands that accept --profile when the
// learner previewed a profile for this run.
func (s *Snapshot) Decide(profileFlag string) {
	withOptions := func(args ...string) []string {
		if profileFlag != "" && args[0] == "practice" {
			args = append(args, "--profile", profileFlag)
		}
		if s.IncludeScaffold {
			args = append(args, "--include-scaffold")
		}
		return args
	}
	target := s.Profile.Target
	secondary := []Action{}

	switch {
	case !s.CatalogReady:
		s.Primary = newAction(ActionSetup, "Set up gymctl",
			"No exercises found. Setup adds a pack and creates your daily profile.", "setup")
		s.Actions = []Action{}
		return

	case s.Session != nil:
		sess := s.Session
		if sess.Target != "" {
			target = sess.Target
		}
		if sess.Verified {
			label, why := "Advance to the next exercise", sess.Exercise+" passed; move to the next planned exercise."
			if sess.Last() {
				label, why = "Finish the practice session", sess.Exercise+" passed; it was the last planned exercise."
			}
			s.Primary = newAction(ActionAdvance, label, why, "practice", "--next")
		} else {
			why := "Practice " + positionLabel(sess) + " is waiting"
			if sess.Reason != "" {
				why += ": " + sess.Reason
			}
			s.Primary = newAction(ActionResume, "Resume "+sess.Exercise, why+".", "resume")
		}
		secondary = append(secondary, newAction(ActionSummary, "Session summary", "Results so far for "+sess.ID+".", "practice", "--summary"))

	case s.Recommendation != nil && (s.Recommendation.Action == RecStart || s.Recommendation.Action == RecInProgress):
		args := []string{"practice"}
		minutes := s.Budget.Minutes
		label, why := practiceLabel(minutes, s.Readiness, target), practiceWhy(s)
		if s.Budget.OverBudget {
			minutes = s.Budget.MinimumMinutes
			label = "Extend practice to " + minutesArg(minutes)
			why = "No unlocked exercise fits " + minutesArg(s.Budget.Minutes) + ". This uses a longer window for this session only."
		}
		if minutes > 0 {
			args = append(args, minutesArg(minutes))
		}
		if target != "" {
			args = append(args, target)
		}
		s.Primary = newAction(ActionPractice, label, why, withOptions(args...)...)
		if s.Recommendation.Action == RecInProgress && s.Recommendation.Exercise != "" {
			secondary = append(secondary, newAction(ActionCheck, "Check "+s.Recommendation.Exercise,
				"Already in progress outside a session.", "check", s.Recommendation.Exercise))
		}

	default:
		why := "Nothing is unlocked to practice right now."
		if r := s.Recommendation; r != nil {
			switch r.Action {
			case RecAllComplete:
				why = "Every exercise in scope is complete."
			case RecAllLocked:
				why = pluralize(r.Locked, "exercise") + " still locked behind prerequisites."
			}
		}
		s.Primary = newAction(ActionProgress, "Review your progress", why, "progress")
	}

	if s.Primary.ID != ActionProgress {
		secondary = append(secondary, newAction(ActionProgress, "Progress", "Completion across the catalog.", "progress"))
	}
	if target != "" {
		secondary = append(secondary, newAction(ActionReady, "Readiness for "+target, "Domain heatmap and decaying skills.", withOptions("readiness", target)...))
	}
	s.Actions = secondary
}

func (s *Snapshot) AddLearn(skill string) {
	a := newAction(ActionLearn, "Continue "+skill, "Open your guided practice shell with optional demonstrations.", "learn", "--live")
	s.Actions = append([]Action{a}, s.Actions...)
}

func (s *Snapshot) AddLesson() {
	s.Actions = append(s.Actions, newAction(ActionLesson, "Adaptive lesson", "Choose one unscored step using your field evidence and remembered sessions.", "lesson"))
}

// AddFocus keeps the saved session or plan primary.
func (s *Snapshot) AddFocus(name, field, reason string) {
	a := newAction(ActionFocus, "Focus on "+field, reason, "focus", name)
	s.Actions = append([]Action{a}, s.Actions...)
}

// AddReview is available even when the exercise catalog is offline.
func (s *Snapshot) AddReview(label string) {
	s.Actions = append(s.Actions, newAction(ActionReview, label, "See independent solves, assistance and next steps.", "review"))
}

// AddArcade offers an offline arcade warm-up. Arcade runs never count toward
// exercise passes or readiness.
func (s *Snapshot) AddArcade(why string) {
	s.Actions = append(s.Actions, newAction(ActionArcade, "Arcade warm-up", why, "arcade"))
}

func practiceLabel(minutes int, r *Readiness, target string) string {
	name := target
	if r != nil && r.Name != "" {
		name = r.Name
	}
	label := "Practice"
	if minutes > 0 {
		label += " " + minutesArg(minutes)
	}
	if name != "" {
		label += " · " + name
	}
	return label
}

func practiceWhy(s *Snapshot) string {
	b := s.Budget
	if b.FirstExercise == "" {
		if r := s.Recommendation; r != nil && r.Reason != "" {
			return "Up first: " + r.Exercise + " — " + r.Reason + "."
		}
		return "Plans the highest-ROI exercises for your window."
	}
	why := "Up first: " + b.FirstExercise
	if b.FirstReason != "" {
		why += " — " + b.FirstReason
	}
	return why + "."
}

func positionLabel(s *Session) string {
	return itoa(s.Position) + "/" + itoa(s.Total)
}

func minutesArg(m int) string { return itoa(m) + "m" }

func pluralize(n int, word string) string {
	if n == 1 {
		return "1 " + word + " is"
	}
	return itoa(n) + " " + word + "s are"
}

func itoa(n int) string { return strconv.Itoa(n) }

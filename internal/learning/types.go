package learning

import (
	"time"

	"gymctl/internal/exam"
	"gymctl/internal/progress"
	"gymctl/internal/scenario"
	"gymctl/internal/telemetry"
)

// Scope defines which catalog exercises are evaluated and how domains are grouped.
//
// Target selection rules:
//   - If Tracks is non-empty, only exercises whose Metadata.Track matches one of Tracks
//     (case-insensitively) are included.
//   - Otherwise, if Exam is non-nil, exercises matching MatchesExamTrack(ex, *Exam)
//     are included.
//   - Otherwise, all exercises are included (all-tracks mode).
//
// When Exam is non-nil, exercises are classified into the exam's domains and
// domain weakness/weights contribute to ranking priority.
type Scope struct {
	Target     string
	Name       string
	Exam       *exam.Definition
	Tracks     []string
	PassingPct int
}

// Input contains all pure inputs required to evaluate readiness and rank recommendations.
type Input struct {
	Entries         []scenario.CatalogEntry
	Progress        *progress.File
	Telemetry       *telemetry.Profile
	Scope           Scope
	Now             time.Time
	IncludeScaffold bool
}

// DomainMetrics summarizes readiness across a single exam domain or track scope.
type DomainMetrics struct {
	Domain       string
	Weight       int
	Ready        int
	Rusty        int
	Learning     int
	Unseen       int
	Total        int
	ColdPassPct  int
	ReadinessPct int
}

// Recommendation is a single unlocked exercise ranked by adaptive learning ROI.
type Recommendation struct {
	Entry            scenario.CatalogEntry
	Domain           string
	EstimatedMinutes int
	Readiness        string
	// AwaitingRepeat marks a "learning" exercise with one on-pace cold pass
	// whose confirming repeat is not due yet. See progress.AwaitingRepeat.
	AwaitingRepeat        bool
	Retrievability        float64
	Priority              float64
	InProgress            bool
	DirectUnlocks         []string
	TransitiveUnlockCount int
	FoundationFor         []string
	Reasons               []string
	Reason                string
}

// Actionable reports whether working on the exercise now would advance
// readiness: it is neither exam-ready nor waiting for a scheduled repeat.
func (r Recommendation) Actionable() bool {
	return r.Readiness != progress.ReadinessExamReady && !r.AwaitingRepeat
}

// LockedExercise records an exercise excluded from recommendations because one
// or more declared prerequisites are not yet completed.
type LockedExercise struct {
	Entry                scenario.CatalogEntry
	Domain               string
	MissingPrerequisites []string
}

// Evaluation is the unified, deterministic output shared by readiness, practice, and next.
type Evaluation struct {
	Target              string
	Name                string
	OverallReadinessPct int
	PassingTargetPct    int
	Verdict             string
	Ready               int
	Rusty               int
	Learning            int
	Unseen              int
	Total               int
	Domains             []DomainMetrics
	Recommendations     []Recommendation
	Locked              []LockedExercise
}

// NextAction describes what `gymctl next` should prompt the learner to do.
type NextAction string

const (
	NextActionResume      NextAction = "resume"
	NextActionStart       NextAction = "start"
	NextActionAllComplete NextAction = "all_complete"
	NextActionAllLocked   NextAction = "all_locked"
	NextActionEmpty       NextAction = "empty"
)

// NextDecision is the single-exercise decision derived from an Evaluation for `gymctl next`.
type NextDecision struct {
	Action         NextAction
	Target         string
	TargetName     string
	Recommendation *Recommendation
	Maintenance    *Recommendation
	Locked         []LockedExercise
	Total          int
	Completed      int
}

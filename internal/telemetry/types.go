package telemetry

// EventKind identifies a learning signal captured by gymctl.
type EventKind string

const (
	EventCheckPass EventKind = "check_pass"
	EventCheckFail EventKind = "check_fail"
	EventHintUsed  EventKind = "hint_used"
	EventCoachUsed EventKind = "coach_used"
	EventQuizPass  EventKind = "quiz_pass"
	EventQuizFail  EventKind = "quiz_fail"
	EventExamPass  EventKind = "exam_pass"
	EventExamFail  EventKind = "exam_fail"
	EventBaseline  EventKind = "baseline"
)

// File persists append-only local learning telemetry at ~/.gym/telemetry.yaml.
type File struct {
	Version int     `yaml:"version" json:"version"`
	Events  []Event `yaml:"events,omitempty" json:"events,omitempty"`
}

// Event captures one concrete learning signal (check failure, hint, coach
// question, quiz outcome, or exam result).
type Event struct {
	Timestamp       string    `yaml:"timestamp" json:"timestamp"`
	Kind            EventKind `yaml:"kind" json:"kind"`
	Exercise        string    `yaml:"exercise,omitempty" json:"exercise,omitempty"`
	Track           string    `yaml:"track,omitempty" json:"track,omitempty"`
	Objective       string    `yaml:"objective,omitempty" json:"objective,omitempty"`
	Domain          string    `yaml:"domain,omitempty" json:"domain,omitempty"`
	Tags            []string  `yaml:"tags,omitempty" json:"tags,omitempty"`
	FailedChecks    []string  `yaml:"failedChecks,omitempty" json:"failedChecks,omitempty"`
	Note            string    `yaml:"note,omitempty" json:"note,omitempty"`
	DurationSeconds int64     `yaml:"durationSeconds,omitempty" json:"durationSeconds,omitempty"`
	TargetSeconds   int64     `yaml:"targetSeconds,omitempty" json:"targetSeconds,omitempty"`
	Tier            int       `yaml:"tier,omitempty" json:"tier,omitempty"`
	Source          string    `yaml:"source,omitempty" json:"source,omitempty"`
	Rating          int       `yaml:"rating,omitempty" json:"rating,omitempty"`
	MaxRating       int       `yaml:"maxRating,omitempty" json:"maxRating,omitempty"`
}

// BaselineEntry defines one topic/domain prior imported from an external score
// report (for example, GIAC star ratings) or self-assessment.
type BaselineEntry struct {
	Topic     string   `yaml:"topic" json:"topic"`
	Domain    string   `yaml:"domain,omitempty" json:"domain,omitempty"`
	Tags      []string `yaml:"tags,omitempty" json:"tags,omitempty"`
	Objective string   `yaml:"objective,omitempty" json:"objective,omitempty"`
	Rating    int      `yaml:"rating" json:"rating"`
	MaxRating int      `yaml:"maxRating,omitempty" json:"maxRating,omitempty"`
	Note      string   `yaml:"note,omitempty" json:"note,omitempty"`
}

// TopicStats summarizes observed performance on one technical topic or objective.
type TopicStats struct {
	Topic          string   `json:"topic"`
	Kind           string   `json:"kind"`     // "tag" | "objective" | "domain"
	Strength       string   `json:"strength"` // "strong" | "developing" | "weak"
	Score          int      `json:"score"`    // 0..100
	Passes         int      `json:"passes"`
	Fails          int      `json:"fails"`
	HintsUsed      int      `json:"hintsUsed"`
	CoachTurns     int      `json:"coachTurns"`
	SlowCount      int      `json:"slowCount,omitempty"`
	AvgSeconds     int64    `json:"avgSeconds,omitempty"`
	TargetSeconds  int64    `json:"targetSeconds,omitempty"`
	Baseline       string   `json:"baseline,omitempty"`
	FailedChecks   []string `json:"failedChecks,omitempty"`
	CoachQuestions []string `json:"coachQuestions,omitempty"`
	Exercises      []string `json:"exercises,omitempty"`
}

// Profile is the aggregated strong/weak topic map designed both for CLI display
// and for AI agents generating targeted open-book cheat sheets via `gym_telemetry`.
type Profile struct {
	Track             string       `json:"track,omitempty"`
	TotalEvents       int          `json:"totalEvents"`
	WeakTopics        []TopicStats `json:"weakTopics"`
	DevelopingTopics  []TopicStats `json:"developingTopics"`
	StrongTopics      []TopicStats `json:"strongTopics"`
	SlowTopics        []TopicStats `json:"slowTopics,omitempty"`
	TopFailedChecks   []string     `json:"topFailedChecks,omitempty"`
	RecentCoachTopics []string     `json:"recentCoachTopics,omitempty"`
}

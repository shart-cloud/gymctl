package questions

// QuestionType identifies how a question is presented and graded.
type QuestionType string

const (
	TypeMCQ            QuestionType = "mcq"
	TypeShortAnswer    QuestionType = "short_answer"
	TypeViva           QuestionType = "viva"
	TypeCounterfactual QuestionType = "counterfactual"
)

// BankFile is a declarative questions/*.yaml file owned by a skill pack.
type BankFile struct {
	APIVersion string     `yaml:"apiVersion" json:"apiVersion"`
	Kind       string     `yaml:"kind" json:"kind"`
	Metadata   BankMeta   `yaml:"metadata" json:"metadata"`
	Questions  []Question `yaml:"questions" json:"questions"`
}

type BankMeta struct {
	Name        string `yaml:"name" json:"name"`
	Track       string `yaml:"track,omitempty" json:"track,omitempty"`
	Title       string `yaml:"title,omitempty" json:"title,omitempty"`
	Description string `yaml:"description,omitempty" json:"description,omitempty"`
}

// Question is one drillable conceptual, MCQ, viva, or counterfactual prompt.
type Question struct {
	ID          string       `yaml:"id" json:"id"`
	Type        QuestionType `yaml:"type" json:"type"`
	Track       string       `yaml:"track,omitempty" json:"track,omitempty"`
	Objective   string       `yaml:"objective,omitempty" json:"objective,omitempty"`
	Skill       string       `yaml:"skill,omitempty" json:"skill,omitempty"`
	Exercise    string       `yaml:"exercise,omitempty" json:"exercise,omitempty"`
	Difficulty  string       `yaml:"difficulty,omitempty" json:"difficulty,omitempty"`
	Prompt      string       `yaml:"prompt" json:"prompt"`
	Choices     []Choice     `yaml:"choices,omitempty" json:"choices,omitempty"`
	Answer      string       `yaml:"answer,omitempty" json:"answer,omitempty"`
	Accept      []string     `yaml:"accept,omitempty" json:"accept,omitempty"`
	Rubric      []string     `yaml:"rubric,omitempty" json:"rubric,omitempty"`
	Explanation string       `yaml:"explanation,omitempty" json:"explanation,omitempty"`
	Tags        []string     `yaml:"tags,omitempty" json:"tags,omitempty"`
	Source      string       `yaml:"-" json:"source,omitempty"`
}

type Choice struct {
	Key  string `yaml:"key" json:"key"`
	Text string `yaml:"text" json:"text"`
}

// SelectOptions filters and controls stochastic selection from question banks.
type SelectOptions struct {
	Track    string
	Exercise string
	Mode     string // "mixed" (default), "mcq", "viva", "counterfactual", "short_answer"
	Count    int
	Seed     int64

	// Objective keeps questions on one objective ("7.2") or a whole domain ("7").
	Objective string
	// Skill keeps questions whose skill or tags name it, or whose linked
	// exercise is listed under it in ExerciseTopics.
	Skill string
	// Type keeps exactly one question type; unlike Mode, "viva" excludes
	// counterfactual questions.
	Type string
	// Difficulty keeps one authored difficulty level.
	Difficulty string
	// ExerciseTopics maps an exercise name to its skills and tags, so banks
	// that only link questions to exercises can still be filtered by skill.
	ExerciseTopics map[string][]string
}

// Availability lists the filter values a question pool can satisfy.
type Availability struct {
	Tracks       []string `json:"tracks"`
	Objectives   []string `json:"objectives,omitempty"`
	Types        []string `json:"types,omitempty"`
	Difficulties []string `json:"difficulties,omitempty"`
	Skills       []string `json:"skills,omitempty"`
}

// Selection is the outcome of drawing questions. When Questions is empty,
// Reason says why and Available says what could be asked for instead.
type Selection struct {
	Questions []Question
	Seed      int64
	Reason    string
	Available Availability
}

// TutorStateFile tracks Socratic coaching tiers and quiz/viva history under
// ~/.gym/tutor-state.yaml.
type TutorStateFile struct {
	Version    int                 `yaml:"version" json:"version"`
	CoachTiers map[string]int      `yaml:"coachTiers,omitempty" json:"coachTiers,omitempty"`
	History    []QuizAttemptRecord `yaml:"history,omitempty" json:"history,omitempty"`
}

type QuizAttemptRecord struct {
	QuestionID string       `yaml:"questionId" json:"questionId"`
	Type       QuestionType `yaml:"type" json:"type"`
	Track      string       `yaml:"track,omitempty" json:"track,omitempty"`
	Objective  string       `yaml:"objective,omitempty" json:"objective,omitempty"`
	Skill      string       `yaml:"skill,omitempty" json:"skill,omitempty"`
	Tags       []string     `yaml:"tags,omitempty" json:"tags,omitempty"`
	Exercise   string       `yaml:"exercise,omitempty" json:"exercise,omitempty"`
	Passed     bool         `yaml:"passed" json:"passed"`
	Score      int          `yaml:"score,omitempty" json:"score,omitempty"`
	Feedback   string       `yaml:"feedback,omitempty" json:"feedback,omitempty"`
	RecordedAt string       `yaml:"recordedAt" json:"recordedAt"`
}

package mcpserver

import (
	"context"
	"errors"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ExerciseFilter narrows gym_exercises. Empty fields match everything.
type ExerciseFilter struct {
	Track     string
	Tag       string
	Objective string
	Skill     string
	Text      string
	Status    string
	Limit     int
}

// ExerciseSummary is one catalog row. It carries no answers or checks.
type ExerciseSummary struct {
	Name          string   `json:"name"`
	Title         string   `json:"title"`
	Track         string   `json:"track,omitempty"`
	Difficulty    string   `json:"difficulty,omitempty"`
	EstimatedTime string   `json:"estimatedTime,omitempty"`
	Objective     string   `json:"objective,omitempty"`
	Skills        []string `json:"skills,omitempty"`
	Tags          []string `json:"tags,omitempty"`
	Status        string   `json:"status"`
	Completed     bool     `json:"completed"`
	Current       bool     `json:"current,omitempty"`
}

// ExerciseList is the gym_exercises result.
type ExerciseList struct {
	Exercises []ExerciseSummary `json:"exercises"`
	Count     int               `json:"count"`
	// Matched is how many exercises matched before the limit was applied.
	Matched int      `json:"matched"`
	Reason  string   `json:"reason,omitempty"`
	Tracks  []string `json:"tracks,omitempty"`
}

// ExerciseStart is the gym_exercise_start result.
type ExerciseStart struct {
	Context   *ExerciseContext  `json:"context"`
	Workspace string            `json:"workspace"`
	Env       map[string]string `json:"env,omitempty"`
	// Fresh is true when a new attempt began; false when one was resumed.
	Fresh   bool     `json:"fresh"`
	Notices []string `json:"notices,omitempty"`
	Next    string   `json:"next,omitempty"`
}

// AnswerSubmission is the gym_answer_submit result. Nothing is graded.
type AnswerSubmission struct {
	Exercise   string   `json:"exercise"`
	Saved      []string `json:"saved"`
	Unanswered []string `json:"unanswered,omitempty"`
	Graded     bool     `json:"graded"`
	Next       string   `json:"next,omitempty"`
}

func addExerciseTools(srv *mcp.Server, backend Backend) {
	type listArgs struct {
		Track     string `json:"track,omitempty" jsonschema:"Optional track filter (e.g. gx-ia, sec503)"`
		Tag       string `json:"tag,omitempty" jsonschema:"Optional exact tag filter (e.g. tshark, tcpdump, bpf)"`
		Objective string `json:"objective,omitempty" jsonschema:"Optional objective filter: exact (7.2) or a whole domain (7)"`
		Skill     string `json:"skill,omitempty" jsonschema:"Optional exact skill filter"`
		Text      string `json:"text,omitempty" jsonschema:"Optional case-insensitive search over name, title, description, tags and skills; every word must match"`
		Status    string `json:"status,omitempty" jsonschema:"Optional completion filter: not_started, in_progress, or completed"`
		Limit     int    `json:"limit,omitempty" jsonschema:"Maximum exercises to return (default 25)"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "gym_exercises",
		Description: "List or search the installed exercises by track, tag, objective, skill, free text or completion state. Returns name, title, difficulty, estimated time, objective, skills, tags and whether the learner completed it. Start one with gym_exercise_start.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args listArgs) (*mcp.CallToolResult, any, error) {
		list, err := backend.ListExercises(ctx, ExerciseFilter{
			Track:     strings.TrimSpace(args.Track),
			Tag:       strings.TrimSpace(args.Tag),
			Objective: strings.TrimSpace(args.Objective),
			Skill:     strings.TrimSpace(args.Skill),
			Text:      strings.TrimSpace(args.Text),
			Status:    strings.TrimSpace(args.Status),
			Limit:     args.Limit,
		})
		if err != nil {
			return errorResult(err), nil, nil
		}
		if list.Exercises == nil {
			list.Exercises = []ExerciseSummary{}
		}
		return jsonResult(list), nil, nil
	})

	type startArgs struct {
		Exercise string `json:"exercise" jsonschema:"Exercise name from gym_exercises"`
		Fresh    bool   `json:"fresh,omitempty" jsonschema:"Set true to discard an in-progress attempt and begin a new one (new generated data, previous files archived)"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "gym_exercise_start",
		Description: "Start an exercise for the learner exactly as `gymctl start` does: prepare its workspace (generated or static artifacts, QUESTION.md), make it the current exercise and return the brief, workspace path, shell variables and answer fields. Resumes an in-progress attempt unless fresh is true. Only local exercises can be started here.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args startArgs) (*mcp.CallToolResult, any, error) {
		name := strings.TrimSpace(args.Exercise)
		if name == "" {
			return errorResult(errors.New("exercise is required; find one with gym_exercises")), nil, nil
		}
		started, err := backend.StartExercise(ctx, name, args.Fresh)
		if err != nil {
			return errorResult(err), nil, nil
		}
		return jsonResult(started), nil, nil
	})

	type submitArgs struct {
		Exercise string            `json:"exercise,omitempty" jsonschema:"Optional exercise name; defaults to the currently active exercise"`
		Answers  map[string]string `json:"answers" jsonschema:"Answer field key to the learner's value. Keys come from answerFields in gym_context; a multiple-choice field takes the choice letter or text"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "gym_answer_submit",
		Description: "Save the learner's own answers for the active (or named) exercise, validated the same way as `/answers key=value` and `gymctl grade`. Nothing is graded and no expected value is revealed; run gym_check afterwards. If any field is rejected, nothing is saved. During a strict exam only the exam's own questions accept answers, and they are graded when the exam is submitted.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args submitArgs) (*mcp.CallToolResult, any, error) {
		if len(args.Answers) == 0 {
			return errorResult(errors.New("answers is empty; pass at least one key and value")), nil, nil
		}
		saved, err := backend.SubmitAnswers(ctx, strings.TrimSpace(args.Exercise), args.Answers)
		if err != nil {
			return errorResult(err), nil, nil
		}
		return jsonResult(saved), nil, nil
	})
}

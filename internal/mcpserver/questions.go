package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"gymctl/internal/questions"
)

// SafeQuestion is what an agent sees of a question. For mcq and short_answer
// it never carries the correct choice, accepted answers, explanation or the
// bank's file path; those stay in the server until the learner has answered.
type SafeQuestion struct {
	ID         string             `json:"id"`
	Type       string             `json:"type"`
	Track      string             `json:"track,omitempty"`
	Objective  string             `json:"objective,omitempty"`
	Skill      string             `json:"skill,omitempty"`
	Exercise   string             `json:"exercise,omitempty"`
	Difficulty string             `json:"difficulty,omitempty"`
	Prompt     string             `json:"prompt"`
	Choices    []questions.Choice `json:"choices,omitempty"`
	Tags       []string           `json:"tags,omitempty"`
	// GradedBy is "server" (use gym_question_answer) or "agent" (grade
	// against Rubric, then gym_record_coaching).
	GradedBy string `json:"gradedBy"`
	// Rubric and GraderNotes are only set when the agent is the grader.
	Rubric      []string `json:"rubric,omitempty"`
	GraderNotes string   `json:"graderNotes,omitempty"`
}

// QuestionSet is the gym_question_next result. It is never null: an empty
// draw explains itself.
type QuestionSet struct {
	Questions []SafeQuestion          `json:"questions"`
	Count     int                     `json:"count"`
	Seed      int64                   `json:"seed,omitempty"`
	Reason    string                  `json:"reason,omitempty"`
	Available *questions.Availability `json:"available,omitempty"`
	Next      string                  `json:"next,omitempty"`
}

// AnswerResult is the gym_question_answer result, sent after grading.
type AnswerResult struct {
	QuestionID    string `json:"questionId"`
	Type          string `json:"type"`
	Correct       bool   `json:"correct"`
	CorrectAnswer string `json:"correctAnswer,omitempty"`
	Explanation   string `json:"explanation,omitempty"`
	Recorded      bool   `json:"recorded"`
	RecordError   string `json:"recordError,omitempty"`
}

func safeQuestion(q questions.Question) SafeQuestion {
	out := SafeQuestion{
		ID:         q.ID,
		Type:       string(q.Type),
		Track:      q.Track,
		Objective:  q.Objective,
		Skill:      q.Skill,
		Exercise:   q.Exercise,
		Difficulty: q.Difficulty,
		Prompt:     q.Prompt,
		Tags:       q.Tags,
	}
	if q.Deterministic() {
		out.GradedBy = "server"
		out.Choices = q.Choices
		return out
	}
	out.GradedBy = "agent"
	out.Rubric = q.Rubric
	out.GraderNotes = q.Explanation
	return out
}

// issuedQuestions remembers the questions handed out in this server session,
// with their shuffled answer keys, so answers are graded against what the
// learner was actually shown.
type issuedQuestions struct {
	mu   sync.Mutex
	byID map[string]questions.Question
}

func (i *issuedQuestions) put(q questions.Question) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.byID[q.ID] = q
}

func (i *issuedQuestions) get(id string) (questions.Question, bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	q, ok := i.byID[id]
	return q, ok
}

func (i *issuedQuestions) drop(id string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	delete(i.byID, id)
}

func addQuestionTools(srv *mcp.Server, backend Backend) {
	issued := &issuedQuestions{byID: map[string]questions.Question{}}

	type questionArgs struct {
		Track      string `json:"track,omitempty" jsonschema:"Optional track or exam ID filter (e.g. gx-ia)"`
		Exercise   string `json:"exercise,omitempty" jsonschema:"Optional exercise name; its questions come first and the rest of the track fills the round"`
		Objective  string `json:"objective,omitempty" jsonschema:"Optional objective filter: exact (7.2) or a whole domain (7)"`
		Skill      string `json:"skill,omitempty" jsonschema:"Optional skill filter: matches the question's skill or tags, or the skills and tags of its linked exercise"`
		Type       string `json:"type,omitempty" jsonschema:"Optional exact question type: mcq, short_answer, viva, or counterfactual"`
		Difficulty string `json:"difficulty,omitempty" jsonschema:"Optional difficulty filter (beginner, intermediate, advanced)"`
		Mode       string `json:"mode,omitempty" jsonschema:"Question mode: mixed (default), mcq, short_answer, viva (viva and counterfactual), or counterfactual"`
		Count      int    `json:"count,omitempty" jsonschema:"Number of questions to select (default 3)"`
		Seed       int64  `json:"seed,omitempty" jsonschema:"Optional seed for reproducible selection and choice order"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "gym_question_next",
		Description: "Draw questions from the active packs' question banks, filtered by track, objective, skill, type, difficulty or exercise. mcq and short_answer come without their answer or explanation (gradedBy: server): send the learner's reply to gym_question_answer. viva and counterfactual come with a rubric (gradedBy: agent): grade the reply yourself, then record it with gym_record_coaching. When nothing matches, questions is empty and reason and available say what to ask for instead.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args questionArgs) (*mcp.CallToolResult, any, error) {
		sel, err := backend.SelectQuestions(ctx, questions.SelectOptions{
			Track:      args.Track,
			Exercise:   args.Exercise,
			Objective:  args.Objective,
			Skill:      args.Skill,
			Type:       args.Type,
			Difficulty: args.Difficulty,
			Mode:       args.Mode,
			Count:      args.Count,
			Seed:       args.Seed,
		})
		if err != nil {
			return errorResult(err), nil, nil
		}
		set := QuestionSet{Questions: []SafeQuestion{}}
		if sel != nil {
			set.Seed = sel.Seed
			for _, q := range sel.Questions {
				issued.put(q)
				set.Questions = append(set.Questions, safeQuestion(q))
			}
			if len(sel.Questions) == 0 {
				set.Reason = sel.Reason
				available := sel.Available
				set.Available = &available
			}
		}
		set.Count = len(set.Questions)
		if set.Count == 0 {
			set.Seed = 0
			if set.Reason == "" {
				set.Reason = "no questions matched these filters"
			}
			set.Next = "Loosen a filter using the values in available, or grade a viva of your own on the current exercise."
		} else {
			set.Next = "Ask one question at a time. gradedBy server: gym_question_answer {questionId, answer}. gradedBy agent: grade against rubric, then gym_record_coaching {questionId, passed, score, feedback}."
		}
		return jsonResult(set), nil, nil
	})

	type answerArgs struct {
		QuestionID string `json:"questionId" jsonschema:"ID of an mcq or short_answer question from gym_question_next in this session"`
		Answer     string `json:"answer" jsonschema:"The learner's own answer: the choice letter or choice text for mcq, or the typed value for short_answer"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "gym_question_answer",
		Description: "Grade the learner's answer to an mcq or short_answer question drawn with gym_question_next. Returns correct or incorrect with the correct answer and explanation, and records the attempt in tutor state and telemetry. Each drawn question can be answered once; pass only what the learner actually answered.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args answerArgs) (*mcp.CallToolResult, any, error) {
		id := strings.TrimSpace(args.QuestionID)
		q, ok := issued.get(id)
		if !ok {
			return errorResult(fmt.Errorf("question %q is not waiting for an answer in this session (unknown, or already graded); draw it again with gym_question_next", id)), nil, nil
		}
		if !q.Deterministic() {
			return errorResult(fmt.Errorf("question %q is a %s question: grade the reply against its rubric and record it with gym_record_coaching", id, q.Type)), nil, nil
		}
		if strings.TrimSpace(args.Answer) == "" {
			return errorResult(errors.New("answer is empty; pass the learner's answer")), nil, nil
		}
		passed, detail := questions.GradeDeterministic(q, args.Answer)
		score := 0
		if passed {
			score = 100
		}
		issued.drop(id)
		res := AnswerResult{
			QuestionID:    q.ID,
			Type:          string(q.Type),
			Correct:       passed,
			CorrectAnswer: q.CorrectAnswer(),
			Explanation:   strings.TrimSpace(q.Explanation),
			Recorded:      true,
		}
		if err := backend.RecordQuizResult(ctx, attemptRecord(q, passed, score, detail)); err != nil {
			res.Recorded = false
			res.RecordError = err.Error()
		}
		return jsonResult(res), nil, nil
	})

	type recordArgs struct {
		Exercise   string `json:"exercise,omitempty" jsonschema:"Exercise name"`
		CoachTier  int    `json:"coachTier,omitempty" jsonschema:"Socratic escalation tier reached (1..4)"`
		QuestionID string `json:"questionId,omitempty" jsonschema:"Question ID when recording a viva or counterfactual outcome you graded"`
		Type       string `json:"type,omitempty" jsonschema:"viva (default) or counterfactual; only needed for a question you wrote yourself"`
		Track      string `json:"track,omitempty" jsonschema:"Track ID; only needed for a question you wrote yourself"`
		Objective  string `json:"objective,omitempty" jsonschema:"Objective ID; only needed for a question you wrote yourself"`
		Passed     bool   `json:"passed,omitempty" jsonschema:"Whether the learner passed the question"`
		Score      int    `json:"score,omitempty" jsonschema:"Optional 0-100 rubric score"`
		Feedback   string `json:"feedback,omitempty" jsonschema:"Brief coaching feedback summary"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "gym_record_coaching",
		Description: "Record the Socratic coaching tier reached, or your verdict on a viva or counterfactual question, into tutor state and telemetry (it moves readiness and weak-topic data). For a question from gym_question_next only questionId, passed, score and feedback are needed. mcq and short_answer are graded by gym_question_answer and cannot be recorded here.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args recordArgs) (*mcp.CallToolResult, any, error) {
		var rec *questions.QuizAttemptRecord
		if id := strings.TrimSpace(args.QuestionID); id != "" {
			if args.Score < 0 || args.Score > 100 {
				return errorResult(errors.New("score must be between 0 and 100")), nil, nil
			}
			// What may be recorded is decided by the question bank, not by what
			// this session happens to remember: a question that was already
			// answered, was drawn before a restart or was never drawn is still
			// an mcq or short_answer if the bank says so.
			q, ok := issued.get(id)
			if !ok {
				var err error
				if q, ok, err = backend.FindQuestion(ctx, id); err != nil {
					return errorResult(fmt.Errorf("cannot record %q: the question banks could not be read to confirm its type: %w", id, err)), nil, nil
				}
			}
			if ok {
				if q.Deterministic() {
					return errorResult(fmt.Errorf("question %q is a %s question graded by gymctl and cannot be recorded here: draw it with gym_question_next and send the learner's answer to gym_question_answer", q.ID, q.Type)), nil, nil
				}
				r := attemptRecord(q, args.Passed, args.Score, args.Feedback)
				if r.Exercise == "" {
					r.Exercise = args.Exercise
				}
				rec = &r
			} else {
				qType := questions.QuestionType(strings.ToLower(strings.TrimSpace(args.Type)))
				switch qType {
				case "":
					qType = questions.TypeViva
				case questions.TypeViva, questions.TypeCounterfactual:
				default:
					return errorResult(fmt.Errorf("type %q cannot be recorded here: use viva or counterfactual; mcq and short_answer are graded by gym_question_answer", args.Type)), nil, nil
				}
				rec = &questions.QuizAttemptRecord{
					QuestionID: id,
					Type:       qType,
					Track:      args.Track,
					Objective:  args.Objective,
					Exercise:   args.Exercise,
					Passed:     args.Passed,
					Score:      args.Score,
					Feedback:   args.Feedback,
				}
			}
		}
		if args.CoachTier <= 0 && rec == nil {
			return errorResult(errors.New("nothing to record: pass coachTier, or questionId with passed")), nil, nil
		}
		out := map[string]any{"ok": true}
		if args.CoachTier > 0 {
			if err := backend.RecordCoachTier(ctx, args.Exercise, args.CoachTier); err != nil {
				return errorResult(err), nil, nil
			}
			out["coachTier"] = args.CoachTier
		}
		if rec != nil {
			if err := backend.RecordQuizResult(ctx, *rec); err != nil {
				return errorResult(err), nil, nil
			}
			out["recorded"] = map[string]any{"questionId": rec.QuestionID, "type": rec.Type, "passed": rec.Passed}
		}
		return jsonResult(out), nil, nil
	})
}

func attemptRecord(q questions.Question, passed bool, score int, feedback string) questions.QuizAttemptRecord {
	return questions.QuizAttemptRecord{
		QuestionID: q.ID,
		Type:       q.Type,
		Track:      q.Track,
		Objective:  q.Objective,
		Skill:      q.Skill,
		Tags:       q.Tags,
		Exercise:   q.Exercise,
		Passed:     passed,
		Score:      score,
		Feedback:   feedback,
	}
}

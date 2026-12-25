package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"gymctl/internal/questions"
)

const (
	secretExplanation = "EXPLANATION-MUST-STAY-HIDDEN"
	secretShortAnswer = "ip.flags.rb == 1"
	secretAccepted    = "ip.flags.rb eq 1"
	secretSourcePath  = "/packs/gx-prep/questions/gx-ia.yaml"
)

func testPool() []questions.Question {
	return []questions.Question{
		{
			ID: "q-mcq", Type: questions.TypeMCQ, Track: "gx-ia", Objective: "7.2", Difficulty: "intermediate",
			Exercise: "gx-ia-ip-headers-frag-001", Prompt: "Which flag marks the last fragment?",
			Choices: []questions.Choice{
				{Key: "A", Text: "DF set"}, {Key: "B", Text: "MF clear with a non-zero offset"},
				{Key: "C", Text: "MF set"}, {Key: "D", Text: "Reserved bit set"},
			},
			Answer: "B", Explanation: secretExplanation + " mcq", Source: secretSourcePath,
		},
		{
			ID: "q-short", Type: questions.TypeShortAnswer, Track: "gx-ia", Objective: "7.1", Skill: "display-filters",
			Prompt: "Write the display filter for the reserved bit.", Answer: secretShortAnswer,
			Accept: []string{secretAccepted}, Explanation: secretExplanation + " short", Source: secretSourcePath,
		},
		{
			ID: "q-twist", Type: questions.TypeCounterfactual, Track: "gx-ia", Objective: "1.1", Tags: []string{"tls"},
			Prompt: "What breaks with ECH?", Rubric: []string{"Names the outer SNI"}, Explanation: "Outer SNI is the fronting name.",
			Source: secretSourcePath,
		},
	}
}

type toolSession struct {
	t       *testing.T
	session *mcp.ClientSession
}

func connect(t *testing.T, backend Backend) toolSession {
	t.Helper()
	ctx := context.Background()
	srv := New("test", backend)
	t1, t2 := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(ctx, t1, nil); err != nil {
		t.Fatalf("server connect: %v", err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0"}, nil)
	session, err := client.Connect(ctx, t2, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return toolSession{t: t, session: session}
}

// call returns the tool's text and whether it reported an error.
func (s toolSession) call(name string, args map[string]any) (string, bool) {
	s.t.Helper()
	res, err := s.session.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		s.t.Fatalf("CallTool(%s): %v", name, err)
	}
	return res.Content[0].(*mcp.TextContent).Text, res.IsError
}

func (s toolSession) draw(args map[string]any) QuestionSet {
	s.t.Helper()
	text, isErr := s.call("gym_question_next", args)
	if isErr {
		s.t.Fatalf("gym_question_next failed: %s", text)
	}
	var set QuestionSet
	if err := json.Unmarshal([]byte(text), &set); err != nil {
		s.t.Fatalf("gym_question_next is not a QuestionSet: %v\n%s", err, text)
	}
	return set
}

// TestQuestionNextNeverLeaksAnswers is the spoiler guarantee: whatever is
// drawn, no answer, accepted alternative, explanation or bank path of a
// server-graded question may appear in the response.
func TestQuestionNextNeverLeaksAnswers(t *testing.T) {
	backend := &fakeBackend{pool: testPool()}
	s := connect(t, backend)

	text, isErr := s.call("gym_question_next", map[string]any{"track": "gx-ia", "count": 10})
	if isErr {
		t.Fatalf("gym_question_next failed: %s", text)
	}
	for _, secret := range []string{secretExplanation, secretShortAnswer, secretAccepted, secretSourcePath, "questions/gx-ia.yaml"} {
		if strings.Contains(text, secret) {
			t.Errorf("gym_question_next leaked %q:\n%s", secret, text)
		}
	}

	var raw struct {
		Questions []map[string]json.RawMessage `json:"questions"`
	}
	if err := json.Unmarshal([]byte(text), &raw); err != nil {
		t.Fatal(err)
	}
	if len(raw.Questions) != 3 {
		t.Fatalf("expected 3 questions, got %d", len(raw.Questions))
	}
	allowed := map[string]bool{
		"id": true, "type": true, "track": true, "objective": true, "skill": true, "exercise": true,
		"difficulty": true, "prompt": true, "choices": true, "tags": true, "gradedBy": true,
	}
	for _, q := range raw.Questions {
		var gradedBy, qType string
		_ = json.Unmarshal(q["gradedBy"], &gradedBy)
		_ = json.Unmarshal(q["type"], &qType)
		if gradedBy == "agent" {
			if qType != "counterfactual" || len(q["rubric"]) == 0 {
				t.Errorf("agent-graded question should be the counterfactual with its rubric: %s", q["id"])
			}
			continue
		}
		for key := range q {
			if !allowed[key] {
				t.Errorf("server-graded question %s exposes field %q", q["id"], key)
			}
		}
		// A choice may carry only its display letter and text.
		var choices []map[string]json.RawMessage
		_ = json.Unmarshal(q["choices"], &choices)
		for _, c := range choices {
			if len(c) != 2 || c["key"] == nil || c["text"] == nil {
				t.Errorf("choice of %s has unexpected fields: %v", q["id"], c)
			}
		}
	}
}

func TestQuestionAnswerGradesAndRecords(t *testing.T) {
	backend := &fakeBackend{pool: testPool()}
	s := connect(t, backend)
	set := s.draw(map[string]any{"track": "gx-ia", "count": 10})

	// The MCQ was shuffled; find the letter now showing the correct text.
	var correctKey, wrongKey string
	for _, q := range set.Questions {
		if q.ID != "q-mcq" {
			continue
		}
		for i, c := range q.Choices {
			if want := string(rune('A' + i)); c.Key != want {
				t.Errorf("choice %d should be relabeled %s, got %s", i, want, c.Key)
			}
			if c.Text == "MF clear with a non-zero offset" {
				correctKey = c.Key
			} else {
				wrongKey = c.Key
			}
		}
	}
	if correctKey == "" {
		t.Fatal("correct choice missing from the shuffled MCQ")
	}

	if text, isErr := s.call("gym_question_answer", map[string]any{"questionId": "q-mcq", "answer": ""}); !isErr {
		t.Fatalf("an empty answer must be rejected: %s", text)
	}
	text, isErr := s.call("gym_question_answer", map[string]any{"questionId": "q-mcq", "answer": strings.ToLower(correctKey)})
	if isErr {
		t.Fatalf("gym_question_answer: %s", text)
	}
	var res AnswerResult
	if err := json.Unmarshal([]byte(text), &res); err != nil {
		t.Fatal(err)
	}
	if !res.Correct || !res.Recorded || !strings.Contains(res.Explanation, secretExplanation) || !strings.HasPrefix(res.CorrectAnswer, correctKey+": ") {
		t.Fatalf("unexpected result for the correct letter %s: %+v", correctKey, res)
	}
	if text, isErr := s.call("gym_question_answer", map[string]any{"questionId": "q-mcq", "answer": wrongKey}); !isErr {
		t.Fatalf("a graded question must not be answerable twice: %s", text)
	}

	// Short answers ignore case and whitespace.
	text, isErr = s.call("gym_question_answer", map[string]any{"questionId": "q-short", "answer": "IP.flags.rb==1"})
	if isErr || !strings.Contains(text, `"correct": true`) {
		t.Fatalf("whitespace-insensitive short answer should pass: %s", text)
	}

	if text, isErr := s.call("gym_question_answer", map[string]any{"questionId": "q-twist", "answer": "outer SNI"}); !isErr {
		t.Fatalf("a rubric question must not be graded by the server: %s", text)
	}
	if text, isErr := s.call("gym_question_answer", map[string]any{"questionId": "never-drawn", "answer": "A"}); !isErr {
		t.Fatalf("an undrawn question must be rejected: %s", text)
	}

	if len(backend.recordedQuiz) != 2 {
		t.Fatalf("expected 2 recorded attempts, got %+v", backend.recordedQuiz)
	}
	mcq, short := backend.recordedQuiz[0], backend.recordedQuiz[1]
	if mcq.Type != questions.TypeMCQ || !mcq.Passed || mcq.Score != 100 || mcq.Objective != "7.2" || mcq.Exercise != "gx-ia-ip-headers-frag-001" {
		t.Errorf("mcq record: %+v", mcq)
	}
	if short.Type != questions.TypeShortAnswer || !short.Passed || short.Skill != "display-filters" {
		t.Errorf("short_answer record: %+v", short)
	}
}

func TestQuestionAnswerRecordsFailures(t *testing.T) {
	backend := &fakeBackend{pool: testPool()}
	s := connect(t, backend)
	s.draw(map[string]any{"type": "short_answer"})

	text, isErr := s.call("gym_question_answer", map[string]any{"questionId": "q-short", "answer": "ip.flags.df == 1"})
	if isErr {
		t.Fatalf("gym_question_answer: %s", text)
	}
	var res AnswerResult
	if err := json.Unmarshal([]byte(text), &res); err != nil {
		t.Fatal(err)
	}
	if res.Correct || res.CorrectAnswer != secretShortAnswer || len(backend.recordedQuiz) != 1 || backend.recordedQuiz[0].Passed {
		t.Fatalf("wrong answer should be recorded as a failure and then explained: %+v / %+v", res, backend.recordedQuiz)
	}
}

func TestRecordCoachingUsesRealQuestionType(t *testing.T) {
	backend := &fakeBackend{pool: testPool()}
	s := connect(t, backend)
	s.draw(map[string]any{"track": "gx-ia", "count": 10})

	if text, isErr := s.call("gym_record_coaching", map[string]any{"questionId": "q-mcq", "passed": true}); !isErr {
		t.Fatalf("an agent must not self-report an mcq result: %s", text)
	}
	if text, isErr := s.call("gym_record_coaching", map[string]any{"questionId": "own-1", "type": "mcq", "passed": true}); !isErr {
		t.Fatalf("an agent-written mcq must be rejected: %s", text)
	}
	if text, isErr := s.call("gym_record_coaching", map[string]any{}); !isErr {
		t.Fatalf("recording nothing must be an error: %s", text)
	}

	if text, isErr := s.call("gym_record_coaching", map[string]any{"questionId": "q-twist", "passed": true, "score": 80, "feedback": "named the outer SNI"}); isErr {
		t.Fatalf("gym_record_coaching: %s", text)
	}
	if text, isErr := s.call("gym_record_coaching", map[string]any{"questionId": "own-1", "exercise": "gx-ia-tls-decrypt-001", "track": "gx-ia", "objective": "1.1", "passed": false}); isErr {
		t.Fatalf("gym_record_coaching (agent-written viva): %s", text)
	}
	if len(backend.recordedQuiz) != 2 {
		t.Fatalf("expected 2 records, got %+v", backend.recordedQuiz)
	}
	twist, own := backend.recordedQuiz[0], backend.recordedQuiz[1]
	if twist.Type != questions.TypeCounterfactual || twist.Objective != "1.1" || twist.Track != "gx-ia" || twist.Score != 80 || len(twist.Tags) != 1 {
		t.Errorf("issued counterfactual should be recorded with its own metadata: %+v", twist)
	}
	if own.Type != questions.TypeViva || own.Passed || own.Exercise != "gx-ia-tls-decrypt-001" {
		t.Errorf("agent-written question should default to viva: %+v", own)
	}
}

func TestQuestionNextFiltersAndEmptyResult(t *testing.T) {
	backend := &fakeBackend{pool: testPool()}
	s := connect(t, backend)

	set := s.draw(map[string]any{"track": "gx-ia", "objective": "7", "skill": "display-filters", "type": "short_answer", "difficulty": "", "count": 5})
	if set.Count != 1 || set.Questions[0].ID != "q-short" {
		t.Fatalf("filters should narrow to q-short: %+v", set)
	}
	if got := backend.lastSelect; got.Objective != "7" || got.Skill != "display-filters" || got.Type != "short_answer" {
		t.Fatalf("filters not passed to the backend: %+v", got)
	}

	text, isErr := s.call("gym_question_next", map[string]any{"track": "sec503", "mode": "mcq"})
	if isErr || strings.TrimSpace(text) == "null" {
		t.Fatalf("an empty draw must be an explicit result: %s", text)
	}
	var empty QuestionSet
	if err := json.Unmarshal([]byte(text), &empty); err != nil {
		t.Fatal(err)
	}
	if empty.Count != 0 || empty.Questions == nil || !strings.Contains(empty.Reason, "sec503") || empty.Available == nil || len(empty.Available.Tracks) != 1 || empty.Available.Tracks[0] != "gx-ia" {
		t.Fatalf("empty draw should carry a reason and the available tracks: %s", text)
	}
	if !strings.Contains(text, `"questions": []`) {
		t.Fatalf("questions should be an empty list, not null: %s", text)
	}
}

func TestInitializeReturnsTeachingInstructions(t *testing.T) {
	s := connect(t, &fakeBackend{})
	got := s.session.InitializeResult().Instructions
	for _, want := range []string{
		"Teaching loop", "gym_exercises", "gym_exercise_start", "gym_answer_submit", "gym_question_answer",
		"gym_record_coaching", "Hint before telling", "--teach", "--learner", "--agent-hooks",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("instructions missing %q", want)
		}
	}
}

func TestExerciseTools(t *testing.T) {
	backend := &fakeBackend{}
	s := connect(t, backend)

	text, isErr := s.call("gym_exercises", map[string]any{"track": "gx-ia", "tag": "tshark", "objective": "1", "skill": "tls-keylog", "text": "decrypt"})
	if isErr || !strings.Contains(text, `"completed": true`) || !strings.Contains(text, `"estimatedTime": "20m"`) {
		t.Fatalf("gym_exercises: %s", text)
	}
	want := ExerciseFilter{Track: "gx-ia", Tag: "tshark", Objective: "1", Skill: "tls-keylog", Text: "decrypt"}
	if backend.lastFilter != want {
		t.Fatalf("filter = %+v, want %+v", backend.lastFilter, want)
	}
	text, isErr = s.call("gym_exercises", map[string]any{"track": "nope"})
	if isErr || !strings.Contains(text, `"exercises": []`) || !strings.Contains(text, "reason") {
		t.Fatalf("an empty search should be explicit: %s", text)
	}

	if text, isErr := s.call("gym_exercise_start", map[string]any{"exercise": " "}); !isErr {
		t.Fatalf("a blank exercise must be rejected: %s", text)
	}
	text, isErr = s.call("gym_exercise_start", map[string]any{"exercise": "gx-ia-tls-decrypt-001", "fresh": true})
	if isErr || !strings.Contains(text, `"workspace"`) || !strings.Contains(text, "answerFields") {
		t.Fatalf("gym_exercise_start: %s", text)
	}
	if len(backend.started) != 1 || !backend.startedFresh {
		t.Fatalf("start not forwarded: %+v fresh=%v", backend.started, backend.startedFresh)
	}

	if text, isErr := s.call("gym_answer_submit", map[string]any{"answers": map[string]any{}}); !isErr {
		t.Fatalf("empty answers must be rejected: %s", text)
	}
	text, isErr = s.call("gym_answer_submit", map[string]any{"answers": map[string]any{"portal_password": "hunter2"}})
	if isErr || !strings.Contains(text, `"graded": false`) || strings.Contains(text, "hunter2") {
		t.Fatalf("gym_answer_submit should save without grading or echoing values: %s", text)
	}
	if backend.submitted["portal_password"] != "hunter2" {
		t.Fatalf("answers not forwarded: %+v", backend.submitted)
	}
}

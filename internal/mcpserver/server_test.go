package mcpserver

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"gymctl/internal/questions"
	"gymctl/internal/telemetry"
	"gymctl/internal/termemu"
)

type fakeBackend struct {
	recordedTier int
	recordedQuiz []questions.QuizAttemptRecord
	pool         []questions.Question
	lastSelect   questions.SelectOptions
	deck         bool
	started      []string
	startedFresh bool
	submitted    map[string]string
	lastFilter   ExerciseFilter
}

func (f *fakeBackend) ExerciseContext(_ context.Context, _ string) (*ExerciseContext, error) {
	return &ExerciseContext{
		Name:        "gx-ia-tls-decrypt-001",
		Title:       "Decrypt TLS and pull the secrets out",
		Track:       "gx-ia",
		Objective:   "1.1",
		Description: "Decrypt three of four TLS sessions.",
		AnswerFields: []SafeAnswerField{
			{Key: "portal_password", Prompt: "POSTed login password", Type: "string"},
		},
		WorkspaceFiles: []string{"artifacts/tls-keylog-333.pcap", "artifacts/tls-keylog-333.keylog"},
		Status:         "in_progress",
		CoachTier:      1,
	}, nil
}

func (f *fakeBackend) RunCheck(_ context.Context, _ string) (*CheckSummary, error) {
	return &CheckSummary{
		Exercise:    "gx-ia-tls-decrypt-001",
		AllPassed:   false,
		PassedCount: 1,
		TotalCount:  6,
		Checks: []SafeCheckOutcome{
			{Name: "decryptable_sessions", Passed: true},
			{Name: "portal_password", Passed: false, Message: "missing key \"portal_password\" in answer.txt"},
		},
	}, nil
}

func (f *fakeBackend) HintLadder(_ context.Context, _ string, _ bool) (*HintSnapshot, error) {
	return &HintSnapshot{
		Exercise:       "gx-ia-tls-decrypt-001",
		UnlockedHints:  []string{"Hand tshark the key log via -o tls.keylog_file:..."},
		HintsUsed:      1,
		HintsRemaining: 2,
	}, nil
}

func (f *fakeBackend) Objectives(_ context.Context, track string) (*ObjectiveOverview, error) {
	return &ObjectiveOverview{Track: track, Name: "GX-IA", Total: 14, NotStarted: 14}, nil
}

func (f *fakeBackend) SelectQuestions(_ context.Context, opts questions.SelectOptions) (*questions.Selection, error) {
	f.lastSelect = opts
	if f.pool == nil {
		return &questions.Selection{Seed: 7, Questions: []questions.Question{{ID: "q-1", Type: questions.TypeViva, Prompt: "Why didn't the 4th session decrypt?"}}}, nil
	}
	sel := &questions.Selection{Seed: 7, Questions: questions.Select(f.pool, opts)}
	for i := range sel.Questions {
		sel.Questions[i] = questions.ShuffleChoices(sel.Questions[i], 7)
	}
	if len(sel.Questions) == 0 {
		sel.Reason = "no questions match track=" + opts.Track
		sel.Available = questions.Describe(f.pool, opts.Track)
	}
	return sel, nil
}

func (f *fakeBackend) FindQuestion(_ context.Context, id string) (questions.Question, bool, error) {
	for _, q := range f.pool {
		if q.ID == id {
			return q, true, nil
		}
	}
	return questions.Question{}, false, nil
}

func (f *fakeBackend) ListExercises(_ context.Context, filter ExerciseFilter) (*ExerciseList, error) {
	f.lastFilter = filter
	if filter.Track == "nope" {
		return &ExerciseList{Reason: "no installed exercise matches these filters", Tracks: []string{"gx-ia"}}, nil
	}
	return &ExerciseList{Count: 1, Matched: 1, Exercises: []ExerciseSummary{{
		Name: "gx-ia-tls-decrypt-001", Title: "Decrypt TLS", Track: "gx-ia", Difficulty: "intermediate",
		EstimatedTime: "20m", Objective: "1.1", Skills: []string{"tls-keylog"}, Status: "completed", Completed: true,
	}}}, nil
}

func (f *fakeBackend) StartExercise(ctx context.Context, name string, fresh bool) (*ExerciseStart, error) {
	f.started = append(f.started, name)
	f.startedFresh = fresh
	ec, _ := f.ExerciseContext(ctx, name)
	return &ExerciseStart{Context: ec, Workspace: "/home/learner/.gym/workdir/" + name, Fresh: fresh}, nil
}

func (f *fakeBackend) SubmitAnswers(_ context.Context, name string, answers map[string]string) (*AnswerSubmission, error) {
	f.submitted = answers
	return &AnswerSubmission{Exercise: name, Saved: []string{"portal_password"}}, nil
}

func (f *fakeBackend) DeckAttached(context.Context) bool { return f.deck }

func (f *fakeBackend) RecordCoachTier(_ context.Context, _ string, tier int) error {
	f.recordedTier = tier
	return nil
}

func (f *fakeBackend) RecordQuizResult(_ context.Context, rec questions.QuizAttemptRecord) error {
	f.recordedQuiz = append(f.recordedQuiz, rec)
	return nil
}

func (f *fakeBackend) TerminalSnapshot(_ context.Context, _ int) (termemu.Snapshot, error) {
	return termemu.Snapshot{Active: true, Text: "$ tshark -r $PCAP -Y http\n(0 packets)"}, nil
}

func (f *fakeBackend) Readiness(_ context.Context, target string) (*ReadinessReport, error) {
	return &ReadinessReport{Target: target, Name: "GX-IA", OverallReadinessPct: 42, Verdict: "BUILDING"}, nil
}

func (f *fakeBackend) Telemetry(_ context.Context, track string) (*telemetry.Profile, error) {
	return &telemetry.Profile{Track: track, TotalEvents: 4}, nil
}

func TestMCPServerToolRoundTrip(t *testing.T) {
	ctx := context.Background()
	backend := &fakeBackend{}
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
	defer func() { _ = session.Close() }()

	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if len(tools.Tools) != 14 {
		t.Fatalf("expected 14 MCP tools, got %d", len(tools.Tools))
	}

	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "gym_context"})
	if err != nil {
		t.Fatalf("CallTool(gym_context): %v", err)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(text, "gx-ia-tls-decrypt-001") || strings.Contains(text, "answer-key") {
		t.Fatalf("unexpected gym_context output: %s", text)
	}

	uiRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "gym_ui",
		Arguments: map[string]any{
			"kind":  "checklist",
			"title": "Triage ladder",
			"items": []map[string]any{
				{"label": "Identify protocol", "state": "done"},
				{"label": "Locate field offset", "state": "doing"},
			},
		},
	})
	if err != nil {
		t.Fatalf("CallTool(gym_ui): %v", err)
	}
	if uiText := uiRes.Content[0].(*mcp.TextContent).Text; !strings.Contains(uiText, `"rendered": false`) || !strings.Contains(uiText, "No gymctl coach deck") {
		t.Fatalf("gym_ui must not claim to render without a deck: %s", uiText)
	}
	backend.deck = true
	uiRes, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "gym_ui", Arguments: map[string]any{"kind": "card", "title": "T", "body": "B"}})
	if err != nil {
		t.Fatalf("CallTool(gym_ui): %v", err)
	}
	if uiText := uiRes.Content[0].(*mcp.TextContent).Text; !strings.Contains(uiText, `"rendered": true`) {
		t.Fatalf("gym_ui with a deck attached: %s", uiText)
	}

	if _, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "gym_record_coaching",
		Arguments: map[string]any{"exercise": "gx-ia-tls-decrypt-001", "coachTier": 2, "questionId": "q-1", "passed": true},
	}); err != nil {
		t.Fatalf("CallTool(gym_record_coaching): %v", err)
	}
	if backend.recordedTier != 2 || len(backend.recordedQuiz) != 1 {
		t.Fatalf("expected recorded tier=2 and 1 quiz record, got tier=%d quiz=%d", backend.recordedTier, len(backend.recordedQuiz))
	}
}

// gradingBackend also implements CheckGrader, as the live backend does.
type gradingBackend struct {
	fakeBackend
	graded int
}

func (g *gradingBackend) GradeCheck(_ context.Context, name string) (*CheckSummary, error) {
	g.graded++
	return &CheckSummary{Exercise: name, NothingToGrade: true, Note: "Nothing to grade yet"}, nil
}

func TestCheckUsesGrader(t *testing.T) {
	backend := &gradingBackend{}
	srv := New("test", backend)
	ctx := t.Context()
	a, b := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(ctx, a, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "test"}, nil)
	s, err := client.Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	res, err := s.CallTool(ctx, &mcp.CallToolParams{Name: "gym_check", Arguments: map[string]any{"exercise": "drill"}})
	if err != nil || res.IsError {
		t.Fatal(res, err)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if backend.graded != 1 || !strings.Contains(text, `"nothingToGrade": true`) || !strings.Contains(text, `"recorded": false`) || !strings.Contains(text, `"exercise": "drill"`) {
		t.Fatal(backend.graded, text)
	}
}

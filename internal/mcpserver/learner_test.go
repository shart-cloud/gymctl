package mcpserver

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"gymctl/internal/learner"
)

func TestLearnerTools(t *testing.T) {
	srv := New("test", &fakeBackend{})
	AddLearnerTools(srv, func(_ context.Context, name string) (learner.Report, error) {
		if name != "audit" && name != "" {
			return learner.Report{}, errors.New("private/path")
		}
		return learner.Report{Teaching: map[string]learner.Patterns{name: {{PromptCounts: learner.PromptCounts{Context: "filter", Move: "predict", Shown: 2, Progress: 2}, Sessions: 2}}}, Skills: []learner.Skill{{Name: "filtering"}}, Sessions: []learner.Session{{Exercise: name, Commands: 3}}, Next: &learner.Step{Exercise: name, Kind: "review"}}, nil
	}, func(_ context.Context, track string) (any, error) {
		return map[string]string{"track": track}, nil
	})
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
	for _, tc := range []struct{ tool, name, want, omit string }{
		{"gym_learner", "audit", "review", "commands"},
		{"gym_lesson", "audit", "review", "commands"},
		{"gym_skills", "audit", "filtering", "commands"},
		{"gym_history", "audit", "commands", "review"},
		{"gym_intervention", "audit", "independently", "commands"},
		{"gym_session_review", "audit", "predict", "private/path"},
		{"gym_teaching_memory", "audit", "predict", "commands"},
		{"gym_teaching_memory", "blocked", "unavailable", "private/path"},
		{"gym_skill_assess", "filtering", "no independent pass", "commands"},
		{"gym_history", "blocked", "unavailable", "private/path"},
	} {
		key := "exercise"
		if tc.tool == "gym_skill_assess" {
			key = "skill"
		}
		res, err := s.CallTool(ctx, &mcp.CallToolParams{Name: tc.tool, Arguments: map[string]any{key: tc.name}})
		if err != nil {
			t.Fatal(err)
		}
		got := res.Content[0].(*mcp.TextContent).Text
		if !strings.Contains(got, tc.want) || strings.Contains(got, tc.omit) {
			t.Fatalf("%s: %s", tc.tool, got)
		}
	}
}

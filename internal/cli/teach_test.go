package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"gymctl/internal/mcpserver"
)

func TestTeachingTools(t *testing.T) {
	h := newPracticeHarness(t)
	srv := mcpserver.New("test", liveMCPBackend{})
	mcpserver.AddTeachingTools(srv, teachActivity)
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
	call := func(name string, args map[string]any, fail bool) guidedStep {
		t.Helper()
		result, err := s.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || result.IsError != fail {
			t.Fatal(name, result, err)
		}
		var g guidedStep
		text := result.Content[0].(*mcp.TextContent).Text
		if strings.Contains(text, "answerKey") || strings.Contains(text, "seed") {
			t.Fatal(text)
		}
		if !fail {
			if err := json.Unmarshal([]byte(text), &g); err != nil {
				t.Fatal(text, err)
			}
		}
		return g
	}
	d := map[string]any{"skill": "weighted-totals", "theme": "garden", "layout": "comma", "rows": 7}
	plan := call("gym_learning_plan", d, false)
	if plan.Step == nil || plan.Workspace != "" {
		t.Fatal(plan)
	}
	if _, err := os.Stat(h.progress + ".focus.json"); !os.IsNotExist(err) {
		t.Fatal("plan saved state")
	}
	g := call("gym_activity_create", d, false)
	if g.Skill != "row-filtering" || g.Workspace == "" {
		t.Fatal(g)
	}
	w := map[string]any{"workspace": g.Workspace}
	old := filepath.Join(g.Workspace, "answer.txt")
	writeGymFile(t, old, "0")
	if r := call("gym_activity_check", w, false); r.Outcome != "retry" {
		t.Fatal(r)
	}
	reset := call("gym_workspace_reset", w, false)
	call("gym_activity_check", w, true)
	if data, err := os.ReadFile(old); err != nil || string(data) != "0" || reset.Workspace == g.Workspace {
		t.Fatal("lost prior work", err)
	}
	n, _ := solveGeneratedOrders(t, g)
	n2, _ := solveGeneratedOrders(t, reset)
	if n != n2 {
		t.Fatal("changed seed")
	}
	writeGymFile(t, filepath.Join(reset.Workspace, "answer.txt"), fmt.Sprint(n))
	if r := call("gym_activity_check", map[string]any{"workspace": reset.Workspace}, false); r.Outcome != "corrected" {
		t.Fatal(r)
	}
	d["rows"] = 17
	call("gym_activity_create", d, true)
}

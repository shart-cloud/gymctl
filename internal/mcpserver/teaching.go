package mcpserver

import (
	"context"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"gymctl/internal/instruction"
)

func AddTeachingTools(srv *mcp.Server, act func(context.Context, string, *instruction.Design, string) (any, error)) {
	var mu sync.Mutex
	invoke := func(ctx context.Context, name string, d *instruction.Design, workspace string) (*mcp.CallToolResult, any, error) {
		mu.Lock()
		defer mu.Unlock()
		if err := ctx.Err(); err != nil {
			return errorResult(err), nil, nil
		}
		result, err := act(ctx, name, d, workspace)
		if err != nil {
			return errorResult(err), nil, nil
		}
		return jsonResult(result), nil, nil
	}
	for _, t := range []struct{ name, description string }{
		{"gym_learning_plan", "Preview the next adaptive step for a design without saving. Choose skill row-filtering or weighted-totals, theme bakery, garden or printing, layout comma, pipe or space, rows 4 to 16."},
		{"gym_activity_create", "Start or resume one unscored guided step. Use a design from gym_learning_plan. Return the workspace and prompt to the learner. Does not switch a running cockpit."},
	} {
		mcp.AddTool(srv, &mcp.Tool{Name: t.name, Description: t.description}, func(ctx context.Context, _ *mcp.CallToolRequest, d instruction.Design) (*mcp.CallToolResult, any, error) {
			return invoke(ctx, t.name, &d, "")
		})
	}
	type target struct {
		Workspace string `json:"workspace" jsonschema:"Exact active workspace returned by gym_activity_create"`
	}
	for _, t := range []struct{ name, description string }{
		{"gym_activity_check", "Grade the learner's answer.txt once after submission. Records practice evidence and returns feedback and next step."},
		{"gym_activity_probe", "After a miss, check the learner's checkpoint.txt on the same data to identify prerequisite trouble."},
		{"gym_workspace_reset", "Restore the current guided activity in a new directory, keeping the original files, retries and assistance history. Return the new path to the learner."},
	} {
		mcp.AddTool(srv, &mcp.Tool{Name: t.name, Description: t.description}, func(ctx context.Context, _ *mcp.CallToolRequest, a target) (*mcp.CallToolResult, any, error) {
			return invoke(ctx, t.name, nil, a.Workspace)
		})
	}
}

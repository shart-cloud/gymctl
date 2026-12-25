package mcpserver

import (
	"context"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"gymctl/internal/instruction"
)

// TeachRequest is what an agent sends to the teaching tools. Skill is a skill
// id from gym_skills, gym_exercises or a plan; the rest narrows the choice.
type TeachRequest struct {
	Skill    string `json:"skill,omitempty" jsonschema:"Skill id to teach, as listed by this tool's plan, gym_skills or gym_exercises (for example bpf-tcpflags or tshark-fields). Omit to plan the whole track, or to start the plan's first skill"`
	Track    string `json:"track,omitempty" jsonschema:"Track to plan for or to prefer exercises from (for example gx-ia)"`
	Exercise string `json:"exercise,omitempty" jsonschema:"Optional exercise that must supply the repetition; default is chosen from the learner's evidence"`
	Field    string `json:"field,omitempty" jsonschema:"Optional answer field key within the exercise"`
	Theme    string `json:"theme,omitempty" jsonschema:"Built-in CSV skills only: bakery, garden or printing"`
	Layout   string `json:"layout,omitempty" jsonschema:"Built-in CSV skills only: comma, pipe or space"`
	Rows     int    `json:"rows,omitempty" jsonschema:"Built-in CSV skills only: 4 to 16"`
	// Workspace identifies an open activity for check, probe and reset.
	Workspace string `json:"-"`
}

// Teaching actions passed to the function given to AddTeachingTools.
const (
	TeachPlan   = "gym_learning_plan"
	TeachCreate = "gym_activity_create"
	TeachCheck  = "gym_activity_check"
	TeachProbe  = "gym_activity_probe"
	TeachReset  = "gym_workspace_reset"
)

func AddTeachingTools(srv *mcp.Server, act func(context.Context, string, TeachRequest) (any, error)) {
	var mu sync.Mutex
	invoke := func(ctx context.Context, name string, req TeachRequest) (*mcp.CallToolResult, any, error) {
		mu.Lock()
		defer mu.Unlock()
		if err := ctx.Err(); err != nil {
			return errorResult(err), nil, nil
		}
		result, err := act(ctx, name, req)
		if err != nil {
			return errorResult(err), nil, nil
		}
		return jsonResult(result), nil, nil
	}
	builtin := instruction.BuiltinSkillChoices()
	for _, t := range []struct{ name, description string }{
		{TeachPlan, "Decide what to teach next without saving anything. With only a track (for example gx-ia) it returns the learner's skills in teaching order, built from the pack's prerequisite graph, per-skill evidence, due reviews and weak telemetry topics: next is the skill to teach now and each skill names the exercise and field to practise it in. With a skill it previews that skill's next focused repetition: exercise, field, question, unmet prerequisites, the pack's coach notes, references and worked example. The built-in CSV skills " + builtin + " also take theme, layout and rows."},
		{TeachCreate, "Start or resume one unscored focused repetition and return the workspace path, the question being practised and the capture path. For a pack skill it generates fresh data in an exercise that practises the skill, preferring an open repetition, then a due review, a missed field, an untried field; name exercise or field to override. With no skill it starts the first skill of gym_learning_plan for the track. For " + builtin + " it creates a generated CSV activity. Tell the learner the workspace and question. Does not switch a running cockpit."},
	} {
		mcp.AddTool(srv, &mcp.Tool{Name: t.name, Description: t.description}, func(ctx context.Context, _ *mcp.CallToolRequest, req TeachRequest) (*mcp.CallToolResult, any, error) {
			req.Skill, req.Track, req.Exercise, req.Field = strings.TrimSpace(req.Skill), strings.TrimSpace(req.Track), strings.TrimSpace(req.Exercise), strings.TrimSpace(req.Field)
			return invoke(ctx, t.name, req)
		})
	}
	type target struct {
		Workspace string `json:"workspace" jsonschema:"Exact active workspace returned by gym_activity_create"`
	}
	for _, t := range []struct{ name, description string }{
		{TeachCheck, "Grade the learner's answer.txt in the activity workspace after they submit. Records per-skill evidence (first try, corrected, assisted, delayed review) and returns the outcome, feedback and the next skill to teach. An empty answer.txt returns outcome nothing-to-grade and records nothing. Never returns the expected value."},
		{TeachProbe, "After a miss, check the learner's checkpoint.txt on the same data to identify prerequisite trouble. Only for a field that builds on another field of the same exercise."},
		{TeachReset, "Restore the current activity in a new directory, keeping the original files, retries and assistance history. A pack skill's generator runs again. Return the new path to the learner."},
	} {
		mcp.AddTool(srv, &mcp.Tool{Name: t.name, Description: t.description}, func(ctx context.Context, _ *mcp.CallToolRequest, a target) (*mcp.CallToolResult, any, error) {
			return invoke(ctx, t.name, TeachRequest{Workspace: a.Workspace})
		})
	}
}

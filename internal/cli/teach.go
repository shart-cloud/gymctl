package cli

import (
	"context"
	"fmt"

	"gymctl/internal/focus"
	"gymctl/internal/instruction"
	"gymctl/internal/mcpserver"
)

// teachActivity serves the `gymctl mcp --teach` tools. A built-in CSV skill
// becomes a generated activity; every other skill becomes a focused
// repetition in an installed exercise that practises it.
func teachActivity(ctx context.Context, action string, req mcpserver.TeachRequest) (any, error) {
	path, err := lessonPath()
	if err != nil {
		return nil, fmt.Errorf("guided activities unavailable; check exam and practice session")
	}
	b, err := focus.Load(path)
	if err != nil {
		return nil, fmt.Errorf("cannot load guided practice")
	}
	switch action {
	case mcpserver.TeachPlan, mcpserver.TeachCreate:
		preview := action == mcpserver.TeachPlan
		if req.Skill == "" {
			plan, err := buildSkillPlan(path, b, req.Track, nil)
			if err != nil || preview {
				return plan, err
			}
			if plan.Next == nil {
				return nil, fmt.Errorf("nothing to start: %s", plan.Guidance)
			}
			req.Skill, req.Exercise, req.Field = plan.Next.Skill, plan.Next.Exercise, plan.Next.Field
		}
		if instruction.IsBuiltinSkill(req.Skill) && req.Exercise == "" && req.Field == "" {
			d := instruction.Design{Skill: req.Skill, Theme: req.Theme, Layout: req.Layout, Rows: req.Rows}.WithDefaults()
			if err := setDesign(b, d, preview); err != nil {
				return nil, err
			}
			return guidedActivity(ctx, action, learnOptions{plan: preview}, path, b)
		}
		return startSkillActivity(ctx, path, b, req, preview)
	case mcpserver.TeachCheck, mcpserver.TeachProbe, mcpserver.TeachReset:
		if exercise, ok := activeSkillActivity(b, req.Workspace); ok {
			return actOnSkillActivity(ctx, path, b, exercise, map[string]string{mcpserver.TeachCheck: "check", mcpserver.TeachProbe: "probe", mcpserver.TeachReset: "reset"}[action])
		}
		rep := b.For(b.GuidedExercise).Active
		if b.Goal == nil || rep == nil || !rep.Guided || req.Workspace == "" || rep.Workspace != req.Workspace {
			return nil, fmt.Errorf("workspace changed; no open activity uses it. Resume or start one with gym_activity_create first")
		}
		return guidedActivity(ctx, action, learnOptions{reset: action == mcpserver.TeachReset, check: action == mcpserver.TeachCheck, probe: action == mcpserver.TeachProbe}, path, b)
	}
	return nil, fmt.Errorf("unknown teaching action")
}

// guidedActivity runs one step of a generated CSV activity.
func guidedActivity(ctx context.Context, action string, o learnOptions, path string, b *focus.Book) (any, error) {
	step, err := o.activity(focusCommand(ctx), path, b)
	if err != nil {
		return nil, fmt.Errorf("cannot perform %s; check the active step and submission with gymctl learn", action)
	}
	return step, nil
}

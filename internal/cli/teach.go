package cli

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"gymctl/internal/focus"
	"gymctl/internal/instruction"
)

func teachActivity(ctx context.Context, action string, d *instruction.Design, workspace string) (any, error) {
	path, err := lessonPath()
	if err != nil {
		return nil, fmt.Errorf("guided activities unavailable; check exam and practice session")
	}
	b, err := focus.Load(path)
	if err != nil {
		return nil, fmt.Errorf("cannot load guided practice")
	}
	var o learnOptions
	switch action {
	case "gym_learning_plan", "gym_activity_create":
		o.plan = action == "gym_learning_plan"
		if d == nil {
			return nil, fmt.Errorf("provide a design")
		}
		if err := setDesign(b, *d, o.plan); err != nil {
			return nil, err
		}
	case "gym_activity_check", "gym_activity_probe", "gym_workspace_reset":
		rep := b.For(b.GuidedExercise).Active
		if b.Goal == nil || rep == nil || !rep.Guided || workspace == "" || rep.Workspace != workspace {
			return nil, fmt.Errorf("workspace changed; resume the current guided activity first")
		}
		o.reset = action == "gym_workspace_reset"
		o.check = action == "gym_activity_check"
		o.probe = action == "gym_activity_probe"
	default:
		return nil, fmt.Errorf("unknown teaching action")
	}
	cmd := &cobra.Command{}
	cmd.SetContext(ctx)
	step, err := o.activity(cmd, path, b)
	if err != nil {
		return nil, fmt.Errorf("cannot perform %s; check the active step and submission with gymctl learn", action)
	}
	return step, nil
}

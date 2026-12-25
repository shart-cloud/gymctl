package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"gymctl/internal/agent"
	"gymctl/internal/config"
	"gymctl/internal/focus"
	"gymctl/internal/instruction"
	"gymctl/internal/learner"
	"gymctl/internal/scenario"
)

type learnOptions struct {
	reset                                 bool
	plan, check, demo, live, coach, probe bool
}

type guidedStep struct {
	Design       instruction.Design    `json:"design"`
	Step         *learner.Step         `json:"step,omitempty"`
	Skill        string                `json:"skill,omitempty"`
	Prompt       string                `json:"prompt,omitempty"`
	Workspace    string                `json:"workspace,omitempty"`
	Outcome      string                `json:"outcome,omitempty"`
	Intervention string                `json:"intervention,omitempty"`
	Feedback     string                `json:"feedback,omitempty"`
	Demo         []instruction.Example `json:"demo,omitempty"`
	Following    *learner.Step         `json:"following,omitempty"`
}

func newLearnCmd() *cobra.Command {
	var o learnOptions
	cmd := &cobra.Command{
		Use:   "learn [goal]",
		Short: "Turn a terminal data goal into a guided lesson, or practise a pack skill on fresh data",
		Args:  cobra.MaximumNArgs(1),
		RunE:  o.run,
		Example: `  gymctl learn "calculate weighted totals from CSV files" --plan
  gymctl learn "filter rows in a pipe-delimited file" --live
  gymctl learn "filter packets in a pcap with tcpdump"
  gymctl learn bpf-tcpflags
  gymctl learn --demo
  gymctl learn --check`,
	}
	cmd.Flags().BoolVar(&o.plan, "plan", false, "Preview the design and next activity without saving")
	cmd.Flags().BoolVar(&o.check, "check", false, "Grade answer.txt and choose the next activity")
	cmd.Flags().BoolVar(&o.probe, "probe", false, "Test the intermediate quantity in checkpoint.txt after a miss")
	cmd.Flags().BoolVar(&o.demo, "demo", false, "Run a separate worked example and mark the current repetition assisted")
	cmd.Flags().BoolVar(&o.live, "live", false, "Open a practice shell and adapt after each submission")
	cmd.Flags().BoolVar(&o.coach, "coach", false, "Ask the configured coach to design a goal or select prompts after misses using skill and retry counts")
	cmd.MarkFlagsMutuallyExclusive("plan", "check", "probe", "demo", "live")
	return cmd
}

func designGoal(ctx context.Context, goal string, coach bool) (instruction.Design, error) {
	if !coach {
		return instruction.Match(goal)
	}
	raw, err := instructionTurn(ctx, instruction.PlannerPrompt, goal)
	if err != nil {
		return instruction.Design{}, fmt.Errorf("design activity: %w", err)
	}
	return instruction.Decode(raw)
}

func instructionTurn(ctx context.Context, system, user string) (string, error) {
	dir, err := resolveGymDir()
	if err != nil {
		return "", err
	}
	provider, err := newCoachResolver(dir, config.Selection{}, "", "").ForTurn()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	return agent.Run(ctx, agent.RunRequest{
		Backend: provider.Backend.ID, Model: provider.Coach.Model, CustomCommand: provider.Coach.CustomCommand,
		SystemPrompt: system, UserPrompt: user,
	})
}

// The model selects a teaching move. Only local text is displayed and a
// demonstration always requires a separate learner action.
func (g *guidedStep) intervene(ctx context.Context, coach bool, retries int, basePrompt string) {
	move := "predict"
	if basePrompt != "" {
		move = "probe"
	}
	if retries >= 2 {
		move = "demo"
	}
	if coach {
		choices := "predict, demo"
		if basePrompt != "" {
			choices += ", probe"
		}
		system := "Pick one teaching move after an incorrect submission. Return only one word from " + choices + ". Predict asks for one expected row, probe verifies a prerequisite separately, demo offers a worked example. Do not call tools."
		answer, err := instructionTurn(ctx, system, fmt.Sprintf("skill=%s retries=%d", g.Skill, retries))
		selected := strings.TrimSpace(answer)
		if err == nil && (selected == "predict" || selected == "demo" || selected == "probe" && basePrompt != "") {
			move = selected
		} else {
			g.Feedback += " Using the local teaching prompt."
		}
	}
	g.Intervention = move
	switch move {
	case "predict":
		g.Feedback += " Predict which rows should match, then inspect the rows before computing a total."
	case "probe":
		g.Feedback += " Test the intermediate value in checkpoint.txt with gymctl learn --probe. " + basePrompt
	case "demo":
		g.Feedback += " Try gymctl learn --demo for a worked example."
	}
}

func (o *learnOptions) run(cmd *cobra.Command, args []string) error {
	if o.live && (isJSONOutput() || !homeIsInteractive(cmd)) {
		return fmt.Errorf("--live needs an interactive terminal and text output")
	}
	if len(args) > 0 && (o.check || o.probe) {
		return fmt.Errorf("check the saved goal without specifying a new one")
	}
	if len(args) == 0 && o.coach && !o.check && !o.live {
		return fmt.Errorf("provide a goal for --coach")
	}
	path, err := lessonPath()
	if err != nil {
		return err
	}
	b, err := focus.Load(path)
	if err != nil {
		return err
	}
	if len(args) == 0 {
		// A pack skill started here stays the current lesson until its
		// repetition is checked.
		if exercise, ok := guidedPackExercise(b); ok && !o.coach {
			return o.runSkillLesson(cmd, path, b, "", exercise)
		}
	}
	if len(args) > 0 {
		if strings.TrimSpace(args[0]) == "" {
			return fmt.Errorf("provide a nonempty learning goal")
		}
		if packSkillTaught(path, b, args[0]) {
			return o.runSkillLesson(cmd, path, b, strings.TrimSpace(args[0]), "")
		}
		// Packet goals never reach the activity designer or the coach: neither
		// can build a capture, and both would settle for a row-filtering lesson.
		if instruction.PacketGoal(args[0]) {
			return routeGoal(cmd, path, b, args[0], true)
		}
		d, err := designGoal(cmd.Context(), args[0], o.coach)
		if errors.Is(err, instruction.ErrNoActivity) {
			return routeGoal(cmd, path, b, args[0], false)
		}
		if err != nil {
			return err
		}
		if err := setDesign(b, d, o.plan); err != nil {
			return err
		}
	}
	if b.Goal == nil {
		return fmt.Errorf("start with gymctl learn \"filter CSV rows\"")
	}
	if err := b.Goal.Validate(); err != nil {
		return err
	}
	if o.live {
		return runGuidedShell(cmd, path, b, o.coach)
	}
	step, err := o.activity(cmd, path, b)
	if err != nil {
		return err
	}
	if isJSONOutput() {
		if err := writeJSON(cmd.OutOrStdout(), step); err != nil {
			return err
		}
	} else {
		step.print(cmd.OutOrStdout(), o.plan)
	}
	if step.Outcome == "retry" || step.Outcome == "probe-missed" {
		return fmt.Errorf("try this activity again")
	}
	return nil
}

// Keep the generated activity first among equally ranked options. A due
// review, unfinished attempt or stronger evidence can still take priority.
func goalPlan(path string, b *focus.Book, sessions []learner.Session) (*learner.Step, string, error) {
	r, err := reportFromBook(path, "", b, sessions)
	if err != nil {
		return nil, "", err
	}
	var primary, other []learner.Field
	for _, f := range r.Fields {
		if f.Skill != instruction.SkillRowFiltering && f.Skill != b.Goal.Skill {
			continue
		}
		if active := b.For(f.Exercise).Active; active != nil && (!active.Guided || b.GuidedExercise != f.Exercise) {
			if f.Exercise == b.Goal.Name() {
				return nil, "", fmt.Errorf("finish gymctl focus %s before resuming this goal", f.Exercise)
			}
			continue
		}
		if f.Exercise == b.Goal.Name() {
			primary = append(primary, f)
			continue
		}
		if strings.HasPrefix(f.Exercise, "guided-") {
			continue
		}

		other = append(other, f)
	}
	fields := append(primary, other...)
	next := learner.Plan(fields, sessions, practiceNow()).Next
	if next != nil && (next.Kind == "transfer" || next.Kind == "baseline") {
		if start := learner.Plan(primary, sessions, practiceNow()).Next; start != nil {
			next = start
		}
	}
	if next == nil {
		return nil, "", nil
	}
	for _, f := range fields {
		if f.Exercise == next.Exercise && f.Key == next.Field {
			return next, f.Skill, nil
		}
	}
	return nil, "", fmt.Errorf("unable to locate lesson field")
}

func (o learnOptions) activity(cmd *cobra.Command, path string, b *focus.Book) (guidedStep, error) {
	g := guidedStep{Design: *b.Goal}
	current, err := lessonPath()
	if err != nil {
		return g, err
	}
	if path != current {
		return g, fmt.Errorf("learner file changed; restart gymctl learn")
	}
	dir, err := resolveGymDir()
	if err != nil {
		return g, err
	}
	sessions, err := learner.History(cmd.Context(), path, "")
	if err != nil {
		return g, err
	}
	g.Step, g.Skill, err = goalPlan(path, b, sessions)
	if err != nil {
		return g, err
	}
	if o.plan {
		return g, nil
	}
	if (o.check || o.probe || o.reset) && (g.Step == nil || g.Step.Kind != "resume" || b.GuidedExercise != g.Step.Exercise) {
		return g, fmt.Errorf("run gymctl learn to start the next activity")
	}
	if g.Step == nil {
		g.Feedback = "All available steps are complete. Use gymctl focus --due to check for delayed reviews."
		return g, b.Save(path)
	}
	entries, err := lessonEntries(b)
	if err != nil {
		return g, err
	}
	entry, ok := scenario.FindByName(entries, g.Step.Exercise)
	if !ok {
		return g, fmt.Errorf("activity unavailable")
	}
	_, fields := focusFields(entry.Exercise)
	field := fields[g.Step.Field]
	h := b.For(g.Step.Exercise)
	if h.Active != nil && h.Active.Field != field.Key {
		return g, fmt.Errorf("finish gymctl focus %s before switching fields", g.Step.Exercise)
	}
	if o.demo && (h.Fields[field.Key].Ready(practiceNow()) || h.Active != nil && h.Active.Review) {
		return g, fmt.Errorf("demonstrations are disabled during delayed review")
	}
	b.GuidedExercise = g.Step.Exercise
	var result focusResult
	fo := focusOptions{reset: o.reset, capture: &result, check: o.check, probe: o.probe}
	if err := fo.runFocus(cmd, entry, field, b, path, dir, practiceNow()); err != nil {
		return g, err
	}
	g.Prompt, g.Workspace, g.Outcome = result.Prompt, result.Workspace, result.Outcome
	if o.check || o.probe {
		g.Feedback = result.Message
		if result.Outcome == "retry" && !h.Active.Review {
			g.intervene(cmd.Context(), o.coach, h.Active.Retries, fields[field.BuildsOn].Prompt)
		}
		g.Following, _, err = goalPlan(path, b, sessions)
		return g, err
	}
	if o.demo {
		g.Demo, err = instruction.Demonstrate(cmd.Context(), g.Skill)
		if err != nil {
			return g, err
		}
		h.Demonstrate(practiceNow())
	}
	g.Feedback = "Inspect artifacts/. Write only the value in answer.txt, then run gymctl learn --check."
	if h.Active.Review {
		g.Feedback = "Delayed review. Try it without help. " + g.Feedback
	}
	return g, b.Save(path)
}

func (g guidedStep) print(out io.Writer, plan bool) {
	fmt.Fprintf(out, "Learn · %s\n", g.Design.Skill)
	if g.Step != nil && g.Step.Exercise == g.Design.Name() && g.Step.Kind != "review" {
		fmt.Fprintf(out, "Generated activity · %s · %d rows\n", g.Design.Theme, g.Design.Rows)
	}
	if g.Step != nil {
		printStep(out, g.Step)
	} else if plan {
		printStep(out, nil)
	}
	for i, s := range g.Demo {
		fmt.Fprintf(out, "\nDemo %d · %s\n$ %s\n%s\n", i+1, s.Explanation, s.Command, s.Output)
	}
	if g.Workspace != "" {
		fmt.Fprintf(out, "\n%s\nWorkspace  %s\n", g.Prompt, g.Workspace)
	}
	if g.Feedback != "" {
		fmt.Fprintln(out, g.Feedback)
	}
	if g.Outcome != "" {
		if g.Following != nil {
			fmt.Fprintln(out, "Up next")
			printStep(out, g.Following)
			fmt.Fprintln(out, "Run gymctl learn to continue.")
		} else {
			fmt.Fprintln(out, "No further steps due. Check gymctl focus --due tomorrow.")
		}
	}
}

func setDesign(b *focus.Book, d instruction.Design, preview bool) error {
	if err := d.Validate(); err != nil {
		return err
	}
	if b.Goal != nil && *b.Goal != d && !preview && b.GuidedExercise != "" && b.For(b.GuidedExercise).Active != nil {
		return fmt.Errorf("finish the current step or use gymctl focus %s --discard before changing goals", b.GuidedExercise)
	}
	b.Goal = &d
	if !slices.ContainsFunc(b.Designs, func(old instruction.Design) bool { return old.Name() == d.Name() }) {
		b.Designs = append(b.Designs, d)
	}
	return nil
}

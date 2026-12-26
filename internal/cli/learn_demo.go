package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gymctl/internal/cockpit"
	"gymctl/internal/focus"
	"gymctl/internal/instruction"
	"gymctl/internal/pack"
	"gymctl/internal/scenario"
	"gymctl/internal/telemetry"
)

// skillHasDemo is the demo allow-list: a built-in worked example, or a skill
// whose demo an installed pack's catalog defines. A demo request carries only
// a skill id; the commands always come from here.
func skillHasDemo(skill string) bool {
	if instruction.IsBuiltinSkill(skill) {
		return true
	}
	s, ok := loadSkillCatalog().byID[skill]
	return ok && pack.ValidSkillID(skill) && s.Demo != nil && len(s.Demo.Steps) > 0
}

// resolveSkillDemo builds the worked example for a skill. A pack demo's
// capture is staged in a new private directory that tcpdump and tshark can
// read; the demo deletes that directory when it ends.
func resolveSkillDemo(gymDir, skill string) (instruction.Demo, error) {
	if d, ok := instruction.BuiltinDemo(skill); ok {
		return d, nil
	}
	catalog := loadSkillCatalog()
	s, ok := catalog.byID[skill]
	if !ok || !pack.ValidSkillID(skill) || s.Demo == nil || len(s.Demo.Steps) == 0 {
		return instruction.Demo{}, fmt.Errorf("no installed pack has a demo for %s", skill)
	}
	demo := instruction.Demo{Skill: skill, UserEnv: true}
	for _, step := range s.Demo.Steps {
		if step.Command == "" {
			return instruction.Demo{}, fmt.Errorf("demo for %s has a step without a command", skill)
		}
		demo.Steps = append(demo.Steps, instruction.DemoStep{Say: step.Say, Command: step.Command})
	}
	src, err := pack.DemoCapturePath(catalog.roots[skill], s.Demo)
	if err != nil {
		return instruction.Demo{}, err
	}
	if src == "" {
		return demo, nil
	}
	demo.Dir, demo.Capture, err = stageDemoCapture(gymDir, src)
	return demo, err
}

// stageDemoCapture copies a capture into a workspace-shaped directory under
// the gym's workspaces and applies the same capture-access handling as an
// exercise workspace: where tcpdump's AppArmor profile cannot read a hidden
// home directory, the workspaces move beside it. It returns the resolved
// directory and capture path.
func stageDemoCapture(gymDir, src string) (string, string, error) {
	info, err := os.Stat(src)
	if err != nil || !info.Mode().IsRegular() {
		return "", "", fmt.Errorf("demo capture %s is missing from the pack", filepath.Base(src))
	}
	root := filepath.Join(gymDir, "workdir")
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", "", err
	}
	dir, err := os.MkdirTemp(root, ".demo-")
	if err != nil {
		return "", "", err
	}
	fail := func(err error) (string, string, error) {
		_ = os.RemoveAll(dir)
		return "", "", err
	}
	artifacts := filepath.Join(dir, workspaceArtifactsDir)
	if err := os.Mkdir(artifacts, 0o755); err != nil {
		return fail(err)
	}
	if err := copyFile(src, filepath.Join(artifacts, filepath.Base(src))); err != nil {
		return fail(fmt.Errorf("stage demo capture: %w", err))
	}
	if err := ensureCaptureAccess(dir); err != nil {
		return fail(err)
	}
	// AppArmor and the tshark launcher both decide on the resolved path.
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return fail(err)
	}
	return resolved, filepath.Join(resolved, workspaceArtifactsDir, filepath.Base(src)), nil
}

// cockpitDemos lists the worked examples the cockpit offers for an exercise:
// catalog demos for the skills its answer fields practise, then the built-in
// examples.
func cockpitDemos(ex *scenario.Exercise) []cockpit.DemoChoice {
	var choices []cockpit.DemoChoice
	seen := map[string]bool{}
	catalog := loadSkillCatalog()
	if ex != nil && ex.Spec.Answers != nil {
		for _, f := range ex.Spec.Answers.Fields {
			s, ok := catalog.byID[strings.TrimSpace(f.Skill)]
			if !ok || seen[s.ID] || s.Demo == nil || len(s.Demo.Steps) == 0 || !pack.ValidSkillID(s.ID) {
				continue
			}
			seen[s.ID] = true
			label := s.Title
			if label == "" {
				label = s.ID
			}
			choices = append(choices, cockpit.DemoChoice{Skill: s.ID, Label: label})
		}
	}
	return append(choices, cockpit.BuiltinDemoChoices()...)
}

// recordDemonstration counts a worked example as assistance when an agent
// starts it with gym_demo_run or the learner opens it in the cockpit (F8 or
// the palette), as `gymctl learn --demo` does for one the learner asked for.
// It marks every open focused repetition on the skill as
// demonstrated, so its pass is graded "assisted" and not a first try, and
// when the current exercise practises the skill it records coach help on
// that attempt, so its pass is not a cold solve. It returns what it marked.
func recordDemonstration(ctx context.Context, skill string) ([]string, error) {
	marked := []string{}
	var failure error
	// Guided practice is closed during an exam, where no demo can run.
	if path, err := lessonPath(); err == nil {
		reps, err := demonstrateOpenRepetitions(path, skill)
		marked, failure = append(marked, reps...), err
	}
	name, err := loadCurrentExercise()
	if err != nil {
		return marked, failure
	}
	backend := liveMCPBackend{}
	entry, err := backend.resolveExercise(name)
	if err != nil || !containsFold(exerciseSkills(entry.Exercise), skill) {
		return marked, failure
	}
	ec, err := backend.ExerciseContext(ctx, name)
	if err != nil || ec.Solved || ec.Status != "in_progress" {
		return marked, failure
	}
	if err := backend.RecordCoachTier(ctx, name, 1); err != nil {
		return marked, err
	}
	recordExerciseTelemetry(entry.Exercise, telemetry.EventCoachUsed, nil, "worked example: "+skill, 1, 0)
	return append(marked, "exercise "+name), failure
}

// demonstrateOpenRepetitions marks the open repetitions that practise skill.
// A delayed review is marked too: a review passed after a worked example is
// assisted, not evidence of recall.
func demonstrateOpenRepetitions(path, skill string) ([]string, error) {
	b, err := focus.Load(path)
	if err != nil {
		return nil, fmt.Errorf("record the worked example: %w", err)
	}
	fieldSkill := map[string]string{}
	for _, f := range mustReportFields(path, b) {
		fieldSkill[f.Exercise+"/"+f.Key] = f.Skill
	}
	for _, d := range b.Designs {
		// A generated CSV activity practises its design's skill throughout.
		if h, ok := b.Exercises[d.Name()]; ok && h != nil && h.Active != nil {
			fieldSkill[d.Name()+"/"+h.Active.Field] = d.Skill
		}
	}
	var marked []string
	now := practiceNow()
	for name, h := range b.Exercises {
		if h == nil || h.Active == nil {
			continue
		}
		key := name + "/" + h.Active.Field
		if fieldSkill[key] != skill {
			continue
		}
		if !h.Active.Demonstrated {
			h.Demonstrate(now)
		}
		marked = append(marked, "repetition "+key)
	}
	if len(marked) == 0 {
		return nil, nil
	}
	sort.Strings(marked)
	if err := b.Save(path); err != nil {
		return nil, fmt.Errorf("record the worked example: %w", err)
	}
	return marked, nil
}

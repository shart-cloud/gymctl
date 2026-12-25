package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gymctl/internal/cockpit"
	"gymctl/internal/instruction"
	"gymctl/internal/pack"
	"gymctl/internal/scenario"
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

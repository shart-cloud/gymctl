package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"gymctl/internal/checks"
	"gymctl/internal/pack"
	"gymctl/internal/questions"
	"gymctl/internal/scenario"
	"gymctl/internal/variants"
)

type verification struct {
	Path         string   `json:"path"`
	Name         string   `json:"name,omitempty"`
	Status       string   `json:"status,omitempty"`
	NeedsRuntime bool     `json:"needsRuntime,omitempty"`
	Seeds        []int64  `json:"seeds,omitempty"`
	Issues       []string `json:"issues,omitempty"`
}

type verificationReport struct {
	Total        int            `json:"total"`
	Passed       int            `json:"passed"`
	Failed       int            `json:"failed"`
	Skipped      int            `json:"skipped"`
	NeedsRuntime int            `json:"needsRuntime"`
	Exercises    []verification `json:"exercises"`
}

func newAuthorVerifyCmd() *cobra.Command {
	return &cobra.Command{
		Use: "verify <path>", Short: "Verify an exercise or pack offline without running scripts",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			report, err := verifyExercises(cmd.Context(), expandUserPath(args[0]))
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if isJSONOutput() {
				if err := writeJSON(out, report); err != nil {
					return err
				}
			} else {
				for _, v := range report.Exercises {
					for _, issue := range v.Issues {
						fmt.Fprintf(out, "%s: %s\n", v.Path, issue)
					}
				}
				fmt.Fprintf(out, "Offline verification: %d passed, %d failed, %d skipped (draft/scaffold)\n", report.Passed, report.Failed, report.Skipped)
				if report.NeedsRuntime > 0 {
					fmt.Fprintf(out, "%d exercises need runtime testing. No scripts, containers or clusters were started.\n", report.NeedsRuntime)
				}
			}
			if report.Failed > 0 {
				return fmt.Errorf("exercise verification failed (%d)", report.Failed)
			}
			return nil
		},
	}
}

func verificationPaths(path string) ([]string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		if filepath.Base(path) != pack.ManifestFilename {
			return []string{path}, nil
		}
		path = filepath.Dir(path)
	}
	if _, err := os.Stat(filepath.Join(path, "task.yaml")); err == nil {
		return []string{filepath.Join(path, "task.yaml")}, nil
	}
	manifest, err := pack.LoadManifest(path)
	if err == nil {
		sub := filepath.FromSlash(manifest.Spec.TasksDir)
		if !filepath.IsLocal(sub) {
			return nil, fmt.Errorf("pack tasksDir %q must be a relative path inside the pack", manifest.Spec.TasksDir)
		}
		path = filepath.Join(path, sub)
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	var paths []string
	err = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && d.Name() == "task.yaml" {
			paths = append(paths, p)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("no task.yaml files under %s", path)
	}
	return paths, nil
}

func verifyExercises(ctx context.Context, path string) (verificationReport, error) {
	var report verificationReport
	paths, err := verificationPaths(path)
	if err != nil {
		return report, err
	}
	seen := map[string]int{}
	for _, p := range paths {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		v := verifyExercise(ctx, p)
		if err := ctx.Err(); err != nil {
			return report, err
		}
		if v.Name != "" {
			if i, ok := seen[v.Name]; ok {
				first := &report.Exercises[i]
				v.Issues = append(v.Issues, "duplicate exercise name also in "+first.Path)
				first.Issues = append(first.Issues, "duplicate exercise name also in "+p)
			} else {
				seen[v.Name] = len(report.Exercises)
			}
		}
		report.Exercises = append(report.Exercises, v)
	}
	// A lone task.yaml cannot show which skills the rest of its pack teaches.
	if len(paths) > 1 {
		var exercises []*scenario.Exercise
		for _, p := range paths {
			if ex, err := scenario.LoadExerciseFile(p); err == nil {
				exercises = append(exercises, ex)
			}
		}
		unresolved := scenario.UnresolvedBuildsOn(exercises)
		for i := range report.Exercises {
			v := &report.Exercises[i]
			v.Issues = append(v.Issues, unresolved[v.Name]...)
		}
	}
	if v, ok := verifySkillCatalog(path, paths); ok {
		report.Exercises = append(report.Exercises, v)
	}
	report.Total = len(report.Exercises)
	for _, v := range report.Exercises {
		switch {
		case len(v.Issues) > 0:
			report.Failed++
		case v.Status != scenario.ImplementationStatusReady:
			report.Skipped++
		default:
			report.Passed++
		}
		if v.NeedsRuntime {
			report.NeedsRuntime++
		}
	}
	return report, nil
}

// verifySkillCatalog validates the pack's skills.yaml against itself and
// against the skill ids its tasks and question banks use. It reports an entry
// only when the catalog has problems; a pack without a catalog has none.
func verifySkillCatalog(path string, taskPaths []string) (verification, bool) {
	root := path
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		root = filepath.Dir(path)
	}
	if _, err := os.Stat(filepath.Join(root, pack.SkillCatalogFilename)); err != nil {
		found, _ := pack.FindPackRoot(root)
		if found == "" {
			return verification{}, false
		}
		root = found
	}
	v := verification{Path: filepath.Join(root, pack.SkillCatalogFilename), Status: scenario.ImplementationStatusReady}
	skills, err := pack.LoadSkillList(root)
	if err != nil {
		v.Issues = []string{err.Error()}
		return v, true
	}
	if len(skills) == 0 {
		return v, false
	}
	var uses []pack.SkillUse
	for _, p := range taskPaths {
		ex, err := scenario.LoadExerciseFile(p)
		if err != nil {
			continue
		}
		where := "task " + ex.Metadata.Name
		for _, id := range ex.Spec.Skills {
			uses = append(uses, pack.SkillUse{ID: strings.TrimSpace(id), Where: where})
		}
		if ex.Spec.Answers == nil {
			continue
		}
		for _, f := range ex.Spec.Answers.Fields {
			uses = append(uses,
				pack.SkillUse{ID: strings.TrimSpace(f.Skill), Where: where + " field " + f.Key},
				pack.SkillUse{ID: ex.Spec.Answers.BuildsOnSkill(f), Where: where + " field " + f.Key + " buildsOn"})
		}
	}
	manifest, _ := pack.LoadManifest(root)
	if bank, err := questions.LoadFromDirs([]string{pack.ResolvePackQuestionsDir(root, manifest)}); err != nil {
		v.Issues = append(v.Issues, "question banks: "+err.Error())
	} else {
		for _, q := range bank {
			uses = append(uses, pack.SkillUse{ID: strings.TrimSpace(q.Skill), Where: "question " + q.ID})
		}
	}
	v.Issues = append(v.Issues, pack.ValidateSkillCatalog(root, skills, uses)...)
	return v, len(v.Issues) > 0
}

func verifyExercise(ctx context.Context, path string) verification {
	v := verification{Path: path}
	ex, err := scenario.LoadExerciseFile(path)
	if err != nil {
		v.Issues = []string{err.Error()}
		return v
	}
	v.Name = ex.Metadata.Name
	ready := validateExerciseReadiness(path, ex)
	v.Status = ready.Status
	if v.Status != scenario.ImplementationStatusReady {
		return v
	}
	dir := filepath.Dir(path)
	v.Issues = ready.Issues
	v.Issues = append(v.Issues, checks.VerifyDefinition(ctx, dir, ex)...)
	gen := ex.Spec.Generator
	if ex.Spec.Answers != nil {
		// A grader command is never run here, but what it names must exist.
		for _, f := range ex.Spec.Answers.Fields {
			if f.Grader == nil {
				continue
			}
			v.NeedsRuntime = true
			if err := checks.VerifyFieldGrader(f, dir, packRootFor(dir)); err != nil {
				v.Issues = append(v.Issues, f.Key+": "+err.Error())
			}
		}
	}
	v.NeedsRuntime = v.NeedsRuntime || len(ex.Spec.Checks) > 0 || gen.IsCommand() || len(ex.Spec.Environment.CustomSetup) > 0 || ex.Spec.Environment.Type != "local"
	if gen.IsDeclarative() {
		for _, seed := range []int64{1, 2, 3} {
			v.Seeds = append(v.Seeds, seed)
			result, err := variants.Generate(gen.Variants, variants.Options{ExerciseName: v.Name, TaskDir: dir, Seed: seed})
			if err != nil {
				v.Issues = append(v.Issues, fmt.Sprintf("seed %d: %v", seed, err))
				continue
			}
			v.verifyFields(ex, result.AnswerKeyJSON, seed)
			keys, fields := focusFields(ex)
			if len(keys) == 0 {
				continue
			}
			review, err := variants.Generate(gen.Variants, variants.Options{ExerciseName: v.Name, TaskDir: dir, Seed: seed, Review: true})
			if err != nil {
				v.Issues = append(v.Issues, fmt.Sprintf("review seed %d: %v", seed, err))
				continue
			}
			for _, key := range keys {
				if err := checks.VerifyAnswerField(fields[key], review.AnswerKey, false); err != nil {
					v.Issues = append(v.Issues, fmt.Sprintf("review seed %d field %s: %v", seed, key, err))
				}
			}
		}
	} else if gen.IsCommand() {
		v.verifyFields(ex, nil, 0)
	} else if ex.Spec.Answers != nil {
		var raw []byte
		if key := staticAnswerKey(ex, dir); key != "" {
			raw, err = os.ReadFile(key)
			if err != nil {
				v.Issues = append(v.Issues, fmt.Sprintf("read answer key: %v", err))
				return v
			}
		} else if strings.TrimSpace(ex.Spec.Answers.AnswerKey) != "" {
			v.Issues = append(v.Issues, "declared answer key not found")
			return v
		}
		v.verifyFields(ex, raw, 0)
	}
	return v
}

func (v *verification) verifyFields(ex *scenario.Exercise, raw []byte, seed int64) {
	if ex.Spec.Answers == nil {
		return
	}
	prefix := ""
	if seed > 0 {
		prefix = fmt.Sprintf("seed %d: ", seed)
	}
	var key any
	if raw != nil && json.Unmarshal(raw, &key) != nil {
		v.Issues = append(v.Issues, prefix+"invalid answer key JSON")
		return
	}
	fields := ex.Spec.Answers.Fields
	if !ex.Spec.Generator.IsCommand() {
		fields = scenario.ResolveGeneratedChoices(fields, key, seed)
	}
	for _, f := range fields {
		if !f.TakesInput() {
			v.NeedsRuntime = true
		}
		if err := checks.VerifyAnswerField(f, key, ex.Spec.Generator.IsCommand()); err != nil {
			v.Issues = append(v.Issues, prefix+f.Key+": "+err.Error())
		}
	}
}

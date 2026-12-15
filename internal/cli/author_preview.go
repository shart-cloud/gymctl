package cli

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"gymctl/internal/pack"
	"gymctl/internal/scenario"
)

// author preview renders what a learner would see for an exercise or pack.
// It only reads files: no generator, setup step, check or script runs, and
// grading data (checks, expected values, answer keys) is never printed.

type authorPreviewOptions struct {
	hints bool
}

type previewAnswerField struct {
	Key      string `json:"key"`
	Prompt   string `json:"prompt,omitempty"`
	Type     string `json:"type,omitempty"`
	FilePath string `json:"filePath,omitempty"`
}

type previewHint struct {
	Number int    `json:"number"`
	Cost   int    `json:"cost"`
	Text   string `json:"text,omitempty"`
}

type previewReference struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

// previewHidden counts author-only material so authors can see it exists
// without its contents being shown.
type previewHidden struct {
	Checks     int  `json:"checks"`
	AnswerKey  bool `json:"answerKey"`
	Generator  bool `json:"generator"`
	SetupSteps int  `json:"setupSteps"`
}

type exercisePreview struct {
	Path               string               `json:"path"`
	Name               string               `json:"name"`
	Title              string               `json:"title"`
	Track              string               `json:"track"`
	Difficulty         string               `json:"difficulty"`
	EstimatedTime      string               `json:"estimatedTime,omitempty"`
	Points             int                  `json:"points,omitempty"`
	Status             string               `json:"status"`
	Environment        string               `json:"environment"`
	Summary            string               `json:"summary,omitempty"`
	Description        string               `json:"description"`
	LearningOutcomes   []string             `json:"learningOutcomes,omitempty"`
	Prerequisites      []string             `json:"prerequisites,omitempty"`
	AnswerFile         string               `json:"answerFile,omitempty"`
	AnswerFormat       string               `json:"answerFormat,omitempty"`
	AnswerFields       []previewAnswerField `json:"answerFields,omitempty"`
	Files              []string             `json:"files"`
	GeneratedArtifacts bool                 `json:"generatedArtifacts,omitempty"`
	Hints              []previewHint        `json:"hints"`
	References         []previewReference   `json:"references,omitempty"`
	Hidden             previewHidden        `json:"hidden"`
	Issues             []string             `json:"issues,omitempty"`
	Notes              []string             `json:"notes,omitempty"`
}

type packPreviewExercise struct {
	Name       string `json:"name"`
	Title      string `json:"title"`
	Track      string `json:"track"`
	Difficulty string `json:"difficulty"`
	Status     string `json:"status"`
	Path       string `json:"path"`
}

type packPreview struct {
	Path          string                `json:"path"`
	Name          string                `json:"name,omitempty"`
	Version       string                `json:"version,omitempty"`
	Title         string                `json:"title,omitempty"`
	Description   string                `json:"description,omitempty"`
	TasksDir      string                `json:"tasksDir"`
	RequiredTools []string              `json:"requiredTools,omitempty"`
	OptionalTools []string              `json:"optionalTools,omitempty"`
	Exercises     []packPreviewExercise `json:"exercises"`
}

type authorPreviewResult struct {
	Kind     string           `json:"kind"`
	Exercise *exercisePreview `json:"exercise,omitempty"`
	Pack     *packPreview     `json:"pack,omitempty"`
}

func newAuthorPreviewCmd() *cobra.Command {
	opts := &authorPreviewOptions{}
	cmd := &cobra.Command{
		Use:   "preview <path>",
		Short: "Show the learner-facing view of an exercise or pack",
		Long: `Show what a learner sees for an exercise (a task.yaml or its directory) or a
pack (a directory with pack.yaml, or any directory of exercises).

Preview only reads files. It never runs generators, setup steps, checks or
scripts, and never prints check definitions, expected answers or answer keys.
Hint text is shown only with --hints.`,
		Example: `  gymctl author preview ./log-basics
  gymctl author preview ./log-basics/tasks/log-basics-first-steps --hints`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			result, err := buildAuthorPreview(args[0], opts.hints)
			if err != nil {
				return err
			}
			if isJSONOutput() {
				return writeJSON(cmd.OutOrStdout(), result)
			}
			renderAuthorPreview(cmd.OutOrStdout(), result, opts.hints)
			return nil
		},
	}
	cmd.Flags().BoolVar(&opts.hints, "hints", false, "Include hint text (learners pay points to see it)")
	return cmd
}

func buildAuthorPreview(path string, withHints bool) (*authorPreviewResult, error) {
	abs, err := filepath.Abs(expandUserPath(path))
	if err != nil {
		return nil, fmt.Errorf("resolve path: %w", err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, fmt.Errorf("preview path not found: %s", path)
	}

	if !info.IsDir() {
		ex, err := previewExercise(abs, withHints)
		if err != nil {
			return nil, err
		}
		return &authorPreviewResult{Kind: "exercise", Exercise: ex}, nil
	}
	if taskPath := filepath.Join(abs, "task.yaml"); previewFileExists(taskPath) {
		ex, err := previewExercise(taskPath, withHints)
		if err != nil {
			return nil, err
		}
		return &authorPreviewResult{Kind: "exercise", Exercise: ex}, nil
	}
	p, err := previewPack(abs)
	if err != nil {
		return nil, err
	}
	return &authorPreviewResult{Kind: "pack", Pack: p}, nil
}

func previewExercise(taskPath string, withHints bool) (*exercisePreview, error) {
	exercise, err := scenario.LoadExerciseFile(taskPath)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", taskPath, err)
	}
	taskDir := filepath.Dir(taskPath)
	spec := exercise.Spec

	p := &exercisePreview{
		Path:             taskPath,
		Name:             exercise.Metadata.Name,
		Title:            exercise.Metadata.DisplayTitle(),
		Track:            exercise.Metadata.Track,
		Difficulty:       spec.Difficulty,
		EstimatedTime:    spec.EstimatedTime,
		Points:           spec.Points,
		Status:           scenario.NormalizeImplementationStatus(spec.ImplementationStatus),
		Environment:      spec.Environment.Type,
		Description:      strings.TrimRight(spec.Description, "\n"),
		LearningOutcomes: spec.LearningOutcomes,
		Prerequisites:    spec.Prerequisites,
		Files:            []string{},
		Hints:            []previewHint{},
	}
	if spec.Brief != nil {
		p.Summary = spec.Brief.Summary
		if strings.TrimSpace(spec.Brief.Description) != "" {
			p.Description = strings.TrimRight(spec.Brief.Description, "\n")
		}
	}

	if spec.Answers != nil && len(spec.Answers.Fields) > 0 {
		p.AnswerFile = strings.TrimSpace(spec.Answers.File)
		if p.AnswerFile == "" {
			p.AnswerFile = "answer.txt"
		}
		p.AnswerFormat = strings.TrimSpace(spec.Answers.Format)
		if p.AnswerFormat == "" {
			p.AnswerFormat = "kv"
		}
		for _, f := range spec.Answers.Fields {
			p.AnswerFields = append(p.AnswerFields, previewAnswerField{Key: f.Key, Prompt: f.Prompt, Type: f.Type, FilePath: f.FilePath})
			if f.Expect != nil && f.Expect.Value != nil {
				p.Notes = append(p.Notes, fmt.Sprintf("answer %q uses a literal expect.value in task.yaml; move it to an answer key if learners can read the task", f.Key))
			}
		}
	}

	p.Files = previewArtifactFiles(taskDir, exercise)
	p.GeneratedArtifacts = hasConfiguredGenerator(spec.Generator)

	for i, h := range spec.Hints {
		hint := previewHint{Number: i + 1, Cost: h.Cost}
		if withHints {
			text, err := readPreviewHint(taskDir, h)
			if err != nil {
				text = "(" + err.Error() + ")"
			}
			hint.Text = strings.TrimRight(text, "\n")
		}
		p.Hints = append(p.Hints, hint)
	}
	for _, r := range spec.References {
		p.References = append(p.References, previewReference{Title: r.Title, URL: r.URL})
	}

	p.Hidden = previewHidden{
		Checks:     len(spec.Checks),
		AnswerKey:  resolvePreviewAnswerKey(taskDir, exercise) != "",
		Generator:  p.GeneratedArtifacts,
		SetupSteps: len(spec.Environment.CustomSetup),
	}

	report := validateExerciseReadiness(taskPath, exercise)
	p.Issues = report.Issues
	if spec.Answers != nil && answersNeedKey(spec.Answers) && !p.Hidden.AnswerKey && !p.Hidden.Generator {
		p.Issues = append(p.Issues, "answers use expect.fromKey but no answer key file was found")
	}
	return p, nil
}

// previewArtifactFiles lists the static files a learner's workspace receives,
// using the same answer-key filter as the workspace copy.
func previewArtifactFiles(taskDir string, exercise *scenario.Exercise) []string {
	files := []string{}
	root := filepath.Join(taskDir, workspaceArtifactsDir)
	keyPaths := map[string]bool{}
	if exercise.Spec.Answers != nil && exercise.Spec.Answers.AnswerKey != "" {
		keyPaths[filepath.Clean(filepath.Join(taskDir, exercise.Spec.Answers.AnswerKey))] = true
	}
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		if isAnswerKeyFile(d.Name()) || keyPaths[filepath.Clean(path)] {
			return nil
		}
		if rel, err := filepath.Rel(taskDir, path); err == nil {
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(files)
	return files
}

// resolvePreviewAnswerKey reports the declared answer key path if present. It
// deliberately ignores learner attempt state so preview never reads ~/.gym.
func resolvePreviewAnswerKey(taskDir string, exercise *scenario.Exercise) string {
	if exercise.Spec.Answers == nil || strings.TrimSpace(exercise.Spec.Answers.AnswerKey) == "" {
		return ""
	}
	key := exercise.Spec.Answers.AnswerKey
	if !filepath.IsAbs(key) {
		key = filepath.Join(taskDir, key)
	}
	if previewFileExists(key) {
		return key
	}
	if matches, _ := filepath.Glob(key); len(matches) > 0 {
		return matches[0]
	}
	return ""
}

func answersNeedKey(spec *scenario.AnswerSpec) bool {
	for _, f := range spec.Fields {
		if f.Expect != nil && strings.TrimSpace(f.Expect.FromKey) != "" {
			return true
		}
	}
	return false
}

// readPreviewHint reads hint text without following paths outside the exercise.
func readPreviewHint(taskDir string, hint scenario.Hint) (string, error) {
	if hint.Content != "" {
		return hint.Content, nil
	}
	rel := filepath.FromSlash(strings.TrimSpace(hint.File))
	if rel == "" {
		return "", fmt.Errorf("hint has no content or file")
	}
	if !filepath.IsLocal(rel) {
		return "", fmt.Errorf("hint file %s is outside the exercise directory", hint.File)
	}
	if isAnswerKeyFile(filepath.Base(rel)) {
		return "", fmt.Errorf("hint file %s looks like an answer key; not shown", hint.File)
	}
	root, err := os.OpenRoot(taskDir)
	if err != nil {
		return "", fmt.Errorf("open exercise directory: %w", err)
	}
	defer func() { _ = root.Close() }()
	data, err := root.ReadFile(rel)
	if err != nil {
		return "", fmt.Errorf("hint file not found: %s", hint.File)
	}
	return string(data), nil
}

func previewPack(dir string) (*packPreview, error) {
	p := &packPreview{Path: dir, TasksDir: dir, Exercises: []packPreviewExercise{}}
	manifest, err := pack.LoadManifest(dir)
	switch {
	case err == nil:
		p.Name = manifest.Metadata.Name
		p.Version = manifest.Metadata.Version
		p.Title = manifest.Metadata.Title
		p.Description = manifest.Metadata.Description
		p.RequiredTools = manifest.Spec.Requires.Tools
		p.OptionalTools = manifest.Spec.Requires.Optional
		p.TasksDir = pack.ResolvePackTasksDir(dir, manifest)
	case os.IsNotExist(err):
		if previewFileExists(filepath.Join(dir, "tasks")) {
			p.TasksDir = filepath.Join(dir, "tasks")
		}
	default:
		return nil, err
	}

	entries, err := scenario.LoadCatalog(p.TasksDir)
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 && manifest == nil {
		return nil, fmt.Errorf("%s has no task.yaml or pack.yaml; pass an exercise or pack path", dir)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	for _, e := range entries {
		p.Exercises = append(p.Exercises, packPreviewExercise{
			Name:       e.Exercise.Metadata.Name,
			Title:      e.Exercise.Metadata.DisplayTitle(),
			Track:      e.Exercise.Metadata.Track,
			Difficulty: e.Exercise.Spec.Difficulty,
			Status:     scenario.NormalizeImplementationStatus(e.Exercise.Spec.ImplementationStatus),
			Path:       e.Dir,
		})
	}
	return p, nil
}

func previewFileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func renderAuthorPreview(out io.Writer, result *authorPreviewResult, withHints bool) {
	if result.Pack != nil {
		renderPackPreview(out, result.Pack)
		return
	}
	renderExercisePreview(out, result.Exercise, withHints)
}

func renderExercisePreview(out io.Writer, p *exercisePreview, withHints bool) {
	ColorDim.Fprintln(out, "Learner preview — nothing was run; checks and answer keys are hidden.")
	fmt.Fprintln(out)
	ColorHeader.Fprintf(out, "%s\n", p.Title)

	meta := []string{p.Name}
	if p.Track != "" {
		meta = append(meta, "track "+p.Track)
	}
	for _, v := range []string{p.Difficulty, p.EstimatedTime} {
		if v != "" {
			meta = append(meta, v)
		}
	}
	if p.Points > 0 {
		meta = append(meta, fmt.Sprintf("%d pts", p.Points))
	}
	meta = append(meta, p.Status)
	ColorDim.Fprintln(out, strings.Join(meta, " · "))
	env := p.Environment
	if env == "local" {
		env = "local (offline workspace)"
	}
	fmt.Fprintf(out, "Environment: %s\n\n", env)

	if p.Summary != "" {
		fmt.Fprintf(out, "%s\n\n", p.Summary)
	}
	fmt.Fprintf(out, "%s\n", p.Description)

	previewWriteList(out, "Learning outcomes", p.LearningOutcomes)
	previewWriteList(out, "Prerequisites", p.Prerequisites)

	if len(p.AnswerFields) > 0 {
		fmt.Fprintf(out, "\nAnswer format (%s, %s):\n", p.AnswerFile, p.AnswerFormat)
		for _, f := range p.AnswerFields {
			switch {
			case f.Type == "file_sha256" && f.FilePath != "":
				fmt.Fprintf(out, "  - file %s: %s\n", f.FilePath, f.Prompt)
			case f.Prompt != "":
				fmt.Fprintf(out, "  - %s=<value> — %s\n", f.Key, f.Prompt)
			default:
				fmt.Fprintf(out, "  - %s=<value>\n", f.Key)
			}
		}
	}

	fmt.Fprintln(out, "\nWorkspace files:")
	if len(p.Files) == 0 && !p.GeneratedArtifacts {
		ColorDim.Fprintln(out, "  (none)")
	}
	for _, f := range p.Files {
		fmt.Fprintf(out, "  - %s\n", f)
	}
	if p.GeneratedArtifacts {
		ColorDim.Fprintln(out, "  (more files are generated at start; the generator was not run)")
	}

	costs := make([]string, 0, len(p.Hints))
	for _, h := range p.Hints {
		costs = append(costs, fmt.Sprintf("%d", h.Cost))
	}
	fmt.Fprintf(out, "\nHints: %d (cost %s)\n", len(p.Hints), strings.Join(costs, ", "))
	if withHints {
		for _, h := range p.Hints {
			fmt.Fprintf(out, "\n  Hint %d (-%d):\n", h.Number, h.Cost)
			for _, line := range strings.Split(h.Text, "\n") {
				fmt.Fprintf(out, "    %s\n", line)
			}
		}
	} else if len(p.Hints) > 0 {
		ColorDim.Fprintln(out, "  pass --hints to read them")
	}

	if len(p.References) > 0 {
		fmt.Fprintln(out, "\nReferences:")
		for _, r := range p.References {
			fmt.Fprintf(out, "  - %s: %s\n", r.Title, r.URL)
		}
	}

	hidden := []string{fmt.Sprintf("%d check(s)", p.Hidden.Checks)}
	if p.Hidden.AnswerKey {
		hidden = append(hidden, "answer key")
	}
	if p.Hidden.Generator {
		hidden = append(hidden, "generator")
	}
	if p.Hidden.SetupSteps > 0 {
		hidden = append(hidden, fmt.Sprintf("%d setup step(s)", p.Hidden.SetupSteps))
	}
	fmt.Fprintln(out)
	ColorDim.Fprintf(out, "Hidden from learners: %s\n", strings.Join(hidden, ", "))

	for _, n := range p.Notes {
		ColorWarning.Fprintf(out, "note: %s\n", n)
	}
	if len(p.Issues) == 0 {
		ColorSuccess.Fprintln(out, "Validation: OK")
		return
	}
	for _, issue := range p.Issues {
		ColorError.Fprintf(out, "validation issue: %s\n", issue)
	}
}

func renderPackPreview(out io.Writer, p *packPreview) {
	ColorDim.Fprintln(out, "Pack preview — nothing was run.")
	fmt.Fprintln(out)
	title := p.Title
	if title == "" {
		title = p.Name
	}
	if title == "" {
		title = filepath.Base(p.Path)
	}
	ColorHeader.Fprintln(out, title)
	if p.Name != "" {
		line := p.Name
		if p.Version != "" {
			line += " v" + p.Version
		}
		ColorDim.Fprintln(out, line)
	}
	if p.Description != "" {
		fmt.Fprintf(out, "%s\n", p.Description)
	}
	previewWriteList(out, "Required tools", p.RequiredTools)
	previewWriteList(out, "Optional tools", p.OptionalTools)

	fmt.Fprintf(out, "\nExercises (%d):\n", len(p.Exercises))
	if len(p.Exercises) == 0 {
		ColorDim.Fprintln(out, "  (none yet — gymctl create exercise <name> --pack "+shellQuote(p.Path)+")")
	}
	for _, e := range p.Exercises {
		fmt.Fprintf(out, "  • %s — %s [%s, %s]\n", e.Name, e.Title, e.Difficulty, e.Status)
		ColorDim.Fprintf(out, "    %s\n", e.Path)
	}
	if len(p.Exercises) > 0 {
		ColorDim.Fprintln(out, "\nPreview one: gymctl author preview <exercise-path>")
	}
}

func previewWriteList(out io.Writer, heading string, items []string) {
	if len(items) == 0 {
		return
	}
	fmt.Fprintf(out, "\n%s:\n", heading)
	for _, item := range items {
		fmt.Fprintf(out, "  - %s\n", item)
	}
}

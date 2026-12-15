package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"gymctl/internal/author"
	"gymctl/internal/pack"
	"gymctl/internal/scenario"
)

type createPackOptions struct {
	dir         string
	title       string
	description string
	exercise    string
	empty       bool
}

type createExerciseOptions struct {
	dir   string
	pack  string
	track string
	title string
}

// createResult is the JSON shape of a create command.
type createResult struct {
	Kind     string   `json:"kind"`
	Name     string   `json:"name"`
	Root     string   `json:"root"`
	Files    []string `json:"files"`
	Exercise string   `json:"exercise,omitempty"`
	TaskDir  string   `json:"taskDir,omitempty"`
	TasksDir string   `json:"tasksDir,omitempty"`
}

func newCreateCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Scaffold a new skill pack or exercise",
		// create works without an installed exercise catalog.
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			if outputJSON {
				outputFormat = "json"
			}
			outputFormat = strings.ToLower(strings.TrimSpace(outputFormat))
			return validateOutputFormat()
		},
	}
	cmd.AddCommand(newCreatePackCmd(), newCreateExerciseCmd())
	return cmd
}

func newCreatePackCmd() *cobra.Command {
	opts := &createPackOptions{}
	cmd := &cobra.Command{
		Use:   "pack <name>",
		Short: "Create a skill pack with a ready offline starter exercise",
		Long: `Create a new skill pack directory <dir>/<name> containing pack.yaml, a README
and a ready beginner exercise under tasks/. The pack directory must not exist
yet (or must be empty); nothing outside it is written.`,
		Example: `  gymctl create pack log-basics
  gymctl create pack log-basics --dir ~/packs --title "Log Basics"
  gymctl create pack log-basics --empty`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runCreatePack(cmd.OutOrStdout(), args[0], opts)
		},
	}
	cmd.Flags().StringVar(&opts.dir, "dir", ".", "Parent directory; the pack is created at <dir>/<name>")
	cmd.Flags().StringVar(&opts.title, "title", "", "Pack title (default: derived from name)")
	cmd.Flags().StringVar(&opts.description, "description", "", "One-line pack description")
	cmd.Flags().StringVar(&opts.exercise, "exercise", "", "Starter exercise name (default: <name>-first-steps)")
	cmd.Flags().BoolVar(&opts.empty, "empty", false, "Create the pack without a starter exercise")
	return cmd
}

func newCreateExerciseCmd() *cobra.Command {
	opts := &createExerciseOptions{}
	cmd := &cobra.Command{
		Use:   "exercise <name>",
		Short: "Create a ready offline beginner exercise",
		Long: `Create a ready offline beginner exercise directory with task.yaml, Markdown
hints, an artifact and a private answer key.

Choose exactly one destination:
  --pack <pack-root>   create <pack-root>/<tasksDir>/<name> (tasksDir from pack.yaml)
  --dir <directory>    create <directory>/<name>

The exercise directory must not exist yet (or must be empty); nothing
outside it is written.`,
		Example: `  gymctl create exercise ssh-failures --pack ./log-basics
  gymctl create exercise ssh-failures --dir ./scratch --track logs`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runCreateExercise(cmd.OutOrStdout(), args[0], opts)
		},
	}
	cmd.Flags().StringVar(&opts.pack, "pack", "", "Pack root directory (contains pack.yaml)")
	cmd.Flags().StringVar(&opts.dir, "dir", "", "Parent directory; the exercise is created at <dir>/<name>")
	cmd.Flags().StringVar(&opts.track, "track", "", "Track name (default: the pack's name, or \"custom\")")
	cmd.Flags().StringVar(&opts.title, "title", "", "Exercise title (default: derived from name)")
	cmd.MarkFlagsMutuallyExclusive("pack", "dir")
	cmd.MarkFlagsOneRequired("pack", "dir")
	return cmd
}

func runCreatePack(out io.Writer, name string, opts *createPackOptions) error {
	if err := author.ValidateName("pack", name); err != nil {
		return err
	}
	tmpl := author.PackTemplate{Name: name, Title: opts.title, Description: opts.description}
	exerciseName := ""
	if !opts.empty {
		exerciseName = strings.TrimSpace(opts.exercise)
		if exerciseName == "" {
			exerciseName = name + "-first-steps"
		}
		if err := author.ValidateName("exercise", exerciseName); err != nil {
			return err
		}
		tmpl.Exercise = &author.ExerciseTemplate{Name: exerciseName, Track: name}
	} else if strings.TrimSpace(opts.exercise) != "" {
		return fmt.Errorf("--exercise cannot be combined with --empty")
	}

	parent := strings.TrimSpace(opts.dir)
	if parent == "" {
		parent = "."
	}
	root, err := filepath.Abs(filepath.Join(expandUserPath(parent), name))
	if err != nil {
		return fmt.Errorf("resolve pack directory: %w", err)
	}

	files, err := author.WriteTree(root, author.PackFiles(tmpl))
	if err != nil {
		return err
	}

	result := createResult{Kind: "pack", Name: name, Root: root, Files: files, TasksDir: filepath.Join(root, "tasks")}
	if exerciseName != "" {
		result.Exercise = exerciseName
		result.TaskDir = filepath.Join(root, "tasks", exerciseName)
	}
	if isJSONOutput() {
		return writeJSON(out, result)
	}

	ColorSuccess.Fprintf(out, "Created pack %q at %s\n", name, root)
	printCreatedFiles(out, files)
	fmt.Fprintln(out, "\nNext:")
	if exerciseName != "" {
		fmt.Fprintf(out, "  gymctl author preview %s\n", shellQuote(result.TaskDir))
		fmt.Fprintf(out, "  gymctl --tasks-dir %s start %s\n", shellQuote(root), exerciseName)
	} else {
		fmt.Fprintf(out, "  gymctl create exercise <name> --pack %s\n", shellQuote(root))
	}
	fmt.Fprintf(out, "  gymctl pack add %s   # register it for every gymctl command\n", shellQuote(root))
	return nil
}

func runCreateExercise(out io.Writer, name string, opts *createExerciseOptions) error {
	if err := author.ValidateName("exercise", name); err != nil {
		return err
	}

	var parent, track, packRoot string
	switch {
	case strings.TrimSpace(opts.pack) != "":
		root, err := filepath.Abs(expandUserPath(strings.TrimSpace(opts.pack)))
		if err != nil {
			return fmt.Errorf("resolve pack directory: %w", err)
		}
		manifest, err := pack.LoadManifest(root)
		if err != nil {
			if os.IsNotExist(err) {
				return fmt.Errorf("%s has no %s; pass a pack root or use --dir", root, pack.ManifestFilename)
			}
			return err
		}
		tasksSub := filepath.FromSlash(manifest.Spec.TasksDir)
		if !filepath.IsLocal(tasksSub) {
			return fmt.Errorf("pack tasksDir %q must be a relative path inside the pack", manifest.Spec.TasksDir)
		}
		parent = filepath.Join(root, tasksSub)
		track = manifest.Metadata.Name
		packRoot = root
		if err := ensureExerciseNameFree(parent, name); err != nil {
			return err
		}
	case strings.TrimSpace(opts.dir) != "":
		abs, err := filepath.Abs(expandUserPath(strings.TrimSpace(opts.dir)))
		if err != nil {
			return fmt.Errorf("resolve directory: %w", err)
		}
		parent = abs
		track = "custom"
	default:
		return fmt.Errorf("choose a destination with --pack <pack-root> or --dir <directory>")
	}
	if strings.TrimSpace(opts.track) != "" {
		track = strings.TrimSpace(opts.track)
	}

	root := filepath.Join(parent, name)
	files, err := author.WriteTree(root, author.ExerciseFiles(author.ExerciseTemplate{Name: name, Title: opts.title, Track: track}))
	if err != nil {
		return err
	}

	result := createResult{Kind: "exercise", Name: name, Root: root, Files: files, Exercise: name, TaskDir: root, TasksDir: parent}
	if isJSONOutput() {
		return writeJSON(out, result)
	}

	ColorSuccess.Fprintf(out, "Created exercise %q at %s\n", name, root)
	printCreatedFiles(out, files)
	fmt.Fprintln(out, "\nNext:")
	fmt.Fprintf(out, "  gymctl author preview %s\n", shellQuote(root))
	fmt.Fprintf(out, "  gymctl validate %s\n", shellQuote(filepath.Join(root, "task.yaml")))
	tasksArg := parent
	if packRoot != "" {
		tasksArg = packRoot
	}
	fmt.Fprintf(out, "  gymctl --tasks-dir %s start %s\n", shellQuote(tasksArg), name)
	return nil
}

// ensureExerciseNameFree refuses a name that an exercise in tasksDir already
// uses, because gymctl rejects duplicate exercise names in one catalog.
func ensureExerciseNameFree(tasksDir, name string) error {
	if info, err := os.Stat(tasksDir); err != nil || !info.IsDir() {
		return nil
	}
	entries, err := scenario.LoadCatalog(tasksDir)
	if err != nil {
		return fmt.Errorf("read existing pack exercises: %w", err)
	}
	if existing, ok := scenario.FindByName(entries, name); ok {
		return fmt.Errorf("exercise %q already exists at %s", name, existing.Dir)
	}
	return nil
}

func printCreatedFiles(out io.Writer, files []string) {
	for _, f := range files {
		ColorDim.Fprintf(out, "  %s\n", f)
	}
}

func expandUserPath(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}

// shellQuote quotes p for copy-paste when it contains shell-special characters.
func shellQuote(p string) string {
	if p != "" && !strings.ContainsAny(p, " \t\n'\"\\$`!*?&;|<>(){}[]#~") {
		return p
	}
	return "'" + strings.ReplaceAll(p, "'", `'\''`) + "'"
}

package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"gymctl/internal/answerform"
	"gymctl/internal/scenario"
)

type gradeOptions struct {
	form    bool
	noCheck bool
}

// gradeIsInteractive decides whether grade may open the answer form; tests
// replace it.
var gradeIsInteractive = homeIsInteractive

// gradeRunForm shows the answer form; tests replace it.
var gradeRunForm = answerform.Run

func newGradeCmd() *cobra.Command {
	opts := &gradeOptions{}
	cmd := &cobra.Command{
		Use:   "grade [exercise-name]",
		Short: "Record answers from ANSWER_<KEY> variables or a form, then grade them",
		Long: `Record the current exercise's answers and grade them.

Each answer comes from an environment variable named after its key:
c2_domain is ANSWER_C2_DOMAIN. For multiple-choice answers use the letter
(ANSWER_SCAN_TYPE=B), the option's value, or its text.

  export ANSWER_C2_DOMAIN=evil.example
  export ANSWER_VICTIM_IP=10.0.0.5
  gymctl grade

Answers are saved to the exercise's answer file, so you can grade one at a
time. In a terminal with no ANSWER_* variables set, or with --form, a form
opens instead. gymctl start clears leftover ANSWER_* variables when shell
integration is active.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runGrade(cmd, args, opts)
		},
	}
	cmd.Flags().BoolVar(&opts.form, "form", false, "Open the answer form even when ANSWER_* variables are set")
	cmd.Flags().BoolVar(&opts.noCheck, "no-check", false, "Save the answers without grading them")
	return cmd
}

func runGrade(cmd *cobra.Command, args []string, opts *gradeOptions) error {
	exercise, err := resolveAnswerExercise(args)
	if err != nil {
		return err
	}
	if exercise.Spec.Answers == nil || len(exercise.Spec.Answers.Fields) == 0 {
		return fmt.Errorf("%s is graded by its checks, not typed answers; run `gymctl check`", exercise.Metadata.Name)
	}
	path, err := answerFilePath(exercise)
	if err != nil {
		return err
	}
	fields := exercise.Spec.Answers.Fields
	format := exercise.Spec.Answers.Format
	values := readAnswerValues(path, format)
	out := cmd.OutOrStdout()

	fromEnv, err := answersFromEnv(fields)
	if err != nil {
		return err
	}
	for k, v := range fromEnv {
		values[k] = v
	}

	missing := missingAnswers(fields, values)
	if opts.form || (len(fromEnv) == 0 && len(missing) > 0 && gradeIsInteractive(cmd)) {
		edited, ok, err := gradeRunForm(exercise.Metadata.DisplayTitle(), fields, values)
		if err != nil {
			return err
		}
		if !ok {
			ColorDim.Fprintln(out, "Answer form closed; nothing saved.")
			return nil
		}
		for k, v := range edited {
			values[k] = v
		}
		missing = missingAnswers(fields, values)
	} else if len(fromEnv) == 0 && len(missing) > 0 {
		printAnswerHelp(out, exercise)
		return fmt.Errorf("no answers set for %s", exercise.Metadata.Name)
	}

	if err := writeAnswerValues(path, format, fields, values); err != nil {
		return err
	}
	if len(fromEnv) > 0 {
		ColorDim.Fprintf(out, "Recorded %s from %s\n", pluralCount(len(fromEnv), "answer"), strings.Join(envNamesFor(fields, fromEnv), ", "))
	}
	if len(missing) > 0 {
		ColorWarning.Fprintf(out, "Still unanswered: %s\n", strings.Join(missing, ", "))
	}
	if opts.noCheck {
		ColorSuccess.Fprintf(out, "Saved %s\n", path)
		return nil
	}
	fmt.Fprintln(out)
	check := newCheckCmd()
	check.SetContext(cmd.Context())
	check.SetOut(out)
	check.SetErr(cmd.ErrOrStderr())
	return check.RunE(check, []string{exercise.Metadata.Name})
}

// resolveAnswerExercise finds the named exercise, or the current one.
func resolveAnswerExercise(args []string) (*scenario.Exercise, error) {
	name := ""
	if len(args) == 1 {
		name = args[0]
	} else {
		current, err := loadCurrentExercise()
		if err != nil {
			return nil, WrapErrorWithHint(
				fmt.Errorf("no exercise specified and no current exercise set"),
				"Start an exercise first or specify one",
				"gymctl start <exercise-name>",
			)
		}
		name = current
	}
	entries, err := loadCatalogEntries()
	if err != nil {
		return nil, err
	}
	entry, found := scenario.FindByName(entries, name)
	if !found {
		return nil, fmt.Errorf("exercise not found: %s", name)
	}
	return entry.Exercise, nil
}

// answerFilePath returns the exercise's answer file in its workspace,
// creating the workspace directory if needed.
func answerFilePath(exercise *scenario.Exercise) (string, error) {
	workDir, err := resolveWorkDir(exercise.Metadata.Name)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return "", err
	}
	file := strings.TrimSpace(exercise.Spec.Answers.File)
	if file == "" {
		file = "answer.txt"
	}
	if filepath.IsAbs(file) {
		return file, nil
	}
	return filepath.Join(workDir, file), nil
}

// answersFromEnv reads ANSWER_<KEY> for every input field. Multiple-choice
// answers are stored as the choice key; one that names no choice is an error.
func answersFromEnv(fields []scenario.AnswerField) (map[string]string, error) {
	out := map[string]string{}
	for _, f := range fields {
		if !f.TakesInput() {
			continue
		}
		v := strings.TrimSpace(os.Getenv(f.EnvVar()))
		if v == "" {
			continue
		}
		if f.FieldType() == "choice" {
			c, ok := f.MatchChoice(v)
			if !ok {
				return nil, fmt.Errorf("%s=%q is not one of the choices for %s: %s", f.EnvVar(), v, f.Key, strings.Join(f.ChoiceKeys(), ", "))
			}
			v = c.Key
		}
		out[f.Key] = v
	}
	return out, nil
}

func missingAnswers(fields []scenario.AnswerField, values map[string]string) []string {
	var missing []string
	for _, f := range fields {
		if f.TakesInput() && strings.TrimSpace(values[f.Key]) == "" {
			missing = append(missing, f.Key)
		}
	}
	return missing
}

func envNamesFor(fields []scenario.AnswerField, set map[string]string) []string {
	var names []string
	for _, f := range fields {
		if _, ok := set[f.Key]; ok {
			names = append(names, f.EnvVar())
		}
	}
	return names
}

// printAnswerHelp lists each answer's variable, prompt and choices.
func printAnswerHelp(w io.Writer, exercise *scenario.Exercise) {
	ColorHeader.Fprintf(w, "Answers for %s\n", exercise.Metadata.DisplayTitle())
	for _, f := range exercise.Spec.Answers.Fields {
		if !f.TakesInput() {
			ColorDim.Fprintf(w, "  [file] %s — %s\n", f.FilePath, f.Prompt)
			continue
		}
		line := "  " + f.EnvVar()
		if p := strings.TrimSpace(f.Prompt); p != "" {
			line += "  " + p
		}
		fmt.Fprintln(w, line)
		for _, c := range f.Choices {
			ColorDim.Fprintf(w, "      %s  %s\n", c.Key, c.Text)
		}
	}
	ColorDim.Fprintln(w, "Export the variables, then run `gymctl grade` (or `gymctl grade --form`).")
}

// readAnswerValues reads a kv or json answer file; a missing file is empty.
func readAnswerValues(path, format string) map[string]string {
	if !strings.EqualFold(strings.TrimSpace(format), "json") {
		return readExistingKV(path)
	}
	out := map[string]string{}
	data, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	var raw map[string]any
	if json.Unmarshal(data, &raw) != nil {
		return out
	}
	for k, v := range raw {
		out[k] = strings.TrimSpace(fmt.Sprint(v))
	}
	return out
}

func writeAnswerValues(path, format string, fields []scenario.AnswerField, values map[string]string) error {
	if !strings.EqualFold(strings.TrimSpace(format), "json") {
		return writeKVAnswers(path, fields, values)
	}
	clean := map[string]string{}
	for k, v := range values {
		if strings.TrimSpace(v) != "" {
			clean[k] = strings.TrimSpace(v)
		}
	}
	data, err := json.MarshalIndent(clean, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

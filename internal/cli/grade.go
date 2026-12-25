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
	verbose bool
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
time: a variable that is not set keeps the saved answer. A variable that is
set but empty (ANSWER_C2_DOMAIN=) clears the saved answer, and grade says so;
"gymctl answer --set c2_domain=" does the same. In a terminal with no ANSWER_* variables set, or with --form, a form
opens instead. gymctl start clears leftover ANSWER_* variables when shell
integration is active.

gymctl check grades the saved answer file and does not read ANSWER_*
variables; it warns when one is set to something other than what is saved.
--verbose adds each grader's command and full output, as it does for check.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runGrade(cmd, args, opts)
		},
	}
	cmd.Flags().BoolVar(&opts.form, "form", false, "Open the answer form even when ANSWER_* variables are set")
	cmd.Flags().BoolVar(&opts.noCheck, "no-check", false, "Save the answers without grading them")
	cmd.Flags().BoolVar(&opts.verbose, "verbose", false, "Show each check's command and full output, as gymctl check --verbose does")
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

	fromEnv, cleared, invalid := answersFromEnv(fields)
	for k, v := range fromEnv {
		values[k] = v
	}
	// A variable that is set but empty clears the saved answer; it is never
	// read as "keep what was saved".
	var clearedNames []string
	for _, f := range fields {
		if !cleared[f.Key] {
			continue
		}
		if strings.TrimSpace(values[f.Key]) != "" {
			clearedNames = append(clearedNames, fmt.Sprintf("%s (%s is set but empty)", f.Key, f.EnvVar()))
		}
		delete(values, f.Key)
	}
	// envGiven counts every variable the learner set, empty ones included.
	envGiven := len(fromEnv) + len(cleared)

	usedForm := false
	missing := missingAnswers(fields, values)
	if opts.form || (envGiven == 0 && len(missing) > 0 && gradeIsInteractive(cmd)) {
		edited, ok, err := gradeRunForm(exercise.Metadata.DisplayTitle(), fields, values)
		if err != nil {
			return err
		}
		if !ok {
			ColorDim.Fprintln(out, "Answer form closed; nothing saved.")
			return nil
		}
		usedForm = true
		invalid = append(invalid, mergeFormAnswers(fields, values, edited)...)
		missing = missingAnswers(fields, values)
	} else if envGiven == 0 && len(invalid) == 0 && !anyAnswerSaved(fields, values) {
		// Nothing to record and nothing saved. With answers already saved,
		// grade them again: `gymctl grade --verbose` after a failed grade
		// must not need the variables a second time.
		printAnswerHelp(out, exercise)
		return fmt.Errorf("no answers set for %s", exercise.Metadata.Name)
	}

	rejected := invalidAnswersError(invalid)
	if envGiven == 0 && !usedForm && rejected != nil {
		// Nothing valid was given, so there is nothing new to save or grade.
		return rejected
	}
	if err := writeAnswerValues(path, format, fields, values); err != nil {
		return err
	}
	if len(fromEnv) > 0 {
		ColorDim.Fprintf(out, "Recorded %s from %s\n", pluralCount(len(fromEnv), "answer"), strings.Join(envNamesFor(fields, fromEnv), ", "))
	}
	for _, name := range clearedNames {
		ColorWarning.Fprintf(out, "Cleared the saved answer for %s\n", name)
	}
	// One bad value never discards the rest: the valid answers above are
	// already saved, and each rejected one is named with what it accepts.
	for _, problem := range invalid {
		ColorError.Fprintf(out, "Not saved: %s\n", problem)
	}
	if len(missing) > 0 {
		ColorWarning.Fprintf(out, "Still unanswered: %s\n", strings.Join(missing, ", "))
	}
	if opts.noCheck {
		ColorSuccess.Fprintf(out, "Saved %s\n", path)
		return rejected
	}
	fmt.Fprintln(out)
	checkOpts := &checkOptions{via: "grade"}
	check := newCheckCmdWith(checkOpts)
	// Registering the flags resets the options to their defaults.
	checkOpts.verbose = opts.verbose
	check.SetContext(cmd.Context())
	check.SetOut(out)
	check.SetErr(cmd.ErrOrStderr())
	if err := check.RunE(check, []string{exercise.Metadata.Name}); err != nil {
		if rejected != nil {
			return fmt.Errorf("%w; %w", err, rejected)
		}
		return err
	}
	return rejected
}

// mergeFormAnswers copies a submitted form into values. A value its field
// cannot accept keeps the earlier answer and is described in the result.
func mergeFormAnswers(fields []scenario.AnswerField, values, edited map[string]string) []string {
	var invalid []string
	for _, f := range fields {
		raw, ok := edited[f.Key]
		if !ok || !f.TakesInput() {
			continue
		}
		v, err := f.NormalizeAnswer(raw)
		if err != nil {
			invalid = append(invalid, err.Error())
			continue
		}
		values[f.Key] = v
	}
	return invalid
}

// invalidAnswersError summarizes rejected answers, nil when there are none.
func invalidAnswersError(invalid []string) error {
	if len(invalid) == 0 {
		return nil
	}
	return fmt.Errorf("%s not saved: %s", pluralCount(len(invalid), "answer"), strings.Join(invalid, "; "))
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
// answers are stored as the choice key. A value its field cannot accept is
// left out and described in invalid, so the other answers are still saved.
// A variable that is set to nothing (ANSWER_X= or export ANSWER_X="") is
// reported in cleared: the learner asked for that answer to be removed. An
// unset variable leaves the saved answer alone.
func answersFromEnv(fields []scenario.AnswerField) (values map[string]string, cleared map[string]bool, invalid []string) {
	values, cleared = map[string]string{}, map[string]bool{}
	for _, f := range fields {
		if !f.TakesInput() {
			continue
		}
		raw, set := os.LookupEnv(f.EnvVar())
		if !set {
			continue
		}
		raw = strings.TrimSpace(raw)
		if raw == "" {
			cleared[f.Key] = true
			continue
		}
		v, err := f.NormalizeAnswer(raw)
		if err != nil {
			invalid = append(invalid, fmt.Sprintf("%s (%s)", err, f.EnvVar()))
			continue
		}
		values[f.Key] = v
	}
	return values, cleared, invalid
}

// anyAnswerSaved reports whether at least one input field has a value.
func anyAnswerSaved(fields []scenario.AnswerField, values map[string]string) bool {
	for _, f := range fields {
		if f.TakesInput() && strings.TrimSpace(values[f.Key]) != "" {
			return true
		}
	}
	return false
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
		if hint := f.InputHint(); hint != "" && !f.IsMultipleChoice() {
			ColorDim.Fprintf(w, "      %s\n", hint)
		}
		for _, c := range f.Choices {
			ColorDim.Fprintf(w, "      %s\n", c.Line())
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

func loadExerciseAnswers(ex *scenario.Exercise, dir string) map[string]string {
	if ex.Spec.Answers == nil {
		return nil
	}
	return readAnswerValues(resolveAnswerPath(ex, dir), ex.Spec.Answers.Format)
}

func saveExerciseAnswers(ex *scenario.Exercise, dir string, values map[string]string) error {
	a := ex.Spec.Answers
	if a == nil {
		return fmt.Errorf("this exercise uses checks only")
	}
	return writeAnswerValues(resolveAnswerPath(ex, dir), a.Format, a.Fields, values)
}

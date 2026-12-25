package cli

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"gymctl/internal/scenario"
)

func newAnswerCmd() *cobra.Command {
	var setPairs []string
	var showOnly bool

	cmd := &cobra.Command{
		Use:   "answer [exercise-name]",
		Short: "Interactively fill or inspect structured drill answers",
		Args:  cobra.RangeArgs(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := ""
			if len(args) == 1 {
				name = args[0]
			} else {
				current, err := loadCurrentExercise()
				if err != nil {
					return WrapErrorWithHint(
						fmt.Errorf("no exercise specified and no current exercise set"),
						"Start an exercise first or specify one",
						"gymctl start <exercise-name>",
					)
				}
				name = current
			}

			entries, err := loadCatalogEntries()
			if err != nil {
				return err
			}
			entry, found := scenario.FindByName(entries, name)
			if !found {
				return fmt.Errorf("exercise not found: %s", name)
			}
			exercise := entry.Exercise
			if exercise.Spec.Answers == nil || len(exercise.Spec.Answers.Fields) == 0 {
				return fmt.Errorf("exercise %s does not declare structured spec.answers fields", exercise.Metadata.Name)
			}

			workDir, err := resolveWorkDir(exercise.Metadata.Name)
			if err != nil {
				return err
			}
			if err := os.MkdirAll(workDir, 0o755); err != nil {
				return err
			}

			ansFile := strings.TrimSpace(exercise.Spec.Answers.File)
			if ansFile == "" {
				ansFile = "answer.txt"
			}
			ansPath := ansFile
			if !filepath.IsAbs(ansPath) {
				ansPath = filepath.Join(workDir, ansPath)
			}

			fields := exercise.Spec.Answers.Fields
			format := exercise.Spec.Answers.Format
			existing := readAnswerValues(ansPath, format)
			out := cmd.OutOrStdout()
			var invalid, cleared []string

			if showOnly {
				ColorHeader.Fprintf(out, "Answers for %s (%s)\n", exercise.Metadata.Name, ansPath)
				for _, f := range exercise.Spec.Answers.Fields {
					if f.Type == "file_sha256" {
						status := "missing"
						if _, err := os.Stat(filepath.Join(workDir, f.FilePath)); err == nil {
							status = "present"
						}
						fmt.Fprintf(out, "  [file] %s (%s)\n", f.FilePath, status)
						continue
					}
					val := existing[f.Key]
					if val == "" {
						val = "<unset>"
					}
					fmt.Fprintf(out, "  %s = %s\n", f.Key, val)
				}
				return nil
			}

			if len(setPairs) > 0 {
				for _, pair := range setPairs {
					k, v, ok := strings.Cut(pair, "=")
					if !ok {
						return fmt.Errorf("invalid --set %q (expected key=value)", pair)
					}
					value, err := normalizeAnswerPair(fields, strings.TrimSpace(k), v)
					if err != nil {
						invalid = append(invalid, err.Error())
						continue
					}
					key := strings.TrimSpace(k)
					if value == "" && existing[key] != "" {
						// An empty value clears the answer, as an empty
						// ANSWER_<KEY> variable does for `gymctl grade`.
						cleared = append(cleared, key)
					}
					existing[key] = value
				}
			} else if gradeIsInteractive(cmd) {
				edited, ok, err := gradeRunForm(exercise.Metadata.DisplayTitle(), exercise.Spec.Answers.Fields, existing)
				if err != nil {
					return err
				}
				if !ok {
					ColorDim.Fprintln(out, "Answer form closed; nothing saved.")
					return nil
				}
				invalid = append(invalid, mergeFormAnswers(fields, existing, edited)...)
			} else {
				ColorHeader.Fprintf(out, "Enter answers for %s\n", exercise.Metadata.DisplayTitle())
				ColorDim.Fprintln(out, "Press Enter to keep the current value shown in brackets.")
				fmt.Fprintln(out)

				reader := bufio.NewReader(cmd.InOrStdin())
				for _, f := range exercise.Spec.Answers.Fields {
					if !f.TakesInput() {
						ColorDim.Fprintf(out, "  [file] %s — %s\n", f.FilePath, f.Prompt)
						continue
					}
					label := f.Key
					if f.Prompt != "" {
						label = fmt.Sprintf("%s (%s)", f.Key, f.Prompt)
					}
					for _, c := range f.Choices {
						ColorDim.Fprintf(out, "      %s  %s\n", c.Key, c.Text)
					}
					cur := existing[f.Key]
					if cur != "" {
						fmt.Fprintf(out, "  %s [%s]: ", label, cur)
					} else {
						fmt.Fprintf(out, "  %s: ", label)
					}
					line, _ := reader.ReadString('\n')
					val, err := f.NormalizeAnswer(line)
					if err != nil {
						invalid = append(invalid, err.Error())
						continue
					}
					if val != "" {
						existing[f.Key] = val
					}
				}
			}

			if err := writeAnswerValues(ansPath, format, fields, existing); err != nil {
				return err
			}
			fmt.Fprintln(out)
			// The valid answers are saved even when another one is rejected.
			for _, problem := range invalid {
				ColorError.Fprintf(out, "Not saved: %s\n", problem)
			}
			for _, key := range cleared {
				ColorWarning.Fprintf(out, "Cleared the saved answer for %s\n", key)
			}
			ColorSuccess.Fprintf(out, "Saved %s\n", ansPath)
			ColorDim.Fprintln(out, "Run `gymctl check` to grade your answers.")
			return invalidAnswersError(invalid)
		},
	}

	cmd.Flags().StringArrayVar(&setPairs, "set", nil, "Set key=value non-interactively (repeatable); key= clears the answer")
	cmd.Flags().BoolVar(&showOnly, "show", false, "Display current recorded answers without prompting")
	return cmd
}

// normalizeAnswerPair validates one key=value answer against the declared
// fields. An unknown key is an error that lists the keys the exercise has.
func normalizeAnswerPair(fields []scenario.AnswerField, key, value string) (string, error) {
	var keys []string
	for _, f := range fields {
		if !f.TakesInput() {
			continue
		}
		if f.Key == key {
			return f.NormalizeAnswer(value)
		}
		keys = append(keys, f.Key)
	}
	return "", fmt.Errorf("%s: not an answer key for this exercise; keys: %s", key, strings.Join(keys, ", "))
}

func readExistingKV(path string) map[string]string {
	out := map[string]string{}
	data, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return out
}

func writeKVAnswers(path string, fields []scenario.AnswerField, values map[string]string) error {
	var b strings.Builder
	written := map[string]bool{}
	for _, f := range fields {
		if f.Type == "file_sha256" {
			continue
		}
		if val, ok := values[f.Key]; ok && val != "" {
			fmt.Fprintf(&b, "%s=%s\n", f.Key, val)
			written[f.Key] = true
		}
	}
	for k, v := range values {
		if !written[k] && v != "" {
			fmt.Fprintf(&b, "%s=%s\n", k, v)
		}
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

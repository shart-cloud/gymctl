package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"gymctl/internal/checks"
	"gymctl/internal/environment"
	"gymctl/internal/pet"
	"gymctl/internal/scenario"
	"gymctl/internal/ttyfx"
)

type checkOptions struct {
	verbose   bool
	noCleanup bool
	spec      string
	// via is the command the learner ran when it was not `gymctl check`
	// itself: `gymctl grade` records the answers and then runs this check.
	via string
}

// command is what the learner typed to get this check, for advice lines.
func (o *checkOptions) command() string {
	if o.via != "" {
		return "gymctl " + o.via
	}
	return "gymctl check"
}

// errNothingToGrade ends a check that found no learner answers or work. The
// command still exits non-zero, since the exercise is not solved.
var errNothingToGrade = errors.New("nothing to grade yet")

// errCouldNotGrade ends a check in which nothing was wrong except a grader
// that could not run. The exit is non-zero because the exercise is not shown
// to be solved, but no failed attempt is recorded.
var errCouldNotGrade = errors.New("could not grade: a grader failed to run")

// printCheckResult writes one result line. A failed check always shows its
// reason, and never the command that produced it; --verbose adds the reason
// of a passed check and, indented below, that command and everything it
// printed. A check that failed for a reason an earlier check already gave is
// shown as blocked by that check, so one unmet precondition is explained
// once. An answer whose grader could not run is marked as a harness problem,
// not as a wrong answer.
func printCheckResult(w io.Writer, result checks.Result, verbose bool) {
	switch {
	case result.Ungraded:
		fmt.Fprintf(w, "%s %s%s\n", ColorWarning.Sprintf("[%s]", IconWarning), result.Name, ColorDim.Sprintf(" - %s", result.Message))
		if result.Stderr != "" && !verbose {
			ColorDim.Fprintf(w, "      grader stderr: %s\n", result.Stderr)
		}
	case result.BlockedBy != "" && !result.Passed:
		fmt.Fprintln(w, FormatCheckResult(result.Name, false, fmt.Sprintf("blocked by the same problem as %q", result.BlockedBy)))
	default:
		message := ""
		if verbose || !result.Passed {
			message = result.Message
		}
		fmt.Fprintln(w, FormatCheckResult(result.Name, result.Passed, message))
	}
	if !verbose || result.Detail == "" {
		return
	}
	for line := range strings.SplitSeq(result.Detail, "\n") {
		ColorDim.Fprintf(w, "      %s\n", line)
	}
}

// answerSource says which answers a check graded and where they came from.
// `gymctl check` reads the saved answer file only, so an ANSWER_<KEY>
// variable that holds something else is named in unused: the learner has
// corrected an answer in the environment that this check did not see.
type answerSource struct {
	File   string   `json:"file"`
	Unused []string `json:"unusedAnswerEnv,omitempty"`
}

func checkAnswerSource(exercise *scenario.Exercise) *answerSource {
	if exercise.Spec.Answers == nil || len(exercise.Spec.Answers.Fields) == 0 {
		return nil
	}
	workDir, err := resolveWorkDir(exercise.Metadata.Name)
	if err != nil {
		return nil
	}
	src := &answerSource{File: resolveAnswerPath(exercise, workDir)}
	saved := readAnswerValues(src.File, exercise.Spec.Answers.Format)
	for _, f := range exercise.Spec.Answers.Fields {
		if !f.TakesInput() {
			continue
		}
		raw, set := os.LookupEnv(f.EnvVar())
		if !set {
			continue
		}
		value, err := f.NormalizeAnswer(raw)
		if err != nil || value != strings.TrimSpace(saved[f.Key]) {
			src.Unused = append(src.Unused, f.EnvVar())
		}
	}
	return src
}

// print tells the learner what was graded, before the results.
func (a *answerSource) print(w io.Writer) {
	if a == nil {
		return
	}
	ColorDim.Fprintf(w, "Grading the answers saved in %s\n", a.File)
	if len(a.Unused) > 0 {
		ColorWarning.Fprintf(w, "%s %s set to something else, and `gymctl check` does not read ANSWER_* variables.\n", strings.Join(a.Unused, ", "), isAre(len(a.Unused)))
		ColorWarning.Fprintln(w, "Run `gymctl grade` to record and grade the values in your environment.")
	}
}

func isAre(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}

// reportExamDeferral is what a check prints for a strict exam question: the
// work is saved and nothing is graded until the exam is submitted.
func reportExamDeferral(w io.Writer, exercise, note string) error {
	if isJSONOutput() {
		return writeJSON(w, map[string]any{
			"exercise":           exercise,
			"gradedAtExamSubmit": true,
			"note":               note,
		})
	}
	ColorInfo.Fprintln(w, note)
	return nil
}

func newCheckCmd() *cobra.Command {
	return newCheckCmdWith(&checkOptions{})
}

// newCheckCmdWith builds the check command around opts, which `gymctl grade`
// fills in itself.
func newCheckCmdWith(opts *checkOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "check [exercise-name]",
		Short: "Check if the current exercise is solved",
		Args:  cobra.RangeArgs(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			defer RecoverFromPanic(cmd)

			if opts.spec != "" && len(args) > 0 {
				return fmt.Errorf("cannot use exercise name argument with --spec")
			}

			var exercise *scenario.Exercise
			exerciseDir := ""
			if opts.spec != "" {
				loaded, err := scenario.LoadExerciseFile(opts.spec)
				if err != nil {
					return err
				}
				exercise = loaded
				exerciseDir = filepath.Dir(opts.spec)
			} else {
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
				exercise = entry.Exercise
				exerciseDir = entry.Dir
				if err := usePracticeProgress(cmd, exercise.Metadata.Name); err != nil {
					return err
				}
			}

			// A strict exam shows no verdict before submission, by any route:
			// `gymctl check`, `gymctl grade` and --spec all end here.
			if note, err := strictExamCheck(exercise.Metadata.Name); err != nil {
				return err
			} else if note != "" {
				return reportExamDeferral(cmd.OutOrStdout(), exercise.Metadata.Name, note)
			}

			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			var source *answerSource
			if opts.via == "" && opts.spec == "" {
				// `gymctl grade` has just said which answers it recorded.
				source = checkAnswerSource(exercise)
			}
			if !isJSONOutput() {
				ColorInfo.Fprintf(cmd.OutOrStdout(), "🔍 Checking: %s\n", exercise.Metadata.Name)
				source.print(cmd.OutOrStdout())
				if exercise.Spec.Environment.Kubernetes != nil && environment.IsBareNodeKubernetes(exercise.Spec.Environment.Kubernetes) {
					ColorDim.Fprintln(cmd.OutOrStdout(), "  bare-node mode: nodeExec checks can run before kubeadm bootstrap completes")
				}
				fmt.Fprintln(cmd.OutOrStdout())
				ttyfx.EmitProgressStart(cmd.OutOrStdout())
			}

			report, err := evaluateExercise(ctx, exercise, exerciseDir)
			if err != nil {
				return err
			}
			completion, err := finishCheck(exercise, report, 0, nil)
			if err != nil {
				return err
			}
			results, mcqResults := report.Results[:report.PracticalCount], report.Results[report.PracticalCount:]
			passedCount, totalCount := report.PassedCount, len(report.Results)
			allPassed, failedNames := report.AllPassed(), report.FailedNames
			score, debrief := completion.score, completion.debrief

			if isJSONOutput() {
				type checkResultJSON struct {
					Name    string `json:"name"`
					Passed  bool   `json:"passed"`
					Message string `json:"message"`
					// BlockedBy names the earlier check that failed for the same reason.
					BlockedBy string `json:"blockedBy,omitempty"`
					// Ungraded marks an answer whose grader could not run.
					Ungraded bool `json:"ungraded,omitempty"`
				}
				type mcqResultJSON struct {
					ID      string `json:"id"`
					Passed  bool   `json:"passed"`
					Message string `json:"message,omitempty"`
				}
				type checkResponseJSON struct {
					FocusNote       string            `json:"focusNote,omitempty"`
					NothingToGrade  bool              `json:"nothingToGrade,omitempty"`
					CouldNotGrade   bool              `json:"couldNotGrade,omitempty"`
					Answers         *answerSource     `json:"answers,omitempty"`
					Exercise        string            `json:"exercise"`
					AllPassed       bool              `json:"allPassed"`
					PassedCount     int               `json:"passedCount"`
					TotalCount      int               `json:"totalCount"`
					Score           int               `json:"score"`
					PointsAvailable int               `json:"pointsAvailable"`
					Checks          []checkResultJSON `json:"checks"`
					Debrief         *exerciseDebrief  `json:"debrief,omitempty"`
					MCQs            []mcqResultJSON   `json:"mcqs,omitempty"`
				}

				jsonChecks := make([]checkResultJSON, 0, len(results))
				for _, result := range results {
					jsonChecks = append(jsonChecks, checkResultJSON{
						Name:      result.Name,
						Passed:    result.Passed,
						Message:   result.Message,
						BlockedBy: result.BlockedBy,
						Ungraded:  result.Ungraded,
					})
				}

				jsonMCQs := make([]mcqResultJSON, 0, len(mcqResults))
				for _, result := range mcqResults {
					jsonMCQs = append(jsonMCQs, mcqResultJSON{
						ID:      result.Name,
						Passed:  result.Passed,
						Message: result.Message,
					})
				}

				response := checkResponseJSON{
					FocusNote:       completion.focusNote,
					NothingToGrade:  completion.nothingToGrade,
					CouldNotGrade:   completion.couldNotGrade,
					Answers:         source,
					Exercise:        exercise.Metadata.Name,
					AllPassed:       allPassed,
					PassedCount:     passedCount,
					TotalCount:      totalCount,
					Score:           score,
					Debrief:         debrief,
					PointsAvailable: defaultPoints(exercise.Spec.Points),
					Checks:          jsonChecks,
					MCQs:            jsonMCQs,
				}
				if err := writeJSON(cmd.OutOrStdout(), response); err != nil {
					return err
				}
				if completion.nothingToGrade {
					return errNothingToGrade
				}
				if completion.couldNotGrade {
					return errCouldNotGrade
				}
				if !allPassed {
					return fmt.Errorf("checks failed")
				}
				return nil
			}

			progressBar := ProgressBar(passedCount, totalCount, 20)
			fmt.Fprintln(cmd.OutOrStdout(), progressBar)
			fmt.Fprintln(cmd.OutOrStdout())

			if len(results) > 0 {
				if len(mcqResults) > 0 {
					ColorInfo.Fprintln(cmd.OutOrStdout(), "Practical Checks")
				}
				for _, result := range results {
					printCheckResult(cmd.OutOrStdout(), result, opts.verbose)
				}
			}

			if len(mcqResults) > 0 {
				if len(results) > 0 {
					fmt.Fprintln(cmd.OutOrStdout())
				}
				ColorInfo.Fprintln(cmd.OutOrStdout(), "Multiple Choice")
				for _, result := range mcqResults {
					printCheckResult(cmd.OutOrStdout(), result, opts.verbose)
				}
			}

			fmt.Fprintln(cmd.OutOrStdout())

			if allPassed {
				out := cmd.OutOrStdout()
				if completion.exam {
					ColorSuccess.Fprintln(out, "Checks passed. Submit the exam to record your result.")
					return nil
				}
				ttyfx.EmitHook(out, true, "gymctl check", fmt.Sprintf("PASS %d/%d · %s", passedCount, totalCount, exercise.Metadata.Name))
				ttyfx.PlayVerdict(out, ttyfx.Verdict{
					Passed:      true,
					Title:       "CHECK PASS",
					Subtitle:    fmt.Sprintf("%d/%d checks · %s", passedCount, totalCount, exercise.Metadata.Name),
					Detail:      "clean sweep — exercise complete",
					PassedCount: passedCount,
					TotalCount:  totalCount,
				})
				pet.RenderCLI(cmd.OutOrStdout(), exercise.Spec.JerryDialog, "onComplete", exercise.Metadata.Name)
				fmt.Fprintln(cmd.OutOrStdout())
				ColorSuccess.Fprintln(cmd.OutOrStdout(), "🎉 Exercise complete! Well done!")
				printSuccessMessage(cmd.OutOrStdout(), exercise.Spec.SuccessMessage)
				fmt.Fprint(out, debrief.text())

				// Run cleanup hook if not disabled
				if !opts.noCleanup {
					cleanupConfig := &CleanupConfig{
						AutoClean:       false, // Prompt by default
						SkipClean:       false,
						CleanImages:     true,
						CleanContainers: true,
						CleanVolumes:    true,
						Exercise:        exercise.Metadata.Name,
					}
					_ = CleanupHook(cmd, exercise, cleanupConfig) // reports its own failures
				}

				return nil
			}

			out := cmd.OutOrStdout()
			if completion.nothingToGrade {
				// An unanswered question is not a wrong answer: no verdict, no
				// failed attempt.
				ColorInfo.Fprintln(out, nothingToGradeNote)
				if exercise.Spec.Answers != nil && len(exercise.Spec.Answers.Fields) > 0 {
					ColorDim.Fprintln(out, "Answer with ANSWER_<KEY> variables and `gymctl grade`, or `gymctl grade --form`.")
				}
				return errNothingToGrade
			}
			if completion.couldNotGrade {
				// A grader that cannot run says nothing about the answer: no
				// failure verdict, no failed attempt.
				ColorWarning.Fprintln(out, couldNotGradeNote)
				if !opts.verbose {
					ColorDim.Fprintf(out, "Run `%s --verbose` for the grader's command and everything it printed.\n", opts.command())
				}
				return errCouldNotGrade
			}
			if completion.focusNote != "" {
				fmt.Fprintln(out, completion.focusNote)
			}
			detail := "use " + opts.command() + " --verbose for details"
			if len(failedNames) > 0 {
				detail = "next: " + strings.Join(failedNames, ", ")
			}
			ttyfx.EmitHook(out, false, "gymctl check", fmt.Sprintf("FAIL %d/%d · %s", passedCount, totalCount, exercise.Metadata.Name))
			ttyfx.PlayVerdict(out, ttyfx.Verdict{
				Passed:      false,
				Title:       "NOT YET",
				Subtitle:    fmt.Sprintf("%d/%d checks · %s", passedCount, totalCount, exercise.Metadata.Name),
				Detail:      detail,
				PassedCount: passedCount,
				TotalCount:  totalCount,
			})
			pet.RenderCLI(cmd.OutOrStdout(), exercise.Spec.JerryDialog, "onCheckFail", exercise.Metadata.Name)
			fmt.Fprintln(cmd.OutOrStdout())
			ColorWarning.Fprintf(cmd.OutOrStdout(), "⚠ Exercise not complete. %d/%d checks passed.\n", passedCount, totalCount)
			if len(mcqResults) > 0 {
				ColorDim.Fprintln(cmd.OutOrStdout(), "Use `gymctl quiz` to answer multiple-choice questions.")
			}
			if !opts.verbose {
				ColorDim.Fprintf(cmd.OutOrStdout(), "Each failed check shows its reason above. Run `%s --verbose` for the commands behind the checks and everything they printed.\n", opts.command())
			}
			return fmt.Errorf("checks failed")
		},
	}

	cmd.Flags().BoolVar(&opts.verbose, "verbose", false, "Show check details")
	cmd.Flags().BoolVar(&opts.noCleanup, "no-cleanup", false, "Skip cleanup after successful check")
	cmd.Flags().StringVar(&opts.spec, "spec", "", "Path to an exercise spec file")

	return cmd
}

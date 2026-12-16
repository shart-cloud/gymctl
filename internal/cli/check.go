package cli

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"gymctl/internal/environment"
	"gymctl/internal/pet"
	"gymctl/internal/scenario"
	"gymctl/internal/ttyfx"
)

type checkOptions struct {
	verbose   bool
	noCleanup bool
	spec      string
}

func newCheckCmd() *cobra.Command {
	opts := &checkOptions{}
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

			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			if !isJSONOutput() {
				ColorInfo.Fprintf(cmd.OutOrStdout(), "🔍 Checking: %s\n", exercise.Metadata.Name)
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
				}
				type mcqResultJSON struct {
					ID      string `json:"id"`
					Passed  bool   `json:"passed"`
					Message string `json:"message,omitempty"`
				}
				type checkResponseJSON struct {
					FocusNote       string            `json:"focusNote,omitempty"`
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
						Name:    result.Name,
						Passed:  result.Passed,
						Message: result.Message,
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
					checkLine := FormatCheckResult(result.Name, result.Passed, "")
					if opts.verbose && result.Message != "" {
						checkLine = FormatCheckResult(result.Name, result.Passed, result.Message)
					}
					fmt.Fprintln(cmd.OutOrStdout(), checkLine)
				}
			}

			if len(mcqResults) > 0 {
				if len(results) > 0 {
					fmt.Fprintln(cmd.OutOrStdout())
				}
				ColorInfo.Fprintln(cmd.OutOrStdout(), "Multiple Choice")
				for _, result := range mcqResults {
					checkLine := FormatCheckResult(result.Name, result.Passed, "")
					if opts.verbose && result.Message != "" {
						checkLine = FormatCheckResult(result.Name, result.Passed, result.Message)
					}
					fmt.Fprintln(cmd.OutOrStdout(), checkLine)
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
			if completion.focusNote != "" {
				fmt.Fprintln(out, completion.focusNote)
			}
			detail := "use gymctl check --verbose for details"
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
				ColorDim.Fprintln(cmd.OutOrStdout(), "Use --verbose flag for detailed error messages.")
			}
			return fmt.Errorf("checks failed")
		},
	}

	cmd.Flags().BoolVar(&opts.verbose, "verbose", false, "Show check details")
	cmd.Flags().BoolVar(&opts.noCleanup, "no-cleanup", false, "Skip cleanup after successful check")
	cmd.Flags().StringVar(&opts.spec, "spec", "", "Path to an exercise spec file")

	return cmd
}

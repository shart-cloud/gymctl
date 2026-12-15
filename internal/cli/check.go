package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"gymctl/internal/checks"
	"gymctl/internal/environment"
	"gymctl/internal/pet"
	"gymctl/internal/progress"
	"gymctl/internal/questions"
	"gymctl/internal/scenario"
	"gymctl/internal/telemetry"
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
			if err := configureExerciseKubeconfigEnv(ctx, exercise); err != nil {
				return err
			}
			if err := exportCheckEnv(exercise, exerciseDir); err != nil {
				return err
			}

			workDir := ""
			switch exercise.Spec.Environment.Type {
			case "docker":
				resolved, err := resolveWorkDir(exercise.Metadata.Name)
				if err != nil {
					return err
				}
				workDir = resolved
			case "local":
				workDir = exerciseDir
			}
			if !isJSONOutput() {
				ColorInfo.Fprintf(cmd.OutOrStdout(), "🔍 Checking: %s\n", exercise.Metadata.Name)
				if exercise.Spec.Environment.Kubernetes != nil && environment.IsBareNodeKubernetes(exercise.Spec.Environment.Kubernetes) {
					ColorDim.Fprintln(cmd.OutOrStdout(), "  bare-node mode: nodeExec checks can run before kubeadm bootstrap completes")
				}
				fmt.Fprintln(cmd.OutOrStdout())
				ttyfx.EmitProgressStart(cmd.OutOrStdout())
			}

			var results []checks.Result
			allPassed := true
			if exercise.Spec.Answers != nil && len(exercise.Spec.Answers.Fields) > 0 {
				gymWorkDir, err := resolveWorkDir(exercise.Metadata.Name)
				if err != nil {
					return err
				}
				keyPath := resolveExerciseAnswerKey(exercise, exerciseDir)
				ansResults, ansPassed := checks.RunAnswerChecks(exercise, gymWorkDir, keyPath)
				results = append(results, ansResults...)
				allPassed = allPassed && ansPassed
			}
			if len(exercise.Spec.Checks) > 0 {
				checkResults, checksPassed := checks.RunExerciseChecks(ctx, exercise, workDir)
				results = append(results, checkResults...)
				allPassed = allPassed && checksPassed
			}

			var mcqResults []checks.MCQResult
			checksFile, _, err := scenario.LoadChecksFileIfExists(exerciseDir)
			if err != nil {
				return err
			}
			if checksFile != nil && len(checksFile.MCQs) > 0 {
				labPath := filepath.Join(exerciseDir, "lab.md")
				if _, err := os.Stat(labPath); err == nil {
					var mcqAllPassed bool
					mcqResults, mcqAllPassed, err = checks.RunMCQChecks(checksFile, labPath)
					if err != nil {
						return err
					}
					allPassed = allPassed && mcqAllPassed
				} else if !os.IsNotExist(err) {
					return fmt.Errorf("stat lab markdown: %w", err)
				}
			}

			passedCount := 0
			var failedNames []string
			for _, result := range results {
				if result.Passed {
					passedCount++
				} else {
					failedNames = append(failedNames, result.Name)
				}
			}
			for _, result := range mcqResults {
				if result.Passed {
					passedCount++
				} else {
					failedNames = append(failedNames, result.ID)
				}
			}
			totalCount := len(results) + len(mcqResults)

			if allPassed {
				recordExerciseTelemetry(exercise, telemetry.EventCheckPass, nil, "", 0, 0)
			} else if totalCount > 0 {
				recordExerciseTelemetry(exercise, telemetry.EventCheckFail, failedNames, "", 0, 0)
			}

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
					Exercise        string            `json:"exercise"`
					AllPassed       bool              `json:"allPassed"`
					PassedCount     int               `json:"passedCount"`
					TotalCount      int               `json:"totalCount"`
					Score           int               `json:"score"`
					PointsAvailable int               `json:"pointsAvailable"`
					Checks          []checkResultJSON `json:"checks"`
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
						ID:      result.ID,
						Passed:  result.Passed,
						Message: result.Message,
					})
				}

				score := 0
				if allPassed {
					if err := markCompleted(exercise, passedCount, totalCount); err != nil {
						return err
					}
					resolvedProgressPath, err := resolveProgressFile()
					if err != nil {
						return err
					}
					progressData, err := progress.Load(resolvedProgressPath)
					if err != nil {
						return err
					}
					score = progressData.Exercises[exercise.Metadata.Name].Score
				}

				response := checkResponseJSON{
					Exercise:        exercise.Metadata.Name,
					AllPassed:       allPassed,
					PassedCount:     passedCount,
					TotalCount:      totalCount,
					Score:           score,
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
					checkLine := FormatCheckResult(result.ID, result.Passed, "")
					if opts.verbose && result.Message != "" {
						checkLine = FormatCheckResult(result.ID, result.Passed, result.Message)
					}
					fmt.Fprintln(cmd.OutOrStdout(), checkLine)
				}
			}

			fmt.Fprintln(cmd.OutOrStdout())

			if allPassed {
				out := cmd.OutOrStdout()
				ttyfx.EmitHook(out, true, "gymctl check", fmt.Sprintf("PASS %d/%d · %s", passedCount, totalCount, exercise.Metadata.Name))
				ttyfx.PlayVerdict(out, ttyfx.Verdict{
					Passed:      true,
					Title:       "CHECK PASS",
					Subtitle:    fmt.Sprintf("%d/%d checks · %s", passedCount, totalCount, exercise.Metadata.Name),
					Detail:      "clean sweep — exercise complete",
					PassedCount: passedCount,
					TotalCount:  totalCount,
				})
				if err := markCompleted(exercise, passedCount, totalCount); err != nil {
					return err
				}
				pet.RenderCLI(cmd.OutOrStdout(), exercise.Spec.JerryDialog, "onComplete", exercise.Metadata.Name)
				fmt.Fprintln(cmd.OutOrStdout())
				ColorSuccess.Fprintln(cmd.OutOrStdout(), "🎉 Exercise complete! Well done!")
				printSuccessMessage(cmd.OutOrStdout(), exercise.Spec.SuccessMessage)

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

func markCompleted(exercise *scenario.Exercise, passedCount, totalCount int) error {
	path, err := resolveProgressFile()
	if err != nil {
		return err
	}

	progressFile, err := progress.Load(path)
	if err != nil {
		return err
	}

	entry := progressFile.Exercises[exercise.Metadata.Name]
	if entry.Status == "completed" {
		return nil
	}
	now := time.Now().UTC()
	entry.Status = "completed"
	entry.CompletedAt = now.Format(time.RFC3339Nano)
	baseScore := defaultPoints(exercise.Spec.Points)
	penalty := 0
	for i := 0; i < entry.HintsUsed && i < len(exercise.Spec.Hints); i++ {
		penalty += exercise.Spec.Hints[i].Cost
	}
	if penalty > baseScore {
		penalty = baseScore
	}
	entry.Score = baseScore - penalty
	var durationSec int64
	if entry.StartedAt != "" {
		if t, err := time.Parse(time.RFC3339, entry.StartedAt); err == nil {
			d := now.Sub(t).Round(time.Second)
			entry.TimeSpent = formatDuration(d)
			durationSec = int64(d.Seconds())
		}
	}
	progressFile.Exercises[exercise.Metadata.Name] = entry

	var seed int64
	if st, err := loadAttemptState(exercise.Metadata.Name); err == nil && st != nil {
		seed = st.Seed
	}
	coachTier := 0
	if gymDir, err := resolveGymDir(); err == nil {
		if ts, err := questions.LoadTutorState(gymDir); err == nil {
			coachTier = ts.CoachTiers[exercise.Metadata.Name]
		}
	}

	targetSec := int64(estimatedMinutes(exercise.Spec.EstimatedTime)) * 60
	progress.RecordAttempt(progressFile, progress.AttemptRecord{
		Exercise:        exercise.Metadata.Name,
		Seed:            seed,
		StartedAt:       entry.StartedAt,
		CompletedAt:     entry.CompletedAt,
		DurationSeconds: durationSec,
		HintsUsed:       entry.HintsUsed,
		CoachTierUsed:   coachTier,
		Passed:          true,
		ChecksPassed:    passedCount,
		ChecksTotal:     totalCount,
	}, targetSec)

	return progress.Save(path, progressFile)
}

package cli

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"gymctl/internal/environment"
	"gymctl/internal/pet"
	"gymctl/internal/progress"
	"gymctl/internal/questions"
	"gymctl/internal/scenario"
	"gymctl/internal/ui"
)

type startOptions struct {
	noCluster bool
	provider  string
	emitCD    bool
	seed      int64
}

func newStartCmd() *cobra.Command {
	opts := &startOptions{}
	cmd := &cobra.Command{
		Use:   "start <exercise-name>",
		Short: "Start an exercise",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			defer RecoverFromPanic(cmd)

			// Exam questions are opened with `gymctl exam goto`; a fresh
			// start would replace a question's exam data mid-exam.
			if err := strictExamLock("starting exercises is"); err != nil {
				return err
			}
			entries, err := loadCatalogEntries()
			if err != nil {
				return HandleCommandError(cmd, err)
			}
			entry, found := scenario.FindByName(entries, args[0])
			if !found {
				return HandleCommandError(cmd, WrapErrorWithHint(
					fmt.Errorf("exercise not found: %s", args[0]),
					"Check the exercise name is correct",
					"gymctl list",
				))
			}

			exercise := entry.Exercise
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}

			switch exercise.Spec.Environment.Type {
			case "kubernetes":
				if exercise.Spec.Environment.Kubernetes == nil {
					return fmt.Errorf("missing kubernetes environment config")
				}

				k8s := withProviderOverride(exercise.Spec.Environment.Kubernetes, opts.provider)
				createCluster := shouldCreateCluster(k8s, opts.noCluster)
				provider, state, err := resolveKubernetesProviderAndState(exercise.Metadata.Name, k8s)
				if err != nil {
					return err
				}

				ensureSpec := k8s
				if !createCluster {
					ensureSpec = withCreateCluster(k8s, false)
				}
				namespace := k8s.Namespace
				if namespace == "" {
					namespace = "default"
				}

				if createCluster {
					if provider.Name() == environment.KubernetesProviderVagrant {
						// Vagrant streams its own output; skip the spinner to avoid
						// interleaved terminal writes. Vagrant up can take 5-15 minutes
						// on Windows/macOS so live output is important.
						fmt.Fprintln(cmd.OutOrStdout(), "Starting Vagrant VMs with VirtualBox (this may take several minutes)...")
						err = provider.Ensure(ctx, entry.Dir, ensureSpec, state)
					} else {
						err = WithSpinner("Preparing kubernetes environment (this may take a minute)", func() error {
							return provider.Ensure(ctx, entry.Dir, ensureSpec, state)
						})
					}
				} else {
					err = provider.Ensure(ctx, entry.Dir, ensureSpec, state)
				}
				if err != nil {
					return err
				}

				if err := environment.SaveExerciseState(state); err != nil {
					return err
				}

				if !environment.IsBareNodeKubernetes(k8s) {
					kubeconfigPath, err := provider.ExportKubeconfig(ctx, state, "")
					if err != nil {
						return err
					}
					if err := environment.SaveExerciseState(state); err != nil {
						return err
					}
					_ = os.Setenv("KUBECONFIG", kubeconfigPath)
				}

				if environment.IsBareNodeKubernetes(k8s) {
					ColorInfo.Fprintln(cmd.OutOrStdout(), "Vagrant bare-node mode: skipping manifest apply and wait conditions until cluster bootstrap is done.")
				}

				manifests := environment.ResolveManifestPaths(entry.Dir, k8s.SetupManifests)
				if len(manifests) > 0 && !environment.IsBareNodeKubernetes(k8s) {
					err = WithSpinner("Applying setup manifests", func() error {
						return environment.ApplyManifests(ctx, namespace, manifests)
					})
					if err != nil {
						return err
					}
				}

				if !environment.IsBareNodeKubernetes(k8s) {
					for _, wait := range k8s.WaitFor {
						err = WithSpinner(fmt.Sprintf("Waiting for %s", wait.Resource), func() error {
							return environment.WaitForCondition(ctx, namespace, wait.Resource, wait.Condition, wait.Timeout)
						})
						if err != nil {
							return err
						}
					}
				}

				if len(exercise.Spec.Environment.CustomSetup) > 0 {
					err = WithSpinner("Running custom setup steps", func() error {
						return environment.RunCustomSetup(ctx, entry.Dir, exercise, exercise.Spec.Environment.CustomSetup)
					})
					if err != nil {
						return err
					}
				}
			case "docker":
				if exercise.Spec.Environment.Docker == nil {
					return fmt.Errorf("missing docker environment config")
				}
				workDir, err := resolveWorkDir(exercise.Metadata.Name)
				if err != nil {
					return err
				}
				manager := environment.DockerManager{WorkDir: workDir, ExerciseName: exercise.Metadata.Name}
				err = WithSpinner("Setting up docker environment", func() error {
					return manager.Setup(ctx, entry.Dir, *exercise.Spec.Environment.Docker)
				})
				if err != nil {
					return err
				}
			case "local":
				// Tools are expected on PATH; artifacts are copied into the
				// drill workspace below, after the attempt is recorded.
			default:
				return fmt.Errorf("unsupported environment type: %s", exercise.Spec.Environment.Type)
			}

			showBrief, description := startBriefPlan(exercise, ui.MarkdownWidth(cmd.OutOrStdout(), 88) > 0)
			if showBrief {
				ui.RenderBrief(cmd.OutOrStdout(), exercise.Spec.Brief, exercise.Metadata.DisplayTitle(), exercise.Spec.Description)
				fmt.Fprintln(cmd.OutOrStdout())
			}
			pet.RenderCLI(cmd.OutOrStdout(), exercise.Spec.JerryDialog, "onStart", exercise.Metadata.Name)
			fmt.Fprintln(cmd.OutOrStdout())
			printExerciseIntro(cmd, exercise, description)

			fresh, err := markStarted(exercise)
			if err != nil {
				return err
			}

			if err := writeCurrentExercise(exercise.Metadata.Name); err != nil {
				return err
			}

			if err := rememberCurrentTasksDirs(); err != nil {
				return err
			}

			// Resolve work directory based on environment type.
			workDir := ""
			switch exercise.Spec.Environment.Type {
			case "local":
				wsOpts := localWorkspaceOptions{
					Entries: entries,
					Fresh:   fresh,
					Seed:    opts.seed,
					OnNotice: func(msg string) {
						ColorWarning.Fprintf(cmd.OutOrStdout(), "⚠ %s\n", msg)
					},
				}
				if exercise.Spec.Generator != nil && (fresh || opts.seed > 0) {
					err = WithSpinner("Generating fresh drill artifacts", func() error {
						var genErr error
						workDir, genErr = prepareLocalWorkspaceWithOptions(ctx, exercise, entry.Dir, wsOpts)
						return genErr
					})
				} else {
					workDir, err = prepareLocalWorkspaceWithOptions(ctx, exercise, entry.Dir, wsOpts)
				}
				if err != nil {
					return err
				}
			default:
				resolved, err := resolveWorkDir(exercise.Metadata.Name)
				if err != nil {
					return err
				}
				workDir = resolved
				if err := os.MkdirAll(workDir, 0o755); err != nil {
					return fmt.Errorf("create work directory: %w", err)
				}
			}

			printWorkspaceFooter(cmd, exercise, workDir)

			if opts.emitCD {
				fmt.Fprintf(cmd.OutOrStdout(), "__gymctl_cd:%s\n", workDir)
			}

			return enterWorkspace(ctx, exercise, workDir)
		},
	}

	cmd.Flags().BoolVar(&opts.noCluster, "no-cluster", false, "Skip kubernetes cluster creation")
	cmd.Flags().StringVar(&opts.provider, "provider", "", "Override kubernetes backend provider (kind or vagrant)")
	cmd.Flags().Int64Var(&opts.seed, "seed", 0, "Seed for procedural scenario generation (forces a fresh workspace)")
	cmd.Flags().BoolVar(&opts.emitCD, "emit-cd", false, "Emit __gymctl_cd directive for shell wrapper")
	_ = cmd.Flags().MarkHidden("emit-cd")

	return cmd
}

// startBriefPlan decides how start shows the exercise text so it appears
// exactly once. The brief card and the intro both carry the description unless
// the brief has its own. On a terminal the card renders it as Markdown and the
// intro drops it; without one (a pipe, a log, NO_COLOR) the card could only
// re-wrap the same text, so the card is skipped and the intro prints the
// description as written. A brief with its own description is always shown
// alongside the full description, since the two differ.
func startBriefPlan(exercise *scenario.Exercise, interactive bool) (showBrief bool, introDescription string) {
	description := exercise.Spec.Description
	brief := exercise.Spec.Brief
	if brief != nil && brief.Description != "" && brief.Description != description {
		return true, description
	}
	if interactive {
		return true, ""
	}
	return false, description
}

func printExerciseIntro(cmd *cobra.Command, exercise *scenario.Exercise, description string) {
	out := cmd.OutOrStdout()

	// Print title with color
	fmt.Fprintln(out, "")
	ColorHeader.Fprintln(out, exercise.Metadata.Title)
	ColorDim.Fprintln(out, strings.Repeat("═", len(exercise.Metadata.Title)))

	// Print metadata
	ColorInfo.Fprintf(out, "📚 Difficulty: ")
	fmt.Fprintln(out, DifficultyBadge(exercise.Spec.Difficulty))
	if exercise.Spec.EstimatedTime != "" {
		ColorInfo.Fprint(out, "⏱  Estimated Time: ")
		ColorTime.Fprintln(out, exercise.Spec.EstimatedTime)
	}

	if description != "" {
		fmt.Fprintln(out, "")
		ui.PrintMarkdown(out, description)
	}

	if len(exercise.Spec.LearningOutcomes) > 0 {
		fmt.Fprintln(out, "")
		ColorBold.Fprintln(out, "📝 Learning Objectives:")
		for _, item := range exercise.Spec.LearningOutcomes {
			fmt.Fprintf(out, "  • %s\n", item)
		}
	}
	fmt.Fprintln(out, "")
}

// markStarted records the start of an attempt and reports whether it is a
// fresh attempt (as opposed to resuming an in-progress or stopped one).
func markStarted(exercise *scenario.Exercise) (bool, error) {
	path, err := resolveProgressFile()
	if err != nil {
		return false, err
	}

	unlock, err := progress.Lock(path)
	if err != nil {
		return false, err
	}
	defer unlock()
	progressFile, err := progress.Load(path)
	if err != nil {
		return false, err
	}

	entry := progressFile.Exercises[exercise.Metadata.Name]
	fresh := entry.Status == "" || entry.Status == "not_started" || entry.Status == "completed"
	if fresh {
		entry.StartedAt = time.Now().UTC().Format(time.RFC3339)
		entry.HintsUsed = 0
		entry.Resets = 0
		clearFailedChecks(exercise.Metadata.Name)
		if gymDir, err := resolveGymDir(); err == nil {
			_ = questions.UpdateTutorState(gymDir, func(ts *questions.TutorStateFile) error {
				delete(ts.CoachTiers, exercise.Metadata.Name)
				return nil
			})
		}
	}
	entry.Status = "in_progress"
	progressFile.Exercises[exercise.Metadata.Name] = entry

	return fresh, progress.Save(path, progressFile)
}

// printWorkspaceFooter tells the user where to work and how to get back to
// the question, adapting to whether the shell integration is active.
func printWorkspaceFooter(cmd *cobra.Command, exercise *scenario.Exercise, workDir string) {
	out := cmd.OutOrStdout()
	fmt.Fprintln(out)
	fmt.Fprintf(out, "Workspace: %s\n", workDir)
	if exercise.Spec.Environment.Type == "local" {
		wsEnv := localWorkspaceEnv(exercise)
		if seed := wsEnv["GYM_SEED"]; seed != "" {
			fmt.Fprintf(out, "Seed:      %s  (reproduce with: gymctl start %s --seed %s)\n", seed, exercise.Metadata.Name, seed)
		}
		if pcap := wsEnv["CAPTURE_FILE"]; pcap != "" {
			fmt.Fprintf(out, "$CAPTURE_FILE / $PCAP: %s\n", pcap)
		} else if pcap := wsEnv["PCAP"]; pcap != "" {
			fmt.Fprintf(out, "$PCAP:     %s\n", pcap)
		}
		if keylog := wsEnv["KEYLOG_FILE"]; keylog != "" {
			fmt.Fprintf(out, "$KEYLOG_FILE:          %s\n", keylog)
		}
		if exercise.Spec.Answers != nil && len(exercise.Spec.Answers.Fields) > 0 {
			ColorDim.Fprintln(out, "Answer with ANSWER_<KEY> variables and `gymctl grade`, or `gymctl grade --form` (see `gymctl q`).")
		}
		ColorDim.Fprintln(out, "Lost the question? `gymctl q` or `cat QUESTION.md`.")
	}
	// The command to enter the workspace is printed every time, on a terminal
	// and in a pipe. The shell integration only moves the shell that ran this
	// command, and only when gymctl was called through its shell function, so
	// a script, another terminal or a tool that starts a new shell per command
	// still needs the line.
	fmt.Fprintln(out)
	if shellIntegrationActive() {
		fmt.Fprintln(out, "Shell integration moves this shell there. In any other shell, run:")
	} else {
		fmt.Fprintln(out, "To work there, run:")
	}
	fmt.Fprintf(out, "  %s\n", workspaceEnterCommand(exercise, workDir))
	if !shellIntegrationActive() {
		ColorDim.Fprintln(out, "Tip: add eval \"$(gymctl shell-init)\" to your shell rc to do this automatically.")
	}
	fmt.Fprintln(out)
}

// workspaceEnterCommand is the one line that puts a shell in the workspace
// with the exercise's environment ($CAPTURE_FILE, $GYM_WORKDIR, ...) loaded.
func workspaceEnterCommand(exercise *scenario.Exercise, workDir string) string {
	enter := "cd " + shellQuoteValue(workDir)
	if exercise.Spec.Environment.Type == "local" {
		enter += ` && eval "$(gymctl env)"`
	}
	return enter
}

// enterWorkspace asks the shell integration (if active) to cd into the
// workspace and export the exercise's environment.
func enterWorkspace(ctx context.Context, exercise *scenario.Exercise, workDir string) error {
	if !shellIntegrationActive() {
		return nil
	}
	env, _, err := collectExerciseEnv(ctx, exercise)
	if err != nil {
		env = map[string]string{"GYM_EXERCISE": exercise.Metadata.Name}
	}
	unset := append(append([]string(nil), workspaceEnvKeys...), leftoverAnswerEnv()...)
	return shellDirectives{unset: unset, export: env, cd: workDir}.emit()
}

// leftoverAnswerEnv lists ANSWER_* variables set for an earlier exercise, so a
// new exercise does not inherit answers to fields that share a key.
func leftoverAnswerEnv() []string {
	var keys []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, scenario.AnswerEnvPrefix) {
			keys = append(keys, name)
		}
	}
	sort.Strings(keys)
	return keys
}

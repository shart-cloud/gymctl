package cli

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"gymctl/internal/environment"
	"gymctl/internal/progress"
	"gymctl/internal/scenario"
)

type resetOptions struct {
	noCluster bool
	keepWork  bool
	backup    bool
	seed      int64
}

func newResetCmd() *cobra.Command {
	opts := &resetOptions{}
	cmd := &cobra.Command{
		Use:   "reset [exercise-name]",
		Short: "Reset the current exercise",
		Args:  cobra.RangeArgs(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := ""
			if len(args) == 1 {
				name = args[0]
			} else {
				current, err := loadCurrentExercise()
				if err != nil {
					return fmt.Errorf("no exercise specified and no current exercise set")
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

			// Optionally back up before destroying work
			if opts.backup {
				spinner := NewSpinnerManager()
				spinner.Start(fmt.Sprintf("Backing up %s", exercise.Metadata.Name))
				backupPath, err := createBackup(exercise.Metadata.Name)
				if err != nil {
					spinner.Fail("Backup failed")
					return fmt.Errorf("create backup before reset: %w", err)
				}
				spinner.Success("Backup created")
				ColorInfo.Fprintf(cmd.OutOrStdout(), "  Backup saved: %s\n", backupPath)
			}

			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}

			switch exercise.Spec.Environment.Type {
			case "kubernetes":
				if exercise.Spec.Environment.Kubernetes == nil {
					return fmt.Errorf("missing kubernetes environment config")
				}
				k8s := exercise.Spec.Environment.Kubernetes
				createCluster := shouldCreateCluster(k8s, opts.noCluster)
				provider, state, err := resolveKubernetesProviderAndState(exercise.Metadata.Name, k8s)
				if err != nil {
					return err
				}

				resetSpec := k8s
				if !createCluster {
					resetSpec = withCreateCluster(k8s, false)
				}
				namespace := k8s.Namespace
				if namespace == "" {
					namespace = "default"
				}

				if createCluster {
					if err := provider.Reset(ctx, entry.Dir, resetSpec, state); err != nil {
						return err
					}
				} else {
					if err := provider.Ensure(ctx, entry.Dir, resetSpec, state); err != nil {
						return err
					}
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
					if err := environment.ApplyManifests(ctx, namespace, manifests); err != nil {
						return err
					}
				}

				if !environment.IsBareNodeKubernetes(k8s) {
					for _, wait := range k8s.WaitFor {
						if err := environment.WaitForCondition(ctx, namespace, wait.Resource, wait.Condition, wait.Timeout); err != nil {
							return err
						}
					}
				}

				if len(exercise.Spec.Environment.CustomSetup) > 0 {
					if err := environment.RunCustomSetup(ctx, entry.Dir, exercise, exercise.Spec.Environment.CustomSetup); err != nil {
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
				if err := manager.Teardown(ctx, entry.Dir, *exercise.Spec.Environment.Docker); err != nil {
					return err
				}
				if err := manager.Setup(ctx, entry.Dir, *exercise.Spec.Environment.Docker); err != nil {
					return err
				}
			case "local":
				// The drill workspace is rebuilt below, after the optional wipe.
			default:
				return fmt.Errorf("unsupported environment type: %s", exercise.Spec.Environment.Type)
			}

			if err := markReset(exercise); err != nil {
				return err
			}
			if err := writeCurrentExercise(exercise.Metadata.Name); err != nil {
				return err
			}

			// Handle work directory
			workDir, err := resolveWorkDir(exercise.Metadata.Name)
			// Local drill workspaces are archived, not wiped (see prepareLocalWorkspace).
			if err == nil && !opts.keepWork && exercise.Spec.Environment.Type != "local" {
				// Check if work directory exists
				if _, err := os.Stat(workDir); err == nil {
					// Ask for confirmation
					fmt.Fprintf(cmd.OutOrStdout(), "Reset work directory %s? [y/N]: ", workDir)
					reader := bufio.NewReader(os.Stdin)
					answer, _ := reader.ReadString('\n')
					answer = strings.TrimSpace(strings.ToLower(answer))

					if answer == "y" || answer == "yes" {
						if err := os.RemoveAll(workDir); err != nil {
							fmt.Fprintf(cmd.ErrOrStderr(), "Warning: failed to remove work directory: %v\n", err)
						} else {
							// Recreate empty work directory
							if err := os.MkdirAll(workDir, 0o755); err != nil {
								fmt.Fprintf(cmd.ErrOrStderr(), "Warning: failed to create work directory: %v\n", err)
							}
							fmt.Fprintln(cmd.OutOrStdout(), "Work directory cleared.")
						}
					} else {
						fmt.Fprintln(cmd.OutOrStdout(), "Work directory preserved.")
					}
				}
			}

			if exercise.Spec.Environment.Type == "local" {
				wsOpts := localWorkspaceOptions{
					Entries: entries,
					Fresh:   !opts.keepWork,
					Seed:    opts.seed,
					OnNotice: func(msg string) {
						ColorWarning.Fprintf(cmd.OutOrStdout(), "⚠ %s\n", msg)
					},
				}
				if workDir, err = prepareLocalWorkspaceWithOptions(ctx, exercise, entry.Dir, wsOpts); err != nil {
					return err
				}
				if err := rememberCurrentTasksDirs(); err != nil {
					return err
				}
			}

			fmt.Fprintln(cmd.OutOrStdout(), "")
			fmt.Fprintln(cmd.OutOrStdout(), "Exercise reset successfully.")
			printWorkspaceFooter(cmd, exercise, workDir)
			return enterWorkspace(ctx, exercise, workDir)
		},
	}

	cmd.Flags().BoolVar(&opts.noCluster, "no-cluster", false, "Skip kubernetes cluster recreation")
	cmd.Flags().BoolVar(&opts.keepWork, "keep-work", false, "Keep work directory contents")
	cmd.Flags().BoolVar(&opts.backup, "backup", false, "Create a backup before resetting")
	cmd.Flags().Int64Var(&opts.seed, "seed", 0, "Seed for procedural scenario generation")
	return cmd
}

func markReset(exercise *scenario.Exercise) error {
	path, err := resolveProgressFile()
	if err != nil {
		return err
	}
	unlock, err := progress.Lock(path)
	if err != nil {
		return err
	}
	defer unlock()
	progressFile, err := progress.Load(path)
	if err != nil {
		return err
	}
	entry := progressFile.Exercises[exercise.Metadata.Name]
	entry.Resets++
	entry.Status = "in_progress"
	entry.StartedAt = time.Now().UTC().Format(time.RFC3339)
	progressFile.Exercises[exercise.Metadata.Name] = entry
	return progress.Save(path, progressFile)
}

package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"gymctl/internal/environment"
	"gymctl/internal/scenario"
)

type cleanOptions struct {
	all bool
}

func newCleanCmd() *cobra.Command {
	opts := &cleanOptions{}
	cmd := &cobra.Command{
		Use:   "clean",
		Short: "Clean up environments",
		Long: `Tear down the current exercise's environment (or every exercise's with
--all) and remove gymctl's working files: exercise workspaces, the
workspaces of focused repetitions (gymctl focus, gymctl learn) and private
attempt state. Unfinished focused repetitions are closed. Progress, focus
history and telemetry are kept.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			entries, err := loadCatalogEntries()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}

			if opts.all {
				for _, entry := range entries {
					exercise := entry.Exercise
					switch exercise.Spec.Environment.Type {
					case "docker":
						if exercise.Spec.Environment.Docker == nil {
							continue
						}
						workDir, err := resolveWorkDir(exercise.Metadata.Name)
						if err != nil {
							return err
						}
						manager := environment.DockerManager{WorkDir: workDir, ExerciseName: exercise.Metadata.Name}
						_ = manager.Teardown(ctx, entry.Dir, *exercise.Spec.Environment.Docker)
					case "kubernetes":
						if exercise.Spec.Environment.Kubernetes == nil {
							continue
						}
						k8s := exercise.Spec.Environment.Kubernetes
						if environment.ShouldCreateKubernetesCluster(k8s) {
							provider, state, err := resolveKubernetesProviderAndState(exercise.Metadata.Name, k8s)
							if err != nil {
								continue
							}
							_ = provider.Teardown(ctx, state)
						}
						_ = environment.DeleteExerciseState(exercise.Metadata.Name)
					case "local":
					}
				}
			} else {
				current, err := loadCurrentExercise()
				if err == nil {
					if entry, found := scenario.FindByName(entries, current); found {
						exercise := entry.Exercise
						switch exercise.Spec.Environment.Type {
						case "docker":
							if exercise.Spec.Environment.Docker != nil {
								workDir, err := resolveWorkDir(exercise.Metadata.Name)
								if err != nil {
									return err
								}
								manager := environment.DockerManager{WorkDir: workDir, ExerciseName: exercise.Metadata.Name}
								_ = manager.Teardown(ctx, entry.Dir, *exercise.Spec.Environment.Docker)
							}
						case "kubernetes":
							if exercise.Spec.Environment.Kubernetes != nil {
								k8s := exercise.Spec.Environment.Kubernetes
								if environment.ShouldCreateKubernetesCluster(k8s) {
									provider, state, err := resolveKubernetesProviderAndState(exercise.Metadata.Name, k8s)
									if err == nil {
										_ = provider.Teardown(ctx, state)
									}
								}
								_ = environment.DeleteExerciseState(exercise.Metadata.Name)
							}
						case "local":
						}
					}
				}
			}

			manager := environment.KindManager{ClusterName: "jerry-gym"}
			_, _ = manager.Exists(ctx)
			_ = manager.Delete(ctx)

			gymDir, err := resolveGymDir()
			if err == nil {
				if err := cleanWorkspaces(gymDir); err != nil {
					return fmt.Errorf("clean workspaces: %w", err)
				}
				if err := cleanFocusWorkspaces(gymDir); err != nil {
					return fmt.Errorf("clean focused-practice workspaces: %w", err)
				}
				if err := closeFocusRepetitions(); err != nil {
					return fmt.Errorf("close focused repetitions: %w", err)
				}
				_ = os.RemoveAll(filepath.Join(gymDir, "state"))
			}

			fmt.Fprintln(cmd.OutOrStdout(), "Cleanup complete.")
			return nil
		},
	}

	cmd.Flags().BoolVar(&opts.all, "all", false, "Clean all exercises")
	return cmd
}

package cli

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"gymctl/internal/environment"
	"gymctl/internal/progress"
	"gymctl/internal/scenario"
)

func newStopCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "stop [exercise-name]",
		Short: "Stop the current exercise and clean up resources",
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

			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}

			// Clean up resources based on environment type
			switch exercise.Spec.Environment.Type {
			case "kubernetes":
				if exercise.Spec.Environment.Kubernetes == nil {
					return fmt.Errorf("missing kubernetes environment config")
				}
				k8s := exercise.Spec.Environment.Kubernetes
				createCluster := environment.ShouldCreateKubernetesCluster(k8s)
				provider, state, err := resolveKubernetesProviderAndState(exercise.Metadata.Name, k8s)
				if err != nil {
					return err
				}

				if createCluster {
					fmt.Fprintf(cmd.OutOrStdout(), "Stopping %s cluster...\n", provider.Name())
					if err := provider.Teardown(ctx, state); err != nil {
						fmt.Fprintf(cmd.ErrOrStderr(), "Warning: failed to delete cluster: %v\n", err)
					}
					if err := environment.DeleteExerciseState(exercise.Metadata.Name); err != nil {
						fmt.Fprintf(cmd.ErrOrStderr(), "Warning: failed to remove exercise state: %v\n", err)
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
				fmt.Fprintln(cmd.OutOrStdout(), "Stopping docker containers...")
				if err := manager.Teardown(ctx, entry.Dir, *exercise.Spec.Environment.Docker); err != nil {
					fmt.Fprintf(cmd.ErrOrStderr(), "Warning: failed to teardown docker: %v\n", err)
				}
			case "local":
				// Nothing to tear down for local exercises.

			default:
				return fmt.Errorf("unsupported environment type: %s", exercise.Spec.Environment.Type)
			}

			// Mark exercise as stopped
			if err := markStopped(exercise); err != nil {
				return err
			}

			// Get work directory for display
			workDir, _ := resolveWorkDir(exercise.Metadata.Name)

			fmt.Fprintln(cmd.OutOrStdout(), "")
			fmt.Fprintf(cmd.OutOrStdout(), "Exercise '%s' stopped.\n", exercise.Metadata.Name)
			fmt.Fprintln(cmd.OutOrStdout(), "Resources have been cleaned up.")
			if workDir != "" {
				fmt.Fprintln(cmd.OutOrStdout(), "")
				fmt.Fprintf(cmd.OutOrStdout(), "Your work is preserved in: %s\n", workDir)
				fmt.Fprintln(cmd.OutOrStdout(), "Use 'gymctl start' to resume or 'gymctl reset' to start fresh.")
			}

			return shellDirectives{unset: workspaceEnvKeys}.emit()
		},
	}

	return cmd
}

func markStopped(exercise *scenario.Exercise) error {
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
	if entry.Status == "completed" {
		return nil
	}
	entry.Status = "stopped"
	// Keep the StartedAt time to track when it was started
	progressFile.Exercises[exercise.Metadata.Name] = entry

	return progress.Save(path, progressFile)
}

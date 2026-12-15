package cli

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"gymctl/internal/environment"
	"gymctl/internal/progress"
	"gymctl/internal/scenario"
)

func newRecoverCmd() *cobra.Command {
	var backupPath string
	var force bool

	cmd := &cobra.Command{
		Use:   "recover [exercise-name]",
		Short: "Recover from corrupted state or restore backup",
		Long: `Recover helps restore exercises from various failure states:
- Corrupted Docker containers
- Failed Kubernetes deployments
- Lost work directory
- Corrupted progress file`,
		RunE: func(cmd *cobra.Command, args []string) error {
			defer RecoverFromPanic(cmd)

			spinner := NewSpinnerManager()

			ColorHeader.Fprintln(cmd.OutOrStdout(), "🔧 Recovery Mode")
			fmt.Fprintln(cmd.OutOrStdout())

			// Check if we're recovering a specific exercise
			if len(args) > 0 {
				return recoverExercise(cmd, args[0], backupPath, force)
			}

			// General recovery - check all systems
			ColorBold.Fprintln(cmd.OutOrStdout(), "Checking system state...")

			// 1. Check progress file
			spinner.Start("Checking progress file")
			progressPath, err := resolveProgressFile()
			if err != nil {
				spinner.Fail("Cannot resolve progress file path")
				return err
			}

			progressFile, err := progress.Load(progressPath)
			if err != nil {
				spinner.Fail("Progress file is corrupted")

				// Attempt to recover
				if force || confirmAction(cmd, "Create new progress file?") {
					progressFile = &progress.File{
						Version:   1,
						Exercises: make(map[string]progress.ExerciseStatus),
					}
					if err := progress.Save(progressPath, progressFile); err != nil {
						return fmt.Errorf("failed to create new progress file: %w", err)
					}
					ColorSuccess.Fprintln(cmd.OutOrStdout(), "✓ Created new progress file")
				}
			} else {
				spinner.Success("Progress file is valid")
			}

			// 2. Check for orphaned gymctl-managed containers
			spinner.Start("Checking for orphaned containers")
			orphaned, err := findOrphanedContainers(cmd.Context())
			if err != nil {
				spinner.Fail("Failed to check containers")
			} else if len(orphaned) > 0 {
				spinner.Stop()
				ColorWarning.Fprintf(cmd.OutOrStdout(), "Found %d orphaned container(s)\n", len(orphaned))

				for _, container := range orphaned {
					ColorDim.Fprintf(cmd.OutOrStdout(), "  - %s\n", container)
				}

				if force || confirmAction(cmd, "Remove orphaned containers?") {
					if err := cleanupOrphanedContainers(cmd.Context(), orphaned); err != nil {
						ColorError.Fprintf(cmd.OutOrStdout(), "Failed to clean some containers: %v\n", err)
					} else {
						ColorSuccess.Fprintln(cmd.OutOrStdout(), "✓ Cleaned up orphaned containers")
					}
				}
			} else {
				spinner.Success("No orphaned containers found")
			}

			// 3. Check work directories
			spinner.Start("Checking work directories")
			workDirs, err := checkWorkDirectories()
			if err != nil {
				spinner.Fail("Failed to check work directories")
			} else {
				spinner.Success(fmt.Sprintf("Found %d work directories", len(workDirs)))

				if progressFile != nil {
					for name, status := range progressFile.Exercises {
						if status.Status == "in_progress" || status.Status == "completed" {
							workDir, _ := resolveWorkDir(name)
							if _, err := os.Stat(workDir); os.IsNotExist(err) {
								ColorWarning.Fprintf(cmd.OutOrStdout(), "Missing work directory for %s\n", name)

								if force || confirmAction(cmd, fmt.Sprintf("Create work directory for %s?", name)) {
									if err := os.MkdirAll(workDir, 0o755); err != nil {
										ColorError.Fprintf(cmd.OutOrStdout(), "Failed to create: %v\n", err)
									} else {
										ColorSuccess.Fprintf(cmd.OutOrStdout(), "✓ Created work directory for %s\n", name)
									}
								}
							}
						}
					}
				}
			}

			// 4. Check for backups
			backupDir, err := resolveBackupDir()
			if err == nil {
				files, err := os.ReadDir(backupDir)
				if err == nil && len(files) > 0 {
					ColorInfo.Fprintf(cmd.OutOrStdout(), "\nFound %d backup(s) in %s\n", len(files), backupDir)
					for _, file := range files {
						if strings.HasSuffix(file.Name(), ".tar.gz") {
							info, _ := file.Info()
							ColorDim.Fprintf(cmd.OutOrStdout(), "  - %s (%s)\n",
								file.Name(),
								humanizeBytes(info.Size()))
						}
					}
				}
			}

			fmt.Fprintln(cmd.OutOrStdout())
			ColorSuccess.Fprintln(cmd.OutOrStdout(), "✅ Recovery check complete")

			return nil
		},
	}

	cmd.Flags().StringVarP(&backupPath, "backup", "b", "", "Path to backup file to restore work directory contents from")
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Force recovery without confirmation")

	return cmd
}

func recoverExercise(cmd *cobra.Command, exerciseName, backupPath string, force bool) error {
	entries, err := loadCatalogEntries()
	if err != nil {
		return err
	}

	entry, found := scenario.FindByName(entries, exerciseName)
	if !found {
		return fmt.Errorf("exercise not found: %s", exerciseName)
	}

	exercise := entry.Exercise

	ColorBold.Fprintf(cmd.OutOrStdout(), "Recovering exercise: %s\n", exerciseName)
	fmt.Fprintln(cmd.OutOrStdout())

	// If backup path provided, restore from backup
	if backupPath != "" {
		return restoreFromBackup(cmd, exerciseName, backupPath)
	}

	// Otherwise, perform smart recovery
	spinner := NewSpinnerManager()

	// 1. Clean up environment
	spinner.Start("Cleaning up environment")
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}

	switch exercise.Spec.Environment.Type {
	case "docker":
		if exercise.Spec.Environment.Docker != nil {
			workDir, _ := resolveWorkDir(exerciseName)
			manager := environment.DockerManager{WorkDir: workDir, ExerciseName: exerciseName}
			_ = manager.Teardown(ctx, entry.Dir, *exercise.Spec.Environment.Docker)
		}
	case "kubernetes":
		if exercise.Spec.Environment.Kubernetes != nil {
			k8s := exercise.Spec.Environment.Kubernetes
			if environment.ShouldCreateKubernetesCluster(k8s) {
				provider, state, err := resolveKubernetesProviderAndState(exerciseName, k8s)
				if err != nil {
					return err
				}
				_ = provider.Teardown(ctx, state)
				_ = environment.DeleteExerciseState(exerciseName)
			}
		}
	case "local":
	}
	spinner.Success("Environment cleaned")

	// 2. Reset progress
	spinner.Start("Resetting progress")
	progressPath, err := resolveProgressFile()
	if err != nil {
		spinner.Fail("Resetting progress")
		return fmt.Errorf("resolve progress file: %w", err)
	}
	progressFile, err := progress.Load(progressPath)
	if err != nil {
		spinner.Fail("Resetting progress")
		return fmt.Errorf("load progress (fix or move %s): %w", progressPath, err)
	}
	status := progressFile.Exercises[exerciseName]
	status.Status = "not_started"
	status.HintsUsed = 0
	progressFile.Exercises[exerciseName] = status
	if err := progress.Save(progressPath, progressFile); err != nil {
		spinner.Fail("Resetting progress")
		return err
	}
	spinner.Success("Progress reset")

	// 3. Clean work directory
	workDir, err := resolveWorkDir(exerciseName)
	if err == nil {
		if _, err := os.Stat(workDir); err == nil {
			if force || confirmAction(cmd, fmt.Sprintf("Remove work directory %s?", workDir)) {
				spinner.Start("Cleaning work directory")
				_ = os.RemoveAll(workDir) // MkdirAll below surfaces any real problem
				if err := os.MkdirAll(workDir, 0755); err != nil {
					spinner.Fail("Could not recreate work directory")
				} else {
					spinner.Success("Work directory cleaned")
				}
			}
		}
	}

	fmt.Fprintln(cmd.OutOrStdout())
	ColorSuccess.Fprintf(cmd.OutOrStdout(), "✅ Exercise %s recovered\n", exerciseName)
	ColorInfo.Fprintln(cmd.OutOrStdout(), "You can now start fresh with: gymctl start "+exerciseName)

	return nil
}

func createBackup(exerciseName string) (backupPath string, retErr error) {
	backupDir, err := resolveBackupDir()
	if err != nil {
		return "", err
	}

	if err := os.MkdirAll(backupDir, 0755); err != nil {
		return "", err
	}

	timestamp := time.Now().Format("20060102-150405")
	backupFile := filepath.Join(backupDir, fmt.Sprintf("%s-%s.tar.gz", exerciseName, timestamp))

	file, err := os.Create(backupFile)
	if err != nil {
		return "", err
	}
	defer file.Close()

	gw := gzip.NewWriter(file)
	tw := tar.NewWriter(gw)
	// Closing flushes the tar and gzip trailers; a failure means a truncated backup.
	defer func() {
		if err := tw.Close(); err != nil && retErr == nil {
			backupPath, retErr = "", fmt.Errorf("finalize backup archive: %w", err)
		}
		if err := gw.Close(); err != nil && retErr == nil {
			backupPath, retErr = "", fmt.Errorf("finalize backup compression: %w", err)
		}
	}()

	// Backup work directory
	workDir, err := resolveWorkDir(exerciseName)
	if err == nil {
		if walkErr := filepath.Walk(workDir, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}

			header, err := tar.FileInfoHeader(info, "")
			if err != nil {
				return err
			}

			relPath, _ := filepath.Rel(workDir, path)
			header.Name = filepath.Join("work", relPath)

			if err := tw.WriteHeader(header); err != nil {
				return err
			}

			if !info.IsDir() {
				src, err := os.Open(path)
				if err != nil {
					return err
				}
				defer src.Close()
				_, err = io.Copy(tw, src)
				return err
			}

			return nil
		}); walkErr != nil {
			return "", fmt.Errorf("backup work directory: %w", walkErr)
		}
	}

	// Backup progress entry
	progressPath, err := resolveProgressFile()
	if err != nil {
		return backupFile, nil
	}
	progressFile, err := progress.Load(progressPath)
	if err != nil {
		return backupFile, nil
	}
	if status, exists := progressFile.Exercises[exerciseName]; exists {
		metadata := fmt.Sprintf("exercise: %s\nstatus: %s\nstarted: %s\ncompleted: %s\nhints: %d\n",
			exerciseName, status.Status, status.StartedAt, status.CompletedAt, status.HintsUsed)

		header := &tar.Header{
			Name: "metadata.txt",
			Mode: 0644,
			Size: int64(len(metadata)),
		}
		if err := tw.WriteHeader(header); err != nil {
			return "", fmt.Errorf("write metadata header: %w", err)
		}
		if _, err := tw.Write([]byte(metadata)); err != nil {
			return "", fmt.Errorf("write metadata: %w", err)
		}
	}

	return backupFile, nil
}

func restoreFromBackup(cmd *cobra.Command, exerciseName, backupPath string) error {
	file, err := os.Open(backupPath)
	if err != nil {
		return fmt.Errorf("cannot open backup file: %w", err)
	}
	defer file.Close()

	gr, err := gzip.NewReader(file)
	if err != nil {
		return fmt.Errorf("invalid backup file: %w", err)
	}
	defer func() { _ = gr.Close() }()

	tr := tar.NewReader(gr)

	workDir, _ := resolveWorkDir(exerciseName)

	ColorInfo.Fprintf(cmd.OutOrStdout(), "Restoring from backup: %s\n", backupPath)

	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}

		if strings.HasPrefix(header.Name, "work/") {
			// Restore work directory files
			targetPath := filepath.Join(workDir, strings.TrimPrefix(header.Name, "work/"))

			if header.Typeflag == tar.TypeDir {
				if err := os.MkdirAll(targetPath, os.FileMode(header.Mode)); err != nil {
					return fmt.Errorf("restore directory %s: %w", targetPath, err)
				}
			} else {
				if err := os.MkdirAll(filepath.Dir(targetPath), 0755); err != nil {
					return fmt.Errorf("restore directory %s: %w", filepath.Dir(targetPath), err)
				}
				file, err := os.Create(targetPath)
				if err != nil {
					return err
				}
				_, copyErr := io.Copy(file, tr)
				closeErr := file.Close()
				if copyErr != nil {
					return fmt.Errorf("restore file %s: %w", targetPath, copyErr)
				}
				if closeErr != nil {
					return fmt.Errorf("restore file %s: %w", targetPath, closeErr)
				}
			}
		}
	}

	ColorSuccess.Fprintln(cmd.OutOrStdout(), "✓ Backup restored successfully")
	return nil
}

func findOrphanedContainers(ctx context.Context) ([]string, error) {
	entries, err := loadCatalogEntries()
	if err != nil {
		return nil, err
	}

	knownExercises := make(map[string]bool, len(entries))
	knownComposeProjects := make(map[string]bool, len(entries))
	for _, entry := range entries {
		exerciseName := entry.Exercise.Metadata.Name
		knownExercises[exerciseName] = true
		knownComposeProjects[environment.DockerComposeProjectName(exerciseName)] = true
	}

	orphaned := []string{}
	seen := map[string]bool{}
	addOrphan := func(containerID string) {
		containerID = strings.TrimSpace(containerID)
		if containerID == "" || seen[containerID] {
			return
		}
		seen[containerID] = true
		orphaned = append(orphaned, containerID)
	}

	format := fmt.Sprintf("{{.ID}}\t{{.Label %q}}\t{{.Names}}", environment.DockerExerciseLabel)
	cmd := exec.CommandContext(ctx, "docker", "ps", "-a", "--filter", "label="+environment.DockerManagedLabel+"=true", "--format", format)
	output, err := cmd.Output()
	if err != nil {
		return nil, err
	}

	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) < 2 {
			continue
		}

		containerID := strings.TrimSpace(parts[0])
		exerciseName := strings.TrimSpace(parts[1])
		if containerID == "" {
			continue
		}
		if exerciseName == "" || !knownExercises[exerciseName] {
			addOrphan(containerID)
		}
	}

	format = fmt.Sprintf("{{.ID}}\t{{.Label %q}}\t{{.Names}}", "com.docker.compose.project")
	cmd = exec.CommandContext(ctx, "docker", "ps", "-a", "--filter", "label=com.docker.compose.project", "--format", format)
	output, err = cmd.Output()
	if err != nil {
		return nil, err
	}

	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) < 2 {
			continue
		}

		containerID := strings.TrimSpace(parts[0])
		projectName := strings.TrimSpace(parts[1])
		if projectName == environment.DockerLegacyComposeProjectName {
			addOrphan(containerID)
			continue
		}
		if strings.HasPrefix(projectName, "gymctl-") && !knownComposeProjects[projectName] {
			addOrphan(containerID)
		}
	}

	return orphaned, nil
}

func cleanupOrphanedContainers(ctx context.Context, containers []string) error {
	var failures []string
	for _, container := range containers {
		container = strings.TrimSpace(container)
		if container == "" {
			continue
		}
		cmd := exec.CommandContext(ctx, "docker", "rm", "-f", container)
		if output, err := cmd.CombinedOutput(); err != nil {
			msg := strings.TrimSpace(string(output))
			if msg == "" {
				msg = err.Error()
			}
			failures = append(failures, fmt.Sprintf("%s: %s", container, msg))
		}
	}
	if len(failures) > 0 {
		return fmt.Errorf("%s", strings.Join(failures, "; "))
	}
	return nil
}

func checkWorkDirectories() ([]string, error) {
	gymDir, err := resolveGymDir()
	if err != nil {
		return nil, err
	}

	workdirPath := filepath.Join(gymDir, "workdir")
	if _, err := os.Stat(workdirPath); os.IsNotExist(err) {
		return []string{}, nil
	}

	entries, err := os.ReadDir(workdirPath)
	if err != nil {
		return nil, err
	}

	var dirs []string
	for _, entry := range entries {
		if entry.IsDir() {
			dirs = append(dirs, entry.Name())
		}
	}

	return dirs, nil
}

func resolveBackupDir() (string, error) {
	gymDir, err := resolveGymDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(gymDir, "backups"), nil
}

func confirmAction(cmd *cobra.Command, prompt string) bool {
	fmt.Fprintf(cmd.OutOrStdout(), "%s [y/N]: ", prompt)
	var response string
	_, _ = fmt.Scanln(&response) // empty or unreadable input means "no"
	return strings.ToLower(response) == "y" || strings.ToLower(response) == "yes"
}

func humanizeBytes(bytes int64) string {
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}
	div, exp := int64(unit), 0
	for n := bytes / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(bytes)/float64(div), "KMGTPE"[exp])
}

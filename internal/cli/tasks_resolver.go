package cli

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// resolveTasksDirectory finds the tasks directory in this order:
// 1. Explicitly set via --tasks-dir flag
// 2. Local ./tasks directory (for development)
// 3. System-wide installation at /usr/share/gymctl/tasks
// 4. User's home directory at ~/.gym/tasks
// 5. Bundled with binary at <binary-dir>/tasks
func resolveTasksDirectory() (string, error) {
	// 1. Check if explicitly set
	if tasksDir != "" && tasksDir != "tasks" {
		if _, err := os.Stat(tasksDir); err != nil {
			return "", fmt.Errorf("specified tasks directory not found: %s", tasksDir)
		}
		return tasksDir, nil
	}

	// 2. Check local directory (development mode)
	if _, err := os.Stat("tasks"); err == nil {
		return "tasks", nil
	}

	// 3. Check system-wide installation
	systemTasks := "/usr/share/gymctl/tasks"
	if _, err := os.Stat(systemTasks); err == nil {
		return systemTasks, nil
	}

	// 4. Check user's home directory
	if home, err := os.UserHomeDir(); err == nil {
		userTasks := filepath.Join(home, ".gym", "tasks")
		if _, err := os.Stat(userTasks); err == nil {
			return userTasks, nil
		}
	}

	// 5. Check alongside the binary
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		exeTasks := filepath.Join(exeDir, "tasks")
		if _, err := os.Stat(exeTasks); err == nil {
			return exeTasks, nil
		}
	}

	return "", fmt.Errorf(`tasks directory not found.

For standalone installation, exercises should be installed in one of:
  - ~/.gym/tasks (user installation)
  - /usr/share/gymctl/tasks (system-wide installation)
  - <gymctl-binary-location>/tasks (portable installation)

You can also specify a custom location with --tasks-dir flag.

To set up exercises in your home directory:
  git clone https://github.com/shart-cloud/gymctl ~/.gym/repo && mv ~/.gym/repo/tasks ~/.gym/tasks`)
}

// setupTasksDirectory ensures tasks directory is available
func setupTasksDirectory() error {
	resolved, err := resolveTasksDirectory()
	if err != nil {
		// Provide instructions for setup
		fmt.Fprintln(os.Stderr, err)

		// Offer to download exercises
		gymDir, _ := resolveGymDir()
		tasksPath := filepath.Join(gymDir, "tasks")

		fmt.Fprintf(os.Stderr, "\nWould you like to download the exercises to %s? [y/N]: ", tasksPath)

		var answer string
		fmt.Scanln(&answer)

		if answer == "y" || answer == "Y" {
			return downloadExercises(tasksPath)
		}

		return err
	}

	tasksDir = resolved
	fmt.Fprintf(os.Stderr, "Using exercises from: %s\n", tasksDir)
	return nil
}

// downloadExercises downloads the exercise files from the latest GitHub release.
func downloadExercises(destPath string) error {
	// Primary: tasks.zip from the latest release (flat tasks/ tree)
	primaryURL := "https://github.com/shart-cloud/gymctl/releases/latest/download/tasks.zip"
	// Fallback: GitHub auto-generated zipball (has repo prefix to strip)
	fallbackURL := "https://api.github.com/repos/shart-cloud/gymctl/zipball"

	var dlErr error

	dlErr = WithSpinner("Downloading exercises", func() error {
		// Try the release artifact first
		if err := downloadAndExtractZip(primaryURL, destPath, "tasks/"); err == nil {
			return nil
		}
		// Fall back to the full-repo zipball, extracting only tasks/
		return downloadAndExtractZip(fallbackURL, destPath, "/tasks/")
	})

	if dlErr != nil {
		return fmt.Errorf("download exercises: %w", dlErr)
	}

	// Quick sanity check: destPath should contain at least one item
	entries, err := os.ReadDir(destPath)
	if err != nil || len(entries) == 0 {
		return fmt.Errorf("download succeeded but no exercises found in %s", destPath)
	}

	tasksDir = destPath
	fmt.Fprintf(os.Stderr, "Exercises installed to %s\n", destPath)
	return nil
}

// downloadAndExtractZip fetches a zip from url and extracts entries whose path
// contains stripPrefix into destPath.  For the release artifact the prefix is
// "tasks/" (the zip root); for the GitHub zipball it is "/tasks/" which matches
// the subtree inside the auto-generated repo prefix (e.g.
// "shart-cloud-gymctl-abc1234/tasks/…").
func downloadAndExtractZip(url, destPath, stripPrefix string) error {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "gymctl")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("http get: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("http %d from %s", resp.StatusCode, url)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("read body: %w", err)
	}

	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		return fmt.Errorf("open zip: %w", err)
	}

	if err := os.MkdirAll(destPath, 0755); err != nil {
		return fmt.Errorf("mkdir: %w", err)
	}

	extracted := 0
	for _, f := range zr.File {
		// Find the stripPrefix inside the entry name.
		idx := strings.Index(f.Name, stripPrefix)
		if idx < 0 {
			continue
		}
		rel := f.Name[idx+len(stripPrefix):]
		if rel == "" {
			continue
		}
		if err := extractZipFile(f, destPath, rel); err != nil {
			return err
		}
		extracted++
	}

	if extracted == 0 {
		return fmt.Errorf("no matching entries for prefix %q in zip", stripPrefix)
	}
	return nil
}

// extractZipFile writes a single zip entry to destPath/rel with zip-slip
// protection.
func extractZipFile(f *zip.File, destPath, rel string) error {
	target := filepath.Join(destPath, filepath.FromSlash(rel))

	// Zip-slip protection
	if !strings.HasPrefix(filepath.Clean(target), filepath.Clean(destPath)+string(os.PathSeparator)) {
		return fmt.Errorf("illegal zip entry path: %s", rel)
	}

	if f.FileInfo().IsDir() {
		return os.MkdirAll(target, 0755)
	}

	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		return err
	}

	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()

	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, f.Mode())
	if err != nil {
		return err
	}
	defer out.Close()

	_, err = io.Copy(out, rc)
	return err
}
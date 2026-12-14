package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gymctl/internal/pack"
	"gymctl/internal/scenario"
)

// resolveTasksDirectories finds the tasks directory list in this order:
//  1. Explicitly set via --tasks-dir flag (comma-separated)
//  2. GYMCTL_TASKS_DIRS env var (comma-separated)
//     GYMCTL_TASKS_DIR is also accepted as a compatibility fallback
//  2. Local ./tasks directory (for development)
//     then the tasks dirs the current exercise was started from
//  3. System-wide installation at /usr/share/gymctl/tasks
//  4. User's home directory at ~/.gym/tasks
//  5. Bundled with binary at <binary-dir>/tasks
func resolveTasksDirectories() ([]string, error) {
	// 1. Check if explicitly set
	if dirs := parseTasksDirList(tasksDir); len(dirs) > 0 && tasksDir != "tasks" {
		resolved, err := resolveProvidedTasksDirectories(dirs)
		if err != nil {
			return nil, err
		}
		return resolved, nil
	}

	// 2. Check environment variable
	if dirs := parseTasksDirList(os.Getenv("GYMCTL_TASKS_DIRS")); len(dirs) > 0 {
		resolved, err := resolveProvidedTasksDirectories(dirs)
		if err != nil {
			return nil, err
		}
		return resolved, nil
	}
	if dir := strings.TrimSpace(os.Getenv("GYMCTL_TASKS_DIR")); dir != "" {
		resolved, err := resolveProvidedTasksDirectories([]string{dir})
		if err != nil {
			return nil, err
		}
		return resolved, nil
	}

	// 3. Check local directory (development mode) and combine with any
	// explicitly registered packs in ~/.gym/packs.yaml (deduplicated).
	var combined []string
	seen := map[string]bool{}
	addUnique := func(dir string) {
		abs, err := filepath.Abs(dir)
		if err != nil {
			abs = filepath.Clean(dir)
		}
		if seen[abs] {
			return
		}
		seen[abs] = true
		combined = append(combined, abs)
	}

	if root, m := pack.FindPackRoot("."); m != nil {
		if absCwd, err := filepath.Abs("."); err == nil && root == absCwd {
			td := pack.ResolvePackTasksDir(root, m)
			if info, err := os.Stat(td); err == nil && info.IsDir() {
				addUnique(td)
			}
		}
	} else if _, err := os.Stat("tasks"); err == nil {
		addUnique("tasks")
	}

	for _, pd := range installedPackTasksDirs() {
		addUnique(pd)
	}
	if len(combined) > 0 {
		return combined, nil
	}

	// 3b. Tasks directories the current exercise was started from, so
	// check/hint/question work from inside a drill workspace.
	if dirs := loadCurrentTasksDirs(); len(dirs) > 0 {
		return dirs, nil
	}

	// 4. Check system-wide installation
	systemTasks := "/usr/share/gymctl/tasks"
	if _, err := os.Stat(systemTasks); err == nil {
		return []string{systemTasks}, nil
	}

	// 5. Check user's home directory
	if home, err := os.UserHomeDir(); err == nil {
		userTasks := filepath.Join(home, ".gym", "tasks")
		if _, err := os.Stat(userTasks); err == nil {
			return []string{userTasks}, nil
		}
	}

	// 6. Check alongside the binary
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		exeTasks := filepath.Join(exeDir, "tasks")
		if _, err := os.Stat(exeTasks); err == nil {
			return []string{exeTasks}, nil
		}
	}

	return nil, fmt.Errorf(`tasks directory not found.

For standalone installation, exercises should be installed in one of:
  - ~/.gym/tasks (user installation)
  - /usr/share/gymctl/tasks (system-wide installation)
  - <gymctl-binary-location>/tasks (portable installation)

You can also specify a custom location with --tasks-dir flag.

To set up exercises in your home directory:
  git clone https://github.com/shart/container-course-exercises ~/.gym/tasks`)
}

func parseTasksDirList(raw string) []string {
	parts := strings.Split(raw, ",")
	dirs := make([]string, 0, len(parts))
	seen := map[string]bool{}
	for _, part := range parts {
		dir := strings.TrimSpace(part)
		if dir == "" || seen[dir] {
			continue
		}
		seen[dir] = true
		dirs = append(dirs, dir)
	}
	return dirs
}

func resolveProvidedTasksDirectories(dirs []string) ([]string, error) {
	resolved := make([]string, 0, len(dirs))
	seen := map[string]bool{}
	for _, dir := range dirs {
		candidate, err := resolveTasksDirectoryCandidate(dir)
		if err != nil {
			return nil, err
		}
		candidate = filepath.Clean(candidate)
		if seen[candidate] {
			continue
		}
		seen[candidate] = true
		resolved = append(resolved, candidate)
	}
	return resolved, nil
}

func resolveTasksDirectoryCandidate(dir string) (string, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return "", fmt.Errorf("specified tasks directory not found: %s", dir)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("tasks path is not a directory: %s", dir)
	}

	tasksSubdir := filepath.Join(dir, "tasks")
	tasksInfo, err := os.Stat(tasksSubdir)
	if err == nil && tasksInfo.IsDir() {
		return tasksSubdir, nil
	}
	if err != nil && !os.IsNotExist(err) {
		return "", fmt.Errorf("stat tasks subdirectory: %w", err)
	}

	return dir, nil
}

func loadCatalogEntries() ([]scenario.CatalogEntry, error) {
	dirs := parseTasksDirList(tasksDir)
	entries := make([]scenario.CatalogEntry, 0)
	seen := map[string]string{}
	for _, dir := range dirs {
		loaded, err := scenario.LoadCatalog(dir)
		if err != nil {
			return nil, err
		}
		for _, entry := range loaded {
			name := entry.Exercise.Metadata.Name
			if prior, exists := seen[name]; exists {
				return nil, fmt.Errorf("duplicate exercise name %q found in %s and %s", name, prior, entry.Path)
			}
			seen[name] = entry.Path
			entries = append(entries, entry)
		}
	}
	return entries, nil
}

func primaryTasksDir() string {
	dirs := parseTasksDirList(tasksDir)
	if len(dirs) == 0 {
		return ""
	}
	return dirs[0]
}

// setupTasksDirectory ensures tasks directory is available
func setupTasksDirectory() error {
	resolved, err := resolveTasksDirectories()
	if err != nil {
		if isJSONOutput() {
			return err
		}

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

	tasksDir = strings.Join(resolved, ",")
	if !isJSONOutput() {
		fmt.Fprintf(os.Stderr, "Using exercises from: %s\n", tasksDir)
	}
	return nil
}

// downloadExercises downloads the exercise files
func downloadExercises(destPath string) error {
	fmt.Println("Downloading exercises...")

	// Create destination directory
	if err := os.MkdirAll(destPath, 0755); err != nil {
		return fmt.Errorf("create directory: %w", err)
	}

	// Note: In a real implementation, you would:
	// 1. Download a tarball/zip from GitHub releases
	// 2. Extract it to destPath
	// 3. Verify the files

	// For now, we'll just inform the user
	fmt.Printf(`
Please manually download the exercises:

  git clone https://github.com/shart/container-course-exercises %s

Or download the latest release:

  curl -L https://github.com/shart/container-course/releases/latest/download/exercises.tar.gz | tar -xz -C %s

Then run gymctl again.
`, destPath, filepath.Dir(destPath))

	return fmt.Errorf("manual download required")
}

const currentTasksDirsFile = "current-tasks-dirs"

// rememberCurrentTasksDirs records the absolute tasks directories in use so
// later commands can find the current exercise from any working directory.
func rememberCurrentTasksDirs() error {
	gymDir, err := resolveGymDir()
	if err != nil {
		return err
	}
	dirs := parseTasksDirList(tasksDir)
	abs := make([]string, 0, len(dirs))
	for _, dir := range dirs {
		resolved, err := filepath.Abs(dir)
		if err != nil {
			return fmt.Errorf("resolve tasks directory %s: %w", dir, err)
		}
		abs = append(abs, resolved)
	}
	if err := os.MkdirAll(gymDir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(gymDir, currentTasksDirsFile), []byte(strings.Join(abs, "\n")+"\n"), 0o644)
}

func loadCurrentTasksDirs() []string {
	gymDir, err := resolveGymDir()
	if err != nil {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(gymDir, currentTasksDirsFile))
	if err != nil {
		return nil
	}
	var dirs []string
	for _, line := range strings.Split(string(data), "\n") {
		dir := strings.TrimSpace(line)
		if dir == "" {
			continue
		}
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			return nil
		}
		dirs = append(dirs, dir)
	}
	return dirs
}

func installedPackTasksDirs() []string {
	gymDir, err := resolveGymDir()
	if err != nil {
		return nil
	}
	packs, err := pack.ListInstalled(gymDir)
	if err != nil || len(packs) == 0 {
		return nil
	}
	dirs := make([]string, 0, len(packs))
	seen := map[string]bool{}
	for _, p := range packs {
		if p.TasksDir == "" || seen[p.TasksDir] {
			continue
		}
		seen[p.TasksDir] = true
		dirs = append(dirs, p.TasksDir)
	}
	return dirs
}

// resolveActiveExamsDirs returns candidate exams/ directories from the active
// tasks directories' pack roots and all registered packs.
func resolveActiveExamsDirs() []string {
	var out []string
	seen := map[string]bool{}
	add := func(dir string) {
		if strings.TrimSpace(dir) == "" {
			return
		}
		clean := filepath.Clean(dir)
		if seen[clean] {
			return
		}
		if info, err := os.Stat(clean); err == nil && info.IsDir() {
			seen[clean] = true
			out = append(out, clean)
		}
	}

	for _, td := range parseTasksDirList(tasksDir) {
		if root, m := pack.FindPackRoot(td); root != "" {
			add(pack.ResolvePackExamsDir(root, m))
		}
		// Fallback for repos without pack.yaml: sibling exams/ next to tasks/
		if abs, err := filepath.Abs(td); err == nil {
			add(filepath.Join(filepath.Dir(abs), "exams"))
		}
	}

	if gymDir, err := resolveGymDir(); err == nil {
		if packs, err := pack.ListInstalled(gymDir); err == nil {
			for _, p := range packs {
				add(p.ExamsDir)
			}
		}
	}
	return out
}

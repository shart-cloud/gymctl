package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gymctl/internal/config"
	"gymctl/internal/scenario"
	"gymctl/internal/statefile"
)

// resolveProgressFile returns the learner state path: --progress-file, then
// learnerState in config.yaml, then ~/.gym/progress.yaml. An unreadable config
// is an error so progress is never written to the wrong file.
func resolveProgressFile() (string, error) {
	if progressFile != "" {
		return progressFile, nil
	}
	gymDir, err := resolveGymDir()
	if err != nil {
		return "", err
	}
	cfg, err := config.Load(gymDir)
	if err != nil {
		return "", fmt.Errorf("find learner state: %w", err)
	}
	if path := strings.TrimSpace(cfg.LearnerState); path != "" {
		return expandHomePath(path)
	}
	return filepath.Join(gymDir, "progress.yaml"), nil
}

// expandHomePath expands a leading ~/ to the user's home directory.
func expandHomePath(path string) (string, error) {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home dir: %w", err)
	}
	return filepath.Join(home, strings.TrimPrefix(path, "~")), nil
}

func resolveGymDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home dir: %w", err)
	}
	return filepath.Join(home, ".gym"), nil
}

func resolveCurrentFile() (string, error) {
	gymDir, err := resolveGymDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(gymDir, "current"), nil
}

func resolveWorkDir(exerciseName string) (string, error) {
	gymDir, err := resolveGymDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(gymDir, "workdir", exerciseName), nil
}

func loadCurrentExercise() (string, error) {
	currentFile, err := resolveCurrentFile()
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(currentFile)
	if err != nil {
		return "", fmt.Errorf("read current exercise: %w", err)
	}
	name := strings.TrimSpace(string(data))
	if name == "" {
		return "", fmt.Errorf("current exercise not set")
	}
	return name, nil
}

func writeCurrentExercise(name string) error {
	currentFile, err := resolveCurrentFile()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(currentFile), 0o755); err != nil {
		return err
	}
	return statefile.WriteAtomic(currentFile, []byte(name+"\n"), 0o644)
}

func firstLine(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	if idx := strings.IndexByte(text, '\n'); idx >= 0 {
		return strings.TrimSpace(text[:idx])
	}
	return text
}

func formatDuration(d time.Duration) string {
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	s := int(d.Seconds()) % 60
	if h > 0 {
		return fmt.Sprintf("%dh %dm", h, m)
	}
	if m > 0 {
		return fmt.Sprintf("%dm %ds", m, s)
	}
	return fmt.Sprintf("%ds", s)
}

func defaultPoints(points int) int {
	if points == 0 {
		return 100
	}
	return points
}

// defaultCatalogTarget picks a practice target when no profile or flag names
// one: the track of the current exercise if it is in the catalog, otherwise
// a fundamentals track, then the first available track.
func defaultCatalogTarget(entries []scenario.CatalogEntry) (string, string) {
	if current, err := loadCurrentExercise(); err == nil {
		for _, e := range entries {
			if e.Exercise.Metadata.Name == current && e.Exercise.Metadata.Track != "" {
				return e.Exercise.Metadata.Track, "current exercise's track"
			}
		}
	}
	for _, track := range []string{"docker-fundamentals", "k8s-fundamentals"} {
		for _, e := range entries {
			if e.Exercise.Metadata.Track == track && !scenario.IsScaffold(e.Exercise) {
				return track, "fundamentals track"
			}
		}
	}
	for _, e := range entries {
		if e.Exercise.Metadata.Track != "" && !scenario.IsScaffold(e.Exercise) {
			return e.Exercise.Metadata.Track, "first catalog track"
		}
	}
	return "", ""
}

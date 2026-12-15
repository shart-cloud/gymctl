package progress

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"sigs.k8s.io/yaml"
)

const CurrentVersion = 2

type File struct {
	Version    int                       `yaml:"version" json:"version"`
	Exercises  map[string]ExerciseStatus `yaml:"exercises" json:"exercises"`
	AttemptLog []AttemptRecord           `yaml:"attemptLog,omitempty" json:"attemptLog,omitempty"`
}

type ExerciseStatus struct {
	Status      string `yaml:"status" json:"status"`
	StartedAt   string `yaml:"startedAt,omitempty" json:"startedAt,omitempty"`
	CompletedAt string `yaml:"completedAt,omitempty" json:"completedAt,omitempty"`
	TimeSpent   string `yaml:"timeSpent,omitempty" json:"timeSpent,omitempty"`
	HintsUsed   int    `yaml:"hintsUsed,omitempty" json:"hintsUsed,omitempty"`
	Resets      int    `yaml:"resets,omitempty" json:"resets,omitempty"`
	Score       int    `yaml:"score,omitempty" json:"score,omitempty"`

	// v2 skill-memory fields (derived from AttemptLog; preserved backwards-compatibly).
	Attempts          int     `yaml:"attempts,omitempty" json:"attempts,omitempty"`
	ColdPasses        int     `yaml:"coldPasses,omitempty" json:"coldPasses,omitempty"`
	MedianColdSeconds int64   `yaml:"medianColdSeconds,omitempty" json:"medianColdSeconds,omitempty"`
	LastAttemptAt     string  `yaml:"lastAttemptAt,omitempty" json:"lastAttemptAt,omitempty"`
	StabilityDays     float64 `yaml:"stabilityDays,omitempty" json:"stabilityDays,omitempty"`
	NextReviewAt      string  `yaml:"nextReviewAt,omitempty" json:"nextReviewAt,omitempty"`
	Readiness         string  `yaml:"readiness,omitempty" json:"readiness,omitempty"`
}

// AttemptRecord is an immutable append-only log entry for one drill or exam question attempt.
type AttemptRecord struct {
	ID              string `yaml:"id" json:"id"`
	Exercise        string `yaml:"exercise" json:"exercise"`
	Seed            int64  `yaml:"seed,omitempty" json:"seed,omitempty"`
	ExamSessionID   string `yaml:"examSessionId,omitempty" json:"examSessionId,omitempty"`
	StartedAt       string `yaml:"startedAt,omitempty" json:"startedAt,omitempty"`
	CompletedAt     string `yaml:"completedAt" json:"completedAt"`
	DurationSeconds int64  `yaml:"durationSeconds,omitempty" json:"durationSeconds,omitempty"`
	HintsUsed       int    `yaml:"hintsUsed,omitempty" json:"hintsUsed,omitempty"`
	CoachTierUsed   int    `yaml:"coachTierUsed,omitempty" json:"coachTierUsed,omitempty"`
	Passed          bool   `yaml:"passed" json:"passed"`
	ChecksPassed    int    `yaml:"checksPassed,omitempty" json:"checksPassed,omitempty"`
	ChecksTotal     int    `yaml:"checksTotal,omitempty" json:"checksTotal,omitempty"`
	ColdSolve       bool   `yaml:"coldSolve" json:"coldSolve"`
}

// IsSQLitePath reports whether path selects the opt-in SQLite learner state
// backend (explicit *.db file path). All other paths preserve YAML behavior.
func IsSQLitePath(path string) bool {
	return strings.EqualFold(filepath.Ext(strings.TrimSpace(path)), ".db")
}

func Load(path string) (*File, error) {
	if IsSQLitePath(path) {
		return loadSQLite(path)
	}
	return loadYAML(path)
}

func Save(path string, file *File) error {
	if file == nil {
		return fmt.Errorf("save progress: nil progress file")
	}
	if IsSQLitePath(path) {
		return saveSQLite(path, file)
	}
	return saveYAML(path, file)
}

func loadSQLite(path string) (*File, error) {
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return &File{Version: CurrentVersion, Exercises: map[string]ExerciseStatus{}}, nil
		}
		return nil, fmt.Errorf("stat progress db: %w", err)
	}

	store, err := OpenSQLite(path)
	if err != nil {
		return nil, err
	}
	snapshot, loadErr := store.LoadSnapshot(context.Background())
	closeErr := store.Close()
	if loadErr != nil {
		return nil, loadErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	return snapshot, nil
}

func saveSQLite(path string, file *File) error {
	store, err := OpenSQLite(path)
	if err != nil {
		return err
	}
	saveErr := store.SaveSnapshot(context.Background(), file)
	closeErr := store.Close()
	if saveErr != nil {
		return saveErr
	}
	return closeErr
}

func loadYAML(path string) (*File, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &File{Version: CurrentVersion, Exercises: map[string]ExerciseStatus{}}, nil
		}
		return nil, fmt.Errorf("read progress: %w", err)
	}

	var file File
	if err := yaml.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("parse progress yaml: %w", err)
	}
	if file.Exercises == nil {
		file.Exercises = map[string]ExerciseStatus{}
	}
	if file.Version < CurrentVersion {
		file.Version = CurrentVersion
	}

	return &file, nil
}

func saveYAML(path string, file *File) error {
	if file.Version < CurrentVersion {
		file.Version = CurrentVersion
	}
	data, err := yaml.Marshal(file)
	if err != nil {
		return fmt.Errorf("marshal progress: %w", err)
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create progress dir: %w", err)
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), ".progress-*.yaml")
	if err != nil {
		return fmt.Errorf("write progress: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("write progress: %w", err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return fmt.Errorf("write progress: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write progress: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("write progress: %w", err)
	}
	return nil
}

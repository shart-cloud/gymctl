// Package practice persists the cursor of a personal practice session.
//
// A session records only the plan and where the learner is in it. Whether an
// exercise was solved is always derived from the learner-state file (attempt
// log and exercise status), so mastery is never stored twice.
package practice

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"sigs.k8s.io/yaml"
)

const (
	// SchemaVersion is the session file format written by this build.
	SchemaVersion = 1

	DirName         = "practice"
	ActiveFilename  = "session.yaml"
	HistoryDirName  = "history"
	StatusActive    = "active"
	StatusCompleted = "completed"
	StatusEnded     = "ended"
)

// ErrNoSession is returned when no unfinished practice session exists.
var ErrNoSession = errors.New("no practice session in progress")

// Session is the persisted cursor for one practice run.
type Session struct {
	Placement       bool   `yaml:"placement,omitempty" json:"placement,omitempty"`
	Version         int    `yaml:"version" json:"version"`
	ID              string `yaml:"id" json:"id"`
	Target          string `yaml:"target" json:"target"`
	TargetName      string `yaml:"targetName,omitempty" json:"targetName,omitempty"`
	Minutes         int    `yaml:"minutes" json:"minutes"`
	Profile         string `yaml:"profile,omitempty" json:"profile,omitempty"`
	ProgressFile    string `yaml:"progressFile" json:"progressFile"`
	Cockpit         bool   `yaml:"cockpit" json:"cockpit"`
	IncludeScaffold bool   `yaml:"includeScaffold,omitempty" json:"includeScaffold,omitempty"`
	Status          string `yaml:"status" json:"status"`
	StartedAt       string `yaml:"startedAt" json:"startedAt"`
	EndedAt         string `yaml:"endedAt,omitempty" json:"endedAt,omitempty"`
	Cursor          int    `yaml:"cursor" json:"cursor"`
	Items           []Item `yaml:"items" json:"items"`
}

// Item is one planned exercise. LaunchedAt and AdvancedAt bound the window in
// which a passing attempt counts toward this session.
type Item struct {
	Skills           []string `yaml:"skills,omitempty" json:"skills,omitempty"`
	Skipped          bool     `yaml:"skipped,omitempty" json:"skipped,omitempty"`
	Exercise         string   `yaml:"exercise" json:"exercise"`
	Domain           string   `yaml:"domain,omitempty" json:"domain,omitempty"`
	EstimatedMinutes int      `yaml:"estimatedMinutes" json:"estimatedMinutes"`
	Reason           string   `yaml:"reason,omitempty" json:"reason,omitempty"`
	LaunchedAt       string   `yaml:"launchedAt,omitempty" json:"launchedAt,omitempty"`
	AdvancedAt       string   `yaml:"advancedAt,omitempty" json:"advancedAt,omitempty"`
}

// Options describe a new session.
type Options struct {
	Target          string
	TargetName      string
	Minutes         int
	Profile         string
	ProgressFile    string
	Cockpit         bool
	IncludeScaffold bool
}

// New builds an active session positioned on the first item.
func New(opts Options, items []Item, now time.Time) (*Session, error) {
	if len(items) == 0 {
		return nil, fmt.Errorf("practice plan is empty")
	}
	if opts.ProgressFile == "" {
		return nil, fmt.Errorf("practice session needs a progress file")
	}
	now = now.UTC()
	return &Session{
		Version:         SchemaVersion,
		ID:              "practice-" + now.Format("20060102-150405.000"),
		Target:          opts.Target,
		TargetName:      opts.TargetName,
		Minutes:         opts.Minutes,
		Profile:         opts.Profile,
		ProgressFile:    opts.ProgressFile,
		Cockpit:         opts.Cockpit,
		IncludeScaffold: opts.IncludeScaffold,
		Status:          StatusActive,
		StartedAt:       now.Format(time.RFC3339Nano),
		Items:           append([]Item(nil), items...),
	}, nil
}

// Active reports whether the session is still unfinished.
func (s *Session) Active() bool {
	return s != nil && s.Status == StatusActive
}

// Current returns the item under the cursor.
func (s *Session) Current() (*Item, error) {
	if s == nil || s.Cursor < 0 || s.Cursor >= len(s.Items) {
		return nil, fmt.Errorf("practice session has no current exercise")
	}
	return &s.Items[s.Cursor], nil
}

// MarkLaunched stamps the current item the first time it is opened. Relaunching
// on resume keeps the original stamp so earlier passes still count.
func (s *Session) MarkLaunched(now time.Time) error {
	item, err := s.Current()
	if err != nil {
		return err
	}
	if item.LaunchedAt == "" {
		item.LaunchedAt = now.UTC().Format(time.RFC3339Nano)
	}
	return nil
}

// End closes an unfinished session without requiring the remaining items.
func (s *Session) End(now time.Time) error {
	if !s.Active() {
		return ErrNoSession
	}
	s.Status = StatusEnded
	s.EndedAt = now.UTC().Format(time.RFC3339Nano)
	return nil
}

func sessionDir(gymDir string) string {
	return filepath.Join(gymDir, DirName)
}

// ActivePath is where the unfinished session cursor lives.
func ActivePath(gymDir string) string {
	return filepath.Join(sessionDir(gymDir), ActiveFilename)
}

// HistoryPath is where a finished session is archived.
func HistoryPath(gymDir, id string) string {
	return filepath.Join(sessionDir(gymDir), HistoryDirName, id+".yaml")
}

// Load reads the active session file. It returns ErrNoSession when none exists.
func Load(gymDir string) (*Session, error) {
	return loadFile(ActivePath(gymDir))
}

// LoadHistory reads an archived session by ID.
func LoadHistory(gymDir, id string) (*Session, error) {
	return loadFile(HistoryPath(gymDir, id))
}

// LatestHistory reads the most recently started archived session.
func LatestHistory(gymDir string) (*Session, error) {
	entries, err := os.ReadDir(filepath.Join(sessionDir(gymDir), HistoryDirName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNoSession
	}
	if err != nil {
		return nil, fmt.Errorf("read practice history: %w", err)
	}
	latest := ""
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || filepath.Ext(name) != ".yaml" || strings.HasPrefix(name, ".") {
			continue
		}
		if name > latest { // IDs embed a sortable UTC timestamp.
			latest = name
		}
	}
	if latest == "" {
		return nil, ErrNoSession
	}
	return loadFile(filepath.Join(sessionDir(gymDir), HistoryDirName, latest))
}

func loadFile(path string) (*Session, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNoSession
	}
	if err != nil {
		return nil, fmt.Errorf("read practice session: %w", err)
	}
	var s Session
	if err := yaml.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("parse practice session %s: %w", path, err)
	}
	if s.Version < 1 || s.Version > SchemaVersion {
		return nil, fmt.Errorf("practice session %s has unsupported version %d (this gymctl reads up to %d)", path, s.Version, SchemaVersion)
	}
	return &s, nil
}

// Save atomically writes an active session, or archives a finished one and
// removes the active cursor.
func Save(gymDir string, s *Session) error {
	if s == nil {
		return fmt.Errorf("save practice session: nil session")
	}
	if s.Version == 0 {
		s.Version = SchemaVersion
	}
	if s.Active() {
		return writeAtomic(ActivePath(gymDir), s)
	}
	if err := writeAtomic(HistoryPath(gymDir, s.ID), s); err != nil {
		return err
	}
	if err := os.Remove(ActivePath(gymDir)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("clear practice session: %w", err)
	}
	return nil
}

func writeAtomic(path string, s *Session) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create practice dir: %w", err)
	}
	data, err := yaml.Marshal(s)
	if err != nil {
		return fmt.Errorf("marshal practice session: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".session-*.yaml")
	if err != nil {
		return fmt.Errorf("write practice session: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("write practice session: %w", err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return fmt.Errorf("write practice session: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write practice session: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("write practice session: %w", err)
	}
	return nil
}

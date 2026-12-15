package practice

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// HistoryDir is where finished practice sessions are archived.
func HistoryDir(gymDir string) string {
	return filepath.Join(sessionDir(gymDir), HistoryDirName)
}

// LoadCurrentOrLatest returns the active practice session if one exists,
// otherwise the most recently archived session. It returns ErrNoSession when
// no session exists in either location, and propagates parse or version errors.
func LoadCurrentOrLatest(gymDir string) (*Session, error) {
	sess, err := Load(gymDir)
	if errors.Is(err, ErrNoSession) {
		return LatestHistory(gymDir)
	}
	return sess, err
}

// LoadByID loads a specific session by ID from the active cursor or history.
func LoadByID(gymDir, id string) (*Session, error) {
	id = strings.TrimSpace(id)
	if !isSafeSessionID(id) {
		return nil, fmt.Errorf("invalid practice session ID %q", id)
	}
	if active, err := Load(gymDir); err == nil {
		if active.ID == id {
			return active, nil
		}
	} else if !errors.Is(err, ErrNoSession) {
		return nil, err
	}
	return LoadHistory(gymDir, id)
}

// ListHistory returns archived practice sessions ordered newest-first.
// When limit > 0, at most limit sessions are returned. A missing or empty
// history directory returns nil, nil.
func ListHistory(gymDir string, limit int) ([]*Session, error) {
	entries, err := os.ReadDir(HistoryDir(gymDir))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read practice history: %w", err)
	}

	var names []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || filepath.Ext(name) != ".yaml" || strings.HasPrefix(name, ".") {
			continue
		}
		names = append(names, name)
	}
	if len(names) == 0 {
		return nil, nil
	}

	sort.Slice(names, func(i, j int) bool { return names[i] > names[j] })

	sessions := make([]*Session, 0, len(names))
	for _, name := range names {
		s, err := loadFile(filepath.Join(HistoryDir(gymDir), name))
		if err != nil {
			return nil, err
		}
		sessions = append(sessions, s)
	}

	sort.SliceStable(sessions, func(i, j int) bool {
		ti, okI := parseSessionTime(sessions[i].StartedAt)
		tj, okJ := parseSessionTime(sessions[j].StartedAt)
		if okI && okJ && !ti.Equal(tj) {
			return ti.After(tj)
		}
		if sessions[i].StartedAt != sessions[j].StartedAt {
			return sessions[i].StartedAt > sessions[j].StartedAt
		}
		return sessions[i].ID > sessions[j].ID
	})

	if limit > 0 && len(sessions) > limit {
		sessions = sessions[:limit]
	}
	return sessions, nil
}

func isSafeSessionID(id string) bool {
	if id == "" || strings.HasPrefix(id, ".") || strings.Contains(id, "..") {
		return false
	}
	if strings.ContainsAny(id, `/\`) {
		return false
	}
	return filepath.Base(id) == id
}

func parseSessionTime(raw string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(raw))
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

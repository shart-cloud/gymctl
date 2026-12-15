package arcade

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"gymctl/internal/progress"
)

// Arcade runs follow learner history. With YAML learner state they stay in
// ~/.gym/arcade.yaml. With a SQLite learner database (a *.db path) they go to
// its arcade_runs table, which learner snapshots never read, so runs still
// cannot create exercise passes or change readiness. arcade.yaml is left in
// place as a backup and is copied into the database on every write.

// Location describes where runs are saved for the given learner state path.
func Location(learnerState string) string {
	if progress.IsSQLitePath(learnerState) {
		return learnerState
	}
	return "~/.gym/" + Filename
}

// LoadRuns reads arcade runs without creating or migrating anything. With a
// SQLite learner database it returns the database's runs plus any runs in
// arcade.yaml that have not been copied there yet.
func LoadRuns(gymDir, learnerState string) (*File, error) {
	yamlFile, err := Load(gymDir)
	if err != nil {
		return nil, err
	}
	if !progress.IsSQLitePath(learnerState) {
		return yamlFile, nil
	}
	stored, ok, err := progress.PreviewArcadeRuns(learnerState)
	if err != nil {
		return nil, fmt.Errorf("read arcade runs from %s: %w", learnerState, err)
	}
	if !ok {
		return yamlFile, nil
	}

	out := &File{Version: CurrentVersion}
	seen := make(map[string]bool, len(stored))
	for _, row := range stored {
		var run RunRecord
		if err := json.Unmarshal(row.Record, &run); err != nil {
			return nil, fmt.Errorf("parse arcade run %s: %w", row.ID, err)
		}
		run.ID = row.ID
		seen[row.ID] = true
		out.Runs = append(out.Runs, run)
	}
	for _, run := range yamlFile.Runs {
		run.ID = storedRunID(run)
		if !seen[run.ID] {
			seen[run.ID] = true
			out.Runs = append(out.Runs, run)
		}
	}
	return out, nil
}

// RecordRunIn saves one finished run where learnerState keeps history. With a
// SQLite learner database it also copies any arcade.yaml runs it lacks.
func RecordRunIn(gymDir, learnerState string, run RunRecord) error {
	if !progress.IsSQLitePath(learnerState) {
		return RecordRun(gymDir, run)
	}
	run = normalizeRun(run)
	if strings.TrimSpace(run.ID) == "" {
		run.ID = NewRunID(time.Now(), 0)
	}
	yamlFile, err := Load(gymDir)
	if err != nil {
		return err
	}
	_, err = addRuns(learnerState, append(yamlFile.Runs, run))
	return err
}

// ImportYAMLRuns copies arcade.yaml runs into the SQLite learner database at
// dbPath and leaves arcade.yaml untouched. Running it again adds nothing.
func ImportYAMLRuns(gymDir, dbPath string) (int, error) {
	yamlFile, err := Load(gymDir)
	if err != nil {
		return 0, err
	}
	if len(yamlFile.Runs) == 0 {
		return 0, nil
	}
	return addRuns(dbPath, yamlFile.Runs)
}

func addRuns(dbPath string, runs []RunRecord) (int, error) {
	rows := make([]progress.ArcadeRun, 0, len(runs))
	for _, run := range runs {
		// Derive a missing ID before filling defaults: a run with no
		// completedAt would otherwise get a new time, and a new ID, each copy.
		run.ID = storedRunID(run)
		run = normalizeRun(run)
		data, err := json.Marshal(run)
		if err != nil {
			return 0, fmt.Errorf("encode arcade run %s: %w", run.ID, err)
		}
		rows = append(rows, progress.ArcadeRun{ID: run.ID, CompletedAt: run.CompletedAt, Record: data})
	}
	return progress.AddArcadeRuns(dbPath, rows)
}

// normalizeRun applies the same defaults RecordRun uses for arcade.yaml.
func normalizeRun(run RunRecord) RunRecord {
	if canon, ok := NormalizeActivity(run.Activity); ok {
		run.Activity = canon
	} else if strings.TrimSpace(run.Activity) == "" {
		run.Activity = ActivitySeamSweep
	}
	if strings.TrimSpace(run.CompletedAt) == "" {
		run.CompletedAt = time.Now().UTC().Format(time.RFC3339)
	}
	return run
}

// storedRunID returns the run's ID, or for an old run saved without one, an
// ID derived from its contents so copying it again finds the same row.
func storedRunID(run RunRecord) string {
	if id := strings.TrimSpace(run.ID); id != "" {
		return id
	}
	data, _ := json.Marshal(run)
	sum := sha256.Sum256(data)
	return "arcade-yaml-" + hex.EncodeToString(sum[:8])
}

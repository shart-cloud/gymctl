// Package learner derives teaching suggestions from scoped, local evidence.
package learner

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gymctl/internal/storage"
)

// Session deliberately has no text fields for command lines, answers or chat.
type Session struct {
	Teaching      Teaching  `json:"teaching,omitempty"`
	FilterNonzero int       `json:"nonzeroFilters"`
	Exercise      string    `json:"exercise"`
	Ended         time.Time `json:"ended"`
	Commands      int       `json:"commands"`
	Nonzero       int       `json:"nonzero"`
	Longest       int       `json:"longestNonzeroRun"`
	Recoveries    int       `json:"returnsToZero"`
	Checks        int       `json:"checks"`
	Hints         int       `json:"hints"`
	Questions     int       `json:"questions"`
}

var schema = []storage.Migration{{Version: 1, Name: "practice summaries", Statements: []string{
	`CREATE TABLE sessions (id INTEGER PRIMARY KEY, exercise TEXT NOT NULL, ended INTEGER NOT NULL,
 commands INTEGER NOT NULL, nonzero INTEGER NOT NULL, longest INTEGER NOT NULL,
 recoveries INTEGER NOT NULL, checks INTEGER NOT NULL, hints INTEGER NOT NULL, questions INTEGER NOT NULL, filter_nonzero INTEGER NOT NULL)`,
	`CREATE INDEX by_exercise ON sessions(exercise,id DESC)`,
}}, {Version: 2, Name: "teaching outcomes", Statements: []string{
	`ALTER TABLE sessions ADD COLUMN teaching TEXT NOT NULL DEFAULT '[]'`,
}}}

func memoryPath(path string) string { return path + ".learner.db" }

func Save(ctx context.Context, path string, s Session) error {
	if err := s.Teaching.validate(); err != nil {
		return err
	}
	teaching, err := json.Marshal(s.Teaching)
	if err != nil {
		return err
	}
	if s.Commands+s.Checks+s.Hints+s.Questions == 0 && len(s.Teaching) == 0 {
		return nil
	}
	file := memoryPath(path)
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	db, err := storage.OpenSQLite(ctx, file, schema)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx, `INSERT INTO sessions(exercise,ended,commands,nonzero,longest,recoveries,checks,hints,questions,filter_nonzero,teaching) VALUES(?,?,?,?,?,?,?,?,?,?,?)`, s.Exercise, s.Ended.Unix(), s.Commands, s.Nonzero, s.Longest, s.Recoveries, s.Checks, s.Hints, s.Questions, s.FilterNonzero, string(teaching))
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM sessions WHERE exercise=? AND id NOT IN (SELECT id FROM sessions WHERE exercise=? ORDER BY id DESC LIMIT 20)`, s.Exercise, s.Exercise)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func Forget(ctx context.Context, path, name string) error {
	if name == "" {
		return fmt.Errorf("specify an exercise to forget")
	}
	file := memoryPath(path)
	if _, err := os.Stat(file); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	db, err := storage.OpenSQLite(ctx, file, schema)
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.ExecContext(ctx, "DELETE FROM sessions WHERE exercise=?", name)
	return err
}

func History(ctx context.Context, path, name string) ([]Session, error) {
	file, err := filepath.Abs(memoryPath(path))
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(file); os.IsNotExist(err) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	uri := url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(file), "/"), RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	defer db.Close()
	applied, err := storage.AppliedMigrations(ctx, db)
	if err != nil {
		return nil, err
	}
	if len(applied) == 0 || len(applied) > len(schema) {
		return nil, storage.ErrUnsupportedSchemaVersion
	}
	for i, a := range applied {
		if a.Version != schema[i].Version || a.Checksum != schema[i].Checksum() {
			return nil, storage.ErrMigrationChecksumMismatch
		}
	}
	// Keep previews read-only for existing v1 databases until the next save.
	column := "'[]'"
	if len(applied) >= 2 {
		column = "teaching"
	}
	rows, err := db.QueryContext(ctx, `SELECT exercise,ended,commands,nonzero,longest,recoveries,checks,hints,questions,filter_nonzero,`+column+` FROM sessions WHERE ?='' OR exercise=? ORDER BY id DESC`, name, name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		var s Session
		var ended int64
		var raw string
		if err := rows.Scan(&s.Exercise, &ended, &s.Commands, &s.Nonzero, &s.Longest, &s.Recoveries, &s.Checks, &s.Hints, &s.Questions, &s.FilterNonzero, &raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &s.Teaching); err != nil {
			return nil, fmt.Errorf("read teaching counts: %w", err)
		}
		if err := s.Teaching.validate(); err != nil {
			return nil, err
		}
		s.Ended = time.Unix(ended, 0).UTC()
		out = append(out, s)
	}
	return out, rows.Err()
}

// Reflection describes recurrence without treating an exit status as a diagnosis.
func Reflection(history []Session) string {
	n, filters := 0, 0
	history = history[:min(5, len(history))]
	for _, s := range history {
		if s.FilterNonzero >= 2 {
			filters++
		}
		if s.Longest >= 3 {
			n++
		}
	}
	if filters >= 2 {
		return fmt.Sprintf("In %d of the last %d sessions, at least two filter submissions exited nonzero. Did you expect no matches? Predict which rows should match before filtering.", filters, len(history))
	}
	if n < 2 {
		return ""
	}
	return fmt.Sprintf("In %d of the last %d sessions, at least three submissions in a row exited nonzero. Were those outcomes expected? Predict the result of one step before running it.", n, len(history))
}

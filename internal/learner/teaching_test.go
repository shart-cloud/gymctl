package learner

import (
	"path/filepath"
	"testing"

	"gymctl/internal/storage"
)

func TestTeachingMigration(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "practice.yaml")
	db, err := storage.OpenSQLite(ctx, memoryPath(path), schema[:1])
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, "INSERT INTO sessions VALUES (1,'audit',100,3,1,1,1,0,0,0,1)"); err != nil {
		t.Fatal(err)
	}
	rows, err := History(ctx, path, "audit")
	if err != nil || len(rows) != 1 || len(rows[0].Teaching) != 0 {
		t.Fatal(rows, err)
	}
	if applied, err := storage.AppliedMigrations(ctx, db); err != nil || len(applied) != 1 {
		t.Fatal("preview migrated database", err)
	}
	p := PromptCounts{Context: "filter", Move: "predict", Shown: 2, Progress: 1}
	if err := Save(ctx, path, Session{Exercise: "audit", Commands: 4, Teaching: Teaching{p}}); err != nil {
		t.Fatal(err)
	}
	rows, err = History(ctx, path, "audit")
	if err != nil || len(rows) != 2 || rows[0].Teaching[0] != p || rows[1].Commands != 3 {
		t.Fatal(rows, err)
	}
	if err := Forget(ctx, path, "audit"); err != nil {
		t.Fatal(err)
	}
	if rows, err := History(ctx, path, "audit"); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
}

func TestTeachingValidation(t *testing.T) {
	for _, p := range []PromptCounts{
		{Context: "filter", Move: "private input", Shown: 1},
		{Context: "checks", Move: "match", Shown: 1},
		{Context: "checks", Move: "compare", Shown: 1, Progress: 1, Setbacks: 1},
		{Context: "shell", Move: "predict", Shown: 1, Setbacks: -1},
	} {
		if err := Save(t.Context(), filepath.Join(t.TempDir(), "test"), Session{Exercise: "a", Teaching: Teaching{p}}); err == nil {
			t.Fatal(p)
		}
	}
}

func TestTeachingPatterns(t *testing.T) {
	sample := func(ex string, good, bad int) Session {
		return Session{Exercise: ex, Teaching: Teaching{{Context: "filter", Move: "match", Shown: good + bad + 1, Progress: good, Setbacks: bad}}}
	}
	choices := []string{"match", "predict"}
	for _, tc := range []struct {
		name     string
		sessions []Session
		want     string
	}{
		{"single session", []Session{sample("a", 6, 0)}, ""},
		{"unresolved", []Session{sample("a", 1, 0), sample("a", 0, 0)}, ""},
		{"different exercises", []Session{sample("a", 1, 0), sample("b", 1, 0)}, ""},
		{"positive", []Session{sample("a", 1, 0), sample("a", 1, 0)}, "match"},
		{"rotate", []Session{sample("a", 0, 1), sample("a", 0, 1)}, "predict"},
		{"mixed", []Session{sample("a", 1, 0), sample("a", 0, 1)}, ""},
		{"expired", append(make([]Session, 10), sample("", 1, 0), sample("", 1, 0)), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			patterns := Plan(nil, tc.sessions, tc.sessions[0].Ended).Teaching[tc.sessions[0].Exercise]
			if got := patterns.Suggest("filter", "", choices); got != tc.want {
				t.Fatalf("%s: %+v", got, patterns)
			}
			if got := patterns.Suggest("shell", "", choices); got != "" {
				t.Fatal(got)
			}
		})
	}
}

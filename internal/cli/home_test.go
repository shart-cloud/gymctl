package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"gymctl/internal/arcade"
	"gymctl/internal/home"
)

func runHomeJSON(t *testing.T, h *practiceHarness, args ...string) home.Snapshot {
	t.Helper()
	outputFormat = "json"
	defer func() { outputFormat = "table" }()
	out, err := h.run(newHomeCmd(), args...)
	if err != nil {
		t.Fatal(err)
	}
	var snap home.Snapshot
	if err := json.Unmarshal([]byte(out), &snap); err != nil {
		t.Fatalf("decode %q: %v", out, err)
	}
	return snap
}

// treeState fingerprints every file under dir so tests can prove home wrote nothing.
func treeState(t *testing.T, dir string) map[string]string {
	t.Helper()
	state := map[string]string{}
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		state[path] = fmt.Sprintf("%s/%d", info.ModTime(), info.Size())
		return nil
	})
	return state
}

func TestHomePlainWithoutSession(t *testing.T) {
	h := newPracticeHarness(t)
	out, err := h.run(newHomeCmd(), "--plain")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"gymctl home · no profile · zz-practice",
		"Next: Practice 20m · ZZ-PRACTICE",
		"Run: gymctl practice 20m zz-practice",
		"Up first: practice-alpha",
		"Budget:    20m (default) · fits 2 exercises in 20m",
		"gymctl readiness zz-practice",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestHomeJSONFollowsPinnedSession(t *testing.T) {
	h := newPracticeHarness(t)
	prevNow := recommendationNow
	recommendationNow = func() time.Time { return h.now }
	t.Cleanup(func() { recommendationNow = prevNow })
	h.progress = filepath.Join(t.TempDir(), "pinned.yaml")
	if _, err := h.run(newDrillCmd(), "20m", "zz-practice", "--progress-file", h.progress); err != nil {
		t.Fatal(err)
	}
	// A different default learner file must not change the session's view.
	progressFile = filepath.Join(t.TempDir(), "other.yaml")

	snap := runHomeJSON(t, h)
	if snap.Session == nil || snap.Session.ProgressFile != h.progress || snap.Session.Position != 1 {
		t.Fatalf("session = %+v", snap.Session)
	}
	if len(snap.Plan) != 2 || snap.Plan[0].Exercise != snap.Session.Exercise || snap.Plan[0].Title == "" || snap.Plan[0].Reason == "" {
		t.Fatalf("pinned plan = %+v", snap.Plan)
	}
	if snap.Primary.ID != home.ActionResume || snap.Primary.Command != "gymctl resume" {
		t.Fatalf("primary before pass = %+v", snap.Primary)
	}

	h.pass(h.session().Items[0].Exercise)
	snap = runHomeJSON(t, h)
	if len(snap.Plan) != 1 || snap.Plan[0].Exercise != h.session().Items[1].Exercise || snap.Activity == nil || snap.Activity.Days[6].Seconds != 240 || snap.Activity.Independent != 1 {
		t.Fatalf("remaining plan = %+v, activity = %+v", snap.Plan, snap.Activity)
	}
	if !snap.Session.Verified || snap.Primary.ID != home.ActionAdvance || snap.Primary.Command != "gymctl practice --next" {
		t.Fatalf("after pass: session=%+v primary=%+v", snap.Session, snap.Primary)
	}
	if snap.Readiness == nil || snap.Readiness.Target != "zz-practice" {
		t.Fatalf("readiness = %+v", snap.Readiness)
	}
	if !slices.ContainsFunc(snap.Actions, func(a home.Action) bool {
		return a.ID == home.ActionReview && a.Command == "gymctl review"
	}) {
		t.Fatalf("missing review action: %+v", snap.Actions)
	}
}

func TestHomeProfileFlagConflictsWithSessionAsNote(t *testing.T) {
	h := newPracticeHarness(t)
	if _, err := h.run(newDrillCmd(), "20m", "zz-practice"); err != nil {
		t.Fatal(err)
	}
	snap := runHomeJSON(t, h, "--profile", "weekend")
	if snap.Primary.ID != home.ActionResume || len(snap.Notes) == 0 || !strings.Contains(snap.Notes[0], "pinned to profile") {
		t.Fatalf("primary=%+v notes=%v", snap.Primary, snap.Notes)
	}
}

func TestHomeIsReadOnly(t *testing.T) {
	h := newPracticeHarness(t)
	if _, err := h.run(newDrillCmd(), "20m", "zz-practice"); err != nil {
		t.Fatal(err)
	}
	h.pass(h.session().Items[0].Exercise)
	home := filepath.Dir(h.gymDir)
	before := treeState(t, home)
	if _, err := h.run(newHomeCmd(), "--plain"); err != nil {
		t.Fatal(err)
	}
	runHomeJSON(t, h)
	after := treeState(t, home)
	if len(before) != len(after) {
		t.Fatalf("home changed the file set: before=%d after=%d", len(before), len(after))
	}
	for path, stamp := range before {
		if after[path] != stamp {
			t.Errorf("home modified %s", path)
		}
	}
}

func TestHomeMissingCatalogAndBrokenState(t *testing.T) {
	h := newPracticeHarness(t)
	tasksDir = filepath.Join(t.TempDir(), "missing")
	if err := os.MkdirAll(filepath.Dir(h.progress), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.progress, []byte("exercises: [unclosed"), 0o644); err != nil {
		t.Fatal(err)
	}
	snap := runHomeJSON(t, h)
	if snap.CatalogReady || snap.Primary.ID != home.ActionSetup || snap.Primary.Command != "gymctl setup" {
		t.Fatalf("snap = %+v", snap)
	}
	if len(snap.Notes) < 2 {
		t.Fatalf("want catalog and learner-state notes, got %v", snap.Notes)
	}
}

func TestBareRootPrintsHelpWhenNotInteractive(t *testing.T) {
	newPracticeHarness(t)
	root := &cobra.Command{Use: "gymctl", RunE: runRoot}
	root.AddCommand(newHomeCmd())
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs(nil)
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Usage:") || !strings.Contains(out.String(), "home") {
		t.Fatalf("bare root output:\n%s", out.String())
	}
}

func TestRunHomeAction(t *testing.T) {
	h := newPracticeHarness(t)
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)

	if err := runHomeAction(cmd, home.Action{ID: home.ActionSetup, Label: "Install", Why: "clone it"}); err != nil || !strings.Contains(out.String(), "clone it") {
		t.Fatalf("advice action: %v %q", err, out.String())
	}
	if err := runHomeAction(cmd, home.Action{Args: []string{"nope"}, Command: "gymctl nope"}); err == nil {
		t.Fatal("unknown command should fail")
	}

	out.Reset()
	if err := runHomeAction(cmd, home.Action{Args: []string{"practice", "20m", "zz-practice"}, Command: "gymctl practice 20m zz-practice"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "→ gymctl practice 20m zz-practice") || len(h.launches) != 1 {
		t.Fatalf("practice handoff: launches=%v out=%q", h.launches, out.String())
	}
	for _, name := range []string{"practice", "resume", "progress", "readiness", "check", "review"} {
		if _, ok := homeCommands[name]; !ok {
			t.Errorf("home cannot hand off to %s", name)
		}
	}
}

func TestHomeOffersArcadeWithBests(t *testing.T) {
	h := newPracticeHarness(t)
	findArcade := func(snap home.Snapshot) home.Action {
		for _, a := range snap.Actions {
			if a.ID == home.ActionArcade {
				return a
			}
		}
		t.Fatalf("no arcade action in %+v", snap.Actions)
		return home.Action{}
	}
	if got := findArcade(runHomeJSON(t, h)); got.Command != "gymctl arcade" || !strings.Contains(got.Why, "Offline") {
		t.Fatalf("empty arcade action = %+v", got)
	}
	if err := arcade.RecordRun(h.gymDir, arcade.RunRecord{ID: "r1", Score: 1500, PacketsCleared: 2, CompletedAt: "2026-12-01T10:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	before := treeState(t, h.gymDir)
	got := findArcade(runHomeJSON(t, h))
	if !strings.Contains(got.Why, "Best score 1500 · last played 2026-12-01") {
		t.Fatalf("arcade why = %q", got.Why)
	}
	if after := treeState(t, h.gymDir); fmt.Sprint(before) != fmt.Sprint(after) {
		t.Fatal("home wrote to the gym dir while reading arcade progress")
	}
	if _, ok := homeCommands["arcade"]; !ok {
		t.Fatal("home cannot hand off to arcade")
	}
}

func TestRootRegistersArcade(t *testing.T) {
	sub, _, err := rootCmd.Find([]string{"arcade", "progress"})
	if err != nil || sub.Name() != "progress" || sub.Parent().Name() != "arcade" {
		t.Fatalf("arcade progress not reachable from root: %v", err)
	}
}

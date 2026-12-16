package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"gymctl/internal/agent"
	"gymctl/internal/exam"
	"gymctl/internal/focus"
)

func TestFocusPracticeLoop(t *testing.T) {
	h := newPracticeHarness(t)
	tasksDir = filepath.Join("..", "..", "tasks", "data-ops")
	const name = "shipping-audit"
	if out, err := h.run(newStartCmd(), name); err != nil {
		t.Fatalf("start: %v %s", err, out)
	}
	workspace := filepath.Join(h.gymDir, "workdir", name)
	read := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if _, err := h.run(newCheckCmd(), name); err == nil {
		t.Fatal("empty submission passed")
	}
	if _, err := os.Stat(h.progress + ".focus.json"); !os.IsNotExist(err) {
		t.Fatal("empty submission recorded as a miss")
	}
	primary := filepath.Join(workspace, "answer.txt")
	writeGymFile(t, primary, "weight_kg=99112233\n")
	if out, err := h.run(newCheckCmd(), name); err == nil || !strings.Contains(out, "gymctl focus shipping-audit") {
		t.Fatalf("miss: %v %s", err, out)
	}
	before := read(h.progress)
	snap := runHomeJSON(t, h)
	if len(snap.Actions) == 0 || snap.Actions[0].Command != "gymctl focus shipping-audit" {
		t.Fatalf("missing home action: %+v", snap)
	}
	ev, err := loadCoachEvidence(t.Context(), name)
	if err != nil || ev.FocusMisses != 1 || ev.FocusField != "weight_kg" {
		t.Fatalf("coach evidence: %+v %v", ev, err)
	}
	if strings.Contains(agent.FormatAttemptEvidence(ev), "99112233") || strings.Contains(read(h.progress+".focus.json"), "99112233") {
		t.Fatal("learner answer leaked")
	}
	run := func(args ...string) string {
		t.Helper()
		out, err := h.run(newFocusCmd(), args...)
		if err != nil {
			t.Fatalf("%v: %v %s", args, err, out)
		}
		return out
	}
	start := func(review bool) string {
		t.Helper()
		outputFormat = "json"
		out := run(name)
		var r focusResult
		if err := json.Unmarshal([]byte(out), &r); err != nil || r.Field != "weight_kg" || r.Workspace == "" || strings.Contains(out, "seed") {
			t.Fatalf("start: %v %s", err, out)
		}
		if next := run(name); next != out {
			t.Fatalf("resume changed: %s", next)
		}
		outputFormat = "table"
		manifest := read(filepath.Join(r.Workspace, "artifacts", "manifest.txt"))
		if strings.Contains(manifest, "|") != review {
			t.Fatalf("review %t: %s", review, manifest)
		}
		return r.Workspace
	}
	solve := func(dir string) string {
		t.Helper()
		manifest := read(filepath.Join(dir, "artifacts", "manifest.txt"))
		depot := strings.Fields(read(filepath.Join(dir, "artifacts", "dispatch.txt")))[1]
		total := 0
		for _, line := range strings.Split(strings.TrimSpace(manifest), "\n")[1:] {
			row := strings.Split(line, ",")
			if len(row) == 1 {
				parts := strings.Split(line, "|")
				row = []string{parts[2], parts[0], parts[3], parts[1]}
			}
			if row[0] == depot && row[1] == "shipped" {
				count, _ := strconv.Atoi(row[2])
				weight, _ := strconv.Atoi(row[3])
				total += count * weight
			}
		}
		writeGymFile(t, filepath.Join(dir, "answer.txt"), fmt.Sprint(total))
		return run(name, "--check")
	}
	first := start(false)
	if _, err := h.run(newFocusCmd(), name, "--check"); err == nil {
		t.Fatal("blank repetition passed")
	}
	writeGymFile(t, filepath.Join(first, "answer.txt"), "0")
	if out, err := h.run(newFocusCmd(), name, "--check"); err == nil || !strings.Contains(out, "Compare kg_each") {
		t.Fatalf("cue: %v %s", err, out)
	}
	if out := solve(first); !strings.Contains(out, "Corrected") {
		t.Fatal(out)
	}
	fresh := start(false)
	if fresh == first {
		t.Fatal("reused workspace")
	}
	if out := solve(fresh); !strings.Contains(out, "Review after") {
		t.Fatal(out)
	}
	if out := run("--due"); !strings.Contains(out, "No focus") {
		t.Fatal(out)
	}
	h.now = h.now.Add(24 * time.Hour)
	if out := run("--due"); !strings.Contains(out, "--field weight_kg") {
		t.Fatal(out)
	}
	oldClock := recommendationNow
	t.Cleanup(func() { recommendationNow = oldClock })
	recommendationNow = func() time.Time { return h.now }
	if snap := runHomeJSON(t, h); len(snap.Actions) == 0 || !strings.Contains(snap.Actions[0].Why, "review is due") {
		t.Fatalf("missing due action: %+v", snap)
	}
	if out := solve(start(true)); !strings.Contains(out, "Delayed review passed") {
		t.Fatal(out)
	}
	if out := run(name, "--status"); !strings.Contains(out, "reviewed") || strings.Contains(out, "cartons · practice") {
		t.Fatal(out)
	}
	ev, err = loadCoachEvidence(t.Context(), name)
	if err != nil || !strings.Contains(agent.FormatAttemptEvidence(ev), "Delayed review passed") {
		t.Fatalf("review evidence: %+v %v", ev, err)
	}
	if read(h.progress) != before || read(primary) != "weight_kg=99112233\n" {
		t.Fatal("repetitions changed primary progress or answers")
	}
}

func TestFocusExamAndCorruptHistory(t *testing.T) {
	h := newPracticeHarness(t)
	s := &exam.Session{ID: "active", Status: exam.StatusActive}
	if err := exam.SaveSession(h.gymDir, s); err != nil {
		t.Fatal(err)
	}
	if err := exam.SetActiveSession(h.gymDir, s.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.run(newFocusCmd(), "--due"); err == nil || !strings.Contains(err.Error(), "active exam") {
		t.Fatal(err)
	}
	if err := exam.ClearActiveSession(h.gymDir); err != nil {
		t.Fatal(err)
	}
	writeGymFile(t, h.progress+".focus.json", `{"version":2}`)
	if _, err := focus.Load(h.progress); err == nil {
		t.Fatal("accepted unsupported history")
	}
}

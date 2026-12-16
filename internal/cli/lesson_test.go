package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"gymctl/internal/learner"
)

func TestLessonAcrossSessions(t *testing.T) {
	h := newPracticeHarness(t)
	tasksDir = filepath.Join("..", "..", "tasks", "data-ops")
	outputFormat = "json"
	run := func(args ...string) string {
		t.Helper()
		out, err := h.run(newLessonCmd(), args...)
		if err != nil {
			t.Fatalf("%v: %v %s", args, err, out)
		}
		return out
	}
	if out := run("--plan"); !strings.Contains(out, "baseline") {
		t.Fatal(out)
	}
	if _, err := os.Stat(filepath.Dir(h.progress)); !os.IsNotExist(err) {
		t.Fatal("plan wrote state")
	}
	for range 2 {
		if err := learner.Save(t.Context(), h.progress, learner.Session{Exercise: "venue-settlement", Ended: h.now, Commands: 4, Longest: 3, Nonzero: 3, Teaching: learner.Teaching{{Context: "shell", Move: "predict", Shown: 1, Progress: 1}}}); err != nil {
			t.Fatal(err)
		}
	}
	ev, err := loadCoachEvidence(t.Context(), "venue-settlement")
	if err != nil || ev.Reflection == "" || !strings.Contains(ev.Teaching, "predict") {
		t.Fatal(ev, err)
	}
	out := run()
	var r focusResult
	if err := json.Unmarshal([]byte(out), &r); err != nil || r.Lesson == nil || r.Lesson.Kind != "reflect" || r.Field != "tickets" {
		t.Fatal(err, out)
	}
	data, err := os.ReadFile(filepath.Join(r.Workspace, "artifacts", "tickets.txt"))
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, line := range strings.Split(string(data), "\n") {
		row := strings.Fields(line)
		if len(row) == 5 && row[2] != "Dusk" && row[3] == "paid" {
			n, err := strconv.Atoi(row[4])
			if err != nil {
				t.Fatal(err)
			}
			count += n
		}
	}
	writeGymFile(t, filepath.Join(r.Workspace, "answer.txt"), fmt.Sprint(count))
	out = run("--check")
	if !strings.Contains(out, `"kind":"transfer"`) || !strings.Contains(out, "shipping-audit") {
		t.Fatal(out)
	}
	out, err = h.run(newLearnerCmd())
	if err != nil || strings.Contains(out, r.Workspace) || strings.Contains(out, "seed") || !strings.Contains(out, "returnsToZero") || !strings.Contains(out, `"resolvedSessions":2`) {
		t.Fatal(out, err)
	}
	if _, err := h.run(newLearnerCmd(), "venue-settlement", "--forget"); err != nil {
		t.Fatal(err)
	}
	if out := run("--plan"); !strings.Contains(out, "transfer") || strings.Contains(out, "nonzero") {
		t.Fatal(out)
	}
}

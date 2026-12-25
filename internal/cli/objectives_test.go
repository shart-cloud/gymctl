package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gymctl/internal/progress"
)

const objectivesExamYAML = `apiVersion: gym.jerry.io/v1
kind: Exam
metadata:
  id: zz-cert
  name: Practice Certification
spec:
  durationMinutes: 60
  defaultBackend: local
  allowedTracks: [zz-cert, zz-course]
  objectiveAliases:
    "zz-course:3": "2"
  domains:
    - id: "1"
      name: Packets
      weight: 50
      objectives:
        - id: "1.1"
          title: Decode headers
    - id: "2"
      name: Detection
      weight: 50
      objectives:
        - id: "2.1"
          title: Triage alerts
`

func newObjectivesHarness(t *testing.T) *practiceHarness {
	t.Helper()
	h := newPracticeHarness(t)
	examDir := filepath.Join(filepath.Dir(tasksDir), "exams", "zz-cert")
	if err := os.MkdirAll(examDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(examDir, "exam.yaml"), []byte(objectivesExamYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	tasks := []struct{ name, track, objective string }{
		{"cert-headers-1", "zz-cert", "1.1"},
		{"cert-headers-2", "zz-cert", "1.1"},
		{"cert-headers-3", "zz-cert", "1.1"},
		{"course-rules-1", "zz-course", "3.2"},
		{"course-unmapped", "zz-course", "9.1"},
	}
	for i, task := range tasks {
		dir := filepath.Join(tasksDir, task.name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		spec := fmt.Sprintf(`apiVersion: gym.jerry.io/v1
kind: Exercise
metadata:
  name: %s
  title: %s
  track: %s
  order: %d
  gxObjective: "%s"
spec:
  difficulty: beginner
  estimatedTime: 10m
  points: 10
  description: test exercise
  environment:
    type: local
  checks:
    - name: ok
      type: script
      script: "true"
  hints:
    - cost: 0
      content: hint
`, task.name, task.name, task.track, i+1, task.objective)
		if err := os.WriteFile(filepath.Join(dir, "task.yaml"), []byte(spec), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	prevNow := recommendationNow
	t.Cleanup(func() { recommendationNow = prevNow })
	recommendationNow = func() time.Time { return h.now }
	return h
}

type objectivesJSON struct {
	Mastered   int
	Practiced  int
	NotStarted int
	Objectives []objectiveSummary
	Crosswalk  []objectiveCrosswalk
}

func (h *practiceHarness) objectives(track string) objectivesJSON {
	h.t.Helper()
	out, err := h.run(newObjectivesCmd(), track, "--output", "json")
	var got objectivesJSON
	if err != nil || json.Unmarshal([]byte(out), &got) != nil {
		h.t.Fatalf("objectives: %v\n%s", err, out)
	}
	return got
}

func TestObjectiveMasteryNeedsAMajorityOfExamReadyTasks(t *testing.T) {
	h := newObjectivesHarness(t)

	if got := h.objectives("zz-cert"); got.Mastered != 0 || got.Practiced != 0 || got.NotStarted != 2 {
		t.Fatalf("fresh learner: %+v", got)
	}

	// One quick solve of one task: practiced, and that task is not exam-ready.
	h.pass("cert-headers-1")
	got := h.objectives("zz-cert")
	if o := got.Objectives[0]; o.ID != "1.1" || o.Status != "practiced" || o.TasksReady != 0 || o.TasksNeeded != 2 {
		t.Fatalf("after one solve: %+v", o)
	}

	// The same task solved again: exam-ready, but one of three tasks.
	h.pass("cert-headers-1")
	if o := h.objectives("zz-cert").Objectives[0]; o.Status != "practiced" || o.TasksReady != 1 {
		t.Fatalf("one exam-ready task of three must not master the objective: %+v", o)
	}

	// A second task exam-ready: two of three is the clear majority.
	h.pass("cert-headers-2")
	h.pass("cert-headers-2")
	got = h.objectives("zz-cert")
	if o := got.Objectives[0]; o.Status != "mastered" || o.TasksReady != 2 || got.Mastered != 1 {
		t.Fatalf("two exam-ready tasks of three should master the objective: %+v", o)
	}

	// Mastery lapses when the reviews fall overdue.
	h.now = h.now.AddDate(0, 3, 0)
	if o := h.objectives("zz-cert").Objectives[0]; o.Status != "practiced" || o.TasksReady != 0 {
		t.Fatalf("rusty tasks must not keep the objective mastered: %+v", o)
	}
}

func TestObjectiveMasteryThreshold(t *testing.T) {
	want := map[int]int{0: 0, 1: 1, 2: 2, 3: 2, 4: 3, 5: 4, 6: 4, 9: 6}
	for n, need := range want {
		if got := objectiveMasteryThreshold(n); got != need {
			t.Errorf("objectiveMasteryThreshold(%d) = %d, want %d", n, got, need)
		}
	}
}

func TestObjectivesShowCrosswalkDrillsAtDomainLevel(t *testing.T) {
	h := newObjectivesHarness(t)

	got := h.objectives("zz-cert")
	if len(got.Crosswalk) != 1 || got.Crosswalk[0].Domain != "Detection" || len(got.Crosswalk[0].Tasks) != 1 {
		t.Fatalf("crosswalk = %+v, want the mapped course drill under Detection only", got.Crosswalk)
	}
	if task := got.Crosswalk[0].Tasks[0]; task.Name != "course-rules-1" || task.Track != "zz-course" || task.Objective != "3.2" || task.Status != "not-started" {
		t.Fatalf("crosswalk task = %+v", task)
	}
	// A crosswalk drill never changes an objective's own status or tasks.
	if o := got.Objectives[1]; o.ID != "2.1" || o.Status != "not-started" || len(o.Tasks) != 0 {
		t.Fatalf("objective 2.1 = %+v, want untouched by the crosswalk drill", o)
	}

	out, err := h.run(newObjectivesCmd(), "zz-cert")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Crosswalk drills for this domain (other tracks, not counted toward objectives):",
		"[zz-course] course-rules-1 (not-started)",
		"Tasks: none of its own yet; practise with the domain's crosswalk drills above",
		"Exam-ready: 0/3 (mastered at 2)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("table is missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "course-unmapped") || strings.Contains(out, "Tasks: none yet") {
		t.Errorf("table shows an unmapped drill or hides the crosswalk:\n%s", out)
	}
	packets := out[strings.Index(out, "Packets"):strings.Index(out, "Detection")]
	if strings.Contains(packets, "Crosswalk") {
		t.Errorf("a domain without crosswalk drills must not list any:\n%s", packets)
	}

	// The source track itself has no crosswalk section.
	if got := h.objectives("zz-course"); len(got.Crosswalk) != 0 {
		t.Fatalf("plain track crosswalk = %+v", got.Crosswalk)
	}
}

func TestCrosswalkStatusFollowsProgress(t *testing.T) {
	h := newObjectivesHarness(t)
	pf := &progress.File{Version: progress.CurrentVersion, Exercises: map[string]progress.ExerciseStatus{
		"course-rules-1": {Status: "completed", CompletedAt: h.now.Format(time.RFC3339)},
	}}
	if err := progress.Save(h.progress, pf); err != nil {
		t.Fatal(err)
	}
	if task := h.objectives("zz-cert").Crosswalk[0].Tasks[0]; task.Status != "completed" {
		t.Fatalf("crosswalk task status = %q, want completed", task.Status)
	}
}

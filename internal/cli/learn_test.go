package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"gymctl/internal/focus"
)

func TestGuidedInstruction(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("PTY demonstration requires Unix")
	}
	h := newPracticeHarness(t)
	tasksDir = filepath.Join("..", "..", "tasks", "data-ops")
	outputFormat = "json"
	run := guidedCommand(t, h)
	const goal = "teach me weighted totals in CSV"
	if g := run(false, goal, "--plan"); g.Skill != "row-filtering" {
		t.Fatal(g)
	}
	if _, err := os.Stat(h.progress + ".focus.json"); !os.IsNotExist(err) {
		t.Fatal("preview wrote learner state")
	}
	g := run(false, goal)
	n, _ := solveGeneratedOrders(t, g)
	answer := filepath.Join(g.Workspace, "answer.txt")
	writeGymFile(t, answer, fmt.Sprint(n))
	demo := run(false, "--demo")
	if demo.Workspace != g.Workspace || len(demo.Demo) != 3 || demo.Demo[2].Output != "5" {
		t.Fatal(demo)
	}
	if got := run(false, "--check"); got.Outcome != "assisted" || got.Following.Field != "units" {
		t.Fatal(got)
	}
	fresh := run(false)
	if fresh.Workspace == g.Workspace {
		t.Fatal("old data reused")
	}
	n, _ = solveGeneratedOrders(t, fresh)
	writeGymFile(t, filepath.Join(fresh.Workspace, "answer.txt"), fmt.Sprint(n))
	if got := run(false, "--check"); got.Following.Field != "amount" {
		t.Fatal(got)
	}
	combined := run(false)
	n, total := solveGeneratedOrders(t, combined)
	answer = filepath.Join(combined.Workspace, "answer.txt")
	writeGymFile(t, answer, "0")
	if got := run(true, "--check"); !strings.Contains(got.Feedback, "--probe") {
		t.Fatal(got)
	}
	writeGymFile(t, filepath.Join(combined.Workspace, "checkpoint.txt"), fmt.Sprint(n))
	if got := run(false, "--probe"); got.Outcome != "probe-passed" {
		t.Fatal(got)
	}
	writeGymFile(t, answer, fmt.Sprint(total))
	if got := run(false, "--check"); got.Outcome != "corrected" {
		t.Fatal(got)
	}
	b, err := focus.Load(h.progress)
	if err != nil || b.For(g.Design.Name()).Fields["units"].ProbePasses != 1 {
		t.Fatal(b, err)
	}
	h.now = h.now.Add(24 * time.Hour)
	if _, err := h.run(newLearnCmd(), "--demo"); err == nil {
		t.Fatal("delayed review allowed demonstration")
	}
	review := run(false)
	if review.Step.Kind != "review" {
		t.Fatal(review)
	}
	if _, err := os.Stat(h.progress); !os.IsNotExist(err) {
		t.Fatal("guided steps changed full progress")
	}
}

func TestGoalCoachDesign(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	h := newPracticeHarness(t)
	bin := t.TempDir()
	fake := filepath.Join(bin, "claude")
	writeGymFile(t, fake, `#!/bin/sh
case "$*" in
 *retries=*) printf '%s\n' '{"type":"result","result":"demo"}';exit 0;;
esac
printf '%s\n' '{"type":"result","result":"{\"skill\":\"weighted-totals\",\"theme\":\"printing\",\"layout\":\"pipe\",\"rows\":9}"}'
`)
	if err := os.Chmod(fake, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	writeGymFile(t, filepath.Join(h.gymDir, "config.yaml"), "agent: {backend: claude}\n")
	out, err := h.run(newLearnCmd(), "practice invoices", "--coach", "--plan")
	if err != nil || !strings.Contains(out, "printing") {
		t.Fatal(err, out)
	}
	g := guidedStep{Skill: "row-filtering"}
	g.intervene(t.Context(), true, 1, "")
	if g.Intervention != "demo" || !strings.Contains(g.Feedback, "--demo") {
		t.Fatal(g)
	}
}

func TestFailedProbeQueuesPrerequisite(t *testing.T) {
	h := newPracticeHarness(t)
	outputFormat = "json"
	run := guidedCommand(t, h)
	first := run(false, "calculate weighted totals")
	count, _ := solveGeneratedOrders(t, first)
	writeGymFile(t, filepath.Join(first.Workspace, "answer.txt"), fmt.Sprint(count))
	run(false, "--check")
	second := run(false)
	writeGymFile(t, filepath.Join(second.Workspace, "answer.txt"), "0")
	run(true, "--check")
	writeGymFile(t, filepath.Join(second.Workspace, "checkpoint.txt"), "0")
	if r := run(true, "--probe"); r.Outcome != "probe-missed" {
		t.Fatal(r)
	}
	_, total := solveGeneratedOrders(t, second)
	writeGymFile(t, filepath.Join(second.Workspace, "answer.txt"), fmt.Sprint(total))
	if r := run(false, "--check"); r.Following == nil || r.Following.Field != "units" {
		t.Fatalf("missing isolated practice: %+v", r)
	}
}

func solveGeneratedOrders(t *testing.T, g guidedStep) (int, int) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(g.Workspace, "artifacts", "orders.txt"))
	if err != nil {
		t.Fatal(err)
	}
	count, total := 0, 0
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n")[1:] {
		p := strings.Split(line, ",")
		if p[0] == "sample" || p[1] != "sold" {
			continue
		}
		n, _ := strconv.Atoi(p[2])
		price, _ := strconv.Atoi(p[3])
		count += n
		total += n * price
	}
	return count, total
}

func guidedCommand(t *testing.T, h *practiceHarness) func(bool, ...string) guidedStep {
	return func(wantErr bool, args ...string) guidedStep {
		t.Helper()
		cmd := newLearnCmd()
		cmd.SilenceErrors, cmd.SilenceUsage = true, true
		out, err := h.run(cmd, args...)
		if (err != nil) != wantErr {
			t.Fatalf("%v: %v %s", args, err, out)
		}
		var result guidedStep
		if err := json.Unmarshal([]byte(out), &result); err != nil {
			t.Fatal(out, err)
		}
		return result
	}
}

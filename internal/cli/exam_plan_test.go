package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	internalexam "gymctl/internal/exam"
	"gymctl/internal/progress"
	"gymctl/internal/scenario"
	"gymctl/internal/telemetry"
)

func examEntry(name, track, objective, estimated string) scenario.CatalogEntry {
	return scenario.CatalogEntry{Exercise: &scenario.Exercise{
		Metadata: scenario.ExerciseMeta{Name: name, Title: name, Track: track, GXObjective: objective},
		Spec: scenario.ExerciseSpec{
			EstimatedTime: estimated,
			Environment:   scenario.EnvironmentSpec{Type: "local"},
		},
	}}
}

// gxIAPool builds a GX-IA pool with native tasks per domain and sec503
// crosswalk tasks per domain. sec503 sections map onto GX-IA domains through
// the exam's objectiveAliases: 2.1->1, 2.x->2, 3->3, 4.x->4, 5->5, 4.1->6, 1->7.
func gxIAPool(nativePerDomain, crosswalkPerDomain int) []scenario.CatalogEntry {
	crosswalkObjective := map[int]string{1: "2.1", 2: "2.3", 3: "3.1", 4: "4.2", 5: "5.2", 6: "4.1", 7: "1.3"}
	var pool []scenario.CatalogEntry
	for domain := 1; domain <= 7; domain++ {
		for i := range nativePerDomain {
			pool = append(pool, examEntry(fmt.Sprintf("gx-ia-d%d-%02d", domain, i), "gx-ia", fmt.Sprintf("%d.1", domain), "20m"))
		}
		for i := range crosswalkPerDomain {
			pool = append(pool, examEntry(fmt.Sprintf("sec503-d%d-%02d", domain, i), "sec503", crosswalkObjective[domain], "25m"))
		}
	}
	return pool
}

func gxIADef(t *testing.T) internalexam.Definition {
	t.Helper()
	def, ok := internalexam.BuiltIn("gx-ia")
	if !ok {
		t.Fatal("expected built-in gx-ia exam definition")
	}
	return def
}

func planNames(plan examPlan) []string {
	names := make([]string, 0, len(plan.Selected))
	for _, entry := range plan.Selected {
		names = append(names, entry.Exercise.Metadata.Name)
	}
	return names
}

func TestPlanExamSelectsExactlyTargetChallenges(t *testing.T) {
	def := gxIADef(t)
	tests := []struct {
		name     string
		pool     []scenario.CatalogEntry
		count    int
		duration int
		balanced bool
		want     int
	}{
		{name: "target from the exam definition", pool: gxIAPool(2, 6), duration: 240, balanced: true, want: 25},
		{name: "count flag overrides the target", pool: gxIAPool(2, 6), count: 10, duration: 240, balanced: true, want: 10},
		{name: "count above the default target", pool: gxIAPool(2, 6), count: 40, duration: 240, balanced: true, want: 40},
		{name: "estimated time does not limit selection", pool: gxIAPool(0, 6), duration: 60, balanced: true, want: 25},
		{name: "without domain balancing", pool: gxIAPool(2, 6), duration: 240, balanced: false, want: 25},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plan := planExam(tt.pool, def, tt.count, tt.duration, 42, tt.balanced)
			if len(plan.Selected) != tt.want {
				t.Fatalf("selected %d questions, want %d", len(plan.Selected), tt.want)
			}
			if plan.Shortfall != "" {
				t.Fatalf("unexpected shortfall: %s", plan.Shortfall)
			}
			seen := map[string]bool{}
			for _, name := range planNames(plan) {
				if seen[name] {
					t.Fatalf("question %s selected twice", name)
				}
				seen[name] = true
			}
		})
	}
}

func TestPlanExamReportsShortfall(t *testing.T) {
	def := gxIADef(t)
	plan := planExam(gxIAPool(1, 1), def, 0, 240, 7, true)
	if len(plan.Selected) != 14 {
		t.Fatalf("selected %d questions, want all 14 available", len(plan.Selected))
	}
	for _, want := range []string{"only 14 of the 25 target challenges", "gx-ia", "14 questions", "17m08s"} {
		if !strings.Contains(plan.Shortfall, want) {
			t.Errorf("shortfall %q is missing %q", plan.Shortfall, want)
		}
	}
	if plan.Target != 25 {
		t.Fatalf("Target = %d, want 25", plan.Target)
	}
}

func TestPlanExamFollowsDomainWeights(t *testing.T) {
	def := gxIADef(t)
	for _, seed := range []int64{1, 2, 3, 99, 20261224} {
		plan := planExam(gxIAPool(2, 8), def, 0, 240, seed, true)
		counts := examDomainCounts(plan.Selected, def)
		total := 0
		for _, domain := range def.Domains {
			got := counts[domain.Name]
			total += got
			// 25 seats over weights 14/14/14/15/15/14/14: every domain gets 3
			// or 4, and the two heavier domains are never the short ones.
			if got < 3 || got > 4 {
				t.Fatalf("seed %d: %s has %d questions, want 3 or 4 (%v)", seed, domain.Name, got, counts)
			}
			if domain.Weight == 15 && got != 4 {
				t.Fatalf("seed %d: heavier domain %s has %d questions, want 4", seed, domain.Name, got)
			}
		}
		if total != 25 {
			t.Fatalf("seed %d: %d questions across domains, want 25", seed, total)
		}
	}
}

func TestApportionByWeight(t *testing.T) {
	tests := []struct {
		name     string
		total    int
		weights  []int
		capacity []int
		want     []int
	}{
		{name: "proportional", total: 10, weights: []int{60, 30, 10}, capacity: []int{99, 99, 99}, want: []int{6, 3, 1}},
		{name: "full domain passes its share on", total: 10, weights: []int{60, 30, 10}, capacity: []int{2, 99, 99}, want: []int{2, 6, 2}},
		{name: "empty domain", total: 6, weights: []int{50, 50, 50}, capacity: []int{0, 99, 99}, want: []int{0, 3, 3}},
		{name: "pool smaller than total", total: 10, weights: []int{1, 1}, capacity: []int{2, 3}, want: []int{2, 3}},
		{name: "tie goes to the lower tie rank", total: 1, weights: []int{5, 5}, capacity: []int{9, 9}, want: []int{0, 1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tieOrder := make([]int, len(tt.weights))
			for i := range tieOrder {
				tieOrder[i] = len(tieOrder) - i // last group wins ties
			}
			if got := apportionByWeight(tt.total, tt.weights, tt.capacity, tieOrder); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("apportionByWeight = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestPlanExamIsDeterministicUnderSeed(t *testing.T) {
	def := gxIADef(t)
	pool := gxIAPool(2, 8)
	first := planExam(pool, def, 0, 240, 1234, true)
	// The same seed gives the same questions in the same order, whatever
	// order the catalog happened to list them in.
	reversed := make([]scenario.CatalogEntry, len(pool))
	for i, entry := range pool {
		reversed[len(pool)-1-i] = entry
	}
	second := planExam(reversed, def, 0, 240, 1234, true)
	if !reflect.DeepEqual(planNames(first), planNames(second)) {
		t.Fatalf("same seed gave different exams:\n%v\n%v", planNames(first), planNames(second))
	}
	if !reflect.DeepEqual(first.PaceSeconds, second.PaceSeconds) {
		t.Fatalf("same seed gave different pace targets")
	}
	other := planExam(pool, def, 0, 240, 4321, true)
	if reflect.DeepEqual(planNames(first), planNames(other)) {
		t.Fatalf("different seeds gave the same exam: %v", planNames(first))
	}
}

func TestPlanExamPaceTargetsSumToDuration(t *testing.T) {
	def := gxIADef(t)
	pool := gxIAPool(2, 6)
	// Uneven estimates, including ones that do not divide the clock evenly.
	for i, entry := range pool {
		entry.Exercise.Spec.EstimatedTime = []string{"10m", "12m", "25m", "45m", "7m"}[i%5]
	}
	for _, duration := range []int{240, 120, 97, 1} {
		for _, count := range []int{0, 7, 13} {
			plan := planExam(pool, def, count, duration, 5, true)
			if len(plan.PaceSeconds) != len(plan.Selected) {
				t.Fatalf("%d pace targets for %d questions", len(plan.PaceSeconds), len(plan.Selected))
			}
			var sum int64
			for _, pace := range plan.PaceSeconds {
				sum += pace
			}
			if sum != int64(duration)*60 {
				t.Fatalf("duration %dm, count %d: pace targets sum to %ds, want %ds", duration, count, sum, duration*60)
			}
		}
	}

	even := examPaceTargets(gxIAPool(4, 0)[:25], 240)
	for i, pace := range even {
		if pace != 576 {
			t.Fatalf("pace[%d] = %ds, want 576s (9m36s) for 25 equal questions in 240 minutes", i, pace)
		}
	}

	mixed := []scenario.CatalogEntry{examEntry("short", "gx-ia", "1.1", "20m"), examEntry("long", "gx-ia", "1.1", "40m")}
	if pace := examPaceTargets(mixed, 60); pace[0] != 1200 || pace[1] != 2400 {
		t.Fatalf("pace = %v, want the 40m task to get twice the 20m task's share", pace)
	}
}

func TestPlanExamPrefersNativeTrackWithinADomain(t *testing.T) {
	def := gxIADef(t)
	// Every domain can be filled by its own track alone.
	plan := planExam(gxIAPool(5, 5), def, 0, 240, 11, true)
	for _, name := range planNames(plan) {
		if !strings.HasPrefix(name, "gx-ia-") {
			t.Fatalf("crosswalked %s selected although the native track could fill every domain", name)
		}
	}
	// With too few native tasks, all of them are used and crosswalked drills
	// make up the rest of each domain's share.
	plan = planExam(gxIAPool(1, 8), def, 0, 240, 11, true)
	native := 0
	for _, name := range planNames(plan) {
		if strings.HasPrefix(name, "gx-ia-") {
			native++
		}
	}
	if native != 7 || len(plan.Selected) != 25 {
		t.Fatalf("selected %d native of %d questions, want all 7 native among 25", native, len(plan.Selected))
	}
}

func TestPlanExamWithoutTargetFitsDuration(t *testing.T) {
	def, ok := internalexam.BuiltIn("sec503")
	if !ok {
		t.Fatal("expected built-in sec503 exam definition")
	}
	var pool []scenario.CatalogEntry
	for i := range 30 {
		pool = append(pool, examEntry(fmt.Sprintf("sec503-%02d", i), "sec503", fmt.Sprintf("%d.1", i%6+1), "20m"))
	}
	plan := planExam(pool, def, 0, 120, 3, true)
	if plan.Target != 0 || len(plan.Selected) != 6 || plan.Shortfall != "" {
		t.Fatalf("auto-fit plan = %d questions (target %d, shortfall %q), want 6 x 20m in 120m", len(plan.Selected), plan.Target, plan.Shortfall)
	}
}

const examHarnessYAML = `apiVersion: gym.jerry.io/v1
kind: Exam
metadata:
  id: zz-exam
  name: Practice Exam
spec:
  durationMinutes: 30
  targetChallenges: 2
  passingScorePercent: 50
  defaultBackend: local
  allowedTracks: [zz-practice]
  domains:
    - id: "1"
      name: Everything
      weight: 100
`

func TestExamStartGivesCleanAttemptsAndUnopenedQuestionsScoreZero(t *testing.T) {
	h := newPracticeHarness(t)
	examDir := filepath.Join(filepath.Dir(tasksDir), "exams", "zz-exam")
	if err := os.MkdirAll(examDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(examDir, "exam.yaml"), []byte(examHarnessYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	// Answer files left behind by earlier practice in both workspaces.
	for _, name := range []string{"practice-alpha", "practice-beta"} {
		workDir, err := resolveWorkDir(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(workDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(workDir, "answer.txt"), []byte("stale=1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	out, err := h.run(newExamStartCmd(), "zz-exam", "--mode", "practice", "--seed", "9")
	if err != nil {
		t.Fatalf("exam start: %v\n%s", err, out)
	}
	for _, want := range []string{"Questions: 2", "15m00s per question", "Every question starts clean"} {
		if !strings.Contains(out, want) {
			t.Errorf("start output is missing %q:\n%s", want, out)
		}
	}
	session, err := internalexam.LoadActiveSession(h.gymDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(session.Questions) != 2 || !session.Questions[0].Visited || session.Questions[1].Visited {
		t.Fatalf("unexpected session: %+v", session.Questions)
	}
	var paceSum int64
	for i := range session.Questions {
		paceSum += session.PaceSecondsAt(i)
	}
	if paceSum != 30*60 {
		t.Fatalf("pace targets sum to %ds, want 1800s", paceSum)
	}
	// The opened question starts clean, with its earlier file kept in this
	// session's archive. The unopened one is not touched at all: it is never
	// graded, so nothing in it needs to move.
	openedDir, err := resolveWorkDir(session.Questions[0].Exercise)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(openedDir, "answer.txt")); !os.IsNotExist(err) {
		t.Fatalf("stale answer.txt still in the opened workspace (%v)", err)
	}
	archive := filepath.Join(openedDir, examArchiveName(session.ID))
	if data, err := os.ReadFile(filepath.Join(archive, "answer.txt")); err != nil || string(data) != "stale=1\n" {
		t.Fatalf("earlier answer.txt was not kept in %s: %q %v", archive, data, err)
	}
	if session.Questions[0].PriorWork != archive || !strings.Contains(out, archive) {
		t.Fatalf("the learner was not told where earlier work went: priorWork=%q\n%s", session.Questions[0].PriorWork, out)
	}
	unopenedDir, err := resolveWorkDir(session.Questions[1].Exercise)
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(unopenedDir, "answer.txt")); err != nil || string(data) != "stale=1\n" || session.Questions[1].PriorWork != "" {
		t.Fatalf("starting the exam touched a workspace that was never opened: %q %v", data, err)
	}

	// Both exercises' checks pass on their own, so only the session's record
	// of what was opened can keep the unopened question from earning credit.
	result, scorecard, reportPath, err := submitActiveExam(t.Context(), h.gymDir)
	if err != nil {
		t.Fatal(err)
	}
	opened, unopened := result.Questions[0], result.Questions[1]
	if !opened.Passed || unopened.Passed || unopened.ChecksPassed != 0 {
		t.Fatalf("opened = %+v, unopened = %+v; want only the opened question to score", opened, unopened)
	}
	if result.TotalScorePercent != 50 {
		t.Fatalf("score = %d%%, want 50%%", result.TotalScorePercent)
	}
	if !strings.Contains(scorecard, "NOT OPENED") || !strings.Contains(scorecard, "Never opened (scored zero):** 1") {
		t.Fatalf("scorecard does not mark the unopened question:\n%s", scorecard)
	}
	if data, err := os.ReadFile(reportPath); err != nil || string(data) != scorecard {
		t.Fatalf("scorecard file: %v", err)
	}
	pf, err := progress.Load(h.progress)
	if err != nil || len(pf.AttemptLog) != 1 || pf.AttemptLog[0].Exercise != opened.Exercise {
		t.Fatalf("attempt log = %+v, %v; want only the opened question", pf.AttemptLog, err)
	}
	tel, err := telemetry.Load(h.gymDir)
	if err != nil || len(tel.Events) != 1 || tel.Events[0].Kind != telemetry.EventExamPass || tel.Events[0].TargetSeconds != 900 {
		t.Fatalf("telemetry = %+v, %v; want one exam pass at the 900s pace target", tel.Events, err)
	}
}

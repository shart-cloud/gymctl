package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sigs.k8s.io/yaml"

	"gymctl/internal/config"
	internalexam "gymctl/internal/exam"
	"gymctl/internal/learning"
	"gymctl/internal/progress"
	"gymctl/internal/scenario"
)

func setupRecommendationTestEnv(t *testing.T, exercises []*scenario.Exercise, pf *progress.File, now time.Time) (gymDir string, tasksRoot string, progPath string) {
	t.Helper()

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	gymDir = filepath.Join(home, ".gym")
	if err := os.MkdirAll(gymDir, 0o755); err != nil {
		t.Fatal(err)
	}

	tasksRoot = filepath.Join(home, "tasks")
	for _, ex := range exercises {
		dir := filepath.Join(tasksRoot, ex.Metadata.Track, ex.Metadata.Name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		specDoc := map[string]any{
			"difficulty":           ex.Spec.Difficulty,
			"estimatedTime":        ex.Spec.EstimatedTime,
			"implementationStatus": ex.Spec.ImplementationStatus,
			"description":          ex.Spec.Description,
			"environment": map[string]any{
				"type": ex.Spec.Environment.Type,
			},
			"checks": []map[string]any{
				{
					"name":   "dummy-check",
					"type":   "script",
					"script": "true",
				},
			},
			"hints": []map[string]any{
				{
					"cost":    10,
					"content": "Check the docs.",
				},
			},
		}
		if len(ex.Spec.Prerequisites) > 0 {
			specDoc["prerequisites"] = ex.Spec.Prerequisites
		}
		if len(ex.Spec.Tags) > 0 {
			specDoc["tags"] = ex.Spec.Tags
		}
		doc := map[string]any{
			"apiVersion": ex.APIVersion,
			"kind":       ex.Kind,
			"metadata": map[string]any{
				"name":  ex.Metadata.Name,
				"title": ex.Metadata.Title,
				"track": ex.Metadata.Track,
				"week":  ex.Metadata.Week,
				"order": ex.Metadata.Order,
			},
			"spec": specDoc,
		}
		data, err := yaml.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "task.yaml"), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	progPath = filepath.Join(gymDir, "progress.yaml")
	if pf != nil {
		if err := progress.Save(progPath, pf); err != nil {
			t.Fatal(err)
		}
	}

	prevTasksDir := tasksDir
	prevProgressFile := progressFile
	prevOutputFormat := outputFormat
	prevOutputJSON := outputJSON
	prevNow := recommendationNow

	tasksDir = tasksRoot
	progressFile = progPath
	outputFormat = "table"
	outputJSON = false
	recommendationNow = func() time.Time { return now }

	t.Cleanup(func() {
		tasksDir = prevTasksDir
		progressFile = prevProgressFile
		outputFormat = prevOutputFormat
		outputJSON = prevOutputJSON
		recommendationNow = prevNow
	})

	return gymDir, tasksRoot, progPath
}

func testExercise(name, track string, week, order int, est string, implStatus string, prereqs []string, tags []string) *scenario.Exercise {
	return &scenario.Exercise{
		APIVersion: "gym.jerry.io/v1",
		Kind:       "Exercise",
		Metadata: scenario.ExerciseMeta{
			Name:  name,
			Title: "Exercise " + name,
			Track: track,
			Week:  week,
			Order: order,
		},
		Spec: scenario.ExerciseSpec{
			Difficulty:           "intermediate",
			EstimatedTime:        est,
			ImplementationStatus: implStatus,
			Description:          "Solve " + name,
			Prerequisites:        prereqs,
			Tags:                 tags,
			Environment:          scenario.EnvironmentSpec{Type: "local"},
		},
	}
}

func TestPracticePrefersExerciseThatFits(t *testing.T) {
	setupRecommendationTestEnv(t, []*scenario.Exercise{
		testExercise("long-first", "daily", 1, 1, "30m", "ready", nil, nil),
		testExercise("short-second", "daily", 1, 2, "5m", "ready", nil, nil),
	}, &progress.File{}, time.Now())
	out, err := runSub(t, newDrillCmd(), "daily", "10m", "--plan")
	if err != nil || !strings.Contains(out, "short-second") || strings.Contains(out, "long-first") {
		t.Fatalf("10-minute plan: %v %s", err, out)
	}
}

func TestUnifiedNextAndReadinessRecommendations(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

	exercises := []*scenario.Exercise{
		testExercise("01-leaf", "k8s-admin", 1, 1, "15m", "ready", nil, []string{"rbac"}),
		testExercise("02-etcd-boot", "k8s-admin", 1, 2, "20m", "ready", nil, []string{"etcd"}),
		testExercise("03-etcd-restore", "k8s-admin", 1, 3, "25m", "ready", []string{"02-etcd-boot"}, []string{"etcd"}),
		testExercise("04-scaffold-only", "k8s-admin", 1, 4, "15m", "scaffold", nil, []string{"etcd"}),
	}

	setupRecommendationTestEnv(t, exercises, &progress.File{
		Version:   progress.CurrentVersion,
		Exercises: map[string]progress.ExerciseStatus{},
	}, now)

	// 1. Readiness report excludes scaffold and locked exercises from ranked drills,
	// while keeping locked exercises in Total/Unseen metrics.
	report, ranked, err := computeReadinessReport("k8s-admin", false)
	if err != nil {
		t.Fatalf("computeReadinessReport: %v", err)
	}
	if report.Total != 3 || report.Unseen != 3 {
		t.Fatalf("readiness counts = total:%d unseen:%d, want total:3 unseen:3", report.Total, report.Unseen)
	}
	if len(ranked) != 2 {
		t.Fatalf("len(ranked) = %d, want 2 unlocked non-scaffold drills", len(ranked))
	}
	if ranked[0].Entry.Exercise.Metadata.Name != "02-etcd-boot" {
		t.Fatalf("top ranked drill = %q, want 02-etcd-boot (unlocks 03-etcd-restore)", ranked[0].Entry.Exercise.Metadata.Name)
	}
	if !strings.Contains(ranked[0].Reason, "unlocks 03-etcd-restore") {
		t.Fatalf("expected unlock explanation in reason, got %q", ranked[0].Reason)
	}
	for _, d := range ranked {
		if d.Entry.Exercise.Metadata.Name == "03-etcd-restore" || d.Entry.Exercise.Metadata.Name == "04-scaffold-only" {
			t.Fatalf("unexpected drill %q in ranked list", d.Entry.Exercise.Metadata.Name)
		}
	}

	// 2. `gymctl next --track k8s-admin` picks the EXACT same #1 exercise & reason!
	outputFormat = "json"
	cmd := newNextCmd()
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetArgs([]string{"--track", "k8s-admin"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("next execute: %v", err)
	}
	var nextResp nextResponseJSON
	if err := json.Unmarshal(buf.Bytes(), &nextResp); err != nil {
		t.Fatalf("unmarshal next json: %v (raw=%s)", err, buf.String())
	}
	if nextResp.Action != string(learning.NextActionStart) {
		t.Fatalf("next action = %q, want start", nextResp.Action)
	}
	if nextResp.Exercise != ranked[0].Entry.Exercise.Metadata.Name {
		t.Fatalf("next exercise = %q, readiness top = %q (must match)", nextResp.Exercise, ranked[0].Entry.Exercise.Metadata.Name)
	}
	if nextResp.Reason != ranked[0].Reason {
		t.Fatalf("next reason = %q, readiness reason = %q (must match)", nextResp.Reason, ranked[0].Reason)
	}
	if len(nextResp.Locked) != 1 || nextResp.Locked[0].Exercise != "03-etcd-restore" {
		t.Fatalf("unexpected locked list in next json: %+v", nextResp.Locked)
	}

	// 3. Including scaffolds brings 04-scaffold-only into readiness.
	reportWithScaffold, rankedWithScaffold, err := computeReadinessReport("k8s-admin", true)
	if err != nil {
		t.Fatalf("computeReadinessReport(includeScaffold=true): %v", err)
	}
	if reportWithScaffold.Total != 4 || len(rankedWithScaffold) != 3 {
		t.Fatalf("with scaffold: total=%d ranked=%d, want total=4 ranked=3", reportWithScaffold.Total, len(rankedWithScaffold))
	}
}

func TestUnifiedNextAndReadinessWithSkillMemoryAndTelemetry(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

	exercises := []*scenario.Exercise{
		testExercise("01-rbac", "k8s-admin", 1, 1, "15m", "ready", nil, []string{"rbac"}),
		testExercise("02-etcd", "k8s-admin", 1, 2, "20m", "ready", nil, []string{"etcd"}),
	}
	gymDir, _, _ := setupRecommendationTestEnv(t, exercises, &progress.File{
		Version: progress.CurrentVersion,
		Exercises: map[string]progress.ExerciseStatus{
			"01-rbac": {
				Status:            "completed",
				Attempts:          1,
				ColdPasses:        1,
				MedianColdSeconds: 500,
				LastAttemptAt:     now.Add(-20 * 24 * time.Hour).Format(time.RFC3339),
				StabilityDays:     5,
				NextReviewAt:      now.Add(-15 * 24 * time.Hour).Format(time.RFC3339),
			},
		},
	}, now)

	// Record a weak telemetry baseline for rbac under k8s-admin.
	telYAML := "version: 1\nevents:\n  - timestamp: \"2026-12-13T12:00:00Z\"\n    kind: check_fail\n    exercise: 01-rbac\n    track: k8s-admin\n    tags: [rbac]\n"
	if err := os.WriteFile(filepath.Join(gymDir, "telemetry.yaml"), []byte(telYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	report, ranked, err := computeReadinessReport("k8s-admin", false)
	if err != nil {
		t.Fatalf("computeReadinessReport: %v", err)
	}
	if report.Rusty != 1 || report.Unseen != 1 {
		t.Fatalf("readiness = rusty:%d unseen:%d, want 1/1", report.Rusty, report.Unseen)
	}
	if ranked[0].Entry.Exercise.Metadata.Name != "01-rbac" {
		t.Fatalf("top ranked = %q, want 01-rbac", ranked[0].Entry.Exercise.Metadata.Name)
	}
	if !strings.Contains(ranked[0].Reason, "weak rbac") || !strings.Contains(ranked[0].Reason, "rusty") {
		t.Fatalf("expected weak telemetry + rusty reason, got %q", ranked[0].Reason)
	}

	outputFormat = "json"
	cmd := newNextCmd()
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetArgs([]string{"--track", "k8s-admin"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("next execute: %v", err)
	}
	var resp nextResponseJSON
	if err := json.Unmarshal(buf.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.Exercise != ranked[0].Entry.Exercise.Metadata.Name || resp.Reason != ranked[0].Reason || resp.Priority != ranked[0].Priority {
		t.Fatalf("next diverged from readiness:\nnext:      %+v\nreadiness: %+v", resp, ranked[0])
	}
}

func TestNextPreservesResumeCompleteAndLockedBehavior(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

	t.Run("resumes in-progress exercise with explanation", func(t *testing.T) {
		exercises := []*scenario.Exercise{
			testExercise("ex-1", "k8s-fundamentals", 1, 1, "10m", "ready", nil, nil),
			testExercise("ex-2", "k8s-fundamentals", 1, 2, "10m", "ready", nil, nil),
		}
		setupRecommendationTestEnv(t, exercises, &progress.File{
			Version: progress.CurrentVersion,
			Exercises: map[string]progress.ExerciseStatus{
				"ex-2": {Status: "in_progress"},
			},
		}, now)

		cmd := newNextCmd()
		var buf bytes.Buffer
		cmd.SetOut(&buf)
		if err := cmd.Execute(); err != nil {
			t.Fatalf("next execute: %v", err)
		}
		out := buf.String()
		for _, want := range []string{"you have an exercise in progress.", "why:", "in progress", "Run: gymctl check ex-2"} {
			if !strings.Contains(out, want) {
				t.Fatalf("expected %q in output:\n%s", want, out)
			}
		}
	})

	t.Run("all complete in filtered track reports completion instead of locked", func(t *testing.T) {
		exercises := []*scenario.Exercise{
			testExercise("done-1", "track-done", 1, 1, "10m", "ready", nil, nil),
			testExercise("other-1", "track-other", 1, 1, "10m", "ready", nil, nil),
		}
		setupRecommendationTestEnv(t, exercises, &progress.File{
			Version: progress.CurrentVersion,
			Exercises: map[string]progress.ExerciseStatus{
				"done-1": {
					Status:            "completed",
					Attempts:          1,
					ColdPasses:        1,
					MedianColdSeconds: 300,
					LastAttemptAt:     now.Add(-2 * time.Hour).Format(time.RFC3339),
					StabilityDays:     10,
					NextReviewAt:      now.Add(9 * 24 * time.Hour).Format(time.RFC3339),
				},
			},
		}, now)

		cmd := newNextCmd()
		var buf bytes.Buffer
		cmd.SetOut(&buf)
		cmd.SetArgs([]string{"--track", "track-done"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("next execute: %v", err)
		}
		out := buf.String()
		if !strings.Contains(out, "all exercises complete. nice work.") {
			t.Fatalf("expected completion message for filtered track, got:\n%s", out)
		}
		if !strings.Contains(out, "Optional review: gymctl start done-1") {
			t.Fatalf("expected optional maintenance review hint, got:\n%s", out)
		}
	})

	t.Run("only locked exercises remain", func(t *testing.T) {
		exercises := []*scenario.Exercise{
			testExercise("locked-1", "track-lock", 1, 1, "10m", "ready", []string{"missing-prereq"}, nil),
		}
		setupRecommendationTestEnv(t, exercises, &progress.File{
			Version:   progress.CurrentVersion,
			Exercises: map[string]progress.ExerciseStatus{},
		}, now)

		cmd := newNextCmd()
		var buf bytes.Buffer
		cmd.SetOut(&buf)
		cmd.SetArgs([]string{"--track", "track-lock"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("next execute: %v", err)
		}
		out := buf.String()
		for _, want := range []string{"all available exercises are complete.", "1 exercise(s) remain locked", "locked-1", "[needs: missing-prereq]"} {
			if !strings.Contains(out, want) {
				t.Fatalf("expected %q in output:\n%s", want, out)
			}
		}
	})

	t.Run("unknown track prints empty message", func(t *testing.T) {
		exercises := []*scenario.Exercise{
			testExercise("ex-1", "k8s-fundamentals", 1, 1, "10m", "ready", nil, nil),
		}
		setupRecommendationTestEnv(t, exercises, &progress.File{Version: progress.CurrentVersion}, now)

		cmd := newNextCmd()
		var buf bytes.Buffer
		cmd.SetOut(&buf)
		cmd.SetArgs([]string{"--track", "does-not-exist"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("next execute: %v", err)
		}
		if !strings.Contains(buf.String(), `no exercises found for "does-not-exist"`) {
			t.Fatalf("unexpected output:\n%s", buf.String())
		}
	})
}

func TestNextRespectsProfileAndConfigTarget(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

	exercises := []*scenario.Exercise{
		testExercise("docker-01", "docker-basics", 1, 1, "10m", "ready", nil, nil),
		testExercise("k8s-01", "k8s-fundamentals", 1, 1, "10m", "ready", nil, nil),
		testExercise("cks-01", "cks", 1, 1, "15m", "ready", nil, []string{"cks-cluster-setup"}),
	}
	gymDir, _, _ := setupRecommendationTestEnv(t, exercises, &progress.File{
		Version:   progress.CurrentVersion,
		Exercises: map[string]progress.ExerciseStatus{},
	}, now)

	if err := os.WriteFile(filepath.Join(gymDir, config.Filename), []byte("practice:\n  target: k8s-fundamentals\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(config.ProfilesDir(gymDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.ProfilePath(gymDir, "sec"), []byte("practice:\n  target: cks\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	runJSON := func(args ...string) nextResponseJSON {
		t.Helper()
		outputFormat = "json"
		cmd := newNextCmd()
		var buf bytes.Buffer
		cmd.SetOut(&buf)
		cmd.SetArgs(args)
		if err := cmd.Execute(); err != nil {
			t.Fatalf("next %v: %v", args, err)
		}
		var resp nextResponseJSON
		if err := json.Unmarshal(buf.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		return resp
	}

	// Config practice.target scopes next to k8s-fundamentals (skipping docker-01).
	fromConfig := runJSON()
	if fromConfig.Exercise != "k8s-01" || fromConfig.TargetSource != config.SourceConfig {
		t.Fatalf("fromConfig = %+v, want k8s-01 from config", fromConfig)
	}

	// --profile overrides config.yaml target.
	fromProfile := runJSON("--profile", "sec")
	if fromProfile.Exercise != "cks-01" || fromProfile.TargetSource != config.SourceProfile {
		t.Fatalf("fromProfile = %+v, want cks-01 from profile", fromProfile)
	}

	// Explicit --track overrides both profile and config.
	fromFlag := runJSON("--profile", "sec", "--track", "docker-basics")
	if fromFlag.Exercise != "docker-01" || fromFlag.TargetSource != config.SourceFlag {
		t.Fatalf("fromFlag = %+v, want docker-01 from flag", fromFlag)
	}
}

func TestReadinessCommandFormatsAndAllLockedNote(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

	exercises := []*scenario.Exercise{
		testExercise("locked-only", "track-locked", 1, 1, "15m", "ready", []string{"missing-base"}, nil),
	}
	setupRecommendationTestEnv(t, exercises, &progress.File{
		Version:   progress.CurrentVersion,
		Exercises: map[string]progress.ExerciseStatus{},
	}, now)

	for _, tc := range []struct {
		format string
		want   string
	}{
		{"table", "No unlocked drills available"},
		{"markdown", "No unlocked drills available"},
		{"json", `"recommendedNext":[]`},
	} {
		t.Run(tc.format, func(t *testing.T) {
			cmd := newReadinessCmd()
			var buf bytes.Buffer
			cmd.SetOut(&buf)
			cmd.SetArgs([]string{"track-locked", "--output", tc.format})
			if err := cmd.Execute(); err != nil {
				t.Fatalf("readiness execute (%s): %v", tc.format, err)
			}
			if !strings.Contains(buf.String(), tc.want) {
				t.Fatalf("expected %q in %s output:\n%s", tc.want, tc.format, buf.String())
			}
		})
	}
}

func TestClassifyDomainParityWithExam(t *testing.T) {
	cases := []struct {
		examID string
		ex     *scenario.Exercise
	}{
		{
			examID: "cka",
			ex:     testExercise("a", "k8s-storage", 1, 1, "15m", "ready", nil, []string{"pvc"}),
		},
		{
			examID: "cka",
			ex:     testExercise("b", "k8s-fundamentals", 1, 1, "15m", "ready", nil, []string{"rbac"}),
		},
		{
			examID: "cks",
			ex:     testExercise("c", "cks", 1, 1, "15m", "ready", nil, []string{"cks-supply-chain-security"}),
		},
		{
			examID: "gx-ia",
			ex: &scenario.Exercise{
				Metadata: scenario.ExerciseMeta{Name: "d", Track: "sec503", GXObjective: "2.1"},
			},
		},
		{
			examID: "sec503",
			ex: &scenario.Exercise{
				Metadata: scenario.ExerciseMeta{Name: "e", Track: "sec503", GXObjective: "3.2"},
			},
		},
	}

	for _, tc := range cases {
		def, ok := internalexam.BuiltIn(tc.examID)
		if !ok {
			t.Fatalf("missing built-in exam %q", tc.examID)
		}
		want := classifyDomain(tc.ex, def)
		got := learning.ClassifyDomain(tc.ex, def)
		if got != want {
			t.Fatalf("ClassifyDomain(%s, %s) = %q, want %q", tc.examID, tc.ex.Metadata.Name, got, want)
		}
	}
}

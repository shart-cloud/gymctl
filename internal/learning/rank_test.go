package learning

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"gymctl/internal/exam"
	"gymctl/internal/progress"
	"gymctl/internal/scenario"
	"gymctl/internal/telemetry"
)

func makeEntry(name, track string, week, order int, est string, opts ...func(*scenario.Exercise)) scenario.CatalogEntry {
	ex := &scenario.Exercise{
		APIVersion: "gym.jerry.io/v1",
		Kind:       "Exercise",
		Metadata: scenario.ExerciseMeta{
			Name:  name,
			Title: "Title " + name,
			Track: track,
			Week:  week,
			Order: order,
		},
		Spec: scenario.ExerciseSpec{
			Difficulty:    "intermediate",
			EstimatedTime: est,
			Description:   "Description for " + name,
			Environment:   scenario.EnvironmentSpec{Type: "local"},
		},
	}
	for _, fn := range opts {
		fn(ex)
	}
	return scenario.CatalogEntry{Exercise: ex, Dir: "/tmp/" + name}
}

func withPrereqs(prereqs ...string) func(*scenario.Exercise) {
	return func(ex *scenario.Exercise) {
		ex.Spec.Prerequisites = prereqs
	}
}

func withTags(tags ...string) func(*scenario.Exercise) {
	return func(ex *scenario.Exercise) {
		ex.Spec.Tags = tags
	}
}

func withObjective(obj string) func(*scenario.Exercise) {
	return func(ex *scenario.Exercise) {
		ex.Metadata.GXObjective = obj
	}
}

func withImplStatus(status string) func(*scenario.Exercise) {
	return func(ex *scenario.Exercise) {
		ex.Spec.ImplementationStatus = status
	}
}

func TestEvaluateReadinessMetricsParity(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

	def := exam.Definition{
		ID:                  "custom-exam",
		Name:                "Custom Exam",
		PassingScorePercent: 70,
		AllowedTracks:       []string{"k8s-networking", "k8s-storage"},
		Domains: []exam.Domain{
			{ID: "services-networking", Name: "Services and Networking", Weight: 60},
			{ID: "storage", Name: "Storage", Weight: 40},
		},
		DomainOrder:   []string{"Services and Networking", "Storage"},
		DomainWeights: map[string]int{"Services and Networking": 60, "Storage": 40},
	}

	entries := []scenario.CatalogEntry{
		makeEntry("net-ready", "k8s-networking", 1, 1, "10m"),
		makeEntry("net-rusty", "k8s-networking", 1, 2, "10m"),
		makeEntry("stor-learning", "k8s-storage", 1, 1, "15m"),
		makeEntry("stor-locked", "k8s-storage", 1, 2, "15m", withPrereqs("stor-learning")),
	}

	pf := &progress.File{
		Version: progress.CurrentVersion,
		Exercises: map[string]progress.ExerciseStatus{
			"net-ready": {
				Status:            "completed",
				Attempts:          2,
				ColdPasses:        2,
				MedianColdSeconds: 400,
				LastAttemptAt:     now.Add(-24 * time.Hour).Format(time.RFC3339),
				StabilityDays:     10,
				NextReviewAt:      now.Add(9 * 24 * time.Hour).Format(time.RFC3339),
			},
			"net-rusty": {
				Status:            "completed",
				Attempts:          1,
				ColdPasses:        1,
				MedianColdSeconds: 420,
				LastAttemptAt:     now.Add(-14 * 24 * time.Hour).Format(time.RFC3339),
				StabilityDays:     5,
				NextReviewAt:      now.Add(-9 * 24 * time.Hour).Format(time.RFC3339),
			},
			"stor-learning": {
				Status:        "completed",
				Attempts:      1,
				ColdPasses:    0,
				HintsUsed:     2,
				LastAttemptAt: now.Add(-12 * time.Hour).Format(time.RFC3339),
				StabilityDays: 1.5,
				NextReviewAt:  now.Add(24 * time.Hour).Format(time.RFC3339),
			},
		},
	}

	// Note: stor-learning IS completed, so stor-locked is unlocked here; let's also add a truly locked exercise.
	entries = append(entries, makeEntry("stor-truly-locked", "k8s-storage", 1, 3, "15m", withPrereqs("stor-locked")))

	scope, ok := ResolveScope("custom-exam", entries, &def, false)
	if !ok {
		t.Fatalf("expected scope to resolve")
	}

	eval := Evaluate(Input{
		Entries:  entries,
		Progress: pf,
		Scope:    scope,
		Now:      now,
	})

	// Networking: 1 ready (100) + 1 rusty (55) = 155 / 2 = 78% (round 77.5 -> 78), coldPassPct = 100%.
	// Storage: 1 learning (30) + 2 unseen (0) = 30 / 3 = 10%, coldPassPct = 0%.
	// Overall: (78*60 + 10*40) / 100 = 50.8 -> 51% -> BUILDING (>= 35, < 70).
	if eval.Total != 5 {
		t.Fatalf("Total = %d, want 5", eval.Total)
	}
	if eval.Ready != 1 || eval.Rusty != 1 || eval.Learning != 1 || eval.Unseen != 2 {
		t.Fatalf("counts = (%d,%d,%d,%d), want (1,1,1,2)", eval.Ready, eval.Rusty, eval.Learning, eval.Unseen)
	}
	if eval.OverallReadinessPct != 51 {
		t.Fatalf("OverallReadinessPct = %d, want 51", eval.OverallReadinessPct)
	}
	if eval.Verdict != "BUILDING" {
		t.Fatalf("Verdict = %q, want BUILDING", eval.Verdict)
	}
	if len(eval.Domains) != 2 {
		t.Fatalf("len(Domains) = %d, want 2", len(eval.Domains))
	}
	if eval.Domains[0].Domain != "Services and Networking" || eval.Domains[0].ReadinessPct != 78 || eval.Domains[0].ColdPassPct != 100 {
		t.Fatalf("unexpected domain[0]: %+v", eval.Domains[0])
	}
	if eval.Domains[1].Domain != "Storage" || eval.Domains[1].ReadinessPct != 10 || eval.Domains[1].ColdPassPct != 0 {
		t.Fatalf("unexpected domain[1]: %+v", eval.Domains[1])
	}

	// Locked exercise must be excluded from Recommendations and reported in Locked.
	if len(eval.Locked) != 1 || eval.Locked[0].Entry.Exercise.Metadata.Name != "stor-truly-locked" {
		t.Fatalf("unexpected Locked: %+v", eval.Locked)
	}
	for _, rec := range eval.Recommendations {
		if rec.Entry.Exercise.Metadata.Name == "stor-truly-locked" {
			t.Fatalf("locked exercise must not be recommended")
		}
	}
}

func TestEvaluateSkillMemoryTierOrderingAndExplanations(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	entries := []scenario.CatalogEntry{
		makeEntry("ex-ready", "k8s-fundamentals", 1, 1, "10m"),
		makeEntry("ex-unseen", "k8s-fundamentals", 1, 2, "10m"),
		makeEntry("ex-slow", "k8s-fundamentals", 1, 3, "10m"),
		makeEntry("ex-assisted", "k8s-fundamentals", 1, 4, "10m"),
		makeEntry("ex-failed", "k8s-fundamentals", 1, 5, "10m"),
		makeEntry("ex-rusty", "k8s-fundamentals", 1, 6, "10m"),
	}

	pf := &progress.File{
		Version: progress.CurrentVersion,
		Exercises: map[string]progress.ExerciseStatus{
			"ex-ready": {
				Status:            "completed",
				Attempts:          2,
				ColdPasses:        2,
				MedianColdSeconds: 450,
				LastAttemptAt:     now.Add(-12 * time.Hour).Format(time.RFC3339),
				StabilityDays:     10,
				NextReviewAt:      now.Add(9 * 24 * time.Hour).Format(time.RFC3339),
			},
			"ex-slow": {
				Status:            "completed",
				Attempts:          1,
				ColdPasses:        1,
				MedianColdSeconds: 1080, // 18m vs 10m target -> learning (slow)
				LastAttemptAt:     now.Add(-24 * time.Hour).Format(time.RFC3339),
				StabilityDays:     5,
				NextReviewAt:      now.Add(4 * 24 * time.Hour).Format(time.RFC3339),
			},
			"ex-assisted": {
				Status:        "completed",
				Attempts:      1,
				ColdPasses:    0,
				HintsUsed:     2,
				LastAttemptAt: now.Add(-6 * time.Hour).Format(time.RFC3339),
				StabilityDays: 1.5,
				NextReviewAt:  now.Add(24 * time.Hour).Format(time.RFC3339),
			},
			"ex-failed": {
				Status:        "stopped",
				Attempts:      2,
				ColdPasses:    0,
				LastAttemptAt: now.Add(-3 * time.Hour).Format(time.RFC3339),
				StabilityDays: 0.5,
				NextReviewAt:  now.Add(6 * time.Hour).Format(time.RFC3339),
			},
			"ex-rusty": {
				Status:            "completed",
				Attempts:          1,
				ColdPasses:        1,
				MedianColdSeconds: 500,
				LastAttemptAt:     now.Add(-20 * 24 * time.Hour).Format(time.RFC3339),
				StabilityDays:     5,
				NextReviewAt:      now.Add(-15 * 24 * time.Hour).Format(time.RFC3339),
			},
		},
		AttemptLog: []progress.AttemptRecord{
			{
				ID:          "att-fail-1",
				Exercise:    "ex-failed",
				CompletedAt: now.Add(-3 * time.Hour).Format(time.RFC3339),
				Passed:      false,
			},
		},
	}

	scope, ok := ResolveScope("k8s-fundamentals", entries, nil, false)
	if !ok {
		t.Fatalf("expected track scope to resolve")
	}

	eval := Evaluate(Input{
		Entries:  entries,
		Progress: pf,
		Scope:    scope,
		Now:      now,
	})

	wantOrder := []string{"ex-rusty", "ex-failed", "ex-assisted", "ex-slow", "ex-unseen", "ex-ready"}
	if len(eval.Recommendations) != len(wantOrder) {
		t.Fatalf("got %d recommendations, want %d", len(eval.Recommendations), len(wantOrder))
	}
	for i, want := range wantOrder {
		got := eval.Recommendations[i].Entry.Exercise.Metadata.Name
		if got != want {
			t.Fatalf("rank[%d] = %q, want %q (all=%v)", i, got, want, recommendationNames(eval.Recommendations))
		}
		if strings.TrimSpace(eval.Recommendations[i].Reason) == "" {
			t.Fatalf("rank[%d] (%s) missing Reason", i, got)
		}
	}

	// Verify specific skill-memory explanations.
	assertContains(t, eval.Recommendations[0].Reason, "rusty")
	assertContains(t, eval.Recommendations[1].Reason, "last attempt failed")
	assertContains(t, eval.Recommendations[2].Reason, "assisted solve (2 hints)")
	assertContains(t, eval.Recommendations[3].Reason, "slow cold solve (median 18m vs 10m target)")
	assertContains(t, eval.Recommendations[4].Reason, "unseen")
	assertContains(t, eval.Recommendations[5].Reason, "maintenance review")
}

func TestEvaluatePrerequisitesAndUnlockGraph(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

	t.Run("chain unlock boost and explanations", func(t *testing.T) {
		entries := []scenario.CatalogEntry{
			makeEntry("01-leaf", "k8s-admin", 1, 1, "15m"),
			makeEntry("02-base", "k8s-admin", 1, 2, "15m"),
			makeEntry("03-mid", "k8s-admin", 1, 3, "15m", withPrereqs("02-base")),
			makeEntry("04-top", "k8s-admin", 1, 4, "15m", withPrereqs("03-mid")),
		}
		scope, _ := ResolveScope("k8s-admin", entries, nil, false)
		eval := Evaluate(Input{
			Entries:  entries,
			Progress: &progress.File{Exercises: map[string]progress.ExerciseStatus{}},
			Scope:    scope,
			Now:      now,
		})

		if len(eval.Locked) != 2 {
			t.Fatalf("len(Locked) = %d, want 2", len(eval.Locked))
		}
		if len(eval.Recommendations) != 2 {
			t.Fatalf("len(Recommendations) = %d, want 2", len(eval.Recommendations))
		}
		// 02-base should outrank 01-leaf because 02-base unlocks 03-mid (+1 downstream).
		if eval.Recommendations[0].Entry.Exercise.Metadata.Name != "02-base" {
			t.Fatalf("top pick = %q, want 02-base", eval.Recommendations[0].Entry.Exercise.Metadata.Name)
		}
		if eval.Recommendations[0].TransitiveUnlockCount != 2 {
			t.Fatalf("TransitiveUnlockCount = %d, want 2", eval.Recommendations[0].TransitiveUnlockCount)
		}
		assertContains(t, eval.Recommendations[0].Reason, "unlocks 03-mid (+1 downstream)")
	})

	t.Run("multi-prereq partial vs immediate unlock", func(t *testing.T) {
		entries := []scenario.CatalogEntry{
			makeEntry("p1", "track-a", 1, 1, "10m"),
			makeEntry("p2", "track-a", 1, 2, "10m"),
			makeEntry("target", "track-a", 1, 3, "10m", withPrereqs("p1", "p2")),
		}
		scope, _ := ResolveScope("track-a", entries, nil, false)

		// Neither p1 nor p2 done -> both "helps unlock target".
		eval1 := Evaluate(Input{Entries: entries, Progress: &progress.File{}, Scope: scope, Now: now})
		if len(eval1.Locked) != 1 || !reflect.DeepEqual(eval1.Locked[0].MissingPrerequisites, []string{"p1", "p2"}) {
			t.Fatalf("unexpected locked state: %+v", eval1.Locked)
		}
		assertContains(t, eval1.Recommendations[0].Reason, "helps unlock target")

		// Complete p1 -> p2 now immediately "unlocks target".
		pf := &progress.File{
			Exercises: map[string]progress.ExerciseStatus{
				"p1": {Status: "completed", CompletedAt: now.Add(-time.Hour).Format(time.RFC3339)},
			},
		}
		eval2 := Evaluate(Input{Entries: entries, Progress: pf, Scope: scope, Now: now})
		if eval2.Recommendations[0].Entry.Exercise.Metadata.Name != "p2" {
			t.Fatalf("top pick = %q, want p2", eval2.Recommendations[0].Entry.Exercise.Metadata.Name)
		}
		assertContains(t, eval2.Recommendations[0].Reason, "unlocks target")

		// Complete p2 via v2 ColdPasses -> target is now unlocked!
		pf.Exercises["p2"] = progress.ExerciseStatus{
			Attempts:      1,
			ColdPasses:    1,
			LastAttemptAt: now.Add(-time.Hour).Format(time.RFC3339),
			StabilityDays: 5,
			NextReviewAt:  now.Add(4 * 24 * time.Hour).Format(time.RFC3339),
		}
		eval3 := Evaluate(Input{Entries: entries, Progress: pf, Scope: scope, Now: now})
		if len(eval3.Locked) != 0 {
			t.Fatalf("expected 0 locked after completing p1 and p2, got %+v", eval3.Locked)
		}
		if eval3.Recommendations[0].Entry.Exercise.Metadata.Name != "target" {
			t.Fatalf("top pick = %q, want target", eval3.Recommendations[0].Entry.Exercise.Metadata.Name)
		}
	})

	t.Run("prerequisite outside target track stays locked without leaking track", func(t *testing.T) {
		entries := []scenario.CatalogEntry{
			makeEntry("outside-prereq", "track-a", 1, 1, "10m"),
			makeEntry("inside-locked", "track-b", 1, 1, "10m", withPrereqs("outside-prereq")),
		}
		scope, _ := ResolveScope("track-b", entries, nil, false)
		eval := Evaluate(Input{Entries: entries, Progress: &progress.File{}, Scope: scope, Now: now})

		if len(eval.Recommendations) != 0 {
			t.Fatalf("expected 0 recommendations, got %+v", eval.Recommendations)
		}
		if len(eval.Locked) != 1 || eval.Locked[0].Entry.Exercise.Metadata.Name != "inside-locked" {
			t.Fatalf("expected inside-locked in Locked, got %+v", eval.Locked)
		}
		if !reflect.DeepEqual(eval.Locked[0].MissingPrerequisites, []string{"outside-prereq"}) {
			t.Fatalf("MissingPrerequisites = %v, want [outside-prereq]", eval.Locked[0].MissingPrerequisites)
		}
	})

	t.Run("cyclic and self prerequisites terminate safely", func(t *testing.T) {
		entries := []scenario.CatalogEntry{
			makeEntry("cyc-a", "track-c", 1, 1, "10m", withPrereqs("cyc-b")),
			makeEntry("cyc-b", "track-c", 1, 2, "10m", withPrereqs("cyc-a")),
			makeEntry("self-c", "track-c", 1, 3, "10m", withPrereqs("self-c")),
		}
		scope, _ := ResolveScope("track-c", entries, nil, false)
		eval := Evaluate(Input{Entries: entries, Progress: &progress.File{}, Scope: scope, Now: now})
		if len(eval.Recommendations) != 0 || len(eval.Locked) != 3 {
			t.Fatalf("expected 0 recs and 3 locked, got recs=%d locked=%d", len(eval.Recommendations), len(eval.Locked))
		}
	})

	t.Run("rusty foundation prerequisite gets boosted and explained", func(t *testing.T) {
		entries := []scenario.CatalogEntry{
			makeEntry("rusty-leaf", "track-f", 1, 1, "10m"),
			makeEntry("rusty-found", "track-f", 1, 2, "10m"),
			makeEntry("child", "track-f", 1, 3, "10m", withPrereqs("rusty-found")),
		}
		rustyStatus := progress.ExerciseStatus{
			Status:            "completed",
			Attempts:          1,
			ColdPasses:        1,
			MedianColdSeconds: 400,
			LastAttemptAt:     now.Add(-14 * 24 * time.Hour).Format(time.RFC3339),
			StabilityDays:     5,
			NextReviewAt:      now.Add(-9 * 24 * time.Hour).Format(time.RFC3339),
		}
		pf := &progress.File{
			Exercises: map[string]progress.ExerciseStatus{
				"rusty-leaf":  rustyStatus,
				"rusty-found": rustyStatus,
			},
		}
		scope, _ := ResolveScope("track-f", entries, nil, false)
		eval := Evaluate(Input{Entries: entries, Progress: pf, Scope: scope, Now: now})

		if eval.Recommendations[0].Entry.Exercise.Metadata.Name != "rusty-found" {
			t.Fatalf("top pick = %q, want rusty-found", eval.Recommendations[0].Entry.Exercise.Metadata.Name)
		}
		assertContains(t, eval.Recommendations[0].Reason, "prerequisite for child")
	})
}

func TestEvaluateScaffoldFiltering(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	entries := []scenario.CatalogEntry{
		makeEntry("cks-ready", "cks", 1, 1, "15m", withImplStatus("ready"), withTags("cks-cluster-setup")),
		makeEntry("cks-scaffold", "cks", 1, 2, "15m", withImplStatus("scaffold"), withTags("cks-cluster-setup"), withPrereqs("cks-ready")),
	}
	cksDef, ok := exam.BuiltIn("cks")
	if !ok {
		t.Fatal("missing built-in cks exam")
	}
	scope, _ := ResolveScope("cks", FilterScaffold(entries, false), &cksDef, false)

	evalDefault := Evaluate(Input{Entries: entries, Progress: &progress.File{}, Scope: scope, Now: now, IncludeScaffold: false})
	if evalDefault.Total != 1 || len(evalDefault.Recommendations) != 1 {
		t.Fatalf("expected 1 non-scaffold exercise, got total=%d recs=%d", evalDefault.Total, len(evalDefault.Recommendations))
	}
	if evalDefault.Recommendations[0].TransitiveUnlockCount != 0 {
		t.Fatalf("excluded scaffold should not inflate unlock count, got %d", evalDefault.Recommendations[0].TransitiveUnlockCount)
	}

	evalInclude := Evaluate(Input{Entries: entries, Progress: &progress.File{}, Scope: scope, Now: now, IncludeScaffold: true})
	if evalInclude.Total != 2 || len(evalInclude.Locked) != 1 {
		t.Fatalf("expected 2 total and 1 locked with IncludeScaffold=true, got total=%d locked=%d", evalInclude.Total, len(evalInclude.Locked))
	}
	if evalInclude.Recommendations[0].TransitiveUnlockCount != 1 {
		t.Fatalf("expected cks-ready to unlock cks-scaffold when scaffolds included")
	}
}

func TestEvaluateTargetScopesAndAllTracksContinuity(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

	t.Run("strictTrack vs exam scope for gx-ia", func(t *testing.T) {
		entries := []scenario.CatalogEntry{
			makeEntry("gxia-01", "gx-ia", 1, 1, "15m", withObjective("1.1")),
			makeEntry("sec503-01", "sec503", 1, 1, "15m", withObjective("3.1")),
		}
		gxiaDef, ok := exam.BuiltIn("gx-ia")
		if !ok {
			t.Fatal("missing gx-ia exam")
		}

		// Non-strict (readiness / practice / profile target) includes both gx-ia and sec503.
		examScope, ok := ResolveScope("gx-ia", entries, &gxiaDef, false)
		if !ok {
			t.Fatal("expected exam scope")
		}
		examEval := Evaluate(Input{Entries: entries, Progress: &progress.File{}, Scope: examScope, Now: now})
		if examEval.Total != 2 {
			t.Fatalf("exam scope Total = %d, want 2", examEval.Total)
		}

		// Strict (--track gx-ia) keeps only gx-ia track exercises while still classifying domains.
		trackScope, ok := ResolveScope("gx-ia", entries, &gxiaDef, true)
		if !ok {
			t.Fatal("expected strict track scope")
		}
		trackEval := Evaluate(Input{Entries: entries, Progress: &progress.File{}, Scope: trackScope, Now: now})
		if trackEval.Total != 1 || trackEval.Recommendations[0].Entry.Exercise.Metadata.Name != "gxia-01" {
			t.Fatalf("strict track eval unexpected: total=%d recs=%v", trackEval.Total, recommendationNames(trackEval.Recommendations))
		}
		if trackEval.Recommendations[0].Domain != "Advanced Analysis Techniques" {
			t.Fatalf("expected GX-IA domain classification, got %q", trackEval.Recommendations[0].Domain)
		}
	})

	t.Run("strictTrack falls back to exam when no literal track matches", func(t *testing.T) {
		entries := []scenario.CatalogEntry{
			makeEntry("k8s-01", "k8s-fundamentals", 1, 1, "15m"),
			makeEntry("docker-01", "docker-basics", 1, 1, "15m"),
		}
		ckaDef, _ := exam.BuiltIn("cka")
		scope, ok := ResolveScope("cka", entries, &ckaDef, true)
		if !ok {
			t.Fatal("expected fallback to cka exam scope")
		}
		eval := Evaluate(Input{Entries: entries, Progress: &progress.File{}, Scope: scope, Now: now})
		if eval.Total != 1 || eval.Recommendations[0].Entry.Exercise.Metadata.Name != "k8s-01" {
			t.Fatalf("expected only k8s-01 under cka, got %v", recommendationNames(eval.Recommendations))
		}
	})

	t.Run("all-tracks mode preserves curriculum continuity without cross-track jumping", func(t *testing.T) {
		entries := []scenario.CatalogEntry{
			makeEntry("01-docker", "docker-basics", 1, 1, "10m"),
			makeEntry("02-docker", "docker-basics", 1, 2, "10m"),
			makeEntry("01-k8s", "k8s-fundamentals", 1, 1, "10m"),
		}
		pf := &progress.File{
			Exercises: map[string]progress.ExerciseStatus{
				"01-docker": {
					Status:            "completed",
					Attempts:          1,
					ColdPasses:        1,
					MedianColdSeconds: 400,
					LastAttemptAt:     now.Add(-2 * time.Hour).Format(time.RFC3339),
					StabilityDays:     5,
					NextReviewAt:      now.Add(5 * 24 * time.Hour).Format(time.RFC3339),
				},
			},
		}
		scope, _ := ResolveScope("", entries, nil, false)
		dec := RecommendNext(Input{Entries: entries, Progress: pf, Scope: scope, Now: now})
		if dec.Action != NextActionStart || dec.Recommendation == nil || dec.Recommendation.Entry.Exercise.Metadata.Name != "02-docker" {
			t.Fatalf("expected to continue docker-basics with 02-docker, got %+v", dec)
		}
	})
}

func TestEvaluateTelemetryDeterministicBoost(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	entries := []scenario.CatalogEntry{
		makeEntry("ex-strong", "k8s-fundamentals", 1, 1, "10m", withTags("pods")),
		makeEntry("ex-weak", "k8s-fundamentals", 1, 2, "10m", withTags("zeta", "alpha")),
	}
	prof := &telemetry.Profile{
		Track:       "k8s-fundamentals",
		TotalEvents: 6,
		StrongTopics: []telemetry.TopicStats{
			{Topic: "pods", Strength: "strong", Score: 90},
		},
		WeakTopics: []telemetry.TopicStats{
			{Topic: "zeta", Strength: "weak", Score: 30},
			{Topic: "alpha", Strength: "weak", Score: 30},
		},
		SlowTopics: []telemetry.TopicStats{
			{Topic: "zeta", SlowCount: 2},
			{Topic: "alpha", SlowCount: 2},
		},
	}
	scope, _ := ResolveScope("k8s-fundamentals", entries, nil, false)

	first := Evaluate(Input{Entries: entries, Progress: &progress.File{}, Telemetry: prof, Scope: scope, Now: now})
	if first.Recommendations[0].Entry.Exercise.Metadata.Name != "ex-weak" {
		t.Fatalf("expected ex-weak to rank first, got %q", first.Recommendations[0].Entry.Exercise.Metadata.Name)
	}
	// Tie between "alpha" and "zeta" (both score 30, slowCount 2) must deterministically pick "alpha".
	assertContains(t, first.Recommendations[0].Reason, "weak alpha (30%) + slow")

	for i := 0; i < 20; i++ {
		again := Evaluate(Input{Entries: entries, Progress: &progress.File{}, Telemetry: prof, Scope: scope, Now: now})
		if !reflect.DeepEqual(first, again) {
			t.Fatalf("non-deterministic telemetry evaluation on iteration %d", i)
		}
	}
}

func TestEvaluateDeterminismAcrossInputPermutations(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	ckaDef, _ := exam.BuiltIn("cka")

	baseEntries := []scenario.CatalogEntry{
		makeEntry("01-pods", "k8s-fundamentals", 1, 1, "15m", withTags("workloads")),
		makeEntry("02-netpol", "k8s-networking", 2, 1, "20m", withTags("networkpolicy")),
		makeEntry("03-etcd-boot", "k8s-admin", 3, 1, "30m", withTags("etcd", "kubeadm")),
		makeEntry("04-etcd-restore", "k8s-admin", 3, 2, "30m", withTags("etcd"), withPrereqs("03-etcd-boot")),
		makeEntry("05-pvc", "k8s-storage", 4, 1, "15m", withTags("pvc")),
		makeEntry("06-debug", "k8s-troubleshooting", 5, 1, "20m", withTags("troubleshooting")),
	}
	pf := &progress.File{
		Version: progress.CurrentVersion,
		Exercises: map[string]progress.ExerciseStatus{
			"01-pods": {
				Status:            "completed",
				Attempts:          1,
				ColdPasses:        1,
				MedianColdSeconds: 600,
				LastAttemptAt:     now.Add(-12 * 24 * time.Hour).Format(time.RFC3339),
				StabilityDays:     5,
				NextReviewAt:      now.Add(-7 * 24 * time.Hour).Format(time.RFC3339),
			},
			"05-pvc": {
				Status:        "completed",
				Attempts:      1,
				ColdPasses:    0,
				HintsUsed:     1,
				LastAttemptAt: now.Add(-6 * time.Hour).Format(time.RFC3339),
				StabilityDays: 1.5,
				NextReviewAt:  now.Add(24 * time.Hour).Format(time.RFC3339),
			},
		},
	}
	prof := &telemetry.Profile{
		Track:       "cka",
		TotalEvents: 4,
		WeakTopics: []telemetry.TopicStats{
			{Topic: "networkpolicy", Strength: "weak", Score: 40},
		},
	}

	scope, _ := ResolveScope("cka", baseEntries, &ckaDef, false)
	wantEval := Evaluate(Input{Entries: baseEntries, Progress: pf, Telemetry: prof, Scope: scope, Now: now})
	wantNext := RecommendNext(Input{Entries: baseEntries, Progress: pf, Telemetry: prof, Scope: scope, Now: now})

	// Reverse order and rotated orders must yield byte-for-byte identical evaluations.
	reversed := make([]scenario.CatalogEntry, len(baseEntries))
	for i := range baseEntries {
		reversed[i] = baseEntries[len(baseEntries)-1-i]
	}
	rotated := append(append([]scenario.CatalogEntry(nil), baseEntries[3:]...), baseEntries[:3]...)

	for name, perm := range map[string][]scenario.CatalogEntry{"reversed": reversed, "rotated": rotated} {
		gotEval := Evaluate(Input{Entries: perm, Progress: pf, Telemetry: prof, Scope: scope, Now: now})
		if !reflect.DeepEqual(wantEval, gotEval) {
			t.Fatalf("Evaluate differed for %s permutation:\nwant: %+v\ngot:  %+v", name, wantEval, gotEval)
		}
		gotNext := RecommendNext(Input{Entries: perm, Progress: pf, Telemetry: prof, Scope: scope, Now: now})
		if !reflect.DeepEqual(wantNext, gotNext) {
			t.Fatalf("RecommendNext differed for %s permutation", name)
		}
	}
}

func TestRecommendNextUnifiedDecisions(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

	t.Run("in-progress resumes ahead of rusty", func(t *testing.T) {
		entries := []scenario.CatalogEntry{
			makeEntry("ex-rusty", "k8s-fundamentals", 1, 1, "10m"),
			makeEntry("ex-active", "k8s-fundamentals", 1, 2, "10m"),
		}
		pf := &progress.File{
			Exercises: map[string]progress.ExerciseStatus{
				"ex-rusty": {
					Status:        "completed",
					Attempts:      1,
					ColdPasses:    1,
					LastAttemptAt: now.Add(-20 * 24 * time.Hour).Format(time.RFC3339),
					StabilityDays: 5,
					NextReviewAt:  now.Add(-15 * 24 * time.Hour).Format(time.RFC3339),
				},
				"ex-active": {Status: "in_progress"},
			},
		}
		scope, _ := ResolveScope("k8s-fundamentals", entries, nil, false)
		dec := RecommendNext(Input{Entries: entries, Progress: pf, Scope: scope, Now: now})
		if dec.Action != NextActionResume || dec.Recommendation == nil || dec.Recommendation.Entry.Exercise.Metadata.Name != "ex-active" {
			t.Fatalf("expected resume ex-active, got %+v", dec)
		}
		assertContains(t, dec.Recommendation.Reason, "in progress")
	})

	t.Run("start matches top Evaluate recommendation", func(t *testing.T) {
		entries := []scenario.CatalogEntry{
			makeEntry("ex-1", "k8s-fundamentals", 1, 1, "10m"),
			makeEntry("ex-2", "k8s-fundamentals", 1, 2, "10m"),
		}
		pf := &progress.File{
			Exercises: map[string]progress.ExerciseStatus{
				"ex-1": {
					Status:        "completed",
					Attempts:      1,
					ColdPasses:    1,
					LastAttemptAt: now.Add(-20 * 24 * time.Hour).Format(time.RFC3339),
					StabilityDays: 5,
					NextReviewAt:  now.Add(-15 * 24 * time.Hour).Format(time.RFC3339),
				},
			},
		}
		scope, _ := ResolveScope("k8s-fundamentals", entries, nil, false)
		in := Input{Entries: entries, Progress: pf, Scope: scope, Now: now}
		eval := Evaluate(in)
		dec := RecommendNext(in)
		if dec.Action != NextActionStart || dec.Recommendation == nil {
			t.Fatalf("expected NextActionStart, got %+v", dec)
		}
		if !reflect.DeepEqual(*dec.Recommendation, eval.Recommendations[0]) {
			t.Fatalf("RecommendNext diverged from Evaluate top recommendation:\nnext: %+v\neval: %+v", *dec.Recommendation, eval.Recommendations[0])
		}
	})

	t.Run("all complete attaches maintenance review", func(t *testing.T) {
		entries := []scenario.CatalogEntry{
			makeEntry("ex-1", "k8s-fundamentals", 1, 1, "10m"),
		}
		pf := &progress.File{
			Exercises: map[string]progress.ExerciseStatus{
				"ex-1": {
					Status:            "completed",
					Attempts:          1,
					ColdPasses:        1,
					MedianColdSeconds: 400,
					LastAttemptAt:     now.Add(-24 * time.Hour).Format(time.RFC3339),
					StabilityDays:     10,
					NextReviewAt:      now.Add(9 * 24 * time.Hour).Format(time.RFC3339),
				},
			},
		}
		scope, _ := ResolveScope("k8s-fundamentals", entries, nil, false)
		dec := RecommendNext(Input{Entries: entries, Progress: pf, Scope: scope, Now: now})
		if dec.Action != NextActionAllComplete {
			t.Fatalf("Action = %q, want all_complete", dec.Action)
		}
		if dec.Maintenance == nil || dec.Maintenance.Entry.Exercise.Metadata.Name != "ex-1" {
			t.Fatalf("expected Maintenance candidate ex-1, got %+v", dec.Maintenance)
		}
	})

	t.Run("all locked reports missing prerequisites", func(t *testing.T) {
		entries := []scenario.CatalogEntry{
			makeEntry("ex-locked", "track-x", 1, 1, "10m", withPrereqs("missing-a")),
		}
		scope, _ := ResolveScope("track-x", entries, nil, false)
		dec := RecommendNext(Input{Entries: entries, Progress: &progress.File{}, Scope: scope, Now: now})
		if dec.Action != NextActionAllLocked || len(dec.Locked) != 1 {
			t.Fatalf("expected all_locked with 1 locked exercise, got %+v", dec)
		}
	})

	t.Run("empty scope returns empty action", func(t *testing.T) {
		scope, _ := ResolveScope("missing-track", nil, nil, false)
		dec := RecommendNext(Input{Entries: nil, Progress: &progress.File{}, Scope: scope, Now: now})
		if dec.Action != NextActionEmpty {
			t.Fatalf("Action = %q, want empty", dec.Action)
		}
	})
}

func recommendationNames(recs []Recommendation) []string {
	names := make([]string, 0, len(recs))
	for _, r := range recs {
		names = append(names, r.Entry.Exercise.Metadata.Name)
	}
	return names
}

func assertContains(t *testing.T, haystack, needle string) {
	t.Helper()
	if !strings.Contains(haystack, needle) {
		t.Fatalf("expected %q to contain %q", haystack, needle)
	}
}

func TestSingleColdSolveWaitsForItsRepeat(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	entries := []scenario.CatalogEntry{
		makeEntry("01-solved-once", "k8s-admin", 1, 1, "10m"),
		makeEntry("02-unseen", "k8s-admin", 1, 2, "10m"),
	}
	pf := &progress.File{Version: progress.CurrentVersion, Exercises: map[string]progress.ExerciseStatus{}}
	progress.RecordAttempt(pf, progress.AttemptRecord{
		Exercise: "01-solved-once", CompletedAt: now.Add(-time.Hour).Format(time.RFC3339), DurationSeconds: 9, Passed: true,
	}, 600)
	st := pf.Exercises["01-solved-once"]
	st.Status = "completed"
	pf.Exercises["01-solved-once"] = st

	scope, _ := ResolveScope("k8s-admin", entries, nil, false)
	in := Input{Entries: entries, Progress: pf, Scope: scope, Now: now}
	eval := Evaluate(in)
	if eval.Ready != 0 || eval.Learning != 1 || eval.Unseen != 1 {
		t.Fatalf("counts = ready %d, learning %d, unseen %d; one quick solve must not be exam-ready", eval.Ready, eval.Learning, eval.Unseen)
	}
	// 65 for the solve awaiting its repeat, 0 for the unseen exercise.
	if eval.OverallReadinessPct != 33 {
		t.Fatalf("OverallReadinessPct = %d, want 33", eval.OverallReadinessPct)
	}
	dec := eval.Next(pf)
	if dec.Action != NextActionStart || dec.Recommendation.Entry.Exercise.Metadata.Name != "02-unseen" {
		t.Fatalf("next = %+v, want the unseen exercise rather than an immediate redo", dec)
	}
	solved := eval.Recommendations[len(eval.Recommendations)-1]
	if !solved.AwaitingRepeat || solved.Actionable() {
		t.Fatalf("solved-once recommendation = %+v, want awaiting its repeat", solved)
	}
	assertContains(t, solved.Reason, "solved once · repeat due 2026-12-19 to confirm exam-ready")

	// Once the repeat is due the exercise is rusty and comes first.
	in.Now = now.Add(6 * 24 * time.Hour)
	later := Evaluate(in)
	if top := later.Recommendations[0]; top.Entry.Exercise.Metadata.Name != "01-solved-once" || top.Readiness != progress.ReadinessRusty || !top.Actionable() {
		t.Fatalf("after the review date: %+v", top)
	}

	// The repeat makes it exam-ready.
	progress.RecordAttempt(pf, progress.AttemptRecord{
		Exercise: "01-solved-once", CompletedAt: in.Now.Format(time.RFC3339), DurationSeconds: 300, Passed: true,
	}, 600)
	if got := Evaluate(in); got.Ready != 1 {
		t.Fatalf("after the repeat: ready %d, want 1", got.Ready)
	}
}

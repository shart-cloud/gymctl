package arcade

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gymctl/internal/hexdrill"
	"gymctl/internal/telemetry"
)

func TestRecordRunPersistenceDeduplicationAndVersionGuard(t *testing.T) {
	gymDir := filepath.Join(t.TempDir(), ".gym")
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)

	// Missing file returns empty without creating directories or files.
	empty, err := Load(gymDir)
	if err != nil {
		t.Fatalf("Load missing: %v", err)
	}
	if empty.Version != CurrentVersion || len(empty.Runs) != 0 {
		t.Fatalf("unexpected empty file: %+v", empty)
	}
	if _, err := os.Stat(gymDir); !os.IsNotExist(err) {
		t.Fatalf("Load must not create %s", gymDir)
	}

	run := RunRecordFromSummary("arcade-run-1", "arcade", "gx-ia", now, hexdrill.RunSummary{
		Activity:       ActivitySeamSweep,
		Score:          2400,
		PacketsCleared: 3,
		Level:          2,
		BestCombo:      7,
		SeamsLocked:    9,
		WrongFlags:     1,
		FieldsCorrect:  3,
		FieldsAnswered: 4,
		ElapsedSeconds: 95,
		Reason:         "quit",
		Topic:          "ipv6",
		Topics:         []string{"ipv6", "tcp"},
	})
	if err := RecordRun(gymDir, run); err != nil {
		t.Fatalf("RecordRun #1: %v", err)
	}
	// Re-recording the same run ID must be a no-op (no double-counting).
	if err := RecordRun(gymDir, run); err != nil {
		t.Fatalf("RecordRun duplicate: %v", err)
	}

	loaded, err := Load(gymDir)
	if err != nil {
		t.Fatalf("Load persisted: %v", err)
	}
	if len(loaded.Runs) != 1 || loaded.Runs[0].ID != "arcade-run-1" || loaded.Runs[0].SeamsLocked != 9 {
		t.Fatalf("unexpected loaded runs: %+v", loaded.Runs)
	}

	// Future version must be rejected instead of silently overwritten.
	if err := os.WriteFile(Path(gymDir), []byte("version: 99\nruns: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(gymDir); err == nil || !strings.Contains(err.Error(), "unsupported arcade state version") {
		t.Fatalf("expected version error, got %v", err)
	}
}

func TestSaveHexBestIsMonotonic(t *testing.T) {
	gymDir := filepath.Join(t.TempDir(), ".gym")
	if err := SaveHexBest(gymDir, 1500); err != nil {
		t.Fatalf("SaveHexBest 1500: %v", err)
	}
	if got := LoadHexBest(gymDir); got != 1500 {
		t.Fatalf("LoadHexBest = %d, want 1500", got)
	}
	if err := SaveHexBest(gymDir, 900); err != nil {
		t.Fatalf("SaveHexBest lower: %v", err)
	}
	if got := LoadHexBest(gymDir); got != 1500 {
		t.Fatalf("LoadHexBest regressed to %d, want 1500", got)
	}
	if err := SaveHexBest(gymDir, 3200); err != nil {
		t.Fatalf("SaveHexBest higher: %v", err)
	}
	if got := LoadHexBest(gymDir); got != 3200 {
		t.Fatalf("LoadHexBest = %d, want 3200", got)
	}
}

func TestBuildProgressDeduplicatesAcrossArcadeTelemetryAndHexBest(t *testing.T) {
	t1 := "2026-12-14T09:00:00Z"
	t2 := "2026-12-14T10:00:00Z"
	t3 := "2026-12-14T11:00:00Z"

	arcadeFile := &File{
		Version: CurrentVersion,
		Runs: []RunRecord{
			{
				ID:             "arcade-2",
				Activity:       ActivitySeamSweep,
				Entrypoint:     "arcade",
				CompletedAt:    t2,
				Topic:          "ipv6",
				Score:          3000,
				PacketsCleared: 3,
				Level:          2,
				BestCombo:      8,
				SeamsLocked:    9,
				WrongSeams:     1,
				FieldsCorrect:  2,
				FieldsAnswered: 3,
				ElapsedSeconds: 120,
				Reason:         "HULL BREACH",
			},
			// Exact duplicate ID inside arcade.yaml must not double-count.
			{
				ID:             "arcade-2",
				Activity:       ActivitySeamSweep,
				Entrypoint:     "arcade",
				CompletedAt:    t2,
				Topic:          "ipv6",
				Score:          3000,
				PacketsCleared: 3,
				Level:          2,
				BestCombo:      8,
				SeamsLocked:    9,
				WrongSeams:     1,
				FieldsCorrect:  2,
				FieldsAnswered: 3,
				ElapsedSeconds: 120,
				Reason:         "HULL BREACH",
			},
			{
				ID:             "arcade-3",
				Activity:       ActivityFields,
				Entrypoint:     "arcade",
				CompletedAt:    t3,
				Topic:          "tcp",
				Score:          1400,
				PacketsCleared: 2,
				Level:          1,
				BestCombo:      5,
				FieldsCorrect:  5,
				FieldsAnswered: 6,
				ElapsedSeconds: 80,
				Reason:         "quit",
			},
		},
	}

	telFile := &telemetry.File{
		Version: 1,
		Events: []telemetry.Event{
			// Legacy pre-arcade.yaml run: MUST be included once.
			{
				Timestamp:       t1,
				Kind:            telemetry.EventCheckPass,
				Exercise:        "hex-arcade-run",
				Track:           "gx-ia",
				Tags:            []string{"ipv4", "hex-decode", "seamsweep"},
				Note:            "score=1800 packets=2 level=1 best_combo=6 fields=2/2 reason=STACK OVERFLOW",
				DurationSeconds: 70,
			},
			// Sub-events from the same run MUST NOT be counted as extra runs or extra field answers.
			{
				Timestamp: t1,
				Kind:      telemetry.EventQuizPass,
				Exercise:  "hex-ipv4-codex",
				Tags:      []string{"ipv4", "field-decode"},
			},
			{
				Timestamp: t1,
				Kind:      telemetry.EventQuizPass,
				Exercise:  "hex-ipv4-fields",
				Tags:      []string{"ipv4", "hex-decode"},
			},
			{
				Timestamp: t1,
				Kind:      telemetry.EventCheckPass,
				Exercise:  "hex-ipv4-seams",
				Tags:      []string{"ipv4", "hex-decode"},
			},
			// Telemetry mirror of arcade-2 with Source prefix: MUST NOT double-count.
			{
				Timestamp:       t2,
				Kind:            telemetry.EventCheckPass,
				Exercise:        "hex-arcade-run",
				Source:          TelemetrySourcePrefix + "arcade-2",
				Tags:            []string{"ipv6", "hex-decode", "seamsweep"},
				Note:            "score=3000 packets=3 level=2 best_combo=8 fields=2/3 reason=HULL BREACH",
				DurationSeconds: 120,
			},
			// Telemetry mirror of arcade-3 WITHOUT Source prefix (fingerprint match): MUST NOT double-count.
			{
				Timestamp:       t3,
				Kind:            telemetry.EventCheckPass,
				Exercise:        "hex-arcade-run",
				Tags:            []string{"tcp", "fields", "hex-decode", "seamsweep"},
				Note:            "activity=fields score=1400 packets=2 level=1 best_combo=5 fields=5/6 reason=quit",
				DurationSeconds: 80,
			},
		},
	}

	// hexBest equals arcade-2 score: should NOT add a fake run or note.
	report, err := BuildProgress(arcadeFile, telFile, 3000, ProgressOptions{})
	if err != nil {
		t.Fatalf("BuildProgress: %v", err)
	}
	if report.CountsTowardExercises || report.CountsTowardReadiness {
		t.Fatalf("arcade must never count toward exercises or readiness: %+v", report)
	}
	if report.TotalRuns != 3 {
		t.Fatalf("TotalRuns = %d, want 3 (legacy t1 + arcade-2 + arcade-3)", report.TotalRuns)
	}
	if report.TotalPacketsCleared != 7 {
		t.Fatalf("TotalPacketsCleared = %d, want 7 (2+3+2)", report.TotalPacketsCleared)
	}
	if report.TotalSeconds != 270 {
		t.Fatalf("TotalSeconds = %d, want 270 (70+120+80)", report.TotalSeconds)
	}
	if report.Bests.BestScore != 3000 || report.Bests.BestScoreSource != SourceArcade || report.Bests.BestPacketsCleared != 3 || report.Bests.BestCombo != 8 || report.Bests.BestLevel != 2 {
		t.Fatalf("unexpected Bests: %+v", report.Bests)
	}
	// Seam accuracy comes ONLY from runs with recorded seam attempts (arcade-2: 9/10 = 90%).
	if report.SeamAccuracy.Correct != 9 || report.SeamAccuracy.Attempts != 10 || report.SeamAccuracy.Percent == nil || *report.SeamAccuracy.Percent != 90 {
		t.Fatalf("unexpected SeamAccuracy: %+v", report.SeamAccuracy)
	}
	// Field accuracy sums all three runs without double-counting codex/fields sub-events: (2+2+5)/(2+3+6) = 9/11 = 82%.
	if report.FieldAccuracy.Correct != 9 || report.FieldAccuracy.Attempts != 11 || report.FieldAccuracy.Percent == nil || *report.FieldAccuracy.Percent != 82 {
		t.Fatalf("unexpected FieldAccuracy: %+v", report.FieldAccuracy)
	}
	// Recent runs must be sorted newest-first: t3, t2, t1.
	if len(report.Recent) != 3 || report.Recent[0].CompletedAt != t3 || report.Recent[1].CompletedAt != t2 || report.Recent[2].CompletedAt != t1 {
		t.Fatalf("unexpected recent ordering: %+v", report.Recent)
	}
	if report.Recent[2].Reason != "STACK OVERFLOW" || report.Recent[2].Source != SourceTelemetry || report.Recent[2].SeamAccuracy != nil {
		t.Fatalf("legacy telemetry run should keep multi-word reason and nil seam accuracy: %+v", report.Recent[2])
	}
	if len(report.Notes) != 0 {
		t.Fatalf("unexpected notes when hex_best matches recorded run: %v", report.Notes)
	}
}

func TestBuildProgressLegacyHexBestOnlyAndActivityFilter(t *testing.T) {
	// Legacy hex_best without any run records reports best honestly with 0 runs and nil accuracies.
	report, err := BuildProgress(nil, nil, 4200, ProgressOptions{})
	if err != nil {
		t.Fatalf("BuildProgress hex_best only: %v", err)
	}
	if !report.HasData || report.TotalRuns != 0 {
		t.Fatalf("expected HasData=true TotalRuns=0, got %+v", report)
	}
	if report.Bests.BestScore != 4200 || report.Bests.BestScoreSource != SourceHexBest || report.Bests.BestScoreActivity != ActivitySeamSweep {
		t.Fatalf("unexpected legacy best: %+v", report.Bests)
	}
	if report.SeamAccuracy.Percent != nil || report.FieldAccuracy.Percent != nil {
		t.Fatalf("zero-attempt accuracies must have nil percent, got seam=%+v field=%+v", report.SeamAccuracy, report.FieldAccuracy)
	}
	if len(report.Notes) == 0 {
		t.Fatalf("expected explanatory note for orphan legacy hex_best")
	}

	// Filtering to fields must NOT pull in legacy SEAMSWEEP hex_best.
	fieldsOnly, err := BuildProgress(nil, nil, 4200, ProgressOptions{Activity: "fields"})
	if err != nil {
		t.Fatalf("BuildProgress fields filter: %v", err)
	}
	if fieldsOnly.HasData || fieldsOnly.Bests.BestScore != 0 {
		t.Fatalf("fields filter must not inherit seamsweep hex_best: %+v", fieldsOnly)
	}

	// Unknown activity returns clear error.
	if _, err := BuildProgress(nil, nil, 0, ProgressOptions{Activity: "bogus"}); err == nil {
		t.Fatal("expected error for unknown activity")
	}
}

func TestLoadProgressIsReadOnlyOnMissingGymDir(t *testing.T) {
	gymDir := filepath.Join(t.TempDir(), ".gym")
	report, err := LoadProgress(gymDir, ProgressOptions{})
	if err != nil {
		t.Fatalf("LoadProgress: %v", err)
	}
	if report.HasData || report.TotalRuns != 0 {
		t.Fatalf("expected empty report, got %+v", report)
	}
	if _, err := os.Stat(gymDir); !os.IsNotExist(err) {
		t.Fatalf("LoadProgress must not create %s", gymDir)
	}

	var buf bytes.Buffer
	if err := RenderProgress(&buf, report); err != nil {
		t.Fatalf("RenderProgress empty: %v", err)
	}
	out := buf.String()
	for _, want := range []string{
		"Arcade Progress (offline)",
		"No arcade runs recorded yet.",
		"separate",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("empty render missing %q:\n%s", want, out)
		}
	}
}

func TestRenderProgressAndActivities(t *testing.T) {
	var actBuf bytes.Buffer
	if err := RenderActivities(&actBuf, Catalog()); err != nil {
		t.Fatalf("RenderActivities: %v", err)
	}
	for _, want := range []string{"seamsweep", "fields", "gymctl arcade hex", "gymctl hex", "does not count as exercise passes"} {
		if !strings.Contains(actBuf.String(), want) {
			t.Errorf("RenderActivities missing %q:\n%s", want, actBuf.String())
		}
	}

	report, err := BuildProgress(&File{
		Version: CurrentVersion,
		Runs: []RunRecord{
			{
				ID:             "r1",
				Activity:       ActivitySeamSweep,
				CompletedAt:    "2026-12-14T10:15:00Z",
				Topic:          "ipv6",
				Score:          4850,
				PacketsCleared: 5,
				Level:          3,
				BestCombo:      10,
				SeamsLocked:    14,
				WrongSeams:     2,
				FieldsCorrect:  3,
				FieldsAnswered: 4,
				ElapsedSeconds: 185,
				Reason:         "HULL BREACH",
			},
		},
	}, nil, 4850, ProgressOptions{RecentLimit: 5})
	if err != nil {
		t.Fatalf("BuildProgress: %v", err)
	}
	var progBuf bytes.Buffer
	if err := RenderProgress(&progBuf, report); err != nil {
		t.Fatalf("RenderProgress: %v", err)
	}
	out := progBuf.String()
	for _, want := range []string{
		"Runs:     1",
		"score 4850 (seamsweep)",
		"combo 10 (×6)",
		"seams 88% (14/16)",
		"fields 75% (3/4)",
		"HULL BREACH",
		"tracked separately from exercise passes and exam readiness",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("RenderProgress missing %q:\n%s", want, out)
		}
	}
}

func TestBuildProgressTrendComparesEqualWindows(t *testing.T) {
	run := func(i, score, seams, wrong, fc, fa int) RunRecord {
		return RunRecord{
			ID: fmt.Sprintf("r%02d", i), Activity: ActivitySeamSweep, Score: score,
			SeamsLocked: seams, WrongSeams: wrong, FieldsCorrect: fc, FieldsAnswered: fa,
			CompletedAt: time.Date(2026, 12, 1, 0, i, 0, 0, time.UTC).Format(time.RFC3339),
		}
	}
	tests := []struct {
		name string
		runs []RunRecord
		want *Trend
	}{
		{name: "one run has no trend", runs: []RunRecord{run(1, 100, 1, 0, 0, 0)}},
		{
			name: "three runs compare newest one with the one before",
			runs: []RunRecord{run(1, 100, 1, 1, 0, 0), run(2, 200, 1, 1, 0, 0), run(3, 400, 3, 1, 0, 0)},
			want: &Trend{
				Recent:   WindowStats{Runs: 1, AverageScore: 400, SeamAccuracy: NewAccuracy(3, 4), FieldAccuracy: NewAccuracy(0, 0)},
				Previous: WindowStats{Runs: 1, AverageScore: 200, SeamAccuracy: NewAccuracy(1, 2), FieldAccuracy: NewAccuracy(0, 0)},
			},
		},
	}
	var many []RunRecord
	for i := 1; i <= 12; i++ {
		score := 100
		if i > 7 {
			score = 300
		}
		many = append(many, run(i, score, 0, 0, i%2, 1))
	}
	tests = append(tests, struct {
		name string
		runs []RunRecord
		want *Trend
	}{
		name: "windows cap at five runs each",
		runs: many,
		want: &Trend{
			Recent:   WindowStats{Runs: 5, AverageScore: 300, SeamAccuracy: NewAccuracy(0, 0), FieldAccuracy: NewAccuracy(2, 5)},
			Previous: WindowStats{Runs: 5, AverageScore: 100, SeamAccuracy: NewAccuracy(0, 0), FieldAccuracy: NewAccuracy(3, 5)},
		},
	})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			report, err := BuildProgress(&File{Version: CurrentVersion, Runs: tt.runs}, nil, 0, ProgressOptions{})
			if err != nil {
				t.Fatal(err)
			}
			got, want := fmt.Sprintf("%+v", deref(report.Trend)), fmt.Sprintf("%+v", deref(tt.want))
			if got != want {
				t.Fatalf("trend = %s\nwant    %s", got, want)
			}
		})
	}
}

// deref renders a trend's accuracy pointers by value for comparison.
func deref(t *Trend) string {
	if t == nil {
		return "<nil>"
	}
	acc := func(a Accuracy) string {
		if a.Percent == nil {
			return fmt.Sprintf("%d/%d", a.Correct, a.Attempts)
		}
		return fmt.Sprintf("%d/%d=%d", a.Correct, a.Attempts, *a.Percent)
	}
	w := func(s WindowStats) string {
		return fmt.Sprintf("{runs:%d avg:%d seams:%s fields:%s}", s.Runs, s.AverageScore, acc(s.SeamAccuracy), acc(s.FieldAccuracy))
	}
	return w(t.Recent) + " vs " + w(t.Previous)
}

func TestRenderProgressTrendLine(t *testing.T) {
	report := &ProgressReport{HasData: true, TotalRuns: 2, Trend: &Trend{
		Recent:   WindowStats{Runs: 1, AverageScore: 400, SeamAccuracy: NewAccuracy(3, 4)},
		Previous: WindowStats{Runs: 1, AverageScore: 200, SeamAccuracy: NewAccuracy(1, 2)},
	}}
	var b bytes.Buffer
	if err := RenderProgress(&b, report); err != nil {
		t.Fatal(err)
	}
	want := "Trend:    last 1 vs previous 1 runs  ·  avg score 200 → 400 (+200)  ·  seams 50% → 75% (+25 pts)  ·  fields n/a"
	if !strings.Contains(b.String(), want) {
		t.Fatalf("missing %q in:\n%s", want, b.String())
	}
}

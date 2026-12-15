package cli

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/spf13/cobra"

	"gymctl/internal/arcade"
	internalexam "gymctl/internal/exam"
	"gymctl/internal/hexdrill"
	"gymctl/internal/progress"
	"gymctl/internal/telemetry"
)

type arcadeTestEnv struct {
	t      *testing.T
	home   string
	gymDir string
	now    time.Time
}

func newArcadeTestEnv(t *testing.T) *arcadeTestEnv {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("GYMCTL_TASKS_DIRS", "")
	t.Setenv("GYMCTL_TASKS_DIR", "")

	env := &arcadeTestEnv{
		t:      t,
		home:   home,
		gymDir: filepath.Join(home, ".gym"),
		now:    time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC),
	}

	prevTasks := tasksDir
	prevProgress := progressFile
	prevFormat := outputFormat
	prevJSON := outputJSON
	prevNow := arcadeNow
	prevRunner := runHexProgram

	t.Cleanup(func() {
		tasksDir = prevTasks
		progressFile = prevProgress
		outputFormat = prevFormat
		outputJSON = prevJSON
		arcadeNow = prevNow
		runHexProgram = prevRunner
	})

	// Point to a non-existent catalog and isolated progress file.
	tasksDir = filepath.Join(home, "missing-catalog")
	progressFile = filepath.Join(home, ".gym", "progress.yaml")
	outputFormat = "table"
	outputJSON = false
	arcadeNow = func() time.Time { return env.now }

	return env
}

// runStandalone executes newArcadeCmd and newHexCmd under a stand-in parent
// that mirrors rootCmd's persistent flags and fails if root catalog discovery
// would have been invoked.
func (e *arcadeTestEnv) run(args ...string) (string, error) {
	e.t.Helper()
	outputFormat = "table"
	outputJSON = false

	parent := &cobra.Command{
		Use:           "gymctl",
		SilenceErrors: true,
		SilenceUsage:  true,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			return fmt.Errorf("root catalog discovery should not run for %s", cmd.CommandPath())
		},
	}
	parent.PersistentFlags().StringVar(&tasksDir, "tasks-dir", tasksDir, "")
	parent.PersistentFlags().StringVar(&progressFile, "progress-file", progressFile, "")
	parent.PersistentFlags().StringVarP(&outputFormat, "output", "o", "table", "")
	parent.PersistentFlags().BoolVar(&outputJSON, "json", false, "")
	parent.AddCommand(newArcadeCmd(), newHexCmd())

	var out bytes.Buffer
	parent.SetOut(&out)
	parent.SetErr(&out)
	parent.SetArgs(args)
	err := parent.Execute()
	return out.String(), err
}

func arcadeKey(s string) tea.KeyPressMsg {
	if len(s) == 1 {
		r := rune(s[0])
		return tea.KeyPressMsg{Code: r, Text: s}
	}
	switch s {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "space":
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	default:
		r := []rune(s)[0]
		return tea.KeyPressMsg{Code: r, Text: s}
	}
}

func sendKey(m hexdrill.Model, key string) hexdrill.Model {
	next, _ := m.Update(arcadeKey(key))
	return next.(hexdrill.Model)
}

func sendText(m hexdrill.Model, text string) hexdrill.Model {
	for _, r := range text {
		next, _ := m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
		m = next.(hexdrill.Model)
	}
	return m
}

func TestArcadeEmptyProgressAndListWithoutCatalogIsReadOnly(t *testing.T) {
	env := newArcadeTestEnv(t)

	out, err := env.run("arcade", "list")
	if err != nil {
		t.Fatalf("arcade list: %v\n%s", err, out)
	}
	for _, want := range []string{"seamsweep", "fields", "gymctl hex"} {
		if !strings.Contains(out, want) {
			t.Errorf("arcade list missing %q:\n%s", want, out)
		}
	}

	out, err = env.run("arcade", "list", "--json")
	if err != nil {
		t.Fatalf("arcade list --json: %v\n%s", err, out)
	}
	var listResp struct {
		Offline               bool                  `json:"offline"`
		CountsTowardExercises bool                  `json:"countsTowardExercises"`
		CountsTowardReadiness bool                  `json:"countsTowardReadiness"`
		Activities            []arcade.ActivityInfo `json:"activities"`
	}
	if err := json.Unmarshal([]byte(out), &listResp); err != nil {
		t.Fatalf("decode arcade list json: %v\n%s", err, out)
	}
	if !listResp.Offline || listResp.CountsTowardExercises || listResp.CountsTowardReadiness || len(listResp.Activities) != 2 {
		t.Fatalf("unexpected arcade list json: %+v", listResp)
	}

	out, err = env.run("arcade", "progress")
	if err != nil {
		t.Fatalf("arcade progress empty: %v\n%s", err, out)
	}
	if !strings.Contains(out, "No arcade runs recorded yet.") {
		t.Fatalf("unexpected empty progress output:\n%s", out)
	}

	out, err = env.run("arcade", "progress", "-o", "json")
	if err != nil {
		t.Fatalf("arcade progress -o json: %v\n%s", err, out)
	}
	var report arcade.ProgressReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("decode empty progress json: %v\n%s", err, out)
	}
	if !report.Offline || report.CountsTowardExercises || report.CountsTowardReadiness || report.HasData || report.TotalRuns != 0 {
		t.Fatalf("unexpected empty progress report: %+v", report)
	}
	if report.SeamAccuracy.Percent != nil || report.FieldAccuracy.Percent != nil {
		t.Fatalf("empty accuracy percent must be nil: seam=%+v field=%+v", report.SeamAccuracy, report.FieldAccuracy)
	}

	// Strictly read-only: ~/.gym must not exist.
	if _, err := os.Stat(env.gymDir); !os.IsNotExist(err) {
		t.Fatalf("read-only arcade commands must not create %s", env.gymDir)
	}
}

func TestArcadeAndHexRecordRunsWithoutDoubleCountingOrExercisePasses(t *testing.T) {
	env := newArcadeTestEnv(t)

	// 1. Run SEAMSWEEP via `gymctl arcade`: 1 wrong seam + all true seams for ipv4 seed 3.
	chIPv4 := hexdrill.Generate("ipv4", 3)
	wrongOff := 1
	for off := 1; off < len(chIPv4.Raw); off++ {
		found := false
		for _, s := range chIPv4.TrueSeams {
			if s == off {
				found = true
				break
			}
		}
		if !found {
			wrongOff = off
			break
		}
	}
	runHexProgram = func(m hexdrill.Model) error {
		for i := 0; i < wrongOff; i++ {
			m = sendKey(m, "l")
		}
		m = sendKey(m, "s") // wrong seam
		cur := wrongOff
		for _, seam := range chIPv4.TrueSeams {
			for cur < seam {
				m = sendKey(m, "l")
				cur++
			}
			for cur > seam {
				m = sendKey(m, "h")
				cur--
			}
			m = sendKey(m, "s")
		}
		_ = sendKey(m, "q")
		return nil
	}

	out, err := env.run("arcade", "--topic", "ipv4", "--no-intro", "--seed", "3")
	if err != nil {
		t.Fatalf("gymctl arcade: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Arcade progress saved") {
		t.Fatalf("expected save confirmation in output:\n%s", out)
	}

	// 2. Run SEAMSWEEP via backwards-compatible `gymctl hex` (all true seams, 0 mistakes).
	env.now = env.now.Add(5 * time.Minute)
	chIPv6 := hexdrill.Generate("ipv6", 1)
	runHexProgram = func(m hexdrill.Model) error {
		cur := 0
		for _, seam := range chIPv6.TrueSeams {
			for cur < seam {
				m = sendKey(m, "l")
				cur++
			}
			m = sendKey(m, "s")
		}
		_ = sendKey(m, "q")
		return nil
	}
	out, err = env.run("hex", "--topic", "ipv6", "--no-intro", "--seed", "1")
	if err != nil {
		t.Fatalf("gymctl hex: %v\n%s", err, out)
	}

	// 3. Run Field Quiz via `gymctl arcade fields` (answer every field correctly).
	env.now = env.now.Add(5 * time.Minute)
	runHexProgram = func(m hexdrill.Model) error {
		for _, f := range chIPv6.Fields {
			m = sendText(m, f.Expected[0])
			m = sendKey(m, "enter")
		}
		m = sendKey(m, "esc")
		_ = sendKey(m, "q")
		return nil
	}
	out, err = env.run("arcade", "fields", "--topic", "ipv6", "--no-intro", "--seed", "1")
	if err != nil {
		t.Fatalf("gymctl arcade fields: %v\n%s", err, out)
	}

	// Verify NO exercise progress or exam readiness state was written.
	if _, err := os.Stat(progressFile); !os.IsNotExist(err) {
		t.Fatalf("arcade must never create or modify %s", progressFile)
	}
	pf, err := progress.Load(progressFile)
	if err != nil {
		t.Fatalf("progress.Load: %v", err)
	}
	if len(pf.Exercises) != 0 || len(pf.AttemptLog) != 0 {
		t.Fatalf("arcade must never create exercise passes or attempt logs: %+v", pf)
	}

	// Verify telemetry.yaml also recorded events, yet arcade progress does NOT double-count.
	tel, err := telemetry.Load(env.gymDir)
	if err != nil {
		t.Fatalf("telemetry.Load: %v", err)
	}
	arcadeRunEvents := 0
	for _, ev := range tel.Events {
		if ev.Exercise == "hex-arcade-run" {
			arcadeRunEvents++
		}
	}
	if arcadeRunEvents != 3 {
		t.Fatalf("expected 3 hex-arcade-run telemetry events, got %d", arcadeRunEvents)
	}

	out, err = env.run("arcade", "progress", "--json")
	if err != nil {
		t.Fatalf("arcade progress --json: %v\n%s", err, out)
	}
	var report arcade.ProgressReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("decode progress json: %v\n%s", err, out)
	}

	if report.CountsTowardExercises || report.CountsTowardReadiness {
		t.Fatalf("arcade report must never claim exercise passes or readiness: %+v", report)
	}
	if report.TotalRuns != 3 {
		t.Fatalf("TotalRuns = %d, want 3 (no double-counting)", report.TotalRuns)
	}
	if report.TotalPacketsCleared != 3 {
		t.Fatalf("TotalPacketsCleared = %d, want 3", report.TotalPacketsCleared)
	}
	wantSeamsCorrect := len(chIPv4.TrueSeams) + len(chIPv6.TrueSeams)
	wantSeamAttempts := wantSeamsCorrect + 1
	if report.SeamAccuracy.Correct != wantSeamsCorrect || report.SeamAccuracy.Attempts != wantSeamAttempts {
		t.Fatalf("SeamAccuracy = %+v, want %d/%d", report.SeamAccuracy, wantSeamsCorrect, wantSeamAttempts)
	}
	if report.FieldAccuracy.Correct != len(chIPv6.Fields) || report.FieldAccuracy.Attempts != len(chIPv6.Fields) || report.FieldAccuracy.Percent == nil || *report.FieldAccuracy.Percent != 100 {
		t.Fatalf("FieldAccuracy = %+v, want %d/%d (100%%)", report.FieldAccuracy, len(chIPv6.Fields), len(chIPv6.Fields))
	}
	if len(report.Activities) != 2 || report.Activities[0].ID != arcade.ActivitySeamSweep || report.Activities[0].Runs != 2 || report.Activities[1].ID != arcade.ActivityFields || report.Activities[1].Runs != 1 {
		t.Fatalf("unexpected Activities summary: %+v", report.Activities)
	}

	// Verify --limit and --activity filtering.
	out, err = env.run("arcade", "progress", "--limit", "2", "--json")
	if err != nil {
		t.Fatalf("arcade progress --limit 2: %v\n%s", err, out)
	}
	var limited arcade.ProgressReport
	if err := json.Unmarshal([]byte(out), &limited); err != nil {
		t.Fatalf("decode limited json: %v", err)
	}
	if limited.TotalRuns != 3 || len(limited.Recent) != 2 {
		t.Fatalf("expected TotalRuns=3 Recent=2, got TotalRuns=%d Recent=%d", limited.TotalRuns, len(limited.Recent))
	}

	out, err = env.run("arcade", "progress", "--activity", "fields", "--json")
	if err != nil {
		t.Fatalf("arcade progress --activity fields: %v\n%s", err, out)
	}
	var fieldsReport arcade.ProgressReport
	if err := json.Unmarshal([]byte(out), &fieldsReport); err != nil {
		t.Fatalf("decode fields json: %v", err)
	}
	if fieldsReport.TotalRuns != 1 || fieldsReport.SeamAccuracy.Percent != nil {
		t.Fatalf("unexpected fields filter report: %+v", fieldsReport)
	}
}

func TestArcadeUntouchedQuitSkippedWhileFailedRunRecorded(t *testing.T) {
	env := newArcadeTestEnv(t)

	// Immediate quit with zero interaction must not pollute history.
	runHexProgram = func(m hexdrill.Model) error {
		_ = sendKey(m, "q")
		return nil
	}
	out, err := env.run("arcade", "--topic", "ipv4", "--no-intro", "--seed", "1")
	if err != nil {
		t.Fatalf("untouched quit: %v\n%s", err, out)
	}
	if strings.Contains(out, "Arcade progress saved") {
		t.Fatalf("untouched quit should not claim progress saved:\n%s", out)
	}

	out, err = env.run("arcade", "progress", "--json")
	if err != nil {
		t.Fatalf("arcade progress after untouched quit: %v", err)
	}
	var empty arcade.ProgressReport
	if err := json.Unmarshal([]byte(out), &empty); err != nil {
		t.Fatalf("decode empty: %v", err)
	}
	if empty.TotalRuns != 0 || empty.HasData {
		t.Fatalf("untouched quit polluted progress: %+v", empty)
	}

	// A real failed run (1 wrong seam, 0 packets cleared) MUST be recorded honestly.
	ch := hexdrill.Generate("ipv4", 1)
	wrongOff := 1
	for off := 1; off < len(ch.Raw); off++ {
		isSeam := false
		for _, s := range ch.TrueSeams {
			if s == off {
				isSeam = true
				break
			}
		}
		if !isSeam {
			wrongOff = off
			break
		}
	}
	runHexProgram = func(m hexdrill.Model) error {
		for i := 0; i < wrongOff; i++ {
			m = sendKey(m, "l")
		}
		m = sendKey(m, "s") // wrong seam -> hull damage + wrong flag
		_ = sendKey(m, "q")
		return nil
	}
	if _, err := env.run("arcade", "--topic", "ipv4", "--no-intro", "--seed", "1"); err != nil {
		t.Fatalf("failed run: %v", err)
	}

	out, err = env.run("arcade", "progress", "--json")
	if err != nil {
		t.Fatalf("arcade progress after failed run: %v", err)
	}
	var failed arcade.ProgressReport
	if err := json.Unmarshal([]byte(out), &failed); err != nil {
		t.Fatalf("decode failed: %v", err)
	}
	if failed.TotalRuns != 1 || failed.SeamAccuracy.Correct != 0 || failed.SeamAccuracy.Attempts != 1 || failed.SeamAccuracy.Percent == nil || *failed.SeamAccuracy.Percent != 0 {
		t.Fatalf("failed run should be recorded with 0/1 (0%%) seam accuracy, got %+v", failed)
	}
}

func TestArcadeLegacyTelemetryAndHexBestCompatibility(t *testing.T) {
	env := newArcadeTestEnv(t)

	if err := os.MkdirAll(env.gymDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(arcade.HexBestPath(env.gymDir), []byte("9999\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := telemetry.Save(env.gymDir, &telemetry.File{
		Version: 1,
		Events: []telemetry.Event{
			{
				Timestamp:       "2026-12-13T18:00:00Z",
				Kind:            telemetry.EventCheckPass,
				Exercise:        "hex-arcade-run",
				Track:           "gx-ia",
				Tags:            []string{"ipv4", "hex-decode", "seamsweep"},
				Note:            "score=2100 packets=2 level=1 best_combo=6 fields=3/4 reason=HULL BREACH",
				DurationSeconds: 90,
			},
			{
				Timestamp: "2026-12-13T18:00:00Z",
				Kind:      telemetry.EventQuizPass,
				Exercise:  "hex-ipv4-codex",
				Tags:      []string{"ipv4", "field-decode"},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}

	out, err := env.run("arcade", "progress", "--json")
	if err != nil {
		t.Fatalf("arcade progress legacy: %v\n%s", err, out)
	}
	var legacy arcade.ProgressReport
	if err := json.Unmarshal([]byte(out), &legacy); err != nil {
		t.Fatalf("decode legacy json: %v", err)
	}
	if legacy.TotalRuns != 1 || legacy.Bests.BestScore != 9999 || legacy.Bests.BestScoreSource != arcade.SourceHexBest {
		t.Fatalf("unexpected legacy summary: %+v", legacy)
	}
	if legacy.FieldAccuracy.Correct != 3 || legacy.FieldAccuracy.Attempts != 4 || legacy.SeamAccuracy.Percent != nil {
		t.Fatalf("unexpected legacy accuracy: seam=%+v field=%+v", legacy.SeamAccuracy, legacy.FieldAccuracy)
	}

	// Recording a new run via `gymctl hex` should produce TotalRuns == 2 (1 legacy + 1 new).
	ch := hexdrill.Generate("ipv4", 2)
	runHexProgram = func(m hexdrill.Model) error {
		cur := 0
		for _, seam := range ch.TrueSeams {
			for cur < seam {
				m = sendKey(m, "l")
				cur++
			}
			m = sendKey(m, "s")
		}
		_ = sendKey(m, "q")
		return nil
	}
	if _, err := env.run("hex", "--topic", "ipv4", "--no-intro", "--seed", "2"); err != nil {
		t.Fatalf("gymctl hex after legacy: %v", err)
	}

	out, err = env.run("arcade", "progress", "--json")
	if err != nil {
		t.Fatalf("arcade progress combined: %v", err)
	}
	var combined arcade.ProgressReport
	if err := json.Unmarshal([]byte(out), &combined); err != nil {
		t.Fatalf("decode combined json: %v", err)
	}
	if combined.TotalRuns != 2 {
		t.Fatalf("TotalRuns = %d, want 2 (1 legacy + 1 new)", combined.TotalRuns)
	}
}

func TestArcadePreservesStrictExamRules(t *testing.T) {
	env := newArcadeTestEnv(t)

	strictSession := &internalexam.Session{
		Version:         2,
		ID:              "gx-ia-strict-test",
		ExamID:          "gx-ia",
		ExamName:        "GX-IA",
		Mode:            internalexam.ModeStrict,
		Status:          internalexam.StatusActive,
		DurationMinutes: 120,
		StartedAt:       env.now.Format(time.RFC3339),
		DeadlineAt:      env.now.Add(90 * time.Minute).Format(time.RFC3339),
	}
	if err := internalexam.SaveSession(env.gymDir, strictSession); err != nil {
		t.Fatal(err)
	}
	if err := internalexam.SetActiveSession(env.gymDir, strictSession.ID); err != nil {
		t.Fatal(err)
	}

	launched := false
	runHexProgram = func(m hexdrill.Model) error {
		launched = true
		return nil
	}

	for _, args := range [][]string{
		{"arcade", "--no-intro"},
		{"arcade", "hex", "--no-intro"},
		{"arcade", "fields", "--no-intro"},
		{"hex", "--no-intro"},
	} {
		_, err := env.run(args...)
		if err == nil || !strings.Contains(err.Error(), "strict exam") || !strings.Contains(err.Error(), "gymctl exam submit") {
			t.Fatalf("args %v: expected strict exam lock error, got %v", args, err)
		}
	}
	if launched {
		t.Fatal("interactive arcade TUI must never launch during an active strict exam")
	}

	// Read-only arcade progress and list remain allowed and do not mutate the strict exam.
	if _, err := env.run("arcade", "progress", "--json"); err != nil {
		t.Fatalf("arcade progress should remain allowed during strict exam: %v", err)
	}
	if _, err := env.run("arcade", "list", "--json"); err != nil {
		t.Fatalf("arcade list should remain allowed during strict exam: %v", err)
	}
	if active, locked := internalexam.IsStrictExamActive(env.gymDir); !locked || active.ID != strictSession.ID {
		t.Fatalf("strict exam session must remain intact: active=%+v locked=%v", active, locked)
	}

	// Practice-mode exam must NOT block arcade.
	strictSession.Mode = internalexam.ModePractice
	if err := internalexam.SaveSession(env.gymDir, strictSession); err != nil {
		t.Fatal(err)
	}
	if _, err := env.run("arcade", "--no-intro"); err != nil {
		t.Fatalf("practice exam must not block arcade: %v", err)
	}
	if !launched {
		t.Fatal("expected arcade to launch during practice-mode exam")
	}
}

func TestHexAndArcadePCAPCompatibilityAndFlagErrors(t *testing.T) {
	env := newArcadeTestEnv(t)

	// Write a minimal valid libpcap file containing one generated IPv6 frame.
	frame := hexdrill.Generate("ipv6", 1).Raw
	pcapPath := filepath.Join(t.TempDir(), "sample.pcap")
	var buf []byte
	hdr := make([]byte, 24)
	binary.LittleEndian.PutUint32(hdr[0:4], 0xa1b2c3d4)
	binary.LittleEndian.PutUint16(hdr[4:6], 2)
	binary.LittleEndian.PutUint16(hdr[6:8], 4)
	binary.LittleEndian.PutUint32(hdr[16:20], 65535)
	binary.LittleEndian.PutUint32(hdr[20:24], 1)
	buf = append(buf, hdr...)
	rec := make([]byte, 16)
	binary.LittleEndian.PutUint32(rec[8:12], uint32(len(frame)))
	binary.LittleEndian.PutUint32(rec[12:16], uint32(len(frame)))
	buf = append(buf, rec...)
	buf = append(buf, frame...)
	if err := os.WriteFile(pcapPath, buf, 0o644); err != nil {
		t.Fatal(err)
	}

	dissected := hexdrill.DissectEthernetFrame(frame, "PCAP Packet #1/1", 1)
	runHexProgram = func(m hexdrill.Model) error {
		cur := 0
		for _, seam := range dissected.TrueSeams {
			for cur < seam {
				m = sendKey(m, "l")
				cur++
			}
			m = sendKey(m, "s")
		}
		_ = sendKey(m, "q")
		return nil
	}

	// Positional pcap argument on `gymctl hex` (legacy compat).
	if _, err := env.run("hex", pcapPath); err != nil {
		t.Fatalf("gymctl hex <pcap>: %v", err)
	}
	// Flagged pcap argument on `gymctl arcade hex`.
	env.now = env.now.Add(time.Minute)
	if _, err := env.run("arcade", "hex", "--pcap", pcapPath); err != nil {
		t.Fatalf("gymctl arcade hex --pcap: %v", err)
	}

	out, err := env.run("arcade", "progress", "--json")
	if err != nil {
		t.Fatalf("arcade progress after pcap: %v", err)
	}
	var report arcade.ProgressReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("decode pcap progress: %v", err)
	}
	if report.TotalRuns != 2 || !report.Recent[0].PCAP || !report.Recent[1].PCAP {
		t.Fatalf("expected 2 PCAP runs recorded, got %+v", report)
	}

	// Flag validation errors.
	if _, err := env.run("arcade", "--json"); err == nil || !strings.Contains(err.Error(), "does not support JSON") {
		t.Fatalf("expected JSON rejection on interactive arcade, got %v", err)
	}
	if _, err := env.run("arcade", "progress", "--limit", "0"); err == nil {
		t.Fatal("expected error for --limit 0")
	}
	if _, err := env.run("arcade", "progress", "--activity", "nonexistent"); err == nil {
		t.Fatal("expected error for unknown --activity")
	}
}

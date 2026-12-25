package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gymctl/internal/focus"
	"gymctl/internal/progress"
	"gymctl/internal/scenario"
)

// ruleChecksYAML adds three script checks that all stop at the same unmet
// precondition, the way a rules file with two rules fails every rule check.
const ruleChecksYAML = `  checks:
    - name: one rule and it loads
      type: script
      script: "echo 'custom.rules holds 2 rules; at most 1 allowed'; exit 1"
    - name: rule fires on the attack
      type: script
      script: "echo 'custom.rules holds 2 rules; at most 1 allowed'; exit 1"
    - name: rule is silent on the control
      type: script
      script: "echo 'custom.rules holds 2 rules; at most 1 allowed'; exit 1"
`

func gradeWith(t *testing.T, h *practiceHarness, args ...string) (string, error) {
	t.Helper()
	return h.run(newGradeCmd(), append([]string{"grade-me"}, args...)...)
}

func TestGradeVerboseMatchesCheck(t *testing.T) {
	h := newGradeHarness(t)
	writeGymFile(t, filepath.Join(tasksDir, "grade-me", "task.yaml"), gradeTaskYAML+ruleChecksYAML)
	t.Setenv("ANSWER_C2_DOMAIN", "wrong.example")
	t.Setenv("ANSWER_SCAN_TYPE", "B")

	plain, err := gradeWith(t, h)
	if err == nil {
		t.Fatalf("grade passed:\n%s", plain)
	}
	for _, want := range []string{
		"c2_domain (C2 domain) - incorrect value for c2_domain",
		"one rule and it loads - custom.rules holds 2 rules; at most 1 allowed",
		"Run `gymctl grade --verbose`",
	} {
		if !strings.Contains(plain, want) {
			t.Errorf("default grade output is missing %q:\n%s", want, plain)
		}
	}
	if strings.Contains(plain, "bash -c") || strings.Contains(plain, "exit status") {
		t.Errorf("default grade output shows the harness command:\n%s", plain)
	}

	// The answers are saved, so --verbose needs no variables the second time.
	unsetEnv(t, "ANSWER_C2_DOMAIN")
	unsetEnv(t, "ANSWER_SCAN_TYPE")
	verbose, err := gradeWith(t, h, "--verbose")
	if err == nil || !strings.Contains(verbose, "bash -c") || !strings.Contains(verbose, "exit status 1") {
		t.Fatalf("grade --verbose should show the command: %v\n%s", err, verbose)
	}
	if strings.Contains(verbose, "Run `gymctl grade --verbose`") {
		t.Errorf("--verbose output still advises --verbose:\n%s", verbose)
	}

	check, err := h.run(newCheckCmd(), "grade-me")
	if err == nil || strings.Contains(check, "bash -c") || !strings.Contains(check, "Run `gymctl check --verbose`") ||
		!strings.Contains(check, "incorrect value for c2_domain") {
		t.Fatalf("default check output: %v\n%s", err, check)
	}
	if check, err = h.run(newCheckCmd(), "grade-me", "--verbose"); err == nil || !strings.Contains(check, "bash -c") {
		t.Fatalf("check --verbose should show the command: %v\n%s", err, check)
	}
}

func TestRepeatedReasonIsShownOnce(t *testing.T) {
	h := newGradeHarness(t)
	writeGymFile(t, filepath.Join(tasksDir, "grade-me", "task.yaml"), gradeTaskYAML+ruleChecksYAML)
	t.Setenv("ANSWER_C2_DOMAIN", "evil.example")
	t.Setenv("ANSWER_SCAN_TYPE", "B")

	out, err := gradeWith(t, h)
	if err == nil {
		t.Fatalf("grade passed:\n%s", out)
	}
	if n := strings.Count(out, "custom.rules holds 2 rules"); n != 1 {
		t.Errorf("the shared reason is printed %d times, want once:\n%s", n, out)
	}
	for _, name := range []string{"rule fires on the attack", "rule is silent on the control"} {
		if !strings.Contains(out, name+` - blocked by the same problem as "one rule and it loads"`) {
			t.Errorf("%q is not marked as blocked:\n%s", name, out)
		}
	}
	if !strings.Contains(out, "2/5") {
		t.Errorf("blocked checks still count as not passed:\n%s", out)
	}

	outputFormat = "json"
	cmd := newCheckCmd()
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	raw, _ := h.run(cmd, "grade-me")
	var got struct {
		Checks []struct {
			Name, Message, BlockedBy string
		}
	}
	if err := json.Unmarshal([]byte(raw), &got); err != nil || len(got.Checks) != 5 {
		t.Fatalf("json: %v\n%s", err, raw)
	}
	if got.Checks[2].BlockedBy != "" || got.Checks[3].BlockedBy != "one rule and it loads" || got.Checks[3].Message == "" {
		t.Errorf("json keeps each reason and names the blocking check: %+v", got.Checks)
	}
}

func TestEmptyAnswerVariableClearsSavedAnswer(t *testing.T) {
	h := newGradeHarness(t)
	t.Setenv("ANSWER_C2_DOMAIN", "old.example")
	t.Setenv("ANSWER_SCAN_TYPE", "B")
	if out, err := gradeWith(t, h); err == nil {
		t.Fatalf("a wrong domain passed:\n%s", out)
	}

	// Set but empty: the saved answer goes, and grade says so.
	t.Setenv("ANSWER_C2_DOMAIN", "")
	unsetEnv(t, "ANSWER_SCAN_TYPE")
	out, err := gradeWith(t, h)
	if err == nil || !strings.Contains(out, "Cleared the saved answer for c2_domain (ANSWER_C2_DOMAIN is set but empty)") {
		t.Fatalf("empty variable: %v\n%s", err, out)
	}
	if got := gradeAnswerFile(t); strings.Contains(got, "c2_domain") || !strings.Contains(got, "scan_type=B") {
		t.Fatalf("answer.txt = %q; want c2_domain removed and scan_type kept", got)
	}
	if !strings.Contains(out, "Still unanswered: c2_domain") || !strings.Contains(out, `missing key "c2_domain"`) {
		t.Errorf("the cleared answer should be graded as missing, not as the old value:\n%s", out)
	}

	// Clearing an answer that was never saved is not announced.
	if out, _ = gradeWith(t, h); strings.Contains(out, "Cleared the saved answer") {
		t.Errorf("nothing was saved to clear:\n%s", out)
	}

	// answer --set key= does the same.
	unsetEnv(t, "ANSWER_C2_DOMAIN")
	if out, err = h.run(newAnswerCmd(), "grade-me", "--set", "scan_type="); err != nil || !strings.Contains(out, "Cleared the saved answer for scan_type") {
		t.Fatalf("answer --set scan_type=: %v\n%s", err, out)
	}
	if got := gradeAnswerFile(t); strings.Contains(got, "scan_type") {
		t.Fatalf("answer.txt = %q; want scan_type removed", got)
	}
}

func TestCheckSaysWhichAnswersItGraded(t *testing.T) {
	h := newGradeHarness(t)
	t.Setenv("ANSWER_C2_DOMAIN", "old.example")
	t.Setenv("ANSWER_SCAN_TYPE", "B")
	if out, err := gradeWith(t, h); err == nil {
		t.Fatalf("a wrong domain passed:\n%s", out)
	}
	workDir, err := resolveWorkDir("grade-me")
	if err != nil {
		t.Fatal(err)
	}
	saved := "Grading the answers saved in " + filepath.Join(workDir, "answer.txt")

	// The environment matches the file: no warning.
	out, err := h.run(newCheckCmd(), "grade-me")
	if err == nil || !strings.Contains(out, saved) || strings.Contains(out, "does not read ANSWER_*") {
		t.Fatalf("check with matching variables: %v\n%s", err, out)
	}

	// The answer was corrected in the environment only.
	t.Setenv("ANSWER_C2_DOMAIN", "evil.example")
	out, err = h.run(newCheckCmd(), "grade-me")
	if err == nil {
		t.Fatalf("check must grade the saved file, not the environment:\n%s", out)
	}
	for _, want := range []string{saved, "ANSWER_C2_DOMAIN is set to something else", "Run `gymctl grade`"} {
		if !strings.Contains(out, want) {
			t.Errorf("check output is missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "ANSWER_SCAN_TYPE is") {
		t.Errorf("a variable equal to the saved answer was reported:\n%s", out)
	}

	outputFormat = "json"
	cmd := newCheckCmd()
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	raw, _ := h.run(cmd, "grade-me")
	var got struct {
		Answers struct {
			File            string
			UnusedAnswerEnv []string
		}
	}
	if err := json.Unmarshal([]byte(raw), &got); err != nil || got.Answers.File == "" || len(got.Answers.UnusedAnswerEnv) != 1 || got.Answers.UnusedAnswerEnv[0] != "ANSWER_C2_DOMAIN" {
		t.Fatalf("json answers source: %v %+v\n%s", err, got, raw)
	}
	outputFormat = "table"

	// grade reads the variable, and does not repeat the note.
	if out, err = gradeWith(t, h); err != nil || strings.Contains(out, "Grading the answers saved in") {
		t.Fatalf("grade: %v\n%s", err, out)
	}
}

func TestStartPrintsHowToEnterWorkspace(t *testing.T) {
	for _, tc := range []struct {
		name        string
		integration bool
		lead        string
	}{
		{name: "plain shell", lead: "To work there, run:"},
		{name: "shell integration", integration: true, lead: "In any other shell, run:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newGradeHarness(t)
			directives := ""
			if tc.integration {
				directives = filepath.Join(t.TempDir(), "directives")
			}
			t.Setenv(shellDirectivesEnv, directives)
			out, err := h.run(newStartCmd(), "grade-me")
			if err != nil {
				t.Fatalf("start: %v\n%s", err, out)
			}
			workDir, err := resolveWorkDir("grade-me")
			if err != nil {
				t.Fatal(err)
			}
			enter := "  cd '" + workDir + `' && eval "$(gymctl env)"`
			if strings.Count(out, enter+"\n") != 1 {
				t.Errorf("want the enter command %q exactly once:\n%s", enter, out)
			}
			if !strings.Contains(out, "Workspace: "+workDir+"\n") || !strings.Contains(out, tc.lead) {
				t.Errorf("missing the workspace path or %q:\n%s", tc.lead, out)
			}
			if n := strings.Count(out, "answer two questions"); n != 1 {
				t.Errorf("the brief is printed %d times, want once:\n%s", n, out)
			}
			if tc.integration {
				data, err := os.ReadFile(directives)
				if err != nil || !strings.Contains(string(data), "cd '"+workDir+"'") {
					t.Errorf("shell directives: %q, %v", data, err)
				}
			}
		})
	}
}

func lastAttempt(t *testing.T, h *practiceHarness) (progress.AttemptRecord, progress.ExerciseStatus) {
	t.Helper()
	file, err := progress.Load(h.progress)
	if err != nil || len(file.AttemptLog) == 0 {
		t.Fatalf("attempt log: %+v, %v", file, err)
	}
	rec := file.AttemptLog[len(file.AttemptLog)-1]
	return rec, file.Exercises[rec.Exercise]
}

func TestPassAfterFailedCheckIsCorrectedNotFirstTry(t *testing.T) {
	h := newGradeHarness(t)
	if out, err := h.run(newStartCmd(), "grade-me"); err != nil {
		t.Fatalf("start: %v\n%s", err, out)
	}
	t.Setenv("ANSWER_SCAN_TYPE", "B")
	t.Setenv("ANSWER_C2_DOMAIN", "wrong.example")
	if out, err := gradeWith(t, h); err == nil {
		t.Fatalf("a wrong answer passed:\n%s", out)
	}
	t.Setenv("ANSWER_C2_DOMAIN", "evil.example")
	out, err := gradeWith(t, h)
	if err != nil {
		t.Fatalf("corrected answer: %v\n%s", err, out)
	}
	rec, st := lastAttempt(t, h)
	if !rec.Passed || rec.ColdSolve || !rec.Corrected() || rec.FirstTry() || st.ColdPasses != 0 {
		t.Fatalf("a pass after a failed check must not be a cold solve: %+v %+v", rec, st)
	}
	if st.Readiness == progress.ReadinessExamReady {
		t.Fatalf("readiness = %s after a corrected pass", st.Readiness)
	}
	// Points are deliberately unchanged: only hints cost points.
	if st.Score != 10 {
		t.Fatalf("score = %d, want the full 10", st.Score)
	}
	if !strings.Contains(out, "corrected after 1 failed check") || !strings.Contains(out, "not counted as a first-try pass") || strings.Contains(out, "independent") {
		t.Errorf("debrief should say corrected:\n%s", out)
	}

	// A fresh attempt answered right the first time is a first-try pass,
	// and the earlier failures do not carry over.
	if out, err := h.run(newStartCmd(), "grade-me"); err != nil {
		t.Fatalf("restart: %v\n%s", err, out)
	}
	if out, err = gradeWith(t, h); err != nil {
		t.Fatalf("first-try answer: %v\n%s", err, out)
	}
	rec, st = lastAttempt(t, h)
	if !rec.ColdSolve || !rec.FirstTry() || rec.Corrected() || st.ColdPasses != 1 {
		t.Fatalf("first-try pass: %+v %+v", rec, st)
	}
	if !strings.Contains(out, "independent, first try") {
		t.Errorf("debrief should say first try:\n%s", out)
	}
}

func TestCleanFocusWorkspaces(t *testing.T) {
	home := t.TempDir()
	gym := filepath.Join(home, ".gym")
	parent := filepath.Dir(captureWorkspaces(gym))
	inGym := filepath.Join(gym, "focus", "rep-1", "answer.txt")
	relocated := filepath.Join(parent, "focus", "rep-2", "artifacts", "capture.pcap")
	workdir := filepath.Join(parent, "workdir", "drill", "answer.txt")
	for _, path := range []string{inGym, relocated, workdir} {
		writeGymFile(t, path, "x")
	}
	if err := os.Chmod(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := cleanFocusWorkspaces(gym); err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{filepath.Join(gym, "focus"), filepath.Join(parent, "focus")} {
		if _, err := os.Lstat(gone); !os.IsNotExist(err) {
			t.Errorf("%s was not removed: %v", gone, err)
		}
	}
	if _, err := os.Stat(workdir); err != nil {
		t.Errorf("focus cleanup removed an exercise workspace: %v", err)
	}

	// Links are removed or left alone, never followed.
	outside := filepath.Join(home, "thesis")
	writeGymFile(t, filepath.Join(outside, "chapter.txt"), "keep")
	if err := os.Symlink(outside, filepath.Join(gym, "focus")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(parent, "focus")); err != nil {
		t.Fatal(err)
	}
	if err := cleanFocusWorkspaces(gym); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(outside, "chapter.txt")); err != nil {
		t.Fatalf("cleanup followed a link: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(gym, "focus")); !os.IsNotExist(err) {
		t.Errorf("the link in the gym directory should be removed: %v", err)
	}

	// A parent that is not gymctl's private directory is not touched.
	if err := os.Remove(filepath.Join(parent, "focus")); err != nil {
		t.Fatal(err)
	}
	writeGymFile(t, filepath.Join(parent, "focus", "notes.txt"), "mine")
	if err := os.Chmod(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := cleanFocusWorkspaces(gym); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(parent, "focus", "notes.txt")); err != nil {
		t.Fatalf("cleanup removed files from a directory that is not private to gymctl: %v", err)
	}
}

func TestCleanClosesFocusRepetitionsAndKeepsEvidence(t *testing.T) {
	h := newPracticeHarness(t)
	book, err := focus.Load(h.progress)
	if err != nil {
		t.Fatal(err)
	}
	history := book.For("practice-alpha")
	history.Fields["port"] = &focus.Evidence{Misses: 2, Stage: "practice"}
	workspace := filepath.Join(h.gymDir, "focus", "practice-alpha-1")
	history.Active = &focus.Rep{Field: "port", Workspace: workspace}
	if err := book.Save(h.progress); err != nil {
		t.Fatal(err)
	}
	writeGymFile(t, filepath.Join(workspace, "answer.txt"), "80\n")
	writeGymFile(t, filepath.Join(focusPrivateDir(h.gymDir, workspace), privateKeyFilename), "{}")

	if out, err := h.run(newCleanCmd()); err != nil {
		t.Fatalf("clean: %v\n%s", err, out)
	}
	for _, gone := range []string{workspace, filepath.Join(h.gymDir, "state", ".focus")} {
		if _, err := os.Lstat(gone); !os.IsNotExist(err) {
			t.Errorf("%s was not removed: %v", gone, err)
		}
	}
	book, err = focus.Load(h.progress)
	if err != nil {
		t.Fatal(err)
	}
	if got := book.For("practice-alpha"); got.Active != nil || got.Fields["port"] == nil || got.Fields["port"].Misses != 2 {
		t.Fatalf("after clean: active=%+v fields=%+v", got.Active, got.Fields)
	}
}

func TestLearnPrintsUnmetPrerequisiteCommand(t *testing.T) {
	var out bytes.Buffer
	skillActivity{
		Skill: "header-ip", Exercise: "pkt-decode", Field: "ttl", Workspace: "/work/rep",
		Unmet:     []string{"tshark-fields", "bpf-primitives"},
		Questions: []activityQuestion{{Prompt: "What is the TTL?"}},
	}.print(&out)
	text := out.String()
	for _, want := range []string{
		"Prerequisites without a first-try pass: tshark-fields, bpf-primitives",
		"Practise tshark-fields first with: gymctl learn tshark-fields",
		"This repetition is open anyway",
		"Workspace  /work/rep",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("learn output is missing %q:\n%s", want, text)
		}
	}
	if strings.Index(text, "gymctl learn tshark-fields") > strings.Index(text, "Workspace ") {
		t.Errorf("the prerequisite advice must come before the repetition:\n%s", text)
	}

	out.Reset()
	skillActivity{Skill: "tshark-fields", Exercise: "pkt-fields", Field: "port", Workspace: "/work/rep", Questions: []activityQuestion{{Prompt: "Which port?"}}}.print(&out)
	if strings.Contains(out.String(), "Practise ") {
		t.Errorf("no prerequisite advice without unmet prerequisites:\n%s", out.String())
	}
}

const tolerantTaskYAML = `apiVersion: gym.jerry.io/v1
kind: Exercise
metadata:
  name: grade-me
  title: Grade me
  track: zz-practice
  order: 9
spec:
  difficulty: beginner
  estimatedTime: 5m
  points: 10
  description: read the timeline
  environment:
    type: local
  answers:
    answerKey: key.json
    fields:
      - key: first_contact_utc
        prompt: UTC time of first contact
        type: utc_timestamp
        expect:
          fromKey: .first_contact_utc
      - key: c2_domain
        prompt: C2 domain
        type: hostname
        expect:
          fromKey: .c2_domain
  hints:
    - cost: 0
      content: hint
`

func TestTolerantAnswerTypesEndToEnd(t *testing.T) {
	h := newGradeHarness(t)
	dir := filepath.Join(tasksDir, "grade-me")
	writeGymFile(t, filepath.Join(dir, "task.yaml"), tolerantTaskYAML)
	writeGymFile(t, filepath.Join(dir, "key.json"), `{"first_contact_utc": "2025-11-02T02:30:14Z", "c2_domain": "update.cdn-sync.example"}`)
	unsetEnv(t, "ANSWER_C2_DOMAIN")

	// A value of the wrong shape is rejected before it is saved.
	t.Setenv("ANSWER_FIRST_CONTACT_UTC", "half past two")
	if out, err := gradeWith(t, h); err == nil || !strings.Contains(err.Error(), "is not a UTC time") {
		t.Fatalf("unreadable time: %v\n%s", err, out)
	}

	// zeek-cut -u prints +0000, and DNS names often carry a trailing dot.
	t.Setenv("ANSWER_FIRST_CONTACT_UTC", "2025-11-02T02:30:14+0000")
	t.Setenv("ANSWER_C2_DOMAIN", "Update.CDN-Sync.example.")
	out, err := gradeWith(t, h)
	if err != nil || !strings.Contains(out, "2/2") {
		t.Fatalf("equivalent spellings should pass: %v\n%s", err, out)
	}

	entries, err := loadCatalogEntries()
	if err != nil {
		t.Fatal(err)
	}
	entry, ok := scenario.FindByName(entries, "grade-me")
	if !ok {
		t.Fatal("exercise not loaded")
	}
	var help bytes.Buffer
	printAnswerHelp(&help, entry.Exercise)
	if !strings.Contains(help.String(), "YYYY-MM-DDTHH:MM:SSZ") || !strings.Contains(help.String(), "trailing dot") {
		t.Errorf("answer help does not describe the accepted forms:\n%s", help.String())
	}
}

func TestFocusOffersTolerantFields(t *testing.T) {
	ex := &scenario.Exercise{}
	ex.Spec.Environment.Type = "local"
	ex.Spec.Generator = &scenario.GeneratorSpec{Command: []string{"gen"}, AnswerKey: "key.json"}
	ex.Spec.Answers = &scenario.AnswerSpec{Fields: []scenario.AnswerField{
		{Key: "first_contact_utc", Skill: "zeek-conn", Prompt: "UTC time of first contact", Type: scenario.TypeUTCTimestamp, Expect: &scenario.AnswerExpect{FromKey: ".first"}},
		{Key: "c2_domain", Skill: "zeek-dns", Prompt: "C2 domain", Type: scenario.TypeHostname, Expect: &scenario.AnswerExpect{FromKey: ".domain"}},
	}}
	keys, fields := focusFields(ex)
	if len(keys) != 2 || fields["first_contact_utc"].FieldType() != scenario.TypeUTCTimestamp || fields["c2_domain"].FieldType() != scenario.TypeHostname {
		t.Fatalf("focus fields = %v %+v", keys, fields)
	}
}

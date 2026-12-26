package cockpit

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"gymctl/internal/mcpserver"
	"gymctl/internal/scenario"
	"gymctl/internal/termemu"
)

const lockSuffix = "locked until the exam ends: finish it with `gymctl exam submit` or cancel it with `gymctl exam abort`"

// strictExam stands in for the CLI's lock helper: while on, every feature
// is refused in the helper's words.
type strictExam struct{ on bool }

func (s *strictExam) lock(feature string) error {
	if !s.on {
		return nil
	}
	return errors.New("strict exam zz-exam-1 is active (3h59m remaining) — " + feature + " " + lockSuffix)
}

func flat(s string) string { return strings.Join(strings.Fields(ansi.Strip(s)), " ") }

// During a strict exam a check replies "Saved; graded when the exam is
// submitted". The cockpit showed that as "Check error: Saved; ...". It is a
// saved state: no error, no verdict, no mark, no count, no pass or fail cue.
func TestStrictExamCheckIsSavedNotAnError(t *testing.T) {
	const note = "Saved; graded when the exam is submitted. frag-001 is question 2 of strict exam zz-exam-1, so no result is shown until `gymctl exam submit`."
	m := NewModel(Config{StrictLocked: true, RunCheck: func(context.Context, int64) (*mcpserver.CheckSummary, string, error) {
		return &mcpserver.CheckSummary{Exercise: "frag-001", Checks: []mcpserver.SafeCheckOutcome{}, GradedAtExamSubmit: true, Note: note}, "", nil
	}})
	next, run := m.Update(tea.KeyPressMsg{Code: 'k', Mod: tea.ModCtrl})
	if run == nil {
		t.Fatal("Ctrl+K did not run the check")
	}
	next, _ = next.Update(run())
	m = next.(Model)

	panel := flat(m.renderLeftPanel(60, 30))
	if !strings.Contains(panel, "SAVED · NOT GRADED YET") || !strings.Contains(panel, note) {
		t.Fatalf("the saved state is not shown:\n%s", panel)
	}
	screen := ansi.Strip(m.View().Content)
	for _, bad := range []string{"Check error", "error", "TRY AGAIN", "PASSED", "FAIL", "✗", "✓", "checks 0/0", "0/0", "Running checks", "passing", "not quite"} {
		if strings.Contains(screen, bad) {
			t.Fatalf("a strict exam check shows %q:\n%s", bad, screen)
		}
	}
	if m.statusNotice != "Saved · graded when the exam is submitted" {
		t.Fatalf("status = %q", m.statusNotice)
	}
	if m.checkErr != nil || m.vtFlashState != "" || m.vtToast != "" {
		t.Fatalf("pass/fail feedback fired: err %v flash %q toast %q", m.checkErr, m.vtFlashState, m.vtToast)
	}
	if status := m.buildProgramStatus("t"); status.State != tea.ProgramStateIdle {
		t.Fatalf("program status = %+v", status)
	}
	if _, yank := m.yankContext(); yank != nil && strings.Contains(m.statusNotice, "check results") {
		t.Fatal("yank offers check results that do not exist")
	}

	// Submitting the exam clears the saved state with the lock.
	next, _ = m.Update(examSubmitMsg{scorecard: "card"})
	if m = next.(Model); m.checkSummary != nil || m.cfg.StrictLocked {
		t.Fatal("the saved state outlived the exam")
	}
}

// An exercise outside the strict exam is refused, and a check that really
// could not run is an error. Neither leaves "Running checks..." in the
// status line.
func TestCheckRefusalAndErrorStates(t *testing.T) {
	m := NewModel(Config{})
	m.activeTab, m.checkRunning, m.statusNotice = TabChecks, true, "Running checks..."
	refusal := "strict exam zz-exam-1 is active (3h59m remaining) — checking exercises outside the exam is " + lockSuffix
	next, _ := m.Update(checkResultMsg{err: LockedError{Message: refusal}})
	locked := next.(Model)
	panel := flat(locked.renderLeftPanel(60, 30))
	if !strings.Contains(panel, "LOCKED") || !strings.Contains(panel, "checking exercises outside the exam is locked until the exam ends") {
		t.Fatalf("the refusal is not shown plainly:\n%s", panel)
	}
	if strings.Contains(panel, "Check error") || locked.checkErr != nil || strings.Contains(locked.statusNotice, "Running") {
		t.Fatalf("the refusal reads as an error: %q\n%s", locked.statusNotice, panel)
	}

	next, _ = m.Update(checkResultMsg{err: errors.New("exercise not found: frag-001")})
	failed := next.(Model)
	if panel := flat(failed.renderLeftPanel(60, 30)); !strings.Contains(panel, "Check error: exercise not found: frag-001") {
		t.Fatalf("a real error is hidden:\n%s", panel)
	}
	if failed.checkRunning || strings.Contains(failed.statusNotice, "Running") {
		t.Fatalf("status still says the check is running: %q", failed.statusNotice)
	}
}

// A check that found none of the learner's work is not a failed attempt, so
// it is not shown as one.
func TestNothingToGradeIsNotAFailure(t *testing.T) {
	m := NewModel(Config{AutoCoach: true})
	m.activeTab = TabChecks
	sum := &mcpserver.CheckSummary{TotalCount: 2, NothingToGrade: true, Checks: []mcpserver.SafeCheckOutcome{
		{Name: "report exists", Message: "report.txt is missing"},
		{Name: "report signed", Message: "report.txt is missing", BlockedBy: "report exists"},
	}}
	const debrief = "Nothing to grade yet: no answers or work files found. This check was not recorded as a failed attempt."
	var next tea.Model = m
	for range 2 {
		next, _ = next.Update(checkResultMsg{summary: sum, debrief: debrief})
	}
	m = next.(Model)
	panel := flat(m.renderLeftPanel(70, 30))
	if !strings.Contains(panel, "NOTHING TO GRADE YET") || strings.Contains(panel, "TRY AGAIN") || !strings.Contains(panel, debrief) {
		t.Fatalf("panel:\n%s", panel)
	}
	if got := strings.Count(panel, "report.txt is missing"); got != 1 || !strings.Contains(panel, `blocked by the same problem as "report exists"`) {
		t.Fatalf("the shared reason is shown %d times:\n%s", got, panel)
	}
	if m.vtFlashState == "fail" || m.vtToast != "" || !strings.Contains(m.statusNotice, "Nothing to grade yet") {
		t.Fatalf("flash %q toast %q status %q", m.vtFlashState, m.vtToast, m.statusNotice)
	}
	if m.coaching.cue != "" || m.coaching.requests != 0 {
		t.Fatalf("an empty check was coached as a setback: %+v", m.coaching)
	}
}

// Every surface a strict exam locks says so in the shared helper's words,
// asks the helper each time it is opened, and never calls what is locked.
func TestStrictExamLocksEverySurfacePlainly(t *testing.T) {
	exam := &strictExam{on: true}
	hints, asks, saves := 0, 0, 0
	ex := &scenario.Exercise{}
	ex.Spec.Answers = &scenario.AnswerSpec{Fields: []scenario.AnswerField{{Key: "src", Type: "string"}}}
	m := NewModel(Config{
		Exercise: ex,
		ExamLock: exam.lock,
		Context:  &mcpserver.ExerciseContext{Name: "frag-001"},
		Hints: func(string, *mcpserver.HintSnapshot) (*mcpserver.HintSnapshot, error) {
			hints++
			return &mcpserver.HintSnapshot{HintsRemaining: 1, NextHintCost: 5}, nil
		},
		AskCoach: func(context.Context, string, *termemu.Snapshot, bool, string) (string, int, error) {
			asks++
			return "reply", 1, nil
		},
		SaveAnswers: func(map[string]string) error { saves++; return nil },
	})
	m.width, m.height = 160, 50
	panel := func(m Model) string { return flat(m.renderLeftPanel(60, 30)) }
	assertLocked := func(name string, m Model, feature string) {
		t.Helper()
		p := panel(m)
		if !strings.Contains(p, "LOCKED") || !strings.Contains(p, "Strict exam zz-exam-1 is active") || !strings.Contains(p, feature+" locked until the exam ends") {
			t.Fatalf("%s does not say it is locked until the exam ends:\n%s", name, p)
		}
		for _, bad := range []string{"error", "Error", "panic", "unavailable"} {
			if strings.Contains(p, bad) {
				t.Fatalf("%s shows %q:\n%s", name, bad, p)
			}
		}
	}

	// Hints: Ctrl+G and :hints.
	next, cmd := m.Update(tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})
	if cmd != nil || hints != 0 {
		t.Fatal("a locked hint drawer asked for hints")
	}
	assertLocked("Ctrl+G", next.(Model), "hints are")
	next, cmd = m.executeCommand("hints")
	if cmd != nil {
		t.Fatal(":hints asked for hints")
	}
	assertLocked(":hints", next.(Model), "hints are")

	// Coach: Ctrl+T, the c key, :coach with a question, and typing in the tab.
	next, _ = m.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	assertLocked("Ctrl+T", next.(Model), "coaching is")
	for _, r := range "help" {
		next, _ = next.Update(nilKey(string(r)))
	}
	next, cmd = next.Update(nilKey("enter"))
	if cmd != nil || asks != 0 || next.(Model).coachInput != "" {
		t.Fatal("a locked coach took a question")
	}
	assertLocked("coach after Enter", next.(Model), "coaching is")
	if foot := ansi.Strip(next.(Model).renderFooter(160)); strings.Contains(foot, "Enter Ask") {
		t.Fatalf("the footer offers to ask a locked coach: %s", foot)
	}
	next, cmd = m.executeCommand("coach why is this empty")
	if cmd != nil || asks != 0 {
		t.Fatal(":coach asked a locked coach")
	}
	assertLocked(":coach", next.(Model), "coaching is")
	if got := next.(Model).statusNotice; got != "Coaching is locked until the exam ends" {
		t.Fatalf("status = %q", got)
	}
	normal := m
	normal.mode = ModeNormal
	next, _ = normal.Update(nilKey("c"))
	assertLocked("c", next.(Model), "coaching is")

	// Demos: F8, :demo and the palette say it in the status line.
	for name, open := range map[string]func() (tea.Model, tea.Cmd){
		"F8":    func() (tea.Model, tea.Cmd) { return m.Update(tea.KeyPressMsg{Code: tea.KeyF8}) },
		":demo": func() (tea.Model, tea.Cmd) { return m.executeCommand("demo row-filtering") },
	} {
		next, _ := open()
		if got := next.(Model); got.statusNotice != "Worked examples are locked until the exam ends" || got.demo != nil {
			t.Fatalf("%s: status = %q", name, got.statusNotice)
		}
	}

	// Answers are saved, and the notice does not offer a check.
	next, _ = m.Update(tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
	next, _ = next.Update(nilKey("x"))
	next, _ = next.Update(nilKey("enter"))
	if got := next.(Model).statusNotice; saves != 1 || got != "Saved · graded when the exam is submitted" {
		t.Fatalf("saves = %d, status = %q", saves, got)
	}
	next, _ = m.answerCommand("/answers src=10.0.0.9")
	if got := next.(Model).statusNotice; saves != 2 || got != "Saved · graded when the exam is submitted" {
		t.Fatalf("saves = %d, status = %q", saves, got)
	}

	// A refusal that arrives late, from a request already on its way.
	late := LockedError{Message: exam.lock("hints are").Error()}
	m.activeTab = TabHints
	next, _ = m.Update(hintResult{generation: m.generation, err: late})
	assertLocked("late hint refusal", next.(Model), "hints are")
	m.activeTab, m.coachRunning = TabCoach, true
	m.coachUI.StartTurn("why")
	next, _ = m.Update(coachReplyMsg{err: LockedError{Message: exam.lock("coaching is").Error()}})
	assertLocked("late coach refusal", next.(Model), "coaching is")
	if next.(Model).coachRunning || len(next.(Model).coachHistory) != 0 {
		t.Fatal("the late refusal was kept as a coach error")
	}

	// The exam ends in the embedded shell: the next look is unlocked.
	exam.on = false
	next, cmd = m.Update(tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})
	if cmd == nil {
		t.Fatal("hints stayed locked after the exam ended")
	}
	next, _ = next.Update(cmd())
	if p := panel(next.(Model)); hints != 1 || !strings.Contains(p, "5 pts") {
		t.Fatalf("hints = %d:\n%s", hints, p)
	}
	next, _ = m.executeCommand("coach why")
	if got := next.(Model); got.coachLocked != "" || !got.coachRunning {
		t.Fatal("the coach stayed locked after the exam ended")
	}
}

// Without a lock helper the flag alone still says the same thing.
func TestStrictFlagAloneLocksPlainly(t *testing.T) {
	m := NewModel(Config{StrictLocked: true})
	next, _ := m.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	if p := flat(next.(Model).renderLeftPanel(60, 20)); !strings.Contains(p, "coaching is locked until the exam ends") {
		t.Fatal(p)
	}
	// F8 with no demo terminal: nothing opens and the reason is given.
	plain := NewModel(Config{})
	next, _ = plain.Update(tea.KeyPressMsg{Code: tea.KeyF8})
	if got := next.(Model).statusNotice; !strings.Contains(got, "need the embedded terminal") {
		t.Fatalf("status = %q", got)
	}
}

// The scorecard is a Markdown report. The Exam tab showed its source:
// "**Verdict:**", "|---|---:|" and rows of pipes.
func TestSubmittedScorecardIsRendered(t *testing.T) {
	card := "# Exam Scorecard — Test Exam\n\n- **Verdict:** **FAIL** (0%; passing threshold 71%)\n\n## Domain Breakdown\n\n| Domain | Passed |\n|---|---:|\n| Network Forensics | 0/1 |\n"
	m := NewModel(Config{StrictLocked: true})
	next, _ := m.Update(examSubmitMsg{scorecard: card})
	m = next.(Model)
	panel := ansi.Strip(m.renderLeftPanel(60, 30))
	for _, want := range []string{"Exam Scorecard — Test Exam", "Verdict: FAIL (0%; passing threshold 71%)", "Domain Breakdown", "Network Forensics", "0/1"} {
		if !strings.Contains(panel, want) {
			t.Fatalf("scorecard lacks %q:\n%s", want, panel)
		}
	}
	for _, source := range []string{"**", "|---", "# Exam", "| Domain"} {
		if strings.Contains(panel, source) {
			t.Fatalf("scorecard shows Markdown source %q:\n%s", source, panel)
		}
	}
	if len(m.scorecardLines) != 1 {
		t.Fatalf("the rendered scorecard is not cached per width: %d", len(m.scorecardLines))
	}
}

// The brief of a packet drill names its placeholders in angle brackets and
// puts the command to run on an indented line. Both were lost in the panel.
func TestBriefKeepsPlaceholdersAndExamples(t *testing.T) {
	m := NewModel(Config{Context: &mcpserver.ExerciseContext{
		Title:       "Pick segments by TCP flags",
		Description: "Write filters on `tcp[13]`, not display filters.\n    tcpdump -nn -r \"$CAPTURE_FILE\" '<filter>' | wc -l\n\nReport your findings in this form:\n    syn_only_filter=<bpf filter>\n    null_filter=<bpf filter>\n",
	}})
	panel := ansi.Strip(m.renderLeftPanel(70, 30))
	for _, want := range []string{"'<filter>' | wc -l", "syn_only_filter=<bpf filter>", "null_filter=<bpf filter>"} {
		if !strings.Contains(panel, want) {
			t.Fatalf("brief lacks %q:\n%s", want, panel)
		}
	}
	for line := range strings.SplitSeq(panel, "\n") {
		if strings.Count(line, "_filter=") > 1 {
			t.Fatalf("the answer form is folded onto one line: %q", line)
		}
	}
}

package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"

	internalexam "gymctl/internal/exam"
	"gymctl/internal/focus"
	"gymctl/internal/learner"
	"gymctl/internal/mcpserver"
	"gymctl/internal/progress"
	"gymctl/internal/questions"
	"gymctl/internal/scenario"
	"gymctl/internal/telemetry"
)

// fullMCPSession connects to a server with every tool `gymctl mcp --teach
// --learner` registers, backed by the live backend.
func fullMCPSession(t *testing.T) *mcp.ClientSession {
	t.Helper()
	srv := mcpserver.New("test", liveMCPBackend{})
	mcpserver.AddTerminalHooks(srv, resolveGymDir, recordDemonstration)
	mcpserver.AddTeachingTools(srv, teachActivity)
	mcpserver.AddLearnerTools(srv, func(ctx context.Context, name string) (learner.Report, error) {
		path, err := lessonPath()
		if err != nil {
			return learner.Report{}, err
		}
		return learnerReport(ctx, path, name)
	}, skillPlanForTrack)
	ctx := t.Context()
	a, b := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(ctx, a, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "test"}, nil)
	s, err := client.Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func callTool(t *testing.T, s *mcp.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := s.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("CallTool(%s): %v", name, err)
	}
	return res.Content[0].(*mcp.TextContent).Text, res.IsError
}

// startTestExam makes an exam active over the named exercises. Those in
// visited have been opened.
func startTestExam(t *testing.T, gymDir, mode string, visited map[string]bool, exercises ...string) *internalexam.Session {
	t.Helper()
	now := time.Now().UTC()
	s := &internalexam.Session{
		ID: "zz-exam-1", ExamID: "zz-exam", ExamName: "Test Exam", Mode: mode, Backend: "local",
		DurationMinutes: 240, PassingScorePercent: 70, Status: internalexam.StatusActive,
		StartedAt: now.Format(time.RFC3339), DeadlineAt: now.Add(4 * time.Hour).Format(time.RFC3339), LastFocusAt: now.Format(time.RFC3339),
	}
	for i, name := range exercises {
		s.Questions = append(s.Questions, internalexam.QuestionState{Index: i + 1, Exercise: name, Domain: "Everything", Visited: visited[name], Seed: int64(i + 1)})
	}
	if err := internalexam.SaveSession(gymDir, s); err != nil {
		t.Fatal(err)
	}
	if err := internalexam.SetActiveSession(gymDir, s.ID); err != nil {
		t.Fatal(err)
	}
	return s
}

func telemetryKinds(t *testing.T, gymDir string) []string {
	t.Helper()
	f, err := telemetry.Load(gymDir)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, ev := range f.Events {
		kinds = append(kinds, string(ev.Kind))
	}
	return kinds
}

const strictLockSuffix = "locked until the exam ends: finish it with `gymctl exam submit` or cancel it with `gymctl exam abort`"

// TestStrictExamLeaksNothingOverMCP is the exam-integrity guarantee for
// agents: with a strict exam active every registered tool either is on the
// allow-list or refuses with the one lock message, and the allow-listed
// answer and check tools say only that the work was saved.
func TestStrictExamLeaksNothingOverMCP(t *testing.T) {
	gymDir := newTutorPack(t)
	ctx := t.Context()
	backend := liveMCPBackend{}
	if _, err := backend.StartExercise(ctx, "tutor-frag-001", false); err != nil {
		t.Fatal(err)
	}
	s := fullMCPSession(t)
	startTestExam(t, gymDir, internalexam.ModeStrict, map[string]bool{"tutor-frag-001": true}, "tutor-frag-001", "tutor-bpf-001")

	listed, err := s.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed.Tools) < 25 {
		t.Fatalf("only %d tools registered", len(listed.Tools))
	}
	allowed := mcpserver.StrictExamTools()
	// Arguments that would make each tool do real work outside an exam.
	args := map[string]any{
		"exercise": "tutor-frag-001", "questionId": "tq-mcq", "answer": "B", "track": "zz-tutor", "target": "zz-tutor",
		"skill": "ip-id", "workspace": "/nowhere", "session": "s", "command": "pwd", "kind": "card", "title": "t", "body": "b",
		"passed": true, "score": 100, "unlock": true, "coachTier": 2,
	}
	for _, tool := range listed.Tools {
		if slices.Contains(allowed, tool.Name) {
			continue
		}
		t.Run(tool.Name, func(t *testing.T) {
			text, isErr := callTool(t, s, tool.Name, args)
			if !isErr || !strings.Contains(text, "strict exam zz-exam-1 is active") || !strings.Contains(text, strictLockSuffix) {
				t.Fatalf("not refused with the strict-exam message: %s", text)
			}
			if strings.Contains(text, "last wins") || strings.Contains(text, "ip.frag_offset") || strings.Contains(text, tutorPackAnswerKey) {
				t.Fatalf("leaked exercise content: %s", text)
			}
		})
	}

	// Saving answers works, and says nothing about whether they are right.
	submit := func(answers map[string]any) string {
		t.Helper()
		text, isErr := callTool(t, s, "gym_answer_submit", map[string]any{"exercise": "tutor-frag-001", "answers": answers})
		if isErr || !strings.Contains(text, "graded when the exam is submitted") || strings.Contains(text, "gym_check to grade") {
			t.Fatalf("gym_answer_submit during a strict exam: %s", text)
		}
		return text
	}
	check := func(exercise string) string {
		t.Helper()
		text, isErr := callTool(t, s, "gym_check", map[string]any{"exercise": exercise})
		if isErr {
			t.Fatalf("gym_check: %s", text)
		}
		sum := decodeJSON[mcpserver.CheckSummary](t, text)
		if !sum.GradedAtExamSubmit || len(sum.Checks) != 0 || sum.AllPassed || sum.PassedCount != 0 || sum.TotalCount != 0 || sum.Recorded || sum.Score != 0 ||
			!strings.Contains(sum.Note, "graded when the exam is submitted") {
			t.Fatalf("gym_check gave a verdict during a strict exam: %s", text)
		}
		for _, leak := range []string{"frag_id", "verdict", "carved", "passed\": true", tutorPackAnswerKey} {
			if strings.Contains(text, leak) {
				t.Fatalf("gym_check leaked %q: %s", leak, text)
			}
		}
		return text
	}
	submit(map[string]any{"frag_id": "wrong", "verdict": "A"})
	wrong := check("tutor-frag-001")
	submit(map[string]any{"frag_id": tutorPackAnswerKey, "verdict": "B"})
	if right := check("tutor-frag-001"); right != wrong {
		t.Fatalf("gym_check distinguishes right from wrong answers:\n%s\n%s", wrong, right)
	}
	if kinds := telemetryKinds(t, gymDir); len(kinds) != 0 {
		t.Fatalf("telemetry recorded during the exam: %v", kinds)
	}

	// A question that has not been opened has no exam workspace to save into.
	if text, isErr := callTool(t, s, "gym_answer_submit", map[string]any{"exercise": "tutor-bpf-001", "answers": map[string]any{"x": "1"}}); !isErr {
		t.Fatalf("answers were accepted for an unopened or check-only question: %s", text)
	}
	// An exercise outside the exam is neither graded nor answered.
	for tool, args := range map[string]map[string]any{
		"gym_check":         {"exercise": "tutor-kube-001"},
		"gym_answer_submit": {"exercise": "tutor-kube-001", "answers": map[string]any{"x": "1"}},
	} {
		text, isErr := callTool(t, s, tool, args)
		if !isErr || !strings.Contains(text, strictLockSuffix) {
			t.Fatalf("%s on an exercise outside the exam: %s", tool, text)
		}
	}
	// The brief stays readable.
	if text, isErr := callTool(t, s, "gym_context", map[string]any{"exercise": "tutor-frag-001"}); isErr || strings.Contains(text, tutorPackAnswerKey) {
		t.Fatalf("gym_context: %s", text)
	}

	// Once the exam ends the tools work again.
	if err := internalexam.ClearActiveSession(gymDir); err != nil {
		t.Fatal(err)
	}
	if text, isErr := callTool(t, s, "gym_hint", map[string]any{"exercise": "tutor-frag-001", "unlock": true}); isErr || !strings.Contains(text, "ip.frag_offset") {
		t.Fatalf("gym_hint after the exam: %s", text)
	}
	if text, isErr := callTool(t, s, "gym_check", map[string]any{"exercise": "tutor-frag-001"}); isErr || !strings.Contains(text, "frag_id") {
		t.Fatalf("gym_check after the exam: %s", text)
	}
}

// TestStrictExamLocksCLI covers the same rules from the shell: check and
// grade save without a verdict, and hints, quizzes and watch refuse with the
// message the MCP tools use.
func TestStrictExamLocksCLI(t *testing.T) {
	gymDir := newTutorPack(t)
	ctx := t.Context()
	if _, err := (liveMCPBackend{}).StartExercise(ctx, "tutor-frag-001", false); err != nil {
		t.Fatal(err)
	}
	startTestExam(t, gymDir, internalexam.ModeStrict, map[string]bool{"tutor-frag-001": true}, "tutor-frag-001")

	noVerdict := func(name, out string, err error) {
		t.Helper()
		if err != nil || !strings.Contains(out, "graded when the exam is submitted") {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
		for _, leak := range []string{"frag_id", "verdict", "carved", "checks passed", "NOT YET", "CHECK PASS", "✓", "✗", tutorPackAnswerKey} {
			if strings.Contains(out, leak) {
				t.Fatalf("%s showed %q during a strict exam:\n%s", name, leak, out)
			}
		}
	}
	out, err := runSub(t, newCheckCmd(), "tutor-frag-001")
	noVerdict("gymctl check", out, err)
	out, err = runSub(t, newCheckCmd(), "--spec", filepath.Join(tasksDir, "tutor-frag-001", "task.yaml"))
	noVerdict("gymctl check --spec", out, err)

	t.Setenv("ANSWER_FRAG_ID", tutorPackAnswerKey)
	t.Setenv("ANSWER_VERDICT", "B")
	out, err = runSub(t, newGradeCmd(), "tutor-frag-001")
	if !strings.Contains(out, "Recorded 2 answers") {
		t.Fatalf("gymctl grade did not save the answers:\n%s", out)
	}
	noVerdict("gymctl grade", strings.ReplaceAll(out, "Still unanswered: carved", ""), err)
	workDir, err := resolveWorkDir("tutor-frag-001")
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(workDir, "answer.txt")); err != nil || !strings.Contains(string(data), "verdict=B") {
		t.Fatalf("answers were not saved: %q %v", data, err)
	}

	outputFormat = "json"
	out, err = runSub(t, newCheckCmd(), "tutor-frag-001")
	outputFormat = "table"
	if err != nil || !strings.Contains(out, `"gradedAtExamSubmit":true`) || strings.Contains(out, "checks") {
		t.Fatalf("gymctl check --json: %v\n%s", err, out)
	}

	for name, cmd := range map[string]*cobra.Command{
		"hint": newHintCmd(), "quiz": newQuizCmd(), "watch": newWatchCmd(), "check outside the exam": newCheckCmd(),
		"focus": newFocusCmd(),
	} {
		target := "tutor-frag-001"
		if name == "check outside the exam" {
			target = "tutor-bpf-001"
		}
		out, err := runSub(t, cmd, target)
		if err == nil || !strings.Contains(err.Error(), "strict exam zz-exam-1 is active") || !strings.Contains(err.Error(), strictLockSuffix) {
			t.Fatalf("gymctl %s was not locked: %v\n%s", name, err, out)
		}
		if strings.Contains(out, "ip.frag_offset") || strings.Contains(out, "MF clear") {
			t.Fatalf("gymctl %s showed a hint or question during a strict exam:\n%s", name, out)
		}
	}
	path, err := resolveProgressFile()
	if err != nil {
		t.Fatal(err)
	}
	pf, err := progress.Load(path)
	if err != nil || pf.Exercises["tutor-frag-001"].HintsUsed != 0 {
		t.Fatalf("a hint was unlocked during a strict exam: %+v %v", pf.Exercises["tutor-frag-001"], err)
	}
	if _, err := lessonPath(); err == nil || !strings.Contains(err.Error(), strictLockSuffix) {
		t.Fatalf("lessons were not locked: %v", err)
	}
	if kinds := telemetryKinds(t, gymDir); len(kinds) != 0 {
		t.Fatalf("telemetry recorded during the exam: %v", kinds)
	}
}

// A practice-mode exam still shows results, but a pass after a miss is
// submitted as corrected, not as a first try.
func TestPracticeExamCheckMissesAreRemembered(t *testing.T) {
	gymDir := newTutorPack(t)
	ctx := t.Context()
	backend := liveMCPBackend{}
	if _, err := backend.StartExercise(ctx, "tutor-frag-001", false); err != nil {
		t.Fatal(err)
	}
	startTestExam(t, gymDir, internalexam.ModePractice, map[string]bool{"tutor-frag-001": true}, "tutor-frag-001")
	if _, err := backend.SubmitAnswers(ctx, "tutor-frag-001", map[string]string{"frag_id": "wrong"}); err != nil {
		t.Fatal(err)
	}
	sum, err := backend.GradeCheck(ctx, "tutor-frag-001")
	if err != nil || sum.GradedAtExamSubmit || len(sum.Checks) == 0 || sum.Recorded {
		t.Fatalf("practice-mode check: %+v %v", sum, err)
	}
	if failedChecks("tutor-frag-001") != 1 {
		t.Fatalf("failed checks = %d, want the miss remembered for submission", failedChecks("tutor-frag-001"))
	}
}

// TestExamNeverDestroysEarlierWork: opening an exam question sets earlier
// files aside without deleting or overwriting anything, the move can be
// repeated, later practice leaves the archive alone, and abort says where
// the files are.
func TestExamNeverDestroysEarlierWork(t *testing.T) {
	h := newPracticeHarness(t)
	writeGymFile(t, filepath.Join(filepath.Dir(tasksDir), "exams", "zz-exam", "exam.yaml"), examHarnessYAML)
	entries, err := loadCatalogEntries()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"practice-alpha", "practice-beta"} {
		workDir, err := resolveWorkDir(name)
		if err != nil {
			t.Fatal(err)
		}
		writeGymFile(t, filepath.Join(workDir, "answer.txt"), "mine=1\n")
		writeGymFile(t, filepath.Join(workDir, "notes", "plan.md"), "notes\n")
		// An archive from ordinary practice, which the exam used to delete.
		writeGymFile(t, filepath.Join(workDir, workspacePreviousDir, "older.txt"), "older\n")
	}
	snapshot := func(dir string) map[string]string {
		t.Helper()
		files := map[string]string{}
		err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := os.ReadFile(path)
			rel, _ := filepath.Rel(dir, path)
			files[rel] = string(data)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return files
	}

	out, err := h.run(newExamStartCmd(), "zz-exam", "--seed", "9")
	if err != nil {
		t.Fatalf("exam start: %v\n%s", err, out)
	}
	session, err := internalexam.LoadActiveSession(h.gymDir)
	if err != nil {
		t.Fatal(err)
	}
	opened, unopened := session.Questions[0], session.Questions[1]
	openedDir, _ := resolveWorkDir(opened.Exercise)
	unopenedDir, _ := resolveWorkDir(unopened.Exercise)
	archive := filepath.Join(openedDir, examArchiveName(session.ID))

	got := snapshot(openedDir)
	for rel, want := range map[string]string{
		filepath.Join(examArchiveName(session.ID), "answer.txt"):       "mine=1\n",
		filepath.Join(examArchiveName(session.ID), "notes", "plan.md"): "notes\n",
		filepath.Join(workspacePreviousDir, "older.txt"):               "older\n",
	} {
		if got[rel] != want {
			t.Errorf("%s = %q, want %q (earlier work must survive the exam)", rel, got[rel], want)
		}
	}
	if _, stale := got["answer.txt"]; stale {
		t.Error("the earlier answer is still where the exam would grade it")
	}
	if opened.PriorWork != archive || !strings.Contains(out, archive) {
		t.Errorf("exam start did not say where earlier work went (%q):\n%s", opened.PriorWork, out)
	}
	if want := (map[string]string{"answer.txt": "mine=1\n", filepath.Join("notes", "plan.md"): "notes\n", filepath.Join(workspacePreviousDir, "older.txt"): "older\n"}); fmt.Sprint(snapshot(unopenedDir)) != fmt.Sprint(want) {
		t.Errorf("an unopened question's workspace changed: %v", snapshot(unopenedDir))
	}

	// Repeating the move (an interrupted first visit) adds nothing and
	// overwrites nothing, even when a file of the same name has appeared.
	entry, ok := scenario.FindByName(entries, opened.Exercise)
	if !ok {
		t.Fatalf("exercise %s not found", opened.Exercise)
	}
	writeGymFile(t, filepath.Join(openedDir, "answer.txt"), "exam=2\n")
	again, err := setAsideForExam(openedDir, entry.Exercise, session.ID)
	if err != nil || again != archive {
		t.Fatalf("second move: %q %v", again, err)
	}
	got = snapshot(archive)
	if got["answer.txt"] != "mine=1\n" || got["answer.txt.1"] != "exam=2\n" {
		t.Fatalf("a kept file was overwritten: %v", got)
	}
	// The archive is not the learner's exam work, and a later fresh attempt
	// neither moves nor deletes it.
	if workspaceHasLearnerFiles(openedDir, entry.Exercise) {
		t.Error("the exam archive counts as work in the workspace")
	}
	writeGymFile(t, filepath.Join(openedDir, "exam-notes.txt"), "during the exam\n")
	if err := archivePreviousAttempt(openedDir); err != nil {
		t.Fatal(err)
	}
	if got := snapshot(archive); got["answer.txt"] != "mine=1\n" || got[filepath.Join("notes", "plan.md")] != "notes\n" {
		t.Fatalf("a later fresh attempt damaged the exam archive: %v", got)
	}

	out, err = h.run(newExamAbortCmd())
	if err != nil || !strings.Contains(out, archive) || !strings.Contains(out, "moved, not deleted") || strings.Contains(out, unopenedDir) {
		t.Fatalf("exam abort did not report the kept files: %v\n%s", err, out)
	}
}

// TestDemoRunCountsAsAssistance: a worked example an agent starts is recorded
// like `gymctl learn --demo`, on the open repetition and on the exercise.
func TestDemoRunCountsAsAssistance(t *testing.T) {
	h, _ := newSkillPack(t)
	ctx := t.Context()
	call := teachingSession(t)
	if marked, err := recordDemonstration(ctx, "tshark-fields"); err != nil || len(marked) != 0 {
		t.Fatalf("nothing is open, so nothing should be marked: %v %v", marked, err)
	}

	a := decodeJSON[skillActivity](t, call("gym_activity_create", map[string]any{"skill": "tshark-fields"}, false))
	if _, err := (liveMCPBackend{}).StartExercise(ctx, "pkt-fields", false); err != nil {
		t.Fatal(err)
	}
	marked, err := recordDemonstration(ctx, "tshark-fields")
	sort.Strings(marked)
	if err != nil || !slices.Equal(marked, []string{"exercise pkt-fields", "repetition pkt-fields/port"}) {
		t.Fatalf("marked = %v, %v", marked, err)
	}
	// A different skill's demo marks neither.
	if other, err := recordDemonstration(ctx, "header-ip"); err != nil || len(other) != 0 {
		t.Fatalf("an unrelated demo was counted: %v %v", other, err)
	}

	book, err := focus.Load(h.progress)
	if err != nil || book.For("pkt-fields").Active == nil || !book.For("pkt-fields").Active.Demonstrated {
		t.Fatalf("the repetition is not marked as demonstrated: %v", err)
	}
	writeGymFile(t, filepath.Join(a.Workspace, "answer.txt"), fmt.Sprint(captureSeed(t, a.Workspace)))
	got := decodeJSON[skillActivity](t, call("gym_activity_check", map[string]any{"workspace": a.Workspace}, false))
	if got.Outcome != "assisted" || got.Evidence == nil || got.Evidence.FirstTry != 0 {
		t.Fatalf("a pass after an agent's demo counted as a first try: %+v evidence %+v", got, got.Evidence)
	}

	tutor, err := questions.LoadTutorState(h.gymDir)
	if err != nil || tutor.CoachTiers["pkt-fields"] != 1 {
		t.Fatalf("the exercise attempt is not marked as assisted: %+v %v", tutor.CoachTiers, err)
	}
	if kinds := telemetryKinds(t, h.gymDir); !slices.Contains(kinds, string(telemetry.EventCoachUsed)) {
		t.Fatalf("telemetry has no assistance event: %v", kinds)
	}
}

// A missed focused repetition reaches weak-topic telemetry like a failed check.
func TestActivityCheckMissIsRecorded(t *testing.T) {
	h, _ := newSkillPack(t)
	call := teachingSession(t)
	a := decodeJSON[skillActivity](t, call("gym_activity_create", map[string]any{"skill": "tshark-fields"}, false))
	w := map[string]any{"workspace": a.Workspace}
	call("gym_activity_check", w, false)
	if kinds := telemetryKinds(t, h.gymDir); len(kinds) != 0 {
		t.Fatalf("an empty answer was recorded: %v", kinds)
	}
	writeGymFile(t, filepath.Join(a.Workspace, "answer.txt"), "1")
	for range 3 {
		if got := decodeJSON[skillActivity](t, call("gym_activity_check", w, false)); got.Outcome != "retry" {
			t.Fatalf("%+v", got)
		}
	}
	if kinds := telemetryKinds(t, h.gymDir); !slices.Equal(kinds, []string{"check_fail", "check_fail", "check_fail"}) {
		t.Fatalf("telemetry = %v, want one failure per wrong submission", kinds)
	}
	book, err := focus.Load(h.progress)
	if err != nil || book.For("pkt-fields").Active == nil || book.For("pkt-fields").Active.Retries != 3 {
		t.Fatalf("retries were not counted: %v", err)
	}
}

// TestMCPCallsDoNotRaceOnLearnerSettings runs graded checks, which point the
// process at a practice session's learner file, alongside teaching and
// catalog calls that read it. Run with -race.
func TestMCPCallsDoNotRaceOnLearnerSettings(t *testing.T) {
	newSkillPack(t)
	if _, err := (liveMCPBackend{}).StartExercise(t.Context(), "pkt-fields", false); err != nil {
		t.Fatal(err)
	}
	s := fullMCPSession(t)
	calls := []struct {
		name string
		args map[string]any
	}{
		{"gym_check", map[string]any{"exercise": "pkt-fields"}},
		{"gym_learning_plan", map[string]any{"track": "zz-packets"}},
		{"gym_exercises", map[string]any{}},
		{"gym_skills", map[string]any{}},
		{"gym_context", map[string]any{"exercise": "pkt-fields"}},
	}
	var wg sync.WaitGroup
	for i := range 30 {
		c := calls[i%len(calls)]
		wg.Go(func() {
			res, err := s.CallTool(t.Context(), &mcp.CallToolParams{Name: c.name, Arguments: c.args})
			if err != nil || res.IsError {
				t.Errorf("%s: %+v %v", c.name, res, err)
			}
		})
	}
	wg.Wait()
}

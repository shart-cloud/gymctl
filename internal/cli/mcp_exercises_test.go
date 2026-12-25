package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gymctl/internal/mcpserver"
	"gymctl/internal/progress"
	"gymctl/internal/questions"
	"gymctl/internal/telemetry"
)

const tutorPackAnswerKey = "KEY-VALUE-MUST-NOT-LEAK"

// newTutorPack builds a small pack (two local exercises, one kubernetes
// exercise and a question bank) in an isolated home.
func newTutorPack(t *testing.T) (gymDir string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	root := filepath.Join(home, "pack")
	write := func(rel, body string) {
		t.Helper()
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("tasks/tutor-frag-001/task.yaml", `apiVersion: gym.jerry.io/v1
kind: Exercise
metadata:
  name: tutor-frag-001
  title: Reassemble the fragments
  track: zz-tutor
  order: 1
  gxObjective: "7.2"
spec:
  difficulty: intermediate
  estimatedTime: 15m
  description: Use tshark to find the overlapping fragment.
  skills: [fragment-reassembly]
  tags: [tshark, fragmentation]
  environment:
    type: local
  answers:
    file: answer.txt
    format: kv
    fields:
      - key: frag_id
        prompt: IP ID of the fragment train
        type: string
        skill: ip-id
        expect:
          value: "`+tutorPackAnswerKey+`"
      - key: verdict
        prompt: Overlap policy
        type: choice
        choices:
          - key: A
            text: first wins
          - key: B
            text: last wins
        expect:
          value: B
      - key: carved
        prompt: Carved payload
        type: file_sha256
        filePath: carved.bin
        expect:
          value: abc
  hints:
    - cost: 0
      content: look at ip.frag_offset
`)
	write("tasks/tutor-frag-001/artifacts/frag.pcap", "pcap")
	write("tasks/tutor-frag-001/artifacts/frag.answer-key.json", `{"frag_id":"`+tutorPackAnswerKey+`"}`)
	write("tasks/tutor-bpf-001/task.yaml", `apiVersion: gym.jerry.io/v1
kind: Exercise
metadata:
  name: tutor-bpf-001
  title: Write a BPF for SYN packets
  track: zz-tutor
  order: 2
  gxObjective: "3.1"
spec:
  difficulty: beginner
  estimatedTime: 10m
  description: Filter with tcpdump.
  tags: [tcpdump, bpf]
  environment:
    type: local
  checks:
    - name: ok
      type: script
      script: "true"
  hints:
    - cost: 0
      content: tcp[13]
`)
	write("tasks/tutor-kube-001/task.yaml", `apiVersion: gym.jerry.io/v1
kind: Exercise
metadata:
  name: tutor-kube-001
  title: Fix the pod
  track: zz-kube
  order: 1
spec:
  difficulty: beginner
  description: Needs a cluster.
  environment:
    type: kubernetes
    kubernetes:
      namespace: default
  checks:
    - name: ok
      type: script
      script: "true"
  hints:
    - cost: 0
      content: hint
`)
	write("questions/bank.yaml", `apiVersion: gym.jerry.io/v1
kind: QuestionBank
metadata:
  name: tutor
  track: zz-tutor
questions:
  - id: tq-mcq
    type: mcq
    objective: "7.2"
    exercise: tutor-frag-001
    difficulty: intermediate
    prompt: Which fragment has MF clear?
    choices:
      - {key: A, text: first}
      - {key: B, text: last}
      - {key: C, text: middle}
      - {key: D, text: none}
    answer: B
    explanation: The last fragment clears MF.
  - id: tq-short
    type: short_answer
    objective: "3.1"
    skill: bpf-filters
    prompt: BPF for SYN set?
    answer: "tcp[13] & 2 != 0"
  - id: tq-viva
    type: viva
    objective: "3.1"
    exercise: tutor-bpf-001
    prompt: Why mask the flags byte?
    rubric: [Explains bit masking]
`)

	prevTasks, prevProgress, prevFormat := tasksDir, progressFile, outputFormat
	t.Cleanup(func() { tasksDir, progressFile, outputFormat = prevTasks, prevProgress, prevFormat })
	tasksDir = filepath.Join(root, "tasks")
	progressFile = ""
	outputFormat = "table"
	return filepath.Join(home, ".gym")
}

func TestMCPListExercises(t *testing.T) {
	newTutorPack(t)
	b := liveMCPBackend{}
	ctx := t.Context()
	if _, err := b.StartExercise(ctx, "tutor-bpf-001", false); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name   string
		filter mcpserver.ExerciseFilter
		want   string
	}{
		{"all", mcpserver.ExerciseFilter{}, "tutor-kube-001,tutor-frag-001,tutor-bpf-001"},
		{"track", mcpserver.ExerciseFilter{Track: "ZZ-TUTOR"}, "tutor-frag-001,tutor-bpf-001"},
		{"tag", mcpserver.ExerciseFilter{Tag: "tcpdump"}, "tutor-bpf-001"},
		{"objective domain", mcpserver.ExerciseFilter{Objective: "7"}, "tutor-frag-001"},
		{"spec skill", mcpserver.ExerciseFilter{Skill: "fragment-reassembly"}, "tutor-frag-001"},
		{"answer field skill", mcpserver.ExerciseFilter{Skill: "ip-id"}, "tutor-frag-001"},
		{"text words", mcpserver.ExerciseFilter{Text: "SYN bpf"}, "tutor-bpf-001"},
		{"status", mcpserver.ExerciseFilter{Status: "in_progress"}, "tutor-bpf-001"},
		{"limit", mcpserver.ExerciseFilter{Limit: 1}, "tutor-kube-001"},
		{"none", mcpserver.ExerciseFilter{Track: "gx-ia"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			list, err := b.ListExercises(ctx, tt.filter)
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, e := range list.Exercises {
				names = append(names, e.Name)
			}
			if got := strings.Join(names, ","); got != tt.want {
				t.Fatalf("exercises = %q, want %q", got, tt.want)
			}
			if tt.want == "" && (list.Reason == "" || strings.Join(list.Tracks, ",") != "zz-kube,zz-tutor") {
				t.Fatalf("empty list should explain itself: %+v", list)
			}
			if tt.name == "limit" && list.Matched != 3 {
				t.Fatalf("matched = %d, want 3", list.Matched)
			}
		})
	}

	list, err := b.ListExercises(ctx, mcpserver.ExerciseFilter{Track: "zz-tutor"})
	if err != nil {
		t.Fatal(err)
	}
	frag, bpf := list.Exercises[0], list.Exercises[1]
	if frag.Title != "Reassemble the fragments" || frag.Difficulty != "intermediate" || frag.EstimatedTime != "15m" || frag.Objective != "7.2" ||
		strings.Join(frag.Skills, ",") != "fragment-reassembly,ip-id" || frag.Status != "not_started" || frag.Completed || frag.Current {
		t.Errorf("frag summary: %+v", frag)
	}
	if bpf.Status != "in_progress" || !bpf.Current {
		t.Errorf("bpf summary: %+v", bpf)
	}
	raw, _ := json.Marshal(list)
	if strings.Contains(string(raw), tutorPackAnswerKey) {
		t.Fatalf("gym_exercises leaked an expected value: %s", raw)
	}
}

func TestMCPStartExercise(t *testing.T) {
	gymDir := newTutorPack(t)
	b := liveMCPBackend{}
	ctx := t.Context()

	started, err := b.StartExercise(ctx, "tutor-frag-001", false)
	if err != nil {
		t.Fatal(err)
	}
	workDir := filepath.Join(gymDir, "workdir", "tutor-frag-001")
	if !started.Fresh || started.Workspace != workDir || started.Env["GYM_WORKDIR"] != workDir || started.Env["GYM_EXERCISE"] != "tutor-frag-001" {
		t.Fatalf("start result: %+v", started)
	}
	if started.Env["PCAP"] != filepath.Join(workDir, "artifacts", "frag.pcap") {
		t.Errorf("PCAP = %q", started.Env["PCAP"])
	}
	if started.Context == nil || started.Context.Status != "in_progress" || len(started.Context.AnswerFields) != 3 {
		t.Fatalf("context: %+v", started.Context)
	}
	for _, name := range []string{"QUESTION.md", filepath.Join("artifacts", "frag.pcap")} {
		if _, err := os.Stat(filepath.Join(workDir, name)); err != nil {
			t.Errorf("workspace is missing %s: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(workDir, "artifacts", "frag.answer-key.json")); err == nil {
		t.Error("the answer key was copied into the workspace")
	}
	raw, _ := json.Marshal(started)
	if strings.Contains(string(raw), tutorPackAnswerKey) || strings.Contains(string(raw), "answer-key") {
		t.Fatalf("gym_exercise_start leaked the answer key: %s", raw)
	}
	if cur, err := loadCurrentExercise(); err != nil || cur != "tutor-frag-001" {
		t.Fatalf("current exercise = %q, %v", cur, err)
	}

	// Resuming keeps the learner's files; fresh archives them.
	answer := filepath.Join(workDir, "answer.txt")
	if err := os.WriteFile(answer, []byte("frag_id=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := b.HintLadder(ctx, "tutor-frag-001", true); err != nil {
		t.Fatal(err)
	}
	resumed, err := b.StartExercise(ctx, "tutor-frag-001", false)
	if err != nil {
		t.Fatal(err)
	}
	if resumed.Fresh || resumed.Context.HintsUsed != 1 {
		t.Fatalf("second start should resume: fresh=%v hints=%d", resumed.Fresh, resumed.Context.HintsUsed)
	}
	if _, err := os.Stat(answer); err != nil {
		t.Fatalf("resume removed the learner's answers: %v", err)
	}
	again, err := b.StartExercise(ctx, "tutor-frag-001", true)
	if err != nil {
		t.Fatal(err)
	}
	if !again.Fresh || again.Context.HintsUsed != 0 {
		t.Fatalf("fresh start should begin a new attempt: fresh=%v hints=%d", again.Fresh, again.Context.HintsUsed)
	}
	if _, err := os.Stat(answer); !os.IsNotExist(err) {
		t.Fatalf("fresh start should archive the old answers: %v", err)
	}
	if _, err := os.Stat(filepath.Join(workDir, workspacePreviousDir, "answer.txt")); err != nil {
		t.Fatalf("old answers should be in %s: %v", workspacePreviousDir, err)
	}

	if _, err := b.StartExercise(ctx, "tutor-kube-001", false); err == nil || !strings.Contains(err.Error(), "gymctl start tutor-kube-001") {
		t.Fatalf("a kubernetes exercise should be refused with the command to run: %v", err)
	}
	if _, err := b.StartExercise(ctx, "missing", false); err == nil {
		t.Fatal("an unknown exercise should fail")
	}
}

func TestMCPSubmitAnswers(t *testing.T) {
	gymDir := newTutorPack(t)
	b := liveMCPBackend{}
	ctx := t.Context()

	if _, err := b.SubmitAnswers(ctx, "tutor-frag-001", map[string]string{"frag_id": "4242"}); err == nil || !strings.Contains(err.Error(), "gym_exercise_start") {
		t.Fatalf("answers before start should be refused: %v", err)
	}
	if _, err := b.StartExercise(ctx, "tutor-frag-001", false); err != nil {
		t.Fatal(err)
	}
	answer := filepath.Join(gymDir, "workdir", "tutor-frag-001", "answer.txt")

	rejected := []struct {
		name    string
		answers map[string]string
		want    string
	}{
		{"unknown key", map[string]string{"frag_id": "4242", "nope": "x"}, "not an answer field"},
		{"bad choice", map[string]string{"verdict": "sometimes"}, "one of the choices: A, B"},
		{"file field", map[string]string{"carved": "abc"}, "graded from the file"},
		{"blank", map[string]string{"frag_id": "  "}, "one non-empty line"},
		{"multi-line", map[string]string{"frag_id": "1\nverdict=B"}, "one non-empty line"},
	}
	for _, tt := range rejected {
		t.Run(tt.name, func(t *testing.T) {
			_, err := b.SubmitAnswers(ctx, "", tt.answers)
			if err == nil || !strings.Contains(err.Error(), tt.want) || !strings.Contains(err.Error(), "nothing saved") {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
			if strings.Contains(err.Error(), tutorPackAnswerKey) {
				t.Fatalf("error leaked the expected value: %v", err)
			}
			if _, statErr := os.Stat(answer); !os.IsNotExist(statErr) {
				t.Fatalf("a rejected submission wrote the answer file: %v", statErr)
			}
		})
	}

	saved, err := b.SubmitAnswers(ctx, "", map[string]string{"verdict": " last wins "})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(saved.Saved, ",") != "verdict" || strings.Join(saved.Unanswered, ",") != "frag_id" || saved.Graded || saved.Exercise != "tutor-frag-001" {
		t.Fatalf("submission: %+v", saved)
	}
	saved, err = b.SubmitAnswers(ctx, "tutor-frag-001", map[string]string{"frag_id": "a=b"})
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Unanswered) != 0 {
		t.Fatalf("all input fields are answered: %+v", saved)
	}
	entry, err := b.resolveExercise("tutor-frag-001")
	if err != nil {
		t.Fatal(err)
	}
	values := loadExerciseAnswers(entry.Exercise, filepath.Dir(answer))
	if values["verdict"] != "B" || values["frag_id"] != "a=b" {
		t.Fatalf("saved answers = %v", values)
	}
	// Saving is not grading: the exercise stays in progress.
	pf, err := progress.Load(filepath.Join(gymDir, "progress.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if got := pf.Exercises["tutor-frag-001"].Status; got != "in_progress" {
		t.Fatalf("status = %q", got)
	}

	if _, err := b.StartExercise(ctx, "tutor-bpf-001", false); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SubmitAnswers(ctx, "tutor-bpf-001", map[string]string{"x": "y"}); err == nil || !strings.Contains(err.Error(), "gym_check") {
		t.Fatalf("a checks-only exercise should point at gym_check: %v", err)
	}
}

func TestMCPSelectQuestions(t *testing.T) {
	newTutorPack(t)
	b := liveMCPBackend{}
	ctx := t.Context()

	sel, err := b.SelectQuestions(ctx, questions.SelectOptions{Track: "zz-tutor", Skill: "fragmentation", Count: 5, Seed: 11})
	if err != nil {
		t.Fatal(err)
	}
	if len(sel.Questions) != 1 || sel.Questions[0].ID != "tq-mcq" || sel.Seed != 11 {
		t.Fatalf("skill filter should reach the linked exercise's tags: %+v", sel)
	}
	first := sel.Questions[0]
	orders := map[string]bool{}
	for seed := int64(1); seed <= 40; seed++ {
		s, err := b.SelectQuestions(ctx, questions.SelectOptions{Type: "mcq", Seed: seed})
		if err != nil || len(s.Questions) != 1 {
			t.Fatalf("seed %d: %+v %v", seed, s, err)
		}
		q := s.Questions[0]
		orders[q.Answer] = true
		for _, c := range q.Choices {
			if c.Key == q.Answer && c.Text != "last" {
				t.Fatalf("seed %d: key %s points at %q", seed, q.Answer, c.Text)
			}
		}
	}
	if len(orders) < 3 {
		t.Fatalf("choices are not being shuffled: answer letters %v", orders)
	}
	repeat, _ := b.SelectQuestions(ctx, questions.SelectOptions{Track: "zz-tutor", Skill: "fragmentation", Count: 5, Seed: 11})
	if repeat.Questions[0].Answer != first.Answer {
		t.Fatal("the same seed should give the same choice order")
	}

	empty, err := b.SelectQuestions(ctx, questions.SelectOptions{Track: "sec503", Mode: "mcq"})
	if err != nil {
		t.Fatalf("an empty draw is not an error: %v", err)
	}
	if len(empty.Questions) != 0 || !strings.Contains(empty.Reason, "track=sec503") || !strings.Contains(empty.Reason, "mode=mcq") ||
		!strings.Contains(empty.Reason, "zz-tutor") || strings.Join(empty.Available.Tracks, ",") != "zz-tutor" {
		t.Fatalf("empty selection: %+v", empty)
	}
	narrow, err := b.SelectQuestions(ctx, questions.SelectOptions{Track: "zz-tutor", Objective: "9"})
	if err != nil || len(narrow.Questions) != 0 || strings.Join(narrow.Available.Objectives, ",") != "3.1,7.2" {
		t.Fatalf("objective miss should list the track's objectives: %+v %v", narrow, err)
	}
}

func TestMCPRecordQuizResultEmitsTelemetry(t *testing.T) {
	gymDir := newTutorPack(t)
	b := liveMCPBackend{}
	ctx := t.Context()

	records := []questions.QuizAttemptRecord{
		{QuestionID: "tq-mcq", Type: questions.TypeMCQ, Track: "zz-tutor", Objective: "7.2", Exercise: "tutor-frag-001", Tags: []string{"frag"}, Passed: true, Score: 100},
		{QuestionID: "own-viva", Exercise: "tutor-bpf-001", Passed: false},
	}
	for _, rec := range records {
		if err := b.RecordQuizResult(ctx, rec); err != nil {
			t.Fatal(err)
		}
	}
	st, err := questions.LoadTutorState(gymDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.History) != 2 || st.History[0].Type != questions.TypeMCQ || st.History[1].Type != questions.TypeViva ||
		st.History[1].Track != "zz-tutor" || st.History[1].Objective != "3.1" || st.History[0].RecordedAt == "" {
		t.Fatalf("tutor history: %+v", st.History)
	}
	file, err := telemetry.Load(gymDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Events) != 2 {
		t.Fatalf("expected 2 telemetry events, got %+v", file.Events)
	}
	pass, fail := file.Events[0], file.Events[1]
	if pass.Kind != telemetry.EventQuizPass || pass.Note != "tq-mcq" || pass.Objective != "7.2" || pass.Track != "zz-tutor" || pass.Exercise != "tutor-frag-001" || len(pass.Tags) != 1 {
		t.Errorf("pass event: %+v", pass)
	}
	if fail.Kind != telemetry.EventQuizFail || fail.Note != "own-viva" || fail.Objective != "3.1" || fail.Track != "zz-tutor" {
		t.Errorf("fail event: %+v", fail)
	}
	profile, err := b.Telemetry(ctx, "zz-tutor")
	if err != nil || profile.TotalEvents != 2 {
		t.Fatalf("agent-recorded quizzes should reach gym_telemetry: %+v %v", profile, err)
	}
}

func runQuizForTest(t *testing.T, stdin string, args ...string) (string, error) {
	t.Helper()
	cmd := newQuizCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetIn(strings.NewReader(stdin))
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestQuizStopsAtEndOfInput(t *testing.T) {
	gymDir := newTutorPack(t)

	// One answer for a two-question round: the second is never attempted.
	out, err := runQuizForTest(t, "tcp[13]&2!=0\n", "zz-tutor", "--mode", "short_answer", "--no-ai", "--count", "1")
	if err != nil || !strings.Contains(out, "Session complete: 1/1 passed") {
		t.Fatalf("whitespace-insensitive short answer: %v\n%s", err, out)
	}
	out, err = runQuizForTest(t, "", "zz-tutor", "--mode", "mcq", "--no-ai", "--seed", "5")
	if err != nil || !strings.Contains(out, "Session complete: 0/0 passed (1 of 1 not answered)") {
		t.Fatalf("end of input should not count as a failed attempt: %v\n%s", err, out)
	}
	if !strings.Contains(out, "  A) ") || !strings.Contains(out, "  D) ") {
		t.Fatalf("choices should be shown as A-D:\n%s", out)
	}
	st, err := questions.LoadTutorState(gymDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.History) != 1 || st.History[0].QuestionID != "tq-short" || !st.History[0].Passed {
		t.Fatalf("only the answered question should be recorded: %+v", st.History)
	}
	file, err := telemetry.Load(gymDir)
	if err != nil || len(file.Events) != 1 || file.Events[0].Kind != telemetry.EventQuizPass {
		t.Fatalf("exactly one quiz telemetry event expected: %+v %v", file, err)
	}

	if out, err := runQuizForTest(t, "", "sec503", "--mode", "mcq", "--no-ai"); err == nil || !strings.Contains(err.Error(), "track=sec503") {
		t.Fatalf("no matching questions should be an explained error: %v\n%s", err, out)
	}
}

func TestQuizJSON(t *testing.T) {
	newTutorPack(t)
	outputFormat = "json"

	out, err := runQuizForTest(t, "", "zz-tutor", "--mode", "mcq", "--no-ai", "--seed", "5")
	if err != nil {
		t.Fatal(err)
	}
	var listing quizReport
	if err := json.Unmarshal([]byte(out), &listing); err != nil {
		t.Fatalf("quiz --json must print only JSON: %v\n%s", err, out)
	}
	if listing.Total != 1 || listing.Answered != 0 || listing.Seed != 5 || len(listing.Questions) != 1 || len(listing.Questions[0].Choices) != 4 {
		t.Fatalf("listing: %+v", listing)
	}
	if strings.Contains(out, "clears MF") || strings.Contains(out, "correctAnswer") {
		t.Fatalf("an unanswered question must not carry its answer:\n%s", out)
	}

	correct := ""
	for _, c := range listing.Questions[0].Choices {
		if c.Text == "last" {
			correct = c.Key
		}
	}
	out, err = runQuizForTest(t, correct+"\n", "zz-tutor", "--mode", "mcq", "--no-ai", "--seed", "5")
	if err != nil {
		t.Fatal(err)
	}
	var graded quizReport
	if err := json.Unmarshal([]byte(out), &graded); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	q := graded.Questions[0]
	if graded.Answered != 1 || graded.Passed != 1 || q.Passed == nil || !*q.Passed || q.CorrectAnswer != correct+": last" || q.Explanation == "" {
		t.Fatalf("graded report: %s", out)
	}

	out, err = runQuizForTest(t, "", "sec503", "--mode", "mcq", "--no-ai")
	if err != nil {
		t.Fatal(err)
	}
	var empty quizReport
	if err := json.Unmarshal([]byte(out), &empty); err != nil || empty.Reason == "" || empty.Available == nil || empty.Questions == nil {
		t.Fatalf("empty report: %v\n%s", err, out)
	}
}

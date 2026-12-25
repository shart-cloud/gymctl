package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"gymctl/internal/learner"
	"gymctl/internal/mcpserver"
	"gymctl/internal/scenario"
	"gymctl/internal/telemetry"
	"gymctl/internal/termemu"
)

const packetSkillCatalog = `skills:
  - id: tshark-fields
    title: Extract fields
    description: Print chosen fields with tshark -T fields.
    tool: tshark
    coachNotes: Ask which field name they expect before they run anything.
    reference: ["tshark -G fields"]
    demo:
      capture: demos/fields.pcap
      steps:
        - say: The capture is exported for you.
          command: test "$DEMO_CAPTURE" = "$CAPTURE_FILE" && wc -c < "$DEMO_CAPTURE"
        - say: A second step.
          command: basename "$DEMO_CAPTURE"
  - id: header-ip
    tool: concept
    prerequisites: [tshark-fields]
  - id: header-tcp
    tool: concept
    prerequisites: [header-ip]
  - id: quiz-only
    tool: concept
`

// newSkillPack is newPacketPack with a skill catalog and a demo capture.
func newSkillPack(t *testing.T) (*practiceHarness, string) {
	t.Helper()
	h, root := newPacketPack(t)
	writeGymFile(t, filepath.Join(root, "skills.yaml"), packetSkillCatalog)
	writeGymFile(t, filepath.Join(root, "demos", "fields.pcap"), "0123456789")
	return h, root
}

func teachingSession(t *testing.T) func(name string, args map[string]any, fail bool) string {
	t.Helper()
	srv := mcpserver.New("test", liveMCPBackend{})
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
	return func(name string, args map[string]any, fail bool) string {
		t.Helper()
		result, err := s.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || result.IsError != fail {
			t.Fatalf("%s %v: %+v %v", name, args, result, err)
		}
		text := result.Content[0].(*mcp.TextContent).Text
		for _, secret := range []string{"answerKey", "answer-key", "\"seed\"", "fromKey"} {
			if strings.Contains(text, secret) {
				t.Fatalf("%s leaked %s: %s", name, secret, text)
			}
		}
		return text
	}
}

func decodeJSON[T any](t *testing.T, text string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		t.Fatalf("%v: %s", err, text)
	}
	return v
}

func TestTeachPackSkill(t *testing.T) {
	h, _ := newSkillPack(t)
	call := teachingSession(t)

	plan := decodeJSON[skillPlan](t, call("gym_learning_plan", map[string]any{"track": "zz-packets"}, false))
	var order []string
	for _, s := range plan.Skills {
		order = append(order, s.Skill+":"+s.Status)
	}
	if plan.Next == nil || plan.Next.Skill != "tshark-fields" || plan.Next.Exercise != "pkt-fields" || plan.Next.Field != "port" ||
		!slices.Equal(order, []string{"tshark-fields:new", "header-ip:blocked", "header-tcp:blocked"}) {
		t.Fatalf("plan %v next %+v", order, plan.Next)
	}
	if !plan.Next.Demo || plan.Next.CoachNotes == "" || plan.Next.Title != "Extract fields" {
		t.Fatalf("catalog fields missing: %+v", plan.Next)
	}
	if _, err := os.Stat(h.progress + ".focus.json"); !os.IsNotExist(err) {
		t.Fatal("plan saved state")
	}
	call("gym_learning_plan", map[string]any{"track": "no-such-track"}, true)

	preview := decodeJSON[skillActivity](t, call("gym_learning_plan", map[string]any{"skill": "header-ip"}, false))
	if preview.Workspace != "" || preview.Exercise != "pkt-decode" || !slices.Equal(preview.Unmet, []string{"tshark-fields"}) {
		t.Fatalf("%+v", preview)
	}
	if msg := call("gym_activity_create", map[string]any{"skill": "quiz-only"}, true); !strings.Contains(msg, "gym_question_next") || !strings.Contains(msg, "tshark-fields") {
		t.Fatal(msg)
	}
	call("gym_activity_create", map[string]any{"skill": "no-such-skill"}, true)
	call("gym_activity_check", map[string]any{"workspace": "/nowhere"}, true)

	created := call("gym_activity_create", map[string]any{"skill": "tshark-fields"}, false)
	a := decodeJSON[skillActivity](t, created)
	if a.Exercise != "pkt-fields" || a.Field != "port" || a.Kind != "new" || a.Workspace == "" || a.Demo == nil || a.Demo.StepCount != 2 {
		t.Fatalf("%+v", a)
	}
	// An agent learns that a worked example exists, not its commands: those
	// reach the learner only through a path that records the assistance.
	for _, text := range []string{created, call("gym_learning_plan", map[string]any{"skill": "tshark-fields"}, false)} {
		if strings.Contains(text, "DEMO_CAPTURE") || strings.Contains(text, "basename") || strings.Contains(text, "The capture is exported") {
			t.Fatalf("demo steps were sent to the agent: %s", text)
		}
	}
	if len(a.Questions) != 1 || a.Questions[0].Prompt != "Destination port" || a.Questions[0].AnswerFile != "answer.txt" {
		t.Fatalf("questions %+v", a.Questions)
	}
	if len(a.Captures) != 1 || a.Captures[0] != filepath.Join(a.Workspace, "artifacts", "capture.pcap") {
		t.Fatalf("captures %v", a.Captures)
	}
	seed := captureSeed(t, a.Workspace)
	again := decodeJSON[skillActivity](t, call("gym_activity_create", map[string]any{"skill": "tshark-fields"}, false))
	if again.Workspace != a.Workspace || again.Kind != "resume" {
		t.Fatalf("did not resume: %+v", again)
	}
	w := map[string]any{"workspace": a.Workspace}
	if got := decodeJSON[skillActivity](t, call("gym_activity_check", w, false)); got.Outcome != "nothing-to-grade" || got.Evidence == nil || got.Evidence.Misses != 0 {
		t.Fatalf("%+v", got)
	}
	answer := filepath.Join(a.Workspace, "answer.txt")
	writeGymFile(t, answer, "1")
	if got := decodeJSON[skillActivity](t, call("gym_activity_check", w, false)); got.Outcome != "retry" || !strings.Contains(got.Feedback, "Which field prints the port?") {
		t.Fatalf("%+v", got)
	}
	reset := decodeJSON[skillActivity](t, call("gym_workspace_reset", w, false))
	if reset.Workspace == a.Workspace || len(reset.Captures) != 1 || captureSeed(t, reset.Workspace) != seed {
		t.Fatalf("reset %+v", reset)
	}
	call("gym_activity_check", w, true)
	writeGymFile(t, filepath.Join(reset.Workspace, "answer.txt"), fmt.Sprint(seed))
	got := decodeJSON[skillActivity](t, call("gym_activity_check", map[string]any{"workspace": reset.Workspace}, false))
	if got.Outcome != "corrected" || got.Evidence.Corrections != 1 || got.Next == nil || got.Next.Skill != "tshark-fields" || got.Next.Status != "repeat" {
		t.Fatalf("%+v next %+v", got, got.Next)
	}

	// With no skill the tool starts the plan's first step: a fresh repetition.
	fresh := decodeJSON[skillActivity](t, call("gym_activity_create", map[string]any{"track": "zz-packets"}, false))
	if fresh.Skill != "tshark-fields" || fresh.Field != "port" || fresh.Workspace == reset.Workspace {
		t.Fatalf("%+v", fresh)
	}
	writeGymFile(t, filepath.Join(fresh.Workspace, "answer.txt"), fmt.Sprint(captureSeed(t, fresh.Workspace)))
	got = decodeJSON[skillActivity](t, call("gym_activity_check", map[string]any{"workspace": fresh.Workspace}, false))
	if got.Outcome != "first-try" || got.Next == nil || got.Next.Skill != "header-ip" || got.Next.Status != "new" {
		t.Fatalf("%+v next %+v", got, got.Next)
	}
	lesson := decodeJSON[struct {
		Plan skillPlan `json:"plan"`
	}](t, call("gym_lesson", map[string]any{"track": "zz-packets"}, false))
	if lesson.Plan.Next == nil || lesson.Plan.Next.Skill != "header-ip" || lesson.Plan.Counts["solid"] != 1 {
		t.Fatalf("%+v", lesson.Plan)
	}
	skills := decodeJSON[[]learner.Skill](t, call("gym_skills", nil, false))
	if i := slices.IndexFunc(skills, func(s learner.Skill) bool { return s.Name == "tshark-fields" }); i < 0 || !slices.Equal(skills[i].FirstTry, []string{"pkt-fields"}) {
		t.Fatalf("evidence did not reach gym_skills: %+v", skills)
	}

	// The agent may name the exercise and field.
	named := decodeJSON[skillActivity](t, call("gym_activity_create", map[string]any{"skill": "tshark-fields", "exercise": "pkt-fields", "field": "flag"}, false))
	if named.Field != "flag" || !strings.Contains(named.Questions[0].Prompt, "A) Yes") {
		t.Fatalf("%+v", named)
	}
	call("gym_activity_create", map[string]any{"skill": "tshark-fields", "exercise": "pkt-decode"}, true)
}

func TestLearnPackSkill(t *testing.T) {
	h, _ := newSkillPack(t)
	outputFormat = "json"
	defer func() { outputFormat = "table" }()
	run := func(fail bool, args ...string) skillActivity {
		t.Helper()
		out, err := h.run(newLearnCmd(), args...)
		if (err != nil) != fail {
			t.Fatalf("%v: %v %s", args, err, out)
		}
		return decodeJSON[skillActivity](t, out)
	}
	if plan := run(false, "tshark-fields", "--plan"); plan.Workspace != "" || plan.Exercise != "pkt-fields" {
		t.Fatalf("%+v", plan)
	}
	a := run(false, "tshark-fields")
	if a.Workspace == "" || a.Field != "port" {
		t.Fatalf("%+v", a)
	}
	if _, err := h.run(newLearnCmd(), "--check"); !errors.Is(err, errNothingToGrade) {
		t.Fatal(err)
	}
	demo := run(false, "--demo")
	if len(demo.DemoOutput) != 2 || demo.DemoOutput[0].Output != "10" || demo.DemoOutput[1].Output != "fields.pcap" {
		t.Fatalf("%+v", demo.DemoOutput)
	}
	writeGymFile(t, filepath.Join(a.Workspace, "answer.txt"), fmt.Sprint(captureSeed(t, a.Workspace)))
	if got := run(false, "--check"); got.Outcome != "assisted" {
		t.Fatalf("%+v", got)
	}
	// Nothing is open now, so a bare `gymctl learn` falls back to the CSV goal.
	if _, err := h.run(newLearnCmd()); err == nil || !strings.Contains(err.Error(), "gymctl learn") {
		t.Fatal(err)
	}
	outputFormat = "table"
	out, err := h.run(newLessonCmd(), "--plan", "--track", "zz-packets")
	if err != nil || !strings.Contains(out, "Skills to teach next · zz-packets") || !strings.Contains(out, "tshark-fields") || !strings.Contains(out, "gymctl learn tshark-fields") {
		t.Fatal(out, err)
	}
}

func TestSkillDemoAllowList(t *testing.T) {
	h, root := newSkillPack(t)
	for skill, want := range map[string]bool{
		"row-filtering": true, "weighted-totals": true, "tshark-fields": true,
		"header-ip": false, "unknown": false, "": false, "tshark-fields; rm -rf ~": false, "tshark -r x": false,
	} {
		if skillHasDemo(skill) != want {
			t.Errorf("skillHasDemo(%q) = %v", skill, !want)
		}
	}
	hooks, err := termemu.NewHooks("pkt-fields")
	if err != nil {
		t.Fatal(err)
	}
	defer hooks.Close()
	session := hooks.State().Session
	if err := hooks.ReserveDemo(session, "tshark-fields"); err == nil {
		t.Fatal("hooks without a demo policy accepted a demo")
	}
	hooks.AllowDemos(skillHasDemo)
	for _, bad := range []string{"header-ip", "unknown", "cat /etc/passwd"} {
		if err := hooks.ReserveDemo(session, bad); err == nil {
			t.Fatalf("reserved %q", bad)
		}
	}
	if err := hooks.ReserveDemo(session, "tshark-fields"); err != nil || hooks.Demo() != "tshark-fields" {
		t.Fatal(err)
	}

	if _, err := resolveSkillDemo(h.gymDir, "header-ip"); err == nil {
		t.Fatal("resolved a demo the catalog does not define")
	}
	demo, err := resolveSkillDemo(h.gymDir, "tshark-fields")
	if err != nil {
		t.Fatal(err)
	}
	if len(demo.Steps) != 2 || demo.Steps[1].Command != `basename "$DEMO_CAPTURE"` || demo.Steps[0].Say != "The capture is exported for you." || demo.Steps[0].Want != "" {
		t.Fatalf("%+v", demo.Steps)
	}
	// The staged copy sits in an artifacts directory of the gym's workspaces,
	// outside the pack.
	if data, err := os.ReadFile(demo.Capture); err != nil || string(data) != "0123456789" {
		t.Fatal(err)
	}
	if strings.HasPrefix(demo.Capture, root) || filepath.Base(filepath.Dir(demo.Capture)) != "artifacts" || filepath.Dir(demo.Capture) != filepath.Join(demo.Dir, "artifacts") {
		t.Fatalf("staged at %s", demo.Capture)
	}
	examples, err := demo.Run(t.Context())
	if err != nil || len(examples) != 2 || examples[0].Output != "10" {
		t.Fatal(examples, err)
	}
	if _, err := os.Stat(demo.Dir); !os.IsNotExist(err) {
		t.Fatal("demo directory was left behind")
	}

	choices := cockpitDemos(mustExercise(t, "pkt-fields"))
	if len(choices) != 3 || choices[0].Skill != "tshark-fields" || choices[0].Label != "Extract fields" || choices[1].Skill != "row-filtering" {
		t.Fatalf("%+v", choices)
	}

	// A capture path that leaves the pack is refused, as is a missing capture.
	for _, capture := range []string{"../outside.pcap", "demos/missing.pcap"} {
		writeGymFile(t, filepath.Join(root, "skills.yaml"), strings.Replace(packetSkillCatalog, "demos/fields.pcap", capture, 1))
		if _, err := resolveSkillDemo(h.gymDir, "tshark-fields"); err == nil {
			t.Fatalf("staged %s", capture)
		}
	}
}

func TestMCPGradeCheck(t *testing.T) {
	h, _ := newSkillPack(t)
	ctx := t.Context()
	backend := liveMCPBackend{}
	if _, err := backend.StartExercise(ctx, "pkt-fields", false); err != nil {
		t.Fatal(err)
	}
	failures := func() int {
		t.Helper()
		f, err := telemetry.Load(h.gymDir)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, ev := range f.Events {
			if ev.Kind == telemetry.EventCheckFail {
				n++
			}
		}
		return n
	}
	sum, err := backend.GradeCheck(ctx, "pkt-fields")
	if err != nil || !sum.NothingToGrade || sum.Recorded || sum.AllPassed || failures() != 0 {
		t.Fatalf("%+v %v failures=%d", sum, err, failures())
	}
	if _, err := backend.SubmitAnswers(ctx, "pkt-fields", map[string]string{"port": "1", "unlabelled": "1", "flag": "A"}); err != nil {
		t.Fatal(err)
	}
	sum, err = backend.GradeCheck(ctx, "pkt-fields")
	if err != nil || sum.NothingToGrade || !sum.Recorded || sum.AllPassed || failures() != 1 || !strings.Contains(sum.Note, "gymctl focus pkt-fields") {
		t.Fatalf("%+v %v failures=%d", sum, err, failures())
	}
	// The read-only evaluation behind coach prompts records nothing.
	if _, err := backend.RunCheck(ctx, "pkt-fields"); err != nil || failures() != 1 {
		t.Fatal(err, failures())
	}
}

func TestAuthorVerifySkillCatalog(t *testing.T) {
	_, root := newSkillPack(t)
	report, err := verifyExercises(t.Context(), root)
	if err != nil || report.Failed != 0 {
		t.Fatalf("%+v %v", report, err)
	}
	writeGymFile(t, filepath.Join(root, "skills.yaml"), `skills:
  - id: header-ip
    prerequisites: [header-tcp]
  - id: header-tcp
    prerequisites: [header-ip]
    demo:
      capture: demos/gone.pcap
      steps: [{command: "true"}]
`)
	report, err = verifyExercises(t.Context(), root)
	if err != nil || report.Failed != 1 {
		t.Fatalf("%+v %v", report, err)
	}
	last := report.Exercises[len(report.Exercises)-1]
	got := strings.Join(last.Issues, "\n")
	for _, want := range []string{"prerequisite cycle: header-ip -> header-tcp -> header-ip", "demo capture demos/gone.pcap does not exist", `task pkt-fields field port uses skill "tshark-fields"`, `task pkt-decode field ttl buildsOn uses skill "tshark-fields"`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if filepath.Base(last.Path) != "skills.yaml" {
		t.Fatal(last.Path)
	}
}

func mustExercise(t *testing.T, name string) *scenario.Exercise {
	t.Helper()
	entries, err := loadCatalogEntries()
	if err != nil {
		t.Fatal(err)
	}
	entry, ok := scenario.FindByName(entries, name)
	if !ok {
		t.Fatal("no exercise", name)
	}
	return entry.Exercise
}

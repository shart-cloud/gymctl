package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	internalexam "gymctl/internal/exam"
	"gymctl/internal/focus"
	"gymctl/internal/instruction"
	"gymctl/internal/learner"
	"gymctl/internal/learning"
	"gymctl/internal/mcpserver"
	"gymctl/internal/pack"
	"gymctl/internal/scenario"
	"gymctl/internal/telemetry"
)

// skillCatalog is the skill catalogs of every pack gymctl is using, merged.
// The first pack to define an id wins.
type skillCatalog struct {
	order []pack.Skill
	byID  map[string]pack.Skill
	// roots maps a skill id to the pack directory its demo capture is under.
	roots   map[string]string
	notices []string
}

// skillCatalogRoots lists the directories that may hold a skills.yaml: the
// pack around each tasks directory and every installed pack.
func skillCatalogRoots() []string {
	var roots []string
	add := func(dir string) {
		if dir == "" {
			return
		}
		if abs, err := filepath.Abs(dir); err == nil && !slices.Contains(roots, abs) {
			roots = append(roots, abs)
		}
	}
	for _, td := range parseTasksDirList(tasksDir) {
		if root, _ := pack.FindPackRoot(td); root != "" {
			add(root)
			continue
		}
		// A tasks directory used without a pack.yaml may still sit beside a catalog.
		for _, dir := range []string{td, filepath.Dir(td)} {
			if _, err := os.Stat(filepath.Join(dir, pack.SkillCatalogFilename)); err == nil {
				add(dir)
				break
			}
		}
	}
	if gymDir, err := resolveGymDir(); err == nil {
		if packs, err := pack.ListInstalled(gymDir); err == nil {
			for _, p := range packs {
				add(p.Binding.Path)
			}
		}
	}
	return roots
}

func loadSkillCatalog() skillCatalog {
	c := skillCatalog{byID: map[string]pack.Skill{}, roots: map[string]string{}}
	for _, root := range skillCatalogRoots() {
		skills, err := pack.LoadSkillList(root)
		if err != nil {
			c.notices = append(c.notices, err.Error())
			continue
		}
		for _, s := range skills {
			if _, dup := c.byID[s.ID]; dup {
				continue
			}
			c.byID[s.ID] = s
			c.roots[s.ID] = root
			c.order = append(c.order, s)
		}
	}
	return c
}

func (c skillCatalog) forPlanning() []learner.CatalogSkill {
	skills := make([]learner.CatalogSkill, 0, len(c.order))
	for _, s := range c.order {
		skills = append(skills, learner.CatalogSkill{
			ID: s.ID, Title: s.Title, Description: s.Description, Tool: s.Tool,
			Prerequisites: s.Prerequisites, CoachNotes: s.CoachNotes, Reference: s.Reference,
			Demo: s.Demo != nil && len(s.Demo.Steps) > 0,
		})
	}
	return skills
}

// skillPlan answers "what should this learner practise next".
type skillPlan struct {
	Track    string              `json:"track,omitempty"`
	Next     *learner.SkillStep  `json:"next,omitempty"`
	Counts   map[string]int      `json:"counts"`
	Skills   []learner.SkillStep `json:"skills"`
	Guidance string              `json:"guidance"`
	Notices  []string            `json:"notices,omitempty"`
}

// weakSkillTopics maps each skill to the weak telemetry topics that name it:
// the skill id itself, a leading part of it ("bpf" for bpf-tcpflags) or the
// tool it is practised with.
func weakSkillTopics(track string, fields []learner.Field, catalog skillCatalog) map[string][]string {
	profile, err := loadTelemetryProfile(track)
	if err != nil || profile == nil {
		return nil
	}
	weak := map[string][]string{}
	for _, f := range fields {
		if f.Skill == "" || weak[f.Skill] != nil {
			continue
		}
		topics := []string{}
		for _, t := range profile.WeakTopics {
			topic := strings.ToLower(strings.TrimSpace(t.Topic))
			if topic == "" {
				continue
			}
			tool := strings.ToLower(catalog.byID[f.Skill].Tool)
			if topic == f.Skill || strings.HasPrefix(f.Skill, topic+"-") || (tool != "" && topic == tool) {
				topics = append(topics, t.Topic)
			}
		}
		weak[f.Skill] = topics
	}
	return weak
}

// trackScope limits a plan to one track. An empty track keeps everything.
func trackScope(entries []scenario.CatalogEntry, track string) (func(string) bool, error) {
	if strings.TrimSpace(track) == "" {
		return nil, nil
	}
	track = strings.TrimSpace(track)
	// An exam id such as gx-ia may cover several tracks.
	var examDef *internalexam.Definition
	if def, ok := internalexam.Resolve(track, resolveActiveExamsDirs()); ok {
		examDef = &def
	}
	scope, scoped := learning.ResolveScope(track, entries, examDef, false)
	names := map[string]bool{}
	var tracks []string
	for _, entry := range entries {
		t := entry.Exercise.Metadata.Track
		if strings.EqualFold(t, track) || (scoped && learning.MatchesScope(entry.Exercise, scope)) {
			names[entry.Exercise.Metadata.Name] = true
		}
		if t != "" && !slices.Contains(tracks, t) {
			tracks = append(tracks, t)
		}
	}
	if len(names) == 0 {
		slices.Sort(tracks)
		return nil, fmt.Errorf("no exercises in track %q; installed tracks: %s", track, strings.Join(tracks, ", "))
	}
	return func(exercise string) bool { return names[exercise] }, nil
}

func buildSkillPlan(path string, b *focus.Book, track string, inScope func(string) bool) (skillPlan, error) {
	plan := skillPlan{Track: strings.TrimSpace(track), Counts: map[string]int{}}
	report, err := reportFromBook(path, "", b, nil)
	if err != nil {
		return plan, err
	}
	if inScope == nil {
		entries, err := lessonEntries(b)
		if err != nil {
			return plan, err
		}
		if inScope, err = trackScope(entries, track); err != nil {
			return plan, err
		}
	}
	catalog := loadSkillCatalog()
	plan.Notices = catalog.notices
	plan.Skills = learner.PlanSkills(learner.SkillPlanInput{
		Catalog: catalog.forPlanning(), Fields: report.Fields, InScope: inScope,
		Weak: weakSkillTopics(track, report.Fields, catalog), Now: practiceNow(),
	})
	for _, s := range plan.Skills {
		plan.Counts[s.Status]++
	}
	if len(plan.Skills) == 0 {
		plan.Skills = []learner.SkillStep{}
		plan.Guidance = "No unlocked exercise in this scope labels an answer field with a skill for focused practice. Use gym_exercises and gym_exercise_start for whole drills."
		return plan, nil
	}
	if first := plan.Skills[0]; first.Status != learner.SkillSolid && first.Exercise != "" {
		plan.Next = &first
		plan.Guidance = fmt.Sprintf("Teach %s next (%s). Start it with gym_activity_create skill=%s, or `gymctl learn %s`. Skills are listed in teaching order: unfinished work, due reviews, repeats, new skills whose prerequisites have a first-try pass, transfers, then blocked and solid skills.", first.Skill, first.Status, first.Skill, first.Skill)
	} else {
		plan.Guidance = "Every skill in this scope has a first-try pass and no review is due. Extra practice is optional; quiz with gym_question_next or run a full drill."
	}
	return plan, nil
}

// skillPlanForTrack is the planning entry point for `gymctl mcp --learner`.
func skillPlanForTrack(_ context.Context, track string) (any, error) {
	path, err := lessonPath()
	if err != nil {
		return nil, err
	}
	b, err := focus.Load(path)
	if err != nil {
		return nil, err
	}
	return buildSkillPlan(path, b, track, nil)
}

func printSkillPlan(out io.Writer, plan skillPlan, limit int) {
	if len(plan.Skills) == 0 {
		return
	}
	title := "Skills to teach next"
	if plan.Track != "" {
		title += " · " + plan.Track
	}
	fmt.Fprintln(out, "\n"+title)
	fmt.Fprintf(out, "  %-26s %-9s %s\n", "Skill", "Status", "Why")
	for i, s := range plan.Skills {
		if limit > 0 && i >= limit {
			fmt.Fprintf(out, "  … %d more; use -o json for the full plan\n", len(plan.Skills)-limit)
			break
		}
		why := s.Reason
		if len(s.WeakTopics) > 0 {
			why += " Weak topic: " + strings.Join(s.WeakTopics, ", ") + "."
		}
		fmt.Fprintf(out, "  %-26s %-9s %s\n", s.Skill, s.Status, why)
	}
	if plan.Next != nil {
		fmt.Fprintf(out, "  Start with: gymctl learn %s\n", plan.Next.Skill)
	}
}

type activityQuestion struct {
	Field  string `json:"field"`
	Skill  string `json:"skill,omitempty"`
	Role   string `json:"role"`
	Prompt string `json:"prompt"`
	Type   string `json:"type,omitempty"`
	// AnswerFile is where the learner writes this value, inside the workspace.
	AnswerFile string `json:"answerFile"`
}

// activityDemo tells an agent that a skill has a worked example and how
// long it is. The commands themselves are not included: an agent that held
// them could paste them into the chat, and that help would go unrecorded.
// They reach the learner through gym_demo_run or `gymctl learn --demo`, both
// of which mark the practice as assisted.
type activityDemo struct {
	Capture   string `json:"capture,omitempty"`
	StepCount int    `json:"stepCount"`
	Run       string `json:"run"`
}

// skillActivity is a focused repetition on one pack skill, as returned to an
// agent or printed by `gymctl learn`. It never carries an answer.
type skillActivity struct {
	Skill         string                `json:"skill"`
	Title         string                `json:"title,omitempty"`
	Tool          string                `json:"tool,omitempty"`
	Description   string                `json:"description,omitempty"`
	Exercise      string                `json:"exercise"`
	Field         string                `json:"field"`
	Kind          string                `json:"kind,omitempty"`
	Reason        string                `json:"reason,omitempty"`
	Questions     []activityQuestion    `json:"questions,omitempty"`
	Workspace     string                `json:"workspace,omitempty"`
	Captures      []string              `json:"captures,omitempty"`
	Files         []string              `json:"files,omitempty"`
	Review        bool                  `json:"delayedReview,omitempty"`
	Static        bool                  `json:"staticData,omitempty"`
	Outcome       string                `json:"outcome,omitempty"`
	Feedback      string                `json:"feedback,omitempty"`
	Unmet         []string              `json:"unmetPrerequisites,omitempty"`
	CoachNotes    string                `json:"coachNotes,omitempty"`
	Reference     []string              `json:"reference,omitempty"`
	Demo          *activityDemo         `json:"demo,omitempty"`
	DemoOutput    []instruction.Example `json:"demoOutput,omitempty"`
	Evidence      *focus.Evidence       `json:"evidence,omitempty"`
	Next          *learner.SkillStep    `json:"next,omitempty"`
	Alternatives  []string              `json:"otherFields,omitempty"`
	LearnerAction string                `json:"learnerAction,omitempty"`
}

// errSkillNotTaught means no unlocked exercise offers the skill as a focused
// repetition.
type errSkillNotTaught struct{ message string }

func (e errSkillNotTaught) Error() string { return e.message }

func skillNotTaught(req mcpserver.TeachRequest, fields []learner.Field, catalog skillCatalog) error {
	var taught []string
	for _, f := range fields {
		if f.Skill != "" && !slices.Contains(taught, f.Skill) {
			taught = append(taught, f.Skill)
		}
	}
	slices.Sort(taught)
	what := fmt.Sprintf("skill %q", req.Skill)
	if req.Exercise != "" {
		what += " in exercise " + req.Exercise
	}
	if req.Field != "" {
		what += " field " + req.Field
	}
	if req.Track != "" {
		what += " in track " + req.Track
	}
	msg := "no unlocked exercise offers " + what + " as a focused repetition"
	if _, known := catalog.byID[req.Skill]; known && req.Exercise == "" && req.Field == "" {
		msg += ": it is in the skill catalog, but a repetition needs an exercise with a generator, an answer key and a prompted answer field labelled with the skill. Quiz it with gym_question_next skill=" + req.Skill + " instead"
	}
	if len(taught) > 0 {
		msg += ". Skills available: " + strings.Join(taught, ", ")
	} else {
		msg += ". No installed exercise labels answer fields with skills; add a pack with gymctl pack add"
	}
	return errSkillNotTaught{msg}
}

// chooseSkillField picks the exercise and field for a skill from the
// learner's evidence, honouring an exercise or field the caller named.
func chooseSkillField(req mcpserver.TeachRequest, report learner.Report, inScope func(string) bool) (learner.Field, string, []string, error) {
	var candidates []learner.Field
	for _, f := range report.Fields {
		if f.Skill != req.Skill || (req.Exercise != "" && f.Exercise != req.Exercise) || (req.Field != "" && f.Key != req.Field) {
			continue
		}
		if req.Exercise == "" && inScope != nil && !inScope(f.Exercise) {
			continue
		}
		candidates = append(candidates, f)
	}
	if len(candidates) == 0 {
		return learner.Field{}, "", nil, skillNotTaught(req, report.Fields, loadSkillCatalog())
	}
	candidates = learner.ReadyFirst(candidates, report.Fields)
	field, kind, ok := learner.PickField(candidates, learner.BusyExercises(report.Fields), practiceNow())
	if !ok {
		return learner.Field{}, "", nil, fmt.Errorf("%s has another repetition open; check it with gym_activity_check or close it with gymctl focus %s --discard", candidates[0].Exercise, candidates[0].Exercise)
	}
	var others []string
	for _, f := range candidates {
		if f.Exercise != field.Exercise || f.Key != field.Key {
			others = append(others, f.Exercise+"/"+f.Key)
		}
	}
	return field, kind, others, nil
}

func (a *skillActivity) describe(catalog skillCatalog, plan skillPlan) {
	if s, ok := catalog.byID[a.Skill]; ok {
		a.Title, a.Tool, a.Description, a.CoachNotes, a.Reference = s.Title, s.Tool, s.Description, s.CoachNotes, s.Reference
		if s.Demo != nil && len(s.Demo.Steps) > 0 {
			a.Demo = &activityDemo{
				Capture:   s.Demo.Capture,
				StepCount: len(s.Demo.Steps),
				Run:       "gym_demo_run with a cockpit session shows the worked example step by step in the learner's demo terminal; `gymctl learn --demo` prints it. Either one records the repetition as assisted. The commands are not listed here.",
			}
		}
	}
	for _, s := range plan.Skills {
		if s.Skill == a.Skill {
			a.Unmet = s.Unmet
			if a.Reason == "" {
				a.Reason = s.Reason
			}
		}
	}
}

func activityQuestions(ex *scenario.Exercise, f scenario.AnswerField) []activityQuestion {
	questions := []activityQuestion{{Field: f.Key, Skill: f.Skill, Role: "practised", Prompt: focusPrompt(f), Type: f.FieldType(), AnswerFile: "answer.txt"}}
	_, fields := focusFields(ex)
	if base, ok := fields[f.BuildsOn]; ok {
		questions = append(questions, activityQuestion{Field: base.Key, Skill: base.Skill, Role: "prerequisite, checked with gym_activity_probe after a miss", Prompt: focusPrompt(base), Type: base.FieldType(), AnswerFile: "checkpoint.txt"})
	}
	return questions
}

func (a *skillActivity) describeWorkspace() {
	if a.Workspace == "" {
		return
	}
	a.Files = listWorkspaceArtifacts(a.Workspace)
	for _, file := range a.Files {
		switch strings.ToLower(filepath.Ext(file)) {
		case ".pcap", ".pcapng", ".cap":
			a.Captures = append(a.Captures, filepath.Join(a.Workspace, file))
		}
	}
}

func focusCommand(ctx context.Context) *cobra.Command {
	cmd := &cobra.Command{}
	cmd.SetContext(ctx)
	cmd.SetOut(io.Discard)
	return cmd
}

// startSkillActivity previews (plan) or starts a focused repetition for a
// pack skill. Starting resumes an open repetition on the chosen field.
func startSkillActivity(ctx context.Context, path string, b *focus.Book, req mcpserver.TeachRequest, plan bool) (skillActivity, error) {
	a := skillActivity{Skill: req.Skill}
	entries, err := lessonEntries(b)
	if err != nil {
		return a, err
	}
	inScope, err := trackScope(entries, req.Track)
	if err != nil {
		return a, err
	}
	report, err := reportFromBook(path, "", b, nil)
	if err != nil {
		return a, err
	}
	field, kind, others, err := chooseSkillField(req, report, inScope)
	if err != nil {
		return a, err
	}
	a.Exercise, a.Field, a.Kind, a.Alternatives = field.Exercise, field.Key, kind, others
	entry, ok := scenario.FindByName(entries, field.Exercise)
	if !ok {
		return a, fmt.Errorf("exercise not found: %s", field.Exercise)
	}
	_, fields := focusFields(entry.Exercise)
	f := fields[field.Key]
	a.Questions = activityQuestions(entry.Exercise, f)
	a.Evidence = field.Evidence
	catalog := loadSkillCatalog()
	skills, err := buildSkillPlan(path, b, req.Track, inScope)
	if err != nil {
		return a, err
	}
	a.describe(catalog, skills)
	if plan {
		a.LearnerAction = "Preview only. gym_activity_create with the same arguments starts the repetition."
		return a, nil
	}
	dir, err := resolveGymDir()
	if err != nil {
		return a, err
	}
	b.GuidedExercise = field.Exercise
	var result focusResult
	fo := focusOptions{capture: &result}
	if err := fo.runFocus(focusCommand(ctx), entry, f, b, path, dir, practiceNow()); err != nil {
		return a, err
	}
	if err := b.Save(path); err != nil {
		return a, err
	}
	// The focus message names its own command; this repetition is checked
	// through the lesson.
	a.Workspace, a.Static = result.Workspace, result.Static
	a.Feedback = strings.ReplaceAll(result.Message, "gymctl focus "+field.Exercise+" --check", "gymctl learn --check")
	if rep := b.For(field.Exercise).Active; rep != nil {
		a.Review = rep.Review
	}
	a.describeWorkspace()
	a.LearnerAction = fmt.Sprintf("cd %s, work on the files under artifacts/, write only the value to answer.txt, then ask for a check (gym_activity_check with this workspace, or `gymctl learn --check`).", a.Workspace)
	return a, nil
}

// activeSkillActivity finds the pack exercise whose open repetition lives in
// workspace. Generated CSV activities are handled by the guided-lesson path.
func activeSkillActivity(b *focus.Book, workspace string) (string, bool) {
	if workspace == "" {
		return "", false
	}
	for name, h := range b.Exercises {
		if h != nil && h.Active != nil && h.Active.Workspace == workspace && !isDesignExercise(b, name) {
			return name, true
		}
	}
	return "", false
}

func isDesignExercise(b *focus.Book, name string) bool {
	return slices.ContainsFunc(b.Designs, func(d instruction.Design) bool { return d.Name() == name })
}

// guidedPackExercise is the pack exercise `gymctl learn` last started, while
// its repetition is still open.
func guidedPackExercise(b *focus.Book) (string, bool) {
	name := b.GuidedExercise
	if name == "" || isDesignExercise(b, name) {
		return "", false
	}
	h, ok := b.Exercises[name]
	return name, ok && h != nil && h.Active != nil
}

// actOnSkillActivity checks, probes or resets the open repetition of a pack
// exercise through the focus machinery, which grades it and records the
// field's evidence.
func actOnSkillActivity(ctx context.Context, path string, b *focus.Book, exercise, action string) (skillActivity, error) {
	h := b.For(exercise)
	a := skillActivity{Exercise: exercise}
	if h.Active == nil {
		return a, fmt.Errorf("no repetition is open for %s", exercise)
	}
	a.Field, a.Workspace = h.Active.Field, h.Active.Workspace
	entries, err := lessonEntries(b)
	if err != nil {
		return a, err
	}
	entry, ok := scenario.FindByName(entries, exercise)
	if !ok {
		return a, fmt.Errorf("exercise not found: %s", exercise)
	}
	_, fields := focusFields(entry.Exercise)
	f, ok := fields[a.Field]
	if !ok {
		return a, fmt.Errorf("%s no longer offers field %s; close the repetition with gymctl focus %s --discard", exercise, a.Field, exercise)
	}
	a.Skill = f.Skill
	a.Questions = activityQuestions(entry.Exercise, f)
	dir, err := resolveGymDir()
	if err != nil {
		return a, err
	}
	fo := focusOptions{check: action == "check", probe: action == "probe", reset: action == "reset"}
	if fo.check {
		value, err := readSubmission(a.Workspace, "answer.txt")
		if err != nil {
			return a, err
		}
		if value == "" {
			a.Outcome = "nothing-to-grade"
			a.Feedback = "Nothing to grade yet: answer.txt is empty. This check was not recorded as a miss. Ask the learner to write only the value to " + filepath.Join(a.Workspace, "answer.txt") + "."
			a.Evidence = h.Fields[a.Field]
			a.describeWorkspace()
			return a, nil
		}
	}
	var result focusResult
	fo.capture = &result
	if err := fo.runFocus(focusCommand(ctx), entry, f, b, path, dir, practiceNow()); err != nil {
		return a, err
	}
	a.Workspace, a.Outcome, a.Feedback, a.Static = result.Workspace, result.Outcome, result.Message, result.Static
	if fo.check && result.Outcome == "retry" {
		// A missed repetition is a failed attempt on this field: weak-topic
		// telemetry sees it as it sees a failed `gymctl check`.
		recordExerciseTelemetry(entry.Exercise, telemetry.EventCheckFail, []string{a.Field}, "focused repetition", 0, 0)
	}
	a.Evidence = h.Fields[a.Field]
	if h.Active != nil {
		a.Review = h.Active.Review
		a.describeWorkspace()
	}
	catalog := loadSkillCatalog()
	skills, err := buildSkillPlan(path, b, entry.Exercise.Metadata.Track, nil)
	if err != nil {
		return a, fmt.Errorf("repetition saved, replan skills: %w", err)
	}
	a.describe(catalog, skills)
	a.Reason = ""
	if fo.check {
		a.Next = skills.Next
		switch a.Outcome {
		case "retry":
			a.LearnerAction = "Same data, same workspace. Ask what the learner expected before giving a hint; gym_activity_probe checks a prerequisite value in checkpoint.txt when the field builds on one."
		default:
			a.LearnerAction = "Repetition closed. See next for the skill to teach now; gym_activity_create starts it on fresh data."
		}
	}
	return a, nil
}

// demonstrateSkill runs a skill's catalog demo without a terminal and marks
// the open repetition as assisted.
func demonstrateSkill(ctx context.Context, path string, b *focus.Book, exercise string) (skillActivity, error) {
	h := b.For(exercise)
	a := skillActivity{Exercise: exercise}
	if h.Active == nil {
		return a, fmt.Errorf("no repetition is open for %s", exercise)
	}
	if h.Active.Review {
		return a, fmt.Errorf("demonstrations are disabled during delayed review")
	}
	a.Field, a.Workspace = h.Active.Field, h.Active.Workspace
	for _, f := range mustReportFields(path, b) {
		if f.Exercise == exercise && f.Key == a.Field {
			a.Skill = f.Skill
		}
	}
	dir, err := resolveGymDir()
	if err != nil {
		return a, err
	}
	demo, err := resolveSkillDemo(dir, a.Skill)
	if err != nil {
		return a, err
	}
	if a.DemoOutput, err = demo.Run(ctx); err != nil {
		return a, err
	}
	h.Demonstrate(practiceNow())
	a.Feedback = "Worked example shown, so this repetition counts as assisted. Solve it, then try fresh data without help."
	return a, b.Save(path)
}

func mustReportFields(path string, b *focus.Book) []learner.Field {
	report, err := reportFromBook(path, "", b, nil)
	if err != nil {
		return nil
	}
	return report.Fields
}

func (a skillActivity) print(out io.Writer) {
	title := a.Skill
	if a.Title != "" {
		title += " · " + a.Title
	}
	fmt.Fprintf(out, "Learn · %s\n%s / %s", title, a.Exercise, a.Field)
	if a.Kind != "" {
		fmt.Fprint(out, " · ", a.Kind)
	}
	fmt.Fprintln(out)
	if a.Reason != "" {
		fmt.Fprintln(out, a.Reason)
	}
	if len(a.Unmet) > 0 {
		fmt.Fprintln(out, "Prerequisites without a first-try pass:", strings.Join(a.Unmet, ", "))
		if a.Outcome == "" && len(a.DemoOutput) == 0 {
			// The learner may go on regardless; say where to go instead.
			fmt.Fprintf(out, "Practise %s first with: gymctl learn %s\n", a.Unmet[0], a.Unmet[0])
			if a.Workspace != "" {
				fmt.Fprintln(out, "This repetition is open anyway; carry on below if you would rather try it now.")
			}
		}
	}
	for i, s := range a.DemoOutput {
		fmt.Fprintf(out, "\nDemo %d · %s\n$ %s\n%s\n", i+1, s.Explanation, s.Command, s.Output)
	}
	if a.Workspace != "" && a.Outcome == "" && len(a.DemoOutput) == 0 {
		fmt.Fprintln(out)
		for _, q := range a.Questions[:1] {
			fmt.Fprintln(out, q.Prompt)
		}
		fmt.Fprintln(out, "Workspace ", a.Workspace)
		for _, c := range a.Captures {
			fmt.Fprintln(out, "Capture   ", c)
		}
	}
	if a.Feedback != "" {
		fmt.Fprintln(out, a.Feedback)
	}
	if a.Workspace != "" && a.Outcome == "" && len(a.DemoOutput) == 0 {
		fmt.Fprintln(out, "Check with gymctl learn --check.")
		if a.Demo != nil {
			fmt.Fprintln(out, "Worked example: gymctl learn --demo")
		}
	}
	if a.Next != nil {
		fmt.Fprintf(out, "Up next · %s (%s)\n%s\nRun gymctl learn %s to continue.\n", a.Next.Skill, a.Next.Status, a.Next.Reason, a.Next.Skill)
	}
}

// runSkillLesson is `gymctl learn` for a pack skill: start or resume a
// repetition, or act on the open one.
func (o *learnOptions) runSkillLesson(cmd *cobra.Command, path string, b *focus.Book, skill, exercise string) error {
	if o.live {
		return fmt.Errorf("--live opens generated CSV activities only; practise %s in gymctl cockpit or your own shell", skill)
	}
	var a skillActivity
	var err error
	switch {
	case o.check:
		a, err = actOnSkillActivity(cmd.Context(), path, b, exercise, "check")
	case o.probe:
		a, err = actOnSkillActivity(cmd.Context(), path, b, exercise, "probe")
	case o.demo:
		if exercise == "" {
			if a, err = startSkillActivity(cmd.Context(), path, b, mcpserver.TeachRequest{Skill: skill}, false); err != nil {
				return err
			}
			exercise = a.Exercise
		}
		a, err = demonstrateSkill(cmd.Context(), path, b, exercise)
	default:
		a, err = startSkillActivity(cmd.Context(), path, b, mcpserver.TeachRequest{Skill: skill, Exercise: exercise}, o.plan)
	}
	if err != nil {
		return err
	}
	if isJSONOutput() {
		if err := writeJSON(cmd.OutOrStdout(), a); err != nil {
			return err
		}
	} else {
		a.print(cmd.OutOrStdout())
	}
	switch a.Outcome {
	case "retry", "probe-missed":
		return fmt.Errorf("try this activity again")
	case "nothing-to-grade":
		return errNothingToGrade
	}
	return nil
}

// packSkillTaught reports whether goal is exactly the id of a skill that an
// unlocked exercise offers for focused practice.
func packSkillTaught(path string, b *focus.Book, goal string) bool {
	id := strings.TrimSpace(goal)
	if !pack.ValidSkillID(id) || instruction.IsBuiltinSkill(id) {
		return false
	}
	return slices.ContainsFunc(mustReportFields(path, b), func(f learner.Field) bool { return f.Skill == id })
}

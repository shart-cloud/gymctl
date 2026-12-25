package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	internalexam "gymctl/internal/exam"
	"gymctl/internal/mcpserver"
	"gymctl/internal/pack"
	"gymctl/internal/progress"
	"gymctl/internal/questions"
	"gymctl/internal/scenario"
	"gymctl/internal/telemetry"
	"gymctl/internal/termemu"
)

// liveMCPBackend implements mcpserver.Backend against local gymctl state while
// strictly refusing to expose raw answer keys or expected values.
type liveMCPBackend struct {
	// deck is set when the server was launched by gymctl's own coach or
	// cockpit, which render gym_ui components from the agent's tool calls.
	deck bool
}

func (b liveMCPBackend) DeckAttached(context.Context) bool { return b.deck }

func (liveMCPBackend) resolveExercise(name string) (*scenario.CatalogEntry, error) {
	if strings.TrimSpace(name) == "" {
		current, err := loadCurrentExercise()
		if err != nil {
			return nil, fmt.Errorf("no active exercise set (start one with `gymctl start <name>`)")
		}
		name = current
	}
	entries, err := loadCatalogEntries()
	if err != nil {
		return nil, err
	}
	entry, found := scenario.FindByName(entries, name)
	if !found {
		return nil, fmt.Errorf("exercise not found: %s", name)
	}
	return entry, nil
}

func (b liveMCPBackend) ExerciseContext(_ context.Context, exerciseName string) (*mcpserver.ExerciseContext, error) {
	entry, err := b.resolveExercise(exerciseName)
	if err != nil {
		return nil, err
	}
	ex := entry.Exercise

	progressPath, err := resolveProgressFile()
	if err != nil {
		return nil, err
	}
	pf, err := progress.Load(progressPath)
	if err != nil {
		return nil, err
	}
	st := pf.Exercises[ex.Metadata.Name]
	status := st.Status
	if status == "" {
		status = "not_started"
	}
	elapsed := st.TimeSpent
	if elapsed == "" && st.StartedAt != "" {
		if t, err := time.Parse(time.RFC3339, st.StartedAt); err == nil {
			elapsed = formatDuration(time.Since(t).Round(time.Second))
		}
	}

	var safeFields []mcpserver.SafeAnswerField
	if ex.Spec.Answers != nil {
		for _, f := range ex.Spec.Answers.Fields {
			var choices []string
			for _, c := range f.Choices {
				choices = append(choices, c.Key+": "+c.Text)
			}
			safeFields = append(safeFields, mcpserver.SafeAnswerField{
				Key:      f.Key,
				Prompt:   f.Prompt,
				Type:     f.Type,
				FilePath: f.FilePath,
				Choices:  choices,
			})
		}
	}

	var wsFiles []string
	if ex.Spec.Environment.Type == "local" {
		if workDir, err := resolveWorkDir(ex.Metadata.Name); err == nil {
			wsFiles = listWorkspaceArtifacts(workDir)
		}
	}

	coachTier := 1
	if gymDir, err := resolveGymDir(); err == nil {
		if ts, err := questions.LoadTutorState(gymDir); err == nil {
			if t := ts.CoachTiers[ex.Metadata.Name]; t > 0 {
				coachTier = t
			}
		}
	}

	return &mcpserver.ExerciseContext{
		Name:           ex.Metadata.Name,
		Title:          ex.Metadata.DisplayTitle(),
		Track:          ex.Metadata.Track,
		Objective:      ex.Metadata.GXObjective,
		Difficulty:     ex.Spec.Difficulty,
		EstimatedTime:  ex.Spec.EstimatedTime,
		Description:    ex.Spec.Description,
		AnswerFields:   safeFields,
		WorkspaceFiles: wsFiles,
		Status:         status,
		Solved:         strings.EqualFold(status, "completed"),
		Elapsed:        elapsed,
		HintsUsed:      st.HintsUsed,
		HintsTotal:     len(ex.Spec.Hints),
		CoachTier:      coachTier,
	}, nil
}

func (b liveMCPBackend) RunCheck(ctx context.Context, exerciseName string) (*mcpserver.CheckSummary, error) {
	entry, err := b.resolveExercise(exerciseName)
	if err != nil {
		return nil, err
	}
	// Even a read-only evaluation is a verdict, which a strict exam withholds.
	if err := strictExamVerdictGate(entry.Exercise.Metadata.Name); err != nil {
		return nil, err
	}
	report, err := evaluateExercise(ctx, entry.Exercise, entry.Dir)
	if err != nil {
		return nil, err
	}
	return checkSummary(entry.Exercise.Metadata.Name, report), nil
}

// GradeCheck is gym_check: the same evaluation, completion, telemetry and
// focus bookkeeping as `gymctl check`, including its rule that a check with
// nothing of the learner's to grade is not a failed attempt. RunCheck above
// stays a read-only evaluation for building coach prompts.
func (b liveMCPBackend) GradeCheck(ctx context.Context, exerciseName string) (*mcpserver.CheckSummary, error) {
	entry, err := b.resolveExercise(exerciseName)
	if err != nil {
		return nil, err
	}
	ex := entry.Exercise
	// A strict exam grades at submission only: no verdict, per field or
	// overall, leaves gymctl before then, so answers cannot be guessed.
	note, err := strictExamCheck(ex.Metadata.Name)
	if err != nil {
		return nil, err
	}
	if note != "" {
		return &mcpserver.CheckSummary{
			Exercise:           ex.Metadata.Name,
			Checks:             []mcpserver.SafeCheckOutcome{},
			GradedAtExamSubmit: true,
			Note:               note,
		}, nil
	}
	// An exercise that belongs to the active practice session is recorded in
	// that session's learner file, as the CLI does. The swap of the
	// process-wide setting is safe because the MCP server runs every tool
	// that touches learner state one at a time (mcpserver.guardTools).
	previous := progressFile
	defer func() { progressFile = previous }()
	if err := usePracticeProgress(focusCommand(ctx), ex.Metadata.Name); err != nil {
		return nil, err
	}
	report, err := evaluateExercise(ctx, ex, entry.Dir)
	if err != nil {
		return nil, err
	}
	completion, err := finishCheck(ex, report, 0, nil)
	if err != nil {
		return nil, err
	}
	sum := checkSummary(ex.Metadata.Name, report)
	sum.NothingToGrade = completion.nothingToGrade
	sum.CouldNotGrade = completion.couldNotGrade
	sum.Recorded = !completion.exam && !completion.nothingToGrade && !completion.couldNotGrade
	sum.Score = completion.score
	sum.Note = completion.focusNote
	if completion.exam {
		sum.Note = "This exercise is a question of the active exam. Nothing is recorded until the exam is submitted."
	}
	return sum, nil
}

func (b liveMCPBackend) HintLadder(ctx context.Context, exerciseName string, unlockNext bool) (*mcpserver.HintSnapshot, error) {
	return b.hintLadder(ctx, exerciseName, unlockNext, nil)
}

// A cockpit confirmation applies only to the tier and cost the learner saw.
func (b liveMCPBackend) hintLadder(_ context.Context, exerciseName string, unlockNext bool, preview *mcpserver.HintSnapshot) (*mcpserver.HintSnapshot, error) {
	if err := strictExamLock("hints are"); err != nil {
		return nil, err
	}
	entry, err := b.resolveExercise(exerciseName)
	if err != nil {
		return nil, err
	}
	ex := entry.Exercise

	progressPath, err := resolveProgressFile()
	if err != nil {
		return nil, err
	}
	// Held for the load-modify-save cycle; see progress.Lock.
	unlock, err := progress.Lock(progressPath)
	if err != nil {
		return nil, err
	}
	defer unlock()
	pf, err := progress.Load(progressPath)
	if err != nil {
		return nil, err
	}
	st := pf.Exercises[ex.Metadata.Name]
	used := st.HintsUsed

	if unlockNext && used < len(ex.Spec.Hints) {
		if preview != nil && (preview.Exercise != exerciseName || preview.HintsUsed != used || preview.NextHintCost != ex.Spec.Hints[used].Cost) {
			return nil, fmt.Errorf("hints changed, reopen the hints panel")
		}
		if _, err := resolveHintText(entry.Dir, ex.Spec.Hints[used]); err != nil {
			return nil, fmt.Errorf("load hint: %w", err)
		}
		used++
		st.HintsUsed = used
		if st.Status == "" || st.Status == "not_started" {
			st.Status = "in_progress"
		}
		pf.Exercises[ex.Metadata.Name] = st
		if err := progress.Save(progressPath, pf); err != nil {
			return nil, err
		}
	}

	unlocked := make([]string, 0, used)
	for i := 0; i < used && i < len(ex.Spec.Hints); i++ {
		text, err := resolveHintText(entry.Dir, ex.Spec.Hints[i])
		if err == nil {
			unlocked = append(unlocked, text)
		}
	}

	remaining := len(ex.Spec.Hints) - used
	if remaining < 0 {
		remaining = 0
	}
	nextCost := 0
	if used < len(ex.Spec.Hints) {
		nextCost = ex.Spec.Hints[used].Cost
	}

	return &mcpserver.HintSnapshot{
		Exercise:       ex.Metadata.Name,
		UnlockedHints:  unlocked,
		HintsUsed:      used,
		HintsRemaining: remaining,
		NextHintCost:   nextCost,
	}, nil
}

func resolveHintText(taskDir string, h scenario.Hint) (string, error) {
	if strings.TrimSpace(h.Content) != "" {
		return strings.TrimSpace(h.Content), nil
	}
	if strings.TrimSpace(h.File) != "" {
		data, err := os.ReadFile(filepath.Join(taskDir, h.File))
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(data)), nil
	}
	return "", nil
}

func (b liveMCPBackend) Objectives(_ context.Context, track string) (*mcpserver.ObjectiveOverview, error) {
	track = strings.ToLower(strings.TrimSpace(track))
	if track == "" {
		if entry, err := b.resolveExercise(""); err == nil {
			track = strings.ToLower(entry.Exercise.Metadata.Track)
		}
	}
	if track == "" {
		return nil, fmt.Errorf("track is required")
	}

	entries, err := loadCatalogEntries()
	if err != nil {
		return nil, err
	}
	progressPath, err := resolveProgressFile()
	if err != nil {
		return nil, err
	}
	pf, err := progress.Load(progressPath)
	if err != nil {
		return nil, err
	}
	defs, examName, err := loadObjectiveDefinitions(track, "", entries)
	if err != nil {
		return nil, err
	}

	grouped := make(map[string][]scenario.CatalogEntry)
	for _, entry := range entries {
		ex := entry.Exercise
		if ex == nil || !strings.EqualFold(ex.Metadata.Track, track) || strings.TrimSpace(ex.Metadata.GXObjective) == "" {
			continue
		}
		grouped[ex.Metadata.GXObjective] = append(grouped[ex.Metadata.GXObjective], entry)
	}

	ov := &mcpserver.ObjectiveOverview{
		Track: track,
		Name:  examName,
		Total: len(defs),
	}
	for _, def := range defs {
		sum := summarizeObjective(def, grouped[def.ID], pf)
		switch sum.Status {
		case "mastered":
			ov.Mastered++
		case "practiced":
			ov.Practiced++
		default:
			ov.NotStarted++
		}
		var taskNames []string
		for _, t := range sum.Tasks {
			taskNames = append(taskNames, fmt.Sprintf("%s (%s)", t.Name, t.Status))
		}
		ov.Objectives = append(ov.Objectives, mcpserver.ObjectiveItemSummary{
			ID:     sum.ID,
			Title:  sum.Title,
			Domain: sum.Domain,
			Status: sum.Status,
			Tasks:  taskNames,
		})
	}
	return ov, nil
}

func (b liveMCPBackend) SelectQuestions(_ context.Context, opts questions.SelectOptions) (*questions.Selection, error) {
	pool, err := questions.LoadFromDirs(resolveActiveQuestionsDirs())
	if err != nil {
		return nil, err
	}
	if opts.Seed == 0 {
		opts.Seed = time.Now().UnixNano()
	}
	if strings.TrimSpace(opts.Skill) != "" && opts.ExerciseTopics == nil {
		opts.ExerciseTopics = exerciseTopics()
	}

	// Candidates are tried in order: authored banks first, then viva prompts
	// synthesized from the exercise or exam when no authored question matches.
	candidates := [][]questions.Question{pool}
	if opts.Exercise != "" {
		if entry, err := b.resolveExercise(opts.Exercise); err == nil {
			candidates = append(candidates, questions.SynthesizeFromExercise(entry.Exercise))
		}
	}
	if opts.Track != "" {
		if def, ok := internalexam.Resolve(opts.Track, resolveActiveExamsDirs()); ok {
			candidates = append(candidates, questions.SynthesizeFromExam(def))
		}
	}
	if opts.Exercise == "" && opts.Track == "" {
		if entry, err := b.resolveExercise(""); err == nil {
			candidates = append(candidates, questions.SynthesizeFromExercise(entry.Exercise))
		}
	}

	sel := &questions.Selection{Seed: opts.Seed}
	var known []questions.Question
	for _, candidate := range candidates {
		known = append(known, candidate...)
		if sel.Questions = questions.Select(candidate, opts); len(sel.Questions) > 0 {
			break
		}
	}
	for i := range sel.Questions {
		sel.Questions[i] = questions.ShuffleChoices(sel.Questions[i], opts.Seed)
	}
	if len(sel.Questions) == 0 {
		sel.Available = questions.Describe(known, opts.Track)
		sel.Reason = noQuestionsReason(opts, sel.Available, len(known))
	}
	return sel, nil
}

// FindQuestion looks id up in the installed question banks. Viva prompts
// synthesized from an exercise or exam are not in a bank; they are always
// rubric-judged, so not finding them is harmless.
func (liveMCPBackend) FindQuestion(_ context.Context, id string) (questions.Question, bool, error) {
	pool, err := questions.LoadFromDirs(resolveActiveQuestionsDirs())
	if err != nil {
		return questions.Question{}, false, err
	}
	id = strings.TrimSpace(id)
	for _, q := range pool {
		if strings.EqualFold(strings.TrimSpace(q.ID), id) {
			return q, true, nil
		}
	}
	return questions.Question{}, false, nil
}

// noQuestionsReason explains an empty draw in terms of the filters used.
func noQuestionsReason(opts questions.SelectOptions, available questions.Availability, known int) string {
	if known == 0 {
		return "no questions are installed: add a pack with questions/*.yaml, or start an exercise for viva prompts"
	}
	var filters []string
	add := func(name, value string) {
		if v := strings.TrimSpace(value); v != "" {
			filters = append(filters, name+"="+v)
		}
	}
	add("track", opts.Track)
	add("exercise", opts.Exercise)
	add("objective", opts.Objective)
	add("skill", opts.Skill)
	add("type", opts.Type)
	add("difficulty", opts.Difficulty)
	if mode := strings.ToLower(strings.TrimSpace(opts.Mode)); mode != "" && mode != "mixed" && mode != "all" {
		add("mode", mode)
	}
	reason := "no questions match " + strings.Join(filters, ", ")
	if len(filters) == 0 {
		reason = "no questions are available"
	}
	if track := strings.TrimSpace(opts.Track); track != "" {
		covered := false
		for _, t := range available.Tracks {
			covered = covered || strings.EqualFold(t, track)
		}
		if !covered {
			return fmt.Sprintf("%s: no question bank or exam covers track %q (tracks with questions: %s)", reason, track, strings.Join(available.Tracks, ", "))
		}
		return fmt.Sprintf("%s: track %q only has the objectives and types listed in available", reason, track)
	}
	return reason + ": see available for the values that do match"
}

// exerciseTopics maps each exercise to its skills and tags for skill filters.
func exerciseTopics() map[string][]string {
	entries, err := loadCatalogEntries()
	if err != nil {
		return nil
	}
	topics := make(map[string][]string, len(entries))
	for _, entry := range entries {
		ex := entry.Exercise
		if ex == nil {
			continue
		}
		topics[ex.Metadata.Name] = append(exerciseSkills(ex), ex.Spec.Tags...)
	}
	return topics
}

func (b liveMCPBackend) RecordCoachTier(_ context.Context, exerciseName string, tier int) error {
	if tier < 1 {
		tier = 1
	}
	if tier > 4 {
		tier = 4
	}
	if strings.TrimSpace(exerciseName) == "" {
		if cur, err := loadCurrentExercise(); err == nil {
			exerciseName = cur
		}
	}
	if exerciseName == "" {
		return nil
	}
	gymDir, err := resolveGymDir()
	if err != nil {
		return err
	}
	unlock, err := questions.LockTutorState(gymDir)
	if err != nil {
		return err
	}
	defer unlock()
	st, err := questions.LoadTutorState(gymDir)
	if err != nil {
		return err
	}
	if tier > st.CoachTiers[exerciseName] {
		st.CoachTiers[exerciseName] = tier
	}
	return questions.SaveTutorState(gymDir, st)
}

// RecordQuizResult appends the attempt to tutor state and emits the quiz
// telemetry event that readiness and weak-topic reports are built from. The
// CLI quiz and every MCP recording path go through it.
func (b liveMCPBackend) RecordQuizResult(_ context.Context, rec questions.QuizAttemptRecord) error {
	gymDir, err := resolveGymDir()
	if err != nil {
		return err
	}
	unlock, err := questions.LockTutorState(gymDir)
	if err != nil {
		return err
	}
	defer unlock()
	st, err := questions.LoadTutorState(gymDir)
	if err != nil {
		return err
	}
	if rec.RecordedAt == "" {
		rec.RecordedAt = time.Now().UTC().Format(time.RFC3339)
	}
	if rec.Type == "" {
		rec.Type = questions.TypeViva
	}
	// A question the agent wrote itself may only name its exercise.
	if rec.Exercise != "" && (rec.Track == "" || rec.Objective == "") {
		if entry, err := b.resolveExercise(rec.Exercise); err == nil {
			if rec.Track == "" {
				rec.Track = entry.Exercise.Metadata.Track
			}
			if rec.Objective == "" {
				rec.Objective = entry.Exercise.Metadata.GXObjective
			}
		}
	}
	st.History = append(st.History, rec)
	if err := questions.SaveTutorState(gymDir, st); err != nil {
		return err
	}
	kind := telemetry.EventQuizFail
	if rec.Passed {
		kind = telemetry.EventQuizPass
	}
	recordTelemetryEvent(telemetry.Event{
		Kind:      kind,
		Exercise:  rec.Exercise,
		Track:     rec.Track,
		Objective: rec.Objective,
		Tags:      rec.Tags,
		Note:      rec.QuestionID,
	})
	return nil
}

func (b liveMCPBackend) TerminalSnapshot(ctx context.Context, maxLines int) (termemu.Snapshot, error) {
	gymDir, err := resolveGymDir()
	if err != nil {
		return termemu.Snapshot{Active: false}, err
	}
	return termemu.FetchSnapshot(ctx, gymDir, maxLines)
}

func (b liveMCPBackend) Readiness(_ context.Context, target string) (*mcpserver.ReadinessReport, error) {
	report, _, err := computeReadinessReport(target, false)
	return report, err
}

func (b liveMCPBackend) Telemetry(_ context.Context, track string) (*telemetry.Profile, error) {
	return loadTelemetryProfile(track)
}

func resolveActiveQuestionsDirs() []string {
	var out []string
	seen := map[string]bool{}
	add := func(dir string) {
		if strings.TrimSpace(dir) == "" {
			return
		}
		clean := filepath.Clean(dir)
		if seen[clean] {
			return
		}
		if info, err := os.Stat(clean); err == nil && info.IsDir() {
			seen[clean] = true
			out = append(out, clean)
		}
	}

	for _, td := range parseTasksDirList(tasksDir) {
		if root, m := pack.FindPackRoot(td); root != "" {
			add(pack.ResolvePackQuestionsDir(root, m))
		}
		if abs, err := filepath.Abs(td); err == nil {
			add(filepath.Join(filepath.Dir(abs), "questions"))
		}
	}

	if gymDir, err := resolveGymDir(); err == nil {
		if packs, err := pack.ListInstalled(gymDir); err == nil {
			for _, p := range packs {
				add(p.QuestionsDir)
			}
		}
	}
	return out
}

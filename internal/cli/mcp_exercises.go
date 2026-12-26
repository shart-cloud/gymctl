package cli

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"unicode"

	"gymctl/internal/mcpserver"
	"gymctl/internal/progress"
	"gymctl/internal/questions"
	"gymctl/internal/scenario"
)

const defaultExerciseListLimit = 25

// ListExercises searches the installed catalog. Rows carry catalog metadata
// and completion state only.
func (liveMCPBackend) ListExercises(_ context.Context, filter mcpserver.ExerciseFilter) (*mcpserver.ExerciseList, error) {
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
	current, _ := loadCurrentExercise()
	limit := filter.Limit
	if limit <= 0 {
		limit = defaultExerciseListLimit
	}

	// Order by track, then the authored order within the track.
	entries = append([]scenario.CatalogEntry(nil), entries...)
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i].Exercise, entries[j].Exercise
		if a == nil || b == nil {
			return b == nil && a != nil
		}
		if a.Metadata.Track != b.Metadata.Track {
			return a.Metadata.Track < b.Metadata.Track
		}
		if a.Metadata.Order != b.Metadata.Order {
			return a.Metadata.Order < b.Metadata.Order
		}
		return a.Metadata.Name < b.Metadata.Name
	})

	list := &mcpserver.ExerciseList{}
	tracks := map[string]bool{}
	for _, entry := range entries {
		ex := entry.Exercise
		if ex == nil {
			continue
		}
		if ex.Metadata.Track != "" {
			tracks[ex.Metadata.Track] = true
		}
		status := pf.Exercises[ex.Metadata.Name].Status
		if status == "" {
			status = "not_started"
		}
		if !exerciseMatches(ex, status, filter) {
			continue
		}
		list.Matched++
		if len(list.Exercises) >= limit {
			continue
		}
		list.Exercises = append(list.Exercises, mcpserver.ExerciseSummary{
			Name:          ex.Metadata.Name,
			Title:         ex.Metadata.DisplayTitle(),
			Track:         ex.Metadata.Track,
			Difficulty:    ex.Spec.Difficulty,
			EstimatedTime: ex.Spec.EstimatedTime,
			Objective:     ex.Metadata.GXObjective,
			Skills:        exerciseSkills(ex),
			Tags:          ex.Spec.Tags,
			Status:        status,
			Completed:     strings.EqualFold(status, "completed"),
			Current:       ex.Metadata.Name == current,
		})
	}
	list.Count = len(list.Exercises)
	if list.Count == 0 {
		list.Tracks = make([]string, 0, len(tracks))
		for track := range tracks {
			list.Tracks = append(list.Tracks, track)
		}
		sort.Strings(list.Tracks)
		list.Reason = "no installed exercise matches these filters; tracks lists the installed tracks"
		if len(entries) == 0 {
			list.Reason = "no exercises are installed; add a pack with `gymctl pack add <path-or-url>`"
		}
	}
	return list, nil
}

func exerciseMatches(ex *scenario.Exercise, status string, filter mcpserver.ExerciseFilter) bool {
	if filter.Track != "" && !strings.EqualFold(ex.Metadata.Track, filter.Track) {
		return false
	}
	if filter.Status != "" && !strings.EqualFold(status, filter.Status) {
		return false
	}
	if filter.Objective != "" && (ex.Metadata.GXObjective == "" || !questions.MatchesObjective(ex.Metadata.GXObjective, filter.Objective)) {
		return false
	}
	if filter.Tag != "" && !containsFold(ex.Spec.Tags, filter.Tag) {
		return false
	}
	if filter.Skill != "" && !containsFold(exerciseSkills(ex), filter.Skill) {
		return false
	}
	if filter.Text == "" {
		return true
	}
	haystack := strings.ToLower(strings.Join([]string{
		ex.Metadata.Name,
		ex.Metadata.Title,
		ex.Spec.Description,
		strings.Join(ex.Spec.Tags, " "),
		strings.Join(exerciseSkills(ex), " "),
		strings.Join(ex.Spec.LearningOutcomes, " "),
	}, "\n"))
	for _, word := range strings.Fields(strings.ToLower(filter.Text)) {
		if !strings.Contains(haystack, word) {
			return false
		}
	}
	return true
}

// exerciseSkills lists the skills an exercise declares, followed by the
// skills named on its answer fields.
func exerciseSkills(ex *scenario.Exercise) []string {
	skills := append([]string(nil), ex.Spec.Skills...)
	if ex.Spec.Answers != nil {
		for _, f := range ex.Spec.Answers.Fields {
			if s := strings.TrimSpace(f.Skill); s != "" && !containsFold(skills, s) {
				skills = append(skills, s)
			}
		}
	}
	return skills
}

func containsFold(values []string, want string) bool {
	for _, v := range values {
		if strings.EqualFold(strings.TrimSpace(v), want) {
			return true
		}
	}
	return false
}

// StartExercise prepares a local exercise the way `gymctl start` does: it
// records the attempt, makes the exercise current and builds the workspace
// through the same helper, so generators, the static fallback and capture
// access behave identically. It never writes to stdout, which carries MCP.
func (b liveMCPBackend) StartExercise(ctx context.Context, exerciseName string, fresh bool) (*mcpserver.ExerciseStart, error) {
	entries, err := loadCatalogEntries()
	if err != nil {
		return nil, err
	}
	entry, found := scenario.FindByName(entries, exerciseName)
	if !found {
		return nil, fmt.Errorf("exercise not found: %s (list exercises with gym_exercises)", exerciseName)
	}
	ex := entry.Exercise
	name := ex.Metadata.Name
	if envType := ex.Spec.Environment.Type; envType != "local" {
		return nil, fmt.Errorf("%s uses a %s environment that has to be provisioned from a terminal; ask the learner to run `gymctl start %s`", name, envType, name)
	}
	if err := strictExamLock("starting exercises is"); err != nil {
		return nil, err
	}

	if fresh {
		if err := abandonAttempt(name); err != nil {
			return nil, err
		}
	}
	newAttempt, err := markStarted(ex)
	if err != nil {
		return nil, err
	}
	if err := writeCurrentExercise(name); err != nil {
		return nil, err
	}
	if err := rememberCurrentTasksDirs(); err != nil {
		return nil, err
	}

	var notices []string
	workDir, err := prepareLocalWorkspaceWithOptions(ctx, ex, entry.Dir, localWorkspaceOptions{
		Entries:  entries,
		Fresh:    newAttempt,
		OnNotice: func(msg string) { notices = append(notices, msg) },
	})
	if err != nil {
		return nil, err
	}

	// Re-read the exercise: a new attempt changes generated answer choices.
	ec, err := b.ExerciseContext(ctx, name)
	if err != nil {
		return nil, err
	}
	env := map[string]string{"GYM_EXERCISE": name}
	for k, v := range localWorkspaceEnv(ex) {
		env[k] = v
	}
	return &mcpserver.ExerciseStart{
		Context:   ec,
		Workspace: workDir,
		Env:       env,
		Fresh:     newAttempt,
		Notices:   notices,
		Next:      fmt.Sprintf("Ask the learner to run: cd %s && eval \"$(gymctl env)\" (or open `gymctl cockpit`). The brief is in QUESTION.md. Save their answers with gym_answer_submit, then grade with gym_check.", shellQuoteValue(workDir)),
	}, nil
}

// abandonAttempt marks an unfinished attempt as not started so the next
// markStarted begins a new one, resetting its timer, hints and coach tier.
func abandonAttempt(exerciseName string) error {
	path, err := resolveProgressFile()
	if err != nil {
		return err
	}
	unlock, err := progress.Lock(path)
	if err != nil {
		return err
	}
	defer unlock()
	pf, err := progress.Load(path)
	if err != nil {
		return err
	}
	entry, ok := pf.Exercises[exerciseName]
	if !ok || entry.Status == "" || entry.Status == "not_started" || entry.Status == "completed" {
		return nil
	}
	entry.Status = "not_started"
	pf.Exercises[exerciseName] = entry
	return progress.Save(path, pf)
}

// SubmitAnswers validates and saves answer fields with the rules of
// `/answers key=value` and `gymctl grade`: only declared input fields, one
// non-empty line each, and a multiple-choice value must name a choice. It
// saves all of them or none, and never grades.
func (b liveMCPBackend) SubmitAnswers(_ context.Context, exerciseName string, answers map[string]string) (*mcpserver.AnswerSubmission, error) {
	entry, err := b.resolveExercise(exerciseName)
	if err != nil {
		return nil, err
	}
	ex := entry.Exercise
	name := ex.Metadata.Name
	// During a strict exam only the exam's own questions take answers, and
	// the reply never says more than that they were saved.
	examNote, err := strictExamCheck(name)
	if err != nil {
		return nil, err
	}
	if ex.Spec.Answers == nil || len(ex.Spec.Answers.Fields) == 0 {
		return nil, fmt.Errorf("%s is graded by its checks, not typed answers; run gym_check", name)
	}
	if q, ok := activeExamQuestionState(name); ok && !q.Visited {
		return nil, fmt.Errorf("%s is question %d of the active exam and has not been opened; the learner opens it with `gymctl exam goto %d`", name, q.Index, q.Index)
	}
	workDir, err := resolveWorkDir(name)
	if err != nil {
		return nil, err
	}
	if info, err := os.Stat(workDir); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("%s has no workspace yet; start it with gym_exercise_start", name)
	}

	fields := ex.Spec.Answers.Fields
	byKey := make(map[string]scenario.AnswerField, len(fields))
	var inputKeys []string
	for _, f := range fields {
		byKey[f.Key] = f
		if f.TakesInput() {
			inputKeys = append(inputKeys, f.Key)
		}
	}

	// Only the fields this call names are written: the save merges them onto
	// the file as it is then, under its lock.
	changes := map[string]string{}
	var saved, problems []string
	for key, raw := range answers {
		key = strings.TrimSpace(key)
		value := strings.TrimSpace(raw)
		f, ok := byKey[key]
		switch {
		case !ok:
			problems = append(problems, fmt.Sprintf("%q is not an answer field (fields: %s)", key, strings.Join(inputKeys, ", ")))
			continue
		case !f.TakesInput():
			problems = append(problems, fmt.Sprintf("%s is graded from the file %s, not a typed answer", key, f.FilePath))
			continue
		case value == "" || strings.IndexFunc(value, unicode.IsControl) >= 0:
			problems = append(problems, fmt.Sprintf("%s needs one non-empty line", key))
			continue
		}
		if f.IsMultipleChoice() {
			choice, ok := f.MatchChoice(value)
			if !ok {
				problems = append(problems, fmt.Sprintf("%s must be one of the choices: %s", key, strings.Join(f.ChoiceKeys(), ", ")))
				continue
			}
			value = choice.Key
		}
		changes[key] = value
		saved = append(saved, key)
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		return nil, fmt.Errorf("nothing saved: %s", strings.Join(problems, "; "))
	}

	if _, err := answerFilePath(ex); err != nil {
		return nil, err
	}
	if err := saveAnswerChanges(name, workDir, resolveAnswerPath(ex, workDir), ex.Spec.Answers.Format, fields, changes); err != nil {
		return nil, err
	}
	sort.Strings(saved)
	next := "Saved, not graded. Run gym_check to grade when the learner is ready."
	if examNote != "" {
		next = examNote
	}
	return &mcpserver.AnswerSubmission{
		Exercise:   name,
		Saved:      saved,
		Unanswered: missingAnswers(fields, readAnswerValues(resolveAnswerPath(ex, workDir), ex.Spec.Answers.Format)),
		Graded:     false,
		Next:       next,
	}, nil
}

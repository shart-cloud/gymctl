package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gymctl/internal/checks"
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
type liveMCPBackend struct{}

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
			safeFields = append(safeFields, mcpserver.SafeAnswerField{
				Key:      f.Key,
				Prompt:   f.Prompt,
				Type:     f.Type,
				FilePath: f.FilePath,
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
	ex := entry.Exercise

	if err := configureExerciseKubeconfigEnv(ctx, ex); err != nil {
		return nil, err
	}
	if err := exportCheckEnv(ex, entry.Dir); err != nil {
		return nil, err
	}

	workDir := ""
	switch ex.Spec.Environment.Type {
	case "docker":
		if resolved, err := resolveWorkDir(ex.Metadata.Name); err == nil {
			workDir = resolved
		}
	case "local":
		workDir = entry.Dir
	}

	var results []checks.Result
	allPassed := true
	if ex.Spec.Answers != nil && len(ex.Spec.Answers.Fields) > 0 {
		gymWorkDir, err := resolveWorkDir(ex.Metadata.Name)
		if err != nil {
			return nil, err
		}
		keyPath := resolveExerciseAnswerKey(ex, entry.Dir)
		ansResults, ansPassed := checks.RunAnswerChecks(ex, gymWorkDir, keyPath)
		results = append(results, ansResults...)
		allPassed = allPassed && ansPassed
	}
	if len(ex.Spec.Checks) > 0 {
		checkResults, checksPassed := checks.RunExerciseChecks(ctx, ex, workDir)
		results = append(results, checkResults...)
		allPassed = allPassed && checksPassed
	}

	passedCount := 0
	outcomes := make([]mcpserver.SafeCheckOutcome, 0, len(results))
	for _, r := range results {
		if r.Passed {
			passedCount++
		}
		outcomes = append(outcomes, mcpserver.SafeCheckOutcome{
			Name:    r.Name,
			Passed:  r.Passed,
			Message: r.Message,
		})
	}

	return &mcpserver.CheckSummary{
		Exercise:    ex.Metadata.Name,
		AllPassed:   allPassed,
		PassedCount: passedCount,
		TotalCount:  len(results),
		Checks:      outcomes,
	}, nil
}

func (b liveMCPBackend) HintLadder(_ context.Context, exerciseName string, unlockNext bool) (*mcpserver.HintSnapshot, error) {
	if gymDir, err := resolveGymDir(); err == nil {
		if active, locked := internalexam.IsStrictExamActive(gymDir); locked {
			return nil, fmt.Errorf("strict exam %s is in progress — hints are locked until `gymctl exam submit`", active.ID)
		}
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
	pf, err := progress.Load(progressPath)
	if err != nil {
		return nil, err
	}
	st := pf.Exercises[ex.Metadata.Name]
	used := st.HintsUsed

	if unlockNext && used < len(ex.Spec.Hints) {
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

func (b liveMCPBackend) SelectQuestions(_ context.Context, opts questions.SelectOptions) ([]questions.Question, error) {
	pool, err := questions.LoadFromDirs(resolveActiveQuestionsDirs())
	if err != nil {
		return nil, err
	}

	selected := questions.Select(pool, opts)
	if len(selected) > 0 {
		return selected, nil
	}

	// Synthesize exercise- or exam-grounded viva questions when no authored bank matches.
	if opts.Exercise != "" {
		if entry, err := b.resolveExercise(opts.Exercise); err == nil {
			synth := questions.SynthesizeFromExercise(entry.Exercise)
			return questions.Select(synth, opts), nil
		}
	}
	if opts.Track != "" {
		if def, ok := internalexam.Resolve(opts.Track, resolveActiveExamsDirs()); ok {
			synth := questions.SynthesizeFromExam(def)
			return questions.Select(synth, opts), nil
		}
	}
	if entry, err := b.resolveExercise(""); err == nil {
		synth := questions.SynthesizeFromExercise(entry.Exercise)
		return questions.Select(synth, opts), nil
	}
	return nil, fmt.Errorf("no questions found (add a pack with questions/*.yaml or start an exercise)")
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
	st, err := questions.LoadTutorState(gymDir)
	if err != nil {
		return err
	}
	if tier > st.CoachTiers[exerciseName] {
		st.CoachTiers[exerciseName] = tier
	}
	return questions.SaveTutorState(gymDir, st)
}

func (b liveMCPBackend) RecordQuizResult(_ context.Context, rec questions.QuizAttemptRecord) error {
	gymDir, err := resolveGymDir()
	if err != nil {
		return err
	}
	st, err := questions.LoadTutorState(gymDir)
	if err != nil {
		return err
	}
	if rec.RecordedAt == "" {
		rec.RecordedAt = time.Now().UTC().Format(time.RFC3339)
	}
	st.History = append(st.History, rec)
	return questions.SaveTutorState(gymDir, st)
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

package cli

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gymctl/internal/focus"
	"gymctl/internal/pack"
	"gymctl/internal/scenario"
)

// Local exercises are drilled in a per-exercise workspace under
// ~/.gym/workdir/<name> instead of inside the task repo. Start copies the
// task's artifacts in (or runs spec.generator with a fresh seed), excluding
// answer keys so they can't be read while solving, and writes QUESTION.md so
// the brief is always one `cat` away.
// Checks run with $GYM_WORKDIR pointing to the workspace and $GYM_ANSWER_KEY
// pointing to the active attempt's private answer key (when present).

const (
	workspaceArtifactsDir = "artifacts"
	workspaceQuestionFile = "QUESTION.md"
	workspacePreviousDir  = "previous-attempt"
)

// workspaceEnvKeys are the variables a drill exports into the user's shell.
// They are unset before each start so values from a previous drill never leak.
var workspaceEnvKeys = []string{"GYM_EXERCISE", "GYM_WORKDIR", "GYM_SEED", "PCAP", "CAPTURE_FILE", "KEYLOG_FILE", "EVTX"}

type localWorkspaceOptions struct {
	Entries  []scenario.CatalogEntry
	Exam     bool
	Fresh    bool
	Seed     int64
	OnNotice func(string)
}

// prepareLocalWorkspace builds the drill workspace. A fresh attempt moves the
// previous attempt's files into previous-attempt/ so stale answers can't pass
// the new attempt; resuming (fresh=false) leaves them in place.
func prepareLocalWorkspace(exercise *scenario.Exercise, taskDir string, fresh bool) (string, error) {
	return prepareLocalWorkspaceWithOptions(context.Background(), exercise, taskDir, localWorkspaceOptions{Fresh: fresh})
}

func prepareLocalWorkspaceWithOptions(ctx context.Context, exercise *scenario.Exercise, taskDir string, opts localWorkspaceOptions) (string, error) {
	workDir, err := resolveWorkDir(exercise.Metadata.Name)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return "", fmt.Errorf("create workspace: %w", err)
	}
	existing, _ := loadAttemptState(exercise.Metadata.Name)
	resume := !opts.Fresh && opts.Seed == 0 && existing != nil
	var limit *int
	if resume {
		limit = existing.TypedHintLimit
	} else if exercise.Spec.Adaptive {
		limit, err = prepareAdaptiveAttempt(exercise, taskDir, opts)
		if err != nil {
			return "", err
		}
	}
	if opts.Fresh || opts.Seed > 0 {
		if err := archivePreviousAttempt(workDir); err != nil {
			return "", err
		}
	}

	dst := filepath.Join(workDir, workspaceArtifactsDir)
	var attempt *AttemptState

	if hasConfiguredGenerator(exercise.Spec.Generator) {
		resumeGenerated := resume && existing.Generated
		if resumeGenerated && exercise.Spec.Generator.IsDeclarative() {
			// Recover missing files from the original seed, not a different problem.
			opts.Seed = existing.Seed
			if existing.AnswerKeyPath != "" {
				if _, err := os.Stat(existing.AnswerKeyPath); os.IsNotExist(err) {
					resumeGenerated = false
				} else if err != nil {
					return "", fmt.Errorf("read generated key: %w", err)
				}
			}
		}

		if resumeGenerated && hasWorkspaceArtifacts(workDir) {
			attempt = existing
		} else {
			genState, genErr := runExerciseGenerator(ctx, exercise, taskDir, dst, opts.Seed, limit)
			if genErr == nil {
				attempt = genState
			} else if generatorFallbackStatic(exercise.Spec.Generator) && hasStaticArtifacts(taskDir) {
				if opts.OnNotice != nil {
					opts.OnNotice(fmt.Sprintf("generator unavailable (%v); using static artifacts", genErr))
				}
				if err := refreshStaticArtifacts(taskDir, dst); err != nil {
					return "", err
				}
				fallback := AttemptState{
					Exercise:       exercise.Metadata.Name,
					Generated:      false,
					TypedHintLimit: limit,
					FallbackNote:   genErr.Error(),
				}
				if err := saveAttemptState(fallback); err != nil {
					return "", err
				}
				attempt = &fallback
			} else {
				return "", genErr
			}
		}
	} else {
		// Static exercise: refresh artifacts on every start so they always match
		// the task and any accidental edits from a previous attempt are undone.
		if err := refreshStaticArtifacts(taskDir, dst); err != nil {
			return "", err
		}
	}

	if err := ensureCaptureAccess(workDir); err != nil {
		return "", err
	}

	// A new attempt has a new answer key, so its generated options change too.
	applyGeneratedChoices(exercise, taskDir)
	question := renderQuestionWithAttempt(exercise, workDir, attempt)
	if err := os.WriteFile(filepath.Join(workDir, workspaceQuestionFile), []byte(question), 0o644); err != nil {
		return "", fmt.Errorf("write %s: %w", workspaceQuestionFile, err)
	}
	return workDir, nil
}

func hasStaticArtifacts(taskDir string) bool {
	info, err := os.Stat(filepath.Join(taskDir, workspaceArtifactsDir))
	return err == nil && info.IsDir()
}

func hasWorkspaceArtifacts(workDir string) bool {
	return len(listWorkspaceArtifacts(workDir)) > 0
}

func refreshStaticArtifacts(taskDir, dst string) error {
	if err := os.RemoveAll(dst); err != nil {
		return fmt.Errorf("refresh workspace artifacts: %w", err)
	}
	src := filepath.Join(taskDir, workspaceArtifactsDir)
	if info, err := os.Stat(src); err == nil && info.IsDir() {
		if err := copyArtifacts(src, dst); err != nil {
			return err
		}
	}
	return nil
}

func isAnswerKeyFile(name string) bool {
	lower := strings.ToLower(name)
	if strings.Contains(lower, "answer-key") || strings.Contains(lower, "answer_key") {
		return true
	}
	for _, suffix := range []string{".key.json", ".key.yaml", ".key.yml"} {
		if strings.HasSuffix(lower, suffix) {
			return true
		}
	}
	return false
}

func copyArtifacts(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !d.Type().IsRegular() || isAnswerKeyFile(d.Name()) {
			return nil
		}
		return copyFile(path, target)
	})
}

func copyFile(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm()|0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return fmt.Errorf("copy %s: %w", src, err)
	}
	return out.Close()
}

// workspacePcap returns the absolute path of the workspace's capture file when
// there is exactly one, so $PCAP is never ambiguous.
func workspacePcap(workDir string) string {
	var found []string
	for _, pattern := range []string{"*.pcap", "*.pcapng", "*.cap"} {
		matches, _ := filepath.Glob(filepath.Join(workDir, workspaceArtifactsDir, pattern))
		found = append(found, matches...)
	}
	if len(found) != 1 {
		return ""
	}
	return found[0]
}

// localWorkspaceEnv returns GYM_WORKDIR, GYM_SEED (when generated), and any
// pack-configured workspaceEnv variables (defaulting to $PCAP) for a local exercise.
func localWorkspaceEnv(exercise *scenario.Exercise) map[string]string {
	env := map[string]string{}
	if exercise.Spec.Environment.Type != "local" {
		return env
	}
	workDir, err := resolveWorkDir(exercise.Metadata.Name)
	if err != nil {
		return env
	}
	if info, err := os.Stat(workDir); err != nil || !info.IsDir() {
		return env
	}
	env["GYM_WORKDIR"] = workDir

	if st, err := loadAttemptState(exercise.Metadata.Name); err == nil && st.Generated && st.Seed > 0 {
		env["GYM_SEED"] = fmt.Sprintf("%d", st.Seed)
	}

	rules := activePackWorkspaceEnvRules()
	for k, v := range pack.ResolveWorkspaceEnv(workDir, rules) {
		env[k] = v
	}
	return env
}

func activePackWorkspaceEnvRules() []pack.WorkspaceEnvRule {
	var rules []pack.WorkspaceEnvRule
	seen := map[string]bool{}
	for _, td := range parseTasksDirList(tasksDir) {
		if _, m := pack.FindPackRoot(td); m != nil {
			for _, r := range m.Spec.WorkspaceEnv {
				if !seen[r.Name] {
					seen[r.Name] = true
					rules = append(rules, r)
				}
			}
		}
	}
	if len(rules) == 0 {
		return pack.DefaultWorkspaceEnvRules
	}
	return rules
}

// answerInstructions explains how to answer an exercise with declared answer
// fields: one ANSWER_<KEY> variable per field, then gymctl grade, or the form.
// It returns "" for exercises graded only by checks.
func answerInstructions(exercise *scenario.Exercise) string {
	if exercise.Spec.Answers == nil || len(exercise.Spec.Answers.Fields) == 0 {
		return ""
	}
	ansFile := exercise.Spec.Answers.File
	if strings.TrimSpace(ansFile) == "" {
		ansFile = "answer.txt"
	}
	var b strings.Builder
	b.WriteString("\n## Answers\n\n")
	hasChoice := false
	for _, field := range exercise.Spec.Answers.Fields {
		hasChoice = hasChoice || field.IsMultipleChoice()
		if !field.TakesInput() {
			fmt.Fprintf(&b, "- File `%s`: %s\n", field.FilePath, field.Prompt)
			continue
		}
		line := fmt.Sprintf("- `%s`", field.EnvVar())
		if field.Prompt != "" {
			line += " — " + field.Prompt
		}
		b.WriteString(line + "\n")
		for _, c := range field.Choices {
			fmt.Fprintf(&b, "  - **%s** %s\n", c.Key, c.Text)
		}
	}
	b.WriteString("\nExport each variable, then run `gymctl grade`.")
	if hasChoice {
		b.WriteString(" Multiple choice takes the letter.")
	}
	b.WriteString("\n")
	fmt.Fprintf(&b, "Or run `gymctl grade --form` to answer in a form, or write `key=value` lines to `%s`.\n", ansFile)
	return b.String()
}

func renderQuestionWithAttempt(exercise *scenario.Exercise, workDir string, attempt *AttemptState) string {
	var b strings.Builder
	title := exercise.Metadata.DisplayTitle()
	fmt.Fprintf(&b, "# %s\n\n", title)

	meta := []string{"`" + exercise.Metadata.Name + "`"}
	if exercise.Metadata.GXObjective != "" {
		meta = append(meta, "objective "+exercise.Metadata.GXObjective)
	}
	if exercise.Spec.Difficulty != "" {
		meta = append(meta, exercise.Spec.Difficulty)
	}
	if exercise.Spec.EstimatedTime != "" {
		meta = append(meta, exercise.Spec.EstimatedTime)
	}
	if attempt != nil && attempt.Generated && attempt.Seed > 0 {
		meta = append(meta, fmt.Sprintf("seed %d", attempt.Seed))
	}
	fmt.Fprintf(&b, "%s\n\n", strings.Join(meta, " · "))

	fmt.Fprintf(&b, "%s\n", strings.TrimRight(exercise.Spec.Description, "\n"))

	if attempt != nil && attempt.TypedHintLimit != nil {
		fmt.Fprintf(&b, "\nAdaptive practice · Type your answers · %s available\n", pluralCount(len(exercise.Spec.Hints), "hint"))
	}
	b.WriteString(answerInstructions(exercise))

	files := listWorkspaceArtifacts(workDir)
	if len(files) > 0 {
		b.WriteString("\n## Files\n\n")
		for _, f := range files {
			fmt.Fprintf(&b, "- %s\n", f)
		}
		if pcap := workspacePcap(workDir); pcap != "" {
			fmt.Fprintf(&b, "\n`$PCAP` / `$CAPTURE_FILE` = %s\n", pcap)
		}
		if keylog := pack.ResolveWorkspaceEnv(workDir, activePackWorkspaceEnvRules())["KEYLOG_FILE"]; keylog != "" {
			fmt.Fprintf(&b, "`$KEYLOG_FILE` = %s\n", keylog)
		}
	}

	b.WriteString("\nWrite answer files (answer.txt, rules, extracted files) in this directory.\n")
	b.WriteString("\n---\n`gymctl q` re-shows this · `gymctl answer` fills answers · `gymctl check` grades")
	if len(exercise.Spec.Hints) > 0 {
		b.WriteString(" · `gymctl hint` costs points")
	}
	b.WriteString("\n")
	return b.String()
}

func listWorkspaceArtifacts(workDir string) []string {
	root := filepath.Join(workDir, workspaceArtifactsDir)
	var files []string
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(workDir, path)
		if err == nil {
			files = append(files, rel)
		}
		return nil
	})
	sort.Strings(files)
	return files
}

// isWorkspaceArchive reports whether a workspace entry is an archive of
// earlier work: previous-attempt/, which each fresh attempt replaces, or a
// previous-attempt-<exam session>/ directory, which nothing ever replaces.
func isWorkspaceArchive(name string) bool {
	return name == workspacePreviousDir || strings.HasPrefix(name, workspacePreviousDir+"-")
}

// archivePreviousAttempt moves everything the user created in the workspace
// into previous-attempt/, replacing any older archive. What an exam set
// aside (previous-attempt-<session>/) is left where it is.
func archivePreviousAttempt(workDir string) error {
	// Held while the files move: an answer saved by another process lands
	// either in the archive with the old attempt or in the new one, whole.
	unlock, err := lockWorkspaceAnswers(workDir)
	if err != nil {
		return err
	}
	defer unlock()
	entries, err := os.ReadDir(workDir)
	if err != nil {
		return fmt.Errorf("read workspace: %w", err)
	}
	var userFiles []string
	for _, e := range entries {
		if e.Name() == workspaceArtifactsDir || e.Name() == workspaceQuestionFile || isWorkspaceArchive(e.Name()) {
			continue
		}
		userFiles = append(userFiles, e.Name())
	}
	if len(userFiles) == 0 {
		return nil
	}
	archive := filepath.Join(workDir, workspacePreviousDir)
	if err := os.RemoveAll(archive); err != nil {
		return fmt.Errorf("clear %s: %w", workspacePreviousDir, err)
	}
	if err := os.MkdirAll(archive, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", workspacePreviousDir, err)
	}
	for _, name := range userFiles {
		if err := os.Rename(filepath.Join(workDir, name), filepath.Join(archive, name)); err != nil {
			return fmt.Errorf("archive %s: %w", name, err)
		}
	}
	return nil
}

// exportCheckEnv makes the drill workspace and active answer key visible to
// check scripts, which run from the task directory and read the user's files
// via $GYM_WORKDIR and the active key via $GYM_ANSWER_KEY.
func exportCheckEnv(exercise *scenario.Exercise, taskDir string) error {
	if exercise.Spec.Environment.Type != "local" {
		return nil
	}
	workDir, err := resolveWorkDir(exercise.Metadata.Name)
	if err != nil {
		return err
	}
	if err := os.Setenv("GYM_WORKDIR", workDir); err != nil {
		return err
	}
	if keyPath := resolveExerciseAnswerKey(exercise, taskDir); keyPath != "" {
		_ = os.Setenv("GYM_ANSWER_KEY", keyPath)
	} else {
		_ = os.Unsetenv("GYM_ANSWER_KEY")
	}
	return nil
}

func captureWorkspaces(gymDir string) string {
	return filepath.Join(filepath.Dir(gymDir), "gymctl-workspaces", "workdir")
}

func checkWorkspaceParent(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("expected a private directory at %s (mode 0700)", path)
	}
	return nil
}

// Never follow arbitrary user-created workspace links during cleanup.
func cleanWorkspaces(gymDir string) error {
	path := filepath.Join(gymDir, "workdir")
	if target, err := os.Readlink(path); err == nil && target == captureWorkspaces(gymDir) {
		if err := checkWorkspaceParent(filepath.Dir(target)); err != nil && !os.IsNotExist(err) {
			return err
		}
		if err := os.RemoveAll(target); err != nil {
			return err
		}
	}
	return os.RemoveAll(path)
}

// cleanFocusWorkspaces removes the workspaces of focused repetitions: focus/
// in the gym directory and, for captures tcpdump could not read there, focus/
// beside the relocated exercise workspaces. Their private answer keys live
// under state/.focus, which clean removes with the rest of state/.
//
// Like cleanWorkspaces it never follows a link. RemoveAll removes a link, not
// what it points at, and the relocated directory is only touched when it is a
// real directory inside the private parent gymctl itself creates.
func cleanFocusWorkspaces(gymDir string) error {
	if err := os.RemoveAll(filepath.Join(gymDir, "focus")); err != nil {
		return err
	}
	parent := filepath.Dir(captureWorkspaces(gymDir))
	if err := checkWorkspaceParent(parent); err != nil {
		// Missing, or not a directory gymctl made: nothing of ours is in it.
		return nil
	}
	relocated := filepath.Join(parent, "focus")
	info, err := os.Lstat(relocated)
	if err != nil || !info.IsDir() {
		return nil
	}
	return os.RemoveAll(relocated)
}

// closeFocusRepetitions closes every unfinished focused repetition after its
// workspace was removed, so `gymctl focus` starts a new one instead of
// pointing at files that are gone. Evidence already recorded is kept.
func closeFocusRepetitions() error {
	path, err := resolveProgressFile()
	if err != nil {
		return err
	}
	return focus.Update(path, func(book *focus.Book) error {
		for _, history := range book.Exercises {
			// Discard keeps the misses of an unfinished repetition on record.
			history.Discard(practiceNow())
		}
		return nil
	})
}

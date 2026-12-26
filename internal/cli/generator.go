package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"sigs.k8s.io/yaml"

	"gymctl/internal/pack"
	"gymctl/internal/runner"
	"gymctl/internal/scenario"
	"gymctl/internal/statefile"
	"gymctl/internal/variants"
)

const (
	attemptStateFilename = "attempt.yaml"
	privateKeyFilename   = "answer-key.json"
)

// AttemptState persists private metadata for an active generated drill attempt
// under ~/.gym/state/<exercise>/attempt.yaml — outside the student workspace.
type AttemptState struct {
	Exercise      string `yaml:"exercise"`
	Seed          int64  `yaml:"seed,omitempty"`
	AnswerKeyPath string `yaml:"answerKeyPath,omitempty"`
	Generated     bool   `yaml:"generated"`
	FallbackNote  string `yaml:"fallbackNote,omitempty"`
	// A non-nil limit pins typed answers and the number of available hints.
	TypedHintLimit *int   `json:"typedHintLimit,omitempty"`
	GeneratedAt    string `yaml:"generatedAt,omitempty"`
}

func resolveAttemptStateDir(exerciseName string) (string, error) {
	gymDir, err := resolveGymDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(gymDir, "state", exerciseName), nil
}

func loadAttemptState(exerciseName string) (*AttemptState, error) {
	dir, err := resolveAttemptStateDir(exerciseName)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(dir, attemptStateFilename))
	if err != nil {
		return nil, err
	}
	var st AttemptState
	if err := yaml.Unmarshal(data, &st); err != nil {
		return nil, fmt.Errorf("parse attempt state: %w", err)
	}
	return &st, nil
}

func saveAttemptState(st AttemptState) error {
	dir, err := resolveAttemptStateDir(st.Exercise)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create attempt state dir: %w", err)
	}
	data, err := yaml.Marshal(&st)
	if err != nil {
		return fmt.Errorf("marshal attempt state: %w", err)
	}
	// Replaced whole, never updated in place: a check that reads it while a
	// new attempt is being prepared sees the old state or the new one.
	return statefile.WriteAtomic(filepath.Join(dir, attemptStateFilename), data, 0o600)
}

func generateRandomSeed() int64 {
	var b [4]byte
	if _, err := rand.Read(b[:]); err == nil {
		// Positive 1..999,999,999 integer compatible with all Python/Scapy CLI flags.
		n := int64(binary.LittleEndian.Uint32(b[:]) % 999999999)
		if n == 0 {
			return 1
		}
		return n
	}
	n := time.Now().UnixNano() % 999999999
	if n <= 0 {
		return 42
	}
	return n
}

func hasConfiguredGenerator(gen *scenario.GeneratorSpec) bool {
	return gen != nil && gen.IsConfigured()
}

// runExerciseGenerator executes spec.generator (either offline declarative
// variants or an external command) into a staging directory, stores the answer
// key privately under ~/.gym/state/<exercise>/answer-key.json, and copies
// non-key artifacts into dstArtifactsDir.
func runExerciseGenerator(ctx context.Context, exercise *scenario.Exercise, taskDir, dstArtifactsDir string, seed int64, typedHintLimit *int) (*AttemptState, error) {
	if exercise == nil {
		return nil, fmt.Errorf("missing exercise")
	}
	gen := exercise.Spec.Generator
	if !hasConfiguredGenerator(gen) {
		return nil, fmt.Errorf("missing generator configuration")
	}
	if err := scenario.ValidateGeneratorSpec(gen, exercise.Spec.Environment.Type); err != nil {
		return nil, err
	}

	if seed <= 0 {
		seed = generateRandomSeed()
	}

	if gen.IsDeclarative() {
		return runDeclarativeExerciseGenerator(exercise, taskDir, dstArtifactsDir, seed, typedHintLimit)
	}

	stagingDir, err := runCommandGenerator(ctx, exercise, taskDir, seed)
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(stagingDir) }()

	// Locate the generated answer key file and move it into private state.
	stateDir, err := resolveAttemptStateDir(exercise.Metadata.Name)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		return nil, fmt.Errorf("create attempt state dir: %w", err)
	}

	privateKeyPath := ""
	keySrc := findGeneratedAnswerKey(stagingDir, gen.AnswerKey)
	if keySrc != "" {
		privateKeyPath = filepath.Join(stateDir, privateKeyFilename)
		if err := copyFile(keySrc, privateKeyPath); err != nil {
			return nil, fmt.Errorf("store private answer key: %w", err)
		}
		_ = os.Chmod(privateKeyPath, 0o600)
	}

	if err := os.RemoveAll(dstArtifactsDir); err != nil {
		return nil, fmt.Errorf("clear workspace artifacts: %w", err)
	}
	if err := os.MkdirAll(dstArtifactsDir, 0o755); err != nil {
		return nil, fmt.Errorf("create workspace artifacts: %w", err)
	}
	// copyArtifacts automatically skips any answer-key files!
	if err := copyArtifacts(stagingDir, dstArtifactsDir); err != nil {
		return nil, fmt.Errorf("copy generated artifacts: %w", err)
	}

	st := AttemptState{
		Exercise:       exercise.Metadata.Name,
		Seed:           seed,
		AnswerKeyPath:  privateKeyPath,
		Generated:      true,
		TypedHintLimit: typedHintLimit,
		GeneratedAt:    time.Now().UTC().Format(time.RFC3339),
	}
	if err := saveAttemptState(st); err != nil {
		return nil, err
	}
	return &st, nil
}

// runCommandGenerator runs a command generator for one seed and returns the
// staging directory holding everything it wrote, answer key included. The
// caller removes the directory. Nothing under ~/.gym is touched, so a focused
// repetition can generate data without replacing the full exercise's attempt.
func runCommandGenerator(ctx context.Context, exercise *scenario.Exercise, taskDir string, seed int64) (string, error) {
	gen := exercise.Spec.Generator
	if !gen.IsCommand() {
		return "", fmt.Errorf("missing command generator")
	}
	if err := scenario.ValidateGeneratorSpec(gen, exercise.Spec.Environment.Type); err != nil {
		return "", err
	}
	timeout := 90 * time.Second
	if strings.TrimSpace(gen.Timeout) != "" {
		if d, err := time.ParseDuration(gen.Timeout); err == nil && d > 0 {
			timeout = d
		}
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	packRoot, _ := pack.FindPackRoot(taskDir)
	if packRoot == "" {
		// Fall back to 2 levels up from tasks/<track>/<exercise> -> repo root.
		if absTask, err := filepath.Abs(taskDir); err == nil {
			packRoot = filepath.Dir(filepath.Dir(filepath.Dir(absTask)))
		}
	}

	stagingDir, err := os.MkdirTemp("", "gymctl-gen-*")
	if err != nil {
		return "", fmt.Errorf("create generator staging dir: %w", err)
	}

	vars := map[string]string{
		"PACK_DIR":    packRoot,
		"TASK_DIR":    taskDir,
		"GYM_SEED":    strconv.FormatInt(seed, 10),
		"GYM_GEN_OUT": stagingDir,
	}
	argv := make([]string, len(gen.Command))
	for i, arg := range gen.Command {
		argv[i] = expandGeneratorTemplate(arg, vars)
	}

	cmd := exec.CommandContext(runCtx, argv[0], argv[1:]...)
	cmd.Dir = packRoot
	cmd.Env = append(os.Environ(),
		"PACK_DIR="+packRoot,
		"TASK_DIR="+taskDir,
		"GYM_SEED="+strconv.FormatInt(seed, 10),
		"GYM_GEN_OUT="+stagingDir,
	)
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	// The generator is the pack's program: its timeout ends everything it started.
	if err := runner.RunGroup(cmd, runner.GroupOptions{}); err != nil {
		_ = os.RemoveAll(stagingDir)
		return "", fmt.Errorf("generator failed (%s): %w\n%s", strings.Join(argv, " "), err, strings.TrimSpace(output.String()))
	}
	return stagingDir, nil
}

// runDeclarativeExerciseGenerator renders offline seeded variants without
// invoking any shell, stages learner artifacts before replacing dstArtifactsDir,
// and stores any rendered answer key privately outside the learner workspace.
func runDeclarativeExerciseGenerator(exercise *scenario.Exercise, taskDir, dstArtifactsDir string, seed int64, typedHintLimit *int) (*AttemptState, error) {
	res, err := variants.Generate(exercise.Spec.Generator.Variants, variants.Options{
		ExerciseName: exercise.Metadata.Name,
		TaskDir:      taskDir,
		Seed:         seed,
	})
	if err != nil {
		return nil, fmt.Errorf("declarative generator failed: %w", err)
	}

	stagingDir, err := os.MkdirTemp("", "gymctl-variants-*")
	if err != nil {
		return nil, fmt.Errorf("create generator staging dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(stagingDir) }()

	if err := variants.WriteArtifacts(stagingDir, res.Artifacts); err != nil {
		return nil, fmt.Errorf("stage generated artifacts: %w", err)
	}

	stateDir, err := resolveAttemptStateDir(exercise.Metadata.Name)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		return nil, fmt.Errorf("create attempt state dir: %w", err)
	}

	privateKeyPath := ""
	targetKeyPath := filepath.Join(stateDir, privateKeyFilename)
	if len(res.AnswerKeyJSON) > 0 {
		if err := writePrivateAnswerKey(targetKeyPath, res.AnswerKeyJSON); err != nil {
			return nil, fmt.Errorf("store private answer key: %w", err)
		}
		privateKeyPath = targetKeyPath
	} else {
		_ = os.Remove(targetKeyPath)
	}

	if err := os.RemoveAll(dstArtifactsDir); err != nil {
		return nil, fmt.Errorf("clear workspace artifacts: %w", err)
	}
	if err := os.MkdirAll(dstArtifactsDir, 0o755); err != nil {
		return nil, fmt.Errorf("create workspace artifacts: %w", err)
	}
	// copyArtifacts provides defense-in-depth by skipping any answer-key files.
	if err := copyArtifacts(stagingDir, dstArtifactsDir); err != nil {
		return nil, fmt.Errorf("copy generated artifacts: %w", err)
	}

	st := AttemptState{
		Exercise:       exercise.Metadata.Name,
		Seed:           seed,
		AnswerKeyPath:  privateKeyPath,
		Generated:      true,
		TypedHintLimit: typedHintLimit,
		GeneratedAt:    time.Now().UTC().Format(time.RFC3339),
	}
	if err := saveAttemptState(st); err != nil {
		return nil, err
	}
	return &st, nil
}

func writePrivateAnswerKey(targetPath string, content []byte) error {
	dir := filepath.Dir(targetPath)
	tmp, err := os.CreateTemp(dir, "answer-key-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		return err
	}
	cleanup = false
	return os.Chmod(targetPath, 0o600)
}

func expandGeneratorTemplate(s string, vars map[string]string) string {
	for k, v := range vars {
		s = strings.ReplaceAll(s, "${"+k+"}", v)
		s = strings.ReplaceAll(s, "$"+k, v)
	}
	return s
}

func findGeneratedAnswerKey(stagingDir, pattern string) string {
	pattern = strings.TrimSpace(pattern)
	if pattern != "" {
		exact := filepath.Join(stagingDir, pattern)
		if info, err := os.Stat(exact); err == nil && !info.IsDir() {
			return exact
		}
		if matches, err := filepath.Glob(exact); err == nil && len(matches) > 0 {
			sort.Strings(matches)
			return matches[0]
		}
	}
	// Auto-detect any answer key file in stagingDir.
	var found []string
	_ = filepath.WalkDir(stagingDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if isAnswerKeyFile(d.Name()) {
			found = append(found, path)
		}
		return nil
	})
	if len(found) == 0 {
		return ""
	}
	sort.Strings(found)
	return found[0]
}

// resolveExerciseAnswerKey returns the path to the active answer key JSON for an
// exercise: private generated key first, then static taskDir key as fallback.
func resolveExerciseAnswerKey(exercise *scenario.Exercise, taskDir string) string {
	if st, err := loadAttemptState(exercise.Metadata.Name); err == nil && st.AnswerKeyPath != "" {
		if _, err := os.Stat(st.AnswerKeyPath); err == nil {
			return st.AnswerKeyPath
		}
	}

	return staticAnswerKey(exercise, taskDir)
}

func staticAnswerKey(exercise *scenario.Exercise, taskDir string) string {
	candidates := []string{}
	if exercise.Spec.Answers != nil && strings.TrimSpace(exercise.Spec.Answers.AnswerKey) != "" {
		candidates = append(candidates, exercise.Spec.Answers.AnswerKey)
	}
	if exercise.Spec.Generator != nil && strings.TrimSpace(exercise.Spec.Generator.AnswerKey) != "" {
		candidates = append(candidates, filepath.Join("artifacts", exercise.Spec.Generator.AnswerKey))
	}

	for _, rel := range candidates {
		full := rel
		if !filepath.IsAbs(full) {
			full = filepath.Join(taskDir, rel)
		}
		if info, err := os.Stat(full); err == nil && !info.IsDir() {
			return full
		}
		if matches, err := filepath.Glob(full); err == nil && len(matches) > 0 {
			sort.Strings(matches)
			return matches[0]
		}
	}

	// Final fallback: auto-discover a single *.answer-key.json in taskDir/artifacts.
	artDir := filepath.Join(taskDir, workspaceArtifactsDir)
	if key := findGeneratedAnswerKey(artDir, "*.answer-key.json"); key != "" {
		return key
	}
	return ""
}

// applyGeneratedChoices fills in the options of the exercise's distractors
// answer fields from its active answer key, seeded by the attempt so they stay
// the same between the form, the cockpit and grading. Without an answer key
// (the exercise has not been started) those fields stay typed answers.
func applyGeneratedChoices(exercise *scenario.Exercise, taskDir string) {
	if exercise == nil {
		return
	}
	generated := exercise.Spec.Answers != nil && hasGeneratedChoices(exercise.Spec.Answers.Fields)
	if !exercise.Spec.Adaptive && !generated {
		return
	}
	st, _ := loadAttemptState(exercise.Metadata.Name)
	if exercise.Spec.Adaptive && st != nil && st.TypedHintLimit != nil {
		exercise.Spec.Hints = exercise.Spec.Hints[:min(len(exercise.Spec.Hints), max(0, *st.TypedHintLimit))]
		if exercise.Spec.Answers != nil {
			for i := range exercise.Spec.Answers.Fields {
				f := &exercise.Spec.Answers.Fields[i]
				if f.Distractors != nil {
					f.Type, f.CaseInsensitive = "text", true
					f.Choices, f.Distractors = nil, nil
				}
			}
		}
		return
	}
	if !generated {
		return
	}
	keyPath := resolveExerciseAnswerKey(exercise, taskDir)
	if keyPath == "" {
		return
	}
	raw, err := os.ReadFile(keyPath)
	if err != nil {
		return
	}
	var keyData any
	if err := json.Unmarshal(raw, &keyData); err != nil {
		return
	}
	var seed int64
	if st != nil {
		seed = st.Seed
	}
	exercise.Spec.Answers.Fields = scenario.ResolveGeneratedChoices(exercise.Spec.Answers.Fields, keyData, seed)
}

func hasGeneratedChoices(fields []scenario.AnswerField) bool {
	for _, f := range fields {
		if f.Distractors != nil {
			return true
		}
	}
	return false
}

func generatorFallbackStatic(gen *scenario.GeneratorSpec) bool {
	if gen == nil {
		return true
	}
	if gen.FallbackStatic != nil {
		return *gen.FallbackStatic
	}
	// Declarative generators are offline and shell-free; fail fast on spec
	// errors instead of silently falling back to static artifacts.
	if gen.IsDeclarative() {
		return false
	}
	return true
}

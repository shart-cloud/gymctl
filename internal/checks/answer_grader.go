package checks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode"

	"gymctl/internal/runner"
	"gymctl/internal/scenario"
)

const (
	graderOutputLimit = 64 << 10
	graderReasonLimit = 240
	graderValueLimit  = 8 << 10
)

// graderRun is what a field grader command needs besides the answer: where
// the exercise lives and the answer key of the attempt being graded.
type graderRun struct {
	ctx     context.Context
	paths   Paths
	keyData any
}

// cappedBuffer keeps the first limit bytes written and drops the rest, so a
// runaway grader cannot fill memory.
type cappedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	if room := c.limit - c.buf.Len(); room > 0 {
		c.buf.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

// GradeTypedAnswer grades one typed value for one field, the way a full check
// grades it. key is the parsed answer key; paths.AnswerKey may also name it on
// disk, which a field grader command needs. A Result with Ungraded set means
// the value was neither right nor wrong: its grader could not run.
func GradeTypedAnswer(ctx context.Context, field scenario.AnswerField, value string, key any, paths Paths) Result {
	run := &graderRun{ctx: ctx, paths: paths, keyData: key}
	return evaluateAnswerField(field, paths.Workspace, "answer.txt", map[string]string{field.Key: value}, nil, key, nil, run)
}

// packDir returns the pack root for grader commands: the one given, or the
// directory three levels above tasks/<track>/<exercise>.
func (g *graderRun) packDir() string {
	if g.paths.PackDir != "" || g.paths.TaskDir == "" {
		return g.paths.PackDir
	}
	abs, err := filepath.Abs(g.paths.TaskDir)
	if err != nil {
		return ""
	}
	return filepath.Dir(filepath.Dir(filepath.Dir(abs)))
}

// answerKeyFile returns a path to the answer key for the command. A key held
// only in memory (a declarative variant) is written to a private temporary
// file that cleanup removes.
func (g *graderRun) answerKeyFile() (path string, cleanup func(), err error) {
	cleanup = func() {}
	if g.paths.AnswerKey != "" || g.keyData == nil {
		return g.paths.AnswerKey, cleanup, nil
	}
	data, err := json.Marshal(g.keyData)
	if err != nil {
		return "", cleanup, fmt.Errorf("encode answer key: %w", err)
	}
	f, err := os.CreateTemp("", "gymctl-key-*.json")
	if err != nil {
		return "", cleanup, fmt.Errorf("stage answer key: %w", err)
	}
	cleanup = func() { _ = os.Remove(f.Name()) }
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		cleanup()
		return "", func() {}, fmt.Errorf("stage answer key: %w", err)
	}
	if err := f.Close(); err != nil {
		cleanup()
		return "", func() {}, fmt.Errorf("stage answer key: %w", err)
	}
	return f.Name(), cleanup, nil
}

// graderEnv is the process environment with the grader's variables replaced.
// A variable with an empty value is removed, so a stale GYM_ANSWER_KEY from
// another exercise is never inherited.
func graderEnv(vars map[string]string) []string {
	env := make([]string, 0, len(os.Environ())+len(vars))
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if _, replaced := vars[name]; !replaced {
			env = append(env, kv)
		}
	}
	for name, value := range vars {
		if value != "" {
			env = append(env, name+"="+value)
		}
	}
	return env
}

// reasonLine is the first non-empty line of a grader's standard output, with
// control characters removed and its length bounded.
func reasonLine(output string) string {
	for line := range strings.SplitSeq(output, "\n") {
		line = strings.TrimSpace(strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return -1
			}
			return r
		}, line))
		if line == "" {
			continue
		}
		if r := []rune(line); len(r) > graderReasonLimit {
			line = string(r[:graderReasonLimit]) + "…"
		}
		return line
	}
	return ""
}

// stderrSummary is the last line a grader wrote to standard error, which is
// where a failing tool or a traceback names what went wrong.
func stderrSummary(stderr string) string {
	lines := strings.Split(stderr, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := reasonLine(lines[i]); line != "" {
			return line
		}
	}
	return ""
}

// ungraded marks res as a harness problem. detail is "grader: <command>"
// followed by what the command wrote to standard error; its last line is
// kept apart in Stderr so a learner can report what broke without --verbose.
func ungraded(res Result, key, why, detail string) Result {
	res.Ungraded = true
	if _, stderr, ok := strings.Cut(detail, "\n"); ok {
		res.Stderr = stderrSummary(stderr)
	}
	res.Message = fmt.Sprintf("could not grade %s: %s", key, why)
	res.Detail = strings.TrimSpace(detail)
	return res
}

// gradeWithCommand runs the field's grader on one value. The value reaches the
// command only through its environment, never through a shell or an argument.
func (g *graderRun) gradeWithCommand(field scenario.AnswerField, value string, res Result) Result {
	grader := field.Grader
	if err := grader.Validate(); err != nil {
		return ungraded(res, field.Key, err.Error(), "")
	}
	if strings.ContainsRune(value, 0) || len(value) > graderValueLimit {
		res.Message = fmt.Sprintf("%s: the answer must be plain text of at most %d bytes", field.Key, graderValueLimit)
		return res
	}
	keyPath, cleanup, err := g.answerKeyFile()
	if err != nil {
		return ungraded(res, field.Key, err.Error(), "")
	}
	defer cleanup()

	artifacts := ""
	if g.paths.Workspace != "" {
		artifacts = filepath.Join(g.paths.Workspace, "artifacts")
	}
	packDir := g.packDir()
	expand := strings.NewReplacer(
		"${PACK_DIR}", packDir,
		"${TASK_DIR}", g.paths.TaskDir,
		"${GYM_WORKDIR}", g.paths.Workspace,
		"${"+scenario.GraderArtifactsEnv+"}", artifacts,
	)
	argv := make([]string, len(grader.Command))
	for i, arg := range grader.Command {
		argv[i] = expand.Replace(arg)
	}

	timeout := grader.TimeoutDuration()
	parent := g.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = g.paths.TaskDir
	if cmd.Dir == "" {
		cmd.Dir = g.paths.Workspace
	}
	cmd.Env = graderEnv(map[string]string{
		scenario.GraderValueEnv:     value,
		scenario.GraderFieldEnv:     field.Key,
		scenario.GraderArtifactsEnv: artifacts,
		"GYM_WORKDIR":               g.paths.Workspace,
		"GYM_ANSWER_KEY":            keyPath,
		"PACK_DIR":                  packDir,
		"TASK_DIR":                  g.paths.TaskDir,
	})
	stdout, stderr := &cappedBuffer{limit: graderOutputLimit}, &cappedBuffer{limit: graderOutputLimit}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	// The grader runs in its own process group. A timeout or a cancelled
	// check kills everything it started, and a child it leaves holding its
	// pipes can neither hang the check nor outlive it.
	runErr := runner.RunGroup(cmd, runner.GroupOptions{})
	// The result is already named after the field.
	reason := strings.TrimSpace(strings.TrimPrefix(reasonLine(stdout.buf.String()), field.Key+":"))
	detail := fmt.Sprintf("grader: %s\n%s", strings.Join(argv, " "), stderr.buf.String())
	if runErr == nil {
		res.Passed = true
		res.Message = reason
		return res
	}
	if ctx.Err() != nil {
		if parent.Err() != nil {
			return ungraded(res, field.Key, "grading was cancelled", detail)
		}
		return ungraded(res, field.Key, fmt.Sprintf("the grader did not finish within %s", timeout), detail)
	}
	var exit *exec.ExitError
	if !errors.As(runErr, &exit) {
		return ungraded(res, field.Key, fmt.Sprintf("the grader could not start (%s)", filepath.Base(argv[0])), detail+"\n"+runErr.Error())
	}
	if exit.ExitCode() != 1 {
		// The grader may say why it could not grade, for example a missing tool.
		why := reason
		if why == "" {
			why = fmt.Sprintf("the grader stopped with status %d", exit.ExitCode())
		}
		return ungraded(res, field.Key, why, detail)
	}
	res.Detail = strings.TrimSpace(detail)
	res.Message = reason
	if reason == "" {
		res.Message = fmt.Sprintf("incorrect value for %s", field.Key)
	}
	return res
}

// verifyGrader checks what can be known about a grader without an answer: its
// shape, that its program exists, and that every file it names under the pack
// or the task directory exists.
func verifyGrader(g *scenario.AnswerGrader, taskDir, packDir string) error {
	if err := g.Validate(); err != nil {
		return err
	}
	if taskDir == "" {
		return nil
	}
	run := graderRun{paths: Paths{TaskDir: taskDir, PackDir: packDir}}
	roots := map[string]string{"${PACK_DIR}": run.packDir(), "${TASK_DIR}": taskDir}
	for i, arg := range g.Command {
		path := ""
		for token, root := range roots {
			if rest, ok := strings.CutPrefix(arg, token); ok && root != "" {
				path = filepath.Join(root, rest)
			}
		}
		if path == "" && i == 0 {
			if strings.ContainsRune(arg, filepath.Separator) {
				path = arg
				if !filepath.IsAbs(path) {
					path = filepath.Join(taskDir, path)
				}
			} else if _, err := exec.LookPath(arg); err != nil {
				return fmt.Errorf("grader program %q is not on PATH", arg)
			}
		}
		if path == "" {
			continue
		}
		if _, err := os.Stat(path); err != nil {
			return fmt.Errorf("grader.command names a missing file: %s", arg)
		}
	}
	return nil
}

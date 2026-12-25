package checks

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/itchyny/gojq"

	"gymctl/internal/runner"
	"gymctl/internal/scenario"
)

// VerifyDefinition inspects the inputs to grading without running practical checks.
func VerifyDefinition(ctx context.Context, dir string, ex *scenario.Exercise) []string {
	var issues []string
	require := func(path string) {
		full := path
		if !filepath.IsAbs(path) {
			full = filepath.Join(dir, path)
		}
		if _, err := os.Stat(full); err != nil || path == "" {
			issues = append(issues, "missing setup path: "+path)
		}
	}
	env := ex.Spec.Environment
	if d := env.Docker; d != nil {
		if d.ComposeFile != "" {
			require(d.ComposeFile)
		}
		for _, item := range d.CopyFiles {
			require(item.From)
		}
	}
	if k := env.Kubernetes; k != nil {
		for _, p := range k.SetupManifests {
			require(p)
		}
	}
	for _, c := range ex.Spec.Checks {
		if ctx.Err() != nil {
			return issues
		}
		issues = append(issues, verifyPractical(ctx, env, c)...)
	}
	file, _, err := scenario.LoadChecksFileIfExists(dir)
	if err != nil {
		return append(issues, err.Error())
	}
	if file == nil {
		file = &scenario.ChecksFile{}
	}
	if len(ex.Spec.Checks) == 0 && (ex.Spec.Answers == nil || len(ex.Spec.Answers.Fields) == 0) && len(file.MCQs) == 0 {
		issues = append(issues, "no gradable checks or answers")
	}
	return append(issues, verifyQuiz(dir, file.MCQs)...)
}

func verifyPractical(ctx context.Context, env scenario.EnvironmentSpec, c scenario.Check) []string {
	var issues []string
	if c.Timeout != "" {
		if d, err := time.ParseDuration(c.Timeout); err != nil || d <= 0 {
			issues = append(issues, c.Name+": invalid check timeout")
		}
	}
	if c.ExpectOutput != nil {
		if _, err := regexp.Compile(c.ExpectOutput.Regex); err != nil {
			issues = append(issues, c.Name+": invalid output regex")
		}
	}
	if c.ExpectBody != nil {
		if _, err := regexp.Compile(c.ExpectBody.Regex); err != nil {
			issues = append(issues, c.Name+": invalid body regex")
		}
	}
	switch c.Type {
	case "script":
		switch strings.TrimSpace(c.Script) {
		case "", "true", "false", "exit 0", "exit 1", ":":
			issues = append(issues, c.Name+": empty or constant script check")
		default:
			// Parse only. The runner error includes the full script, so keep it private.
			if _, err := runner.Run(ctx, "bash", "--noprofile", "--norc", "-n", "-c", c.Script); err != nil {
				if errors.Is(err, exec.ErrNotFound) {
					issues = append(issues, "Bash is required to verify script syntax")
				} else {
					issues = append(issues, c.Name+": Bash syntax check failed")
				}
			}
		}
	case "http":
		if c.URL == "" {
			issues = append(issues, c.Name+": missing HTTP URL")
		}
	case "file":
		if c.Path == "" {
			issues = append(issues, c.Name+": missing file path")
		}
	case "exec":
		if env.Type != "kubernetes" && env.Type != "docker" {
			issues = append(issues, c.Name+": exec needs Docker or Kubernetes")
		}
	case "docker-image", "docker-container", "docker-logs", "dockerfile":
		if env.Type != "docker" {
			issues = append(issues, c.Name+": check needs Docker")
		}
	case "jsonpath", "condition", "resourceExists", "resource", "podLogs", "nodeExec":
		if env.Type != "kubernetes" || env.Kubernetes == nil {
			issues = append(issues, c.Name+": check needs Kubernetes configuration")
		}
	default:
		issues = append(issues, c.Name+": unsupported check type "+c.Type)
	}
	return issues
}

func verifyQuiz(dir string, questions []scenario.MCQCheck) []string {
	data, err := os.ReadFile(filepath.Join(dir, "lab.md"))
	if os.IsNotExist(err) && len(questions) == 0 {
		return nil
	}
	if err != nil {
		return []string{fmt.Sprintf("read lab.md: %v", err)}
	}
	blocks, err := scenario.ParseMCQMarkdown(data)
	if err != nil {
		return []string{err.Error()}
	}
	var issues []string
	counts := map[string]int{}
	for _, b := range blocks {
		if _, ok := counts[b.ID]; ok {
			issues = append(issues, b.ID+": duplicate question in lab.md")
		}
		counts[b.ID] = b.OptionCount
		if b.OptionCount < 2 {
			issues = append(issues, b.ID+": needs at least two options")
		}
		if len(b.SelectedLetters) > 0 {
			issues = append(issues, b.ID+": clear selections before publishing")
		}
	}
	seen := map[string]bool{}
	for _, q := range questions {
		if seen[q.ID] {
			issues = append(issues, q.ID+": duplicate question in checks.yaml")
		}
		seen[q.ID] = true
		n, ok := counts[q.ID]
		if !ok {
			issues = append(issues, q.ID+": missing from lab.md")
			continue
		}
		matched := false
		for i := range n {
			if scenario.HashMCQAnswer(q.ID, scenario.OptionLetter(i)) == q.AnswerHash {
				matched = true
				break
			}
		}
		if !matched {
			issues = append(issues, q.ID+": answer hash matches no available option")
		}
	}
	for _, b := range blocks {
		if !seen[b.ID] {
			issues = append(issues, b.ID+": missing from checks.yaml")
		}
	}
	return issues
}

// VerifyFieldGrader checks a field's grader command against the task on disk:
// its program and every pack or task file it names must exist. packDir may be
// empty. A field without a grader passes.
func VerifyFieldGrader(f scenario.AnswerField, taskDir, packDir string) error {
	if f.Grader == nil {
		return nil
	}
	return verifyGrader(f.Grader, taskDir, packDir)
}

// VerifyAnswerField exercises the same evaluator as grading. Only report field
// errors, since the evaluator's messages can contain private answer values.
func VerifyAnswerField(f scenario.AnswerField, key any, commandGenerated bool) error {
	if f.Grader != nil {
		// A grader decides at run time; only its definition can be checked.
		// VerifyFieldGrader also checks the files it names.
		if f.Expect != nil {
			return fmt.Errorf("use either expect or grader, not both")
		}
		if f.FieldType() != "string" {
			return fmt.Errorf("grader only applies to text fields")
		}
		return f.Grader.Validate()
	}
	if f.Expect == nil {
		return fmt.Errorf("missing expectation")
	}
	if commandGenerated && strings.TrimSpace(f.Expect.FromKey) != "" {
		// A command-generated key is unavailable offline, but the query must parse.
		if _, err := gojq.Parse(f.Expect.FromKey); err != nil {
			return fmt.Errorf("invalid expect.fromKey expression")
		}
		return nil
	}
	expected, err := resolveExpectedValue(f.Expect, key, nil)
	if err != nil {
		return fmt.Errorf("cannot resolve expected answer; check the answer key and expect.fromKey")
	}
	input := strings.TrimSpace(stringifyValue(expected))
	switch f.FieldType() {
	case "file_sha256":
		if b, err := hex.DecodeString(input); err != nil || len(b) != 32 {
			return fmt.Errorf("invalid SHA-256 digest")
		}
		return nil
	case "int", "number":
		if s, ok := expected.(string); ok && f.FieldType() == "int" {
			// A key may hold an int as a 0x hex string.
			if n, err := scenario.ParseAnswerInt(s); err == nil {
				input = strconv.FormatInt(n, 10)
				break
			}
		}
		n, err := numericValue(expected)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
			return fmt.Errorf("expected a finite number")
		}
		if f.FieldType() == "int" && n != math.Trunc(n) {
			return fmt.Errorf("expected an integer")
		}
		input = strconv.FormatFloat(n, 'f', -1, 64)
	case scenario.TypeUTCTimestamp:
		if _, err := scenario.ParseUTCTime(input); err != nil {
			return fmt.Errorf("expected a UTC time such as 2025-11-02T02:30:14Z")
		}
	case scenario.TypeHostname:
		if _, err := scenario.NormalizeHostname(input); err != nil {
			return fmt.Errorf("expected a bare host name")
		}
	case "set":
		sep := f.Separator
		if sep == "" {
			sep = ","
		}
		input = strings.Join(expectedSetItems(expected, sep, f.CaseInsensitive), sep)
	case "choice":
		if len(f.Choices) == 0 && f.Distractors != nil {
			break
		}
		if len(f.Choices) < 2 {
			return fmt.Errorf("need at least two choices")
		}
		matches := 0
		for _, c := range f.Choices {
			if scenario.ChoiceMatchesExpected(c, input) {
				matches++
			}
		}
		if matches != 1 {
			return fmt.Errorf("expected exactly one matching choice")
		}
	}
	accepts := func(s string) bool {
		return evaluateAnswerField(f, "", "answer.txt", map[string]string{f.Key: s}, nil, key, nil, nil).Passed
	}
	if accepts("") {
		return fmt.Errorf("blank answer passes")
	}
	if f.IsMultipleChoice() {
		for _, c := range f.Choices {
			if accepts(c.Key) != scenario.ChoiceMatchesExpected(c, input) {
				return fmt.Errorf("choice keys do not grade consistently")
			}
		}
		return nil
	}
	if !accepts(input) {
		return fmt.Errorf("reference answer does not pass grading")
	}
	return nil
}

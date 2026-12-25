package checks

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/itchyny/gojq"

	"gymctl/internal/scenario"
)

// RunAnswerChecks grades declarative spec.answers fields against an answer key
// JSON file (when expect.fromKey is used) or literal expect.value entries.
// Fields with a grader command need RunAnswerChecksIn, which knows the task.
func RunAnswerChecks(exercise *scenario.Exercise, gymWorkDir, answerKeyPath string) ([]Result, bool) {
	return RunAnswerChecksIn(context.Background(), exercise, Paths{Workspace: gymWorkDir, AnswerKey: answerKeyPath})
}

// RunAnswerChecksIn grades every spec.answers field: by comparison with the
// answer key or a literal value, or by running the field's grader command.
func RunAnswerChecksIn(ctx context.Context, exercise *scenario.Exercise, paths Paths) ([]Result, bool) {
	if exercise == nil || exercise.Spec.Answers == nil || len(exercise.Spec.Answers.Fields) == 0 {
		return nil, true
	}
	gymWorkDir, answerKeyPath := paths.Workspace, paths.AnswerKey

	spec := exercise.Spec.Answers
	ansFile := strings.TrimSpace(spec.File)
	if ansFile == "" {
		ansFile = "answer.txt"
	}
	ansPath := ansFile
	if !filepath.IsAbs(ansPath) {
		ansPath = filepath.Join(gymWorkDir, ansPath)
	}

	// Check whether any field requires reading the answer file (all except file_sha256).
	needsAnswerFile := false
	needsKeyFile := false
	for _, f := range spec.Fields {
		if f.TakesInput() {
			needsAnswerFile = true
		}
		if f.Expect != nil && strings.TrimSpace(f.Expect.FromKey) != "" {
			needsKeyFile = true
		}
	}

	var keyData interface{}
	var keyErr error
	if needsKeyFile {
		if strings.TrimSpace(answerKeyPath) == "" {
			keyErr = fmt.Errorf("answer key file not found")
		} else {
			raw, err := os.ReadFile(answerKeyPath)
			if err != nil {
				keyErr = fmt.Errorf("read answer key: %w", err)
			} else if err := json.Unmarshal(raw, &keyData); err != nil {
				keyErr = fmt.Errorf("parse answer key json: %w", err)
			}
		}
	}

	var parsedAnswers map[string]string
	var parseErr error
	if needsAnswerFile {
		parsedAnswers, parseErr = loadAnswerMap(ansPath, spec.Format)
	}

	results := make([]Result, 0, len(spec.Fields))
	allPassed := true
	run := &graderRun{ctx: ctx, paths: paths}

	for _, field := range spec.Fields {
		res := evaluateAnswerField(field, gymWorkDir, ansFile, parsedAnswers, parseErr, keyData, keyErr, run)
		results = append(results, res)
		if !res.Passed {
			allPassed = false
		}
	}
	return results, allPassed
}

// CheckTypedAnswer grades a single typed repetition without reading the
// primary workspace. A field with a grader command needs GradeTypedAnswer.
func CheckTypedAnswer(field scenario.AnswerField, value string, key any) bool {
	return evaluateAnswerField(field, "", "answer.txt", map[string]string{field.Key: value}, nil, key, nil, nil).Passed
}

func evaluateAnswerField(
	field scenario.AnswerField,
	gymWorkDir, ansFile string,
	answers map[string]string,
	answerFileErr error,
	keyData interface{},
	keyErr error,
	run *graderRun,
) Result {
	name := field.Key
	if strings.TrimSpace(field.Prompt) != "" {
		name = fmt.Sprintf("%s (%s)", field.Key, field.Prompt)
	}
	res := Result{Name: name}

	if field.Expect == nil && field.Grader == nil {
		res.Message = "missing expect or grader definition"
		return res
	}

	var expected interface{}
	if field.Grader == nil {
		var err error
		if expected, err = resolveExpectedValue(field.Expect, keyData, keyErr); err != nil {
			res.Message = err.Error()
			return res
		}
	}

	fieldType := field.FieldType()

	if fieldType == "file_sha256" {
		targetPath := strings.TrimSpace(field.FilePath)
		if targetPath == "" {
			res.Message = "missing filePath on file_sha256 field"
			return res
		}
		if !filepath.IsAbs(targetPath) {
			targetPath = filepath.Join(gymWorkDir, targetPath)
		}
		gotHash, err := fileSHA256(targetPath)
		if err != nil {
			if os.IsNotExist(err) {
				res.Message = fmt.Sprintf("file not found: %s", field.FilePath)
			} else {
				res.Message = fmt.Sprintf("hash %s: %v", field.FilePath, err)
			}
			return res
		}
		wantHash := strings.ToLower(strings.TrimSpace(stringifyValue(expected)))
		if wantHash == "" {
			res.Message = "empty expected sha256"
			return res
		}
		if strings.EqualFold(gotHash, wantHash) {
			res.Passed = true
			return res
		}
		res.Message = fmt.Sprintf("sha256 mismatch for %s", field.FilePath)
		return res
	}

	if answerFileErr != nil {
		if os.IsNotExist(answerFileErr) {
			res.Message = fmt.Sprintf("%s not found in workspace", ansFile)
		} else {
			res.Message = answerFileErr.Error()
		}
		return res
	}

	rawGot, ok := answers[field.Key]
	if !ok || strings.TrimSpace(rawGot) == "" {
		res.Message = fmt.Sprintf("missing key %q in %s (or set %s and run gymctl grade)", field.Key, ansFile, field.EnvVar())
		return res
	}
	res.SubmittedField = field.Key
	got := strings.TrimSpace(rawGot)

	if field.Grader != nil {
		if run == nil {
			return ungraded(res, field.Key, "no grader is available here", "")
		}
		return run.gradeWithCommand(field, got, res)
	}

	switch fieldType {
	case "string":
		want := strings.TrimSpace(stringifyValue(expected))
		if field.Contains {
			hay, needle := got, want
			if field.CaseInsensitive {
				hay, needle = strings.ToLower(hay), strings.ToLower(needle)
			}
			if needle != "" && strings.Contains(hay, needle) {
				res.Passed = true
				return res
			}
			return wrongValue(res, field.Key, quotedValueHint(got, want))
		}
		if field.CaseInsensitive {
			if strings.EqualFold(got, want) {
				res.Passed = true
				return res
			}
		} else if got == want {
			res.Passed = true
			return res
		}
		return wrongValue(res, field.Key, stringShapeHint(field, got, want))

	case scenario.TypeUTCTimestamp:
		want, err := scenario.ParseUTCTime(stringifyValue(expected))
		if err != nil {
			res.Message = fmt.Sprintf("invalid expected UTC time for %s", field.Key)
			return res
		}
		gotTime, err := scenario.ParseUTCTime(got)
		if err != nil {
			return wrongShape(res, "%s: %q is not a UTC time; write it as %s", field.Key, got, scenario.UTCTimestampForms)
		}
		ok, problem := want.Matches(gotTime)
		if ok {
			res.Passed = true
			return res
		}
		return wrongValue(res, field.Key, problem)

	case scenario.TypeHostname:
		want, err := scenario.NormalizeHostname(stringifyValue(expected))
		if err != nil {
			res.Message = fmt.Sprintf("invalid expected host name for %s", field.Key)
			return res
		}
		gotName, err := scenario.NormalizeHostname(got)
		if err != nil {
			return wrongShape(res, "%s: %q is not a host name; %s", field.Key, got, err)
		}
		if gotName == want {
			res.Passed = true
			return res
		}
		return wrongValue(res, field.Key, "")

	case "int":
		gotInt, err := scenario.ParseAnswerInt(got)
		if err != nil {
			return wrongShape(res, "%s: %q is not an integer; give a whole number in decimal, or in hex with a 0x prefix", field.Key, got)
		}
		wantInt, err := expectedInt(expected)
		if err != nil {
			res.Message = fmt.Sprintf("invalid expected int for %s", field.Key)
			return res
		}
		if gotInt == wantInt {
			res.Passed = true
			return res
		}
		res.Message = fmt.Sprintf("incorrect value for %s", field.Key)
		return res

	case "number":
		gotNum, err := strconv.ParseFloat(got, 64)
		if err != nil {
			return wrongShape(res, "%s: %q is not a number; give digits with an optional decimal point, without units", field.Key, got)
		}
		wantNum, err := numericValue(expected)
		if err != nil {
			res.Message = fmt.Sprintf("invalid expected number for %s", field.Key)
			return res
		}
		tol := 0.0
		if field.Tolerance != nil {
			tol = math.Abs(*field.Tolerance)
		}
		if field.TolerancePercent != nil {
			tol = math.Max(tol, math.Abs(wantNum)*math.Abs(*field.TolerancePercent)/100)
		}
		if math.Abs(gotNum-wantNum) <= tol {
			res.Passed = true
			return res
		}
		if tol > 0 {
			res.Message = fmt.Sprintf("%s out of tolerance", field.Key)
		} else {
			res.Message = fmt.Sprintf("incorrect value for %s", field.Key)
		}
		return res

	case "choice":
		if len(field.Choices) == 0 {
			// Generated options that could not be built: grade the typed value.
			if strings.EqualFold(got, strings.TrimSpace(stringifyValue(expected))) {
				res.Passed = true
				return res
			}
			res.Message = fmt.Sprintf("incorrect value for %s", field.Key)
			return res
		}
		picked, ok := field.MatchChoice(got)
		if !ok {
			return wrongShape(res, "%q is not one of the choices for %s; accepted values: %s", got, field.Key, strings.Join(field.AcceptedChoiceInputs(), ", "))
		}
		if scenario.ChoiceMatchesExpected(picked, stringifyValue(expected)) {
			res.Passed = true
			return res
		}
		res.Message = fmt.Sprintf("incorrect choice for %s", field.Key)
		return res

	case "set":
		sep := field.Separator
		if sep == "" {
			sep = ","
		}
		gotSet := parseSetItems(got, sep, field.CaseInsensitive)
		wantSet := expectedSetItems(expected, sep, field.CaseInsensitive)
		if setsEqual(gotSet, wantSet) {
			res.Passed = true
			return res
		}
		if len(gotSet) != len(wantSet) {
			res.Message = fmt.Sprintf("%s mismatch (expected %d item(s), got %d)", field.Key, len(wantSet), len(gotSet))
		} else {
			res.Message = fmt.Sprintf("%s items do not match", field.Key)
		}
		return res

	default:
		res.Message = fmt.Sprintf("unsupported answer field type: %s", field.Type)
		return res
	}
}

// wrongValue fails res for a wrong answer. hint, when not empty, says what is
// wrong with how the value is written; it never describes the expected value.
func wrongValue(res Result, key, hint string) Result {
	res.Message = fmt.Sprintf("incorrect value for %s", key)
	if hint != "" {
		res.Message += ": " + hint
		res.Shape = true
	}
	return res
}

// wrongShape fails res for a value that cannot be read as the field's type.
func wrongShape(res Result, format string, args ...any) Result {
	res.Message = fmt.Sprintf(format, args...)
	res.Shape = true
	return res
}

// quotedValueHint notices an answer typed with quotation marks around it
// where the expected value has none.
func quotedValueHint(got, want string) string {
	if len(got) < 2 {
		return ""
	}
	first, last := got[0], got[len(got)-1]
	if first != last || !strings.ContainsRune("\"'`", rune(first)) || strings.HasPrefix(want, got[:1]) {
		return ""
	}
	return "leave out the quotation marks around the value"
}

// stringShapeHint explains a text answer that is wrong only in how it is
// written: quoted, a time in another spelling, another letter case, or with a
// trailing dot. The comparison itself stays exact; the hint only tells the
// learner that the format is what to fix.
func stringShapeHint(field scenario.AnswerField, got, want string) string {
	if hint := quotedValueHint(got, want); hint != "" {
		return hint
	}
	if wantTime, err := scenario.ParseUTCTime(want); err == nil && wantTime.HasDate && strings.ContainsAny(want, "-:") {
		gotTime, err := scenario.ParseUTCTime(got)
		if err != nil {
			return "this field takes a date and time; write it in the format the question gives"
		}
		if ok, problem := wantTime.Matches(gotTime); ok {
			return "the time is right but it is compared as text; write it exactly in the format the question gives"
		} else if problem != "" {
			return problem
		}
		return ""
	}
	if !field.CaseInsensitive && strings.EqualFold(got, want) {
		return "upper and lower case matter for this field"
	}
	if strings.TrimSuffix(got, ".") == want && got != want {
		return "leave out the trailing dot"
	}
	return ""
}

func resolveExpectedValue(expect *scenario.AnswerExpect, keyData interface{}, keyErr error) (interface{}, error) {
	if strings.TrimSpace(expect.FromKey) != "" {
		if keyErr != nil {
			return nil, keyErr
		}
		query, err := gojq.Parse(expect.FromKey)
		if err != nil {
			return nil, fmt.Errorf("invalid fromKey jq expression %q: %w", expect.FromKey, err)
		}
		iter := query.Run(keyData)
		val, ok := iter.Next()
		if !ok {
			return nil, fmt.Errorf("fromKey %q returned no results", expect.FromKey)
		}
		if err, isErr := val.(error); isErr {
			return nil, fmt.Errorf("fromKey %q failed: %w", expect.FromKey, err)
		}
		if val == nil {
			return nil, fmt.Errorf("fromKey %q resolved to null", expect.FromKey)
		}
		return val, nil
	}
	if expect.Value == nil {
		return nil, fmt.Errorf("expect requires either fromKey or value")
	}
	return expect.Value, nil
}

func loadAnswerMap(path, format string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "json":
		var raw map[string]interface{}
		if err := json.Unmarshal(data, &raw); err != nil {
			return nil, fmt.Errorf("parse json answers %s: %w", filepath.Base(path), err)
		}
		out := make(map[string]string, len(raw))
		for k, v := range raw {
			out[strings.TrimSpace(k)] = stringifyValue(v)
		}
		return out, nil
	default:
		out := map[string]string{}
		scanner := bufio.NewScanner(strings.NewReader(string(data)))
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			k, v, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
		return out, scanner.Err()
	}
}

func stringifyValue(v interface{}) string {
	switch val := v.(type) {
	case nil:
		return ""
	case string:
		return val
	case float64:
		if val == math.Trunc(val) {
			return strconv.FormatInt(int64(val), 10)
		}
		return strconv.FormatFloat(val, 'f', -1, 64)
	case int:
		return strconv.Itoa(val)
	case int64:
		return strconv.FormatInt(val, 10)
	case bool:
		return strconv.FormatBool(val)
	default:
		return fmt.Sprintf("%v", val)
	}
}

// expectedInt reads an int field's expected value. An answer key may hold it
// as a number or as a decimal or 0x hex string.
func expectedInt(v interface{}) (int64, error) {
	if s, ok := v.(string); ok {
		if n, err := scenario.ParseAnswerInt(s); err == nil {
			return n, nil
		}
	}
	f, err := numericValue(v)
	if err != nil {
		return 0, err
	}
	return int64(math.Round(f)), nil
}

func numericValue(v interface{}) (float64, error) {
	switch val := v.(type) {
	case float64:
		return val, nil
	case int:
		return float64(val), nil
	case int64:
		return float64(val), nil
	case string:
		return strconv.ParseFloat(strings.TrimSpace(val), 64)
	default:
		return 0, fmt.Errorf("non-numeric value %T", v)
	}
}

func parseSetItems(raw, sep string, ci bool) []string {
	parts := strings.Split(raw, sep)
	seen := map[string]bool{}
	var items []string
	for _, p := range parts {
		item := strings.TrimSpace(p)
		if item == "" {
			continue
		}
		if ci {
			item = strings.ToLower(item)
		}
		if !seen[item] {
			seen[item] = true
			items = append(items, item)
		}
	}
	sort.Strings(items)
	return items
}

func expectedSetItems(v interface{}, sep string, ci bool) []string {
	switch val := v.(type) {
	case []interface{}:
		seen := map[string]bool{}
		var items []string
		for _, elem := range val {
			item := strings.TrimSpace(stringifyValue(elem))
			if item == "" {
				continue
			}
			if ci {
				item = strings.ToLower(item)
			}
			if !seen[item] {
				seen[item] = true
				items = append(items, item)
			}
		}
		sort.Strings(items)
		return items
	default:
		return parseSetItems(stringifyValue(v), sep, ci)
	}
}

func setsEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

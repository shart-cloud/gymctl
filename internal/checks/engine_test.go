package checks

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gymctl/internal/scenario"
)

func TestCompareValue(t *testing.T) {
	tests := []struct {
		name      string
		actual    string
		operator  string
		expected  interface{}
		valueType string
		wantPass  bool
	}{
		// equals operator
		{"equals match", "hello", "equals", "hello", "", true},
		{"equals mismatch", "hello", "equals", "world", "", false},
		{"equals empty strings", "", "equals", "", "", true},
		{"equals default operator", "test", "", "test", "", true},

		// notEquals operator
		{"notEquals match", "hello", "notEquals", "world", "", true},
		{"notEquals mismatch", "hello", "notEquals", "hello", "", false},

		// contains operator
		{"contains match", "hello world", "contains", "world", "", true},
		{"contains mismatch", "hello world", "contains", "foo", "", false},
		{"contains empty", "hello", "contains", "", "", true},

		// regex operator
		{"regex match simple", "hello123", "regex", `hello\d+`, "", true},
		{"regex mismatch", "hello", "regex", `\d+`, "", false},
		{"regex match complex", "error: file not found", "regex", `error:.*not found`, "", true},

		// exists operator
		{"exists with value", "something", "exists", nil, "", true},
		{"exists empty", "", "exists", nil, "", false},

		// greaterThan with number
		{"greaterThan number pass", "10", "greaterThan", "5", "number", true},
		{"greaterThan number fail", "3", "greaterThan", "5", "number", false},
		{"greaterThan number equal", "5", "greaterThan", "5", "number", false},

		// lessThan with number
		{"lessThan number pass", "3", "lessThan", "5", "number", true},
		{"lessThan number fail", "10", "lessThan", "5", "number", false},

		// greaterThan with quantity (kubernetes resource quantities)
		{"greaterThan quantity pass", "200Mi", "greaterThan", "100Mi", "quantity", true},
		{"greaterThan quantity fail", "50Mi", "greaterThan", "100Mi", "quantity", false},
		{"lessThan quantity pass", "50Mi", "lessThan", "100Mi", "quantity", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			passed, msg := compareValue(tt.actual, tt.operator, tt.expected, tt.valueType)
			if passed != tt.wantPass {
				t.Errorf("compareValue() passed = %v, want %v, msg = %s", passed, tt.wantPass, msg)
			}
		})
	}
}

func TestCompareInt(t *testing.T) {
	tests := []struct {
		name     string
		actual   int64
		expected int64
		operator string
		wantPass bool
	}{
		{"equals match", 10, 10, "equals", true},
		{"equals mismatch", 10, 20, "equals", false},
		{"equals default", 5, 5, "", true},
		{"notEquals match", 10, 20, "notEquals", true},
		{"notEquals mismatch", 10, 10, "notEquals", false},
		{"greaterThan pass", 20, 10, "greaterThan", true},
		{"greaterThan fail", 5, 10, "greaterThan", false},
		{"greaterThan equal", 10, 10, "greaterThan", false},
		{"lessThan pass", 5, 10, "lessThan", true},
		{"lessThan fail", 20, 10, "lessThan", false},
		{"lessThan equal", 10, 10, "lessThan", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			passed, msg := compareInt(tt.actual, tt.expected, tt.operator)
			if passed != tt.wantPass {
				t.Errorf("compareInt() passed = %v, want %v, msg = %s", passed, tt.wantPass, msg)
			}
		})
	}
}

func TestParseSize(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		want    int64
		wantErr bool
	}{
		{"bytes", "100B", 100, false},
		{"bytes lowercase", "100b", 100, false},
		{"kilobytes", "1KB", 1024, false},
		{"megabytes", "1MB", 1024 * 1024, false},
		{"gigabytes", "1GB", 1024 * 1024 * 1024, false},
		{"fractional MB", "1.5MB", int64(1.5 * 1024 * 1024), false},
		{"no suffix", "1024", 1024, false},
		{"with spaces", " 100MB ", 100 * 1024 * 1024, false},
		{"empty", "", 0, true},
		{"invalid", "abc", 0, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseSize(tt.value)
			if (err != nil) != tt.wantErr {
				t.Errorf("parseSize() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !tt.wantErr && got != tt.want {
				t.Errorf("parseSize() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCheckExpectOutput(t *testing.T) {
	tests := []struct {
		name     string
		output   string
		expect   *scenario.ExpectOutput
		wantPass bool
	}{
		{
			name:     "contains match",
			output:   "hello world",
			expect:   &scenario.ExpectOutput{Contains: "world"},
			wantPass: true,
		},
		{
			name:     "contains mismatch",
			output:   "hello world",
			expect:   &scenario.ExpectOutput{Contains: "foo"},
			wantPass: false,
		},
		{
			name:     "notContains match",
			output:   "hello world",
			expect:   &scenario.ExpectOutput{NotContains: "foo"},
			wantPass: true,
		},
		{
			name:     "notContains mismatch",
			output:   "hello world",
			expect:   &scenario.ExpectOutput{NotContains: "world"},
			wantPass: false,
		},
		{
			name:     "regex match",
			output:   "error code: 123",
			expect:   &scenario.ExpectOutput{Regex: `code: \d+`},
			wantPass: true,
		},
		{
			name:     "regex mismatch",
			output:   "error code: abc",
			expect:   &scenario.ExpectOutput{Regex: `code: \d+`},
			wantPass: false,
		},
		{
			name:     "multiple conditions all pass",
			output:   "success: operation completed",
			expect:   &scenario.ExpectOutput{Contains: "success", NotContains: "error"},
			wantPass: true,
		},
		{
			name:     "multiple conditions one fails",
			output:   "error: operation failed",
			expect:   &scenario.ExpectOutput{Contains: "operation", NotContains: "error"},
			wantPass: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := checkExpectOutput(tt.output, tt.expect, Result{Name: "test"})
			if result.Passed != tt.wantPass {
				t.Errorf("checkExpectOutput() passed = %v, want %v, msg = %s", result.Passed, tt.wantPass, result.Message)
			}
		})
	}
}

type fakeCommandRunner struct {
	outputs map[string]string
	errors  map[string]error
	calls   []string
}

func (f *fakeCommandRunner) Run(ctx context.Context, name string, args ...string) (string, error) {
	call := strings.Join(append([]string{name}, args...), " ")
	f.calls = append(f.calls, call)
	return f.outputs[call], f.errors[call]
}

func (f *fakeCommandRunner) RunInDir(ctx context.Context, dir string, name string, args ...string) (string, error) {
	call := "dir=" + dir + " " + strings.Join(append([]string{name}, args...), " ")
	f.calls = append(f.calls, call)
	return f.outputs[call], f.errors[call]
}

func TestRunCheckWithRunnerDockerAndKubernetesDispatch(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name      string
		exercise  *scenario.Exercise
		check     scenario.Check
		outputs   map[string]string
		errors    map[string]error
		wantPass  bool
		wantCalls []string
	}{
		{
			name: "kubernetes jsonpath uses namespace and compares output",
			exercise: &scenario.Exercise{Spec: scenario.ExerciseSpec{
				Environment: scenario.EnvironmentSpec{
					Type:       "kubernetes",
					Kubernetes: &scenario.KubernetesSpec{Namespace: "app"},
				},
			}},
			check:     scenario.Check{Type: "jsonpath", Resource: "deploy/app", Jsonpath: "{.status.readyReplicas}", Operator: "equals", Value: "3"},
			outputs:   map[string]string{"kubectl get deploy/app -o jsonpath={.status.readyReplicas} -n app": "3"},
			wantPass:  true,
			wantCalls: []string{"kubectl get deploy/app -o jsonpath={.status.readyReplicas} -n app"},
		},
		{
			name: "kubernetes resource existence can expect missing",
			exercise: &scenario.Exercise{Spec: scenario.ExerciseSpec{
				Environment: scenario.EnvironmentSpec{
					Type:       "kubernetes",
					Kubernetes: &scenario.KubernetesSpec{Namespace: "app"},
				},
			}},
			check:     scenario.Check{Type: "resourceExists", Resource: "secret/gone", Exists: boolPtr(false)},
			errors:    map[string]error{"kubectl get secret/gone -n app": fmt.Errorf("not found")},
			wantPass:  true,
			wantCalls: []string{"kubectl get secret/gone -n app"},
		},
		{
			name: "docker image size compares inspect output",
			exercise: &scenario.Exercise{Spec: scenario.ExerciseSpec{
				Environment: scenario.EnvironmentSpec{Type: "docker"},
			}},
			check:     scenario.Check{Type: "docker-image", Image: "app:latest", Property: "size", Operator: "lessThan", Value: "2MB"},
			outputs:   map[string]string{"docker image inspect app:latest --format {{.Size}}": "1048576"},
			wantPass:  true,
			wantCalls: []string{"docker image inspect app:latest --format {{.Size}}"},
		},
		{
			name: "docker exec evaluates output",
			exercise: &scenario.Exercise{Spec: scenario.ExerciseSpec{
				Environment: scenario.EnvironmentSpec{Type: "docker"},
			}},
			check:     scenario.Check{Type: "exec", Container: "app", Command: []string{"cat", "/status"}, ExpectOutput: &scenario.ExpectOutput{Contains: "ready"}},
			outputs:   map[string]string{"docker exec app cat /status": "ready\n"},
			wantPass:  true,
			wantCalls: []string{"docker exec app cat /status"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &fakeCommandRunner{outputs: tt.outputs, errors: tt.errors}
			result := runCheckWithRunner(ctx, fake, tt.exercise, "", tt.check)
			if result.Passed != tt.wantPass {
				t.Fatalf("runCheckWithRunner() passed = %v, want %v, result=%+v", result.Passed, tt.wantPass, result)
			}
			if !reflect.DeepEqual(fake.calls, tt.wantCalls) {
				t.Fatalf("calls = %#v, want %#v", fake.calls, tt.wantCalls)
			}
		})
	}
}

func TestNewResultFallsBackToType(t *testing.T) {
	got := newResult(scenario.Check{Type: "jsonpath"})
	if got.Name != "jsonpath" {
		t.Fatalf("expected type fallback, got %q", got.Name)
	}

	got = newResult(scenario.Check{Name: "ready", Type: "jsonpath"})
	if got.Name != "ready" {
		t.Fatalf("expected explicit name, got %q", got.Name)
	}
}

func TestRunFileCheck(t *testing.T) {
	// Create a temp directory for test files
	tmpDir, err := os.MkdirTemp("", "gymctl-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	// Create test files
	testFile := filepath.Join(tmpDir, "test.txt")
	if err := os.WriteFile(testFile, []byte("hello world\nline two"), 0644); err != nil {
		t.Fatalf("failed to write test file: %v", err)
	}

	testDir := filepath.Join(tmpDir, "testdir")
	if err := os.Mkdir(testDir, 0755); err != nil {
		t.Fatalf("failed to create test dir: %v", err)
	}

	tests := []struct {
		name     string
		check    scenario.Check
		wantPass bool
	}{
		{
			name:     "file exists",
			check:    scenario.Check{Name: "test", Path: "test.txt", Exists: boolPtr(true)},
			wantPass: true,
		},
		{
			name:     "file does not exist",
			check:    scenario.Check{Name: "test", Path: "nonexistent.txt", Exists: boolPtr(true)},
			wantPass: false,
		},
		{
			name:     "file should not exist and doesn't",
			check:    scenario.Check{Name: "test", Path: "nonexistent.txt", Exists: boolPtr(false)},
			wantPass: true,
		},
		{
			name:     "file should not exist but does",
			check:    scenario.Check{Name: "test", Path: "test.txt", Exists: boolPtr(false)},
			wantPass: false,
		},
		{
			name:     "file content contains",
			check:    scenario.Check{Name: "test", Path: "test.txt", Operator: "contains", Value: "hello"},
			wantPass: true,
		},
		{
			name:     "file content does not contain",
			check:    scenario.Check{Name: "test", Path: "test.txt", Operator: "contains", Value: "goodbye"},
			wantPass: false,
		},
		{
			name:     "file content regex",
			check:    scenario.Check{Name: "test", Path: "test.txt", Operator: "regex", Value: `line \w+`},
			wantPass: true,
		},
		{
			name:     "directory exists",
			check:    scenario.Check{Name: "test", Path: "testdir", Exists: boolPtr(true)},
			wantPass: true,
		},
		{
			name:     "missing path",
			check:    scenario.Check{Name: "test", Path: ""},
			wantPass: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := runFileCheck(tt.check, tmpDir)
			if result.Passed != tt.wantPass {
				t.Errorf("runFileCheck() passed = %v, want %v, msg = %s", result.Passed, tt.wantPass, result.Message)
			}
		})
	}
}

func TestRunDockerfileCheck(t *testing.T) {
	// Create a temp directory for test Dockerfiles
	tmpDir, err := os.MkdirTemp("", "gymctl-dockerfile-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	// Simple single-stage Dockerfile
	singleStage := `FROM alpine:3.18
RUN apk add --no-cache curl
COPY . /app
CMD ["./app"]
`
	if err := os.WriteFile(filepath.Join(tmpDir, "Dockerfile.single"), []byte(singleStage), 0644); err != nil {
		t.Fatalf("failed to write Dockerfile: %v", err)
	}

	// Multi-stage Dockerfile
	multiStage := `FROM golang:1.21 AS builder
WORKDIR /app
COPY . .
RUN go build -o app

FROM alpine:3.18
COPY --from=builder /app/app /app
USER nobody
CMD ["/app"]
`
	if err := os.WriteFile(filepath.Join(tmpDir, "Dockerfile.multi"), []byte(multiStage), 0644); err != nil {
		t.Fatalf("failed to write Dockerfile: %v", err)
	}

	// Dockerfile without USER instruction
	noUser := `FROM alpine:3.18
RUN apk add --no-cache curl
CMD ["sh"]
`
	if err := os.WriteFile(filepath.Join(tmpDir, "Dockerfile.nouser"), []byte(noUser), 0644); err != nil {
		t.Fatalf("failed to write Dockerfile: %v", err)
	}

	tests := []struct {
		name     string
		check    scenario.Check
		wantPass bool
	}{
		{
			name:     "single stage is not multi-stage",
			check:    scenario.Check{Name: "test", Path: "Dockerfile.single", Check: "multiStage", Operator: "equals", Value: "false"},
			wantPass: true,
		},
		{
			name:     "multi stage is multi-stage",
			check:    scenario.Check{Name: "test", Path: "Dockerfile.multi", Check: "multiStage", Operator: "equals", Value: "true"},
			wantPass: true,
		},
		{
			name:     "base image check",
			check:    scenario.Check{Name: "test", Path: "Dockerfile.single", Check: "baseImage", Operator: "contains", Value: "alpine"},
			wantPass: true,
		},
		{
			name:     "base image with tag",
			check:    scenario.Check{Name: "test", Path: "Dockerfile.single", Check: "baseImage", Operator: "equals", Value: "alpine:3.18"},
			wantPass: true,
		},
		{
			name:     "user instruction exists",
			check:    scenario.Check{Name: "test", Path: "Dockerfile.multi", Check: "userInstruction", Operator: "exists"},
			wantPass: true,
		},
		{
			name:     "user instruction missing",
			check:    scenario.Check{Name: "test", Path: "Dockerfile.nouser", Check: "userInstruction", Operator: "exists"},
			wantPass: false,
		},
		{
			name:     "copy from exists in multi-stage",
			check:    scenario.Check{Name: "test", Path: "Dockerfile.multi", Check: "copyFrom", Operator: "equals", Value: "true"},
			wantPass: true,
		},
		{
			name:     "copy from missing in single-stage",
			check:    scenario.Check{Name: "test", Path: "Dockerfile.single", Check: "copyFrom", Operator: "equals", Value: "false"},
			wantPass: true,
		},
		{
			name:     "missing dockerfile path",
			check:    scenario.Check{Name: "test", Path: ""},
			wantPass: false,
		},
		{
			name:     "nonexistent dockerfile",
			check:    scenario.Check{Name: "test", Path: "nonexistent", Check: "multiStage"},
			wantPass: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := runDockerfileCheck(tt.check, tmpDir)
			if result.Passed != tt.wantPass {
				t.Errorf("runDockerfileCheck() passed = %v, want %v, msg = %s", result.Passed, tt.wantPass, result.Message)
			}
		})
	}
}

func TestRunMCQChecks(t *testing.T) {
	tmpDir := t.TempDir()
	labPath := filepath.Join(tmpDir, "lab.md")

	checksFile := &scenario.ChecksFile{
		MCQs: []scenario.MCQCheck{
			{ID: "q1", AnswerHash: scenario.HashMCQAnswer("q1", "B")},
			{ID: "q2", AnswerHash: scenario.HashMCQAnswer("q2", "C")},
			{ID: "q3", AnswerHash: scenario.HashMCQAnswer("q3", "A")},
			{ID: "q4", AnswerHash: scenario.HashMCQAnswer("q4", "A")},
		},
	}

	lab := "" +
		"```mcq id=q1\n" +
		"- [ ] A\n" +
		"- [x] B\n" +
		"- [ ] C\n" +
		"```\n" +
		"```mcq id=q2\n" +
		"- [ ] A\n" +
		"- [ ] B\n" +
		"- [ ] C\n" +
		"```\n" +
		"```mcq id=q3\n" +
		"- [x] A\n" +
		"- [x] B\n" +
		"- [ ] C\n" +
		"```\n" +
		"```mcq id=q4\n" +
		"- [ ] A\n" +
		"- [x] B\n" +
		"- [ ] C\n" +
		"```\n"
	if err := os.WriteFile(labPath, []byte(lab), 0o644); err != nil {
		t.Fatalf("write lab markdown: %v", err)
	}

	results, allPassed, err := RunMCQChecks(checksFile, labPath)
	if err != nil {
		t.Fatalf("RunMCQChecks() error = %v", err)
	}
	if allPassed {
		t.Fatalf("expected allPassed to be false")
	}
	if len(results) != 4 {
		t.Fatalf("expected 4 results, got %d", len(results))
	}

	if !results[0].Passed {
		t.Fatalf("expected q1 to pass: %+v", results[0])
	}
	if results[1].Passed || results[1].Message != "no answer selected" {
		t.Fatalf("expected q2 no answer result, got %+v", results[1])
	}
	if results[2].Passed || results[2].Message != "multiple answers selected" {
		t.Fatalf("expected q3 multiple answers result, got %+v", results[2])
	}
	if results[3].Passed || results[3].Message != "" {
		t.Fatalf("expected q4 incorrect answer result, got %+v", results[3])
	}
}

func TestRunMCQChecksQuestionMissingFromLab(t *testing.T) {
	tmpDir := t.TempDir()
	labPath := filepath.Join(tmpDir, "lab.md")
	if err := os.WriteFile(labPath, []byte("```mcq id=q1\n- [x] A\n```\n"), 0o644); err != nil {
		t.Fatalf("write lab markdown: %v", err)
	}

	results, allPassed, err := RunMCQChecks(&scenario.ChecksFile{
		MCQs: []scenario.MCQCheck{{ID: "q2", AnswerHash: scenario.HashMCQAnswer("q2", "A")}},
	}, labPath)
	if err != nil {
		t.Fatalf("RunMCQChecks() error = %v", err)
	}
	if allPassed {
		t.Fatalf("expected allPassed to be false")
	}
	if len(results) != 1 || results[0].Message != "question not found in lab.md" {
		t.Fatalf("unexpected results: %+v", results)
	}
}

func TestRunCheckDispatch(t *testing.T) {
	tmpDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmpDir, "ready.txt"), []byte("ok"), 0o644); err != nil {
		t.Fatalf("write ready file: %v", err)
	}

	tests := []struct {
		name        string
		exercise    *scenario.Exercise
		check       scenario.Check
		wantPass    bool
		wantMessage string
	}{
		{
			name: "environment agnostic file check runs before environment dispatch",
			exercise: &scenario.Exercise{Spec: scenario.ExerciseSpec{
				Environment: scenario.EnvironmentSpec{Type: "kubernetes"},
			}},
			check:    scenario.Check{Name: "file", Type: "file", Path: "ready.txt", Exists: boolPtr(true)},
			wantPass: true,
		},
		{
			name: "environment agnostic script check runs before environment dispatch",
			exercise: &scenario.Exercise{Spec: scenario.ExerciseSpec{
				Environment: scenario.EnvironmentSpec{Type: "docker"},
			}},
			check:    scenario.Check{Name: "script", Type: "script", Script: "echo ok"},
			wantPass: true,
		},
		{
			name: "missing kubernetes config",
			exercise: &scenario.Exercise{Spec: scenario.ExerciseSpec{
				Environment: scenario.EnvironmentSpec{Type: "kubernetes"},
			}},
			check:       scenario.Check{Name: "jsonpath", Type: "jsonpath"},
			wantMessage: "missing kubernetes config",
		},
		{
			name: "unsupported docker check type",
			exercise: &scenario.Exercise{Spec: scenario.ExerciseSpec{
				Environment: scenario.EnvironmentSpec{Type: "docker"},
			}},
			check:       scenario.Check{Name: "bad", Type: "unknown"},
			wantMessage: "unsupported check type: unknown",
		},
		{
			name: "unsupported local check type",
			exercise: &scenario.Exercise{Spec: scenario.ExerciseSpec{
				Environment: scenario.EnvironmentSpec{Type: "local"},
			}},
			check:       scenario.Check{Name: "local", Type: "exec"},
			wantMessage: "unsupported local-only check type: exec",
		},
		{
			name: "unsupported environment",
			exercise: &scenario.Exercise{Spec: scenario.ExerciseSpec{
				Environment: scenario.EnvironmentSpec{Type: "vm"},
			}},
			check:       scenario.Check{Name: "bad", Type: "unknown"},
			wantMessage: "unsupported environment for checks",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := runCheck(context.Background(), tt.exercise, tmpDir, tt.check)
			if result.Passed != tt.wantPass {
				t.Fatalf("runCheck() passed = %v, want %v, result=%+v", result.Passed, tt.wantPass, result)
			}
			if tt.wantMessage != "" && result.Message != tt.wantMessage {
				t.Fatalf("runCheck() message = %q, want %q", result.Message, tt.wantMessage)
			}
		})
	}
}

func TestRunExerciseChecksAggregatesDispatchResults(t *testing.T) {
	tmpDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmpDir, "ready.txt"), []byte("ok"), 0o644); err != nil {
		t.Fatalf("write ready file: %v", err)
	}

	exercise := &scenario.Exercise{Spec: scenario.ExerciseSpec{
		Environment: scenario.EnvironmentSpec{Type: "docker"},
		Checks: []scenario.Check{
			{Name: "present", Type: "file", Path: "ready.txt", Exists: boolPtr(true)},
			{Name: "missing", Type: "file", Path: "missing.txt", Exists: boolPtr(true)},
		},
	}}

	results, allPassed := RunExerciseChecks(context.Background(), exercise, tmpDir)
	if allPassed {
		t.Fatalf("expected allPassed=false")
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 results, got %d", len(results))
	}
	if !results[0].Passed {
		t.Fatalf("expected first result to pass: %+v", results[0])
	}
	if results[1].Passed {
		t.Fatalf("expected second result to fail: %+v", results[1])
	}
}

func TestRunHTTPCheck(t *testing.T) {
	// Create a test server
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"healthy"}`))
		case "/error":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"internal error"}`))
		case "/headers":
			if r.Header.Get("X-Custom") == "test" {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("ok"))
			} else {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte("missing header"))
			}
		case "/post":
			if r.Method == "POST" {
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write([]byte("created"))
			} else {
				w.WriteHeader(http.StatusMethodNotAllowed)
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	ctx := context.Background()
	status200 := 200
	status201 := 201
	status500 := 500

	tests := []struct {
		name     string
		check    scenario.Check
		wantPass bool
	}{
		{
			name:     "health check success",
			check:    scenario.Check{Name: "test", URL: server.URL + "/health", ExpectStatus: &status200},
			wantPass: true,
		},
		{
			name:     "health check body contains",
			check:    scenario.Check{Name: "test", URL: server.URL + "/health", ExpectBody: &scenario.ExpectBody{Contains: "healthy"}},
			wantPass: true,
		},
		{
			name:     "health check body regex",
			check:    scenario.Check{Name: "test", URL: server.URL + "/health", ExpectBody: &scenario.ExpectBody{Regex: `"status":\s*"healthy"`}},
			wantPass: true,
		},
		{
			name:     "error endpoint status",
			check:    scenario.Check{Name: "test", URL: server.URL + "/error", ExpectStatus: &status500},
			wantPass: true,
		},
		{
			name:     "wrong status code",
			check:    scenario.Check{Name: "test", URL: server.URL + "/health", ExpectStatus: &status500},
			wantPass: false,
		},
		{
			name:     "body not contains",
			check:    scenario.Check{Name: "test", URL: server.URL + "/health", ExpectBody: &scenario.ExpectBody{NotContains: "error"}},
			wantPass: true,
		},
		{
			name:     "body should not contain but does",
			check:    scenario.Check{Name: "test", URL: server.URL + "/error", ExpectBody: &scenario.ExpectBody{NotContains: "error"}},
			wantPass: false,
		},
		{
			name:     "custom headers",
			check:    scenario.Check{Name: "test", URL: server.URL + "/headers", Headers: map[string]string{"X-Custom": "test"}, ExpectStatus: &status200},
			wantPass: true,
		},
		{
			name:     "missing custom header",
			check:    scenario.Check{Name: "test", URL: server.URL + "/headers", ExpectStatus: &status200},
			wantPass: false,
		},
		{
			name:     "POST method",
			check:    scenario.Check{Name: "test", URL: server.URL + "/post", Method: "POST", ExpectStatus: &status201},
			wantPass: true,
		},
		{
			name:     "missing URL",
			check:    scenario.Check{Name: "test", URL: ""},
			wantPass: false,
		},
		{
			name:     "invalid URL",
			check:    scenario.Check{Name: "test", URL: "not-a-url"},
			wantPass: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := runHTTPCheck(ctx, tt.check)
			if result.Passed != tt.wantPass {
				t.Errorf("runHTTPCheck() passed = %v, want %v, msg = %s", result.Passed, tt.wantPass, result.Message)
			}
		})
	}
}

func TestRunScriptCheck(t *testing.T) {
	ctx := context.Background()
	tmpDir, err := os.MkdirTemp("", "gymctl-script-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	exitCode0 := 0
	exitCode1 := 1

	tests := []struct {
		name     string
		check    scenario.Check
		wantPass bool
	}{
		{
			name:     "simple echo",
			check:    scenario.Check{Name: "test", Script: "echo hello"},
			wantPass: true,
		},
		{
			name:     "check output contains",
			check:    scenario.Check{Name: "test", Script: "echo 'hello world'", ExpectOutput: &scenario.ExpectOutput{Contains: "world"}},
			wantPass: true,
		},
		{
			name:     "check output not contains",
			check:    scenario.Check{Name: "test", Script: "echo 'hello world'", ExpectOutput: &scenario.ExpectOutput{NotContains: "foo"}},
			wantPass: true,
		},
		{
			name:     "exit code 0",
			check:    scenario.Check{Name: "test", Script: "exit 0", ExpectExitCode: &exitCode0},
			wantPass: true,
		},
		{
			name:     "exit code 1 expected",
			check:    scenario.Check{Name: "test", Script: "exit 1", ExpectExitCode: &exitCode1},
			wantPass: true,
		},
		{
			name:     "exit code mismatch",
			check:    scenario.Check{Name: "test", Script: "exit 1", ExpectExitCode: &exitCode0},
			wantPass: false,
		},
		{
			name:     "script failure without expectExitCode",
			check:    scenario.Check{Name: "test", Script: "exit 1"},
			wantPass: false,
		},
		{
			name:     "missing script",
			check:    scenario.Check{Name: "test", Script: ""},
			wantPass: false,
		},
		{
			name:     "command with pipe",
			check:    scenario.Check{Name: "test", Script: "echo -e 'line1\nline2\nline3' | wc -l", ExpectOutput: &scenario.ExpectOutput{Contains: "3"}},
			wantPass: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := runScriptCheck(ctx, tt.check, tmpDir)
			if result.Passed != tt.wantPass {
				t.Errorf("runScriptCheck() passed = %v, want %v, msg = %s", result.Passed, tt.wantPass, result.Message)
			}
		})
	}
}

// Helper function
func boolPtr(b bool) *bool {
	return &b
}

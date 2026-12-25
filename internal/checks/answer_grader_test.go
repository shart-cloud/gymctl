package checks

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"gymctl/internal/scenario"
)

// graderScript accepts the value stored under "want" in the answer key. It
// records what it was given so a test can inspect the contract.
const graderScript = `#!/bin/sh
{
  printf 'value=%s\n' "$GYM_ANSWER_VALUE"
  printf 'field=%s\n' "$GYM_ANSWER_FIELD"
  printf 'workdir=%s\n' "$GYM_WORKDIR"
  printf 'artifacts=%s\n' "$GYM_ARTIFACTS"
  printf 'key=%s\n' "$GYM_ANSWER_KEY"
  printf 'pack=%s\n' "$PACK_DIR"
  printf 'task=%s\n' "$TASK_DIR"
  printf 'cwd=%s\n' "$PWD"
  printf 'arg=%s\n' "$1"
} > "$GYM_WORKDIR/seen.txt"
case "$GYM_ANSWER_VALUE" in
  crash) echo "internal detail" >&2; exit 3 ;;
  notool) echo "tcpdump is not installed"; exit 3 ;;
  slow) sleep 5 ;;
esac
want=$(sed -n 's/.*"want": *"\([^"]*\)".*/\1/p' "$GYM_ANSWER_KEY")
if [ "$GYM_ANSWER_VALUE" = "$want" ]; then
  echo "selects exactly the right packets"
  exit 0
fi
echo "the filter selects the wrong packets"
echo "second line is never shown"
exit 1
`

type graderFixture struct {
	paths Paths
	field scenario.AnswerField
}

func newGraderFixture(t *testing.T) graderFixture {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the grader is a POSIX shell script")
	}
	root := t.TempDir()
	task := filepath.Join(root, "tasks", "track", "drill")
	work := filepath.Join(root, "work")
	for _, dir := range []string{task, filepath.Join(work, "artifacts")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	key := filepath.Join(root, "key.json")
	for path, data := range map[string]string{
		filepath.Join(task, "grade.sh"): graderScript,
		key:                             `{"want": "tcp[13] = 2"}`,
	} {
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// A key left over from another exercise must not reach the grader.
	t.Setenv("GYM_ANSWER_KEY", "/stale/key.json")
	return graderFixture{
		paths: Paths{TaskDir: task, Workspace: work, AnswerKey: key},
		field: scenario.AnswerField{
			Key: "syn_filter", Prompt: "BPF filter", Type: "string",
			Grader: &scenario.AnswerGrader{Command: []string{"sh", "${TASK_DIR}/grade.sh", "${GYM_ARTIFACTS}/capture.pcap"}},
		},
	}
}

func (f graderFixture) seen(t *testing.T) map[string]string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.paths.Workspace, "seen.txt"))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for line := range strings.SplitSeq(string(data), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			out[k] = v
		}
	}
	return out
}

func TestFieldGraderContract(t *testing.T) {
	f := newGraderFixture(t)
	res := GradeTypedAnswer(t.Context(), f.field, "  tcp[13] = 2 ", nil, f.paths)
	if !res.Passed || res.Ungraded || res.Message != "selects exactly the right packets" || res.SubmittedField != "syn_filter" {
		t.Fatalf("correct value: %+v", res)
	}
	seen := f.seen(t)
	want := map[string]string{
		"value":     "tcp[13] = 2",
		"field":     "syn_filter",
		"workdir":   f.paths.Workspace,
		"artifacts": filepath.Join(f.paths.Workspace, "artifacts"),
		"key":       f.paths.AnswerKey,
		"pack":      filepath.Dir(filepath.Dir(filepath.Dir(f.paths.TaskDir))),
		"task":      f.paths.TaskDir,
		"cwd":       f.paths.TaskDir,
		"arg":       filepath.Join(f.paths.Workspace, "artifacts", "capture.pcap"),
	}
	for k, v := range want {
		if seen[k] != v {
			t.Errorf("%s = %q, want %q", k, seen[k], v)
		}
	}

	res = GradeTypedAnswer(t.Context(), f.field, "tcp[13] & 2 != 0", nil, f.paths)
	if res.Passed || res.Ungraded || res.Message != "the filter selects the wrong packets" {
		t.Fatalf("wrong value: %+v", res)
	}
	if strings.Contains(res.Message, "grade.sh") || !strings.Contains(res.Detail, "grade.sh") {
		t.Fatalf("the command belongs in Detail only: %+v", res)
	}
}

func TestFieldGraderFailuresAreNotWrongAnswers(t *testing.T) {
	f := newGraderFixture(t)
	res := GradeTypedAnswer(t.Context(), f.field, "crash", nil, f.paths)
	if res.Passed || !res.Ungraded || !strings.Contains(res.Message, "status 3") || strings.Contains(res.Message, "internal detail") {
		t.Fatalf("crashed grader: %+v", res)
	}
	// The stderr summary is kept for the terminal, apart from the reason.
	if res.Stderr != "internal detail" {
		t.Fatalf("stderr summary = %q, want the grader's last stderr line", res.Stderr)
	}

	res = GradeTypedAnswer(t.Context(), f.field, "notool", nil, f.paths)
	if res.Passed || !res.Ungraded || res.Message != "could not grade syn_filter: tcpdump is not installed" {
		t.Fatalf("grader that explains itself: %+v", res)
	}

	slow := f.field
	slow.Grader = &scenario.AnswerGrader{Command: f.field.Grader.Command, Timeout: "200ms"}
	res = GradeTypedAnswer(t.Context(), slow, "slow", nil, f.paths)
	if res.Passed || !res.Ungraded || !strings.Contains(res.Message, "did not finish within 200ms") {
		t.Fatalf("slow grader: %+v", res)
	}

	missing := f.field
	missing.Grader = &scenario.AnswerGrader{Command: []string{"gymctl-no-such-grader"}}
	res = GradeTypedAnswer(t.Context(), missing, "x", nil, f.paths)
	if res.Passed || !res.Ungraded || !strings.Contains(res.Message, "could not start") {
		t.Fatalf("missing grader: %+v", res)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if res = GradeTypedAnswer(ctx, f.field, "x", nil, f.paths); res.Passed || !res.Ungraded {
		t.Fatalf("cancelled: %+v", res)
	}

	// A blank answer is unanswered, and the grader is not run for it.
	_ = os.Remove(filepath.Join(f.paths.Workspace, "seen.txt"))
	res = GradeTypedAnswer(t.Context(), f.field, "   ", nil, f.paths)
	if res.Passed || res.SubmittedField != "" || !strings.Contains(res.Message, "missing key") {
		t.Fatalf("blank: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(f.paths.Workspace, "seen.txt")); !os.IsNotExist(err) {
		t.Fatal("the grader ran for a blank answer")
	}
	if res = GradeTypedAnswer(t.Context(), f.field, "a\x00b", nil, f.paths); res.Passed || res.Ungraded {
		t.Fatalf("NUL byte: %+v", res)
	}
}

func TestFieldGraderAnswerCannotInject(t *testing.T) {
	f := newGraderFixture(t)
	marker := filepath.Join(f.paths.Workspace, "pwned")
	attacks := []string{
		`'; touch "` + marker + `"; echo '`,
		`$(touch ` + marker + `)`,
		"`touch " + marker + "`",
		`x" ; touch ` + marker + ` ; "`,
		`${GYM_ANSWER_KEY}`,
		`${TASK_DIR}/grade.sh`,
		`-r /etc/passwd`,
		`tcp[13] = 2 || true`,
	}
	for _, attack := range attacks {
		res := GradeTypedAnswer(t.Context(), f.field, attack, nil, f.paths)
		if res.Passed || res.Ungraded {
			t.Errorf("%q: %+v", attack, res)
		}
		seen := f.seen(t)
		if seen["value"] != attack {
			t.Errorf("value arrived as %q, want %q verbatim", seen["value"], attack)
		}
		if !strings.HasSuffix(seen["arg"], "capture.pcap") {
			t.Errorf("%q changed the command line: %q", attack, seen["arg"])
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("%q was executed", attack)
		}
	}
	// The same holds when the author's command is itself a shell script. The
	// value is not substituted into it, even written as a ${...} template.
	templated := f.field
	templated.Grader = &scenario.AnswerGrader{Command: []string{"sh", "-c", `printf '%s' "${GYM_ANSWER_VALUE}" > "$GYM_WORKDIR/echo.txt"`}}
	if res := GradeTypedAnswer(t.Context(), templated, attacks[0], nil, f.paths); !res.Passed {
		t.Fatalf("templated grader: %+v", res)
	}
	if got, _ := os.ReadFile(filepath.Join(f.paths.Workspace, "echo.txt")); string(got) != attacks[0] {
		t.Fatalf("value = %q", got)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("the answer was substituted into the command line")
	}
	shell := f.field
	shell.Grader = &scenario.AnswerGrader{Command: []string{"sh", "-c", `test "$GYM_ANSWER_VALUE" = ok`}}
	for _, attack := range attacks {
		if res := GradeTypedAnswer(t.Context(), shell, attack, nil, f.paths); res.Passed || res.Ungraded {
			t.Errorf("shell grader passed %q", attack)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("%q was executed by a shell grader", attack)
		}
	}
	if res := GradeTypedAnswer(t.Context(), shell, "ok", nil, f.paths); !res.Passed {
		t.Fatalf("shell grader: %+v", res)
	}
}

func TestFieldGraderKeyHeldInMemory(t *testing.T) {
	f := newGraderFixture(t)
	f.paths.AnswerKey = ""
	key := map[string]any{"want": "udp"}
	if res := GradeTypedAnswer(t.Context(), f.field, "udp", key, f.paths); !res.Passed {
		t.Fatalf("in-memory key: %+v", res)
	}
	staged := f.seen(t)["key"]
	if staged == "" || staged == "/stale/key.json" {
		t.Fatalf("key path given to the grader: %q", staged)
	}
	if _, err := os.Stat(staged); !os.IsNotExist(err) {
		t.Fatal("the staged answer key was left behind")
	}
	// Without any key the variable is absent, not inherited.
	if res := GradeTypedAnswer(t.Context(), f.field, "udp", nil, f.paths); res.Passed {
		t.Fatalf("no key: %+v", res)
	}
	if got := f.seen(t)["key"]; got != "" {
		t.Fatalf("inherited GYM_ANSWER_KEY=%q", got)
	}
}

func TestRunAnswerChecksGradesFieldsOneByOne(t *testing.T) {
	f := newGraderFixture(t)
	count := scenario.AnswerField{Key: "syn_count", Type: "int", Expect: &scenario.AnswerExpect{Value: 7}}
	ex := &scenario.Exercise{}
	ex.Spec.Answers = &scenario.AnswerSpec{Fields: []scenario.AnswerField{f.field, count}}
	// A right count beside a wrong filter: the filter field itself fails.
	if err := os.WriteFile(filepath.Join(f.paths.Workspace, "answer.txt"), []byte("syn_filter=tcp\nsyn_count=7\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	results, all := RunAnswerChecksIn(t.Context(), ex, f.paths)
	if all || len(results) != 2 || results[0].Passed || !results[1].Passed {
		t.Fatalf("results: %+v", results)
	}
	if results[0].Message != "the filter selects the wrong packets" || results[0].Name != "syn_filter (BPF filter)" {
		t.Fatalf("filter result: %+v", results[0])
	}
	if err := os.WriteFile(filepath.Join(f.paths.Workspace, "answer.txt"), []byte("syn_filter=tcp[13] = 2\nsyn_count=7\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if results, all = RunAnswerChecksIn(t.Context(), ex, f.paths); !all {
		t.Fatalf("results: %+v", results)
	}
	// CheckTypedAnswer has no task to run a grader in and must not pass.
	if CheckTypedAnswer(f.field, "tcp[13] = 2", nil) {
		t.Fatal("a graded field passed without its grader")
	}
}

func TestVerifyFieldGrader(t *testing.T) {
	f := newGraderFixture(t)
	if err := VerifyAnswerField(f.field, nil, true); err != nil {
		t.Fatal(err)
	}
	if err := VerifyFieldGrader(f.field, f.paths.TaskDir, ""); err != nil {
		t.Fatal(err)
	}
	if err := VerifyFieldGrader(scenario.AnswerField{Key: "plain"}, f.paths.TaskDir, ""); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		grader  scenario.AnswerGrader
		wantErr string
	}{
		{"missing script", scenario.AnswerGrader{Command: []string{"sh", "${TASK_DIR}/gone.sh"}}, "missing file"},
		{"missing pack file", scenario.AnswerGrader{Command: []string{"sh", "${PACK_DIR}/scenario-gen/gone.py"}}, "missing file"},
		{"missing program", scenario.AnswerGrader{Command: []string{"gymctl-no-such-grader"}}, "not on PATH"},
		{"missing relative program", scenario.AnswerGrader{Command: []string{"./gone.sh"}}, "missing file"},
		{"empty", scenario.AnswerGrader{}, "needs a program"},
		{"bad timeout", scenario.AnswerGrader{Command: []string{"sh"}, Timeout: "soon"}, "not a positive duration"},
		{"long timeout", scenario.AnswerGrader{Command: []string{"sh"}, Timeout: "1h"}, "longer than"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			field := f.field
			field.Grader = &tt.grader
			err := VerifyFieldGrader(field, f.paths.TaskDir, "")
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want %q", err, tt.wantErr)
			}
		})
	}
	both := f.field
	both.Expect = &scenario.AnswerExpect{Value: "tcp"}
	if err := VerifyAnswerField(both, nil, true); err == nil {
		t.Fatal("expect and grader together verified")
	}
}

func TestScriptCheckReasonLeavesOutTheCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("script checks need bash")
	}
	dir := t.TempDir()
	check := scenario.Check{Name: "rule fires", Type: "script", Script: "echo 'custom.rules: no alert on the attack capture'; echo more; exit 1"}
	res := runScriptCheck(t.Context(), check, dir)
	if res.Passed || res.Message != "custom.rules: no alert on the attack capture" {
		t.Fatalf("reason: %+v", res)
	}
	if !strings.Contains(res.Detail, "bash -c") || !strings.Contains(res.Detail, "more") {
		t.Fatalf("detail: %q", res.Detail)
	}
	silent := runScriptCheck(t.Context(), scenario.Check{Name: "quiet", Type: "script", Script: "exit 4"}, dir)
	if silent.Passed || silent.Message != "check script exited with status 4" {
		t.Fatalf("silent failure: %+v", silent)
	}
	if ok := runScriptCheck(t.Context(), scenario.Check{Name: "ok", Type: "script", Script: "true"}, dir); !ok.Passed || ok.Detail != "" {
		t.Fatalf("pass: %+v", ok)
	}
}

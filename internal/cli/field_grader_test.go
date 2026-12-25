package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"gymctl/internal/focus"
)

// fakeFilterGrader stands in for a pack's filter grader: it accepts any filter
// that names the port in the answer key, however it is written.
const fakeFilterGrader = `#!/bin/sh
port=$(sed -n 's/.*"port": *\([0-9]*\).*/\1/p' "$GYM_ANSWER_KEY")
test -f "$GYM_ARTIFACTS/capture.pcap" || { echo "capture missing"; exit 2; }
case "$GYM_ANSWER_VALUE" in
  broken) exit 7 ;;
  *.*) echo "$GYM_ANSWER_FIELD: that is display-filter syntax; write a BPF filter"; exit 1 ;;
  "port $port"|"tcp port $port") echo "$GYM_ANSWER_FIELD: selects exactly the right packets"; exit 0 ;;
esac
echo "$GYM_ANSWER_FIELD: the filter selects the wrong packets"
exit 1
`

// newFilterPack writes one command-generated exercise whose filter answer is
// graded by a command, beside a count that a wrong filter can also produce.
func newFilterPack(t *testing.T) (*practiceHarness, string) {
	t.Helper()
	h, root := newPacketPack(t)
	spec := fmt.Sprintf(packetTaskHeader, "pkt-filter", 3, "bpf", true, `      - key: port_filter
        skill: bpf-primitives
        buildsOn: tshark-fields
        focusCue: Which primitive names a port?
        prompt: BPF filter for the service port
        type: string
        grader:
          command: [sh, "${TASK_DIR}/grade.sh"]
          timeout: 20s
      - key: port_count
        prompt: Packets selected
        type: int
        expect: {value: 3}
`)
	dir := filepath.Join(root, "pkt-filter")
	writeGymFile(t, filepath.Join(dir, "task.yaml"), spec)
	writeGymFile(t, filepath.Join(dir, "gen.sh"), fakeCaptureGenerator)
	writeGymFile(t, filepath.Join(dir, "grade.sh"), fakeFilterGrader)
	writeGymFile(t, filepath.Join(dir, "artifacts", "capture.pcap"), "\xd4\xc3\xb2\xa1\x00\xffstatic\n")
	writeGymFile(t, filepath.Join(dir, "artifacts", "capture.answer-key.json"), `{"port": 80, "ttl": 64, "mss": 1460, "flag": false}`)
	unsetEnv(t, "ANSWER_PORT_FILTER")
	unsetEnv(t, "ANSWER_PORT_COUNT")
	return h, root
}

func TestGradeRunsFieldGrader(t *testing.T) {
	h, root := newFilterPack(t)
	const name = "pkt-filter"
	if out, err := h.run(newStartCmd(), name); err != nil {
		t.Fatalf("start: %v\n%s", err, out)
	}
	workDir, err := resolveWorkDir(name)
	if err != nil {
		t.Fatal(err)
	}
	port := strconv.Itoa(captureSeed(t, workDir))
	grade := func(filter string) (string, error) {
		t.Helper()
		t.Setenv("ANSWER_PORT_FILTER", filter)
		t.Setenv("ANSWER_PORT_COUNT", "3")
		return h.run(newGradeCmd(), name)
	}

	// The count is right; the filter is not, and its own line says why.
	out, err := grade("tcp")
	if err == nil || !strings.Contains(out, "port_filter (BPF filter for the service port)") || !strings.Contains(out, "port_filter (BPF filter for the service port) - the filter selects the wrong packets") {
		t.Fatalf("wrong filter: %v\n%s", err, out)
	}
	if strings.Contains(out, "grade.sh") || strings.Contains(out, port) {
		t.Fatalf("command line or key value in the reason:\n%s", out)
	}
	if out, err = grade("tcp.port == " + port); err == nil || !strings.Contains(out, "display-filter syntax") {
		t.Fatalf("wrong language: %v\n%s", err, out)
	}
	marker := filepath.Join(workDir, "pwned")
	if out, err = grade(`port ` + port + `"; touch ` + marker + `; echo "`); err == nil {
		t.Fatalf("injection passed:\n%s", out)
	}
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatal("the answer was executed")
	}
	// A grader that cannot run is not a wrong answer.
	fails := len(checkFailEvents(t, h.gymDir))
	if out, err = grade("broken"); err == nil || !strings.Contains(out, "could not grade port_filter") {
		t.Fatalf("broken grader: %v\n%s", err, out)
	}
	if b, loadErr := focus.Load(h.progress); loadErr != nil || b.For(name).Fields["port_filter"].Misses != 3 {
		t.Fatalf("focus evidence after an ungraded answer: %+v %v", b.For(name).Fields["port_filter"], loadErr)
	}
	if !strings.Contains(out, "not recorded as a failed attempt") || strings.Contains(out, "NOT YET") {
		t.Fatalf("an ungraded answer was reported as a failure:\n%s", out)
	}
	if got := len(checkFailEvents(t, h.gymDir)); got != fails {
		t.Fatalf("check failures = %d, want %d: could-not-grade is not a learner failure", got, fails)
	}

	for _, filter := range []string{"port " + port, "tcp port " + port} {
		if out, err = grade(filter); err != nil {
			t.Fatalf("%q: %v\n%s", filter, err, out)
		}
	}

	// With --verbose the command is shown beneath the reason.
	unsetEnv(t, "ANSWER_PORT_FILTER")
	writeGymFile(t, filepath.Join(workDir, "answer.txt"), "port_filter=udp\nport_count=3\n")
	check := newCheckCmd()
	if err := check.Flags().Set("verbose", "true"); err != nil {
		t.Fatal(err)
	}
	if out, err = h.run(check, name); err == nil || !strings.Contains(out, "the filter selects the wrong packets") || !strings.Contains(out, filepath.Join(root, name, "grade.sh")) {
		t.Fatalf("verbose: %v\n%s", err, out)
	}
}

func TestCheckShowsScriptReasonWithoutCommand(t *testing.T) {
	h := newPracticeHarness(t)
	dir := filepath.Join(tasksDir, "write-rule")
	spec := strings.Replace(failingScriptTaskYAML, `script: "false"`, `script: "echo 'local.rules: no alert on the attack capture'; exit 1"`, 1)
	writeGymFile(t, filepath.Join(dir, "task.yaml"), spec)
	workDir, err := resolveWorkDir("write-rule")
	if err != nil {
		t.Fatal(err)
	}
	writeGymFile(t, filepath.Join(workDir, "local.rules"), "alert tcp any any -> any any (sid:1;)\n")

	out, err := h.run(newCheckCmd(), "write-rule")
	if err == nil || !strings.Contains(out, "rule fires - local.rules: no alert on the attack capture") || strings.Contains(out, "bash -c") {
		t.Fatalf("plain check: %v\n%s", err, out)
	}
	check := newCheckCmd()
	if err := check.Flags().Set("verbose", "true"); err != nil {
		t.Fatal(err)
	}
	if out, err = h.run(check, "write-rule"); err == nil || !strings.Contains(out, "bash -c") {
		t.Fatalf("verbose check: %v\n%s", err, out)
	}
}

func TestFocusGradesFilterWithFieldGrader(t *testing.T) {
	h, _ := newFilterPack(t)
	const name = "pkt-filter"
	out, err := h.run(newFocusCmd(), name, "--status")
	if err != nil || !strings.Contains(out, "port_filter") || strings.Contains(out, "port_count") {
		t.Fatalf("eligible fields: %v %s", err, out)
	}
	rep := startPacketRep(t, h, name, "--field", "port_filter")
	port := strconv.Itoa(captureSeed(t, rep.Workspace))
	check := func(value string) (string, error) {
		t.Helper()
		writeGymFile(t, filepath.Join(rep.Workspace, "answer.txt"), value)
		return h.run(newFocusCmd(), name, "--check")
	}
	evidence := func() focus.Evidence {
		t.Helper()
		b, err := focus.Load(h.progress)
		if err != nil {
			t.Fatal(err)
		}
		if e := b.For(name).Fields["port_filter"]; e != nil {
			return *e
		}
		return focus.Evidence{}
	}

	// A grader that cannot run leaves the repetition as it was.
	if out, err = check("broken"); err == nil || !strings.Contains(err.Error(), "could not grade port_filter") || !strings.Contains(err.Error(), "not counted") {
		t.Fatalf("broken grader: %v %s", err, out)
	}
	if b, _ := focus.Load(h.progress); b.For(name).Active == nil || b.For(name).Active.Retries != 0 {
		t.Fatalf("an ungraded answer was counted: %+v", b.For(name).Active)
	}

	out, err = check("tcp.port == " + port)
	if err == nil || !strings.Contains(out, "display-filter syntax") || !strings.Contains(out, "Which primitive names a port?") {
		t.Fatalf("wrong language: %v %s", err, out)
	}
	if out, err = check("tcp"); err == nil || !strings.Contains(out, "the filter selects the wrong packets") {
		t.Fatalf("wrong filter: %v %s", err, out)
	}
	if strings.Contains(out, port) || strings.Contains(out, "grade.sh") {
		t.Fatalf("private details in %s", out)
	}
	if out, err = check("tcp port " + port); err != nil || !strings.Contains(out, "Corrected") || !strings.Contains(out, "selects exactly the right packets") {
		t.Fatalf("equivalent filter: %v %s", err, out)
	}
	if e := evidence(); e.Corrections != 1 {
		t.Fatalf("evidence: %+v", e)
	}

	rep = startPacketRep(t, h, name, "--field", "port_filter")
	if out, err = check("port " + strconv.Itoa(captureSeed(t, rep.Workspace))); err != nil || !strings.Contains(out, "Correct on the first try") {
		t.Fatalf("first try: %v %s", err, out)
	}
	if e := evidence(); e.FirstTry != 1 || e.Stage != "scheduled" {
		t.Fatalf("evidence: %+v", e)
	}
}

func TestFocusFieldGraderOnStaticFallback(t *testing.T) {
	h, root := newFilterPack(t)
	writeGymFile(t, filepath.Join(root, "pkt-filter", "broken"), "")
	rep := startPacketRep(t, h, "pkt-filter", "--field", "port_filter")
	if !rep.Static {
		t.Fatalf("expected the static fallback: %+v", rep)
	}
	writeGymFile(t, filepath.Join(rep.Workspace, "answer.txt"), "port 80")
	if out, err := h.run(newFocusCmd(), "pkt-filter", "--check"); err != nil || !strings.Contains(out, "Correct on the first try") {
		t.Fatalf("static key: %v %s", err, out)
	}
}

func TestAuthorVerifyFieldGrader(t *testing.T) {
	_, root := newFilterPack(t)
	report, err := verifyExercises(t.Context(), root)
	if err != nil || report.Failed != 0 {
		t.Fatalf("valid grader: %v %+v", err, report)
	}
	if err := os.Remove(filepath.Join(root, "pkt-filter", "grade.sh")); err != nil {
		t.Fatal(err)
	}
	report, err = verifyExercises(t.Context(), root)
	if err != nil || report.Failed != 1 {
		t.Fatalf("missing grader script: %v %+v", err, report)
	}
	for _, v := range report.Exercises {
		if v.Name == "pkt-filter" && (!strings.Contains(strings.Join(v.Issues, "\n"), "port_filter: grader.command names a missing file") || !v.NeedsRuntime) {
			t.Fatalf("issues: %+v", v)
		}
	}
	bad := fmt.Sprintf(packetTaskHeader, "pkt-bad", 4, "bpf", false, `      - key: port_filter
        prompt: BPF filter
        type: int
        grader:
          command: [sh, "${TASK_DIR}/gen.sh"]
`)
	writeGymFile(t, filepath.Join(root, "pkt-bad", "task.yaml"), bad)
	report, err = verifyExercises(t.Context(), filepath.Join(root, "pkt-bad"))
	if err != nil || report.Failed != 1 || !strings.Contains(strings.Join(report.Exercises[0].Issues, "\n"), "grader only applies to text fields") {
		t.Fatalf("grader on an int field: %v %+v", err, report)
	}
}

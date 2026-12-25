package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"gymctl/internal/focus"
	"gymctl/internal/learner"
)

// fakeCaptureGenerator stands in for a pack's capture generator: it writes a
// binary artifact and an answer key derived from the seed, or fails when the
// task directory holds a file named broken.
const fakeCaptureGenerator = `#!/bin/sh
set -eu
if [ -e "$TASK_DIR/broken" ]; then
  echo "scapy missing" >&2
  exit 3
fi
printf '\324\303\262\241\000\377seed=%s\n' "$GYM_SEED" > "$GYM_GEN_OUT/capture.pcap"
printf '{"port": %s, "ttl": %s, "mss": %s, "flag": true}\n' "$GYM_SEED" "$((GYM_SEED % 255))" "$((GYM_SEED % 1400))" > "$GYM_GEN_OUT/capture.answer-key.json"
`

const packetTaskHeader = `apiVersion: gym.jerry.io/v1
kind: Exercise
metadata:
  name: %[1]s
  title: %[1]s
  track: zz-packets
  order: %[2]d
spec:
  difficulty: beginner
  estimatedTime: 10m
  points: 10
  tags: [%[3]s]
  description: test exercise
  environment:
    type: local
  generator:
    command: [sh, "${TASK_DIR}/gen.sh"]
    answerKey: capture.answer-key.json
    fallbackStatic: %[4]t
  answers:
    file: answer.txt
    format: kv
    fields:
%[5]s  hints:
    - cost: 0
      content: hint
`

// newPacketPack writes two command-generated exercises. pkt-decode sorts
// first and builds on a skill that only pkt-fields teaches.
func newPacketPack(t *testing.T) (*practiceHarness, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake generator is a POSIX shell script")
	}
	h := newPracticeHarness(t)
	root := t.TempDir()
	decode := fmt.Sprintf(packetTaskHeader, "pkt-decode", 1, "headers, hex", true, `      - key: ttl
        skill: header-ip
        buildsOn: tshark-fields
        prompt: IPv4 TTL
        type: int
        expect: {fromKey: ".ttl"}
      - key: mss
        skill: header-tcp
        buildsOn: ttl
        prompt: TCP MSS
        type: int
        expect: {fromKey: ".mss"}
`)
	fields := fmt.Sprintf(packetTaskHeader, "pkt-fields", 2, "tcpdump, pcap", false, `      - key: port
        skill: tshark-fields
        focusCue: Which field prints the port?
        prompt: Destination port
        type: int
        expect: {fromKey: ".port"}
      - key: unlabelled
        prompt: Not offered for focused practice
        type: int
        expect: {fromKey: ".ttl"}
      - key: flag
        skill: tshark-fields
        prompt: Is the flag set?
        type: choice
        choices:
          - {key: A, text: "Yes", value: "yes"}
          - {key: B, text: "No", value: "no"}
        expect: {fromKey: 'if .flag then "yes" else "no" end'}
`)
	for name, spec := range map[string]string{"pkt-decode": decode, "pkt-fields": fields} {
		writeGymFile(t, filepath.Join(root, name, "task.yaml"), spec)
		writeGymFile(t, filepath.Join(root, name, "gen.sh"), fakeCaptureGenerator)
	}
	// Bundled artifacts for the static fallback.
	writeGymFile(t, filepath.Join(root, "pkt-decode", "artifacts", "capture.pcap"), "\xd4\xc3\xb2\xa1\x00\xffstatic\n")
	writeGymFile(t, filepath.Join(root, "pkt-decode", "artifacts", "capture.answer-key.json"), `{"port": 80, "ttl": 64, "mss": 1460, "flag": false}`)
	tasksDir = root
	return h, root
}

// captureSeed reads the seed the fake generator embedded after its binary header.
func captureSeed(t *testing.T, workspace string) int {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(workspace, "artifacts", "capture.pcap"))
	if err != nil {
		t.Fatal(err)
	}
	header := []byte{0xd4, 0xc3, 0xb2, 0xa1, 0x00, 0xff}
	if !bytes.HasPrefix(data, header) {
		t.Fatalf("binary artifact was altered: %q", data)
	}
	seed, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(string(data[len(header):]), "seed=")))
	if err != nil {
		t.Fatalf("no seed in %q", data)
	}
	return seed
}

func startPacketRep(t *testing.T, h *practiceHarness, args ...string) focusResult {
	t.Helper()
	outputFormat = "json"
	defer func() { outputFormat = "table" }()
	out, err := h.run(newFocusCmd(), args...)
	if err != nil {
		t.Fatalf("%v: %v %s", args, err, out)
	}
	var r focusResult
	if err := json.Unmarshal([]byte(out), &r); err != nil || r.Workspace == "" {
		t.Fatalf("%v: %v %s", args, err, out)
	}
	if strings.Contains(out, "seed") || strings.Contains(out, "answer-key") {
		t.Fatalf("private details in %s", out)
	}
	return r
}

func TestFocusCommandGenerator(t *testing.T) {
	h, _ := newPacketPack(t)
	const name = "pkt-fields"
	out, err := h.run(newFocusCmd(), name, "--status")
	if err != nil || !strings.Contains(out, "port, flag") || strings.Contains(out, "unlabelled") {
		t.Fatalf("eligible fields: %v %s", err, out)
	}
	first := startPacketRep(t, h, name, "--field", "port")
	if again := startPacketRep(t, h, name); again.Workspace != first.Workspace {
		t.Fatal("resuming generated new data")
	}
	seed := captureSeed(t, first.Workspace)
	var visible []string
	_ = filepath.WalkDir(first.Workspace, func(path string, d os.DirEntry, _ error) error {
		if !d.IsDir() {
			visible = append(visible, d.Name())
		}
		return nil
	})
	if strings.Join(visible, ",") != "answer.txt,capture.pcap" {
		t.Fatalf("workspace files: %v", visible)
	}
	private := focusPrivateDir(h.gymDir, first.Workspace)
	if _, err := os.Stat(filepath.Join(private, privateKeyFilename)); err != nil {
		t.Fatalf("private key: %v", err)
	}
	if _, err := os.Stat(filepath.Join(h.gymDir, "state", name)); !os.IsNotExist(err) {
		t.Fatal("a repetition replaced the full exercise's attempt state")
	}

	check := func(workspace, value string) (string, error) {
		t.Helper()
		writeGymFile(t, filepath.Join(workspace, "answer.txt"), value)
		return h.run(newFocusCmd(), name, "--check")
	}
	if out, err := check(first.Workspace, "1"); err == nil || !strings.Contains(out, "Which field prints the port?") {
		t.Fatalf("miss: %v %s", err, out)
	}
	if out, err := check(first.Workspace, strconv.Itoa(seed)); err != nil || !strings.Contains(out, "Corrected") {
		t.Fatalf("correction: %v %s", err, out)
	}
	if _, err := os.Stat(private); !os.IsNotExist(err) {
		t.Fatal("answer key kept after the repetition closed")
	}

	fresh := startPacketRep(t, h, name, "--field", "port")
	if fresh.Workspace == first.Workspace || captureSeed(t, fresh.Workspace) == seed {
		t.Fatal("a new repetition reused old data")
	}
	if out, err := check(fresh.Workspace, strconv.Itoa(captureSeed(t, fresh.Workspace))); err != nil || !strings.Contains(out, "Review after") {
		t.Fatalf("first try: %v %s", err, out)
	}

	choice := startPacketRep(t, h, name, "--field", "flag")
	if !strings.Contains(choice.Prompt, "A) Yes") {
		t.Fatalf("choice prompt: %s", choice.Prompt)
	}
	// Grading uses the stored key, so editing it is noticed rather than trusted.
	key := filepath.Join(focusPrivateDir(h.gymDir, choice.Workspace), privateKeyFilename)
	original, err := os.ReadFile(key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(key, []byte(`{"flag": false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := check(choice.Workspace, "B"); err == nil || !strings.Contains(err.Error(), "exercise changed") {
		t.Fatalf("tampered key: %v %s", err, out)
	}
	if err := os.WriteFile(key, original, 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := check(choice.Workspace, "a"); err != nil || !strings.Contains(out, "Correct on the first try") {
		t.Fatalf("choice: %v %s", err, out)
	}

	abandoned := startPacketRep(t, h, name, "--field", "port")
	if out, err := h.run(newFocusCmd(), name, "--discard"); err != nil {
		t.Fatalf("discard: %v %s", err, out)
	}
	if _, err := os.Stat(focusPrivateDir(h.gymDir, abandoned.Workspace)); !os.IsNotExist(err) {
		t.Fatal("answer key kept after discard")
	}
	b, err := focus.Load(h.progress)
	if err != nil {
		t.Fatal(err)
	}
	if e := b.For(name).Fields["port"]; e.Corrections != 1 || e.FirstTry != 1 || e.Stage != "scheduled" {
		t.Fatalf("port evidence: %+v", e)
	}
	if _, err := os.Stat(h.progress); !os.IsNotExist(err) {
		t.Fatal("repetitions changed exercise progress")
	}
}

func TestFocusStaticFallback(t *testing.T) {
	h, root := newPacketPack(t)
	for _, name := range []string{"pkt-decode", "pkt-fields"} {
		writeGymFile(t, filepath.Join(root, name, "broken"), "")
	}
	// Without bundled artifacts there is nothing honest to practise on.
	if out, err := h.run(newFocusCmd(), "pkt-fields", "--field", "port"); err == nil || !strings.Contains(err.Error(), "scapy missing") {
		t.Fatalf("no fallback: %v %s", err, out)
	}
	for i, want := range []string{"first-try", "repeated-data", "repeated-data"} {
		rep := startPacketRep(t, h, "pkt-decode", "--field", "ttl")
		if !rep.Static || !strings.Contains(rep.Message, "Not fresh data") || !strings.Contains(rep.Message, "scapy missing") {
			t.Fatalf("static notice: %+v", rep)
		}
		if _, err := os.Stat(filepath.Join(rep.Workspace, "artifacts", "capture.answer-key.json")); !os.IsNotExist(err) {
			t.Fatal("static answer key copied into the workspace")
		}
		writeGymFile(t, filepath.Join(rep.Workspace, "answer.txt"), "64")
		outputFormat = "json"
		out, err := h.run(newFocusCmd(), "pkt-decode", "--check")
		outputFormat = "table"
		var graded focusResult
		if err != nil || json.Unmarshal([]byte(out), &graded) != nil || graded.Outcome != want {
			t.Fatalf("attempt %d: want %s, got %v %s", i+1, want, err, out)
		}
		if e := graded.Fields["ttl"]; e.FirstTry != 1 || e.Stage != "scheduled" {
			t.Fatalf("attempt %d evidence: %+v", i+1, e)
		}
	}
	// Once the generator works again the same field counts fresh data.
	if err := os.Remove(filepath.Join(root, "pkt-decode", "broken")); err != nil {
		t.Fatal(err)
	}
	rep := startPacketRep(t, h, "pkt-decode", "--field", "ttl")
	if rep.Static || strings.Contains(rep.Message, "Not fresh") {
		t.Fatalf("fresh data flagged static: %+v", rep)
	}
	writeGymFile(t, filepath.Join(rep.Workspace, "answer.txt"), strconv.Itoa(captureSeed(t, rep.Workspace)%255))
	if out, err := h.run(newFocusCmd(), "pkt-decode", "--check"); err != nil || !strings.Contains(out, "Correct on the first try") {
		t.Fatalf("fresh pass: %v %s", err, out)
	}
}

// The reported loophole: miss twice on static data, discard, start again on
// the same data and pass. That pass is a correction, never a first try, and
// the discarded misses stay in the evidence.
func TestFocusDiscardKeepsStaticMisses(t *testing.T) {
	h, root := newPacketPack(t)
	writeGymFile(t, filepath.Join(root, "pkt-decode", "broken"), "")
	const name = "pkt-decode"
	check := func(workspace, value string) (focusResult, error) {
		t.Helper()
		writeGymFile(t, filepath.Join(workspace, "answer.txt"), value)
		outputFormat = "json"
		defer func() { outputFormat = "table" }()
		out, err := h.run(newFocusCmd(), name, "--check")
		// A failed check prints the command's error after the JSON document.
		var graded focusResult
		if jsonErr := json.NewDecoder(strings.NewReader(out)).Decode(&graded); jsonErr != nil {
			t.Fatalf("check output: %v %s", jsonErr, out)
		}
		return graded, err
	}

	rep := startPacketRep(t, h, name, "--field", "ttl")
	if !rep.Static {
		t.Fatalf("expected static data: %+v", rep)
	}
	for _, guess := range []string{"1", "2"} {
		if graded, err := check(rep.Workspace, guess); err == nil || graded.Outcome != "retry" {
			t.Fatalf("guess %s: %v %+v", guess, err, graded)
		}
	}
	out, err := h.run(newFocusCmd(), name, "--discard")
	if err != nil || !strings.Contains(out, "misses stay on record") {
		t.Fatalf("discard: %v %s", err, out)
	}
	b, err := focus.Load(h.progress)
	if err != nil {
		t.Fatal(err)
	}
	if e := b.For(name).Fields["ttl"]; e.Misses != 1 || e.Stage != "practice" || e.Abandoned == nil || e.Abandoned.Retries != 2 {
		t.Fatalf("evidence after the discard: %+v", e)
	}

	again := startPacketRep(t, h, name, "--field", "ttl")
	if again.Workspace == rep.Workspace {
		t.Fatal("a discarded repetition was reopened")
	}
	graded, err := check(again.Workspace, "64")
	if err != nil || graded.Outcome != "corrected" {
		t.Fatalf("pass after the discard: %v %+v", err, graded)
	}
	if e := graded.Fields["ttl"]; e.FirstTry != 0 || e.Due != nil || e.Corrections != 1 || e.Misses != 1 || e.Abandoned != nil {
		t.Fatalf("evidence after the pass: %+v", e)
	}
	out, err = h.run(newFocusCmd(), name, "--status")
	if err != nil || !strings.Contains(out, "discarded-after-miss") || strings.Contains(out, "first-try") {
		t.Fatalf("timeline: %v %s", err, out)
	}

	// Fresh data after a discarded miss still counts as a first try.
	if err := os.Remove(filepath.Join(root, "pkt-decode", "broken")); err != nil {
		t.Fatal(err)
	}
	fresh := startPacketRep(t, h, name, "--field", "ttl")
	if graded, err := check(fresh.Workspace, "0"); err == nil || graded.Outcome != "retry" {
		t.Fatalf("miss on fresh data: %v %+v", err, graded)
	}
	if out, err := h.run(newFocusCmd(), name, "--discard"); err != nil {
		t.Fatalf("discard: %v %s", err, out)
	}
	fresh = startPacketRep(t, h, name, "--field", "ttl")
	graded, err = check(fresh.Workspace, strconv.Itoa(captureSeed(t, fresh.Workspace)%255))
	if err != nil || graded.Outcome != "first-try" {
		t.Fatalf("first try on fresh data: %v %+v", err, graded)
	}
}

func TestLessonFollowsSkillLadderAcrossExercises(t *testing.T) {
	h, _ := newPacketPack(t)
	outputFormat = "json"
	plan := func() learner.Step {
		t.Helper()
		out, err := h.run(newLessonCmd(), "--plan")
		var step learner.Step
		if err != nil || json.Unmarshal([]byte(out), &step) != nil {
			t.Fatalf("plan: %v %s", err, out)
		}
		return step
	}
	// pkt-decode sorts first, but its first field builds on a skill taught elsewhere.
	if step := plan(); step.Kind != "foundation" || step.Exercise != "pkt-fields" || step.Field != "port" || !strings.Contains(step.Reason, "tshark-fields") {
		t.Fatalf("first step: %+v", step)
	}
	out, err := h.run(newLessonCmd())
	var started focusResult
	if err != nil || json.Unmarshal([]byte(out), &started) != nil || started.Exercise != "pkt-fields" {
		t.Fatalf("start: %v %s", err, out)
	}
	writeGymFile(t, filepath.Join(started.Workspace, "answer.txt"), strconv.Itoa(captureSeed(t, started.Workspace)))
	out, err = h.run(newLessonCmd(), "--check")
	var graded focusResult
	if err != nil || json.Unmarshal([]byte(out), &graded) != nil || graded.Outcome != "first-try" {
		t.Fatalf("check: %v %s", err, out)
	}
	if step := graded.Following; step == nil || step.Kind != "baseline" || step.Exercise != "pkt-decode" || step.Field != "ttl" {
		t.Fatalf("after the prerequisite: %+v", step)
	}
	// One exercise alone cannot see the other's skill, so nothing is enforced.
	out, err = h.run(newLessonCmd(), "pkt-decode", "--plan")
	if err != nil || !strings.Contains(out, `"ttl"`) {
		t.Fatalf("scoped plan: %v %s", err, out)
	}
	out, err = h.run(newLearnerCmd())
	var report learner.Report
	if err != nil || json.Unmarshal([]byte(out), &report) != nil {
		t.Fatalf("learner: %v %s", err, out)
	}
	got := map[string]string{}
	for _, s := range report.Skills {
		got[s.Name] = strings.Join(s.Prerequisites, ",") + "/" + strings.Join(s.FirstTry, ",")
	}
	want := map[string]string{"header-ip": "tshark-fields/", "header-tcp": "header-ip/", "tshark-fields": "/pkt-fields"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("skills: %v", got)
	}
}

func TestLearnRoutesPacketGoals(t *testing.T) {
	h, _ := newPacketPack(t)
	for _, tc := range []struct {
		name, goal string
		args       []string
		want       []string
		wantErr    string
	}{
		{name: "tags of the teaching exercise", goal: "filter packets in a pcap with tcpdump", want: []string{"tshark-fields", "gymctl focus pkt-fields --field port"}},
		{name: "skill id", goal: "read header fields with tshark", want: []string{"tshark-fields", "header-ip", "builds on tshark-fields"}},
		{name: "coach is not consulted", goal: "decode IP headers in a capture", args: []string{"--coach"}, want: []string{"gymctl focus pkt-decode --field ttl"}},
		{name: "no skill matches", goal: "colour rules in wireshark", wantErr: "no matching activity"},
		{name: "unrelated goal", goal: "learn the piano", wantErr: "no matching activity"},
		{name: "row goals still generate an activity", goal: "filter CSV rows", args: []string{"--plan"}, want: []string{"row-filtering"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := h.run(newLearnCmd(), append([]string{tc.goal}, tc.args...)...)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("got %v %s", err, out)
				}
				return
			}
			if err != nil {
				t.Fatalf("%v %s", err, out)
			}
			for _, want := range tc.want {
				if !strings.Contains(out, want) {
					t.Errorf("missing %q in %s", want, out)
				}
			}
			if strings.Contains(tc.goal, "pcap") && strings.Contains(out, "row-filtering") {
				t.Errorf("packet goal routed to rows: %s", out)
			}
		})
	}
	if _, err := os.Stat(h.progress + ".focus.json"); !os.IsNotExist(err) {
		t.Fatal("routing a goal saved learner state")
	}
}

func TestAuthorVerifyBuildsOnSkill(t *testing.T) {
	_, root := newPacketPack(t)
	report, err := verifyExercises(t.Context(), root)
	if err != nil || report.Failed != 0 {
		t.Fatalf("resolved ladder: %v %+v", err, report)
	}
	// Alone, pkt-decode cannot know what the rest of the pack teaches.
	report, err = verifyExercises(t.Context(), filepath.Join(root, "pkt-decode"))
	if err != nil || report.Failed != 0 {
		t.Fatalf("single exercise: %v %+v", err, report)
	}
	if err := os.RemoveAll(filepath.Join(root, "pkt-fields")); err != nil {
		t.Fatal(err)
	}
	other := fmt.Sprintf(packetTaskHeader, "pkt-other", 3, "misc", false, "      - key: count\n        skill: counting\n        prompt: Count\n        type: int\n        expect: {fromKey: \".port\"}\n")
	writeGymFile(t, filepath.Join(root, "other", "task.yaml"), other)
	report, err = verifyExercises(t.Context(), root)
	if err != nil || report.Failed != 1 {
		t.Fatalf("unresolved ladder: %v %+v", err, report)
	}
	for _, v := range report.Exercises {
		if v.Name == "pkt-decode" && !strings.Contains(strings.Join(v.Issues, "\n"), `builds on "tshark-fields"`) {
			t.Fatalf("issues: %v", v.Issues)
		}
	}
}

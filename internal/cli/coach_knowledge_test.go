package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gymctl/internal/agent"
	"gymctl/internal/learner"
	"gymctl/internal/pack"
	"gymctl/internal/scenario"
)

func TestAssembleCoachKnowledge(t *testing.T) {
	catalog := map[string]pack.Skill{
		"bpf-tcpflags": {ID: "bpf-tcpflags", Title: "TCP flag filters", Description: "Select by flags.", Tool: "tcpdump", Prerequisites: []string{"bpf-primitives", "header-tcp"}, CoachNotes: "Trap: = versus &."},
		"header-tcp":   {ID: "header-tcp", Description: "Read the TCP header.", Tool: "concept", CoachNotes: "not for this exercise"},
	}
	evidence := map[string]learner.Skill{
		"bpf-primitives": {Name: "bpf-primitives", FirstTry: []string{"a"}},
		"bpf-tcpflags":   {Name: "bpf-tcpflags", FirstTry: []string{"a", "b"}, Due: []string{"a"}},
	}
	tests := []struct {
		name         string
		ids          []string
		catalog      map[string]pack.Skill
		evidence     map[string]learner.Skill
		env          map[string]string
		wantPacket   bool
		wantUnproven string
		wantEvidence string
		wantNotes    string
	}{
		{name: "catalog and evidence", ids: []string{"bpf-tcpflags"}, catalog: catalog, evidence: evidence, wantPacket: true, wantUnproven: "header-tcp", wantEvidence: "first-try pass in 2 exercise(s), review due in 1", wantNotes: "Trap: = versus &."},
		{name: "evidence unknown", ids: []string{"bpf-tcpflags"}, catalog: catalog, wantPacket: true, wantNotes: "Trap: = versus &."},
		{name: "no catalog", ids: []string{"bpf-tcpflags"}, evidence: map[string]learner.Skill{}, wantEvidence: "no first-try pass on record"},
		{name: "capture variable without skills", env: map[string]string{"CAPTURE_FILE": "/w/a.pcap"}, wantPacket: true},
		{name: "plain exercise", env: map[string]string{"GYM_WORKDIR": "/w"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			k := assembleCoachKnowledge(tt.ids, tt.catalog, tt.evidence, tt.env)
			if k.Packet != tt.wantPacket || k.EvidenceKnown != (tt.evidence != nil) || len(k.Skills) != len(tt.ids) {
				t.Fatalf("unexpected knowledge: %+v", k)
			}
			var unproven []string
			for _, s := range k.Unproven {
				unproven = append(unproven, s.ID)
				if s.Notes != "" {
					t.Fatalf("prerequisite %s must not carry tutor notes", s.ID)
				}
			}
			if got := strings.Join(unproven, ","); got != tt.wantUnproven {
				t.Fatalf("unproven = %q, want %q", got, tt.wantUnproven)
			}
			if len(k.Skills) > 0 && (k.Skills[0].Evidence != tt.wantEvidence || k.Skills[0].Notes != tt.wantNotes) {
				t.Fatalf("skill = %+v", k.Skills[0])
			}
		})
	}
}

// newCoachPack writes a one-exercise pack and points this process at it.
func newCoachPack(t *testing.T, skillsYAML string) *scenario.CatalogEntry {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	root := filepath.Join(home, "pack")
	write := func(rel, body string) {
		t.Helper()
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("pack.yaml", "apiVersion: gym.jerry.io/v1\nkind: Pack\nmetadata:\n  name: coach-pack\n")
	if skillsYAML != "" {
		write("skills.yaml", skillsYAML)
	}
	write("tasks/coach-flags-001/task.yaml", `apiVersion: gym.jerry.io/v1
kind: Exercise
metadata:
  name: coach-flags-001
  title: Pick segments by flags
  track: zz-coach
  order: 1
spec:
  difficulty: intermediate
  description: Split the capture by TCP flags.
  skills: [bpf-tcpflags]
  environment:
    type: local
  answers:
    file: answer.txt
    format: kv
    fields:
      - key: syn_count
        prompt: SYN-only segments
        type: int
        skill: bpf-tcpflags
        expect:
          value: "3"
      - key: offset
        prompt: Offset of the flags byte
        type: int
        skill: header-tcp
        expect:
          value: "13"
  hints:
    - cost: 0
      content: think about one bit
`)
	prevTasks, prevProgress, prevFormat := tasksDir, progressFile, outputFormat
	t.Cleanup(func() { tasksDir, progressFile, outputFormat = prevTasks, prevProgress, prevFormat })
	tasksDir = filepath.Join(root, "tasks")
	progressFile = ""
	outputFormat = "table"
	entry, err := (liveMCPBackend{}).resolveExercise("coach-flags-001")
	if err != nil {
		t.Fatal(err)
	}
	return entry
}

func TestCoachKnowledgeWithoutCatalog(t *testing.T) {
	entry := newCoachPack(t, "")
	k := coachKnowledge(t.Context(), entry)
	if len(k.Skills) != 2 || k.Skills[0].ID != "bpf-tcpflags" || k.Skills[0].Notes != "" || len(k.Unproven) != 0 || k.Packet {
		t.Fatalf("unexpected knowledge without a catalog: %+v", k)
	}
	system := agent.WithCoachKnowledge("BASE", k)
	if !strings.Contains(system, "- bpf-tcpflags\n") || strings.Contains(system, "PACKET TOOL") {
		t.Fatalf("unexpected prompt: %q", system)
	}

	bad := newCoachPack(t, "skills: [not, a, mapping")
	if k := coachKnowledge(t.Context(), bad); len(k.Skills) != 2 {
		t.Fatalf("a broken catalog must not hide the exercise's skills: %+v", k)
	}
}

func TestCoachLearnerToolsNeedSkills(t *testing.T) {
	ex := &scenario.Exercise{}
	if _, ok := coachLearnerFile(ex); ok {
		t.Fatal("an exercise without skills keeps the core tools only")
	}
}

func TestCoachPacketTriggerAndBytes(t *testing.T) {
	skill := func(tags []string, spec []string, field string) *scenario.Exercise {
		ex := &scenario.Exercise{}
		ex.Spec.Tags, ex.Spec.Skills = tags, spec
		if field != "" {
			ex.Spec.Answers = &scenario.AnswerSpec{Fields: []scenario.AnswerField{{Key: "k", Skill: field}}}
		}
		return ex
	}
	tests := []struct {
		name string
		ex   *scenario.Exercise
		want bool
	}{
		{"hex tag", skill([]string{"hex"}, nil, ""), true},
		{"hex-decode tag", skill([]string{"hex-decode"}, nil, ""), true},
		{"field skill", skill(nil, nil, "header-tcp"), true},
		{"spec skill", skill(nil, []string{"bpf-byte-offsets"}, ""), true},
		{"ipv6 header", skill(nil, []string{"header-ipv6"}, ""), true},
		{"other skill", skill([]string{"tcpdump"}, []string{"bpf-tcpflags"}, "bpf-tcpflags"), false},
	}
	for _, tt := range tests {
		if got := wantsCoachPacket(tt.ex); got != tt.want {
			t.Errorf("%s: wantsCoachPacket = %v, want %v", tt.name, got, tt.want)
		}
	}

	data := make([]byte, 300)
	for i := range data {
		data[i] = byte(i)
	}
	prompt := coachPacket{source: "workspace", data: data}.prompt()
	if !strings.Contains(prompt, "0000  00 01 02 03") || !strings.Contains(prompt, "0070  70 71 72") || strings.Contains(prompt, "0080  ") {
		t.Fatalf("coach should get exactly the previewed bytes:\n%s", prompt)
	}
	if !strings.Contains(prompt, "300 bytes total") || !strings.Contains(prompt, "do not decode") {
		t.Fatalf("missing bounds or rule:\n%s", prompt)
	}
	if empty := (coachPacket{}).prompt(); !strings.Contains(empty, "No packet or hex dump is displayed") {
		t.Fatalf("unexpected empty packet prompt: %q", empty)
	}
}

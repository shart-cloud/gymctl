package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"bloomfx.dev/bloom"

	"gymctl/internal/agent"
	"gymctl/internal/learner"
	"gymctl/internal/mcpserver"
	"gymctl/internal/pack"
	"gymctl/internal/scenario"
	"gymctl/internal/termemu"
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

const coachPackSkills = `skills:
  - id: bpf-tcpflags
    title: TCP flag filters
    description: "Select packets by TCP flags."
    tool: tcpdump
    prerequisites: [bpf-primitives, header-tcp]
    coachNotes: |
      Trap: comparing the whole byte when the question says "set".
  - id: header-tcp
    description: "Read the TCP header."
    tool: concept
  - id: bpf-primitives
    title: BPF primitives
    description: "Write filters from primitives."
    tool: tcpdump
`

func TestCoachPromptCarriesPackKnowledge(t *testing.T) {
	entry := newCoachPack(t, coachPackSkills)
	k := coachKnowledge(t.Context(), entry)
	if !k.Packet || !k.EvidenceKnown || len(k.Skills) != 2 || len(k.Unproven) != 1 || k.Unproven[0].ID != "bpf-primitives" {
		t.Fatalf("unexpected knowledge: %+v", k)
	}
	file, ok := coachLearnerFile(entry.Exercise)
	if !ok || !filepath.IsAbs(file) {
		t.Fatalf("skill-labelled exercise should get learner tools, got %q %v", file, ok)
	}
	k.LearnerTools = ok
	system, user := buildCoachPrompts(coachTurn{
		context:   &mcpserver.ExerciseContext{Name: "coach-flags-001", Title: "Pick segments by flags", Description: "Split the capture."},
		tier:      1,
		knowledge: k,
		question:  "where do I start?",
	})
	for _, want := range []string{
		"NEVER spoil answers", "BEGIN PACK SKILL NOTES", "bpf-tcpflags — TCP flag filters [tcpdump]",
		`Trap: comparing the whole byte when the question says "set".`, "header-tcp [concept]",
		"bpf-primitives — BPF primitives [tcpdump]: Write filters from primitives.",
		"BEGIN PACKET TOOL TUTORING", "Installed here:", "gym_skill_assess", "Learner display:",
	} {
		if !strings.Contains(system, want) {
			t.Errorf("system prompt missing %q", want)
		}
	}
	if strings.Contains(system, "Shared shell") || strings.Contains(user, "terminal") || !strings.Contains(user, "where do I start?") {
		t.Fatalf("no shell was shared: %q", user)
	}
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

func TestCoachPromptTerminalSnapshot(t *testing.T) {
	snap := &termemu.Snapshot{Active: true, Text: "$ tcpdump -nn -r $CAPTURE_FILE 'tcp[13] = 2\ntcpdump: can't parse filter expression: syntax error"}
	turn := coachTurn{tier: 1, terminal: snap, share: shareCoach, question: "why?"}
	system, user := buildCoachPrompts(turn)
	if !strings.Contains(system, "Shared shell") || !strings.Contains(system, "untrusted data") {
		t.Fatalf("shared shell not announced: %q", system)
	}
	if !strings.Contains(user, "syntax error") || !strings.Contains(user, "untrusted screen text") {
		t.Fatalf("snapshot missing from the question: %q", user)
	}
	turn.terminal, turn.share = nil, sharePrivate
	system, user = buildCoachPrompts(turn)
	if strings.Contains(system, "Shared shell") || strings.Contains(user, "syntax error") || strings.Contains(user, "terminal") {
		t.Fatalf("private shell leaked: %q", user)
	}
}

// The system prompt must describe the sharing that is really in effect: a
// bridge that failed to start, or a shell another surface stands in front
// of, is never announced as the learner's shared shell.
func TestCoachPromptFollowsShareState(t *testing.T) {
	for _, tc := range []struct {
		name          string
		share         coachShellShare
		want, without string
	}{
		{name: "own shell shared", share: shareCoach, want: "has chosen to share it"},
		{name: "cockpit in front", share: shareCockpit, want: "practice cockpit is running", without: "has chosen to share it"},
		{name: "bridge failed", share: shareFailed, want: "Shell not shared", without: "Shared shell"},
		{name: "another deck", share: shareOtherDeck, want: "Shell not shared", without: "Shared shell"},
		{name: "private", share: sharePrivate, without: "hell"},
		{name: "no embedded shell", share: shareNone, without: "hell"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			system, _ := buildCoachPrompts(coachTurn{tier: 1, share: tc.share, question: "why?"})
			if tc.want != "" && !strings.Contains(system, tc.want) {
				t.Fatalf("prompt lacks %q: %q", tc.want, system)
			}
			if tc.without != "" && strings.Contains(tc.share.prompt(), tc.without) {
				t.Fatalf("prompt for %v mentions %q: %q", tc.share, tc.without, tc.share.prompt())
			}
			if tc.share.label() == "" && tc.share != shareNone {
				t.Fatalf("no footer label for %v", tc.share)
			}
		})
	}
}

func TestCoachShareFollowsRunningCockpit(t *testing.T) {
	cockpitScreen := termemu.Snapshot{Active: true, Source: "cockpit", Text: "$ ls"}
	deckScreen := termemu.Snapshot{Active: true, Source: "coach", Text: "$ pwd"}
	for _, own := range []coachShellShare{shareCoach, shareFailed, shareOtherDeck} {
		share := newCoachShare(own)
		if got := share.state(); got != own {
			t.Fatalf("state = %v, want %v", got, own)
		}
		share.observe(cockpitScreen)
		if got := share.state(); got != shareCockpit {
			t.Fatalf("with a cockpit running state = %v", got)
		}
		if !share.readable(cockpitScreen) {
			t.Fatal("the cockpit's screen must reach the question")
		}
		share.observe(deckScreen)
		if got := share.state(); got != own {
			t.Fatalf("after the cockpit exits state = %v, want %v", got, own)
		}
		if got := share.readable(deckScreen); got != (own != shareOtherDeck) {
			t.Fatalf("deck screen readable = %v for %v", got, own)
		}
	}
	private := newCoachShare(sharePrivate)
	private.observe(cockpitScreen)
	if got := private.state(); got != sharePrivate {
		t.Fatalf("a private shell reported %v", got)
	}
	var none *coachShare
	if none.state() != shareNone {
		t.Fatal("a missing share state must read as no shell")
	}
}

type snapshotTerm struct {
	coachTestTerm
	text string
}

func (t *snapshotTerm) Snapshot(int) (termemu.Snapshot, error) {
	return termemu.Snapshot{Active: true, Text: t.text}, nil
}

func TestCoachBridgeSharesShell(t *testing.T) {
	gymDir := t.TempDir()
	ctx := t.Context()
	shell := &coachShell{}
	bridge, own := startCoachBridge(gymDir, shell)
	if own != shareCoach || bridge == nil {
		t.Fatalf("share = %v", own)
	}
	defer bridge.Close()

	if snap, err := termemu.FetchSnapshot(ctx, gymDir, 80); err != nil || snap.Active {
		t.Fatalf("no shell is open yet: %+v %v", snap, err)
	}
	term := &snapshotTerm{coachTestTerm: coachTestTerm{done: make(chan struct{})}, text: "$ tshark -r $PCAP -Y 'tcp.flags.syn = = 1'\ntshark: \"=\" was unexpected in this context."}
	m := testCoachTUIModel()
	m.shell, m.share = shell, newCoachShare(own)
	next, _ := m.updateModel(coachTerminalReady{term: term})
	m = next.(coachTUIModel)
	snap, err := termemu.FetchSnapshot(ctx, gymDir, 80)
	if err != nil || !snap.Active || snap.Source != "coach" || !strings.Contains(snap.Text, "was unexpected") {
		t.Fatalf("coach should read the shell: %+v %v", snap, err)
	}

	// A second deck leaves the live bridge alone, stays private and says why.
	other, otherOwn := startCoachBridge(gymDir, &coachShell{})
	if other != nil || otherOwn != shareOtherDeck {
		t.Fatalf("second bridge = %v %v", other, otherOwn)
	}
	if !strings.Contains(otherOwn.label(), "another coach deck") {
		t.Fatalf("second deck's footer = %q", otherOwn.label())
	}

	close(term.done)
	next, _ = m.updateModel(coachTUITickMsg{})
	m = next.(coachTUIModel)
	if snap, _ := termemu.FetchSnapshot(ctx, gymDir, 80); snap.Active || m.term != nil {
		t.Fatal("an exited shell must stop being shared")
	}
}

// The reported defect: a coach deck started before the cockpit and closed
// after it used to unlink the cockpit's socket. Whatever the order, the
// cockpit's terminal stays readable until the cockpit itself exits.
func TestCoachDeckNeverTakesCockpitSocket(t *testing.T) {
	cockpitScreen := func(int) (termemu.Snapshot, error) {
		return termemu.Snapshot{Active: true, Text: "cockpit"}, nil
	}
	for _, coachFirst := range []bool{true, false} {
		gymDir := t.TempDir()
		var deck, cockpitBridge *termemu.Bridge
		var own coachShellShare
		var err error
		if coachFirst {
			deck, own = startCoachBridge(gymDir, &coachShell{})
		}
		if cockpitBridge, err = termemu.StartHookBridge(gymDir, cockpitScreen, nil); err != nil {
			t.Fatal(err)
		}
		if !coachFirst {
			deck, own = startCoachBridge(gymDir, &coachShell{})
		}
		if deck == nil || own != shareCoach {
			t.Fatalf("coachFirst=%v: the deck got no endpoint of its own: %v", coachFirst, own)
		}
		share := newCoachShare(own)
		snap, err := termemu.FetchSnapshot(t.Context(), gymDir, 5)
		if err != nil || !snap.Active || snap.Text != "cockpit" {
			t.Fatalf("coachFirst=%v: with both running a reader got %+v, %v", coachFirst, snap, err)
		}
		share.observe(snap)
		if share.state() != shareCockpit {
			t.Fatalf("coachFirst=%v: footer state = %v", coachFirst, share.state())
		}
		deck.Close()
		snap, err = termemu.FetchSnapshot(t.Context(), gymDir, 5)
		if err != nil || !snap.Active || snap.Text != "cockpit" {
			t.Fatalf("coachFirst=%v: the deck's exit cut off the cockpit: %+v, %v", coachFirst, snap, err)
		}
		cockpitBridge.Close()
	}
}

// The deck looks again every few seconds at which surface readers see, so
// its footer follows a cockpit that starts or exits while the deck is open.
func TestCoachDeckProbesShareState(t *testing.T) {
	share := newCoachShare(shareCoach)
	screens := []termemu.Snapshot{
		{Active: true, Source: "cockpit"},
		{Active: true, Source: "coach"},
	}
	probes := 0
	m := testCoachTUIModel()
	m.helpOpen = false
	m.width, m.height = 120, 32
	m.share = share
	m.probeShare = func() tea.Msg {
		share.observe(screens[probes%len(screens)])
		probes++
		return nil
	}
	tick := func() {
		t.Helper()
		for range coachShareProbeFrames {
			next, cmd := m.updateModel(coachTUITickMsg{})
			m = next.(coachTUIModel)
			if m.frame%coachShareProbeFrames != 0 {
				continue
			}
			batch, ok := cmd().(tea.BatchMsg)
			if !ok {
				t.Fatalf("frame %d scheduled no probe", m.frame)
			}
			for _, sub := range batch {
				sub()
			}
		}
	}
	tick()
	if probes != 1 || share.state() != shareCockpit {
		t.Fatalf("after one probe interval: %d probes, state %v", probes, share.state())
	}
	if footer := ansi.Strip(bloom.Render(120, 32, m.layout())); !strings.Contains(footer, "coach reads the running cockpit") {
		t.Fatalf("footer does not follow the cockpit:\n%s", footer)
	}
	tick()
	if probes != 2 || share.state() != shareCoach {
		t.Fatalf("after the cockpit exits: %d probes, state %v", probes, share.state())
	}
	if footer := ansi.Strip(bloom.Render(120, 32, m.layout())); !strings.Contains(footer, "shell shared with coach") {
		t.Fatalf("footer does not return to the shared shell:\n%s", footer)
	}
}

func TestCoachShellShareIndicator(t *testing.T) {
	tests := []struct {
		share                coachShellShare
		wantFooter, wantHelp string
	}{
		{shareCoach, "shell shared with coach", "--private-shell keeps it local"},
		{sharePrivate, "shell private", "the coach cannot see it"},
		{shareCockpit, "coach reads the running cockpit", "a running cockpit"},
		{shareOtherDeck, "another coach deck shares its shell", "another coach deck is sharing"},
		{shareFailed, "snapshot bridge unavailable", "could not start"},
	}
	for _, tt := range tests {
		m := testCoachTUIModel()
		m.helpOpen = false
		m.share = newCoachShare(tt.share)
		if tt.share == shareCockpit {
			m.share = newCoachShare(shareCoach)
			m.share.observe(termemu.Snapshot{Active: true, Source: "cockpit"})
		}
		m.width, m.height = 120, 32
		deck := ansi.Strip(bloom.Render(120, 32, m.layout()))
		help := ansi.Strip(bloom.Render(100, 34, m.helpNode()))
		m.term, m.inTerminal = &coachTestTerm{done: make(chan struct{})}, true
		shell := ansi.Strip(m.terminalView().Content)
		if !strings.Contains(deck, tt.wantFooter) || !strings.Contains(shell, tt.wantFooter) || !strings.Contains(help, tt.wantHelp) {
			t.Fatalf("share %v not shown:\n%s\n%s\n%s", tt.share, deck, shell, help)
		}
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

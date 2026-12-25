package pack

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeCatalog(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, SkillCatalogFilename), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestLoadSkillCatalog(t *testing.T) {
	if catalog, err := LoadSkillCatalog(t.TempDir()); err != nil || catalog == nil || len(catalog) != 0 {
		t.Fatalf("missing skills.yaml: %v %v", catalog, err)
	}
	dir := writeCatalog(t, `
futureKey: ignored
skills:
  - id: tcpdump-output
    description: "Read tcpdump output."
    tool: tcpdump
    prerequisites: []
    notYetKnown: {nested: true}
  - id: bpf-tcpflags
    title: TCP flag filters
    description: "Select packets by TCP flags."
    tool: tcpdump
    prerequisites: [tcpdump-output, " header-tcp "]
    coachNotes: |
      Ask for the mask before the value.
    reference: ["man pcap-filter", "tcp[tcpflags]"]
    demo:
      capture: demos/flags.pcap
      extra: ignored
      steps:
        - say: Count the SYNs.
          command: tcpdump -nn -r "$DEMO_CAPTURE" 'tcp[tcpflags] & tcp-syn != 0' | wc -l
        - command: tcpdump -nn -r "$DEMO_CAPTURE" -c 1
`)
	catalog, err := LoadSkillCatalog(dir)
	if err != nil || len(catalog) != 2 {
		t.Fatal(catalog, err)
	}
	s := catalog["bpf-tcpflags"]
	if s.Title != "TCP flag filters" || s.Tool != "tcpdump" || s.CoachNotes != "Ask for the mask before the value." || len(s.Reference) != 2 {
		t.Fatalf("%+v", s)
	}
	if len(s.Prerequisites) != 2 || s.Prerequisites[1] != "header-tcp" {
		t.Fatalf("prerequisites %q", s.Prerequisites)
	}
	if s.Demo == nil || s.Demo.Capture != "demos/flags.pcap" || len(s.Demo.Steps) != 2 || s.Demo.Steps[0].Say != "Count the SYNs." || !strings.Contains(s.Demo.Steps[0].Command, "tcp-syn") || s.Demo.Steps[1].Say != "" {
		t.Fatalf("demo %+v", s.Demo)
	}
	if catalog["tcpdump-output"].Demo != nil || catalog["tcpdump-output"].Description != "Read tcpdump output." {
		t.Fatalf("%+v", catalog["tcpdump-output"])
	}
	if path, err := DemoCapturePath(dir, s.Demo); err != nil || path != filepath.Join(dir, "demos", "flags.pcap") {
		t.Fatal(path, err)
	}
	for _, escape := range []string{"../outside.pcap", "/etc/passwd"} {
		if _, err := DemoCapturePath(dir, &SkillDemo{Capture: escape}); err == nil {
			t.Fatalf("accepted capture %s", escape)
		}
	}
	for _, bad := range []string{"skills: [{title: no id}]", "skills: {"} {
		if _, err := LoadSkillCatalog(writeCatalog(t, bad)); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}

func TestValidSkillID(t *testing.T) {
	for id, want := range map[string]bool{"bpf-tcpflags": true, "ipv6": true, "": false, "Bad": false, "a b": false, "a--b": false, "-a": false, "a;rm": false, strings.Repeat("a", 65): false} {
		if ValidSkillID(id) != want {
			t.Errorf("ValidSkillID(%q) = %v", id, !want)
		}
	}
}

func TestValidateSkillCatalog(t *testing.T) {
	dir := writeCatalog(t, `
skills:
  - id: base
  - id: mid
    prerequisites: [base]
    demo:
      capture: demos/ok.pcap
      steps: [{say: look, command: "tcpdump -r $DEMO_CAPTURE"}]
  - id: top
    prerequisites: [mid]
`)
	if err := os.MkdirAll(filepath.Join(dir, "demos"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "demos", "ok.pcap"), []byte("pcap"), 0o644); err != nil {
		t.Fatal(err)
	}
	skills, err := LoadSkillList(dir)
	if err != nil {
		t.Fatal(err)
	}
	uses := []SkillUse{{ID: "base", Where: "task a field x"}, {ID: "", Where: "task a field y"}}
	if issues := ValidateSkillCatalog(dir, skills, uses); len(issues) != 0 {
		t.Fatal(issues)
	}
	if issues := ValidateSkillCatalog(dir, nil, []SkillUse{{ID: "anything", Where: "task a"}}); len(issues) != 0 {
		t.Fatal("a pack without a catalog has nothing to validate", issues)
	}

	broken := writeCatalog(t, `
skills:
  - id: a
    prerequisites: [c, ghost]
  - id: b
    prerequisites: [a]
  - id: c
    prerequisites: [b]
  - id: a
  - id: Loud
  - id: self
    prerequisites: [self]
  - id: shown
    demo:
      capture: demos/missing.pcap
      steps: [{say: no command}]
  - id: escapes
    demo:
      capture: ../elsewhere.pcap
      steps: [{command: "true"}]
  - id: empty-demo
    demo: {}
`)
	skills, err = LoadSkillList(broken)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(ValidateSkillCatalog(broken, skills, []SkillUse{
		{ID: "nope", Where: "task t field f"}, {ID: "nope", Where: "task t field f"}, {ID: "missing-q", Where: "question q1"}, {ID: "b", Where: "task t"},
	}), "\n")
	for _, want := range []string{
		`skill "a" is defined more than once`,
		`skill "a": prerequisite "ghost" is not in the catalog`,
		`prerequisite cycle: a -> c -> b -> a`,
		`skill "Loud": id must be`,
		`skill "self" lists itself as a prerequisite`,
		`skill "shown": demo step 1 has no command`,
		`skill "shown": demo capture demos/missing.pcap does not exist`,
		`skill "escapes": demo capture "../elsewhere.pcap" must be a relative path inside the pack`,
		`skill "empty-demo": demo has no steps`,
		`task t field f uses skill "nope", which is not in skills.yaml`,
		`question q1 uses skill "missing-q"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Count(got, `"nope"`) != 1 || strings.Contains(got, `task t uses`) {
		t.Errorf("unexpected use reports:\n%s", got)
	}
}

func TestSkillCatalogReferenceStringOrList(t *testing.T) {
	dir := t.TempDir()
	catalog := "skills:\n" +
		"  - id: one-line\n    description: d\n    reference: \"pcap-filter(7)\"\n" +
		"  - id: several\n    description: d\n    reference: [\"tshark(1)\", \"wireshark-filter(4)\"]\n"
	if err := os.WriteFile(filepath.Join(dir, SkillCatalogFilename), []byte(catalog), 0o644); err != nil {
		t.Fatal(err)
	}
	skills, err := LoadSkillCatalog(dir)
	if err != nil {
		t.Fatalf("LoadSkillCatalog: %v", err)
	}
	if got := skills["one-line"].Reference; len(got) != 1 || got[0] != "pcap-filter(7)" {
		t.Fatalf("single reference = %v", got)
	}
	if got := skills["several"].Reference; len(got) != 2 {
		t.Fatalf("reference list = %v", got)
	}
}

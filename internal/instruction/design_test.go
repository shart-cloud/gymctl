package instruction

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"gymctl/internal/checks"
	"gymctl/internal/variants"
)

func TestDesignBoundaries(t *testing.T) {
	for _, bad := range []string{
		`{}`, `{"skill":"weighted-totals","layout":"pipe","theme":"printing","rows":99}`,
		`{"skill":"row-filtering","layout":"pipe","theme":"printing","rows":6,"script":"echo"}`,
		`{"skill":"row-filtering","layout":"pipe","theme":"printing","rows":6} {}`,
		`{"skill":"row-filtering","layout":"pipe","theme":"{{ .seed }}","rows":6}`,
	} {
		if _, err := Decode(bad); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	if _, err := Match("learn the piano"); err == nil {
		t.Fatal("matched unrelated goal")
	}
	d, err := Match("advanced weighted totals in a pipe-delimited garden ledger")
	if err != nil || d.Theme != "garden" || d.Rows != 14 || d.Layout != "pipe" || d.Skill != "weighted-totals" {
		t.Fatal(d, err)
	}
}

// Solve from public rows independently of the generator's key expressions.
func TestPublicRowsAgreeWithGrading(t *testing.T) {
	for _, layout := range []string{"comma", "space", "pipe"} {
		for _, rows := range []int{4, 7, 16} {
			for _, review := range []bool{false, true} {
				d := Design{Skill: "weighted-totals", Layout: layout, Rows: rows, Theme: "garden"}
				ex, err := d.Exercise()
				if err != nil {
					t.Fatal(err)
				}
				v, err := variants.Generate(ex.Spec.Generator.Variants, variants.Options{ExerciseName: d.Name(), Seed: 43, Review: review})
				if err != nil {
					t.Fatal(err)
				}
				lines := strings.Split(strings.TrimSpace(string(v.Artifacts[1].Content)), "\n")
				if len(lines) != rows+1 {
					t.Fatal(lines)
				}
				target := strings.Fields(string(v.Artifacts[0].Content))[4]
				units, total := 0, 0
				for _, line := range lines[1:] {
					parts := strings.FieldsFunc(line, func(r rune) bool { return r == '|' || r == ',' || r == ' ' })
					if review {
						parts = []string{parts[1], parts[3], parts[2], parts[0]}
					}
					if parts[0] != target || parts[1] != "sold" {
						continue
					}
					n, _ := strconv.Atoi(parts[2])
					price, _ := strconv.Atoi(parts[3])
					units += n
					total += n * price
				}
				for i, n := range []int{units, total} {
					f := ex.Spec.Answers.Fields[i]
					if !checks.CheckTypedAnswer(f, fmt.Sprint(n), v.AnswerKey) || checks.CheckTypedAnswer(f, "0", v.AnswerKey) {
						t.Fatalf("%s %d review %t field %s", layout, rows, review, f.Key)
					}
				}
			}
		}
	}
}

func TestPacketGoalsAreNotRowFiltering(t *testing.T) {
	for _, tc := range []struct {
		goal   string
		packet bool
		skill  string
	}{
		{"filter packets in a pcap with tcpdump", true, ""},
		{"count SYN packets with a BPF filter", true, ""},
		{"select fields with tshark", true, ""},
		{"filter a Wireshark capture", true, ""},
		{"aggregate bytes per host in a PCAPNG", true, ""},
		{"filter CSV rows", false, "row-filtering"},
		{"calculate weighted totals from CSV files", false, "weighted-totals"},
		{"count matching rows in tabular data", false, "row-filtering"},
		{"learn the piano", false, ""},
	} {
		t.Run(tc.goal, func(t *testing.T) {
			if got := PacketGoal(tc.goal); got != tc.packet {
				t.Fatalf("packet goal %t, want %t", got, tc.packet)
			}
			d, err := Match(tc.goal)
			if tc.skill == "" {
				if !errors.Is(err, ErrNoActivity) {
					t.Fatalf("matched %+v, %v", d, err)
				}
				return
			}
			if err != nil || d.Skill != tc.skill {
				t.Fatalf("got %+v, %v", d, err)
			}
		})
	}
}

func TestBuiltinSkillsAndDemos(t *testing.T) {
	skills := BuiltinSkills()
	if len(skills) != 2 || skills[0].ID != SkillRowFiltering || skills[1].ID != SkillWeightedTotals || BuiltinSkillChoices() != "row-filtering or weighted-totals" {
		t.Fatal(skills)
	}
	skills[0].ID = "changed"
	if !IsBuiltinSkill(SkillRowFiltering) || IsBuiltinSkill("changed") || IsBuiltinSkill("bpf-tcpflags") {
		t.Fatal("built-in skill list is not the single source")
	}
	if d, ok := BuiltinDemo(SkillWeightedTotals); !ok || len(d.Steps) != 4 || d.Steps[3].Want != "33" || d.UserEnv || d.Capture != "" {
		t.Fatal(d)
	}
	if _, ok := BuiltinDemo("bpf-tcpflags"); ok {
		t.Fatal("built a demo for a pack skill")
	}
	if _, err := (Demo{Skill: "empty"}).Run(t.Context()); err == nil {
		t.Fatal("ran a demo without steps")
	}
	if d := (Design{Skill: SkillRowFiltering}).WithDefaults(); d.Validate() != nil || d.Rows != 7 {
		t.Fatal(d)
	}
	script := Demo{Steps: []DemoStep{{Say: "it's quoted", Command: "echo 'a b'"}}, Capture: "/x/demo.pcap"}.script()
	if !strings.Contains(script, `'1/1  it'\''s quoted'`) || !strings.Contains(script, `bash --noprofile --norc -c 'echo '\''a b'\'''`) || !strings.Contains(script, "IFS= read -r || exit") {
		t.Fatal(script)
	}
}

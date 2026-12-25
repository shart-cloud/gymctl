package cockpit

import (
	"errors"
	"slices"
	"testing"

	"gymctl/internal/instruction"
)

func TestDemoChoices(t *testing.T) {
	builtin := NewModel(Config{})
	if got := builtin.demoChoices(); len(got) != 2 || got[0].Skill != instruction.SkillRowFiltering || got[0].Label != "Filter rows" {
		t.Fatal(got)
	}
	if !builtin.offersDemo(instruction.SkillWeightedTotals) || builtin.offersDemo("bpf-tcpflags") {
		t.Fatal("built-in cockpit offers the wrong demos")
	}
	if d, err := builtin.resolveDemo(instruction.SkillRowFiltering); err != nil || len(d.Steps) != 3 {
		t.Fatal(d, err)
	}
	if _, err := builtin.resolveDemo("bpf-tcpflags"); err == nil {
		t.Fatal("resolved a pack demo without a resolver")
	}

	var asked []string
	pack := NewModel(Config{
		Demos: append([]DemoChoice{{Skill: "bpf-tcpflags", Label: "TCP flag filters"}}, BuiltinDemoChoices()...),
		ResolveDemo: func(skill string) (instruction.Demo, error) {
			asked = append(asked, skill)
			if skill != "bpf-tcpflags" {
				return instruction.Demo{}, errors.New("no installed pack has a demo for " + skill)
			}
			return instruction.Demo{Skill: skill, Steps: []instruction.DemoStep{{Say: "count", Command: "tcpdump -r \"$DEMO_CAPTURE\""}}}, nil
		},
	})
	if !pack.offersDemo("bpf-tcpflags") || pack.offersDemo("tshark-stats") || pack.demoChoices()[0].Label != "TCP flag filters" {
		t.Fatal(pack.demoChoices())
	}
	if d, err := pack.resolveDemo("bpf-tcpflags"); err != nil || d.Steps[0].Command != "tcpdump -r \"$DEMO_CAPTURE\"" {
		t.Fatal(d, err)
	}
	// The cockpit passes only a skill id on; an unknown one is refused by the
	// resolver, whoever asked for it.
	if _, err := pack.resolveDemo("tcpdump -r /etc/shadow"); err == nil || !slices.Equal(asked, []string{"bpf-tcpflags", "tcpdump -r /etc/shadow"}) {
		t.Fatal(asked, err)
	}
	// Without an embedded terminal there is nothing to open.
	if err := pack.startDemo("bpf-tcpflags"); err == nil {
		t.Fatal("started a demo without a terminal")
	}
}

package learner

import (
	"slices"
	"strings"
	"testing"
	"time"

	"gymctl/internal/focus"
)

func TestPlanSkillsOrder(t *testing.T) {
	now := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	past, future := now.Add(-time.Hour), now.Add(time.Hour)
	catalog := []CatalogSkill{
		// Authored with a dependant before its prerequisite.
		{ID: "bpf-tcpflags", Tool: "tcpdump", Prerequisites: []string{"bpf-primitives", "header-tcp"}, Demo: true, CoachNotes: "mask first"},
		{ID: "tcpdump-output", Tool: "tcpdump", Title: "Reading tcpdump"},
		{ID: "bpf-primitives", Tool: "tcpdump", Prerequisites: []string{"tcpdump-output"}},
		{ID: "header-tcp", Tool: "concept"},
		{ID: "tshark-display", Tool: "tshark"},
		{ID: "tshark-fields", Tool: "tshark", Prerequisites: []string{"tshark-display"}},
		{ID: "tshark-stats", Tool: "tshark", Prerequisites: []string{"tshark-fields"}},
		{ID: "zeek-logs", Tool: "zeek"},
		{ID: "other-track", Tool: "tcpdump"},
	}
	fields := []Field{
		{Exercise: "flags", Key: "syn", Skill: "bpf-tcpflags"},
		{Exercise: "out", Key: "count", Skill: "tcpdump-output", Evidence: &focus.Evidence{Stage: "scheduled", FirstTry: 1, Due: &future}},
		{Exercise: "out2", Key: "count", Skill: "tcpdump-output"},
		{Exercise: "prims", Key: "host", Skill: "bpf-primitives"},
		{Exercise: "display", Key: "frames", Skill: "tshark-display", Evidence: &focus.Evidence{Stage: "scheduled", FirstTry: 1, Due: &past}},
		{Exercise: "fields", Key: "port", Skill: "tshark-fields", Evidence: &focus.Evidence{Stage: "practice", Misses: 2}},
		{Exercise: "stats", Key: "top", Skill: "tshark-stats", Active: true, Evidence: &focus.Evidence{Stage: "practice"}},
		{Exercise: "zeek", Key: "uid", Skill: "zeek-logs", Evidence: &focus.Evidence{Stage: "reviewed", FirstTry: 2}},
		{Exercise: "elsewhere", Key: "x", Skill: "other-track"},
		{Exercise: "uncatalogued", Key: "y", Skill: "ad-hoc"},
	}
	inScope := func(exercise string) bool { return exercise != "elsewhere" }
	plan := PlanSkills(SkillPlanInput{Catalog: catalog, Fields: fields, InScope: inScope, Weak: map[string][]string{"bpf-primitives": {"bpf"}}, Now: now})
	var got []string
	steps := map[string]SkillStep{}
	for _, s := range plan {
		got = append(got, s.Skill+":"+s.Status)
		steps[s.Skill] = s
	}
	want := []string{
		"tshark-stats:resume",
		"tshark-display:review",
		"tshark-fields:repeat",
		// New skills: the weak topic first, then catalog prerequisite order.
		"bpf-primitives:new",
		"ad-hoc:new",
		"tcpdump-output:transfer",
		"bpf-tcpflags:blocked",
		"zeek-logs:solid",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("order\n got %v\nwant %v", got, want)
	}
	flags := steps["bpf-tcpflags"]
	if !slices.Equal(flags.Unmet, []string{"bpf-primitives"}) || !slices.Equal(flags.Unpractisable, []string{"header-tcp"}) || !flags.Demo || flags.CoachNotes != "mask first" || flags.Exercise != "flags" || !strings.Contains(flags.Reason, "bpf-primitives") {
		t.Fatalf("%+v", flags)
	}
	if s := steps["tcpdump-output"]; s.Exercise != "out2" || s.Title != "Reading tcpdump" || !slices.Equal(s.FirstTry, []string{"out"}) {
		t.Fatalf("%+v", s)
	}
	if s := steps["zeek-logs"]; s.Exercise != "" || s.Field != "" {
		t.Fatalf("solid skill still names a field: %+v", s)
	}
	if s := steps["tshark-display"]; s.Exercise != "display" || len(s.Due) != 1 {
		t.Fatalf("%+v", s)
	}
	if _, listed := steps["other-track"]; listed {
		t.Fatal("out-of-scope skill planned")
	}

	// Passing the prerequisite unblocks the dependant and moves it ahead of transfers.
	fields[3].Evidence = &focus.Evidence{Stage: "scheduled", FirstTry: 1, Due: &future}
	plan = PlanSkills(SkillPlanInput{Catalog: catalog, Fields: fields, InScope: inScope, Now: now})
	if i := slices.IndexFunc(plan, func(s SkillStep) bool { return s.Skill == "bpf-tcpflags" }); plan[i].Status != SkillNew || !strings.Contains(plan[i].Reason, "header-tcp") {
		t.Fatalf("%+v", plan[i])
	}
	if i := slices.IndexFunc(plan, func(s SkillStep) bool { return s.Skill == "bpf-primitives" }); plan[i].Status != SkillSolid {
		t.Fatalf("%+v", plan[i])
	}
}

func TestPickField(t *testing.T) {
	now := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	past := now.Add(-time.Minute)
	passed := &focus.Evidence{Stage: "reviewed", FirstTry: 2}
	fields := []Field{
		{Exercise: "a", Key: "passed", Evidence: passed},
		{Exercise: "b", Key: "new"},
		{Exercise: "c", Key: "missed", Evidence: &focus.Evidence{Stage: "practice", Misses: 1}},
		{Exercise: "c", Key: "missed-more", Evidence: &focus.Evidence{Stage: "practice", Misses: 3}},
		{Exercise: "d", Key: "due", Evidence: &focus.Evidence{Stage: "scheduled", Due: &past}},
	}
	for _, tc := range []struct {
		name      string
		fields    []Field
		busy      map[string]bool
		key, kind string
	}{
		{"due review first", fields, nil, "due", SkillReview},
		{"most missed next", fields[:4], nil, "missed-more", SkillRepeat},
		{"untried before passed", fields[:2], nil, "new", SkillNew},
		{"passed is extra practice", fields[:1], nil, "passed", "extra"},
		{"busy exercise skipped", fields, map[string]bool{"d": true, "c": true}, "new", SkillNew},
		{"open repetition wins", append([]Field{{Exercise: "d", Key: "open", Active: true}}, fields...), map[string]bool{"d": true}, "open", SkillResume},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, kind, ok := PickField(tc.fields, tc.busy, now)
			if !ok || f.Key != tc.key || kind != tc.kind {
				t.Fatalf("got %s %s %v", f.Key, kind, ok)
			}
		})
	}
	if _, _, ok := PickField(fields[:1], map[string]bool{"a": true}, now); ok {
		t.Fatal("picked a field in a busy exercise")
	}
}

func TestReadyFirst(t *testing.T) {
	due := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	pass := &focus.Evidence{Stage: "scheduled", FirstTry: 1, Due: &due}
	all := []Field{
		{Exercise: "pivot", Key: "host", Skill: "zeek-logs"},
		{Exercise: "pivot", Key: "port", Skill: "tshark-fields", BuildsOn: "host"},
		{Exercise: "decode", Key: "ttl", Skill: "tshark-fields", BuildsOn: "header-ip", BuildsOnSkill: "header-ip"},
		{Exercise: "pipeline", Key: "agent", Skill: "tshark-fields"},
		{Exercise: "pipeline", Key: "count", Skill: "tshark-fields", BuildsOn: "agent"},
	}
	keys := func(fields []Field) string {
		var out []string
		for _, f := range fields {
			out = append(out, f.Key)
		}
		return strings.Join(out, ",")
	}
	if got := keys(ReadyFirst(all[1:], all)); got != "agent,port,ttl,count" {
		t.Fatal(got)
	}
	all[0].Evidence = pass
	all = append(all, Field{Exercise: "headers", Key: "ihl", Skill: "header-ip", Evidence: pass})
	if got := keys(ReadyFirst(all[1:5], all)); got != "port,ttl,agent,count" {
		t.Fatal(got)
	}
}

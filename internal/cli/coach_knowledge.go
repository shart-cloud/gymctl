package cli

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"gymctl/internal/agent"
	"gymctl/internal/learner"
	"gymctl/internal/pack"
	"gymctl/internal/scenario"
)

// exerciseSkillIDs lists the skills an exercise practises: the labels on its
// answer fields in field order, then any others it declares.
func exerciseSkillIDs(ex *scenario.Exercise) []string {
	var ids []string
	add := func(id string) {
		if id = strings.TrimSpace(id); id != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if ex.Spec.Answers != nil {
		for _, f := range ex.Spec.Answers.Fields {
			add(f.Skill)
		}
	}
	for _, id := range ex.Spec.Skills {
		add(id)
	}
	return ids
}

// skillEvidence reads per-skill practice evidence. It reports false when the
// learner file is unavailable, as it is during an exam.
func skillEvidence(ctx context.Context) (map[string]learner.Skill, bool) {
	path, err := lessonPath()
	if err != nil {
		return nil, false
	}
	report, err := learnerReport(ctx, path, "")
	if err != nil {
		return nil, false
	}
	byName := make(map[string]learner.Skill, len(report.Skills))
	for _, s := range report.Skills {
		byName[s.Name] = s
	}
	return byName, true
}

func evidenceLine(s learner.Skill) string {
	if len(s.FirstTry) == 0 {
		return "no first-try pass on record"
	}
	line := fmt.Sprintf("first-try pass in %d exercise(s)", len(s.FirstTry))
	if n := len(s.Reviewed); n > 0 {
		line += fmt.Sprintf(", delayed review passed in %d", n)
	}
	if n := len(s.Due); n > 0 {
		line += fmt.Sprintf(", review due in %d", n)
	}
	return line
}

func isPacketTool(tool string) bool {
	tool = strings.ToLower(strings.TrimSpace(tool))
	return tool == "tcpdump" || tool == "tshark"
}

// assembleCoachKnowledge joins an exercise's skills with the pack catalog and
// the learner's evidence. A nil evidence map means evidence is unknown.
func assembleCoachKnowledge(ids []string, catalog map[string]pack.Skill, evidence map[string]learner.Skill, env map[string]string) agent.CoachKnowledge {
	k := agent.CoachKnowledge{EvidenceKnown: evidence != nil}
	k.Packet = env["PCAP"] != "" || env["CAPTURE_FILE"] != ""
	describe := func(id string) agent.CoachSkill {
		s := catalog[id]
		return agent.CoachSkill{ID: id, Title: s.Title, Description: s.Description, Tool: s.Tool, Notes: s.CoachNotes}
	}
	for _, id := range ids {
		skill := describe(id)
		if evidence != nil {
			skill.Evidence = evidenceLine(evidence[id])
		}
		k.Packet = k.Packet || isPacketTool(skill.Tool)
		k.Skills = append(k.Skills, skill)
	}
	if evidence == nil {
		return k
	}
	seen := map[string]bool{}
	for _, id := range ids {
		for _, base := range catalog[id].Prerequisites {
			if seen[base] || slices.Contains(ids, base) {
				continue
			}
			seen[base] = true
			if len(evidence[base].FirstTry) > 0 {
				continue
			}
			skill := describe(base)
			skill.Notes = ""
			k.Unproven = append(k.Unproven, skill)
		}
	}
	return k
}

// coachKnowledge gathers what the coach should know about one exercise. A
// pack without a skill catalog still yields the skill ids and tool guidance.
func coachKnowledge(ctx context.Context, entry *scenario.CatalogEntry) agent.CoachKnowledge {
	ex := entry.Exercise
	catalog := map[string]pack.Skill{}
	if root, _ := pack.FindPackRoot(entry.Dir); root != "" {
		if loaded, err := pack.LoadSkillCatalog(root); err == nil {
			catalog = loaded
		}
	}
	ids := exerciseSkillIDs(ex)
	var evidence map[string]learner.Skill
	if len(ids) > 0 {
		if byName, ok := skillEvidence(ctx); ok {
			evidence = byName
		}
	}
	k := assembleCoachKnowledge(ids, catalog, evidence, localWorkspaceEnv(ex))
	if k.Packet {
		k.Tools = agent.InstalledToolVersions(ctx)
	}
	return k
}

// coachLearnerFile returns the learner file for the coach's MCP server when
// the exercise carries skill labels, so the tutor can read per-skill
// evidence. During an exam the learner tools stay off.
func coachLearnerFile(ex *scenario.Exercise) (string, bool) {
	if len(exerciseSkillIDs(ex)) == 0 {
		return "", false
	}
	path, err := lessonPath()
	if err != nil {
		return "", false
	}
	abs, err := absProgressPath(path)
	if err != nil {
		return "", false
	}
	return abs, true
}

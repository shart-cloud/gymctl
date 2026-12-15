package learning

import (
	"fmt"
	"sort"
	"strings"

	"gymctl/internal/scenario"
	"gymctl/internal/telemetry"
)

// NormalizeTopicKey normalizes tags, domains, objectives, and telemetry topics
// into a canonical lowercase hyphenated key.
func NormalizeTopicKey(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, "_", "-")
	s = strings.ReplaceAll(s, " ", "-")
	return s
}

func buildTelemetryMap(prof *telemetry.Profile) map[string]telemetry.TopicStats {
	if prof == nil || prof.TotalEvents <= 0 {
		return nil
	}
	telByTopic := make(map[string]telemetry.TopicStats)
	addTopics := func(list []telemetry.TopicStats) {
		for _, t := range list {
			key := NormalizeTopicKey(t.Topic)
			if key == "" {
				continue
			}
			if existing, ok := telByTopic[key]; !ok || t.Score < existing.Score || (t.Score == existing.Score && t.Topic < existing.Topic) {
				telByTopic[key] = t
			}
		}
	}
	addTopics(prof.StrongTopics)
	addTopics(prof.DevelopingTopics)
	addTopics(prof.WeakTopics)
	for _, t := range prof.SlowTopics {
		key := NormalizeTopicKey(t.Topic)
		if key == "" {
			continue
		}
		if existing, ok := telByTopic[key]; ok {
			if t.SlowCount > existing.SlowCount {
				existing.SlowCount = t.SlowCount
			}
			telByTopic[key] = existing
		} else {
			telByTopic[key] = t
		}
	}
	if len(telByTopic) == 0 {
		return nil
	}
	return telByTopic
}

func evaluateTelemetry(ex *scenario.Exercise, domain string, tel map[string]telemetry.TopicStats) (float64, string) {
	if ex == nil || len(tel) == 0 {
		return 0, ""
	}

	keySet := make(map[string]bool)
	add := func(raw string) {
		if k := NormalizeTopicKey(raw); k != "" {
			keySet[k] = true
		}
	}
	for _, tag := range ex.Spec.Tags {
		add(tag)
	}
	if ex.Metadata.GXObjective != "" {
		add(ex.Metadata.GXObjective)
		if ex.Metadata.Track != "" {
			add(ex.Metadata.Track + ":" + ex.Metadata.GXObjective)
		}
	}
	add(domain)

	// Allow clean slug matches on exercise name/title tokens (e.g. ipv6, silk, wireshark, ip-header).
	nameLower := strings.ToLower(ex.Metadata.Name + " " + ex.Metadata.Title)
	for topicKey := range tel {
		if len(topicKey) >= 4 && strings.Contains(nameLower, topicKey) {
			keySet[topicKey] = true
		}
	}

	// Sort candidate keys so equal-score and equal-SlowCount ties are 100% deterministic.
	keys := make([]string, 0, len(keySet))
	for k := range keySet {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var worst *telemetry.TopicStats
	var slowMatch *telemetry.TopicStats
	strongHits := 0
	matchedAny := false

	for _, k := range keys {
		st, ok := tel[k]
		if !ok {
			continue
		}
		matchedAny = true
		stCopy := st
		if worst == nil || stCopy.Score < worst.Score || (stCopy.Score == worst.Score && stCopy.Topic < worst.Topic) {
			worst = &stCopy
		}
		if stCopy.SlowCount > 0 && (slowMatch == nil || stCopy.SlowCount > slowMatch.SlowCount || (stCopy.SlowCount == slowMatch.SlowCount && stCopy.Topic < slowMatch.Topic)) {
			slowMatch = &stCopy
		}
		if stCopy.Strength == "strong" {
			strongHits++
		}
	}
	if !matchedAny || worst == nil {
		return 0, ""
	}

	boost := 0.0
	note := ""
	switch {
	case worst.Score < 55:
		boost += (60.0 - float64(worst.Score)) * 2.5
		note = fmt.Sprintf("weak %s (%d%%)", worst.Topic, worst.Score)
	case worst.Score < 75:
		boost += (75.0 - float64(worst.Score)) * 1.5
		note = fmt.Sprintf("speed/polish %s (%d%%)", worst.Topic, worst.Score)
	case strongHits > 0 && worst.Score >= 80:
		boost -= 35.0
	}

	if slowMatch != nil {
		boost += 45.0
		if note == "" {
			note = fmt.Sprintf("slow pace %s", slowMatch.Topic)
		} else {
			note += " + slow"
		}
	}
	return boost, note
}

package telemetry

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"sigs.k8s.io/yaml"
)

const Filename = "telemetry.yaml"

func Load(gymDir string) (*File, error) {
	path := filepath.Join(gymDir, Filename)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &File{Version: 1}, nil
		}
		return nil, fmt.Errorf("read telemetry: %w", err)
	}
	var f File
	if err := yaml.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("parse telemetry: %w", err)
	}
	if f.Version == 0 {
		f.Version = 1
	}
	return &f, nil
}

func Save(gymDir string, f *File) error {
	if err := os.MkdirAll(gymDir, 0o755); err != nil {
		return fmt.Errorf("create gym dir: %w", err)
	}
	if f.Version == 0 {
		f.Version = 1
	}
	data, err := yaml.Marshal(f)
	if err != nil {
		return fmt.Errorf("marshal telemetry: %w", err)
	}
	path := filepath.Join(gymDir, Filename)
	tmp, err := os.CreateTemp(gymDir, ".telemetry-*.yaml")
	if err != nil {
		return fmt.Errorf("write telemetry: %w", err)
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Record appends one event to ~/.gym/telemetry.yaml.
func Record(gymDir string, ev Event) error {
	f, err := Load(gymDir)
	if err != nil {
		return err
	}
	if strings.TrimSpace(ev.Timestamp) == "" {
		ev.Timestamp = time.Now().UTC().Format(time.RFC3339)
	}
	f.Events = append(f.Events, ev)
	return Save(gymDir, f)
}

// BuildProfile aggregates events into strong, developing, and weak topics so
// learners and agents know exactly what belongs on an exam cheat sheet.
func BuildProfile(events []Event, trackFilter string) *Profile {
	filter := strings.ToLower(strings.TrimSpace(trackFilter))

	type acc struct {
		topic        string
		kind         string
		passes       int
		fails        int
		hints        int
		coach        int
		slowCount    int
		durSum       int64
		durCount     int
		failedChecks map[string]int
		coachQs      []string
		exercises    map[string]bool
	}

	buckets := map[string]*acc{}
	getBucket := func(kind, topic string) *acc {
		key := kind + ":" + strings.ToLower(topic)
		if b, ok := buckets[key]; ok {
			return b
		}
		b := &acc{
			topic:        topic,
			kind:         kind,
			failedChecks: map[string]int{},
			exercises:    map[string]bool{},
		}
		buckets[key] = b
		return b
	}

	globalFailedChecks := map[string]int{}
	var recentCoach []string
	matchedEvents := 0

	for _, ev := range events {
		if filter != "" && !matchesTrackFilter(ev, filter) {
			continue
		}
		matchedEvents++

		// Collect topic targets for this event (meaningful technical tags + objective + domain).
		var targets []*acc
		for _, tag := range ev.Tags {
			clean := strings.ToLower(strings.TrimSpace(tag))
			if clean == "" || isMetaTag(clean, ev.Track) {
				continue
			}
			targets = append(targets, getBucket("tag", clean))
		}
		if obj := strings.TrimSpace(ev.Objective); obj != "" {
			label := obj
			if ev.Track != "" {
				label = fmt.Sprintf("%s:%s", strings.ToLower(ev.Track), obj)
			}
			targets = append(targets, getBucket("objective", label))
		}
		if dom := strings.TrimSpace(ev.Domain); dom != "" {
			targets = append(targets, getBucket("domain", dom))
		}
		if len(targets) == 0 && ev.Exercise != "" {
			targets = append(targets, getBucket("exercise", ev.Exercise))
		}

		for _, fc := range ev.FailedChecks {
			fc = strings.TrimSpace(fc)
			if fc != "" {
				globalFailedChecks[fc]++
			}
		}
		if ev.Kind == EventCoachUsed && strings.TrimSpace(ev.Note) != "" {
			recentCoach = append(recentCoach, strings.TrimSpace(ev.Note))
		}

		for _, b := range targets {
			if ev.Exercise != "" {
				b.exercises[ev.Exercise] = true
			}
			if ev.DurationSeconds > 0 {
				b.durSum += ev.DurationSeconds
				b.durCount++
				if ev.TargetSeconds > 0 && ev.DurationSeconds > ev.TargetSeconds {
					b.slowCount++
				}
			}
			switch ev.Kind {
			case EventCheckPass, EventQuizPass, EventExamPass:
				b.passes++
			case EventCheckFail, EventQuizFail, EventExamFail:
				b.fails++
				for _, fc := range ev.FailedChecks {
					if fc = strings.TrimSpace(fc); fc != "" {
						b.failedChecks[fc]++
					}
				}
			case EventHintUsed:
				b.hints++
			case EventCoachUsed:
				b.coach++
				if note := strings.TrimSpace(ev.Note); note != "" && len(b.coachQs) < 5 {
					b.coachQs = append(b.coachQs, note)
				}
			}
		}
	}

	profile := &Profile{
		Track:       trackFilter,
		TotalEvents: matchedEvents,
	}

	for _, b := range buckets {
		score := computeTopicScore(b.passes, b.fails, b.hints, b.coach, b.slowCount)
		strength := "developing"
		switch {
		case score >= 80 && b.passes > 0:
			strength = "strong"
		case score < 55:
			strength = "weak"
		}

		var avgSec int64
		if b.durCount > 0 {
			avgSec = b.durSum / int64(b.durCount)
		}

		stat := TopicStats{
			Topic:          b.topic,
			Kind:           b.kind,
			Strength:       strength,
			Score:          score,
			Passes:         b.passes,
			Fails:          b.fails,
			HintsUsed:      b.hints,
			CoachTurns:     b.coach,
			AvgSeconds:     avgSec,
			FailedChecks:   topKeys(b.failedChecks, 5),
			CoachQuestions: b.coachQs,
			Exercises:      sortedBoolKeys(b.exercises),
		}

		switch strength {
		case "weak":
			profile.WeakTopics = append(profile.WeakTopics, stat)
		case "strong":
			profile.StrongTopics = append(profile.StrongTopics, stat)
		default:
			profile.DevelopingTopics = append(profile.DevelopingTopics, stat)
		}
	}

	// Weak topics: lowest score first (worst pain points at top).
	sort.Slice(profile.WeakTopics, func(i, j int) bool {
		if profile.WeakTopics[i].Score != profile.WeakTopics[j].Score {
			return profile.WeakTopics[i].Score < profile.WeakTopics[j].Score
		}
		return profile.WeakTopics[i].Topic < profile.WeakTopics[j].Topic
	})
	sort.Slice(profile.DevelopingTopics, func(i, j int) bool {
		if profile.DevelopingTopics[i].Score != profile.DevelopingTopics[j].Score {
			return profile.DevelopingTopics[i].Score < profile.DevelopingTopics[j].Score
		}
		return profile.DevelopingTopics[i].Topic < profile.DevelopingTopics[j].Topic
	})
	// Strong topics: highest score first.
	sort.Slice(profile.StrongTopics, func(i, j int) bool {
		if profile.StrongTopics[i].Score != profile.StrongTopics[j].Score {
			return profile.StrongTopics[i].Score > profile.StrongTopics[j].Score
		}
		return profile.StrongTopics[i].Topic < profile.StrongTopics[j].Topic
	})

	profile.TopFailedChecks = topKeys(globalFailedChecks, 8)
	if len(recentCoach) > 8 {
		recentCoach = recentCoach[len(recentCoach)-8:]
	}
	profile.RecentCoachTopics = recentCoach
	return profile
}

func computeTopicScore(passes, fails, hints, coach, slow int) int {
	pos := float64(passes) * 1.0
	neg := float64(fails)*1.1 + float64(hints)*0.55 + float64(coach)*0.45 + float64(slow)*0.35
	total := pos + neg
	if total == 0 {
		return 50
	}
	raw := (pos / total) * 100.0
	return int(math.Round(math.Max(0, math.Min(100, raw))))
}

func matchesTrackFilter(ev Event, filter string) bool {
	if strings.EqualFold(ev.Track, filter) {
		return true
	}
	// Crosswalk convenience: filtering by "gx-ia" includes "sec503" signals.
	if filter == "gx-ia" && strings.EqualFold(ev.Track, "sec503") {
		return true
	}
	if filter == "cka" && strings.HasPrefix(strings.ToLower(ev.Track), "k8s") {
		return true
	}
	return false
}

func isMetaTag(tag, track string) bool {
	if strings.EqualFold(tag, track) {
		return true
	}
	for _, prefix := range []string{"gx-ia-d", "gx-cs-d", "cks-", "sec503"} {
		if strings.HasPrefix(tag, prefix) {
			return true
		}
	}
	return tag == "gx-ia" || tag == "gx-cs" || tag == "cks" || tag == "cka"
}

func topKeys(counts map[string]int, limit int) []string {
	type kv struct {
		k string
		v int
	}
	list := make([]kv, 0, len(counts))
	for k, v := range counts {
		list = append(list, kv{k, v})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].v != list[j].v {
			return list[i].v > list[j].v
		}
		return list[i].k < list[j].k
	})
	if len(list) > limit {
		list = list[:limit]
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		out = append(out, item.k)
	}
	return out
}

func sortedBoolKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

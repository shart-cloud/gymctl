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

	"gymctl/internal/statefile"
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
	if err := statefile.WriteAtomic(filepath.Join(gymDir, Filename), data, 0o644); err != nil {
		return fmt.Errorf("write telemetry: %w", err)
	}
	return nil
}

// update runs one load-modify-save cycle under the telemetry file's lock.
// The CLI, the cockpit and the MCP server all record events; each rewrites
// the whole file, so without the lock the later save drops the other's
// event. A fn that reports no change saves nothing.
func update(gymDir string, fn func(*File) (changed bool)) error {
	unlock, err := statefile.Lock(filepath.Join(gymDir, Filename))
	if err != nil {
		return err
	}
	defer unlock()
	f, err := Load(gymDir)
	if err != nil {
		return err
	}
	if !fn(f) {
		return nil
	}
	return Save(gymDir, f)
}

// Record appends one event to ~/.gym/telemetry.yaml.
func Record(gymDir string, ev Event) error {
	if strings.TrimSpace(ev.Timestamp) == "" {
		ev.Timestamp = time.Now().UTC().Format(time.RFC3339)
	}
	return update(gymDir, func(f *File) bool {
		f.Events = append(f.Events, ev)
		return true
	})
}

// SeedBaseline replaces any previous baseline events matching (track, source)
// and records the supplied baseline ratings into ~/.gym/telemetry.yaml.
func SeedBaseline(gymDir, track, source string, entries []BaselineEntry) error {
	return update(gymDir, func(f *File) bool {
		seedBaseline(f, track, source, entries)
		return true
	})
}

func seedBaseline(f *File, track, source string, entries []BaselineEntry) {
	track = strings.ToLower(strings.TrimSpace(track))
	source = strings.TrimSpace(source)
	if source == "" {
		source = "manual-baseline"
	}

	filtered := make([]Event, 0, len(f.Events)+len(entries))
	for _, ev := range f.Events {
		if ev.Kind == EventBaseline && strings.EqualFold(ev.Track, track) && strings.EqualFold(ev.Source, source) {
			continue
		}
		filtered = append(filtered, ev)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	for _, entry := range entries {
		maxR := entry.MaxRating
		if maxR <= 0 {
			maxR = 5
		}
		rating := entry.Rating
		if rating < 0 {
			rating = 0
		}
		if rating > maxR {
			rating = maxR
		}
		tags := make([]string, 0, len(entry.Tags)+1)
		for _, t := range entry.Tags {
			if clean := strings.ToLower(strings.TrimSpace(t)); clean != "" {
				tags = append(tags, clean)
			}
		}
		if len(tags) == 0 && strings.TrimSpace(entry.Topic) != "" && strings.TrimSpace(entry.Domain) == "" && strings.TrimSpace(entry.Objective) == "" {
			tags = append(tags, strings.ToLower(strings.TrimSpace(entry.Topic)))
		}
		filtered = append(filtered, Event{
			Timestamp: now,
			Kind:      EventBaseline,
			Track:     track,
			Domain:    strings.TrimSpace(entry.Domain),
			Objective: strings.TrimSpace(entry.Objective),
			Tags:      tags,
			Source:    source,
			Rating:    rating,
			MaxRating: maxR,
			Note:      strings.TrimSpace(entry.Note),
		})
	}
	f.Events = filtered
}

// ClearBaseline removes baseline events matching track (and optionally source).
func ClearBaseline(gymDir, track, source string) (int, error) {
	removed := 0
	err := update(gymDir, func(f *File) bool {
		kept := make([]Event, 0, len(f.Events))
		for _, ev := range f.Events {
			if ev.Kind == EventBaseline &&
				(track == "" || strings.EqualFold(ev.Track, track)) &&
				(source == "" || strings.EqualFold(ev.Source, source)) {
				removed++
				continue
			}
			kept = append(kept, ev)
		}
		f.Events = kept
		return removed > 0
	})
	if err != nil {
		return 0, err
	}
	return removed, nil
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
		basePos      float64
		baseNeg      float64
		baseline     string
		durSum       int64
		targetSum    int64
		durCount     int
		targetCount  int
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
				if ev.TargetSeconds > 0 {
					b.targetSum += ev.TargetSeconds
					b.targetCount++
					if ev.DurationSeconds > ev.TargetSeconds {
						b.slowCount++
					}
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
			case EventBaseline:
				maxR := ev.MaxRating
				if maxR <= 0 {
					maxR = 5
				}
				r := float64(ev.Rating) / float64(maxR)
				if r < 0 {
					r = 0
				}
				if r > 1 {
					r = 1
				}
				const baselineWeight = 3.0
				b.basePos += r * baselineWeight
				b.baseNeg += (1.0 - r) * baselineWeight
				b.baseline = fmt.Sprintf("%d/%d", ev.Rating, maxR)
			}
		}
	}

	profile := &Profile{
		Track:       trackFilter,
		TotalEvents: matchedEvents,
	}

	for _, b := range buckets {
		score := computeTopicScore(b.passes, b.fails, b.hints, b.coach, b.slowCount, b.basePos, b.baseNeg)
		strength := "developing"
		switch {
		case score >= 80 && (b.passes > 0 || b.basePos >= 2.3):
			strength = "strong"
		case score < 55:
			strength = "weak"
		}

		var avgSec int64
		if b.durCount > 0 {
			avgSec = b.durSum / int64(b.durCount)
		}
		var avgTarget int64
		if b.targetCount > 0 {
			avgTarget = b.targetSum / int64(b.targetCount)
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
			SlowCount:      b.slowCount,
			AvgSeconds:     avgSec,
			TargetSeconds:  avgTarget,
			Baseline:       b.baseline,
			FailedChecks:   topKeys(b.failedChecks, 5),
			CoachQuestions: b.coachQs,
			Exercises:      sortedBoolKeys(b.exercises),
		}

		if b.slowCount > 0 || (avgTarget > 0 && avgSec > avgTarget) {
			profile.SlowTopics = append(profile.SlowTopics, stat)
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
	sort.Slice(profile.SlowTopics, func(i, j int) bool {
		if profile.SlowTopics[i].SlowCount != profile.SlowTopics[j].SlowCount {
			return profile.SlowTopics[i].SlowCount > profile.SlowTopics[j].SlowCount
		}
		return profile.SlowTopics[i].AvgSeconds > profile.SlowTopics[j].AvgSeconds
	})

	profile.TopFailedChecks = topKeys(globalFailedChecks, 8)
	if len(recentCoach) > 8 {
		recentCoach = recentCoach[len(recentCoach)-8:]
	}
	profile.RecentCoachTopics = recentCoach
	return profile
}

func computeTopicScore(passes, fails, hints, coach, slow int, basePos, baseNeg float64) int {
	pos := float64(passes)*1.0 + basePos
	neg := float64(fails)*1.1 + float64(hints)*0.55 + float64(coach)*0.45 + float64(slow)*0.35 + baseNeg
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

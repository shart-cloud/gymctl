package arcade

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"gymctl/internal/telemetry"
)

const (
	DefaultRecentLimit = 10
	// TrendWindow is the most runs in each half of the improvement comparison.
	TrendWindow = 5
)

// ProgressOptions configures how arcade progress is filtered and summarized.
type ProgressOptions struct {
	Activity    string
	RecentLimit int
	// LearnerState is the learner history path. A *.db path means runs are
	// read from that SQLite database; anything else reads arcade.yaml.
	LearnerState string
}

// Accuracy reports exact hit/attempt counts and a rounded percentage.
// Percent is nil whenever Attempts is 0 so unattempted metrics are never
// misrepresented as 0% or 100%.
type Accuracy struct {
	Correct  int  `json:"correct"`
	Attempts int  `json:"attempts"`
	Percent  *int `json:"percent"`
}

// NewAccuracy builds an Accuracy value from raw counts.
func NewAccuracy(correct, attempts int) Accuracy {
	if correct < 0 {
		correct = 0
	}
	if attempts < 0 {
		attempts = 0
	}
	if correct > attempts {
		correct = attempts
	}
	acc := Accuracy{
		Correct:  correct,
		Attempts: attempts,
	}
	if attempts > 0 {
		pct := int(math.Round(float64(correct) * 100.0 / float64(attempts)))
		acc.Percent = &pct
	}
	return acc
}

// PersonalBests captures verified personal highs across recorded arcade runs.
type PersonalBests struct {
	BestScore          int    `json:"bestScore"`
	BestScoreActivity  string `json:"bestScoreActivity,omitempty"`
	BestScoreAt        string `json:"bestScoreAt,omitempty"`
	BestScoreSource    string `json:"bestScoreSource,omitempty"`
	BestPacketsCleared int    `json:"bestPacketsCleared"`
	BestCombo          int    `json:"bestCombo"`
	BestLevel          int    `json:"bestLevel"`
}

// ActivitySummary summarizes recorded practice for one arcade activity.
type ActivitySummary struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Runs           int      `json:"runs"`
	BestScore      int      `json:"bestScore"`
	BestPackets    int      `json:"bestPackets"`
	BestCombo      int      `json:"bestCombo"`
	BestLevel      int      `json:"bestLevel"`
	PacketsCleared int      `json:"packetsCleared"`
	SeamAccuracy   Accuracy `json:"seamAccuracy"`
	FieldAccuracy  Accuracy `json:"fieldAccuracy"`
	LastPlayedAt   string   `json:"lastPlayedAt,omitempty"`
}

// RecentRun represents one deduplicated practice run in the recent history list.
type RecentRun struct {
	ID             string    `json:"id,omitempty"`
	Activity       string    `json:"activity"`
	Entrypoint     string    `json:"entrypoint,omitempty"`
	CompletedAt    string    `json:"completedAt"`
	Topic          string    `json:"topic,omitempty"`
	Topics         []string  `json:"topics,omitempty"`
	Score          int       `json:"score"`
	PacketsCleared int       `json:"packetsCleared"`
	Level          int       `json:"level"`
	BestCombo      int       `json:"bestCombo"`
	SeamAccuracy   *Accuracy `json:"seamAccuracy,omitempty"`
	FieldAccuracy  *Accuracy `json:"fieldAccuracy,omitempty"`
	HintsUsed      int       `json:"hintsUsed,omitempty"`
	ElapsedSeconds int64     `json:"elapsedSeconds,omitempty"`
	Reason         string    `json:"reason,omitempty"`
	BlindMode      bool      `json:"blindMode,omitempty"`
	PCAP           bool      `json:"pcap,omitempty"`
	Source         string    `json:"source"`
}

// WindowStats summarizes one window of runs for the improvement comparison.
type WindowStats struct {
	Runs          int      `json:"runs"`
	AverageScore  int      `json:"averageScore"`
	SeamAccuracy  Accuracy `json:"seamAccuracy"`
	FieldAccuracy Accuracy `json:"fieldAccuracy"`
}

// Trend compares the newest runs with the same number of runs just before
// them. It is nil until there are at least two runs to compare.
type Trend struct {
	Recent   WindowStats `json:"recent"`
	Previous WindowStats `json:"previous"`
}

// ProgressReport is the offline arcade progress snapshot rendered as text or JSON.
type ProgressReport struct {
	Offline               bool              `json:"offline"`
	CountsTowardExercises bool              `json:"countsTowardExercises"`
	CountsTowardReadiness bool              `json:"countsTowardReadiness"`
	ActivityFilter        string            `json:"activityFilter,omitempty"`
	HasData               bool              `json:"hasData"`
	TotalRuns             int               `json:"totalRuns"`
	TotalPacketsCleared   int               `json:"totalPacketsCleared"`
	TotalSeconds          int64             `json:"totalSeconds"`
	Bests                 PersonalBests     `json:"bests"`
	SeamAccuracy          Accuracy          `json:"seamAccuracy"`
	FieldAccuracy         Accuracy          `json:"fieldAccuracy"`
	Activities            []ActivitySummary `json:"activities,omitempty"`
	Trend                 *Trend            `json:"trend,omitempty"`
	Recent                []RecentRun       `json:"recent,omitempty"`
	RecentLimit           int               `json:"recentLimit"`
	Notes                 []string          `json:"notes,omitempty"`
}

// LoadProgress reads offline arcade state without creating or modifying any
// files or databases.
func LoadProgress(gymDir string, opts ProgressOptions) (*ProgressReport, error) {
	arcadeFile, err := LoadRuns(gymDir, opts.LearnerState)
	if err != nil {
		return nil, err
	}

	var notes []string
	telFile, telErr := telemetry.Load(gymDir)
	if telErr != nil {
		notes = append(notes, fmt.Sprintf("Legacy telemetry %s could not be read: %v", telemetry.Filename, telErr))
		telFile = nil
	}

	hexBest := LoadHexBest(gymDir)
	report, err := BuildProgress(arcadeFile, telFile, hexBest, opts)
	if err != nil {
		return nil, err
	}
	report.Notes = append(notes, report.Notes...)
	return report, nil
}

type mergedRun struct {
	record RunRecord
	source string
	ts     time.Time
}

type runFingerprint struct {
	completedAt    string
	score          int
	packetsCleared int
	level          int
	bestCombo      int
	fieldsCorrect  int
	fieldsAnswered int
	reason         string
}

func fingerprintFor(r RunRecord) runFingerprint {
	return runFingerprint{
		completedAt:    strings.TrimSpace(r.CompletedAt),
		score:          r.Score,
		packetsCleared: r.PacketsCleared,
		level:          r.Level,
		bestCombo:      r.BestCombo,
		fieldsCorrect:  r.FieldsCorrect,
		fieldsAnswered: r.FieldsAnswered,
		reason:         strings.TrimSpace(r.Reason),
	}
}

// BuildProgress deterministically merges durable arcade runs, non-duplicate
// legacy telemetry run summaries, and the legacy hex_best high score without
// double-counting.
func BuildProgress(file *File, tel *telemetry.File, hexBest int, opts ProgressOptions) (*ProgressReport, error) {
	filterActivity := ""
	if raw := strings.TrimSpace(opts.Activity); raw != "" {
		canon, ok := NormalizeActivity(raw)
		if !ok {
			return nil, fmt.Errorf("unknown arcade activity %q (available: %s, %s)", raw, ActivitySeamSweep, ActivityFields)
		}
		filterActivity = canon
	}

	recentLimit := opts.RecentLimit
	if recentLimit <= 0 {
		recentLimit = DefaultRecentLimit
	}

	seenIDs := map[string]bool{}
	seenFingerprints := map[runFingerprint]int{}
	merged := make([]mergedRun, 0)

	if file != nil {
		for _, r := range file.Runs {
			if r.ID != "" {
				if seenIDs[r.ID] {
					continue
				}
				seenIDs[r.ID] = true
			}
			if canon, ok := NormalizeActivity(r.Activity); ok {
				r.Activity = canon
			} else if strings.TrimSpace(r.Activity) == "" {
				r.Activity = ActivitySeamSweep
			}
			seenFingerprints[fingerprintFor(r)]++
			merged = append(merged, mergedRun{
				record: r,
				source: SourceArcade,
				ts:     parseTimestamp(r.CompletedAt),
			})
		}
	}

	if tel != nil {
		for _, ev := range tel.Events {
			if ev.Exercise != "hex-arcade-run" {
				continue
			}
			if strings.HasPrefix(ev.Source, TelemetrySourcePrefix) {
				id := strings.TrimPrefix(ev.Source, TelemetrySourcePrefix)
				if id != "" {
					if seenIDs[id] {
						continue
					}
					seenIDs[id] = true
				}
			}
			rec, ok := parseLegacyTelemetryRun(ev)
			if !ok {
				continue
			}
			fp := fingerprintFor(rec)
			if seenFingerprints[fp] > 0 {
				seenFingerprints[fp]--
				continue
			}
			merged = append(merged, mergedRun{
				record: rec,
				source: SourceTelemetry,
				ts:     parseTimestamp(rec.CompletedAt),
			})
		}
	}

	filtered := make([]mergedRun, 0, len(merged))
	for _, m := range merged {
		if filterActivity != "" && m.record.Activity != filterActivity {
			continue
		}
		filtered = append(filtered, m)
	}

	sort.Slice(filtered, func(i, j int) bool {
		if !filtered[i].ts.Equal(filtered[j].ts) {
			return filtered[i].ts.After(filtered[j].ts)
		}
		if filtered[i].record.CompletedAt != filtered[j].record.CompletedAt {
			return filtered[i].record.CompletedAt > filtered[j].record.CompletedAt
		}
		if filtered[i].record.ID != filtered[j].record.ID {
			return filtered[i].record.ID > filtered[j].record.ID
		}
		return filtered[i].record.Score > filtered[j].record.Score
	})

	report := &ProgressReport{
		Offline:               true,
		CountsTowardExercises: false,
		CountsTowardReadiness: false,
		ActivityFilter:        filterActivity,
		RecentLimit:           recentLimit,
	}

	type actAgg struct {
		id             string
		runs           int
		bestScore      int
		bestPackets    int
		bestCombo      int
		bestLevel      int
		packetsCleared int
		seamsLocked    int
		seamAttempts   int
		fieldsCorrect  int
		fieldsAnswered int
		lastPlayedAt   string
	}
	byActivity := map[string]*actAgg{}

	totalSeamsLocked := 0
	totalSeamAttempts := 0
	totalFieldsCorrect := 0
	totalFieldsAnswered := 0

	for _, m := range filtered {
		r := m.record
		report.TotalRuns++
		report.TotalPacketsCleared += r.PacketsCleared
		report.TotalSeconds += r.ElapsedSeconds

		seamAttempts := r.SeamsLocked + r.WrongSeams
		totalSeamsLocked += r.SeamsLocked
		totalSeamAttempts += seamAttempts
		totalFieldsCorrect += r.FieldsCorrect
		totalFieldsAnswered += r.FieldsAnswered

		if r.Score > report.Bests.BestScore {
			report.Bests.BestScore = r.Score
			report.Bests.BestScoreActivity = r.Activity
			report.Bests.BestScoreAt = r.CompletedAt
			report.Bests.BestScoreSource = m.source
		}
		if r.PacketsCleared > report.Bests.BestPacketsCleared {
			report.Bests.BestPacketsCleared = r.PacketsCleared
		}
		if r.BestCombo > report.Bests.BestCombo {
			report.Bests.BestCombo = r.BestCombo
		}
		if r.Level > report.Bests.BestLevel {
			report.Bests.BestLevel = r.Level
		}

		agg, ok := byActivity[r.Activity]
		if !ok {
			agg = &actAgg{id: r.Activity}
			byActivity[r.Activity] = agg
		}
		agg.runs++
		agg.packetsCleared += r.PacketsCleared
		agg.seamsLocked += r.SeamsLocked
		agg.seamAttempts += seamAttempts
		agg.fieldsCorrect += r.FieldsCorrect
		agg.fieldsAnswered += r.FieldsAnswered
		if r.Score > agg.bestScore {
			agg.bestScore = r.Score
		}
		if r.PacketsCleared > agg.bestPackets {
			agg.bestPackets = r.PacketsCleared
		}
		if r.BestCombo > agg.bestCombo {
			agg.bestCombo = r.BestCombo
		}
		if r.Level > agg.bestLevel {
			agg.bestLevel = r.Level
		}
		if agg.lastPlayedAt == "" {
			agg.lastPlayedAt = r.CompletedAt
		}
	}

	report.SeamAccuracy = NewAccuracy(totalSeamsLocked, totalSeamAttempts)
	report.FieldAccuracy = NewAccuracy(totalFieldsCorrect, totalFieldsAnswered)

	if hexBest > 0 && (filterActivity == "" || filterActivity == ActivitySeamSweep) {
		if hexBest > report.Bests.BestScore {
			report.Bests.BestScore = hexBest
			report.Bests.BestScoreActivity = ActivitySeamSweep
			report.Bests.BestScoreAt = ""
			report.Bests.BestScoreSource = SourceHexBest
			report.Notes = append(report.Notes, "Personal best score comes from legacy ~/.gym/hex_best without a matching run record.")
		}
		if agg, ok := byActivity[ActivitySeamSweep]; ok && hexBest > agg.bestScore {
			agg.bestScore = hexBest
		}
	}

	if len(byActivity) > 0 {
		keys := make([]string, 0, len(byActivity))
		for k := range byActivity {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			oi, oj := activitySortOrder(keys[i]), activitySortOrder(keys[j])
			if oi != oj {
				return oi < oj
			}
			return keys[i] < keys[j]
		})
		report.Activities = make([]ActivitySummary, 0, len(keys))
		for _, k := range keys {
			agg := byActivity[k]
			report.Activities = append(report.Activities, ActivitySummary{
				ID:             agg.id,
				Name:           ActivityName(agg.id),
				Runs:           agg.runs,
				BestScore:      agg.bestScore,
				BestPackets:    agg.bestPackets,
				BestCombo:      agg.bestCombo,
				BestLevel:      agg.bestLevel,
				PacketsCleared: agg.packetsCleared,
				SeamAccuracy:   NewAccuracy(agg.seamsLocked, agg.seamAttempts),
				FieldAccuracy:  NewAccuracy(agg.fieldsCorrect, agg.fieldsAnswered),
				LastPlayedAt:   agg.lastPlayedAt,
			})
		}
	}

	limit := min(len(filtered), recentLimit)
	if limit > 0 {
		report.Recent = make([]RecentRun, 0, limit)
		for _, m := range filtered[:limit] {
			r := m.record
			var seamAcc *Accuracy
			if r.SeamsLocked+r.WrongSeams > 0 {
				a := NewAccuracy(r.SeamsLocked, r.SeamsLocked+r.WrongSeams)
				seamAcc = &a
			}
			var fieldAcc *Accuracy
			if r.FieldsAnswered > 0 {
				a := NewAccuracy(r.FieldsCorrect, r.FieldsAnswered)
				fieldAcc = &a
			}
			report.Recent = append(report.Recent, RecentRun{
				ID:             r.ID,
				Activity:       r.Activity,
				Entrypoint:     r.Entrypoint,
				CompletedAt:    r.CompletedAt,
				Topic:          r.Topic,
				Topics:         r.Topics,
				Score:          r.Score,
				PacketsCleared: r.PacketsCleared,
				Level:          r.Level,
				BestCombo:      r.BestCombo,
				SeamAccuracy:   seamAcc,
				FieldAccuracy:  fieldAcc,
				HintsUsed:      r.HintsUsed,
				ElapsedSeconds: r.ElapsedSeconds,
				Reason:         r.Reason,
				BlindMode:      r.BlindMode,
				PCAP:           r.PCAP,
				Source:         m.source,
			})
		}
	}

	report.Trend = buildTrend(filtered)
	report.HasData = report.TotalRuns > 0 || report.Bests.BestScore > 0
	return report, nil
}

// buildTrend splits newest-first runs into two equal windows of at most
// TrendWindow runs each: the newest runs and the runs just before them.
func buildTrend(newestFirst []mergedRun) *Trend {
	k := min(TrendWindow, len(newestFirst)/2)
	if k == 0 {
		return nil
	}
	return &Trend{
		Recent:   windowStats(newestFirst[:k]),
		Previous: windowStats(newestFirst[k : 2*k]),
	}
}

func windowStats(runs []mergedRun) WindowStats {
	var score, seams, seamAttempts, fields, fieldAttempts int
	for _, m := range runs {
		r := m.record
		score += r.Score
		seams += r.SeamsLocked
		seamAttempts += r.SeamsLocked + r.WrongSeams
		fields += r.FieldsCorrect
		fieldAttempts += r.FieldsAnswered
	}
	return WindowStats{
		Runs:          len(runs),
		AverageScore:  int(math.Round(float64(score) / float64(len(runs)))),
		SeamAccuracy:  NewAccuracy(seams, seamAttempts),
		FieldAccuracy: NewAccuracy(fields, fieldAttempts),
	}
}

func activitySortOrder(id string) int {
	switch id {
	case ActivitySeamSweep:
		return 0
	case ActivityFields:
		return 1
	default:
		return 2
	}
}

func parseTimestamp(raw string) time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC()
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC()
	}
	return time.Time{}
}

// parseLegacyTelemetryRun extracts a RunRecord from a historical hex-arcade-run
// event in ~/.gym/telemetry.yaml.
// Note format: "score=1200 packets=2 level=1 best_combo=5 fields=3/4 reason=HULL BREACH"
func parseLegacyTelemetryRun(ev telemetry.Event) (RunRecord, bool) {
	note := strings.TrimSpace(ev.Note)
	if note == "" {
		return RunRecord{}, false
	}

	reason := ""
	head := note
	if idx := strings.Index(note, "reason="); idx >= 0 {
		reason = strings.TrimSpace(note[idx+len("reason="):])
		head = strings.TrimSpace(note[:idx])
	}

	rec := RunRecord{
		Activity:       ActivitySeamSweep,
		Entrypoint:     "hex",
		CompletedAt:    strings.TrimSpace(ev.Timestamp),
		Track:          strings.TrimSpace(ev.Track),
		ElapsedSeconds: max(int64(0), ev.DurationSeconds),
		Reason:         reason,
	}
	if strings.HasPrefix(ev.Source, TelemetrySourcePrefix) {
		rec.ID = strings.TrimPrefix(ev.Source, TelemetrySourcePrefix)
	}

	var topics []string
	for _, tag := range ev.Tags {
		clean := strings.ToLower(strings.TrimSpace(tag))
		switch clean {
		case "", "seamsweep", "hex-decode":
			continue
		case ActivityFields, "field-quiz":
			rec.Activity = ActivityFields
			continue
		default:
			topics = append(topics, clean)
		}
	}
	rec.Topics = cleanTopics(topics)

	parsedAny := false
	for _, tok := range strings.Fields(head) {
		k, v, ok := strings.Cut(tok, "=")
		if !ok {
			continue
		}
		switch k {
		case "activity":
			if canon, valid := NormalizeActivity(v); valid {
				rec.Activity = canon
			}
		case "score":
			if n, err := strconv.Atoi(v); err == nil && n >= 0 {
				rec.Score = n
				parsedAny = true
			}
		case "packets":
			if n, err := strconv.Atoi(v); err == nil && n >= 0 {
				rec.PacketsCleared = n
				parsedAny = true
			}
		case "level":
			if n, err := strconv.Atoi(v); err == nil && n >= 0 {
				rec.Level = n
				parsedAny = true
			}
		case "best_combo":
			if n, err := strconv.Atoi(v); err == nil && n >= 0 {
				rec.BestCombo = n
				parsedAny = true
			}
		case "fields":
			if left, right, slash := strings.Cut(v, "/"); slash {
				c, err1 := strconv.Atoi(left)
				a, err2 := strconv.Atoi(right)
				if err1 == nil && err2 == nil && c >= 0 && a >= 0 {
					if c > a {
						c = a
					}
					rec.FieldsCorrect = c
					rec.FieldsAnswered = a
					parsedAny = true
				}
			}
		}
	}
	if !parsedAny {
		return RunRecord{}, false
	}
	return rec, true
}

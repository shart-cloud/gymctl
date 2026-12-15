package arcade

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"sigs.k8s.io/yaml"

	"gymctl/internal/hexdrill"
)

const (
	CurrentVersion        = 1
	Filename              = "arcade.yaml"
	HexBestFilename       = "hex_best"
	TelemetrySourcePrefix = "arcade:"

	ActivitySeamSweep = "seamsweep"
	ActivityFields    = "fields"

	SourceArcade    = "arcade"
	SourceTelemetry = "telemetry"
	SourceHexBest   = "hex_best"
)

// ActivityInfo describes one playable offline hex arcade training activity.
type ActivityInfo struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Command       string   `json:"command"`
	CompatCommand string   `json:"compatCommand,omitempty"`
	Aliases       []string `json:"aliases,omitempty"`
	Description   string   `json:"description"`
	Topics        []string `json:"topics,omitempty"`
}

// Catalog returns the built-in original hex training activities.
func Catalog() []ActivityInfo {
	topics := append([]string{"adaptive"}, hexdrill.AvailableTopics...)
	return []ActivityInfo{
		{
			ID:            ActivitySeamSweep,
			Name:          "SEAMSWEEP",
			Command:       "gymctl arcade hex",
			CompatCommand: "gymctl hex",
			Aliases:       []string{"hex", "seams", "dissect"},
			Description:   "Hex packet seam-carving and layer-stack survival (with built-in Field Atlas and Field Quiz)",
			Topics:        topics,
		},
		{
			ID:          ActivityFields,
			Name:        "Field Quiz",
			Command:     "gymctl arcade fields",
			Aliases:     []string{"field-quiz", "decode"},
			Description: "Manual protocol header field extraction over raw packet hex",
			Topics:      topics,
		},
	}
}

// NormalizeActivity maps an activity name or alias to its canonical activity ID.
func NormalizeActivity(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case ActivitySeamSweep, "hex", "seams", "dissect":
		return ActivitySeamSweep, true
	case ActivityFields, "field-quiz", "field_quiz", "decode":
		return ActivityFields, true
	default:
		return "", false
	}
}

// ActivityName returns the display name for a canonical or raw activity ID.
func ActivityName(id string) string {
	canon, ok := NormalizeActivity(id)
	if !ok {
		return strings.TrimSpace(id)
	}
	for _, item := range Catalog() {
		if item.ID == canon {
			return item.Name
		}
	}
	return canon
}

// File persists durable offline arcade run records at ~/.gym/arcade.yaml.
// It is intentionally separate from ~/.gym/progress.yaml and ~/.gym/progress.db
// so arcade practice never creates exercise passes or inflates exam readiness.
type File struct {
	Version int         `yaml:"version" json:"version"`
	Runs    []RunRecord `yaml:"runs,omitempty" json:"runs,omitempty"`
}

// RunRecord stores aggregate counts and timing for one finished arcade run.
// Raw user answers and decoded packet values are never persisted.
type RunRecord struct {
	ID             string   `yaml:"id" json:"id"`
	Activity       string   `yaml:"activity" json:"activity"`
	Entrypoint     string   `yaml:"entrypoint,omitempty" json:"entrypoint,omitempty"`
	CompletedAt    string   `yaml:"completedAt" json:"completedAt"`
	Track          string   `yaml:"track,omitempty" json:"track,omitempty"`
	Topic          string   `yaml:"topic,omitempty" json:"topic,omitempty"`
	Topics         []string `yaml:"topics,omitempty" json:"topics,omitempty"`
	Seed           int64    `yaml:"seed,omitempty" json:"seed,omitempty"`
	BlindMode      bool     `yaml:"blindMode,omitempty" json:"blindMode,omitempty"`
	PCAP           bool     `yaml:"pcap,omitempty" json:"pcap,omitempty"`
	Score          int      `yaml:"score" json:"score"`
	PacketsCleared int      `yaml:"packetsCleared" json:"packetsCleared"`
	Level          int      `yaml:"level" json:"level"`
	BestCombo      int      `yaml:"bestCombo" json:"bestCombo"`
	SeamsLocked    int      `yaml:"seamsLocked" json:"seamsLocked"`
	WrongSeams     int      `yaml:"wrongSeams" json:"wrongSeams"`
	FieldsCorrect  int      `yaml:"fieldsCorrect" json:"fieldsCorrect"`
	FieldsAnswered int      `yaml:"fieldsAnswered" json:"fieldsAnswered"`
	HintsUsed      int      `yaml:"hintsUsed,omitempty" json:"hintsUsed,omitempty"`
	Hull           int      `yaml:"hull" json:"hull"`
	MaxHull        int      `yaml:"maxHull" json:"maxHull"`
	DamageTaken    int      `yaml:"damageTaken,omitempty" json:"damageTaken,omitempty"`
	Breaches       int      `yaml:"breaches,omitempty" json:"breaches,omitempty"`
	ElapsedSeconds int64    `yaml:"elapsedSeconds,omitempty" json:"elapsedSeconds,omitempty"`
	Reason         string   `yaml:"reason,omitempty" json:"reason,omitempty"`
}

// HasActivity reports whether any practice interaction occurred during the run.
// Immediate untouched quits return false so opening and closing the screen does
// not pollute recent practice or run totals.
func (r RunRecord) HasActivity() bool {
	return r.Score > 0 ||
		r.PacketsCleared > 0 ||
		r.SeamsLocked > 0 ||
		r.WrongSeams > 0 ||
		r.FieldsAnswered > 0 ||
		r.HintsUsed > 0 ||
		r.DamageTaken > 0 ||
		r.Breaches > 0
}

// NewRunID constructs a unique, sortable arcade run identifier.
func NewRunID(now time.Time, seq uint64) string {
	ts := now.UTC().Format("20060102T150405.000000000Z")
	if seq > 0 {
		return fmt.Sprintf("arcade-%s-%d", ts, seq)
	}
	return "arcade-" + ts
}

// RunRecordFromSummary converts a finished hexdrill RunSummary into a durable
// arcade RunRecord.
func RunRecordFromSummary(id, entrypoint, track string, completedAt time.Time, s hexdrill.RunSummary) RunRecord {
	activity, ok := NormalizeActivity(s.Activity)
	if !ok {
		activity = ActivitySeamSweep
	}
	topics := cleanTopics(s.Topics)
	elapsed := s.ElapsedSeconds
	if elapsed < 0 {
		elapsed = 0
	}
	return RunRecord{
		ID:             strings.TrimSpace(id),
		Activity:       activity,
		Entrypoint:     strings.TrimSpace(entrypoint),
		CompletedAt:    completedAt.UTC().Format(time.RFC3339),
		Track:          strings.TrimSpace(track),
		Topic:          strings.ToLower(strings.TrimSpace(s.Topic)),
		Topics:         topics,
		Seed:           s.Seed,
		BlindMode:      s.BlindMode,
		PCAP:           s.PCAP,
		Score:          max(0, s.Score),
		PacketsCleared: max(0, s.PacketsCleared),
		Level:          max(0, s.Level),
		BestCombo:      max(0, s.BestCombo),
		SeamsLocked:    max(0, s.SeamsLocked),
		WrongSeams:     max(0, s.WrongFlags),
		FieldsCorrect:  max(0, s.FieldsCorrect),
		FieldsAnswered: max(0, s.FieldsAnswered),
		HintsUsed:      max(0, s.HintsUsed),
		Hull:           max(0, s.Hull),
		MaxHull:        max(0, s.MaxHull),
		DamageTaken:    max(0, s.DamageTaken),
		Breaches:       max(0, s.Breaches),
		ElapsedSeconds: elapsed,
		Reason:         strings.TrimSpace(s.Reason),
	}
}

// Path returns the arcade state file path inside gymDir.
func Path(gymDir string) string {
	return filepath.Join(gymDir, Filename)
}

// HexBestPath returns the legacy SEAMSWEEP best-score path inside gymDir.
func HexBestPath(gymDir string) string {
	return filepath.Join(gymDir, HexBestFilename)
}

// Load reads ~/.gym/arcade.yaml without creating any directories or files.
func Load(gymDir string) (*File, error) {
	path := Path(gymDir)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &File{Version: CurrentVersion}, nil
		}
		return nil, fmt.Errorf("read arcade state: %w", err)
	}
	var f File
	if err := yaml.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("parse arcade state: %w", err)
	}
	if f.Version < 0 || f.Version > CurrentVersion {
		return nil, fmt.Errorf("unsupported arcade state version %d (max supported: %d)", f.Version, CurrentVersion)
	}
	if f.Version == 0 {
		f.Version = CurrentVersion
	}
	return &f, nil
}

// Save writes ~/.gym/arcade.yaml atomically.
func Save(gymDir string, f *File) error {
	if f == nil {
		return fmt.Errorf("save arcade state: nil file")
	}
	if err := os.MkdirAll(gymDir, 0o755); err != nil {
		return fmt.Errorf("create gym dir: %w", err)
	}
	cp := *f
	if cp.Version == 0 {
		cp.Version = CurrentVersion
	}
	if cp.Version < 0 || cp.Version > CurrentVersion {
		return fmt.Errorf("unsupported arcade state version %d", cp.Version)
	}
	data, err := yaml.Marshal(&cp)
	if err != nil {
		return fmt.Errorf("marshal arcade state: %w", err)
	}
	return writeFileAtomic(gymDir, Path(gymDir), ".arcade-*.yaml", data)
}

// RecordRun durably appends one arcade run record, deduplicating by run ID.
func RecordRun(gymDir string, run RunRecord) error {
	f, err := Load(gymDir)
	if err != nil {
		return err
	}
	if run.ID != "" {
		for _, existing := range f.Runs {
			if existing.ID == run.ID {
				return nil
			}
		}
	}
	if canon, ok := NormalizeActivity(run.Activity); ok {
		run.Activity = canon
	} else if strings.TrimSpace(run.Activity) == "" {
		run.Activity = ActivitySeamSweep
	}
	if strings.TrimSpace(run.CompletedAt) == "" {
		run.CompletedAt = time.Now().UTC().Format(time.RFC3339)
	}
	f.Runs = append(f.Runs, run)
	return Save(gymDir, f)
}

// LoadHexBest reads ~/.gym/hex_best if present and valid; otherwise returns 0.
func LoadHexBest(gymDir string) int {
	data, err := os.ReadFile(HexBestPath(gymDir))
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// SaveHexBest monotonically updates ~/.gym/hex_best when score exceeds the
// current stored best.
func SaveHexBest(gymDir string, score int) error {
	if score <= 0 || score <= LoadHexBest(gymDir) {
		return nil
	}
	if err := os.MkdirAll(gymDir, 0o755); err != nil {
		return fmt.Errorf("create gym dir: %w", err)
	}
	return writeFileAtomic(gymDir, HexBestPath(gymDir), ".hex-best-*", []byte(strconv.Itoa(score)+"\n"))
}

func writeFileAtomic(dir, dest, pattern string, data []byte) error {
	tmp, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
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
	return os.Rename(tmpName, dest)
}

func cleanTopics(tags []string) []string {
	if len(tags) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(tags))
	out := make([]string, 0, len(tags))
	for _, raw := range tags {
		t := strings.ToLower(strings.TrimSpace(raw))
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

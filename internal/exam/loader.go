package exam

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"sigs.k8s.io/yaml"
)

// ExamFile is the declarative exams/<id>/exam.yaml manifest owned by a skill pack.
type ExamFile struct {
	APIVersion string       `yaml:"apiVersion"`
	Kind       string       `yaml:"kind"`
	Metadata   ExamFileMeta `yaml:"metadata"`
	Spec       ExamFileSpec `yaml:"spec"`
}

type ExamFileMeta struct {
	ID   string `yaml:"id"`
	Name string `yaml:"name"`
	Code string `yaml:"code,omitempty"`
}

type ExamFileSpec struct {
	Format              string            `yaml:"format,omitempty"`
	DurationMinutes     int               `yaml:"durationMinutes,omitempty"`
	TargetChallenges    int               `yaml:"targetChallenges,omitempty"`
	PassingScorePercent int               `yaml:"passingScorePercent,omitempty"`
	DefaultBackend      string            `yaml:"defaultBackend,omitempty"`
	TrackPrefix         string            `yaml:"trackPrefix,omitempty"`
	AllowedTracks       []string          `yaml:"allowedTracks,omitempty"`
	ObjectiveAliases    map[string]string `yaml:"objectiveAliases,omitempty"`
	Domains             []Domain          `yaml:"domains"`
}

// Objective represents one published objective inside an exam domain.
type Objective struct {
	ID            string `yaml:"id" json:"id"`
	Title         string `yaml:"title" json:"title"`
	Text          string `yaml:"text,omitempty" json:"text,omitempty"`
	TargetMinutes int    `yaml:"targetMinutes,omitempty" json:"targetMinutes,omitempty"`
}

// LoadExamFile parses an exam.yaml manifest into a Definition.
func LoadExamFile(path string) (Definition, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Definition{}, err
	}
	var ef ExamFile
	if err := yaml.Unmarshal(data, &ef); err != nil {
		return Definition{}, fmt.Errorf("parse exam file %s: %w", path, err)
	}
	id := strings.TrimSpace(ef.Metadata.ID)
	if id == "" {
		return Definition{}, fmt.Errorf("exam file %s missing metadata.id", path)
	}
	name := strings.TrimSpace(ef.Metadata.Name)
	if name == "" {
		name = strings.ToUpper(id)
	}
	duration := ef.Spec.DurationMinutes
	if duration <= 0 {
		duration = 120
	}
	backend := strings.ToLower(strings.TrimSpace(ef.Spec.DefaultBackend))
	if backend == "" {
		backend = "local"
	}
	trackPrefix := strings.TrimSpace(ef.Spec.TrackPrefix)
	if trackPrefix == "" && len(ef.Spec.AllowedTracks) == 0 {
		trackPrefix = id
	}

	domains := make([]Domain, 0, len(ef.Spec.Domains))
	for _, d := range ef.Spec.Domains {
		if d.Weight <= 0 {
			d.Weight = 10
		}
		domains = append(domains, d)
	}

	return Definition{
		ID:                  id,
		Name:                name,
		Format:              ef.Spec.Format,
		TargetChallenges:    ef.Spec.TargetChallenges,
		PassingScorePercent: ef.Spec.PassingScorePercent,
		Domains:             domains,
		DomainWeights:       weightsByName(domains),
		DomainOrder:         namesInOrder(domains),
		TrackPrefix:         trackPrefix,
		AllowedTracks:       ef.Spec.AllowedTracks,
		ObjectiveAliases:    ef.Spec.ObjectiveAliases,
		DefaultDuration:     duration,
		DefaultBackend:      backend,
		SourcePath:          path,
	}, nil
}

// LoadFromDirs discovers exam.yaml files under each examsDir (both
// <examsDir>/<id>/exam.yaml and <examsDir>/*.yaml excluding objectives.yaml).
func LoadFromDirs(examsDirs []string) ([]Definition, error) {
	seen := map[string]int{}
	defs := make([]Definition, 0)

	for _, dir := range examsDirs {
		if strings.TrimSpace(dir) == "" {
			continue
		}
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			continue
		}

		// Pattern 1: <examsDir>/<subdir>/exam.yaml
		nested, _ := filepath.Glob(filepath.Join(dir, "*", "exam.yaml"))
		// Pattern 2: <examsDir>/*.exam.yaml
		flat, _ := filepath.Glob(filepath.Join(dir, "*.exam.yaml"))

		paths := append(nested, flat...)
		sort.Strings(paths)

		for _, path := range paths {
			def, err := LoadExamFile(path)
			if err != nil {
				return nil, err
			}
			key := strings.ToLower(def.ID)
			if idx, exists := seen[key]; exists {
				defs[idx] = def
			} else {
				seen[key] = len(defs)
				defs = append(defs, def)
			}
		}
	}
	return defs, nil
}

// Resolve looks up an exam by ID across pack examsDirs first, then built-ins.
func Resolve(id string, examsDirs []string) (Definition, bool) {
	if loaded, err := LoadFromDirs(examsDirs); err == nil {
		for _, def := range loaded {
			if strings.EqualFold(def.ID, id) {
				return def, true
			}
		}
	}
	return BuiltIn(id)
}

// AllIDs returns all available exam IDs across pack examsDirs and built-ins.
func AllIDs(examsDirs []string) []string {
	seen := map[string]bool{}
	var ids []string
	if loaded, err := LoadFromDirs(examsDirs); err == nil {
		for _, def := range loaded {
			k := strings.ToLower(def.ID)
			if !seen[k] {
				seen[k] = true
				ids = append(ids, def.ID)
			}
		}
	}
	for _, id := range IDs() {
		k := strings.ToLower(id)
		if !seen[k] {
			seen[k] = true
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

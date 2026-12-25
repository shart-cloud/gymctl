package pack

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"sigs.k8s.io/yaml"
)

// SkillCatalogFilename is the optional skill catalog at a pack's root.
const SkillCatalogFilename = "skills.yaml"

// Skill is one entry of a pack's skill catalog. Answer fields and questions
// refer to it by ID.
type Skill struct {
	ID            string
	Title         string
	Description   string
	Tool          string
	Prerequisites []string
	CoachNotes    string
	Reference     []string
	Demo          *SkillDemo
}

// SkillDemo is a worked example the pack author wrote for a skill. Capture is
// a path relative to the pack root.
type SkillDemo struct {
	Capture string
	Steps   []SkillDemoStep
}

// SkillDemoStep is one command of a demo and what to tell the learner first.
type SkillDemoStep struct {
	Say     string
	Command string
}

// stringList accepts one string or a list, so a catalog may give a single
// reference line.
type stringList []string

func (l *stringList) UnmarshalJSON(data []byte) error {
	var one string
	if err := json.Unmarshal(data, &one); err == nil {
		*l = nil
		if strings.TrimSpace(one) != "" {
			*l = stringList{one}
		}
		return nil
	}
	var many []string
	if err := json.Unmarshal(data, &many); err != nil {
		return fmt.Errorf("reference must be a string or a list of strings")
	}
	*l = many
	return nil
}

type skillYAML struct {
	ID            string     `json:"id"`
	Title         string     `json:"title"`
	Description   string     `json:"description"`
	Tool          string     `json:"tool"`
	Prerequisites []string   `json:"prerequisites"`
	CoachNotes    string     `json:"coachNotes"`
	Reference     stringList `json:"reference"`
	Demo          *struct {
		Capture string `json:"capture"`
		Steps   []struct {
			Say     string `json:"say"`
			Command string `json:"command"`
		} `json:"steps"`
	} `json:"demo"`
}

// LoadSkillList reads skills.yaml in authored order, keeping duplicate ids so
// that ValidateSkillCatalog can report them. A missing file returns nil, nil.
// Unknown keys are ignored.
func LoadSkillList(packDir string) ([]Skill, error) {
	path := filepath.Join(packDir, SkillCatalogFilename)
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read skill catalog: %w", err)
	}
	var file struct {
		Skills []skillYAML `json:"skills"`
	}
	if err := yaml.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	skills := make([]Skill, 0, len(file.Skills))
	for i, raw := range file.Skills {
		s := Skill{
			ID:          strings.TrimSpace(raw.ID),
			Title:       strings.TrimSpace(raw.Title),
			Description: strings.TrimSpace(raw.Description),
			Tool:        strings.TrimSpace(raw.Tool),
			CoachNotes:  strings.TrimSpace(raw.CoachNotes),
			Reference:   raw.Reference,
		}
		if s.ID == "" {
			return nil, fmt.Errorf("parse %s: skill %d has no id", path, i+1)
		}
		for _, p := range raw.Prerequisites {
			if p = strings.TrimSpace(p); p != "" {
				s.Prerequisites = append(s.Prerequisites, p)
			}
		}
		if raw.Demo != nil {
			s.Demo = &SkillDemo{Capture: strings.TrimSpace(raw.Demo.Capture)}
			for _, step := range raw.Demo.Steps {
				s.Demo.Steps = append(s.Demo.Steps, SkillDemoStep{Say: strings.TrimSpace(step.Say), Command: strings.TrimSpace(step.Command)})
			}
		}
		skills = append(skills, s)
	}
	return skills, nil
}

// LoadSkillCatalog reads skills.yaml at the pack root, keyed by skill id. A
// missing skills.yaml returns an empty map and nil. When an id is repeated the
// first definition wins; `gymctl author verify` reports the duplicate.
func LoadSkillCatalog(packDir string) (map[string]Skill, error) {
	list, err := LoadSkillList(packDir)
	if err != nil {
		return nil, err
	}
	catalog := make(map[string]Skill, len(list))
	for _, s := range list {
		if _, exists := catalog[s.ID]; !exists {
			catalog[s.ID] = s
		}
	}
	return catalog, nil
}

// ValidSkillID reports whether id is a well-formed skill id: lower-case
// letters, digits and single dashes, at most 64 bytes.
func ValidSkillID(id string) bool {
	if id == "" || len(id) > 64 || strings.HasPrefix(id, "-") || strings.HasSuffix(id, "-") || strings.Contains(id, "--") {
		return false
	}
	for _, r := range id {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return true
}

// DemoCapturePath resolves a demo capture inside the pack. It refuses a path
// that leaves the pack root.
func DemoCapturePath(packDir string, demo *SkillDemo) (string, error) {
	if demo == nil || demo.Capture == "" {
		return "", nil
	}
	rel := filepath.FromSlash(demo.Capture)
	if !filepath.IsLocal(rel) {
		return "", fmt.Errorf("demo capture %q must be a relative path inside the pack", demo.Capture)
	}
	return filepath.Join(packDir, rel), nil
}

// SkillUse is one place outside the catalog that names a skill id.
type SkillUse struct {
	ID    string
	Where string
}

// ValidateSkillCatalog returns the problems in a catalog read by
// LoadSkillList: malformed or repeated ids, prerequisites that do not exist or
// form a cycle, unusable demos, and skill ids used by a task or question that
// the catalog does not define. An empty catalog has nothing to validate.
func ValidateSkillCatalog(packDir string, skills []Skill, uses []SkillUse) []string {
	if len(skills) == 0 {
		return nil
	}
	var issues []string
	byID := map[string]Skill{}
	for _, s := range skills {
		if !ValidSkillID(s.ID) {
			issues = append(issues, fmt.Sprintf("skill %q: id must be lower-case letters, digits and dashes (at most 64 characters)", s.ID))
		}
		if _, dup := byID[s.ID]; dup {
			issues = append(issues, fmt.Sprintf("skill %q is defined more than once", s.ID))
			continue
		}
		byID[s.ID] = s
	}
	for _, s := range skills {
		for _, p := range s.Prerequisites {
			if p == s.ID {
				issues = append(issues, fmt.Sprintf("skill %q lists itself as a prerequisite", s.ID))
			} else if _, ok := byID[p]; !ok {
				issues = append(issues, fmt.Sprintf("skill %q: prerequisite %q is not in the catalog", s.ID, p))
			}
		}
		issues = append(issues, validateSkillDemo(packDir, s)...)
	}
	if cycle := prerequisiteCycle(skills, byID); len(cycle) > 0 {
		issues = append(issues, "prerequisite cycle: "+strings.Join(cycle, " -> "))
	}
	reported := map[string]bool{}
	for _, use := range uses {
		if _, ok := byID[use.ID]; ok || use.ID == "" {
			continue
		}
		key := use.ID + "\x00" + use.Where
		if !reported[key] {
			reported[key] = true
			issues = append(issues, fmt.Sprintf("%s uses skill %q, which is not in %s", use.Where, use.ID, SkillCatalogFilename))
		}
	}
	return issues
}

func validateSkillDemo(packDir string, s Skill) []string {
	if s.Demo == nil {
		return nil
	}
	var issues []string
	if len(s.Demo.Steps) == 0 {
		issues = append(issues, fmt.Sprintf("skill %q: demo has no steps", s.ID))
	}
	for i, step := range s.Demo.Steps {
		if step.Command == "" {
			issues = append(issues, fmt.Sprintf("skill %q: demo step %d has no command", s.ID, i+1))
		}
	}
	if s.Demo.Capture == "" {
		return issues
	}
	path, err := DemoCapturePath(packDir, s.Demo)
	if err != nil {
		return append(issues, fmt.Sprintf("skill %q: %v", s.ID, err))
	}
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		issues = append(issues, fmt.Sprintf("skill %q: demo capture %s does not exist", s.ID, s.Demo.Capture))
	}
	return issues
}

// prerequisiteCycle returns one cycle as a path that ends where it starts,
// or nil. Skills are visited in authored order so the report is stable.
func prerequisiteCycle(skills []Skill, byID map[string]Skill) []string {
	const (
		visiting = 1
		done     = 2
	)
	state := map[string]int{}
	var path []string
	var visit func(id string) []string
	visit = func(id string) []string {
		state[id] = visiting
		path = append(path, id)
		for _, p := range byID[id].Prerequisites {
			if _, ok := byID[p]; !ok || p == id {
				continue
			}
			switch state[p] {
			case visiting:
				return append(slices.Clone(path[slices.Index(path, p):]), p)
			case done:
				continue
			}
			if cycle := visit(p); cycle != nil {
				return cycle
			}
		}
		path = path[:len(path)-1]
		state[id] = done
		return nil
	}
	for _, s := range skills {
		if state[s.ID] == 0 {
			if cycle := visit(s.ID); cycle != nil {
				return cycle
			}
		}
	}
	return nil
}

package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"sigs.k8s.io/yaml"
)

const (
	// ProfilesDirName holds personal practice profiles (~/.gym/profiles/<name>.yaml).
	ProfilesDirName = "profiles"
	// AgentsDirName holds named coach definitions (~/.gym/agents/<name>.yaml).
	AgentsDirName = "agents"

	// MaxInstructionsLen bounds coach instructions injected into every prompt.
	MaxInstructionsLen = 4000
)

// KnownBackends lists the agent backend IDs accepted by `gymctl coach`.
var KnownBackends = []string{"auto", "claude", "gemini", "claude-acp", "codex-acp", "codex", "custom"}

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// ErrNotFound reports a missing profile or agent definition.
var ErrNotFound = errors.New("not found")

// Profile is a personal practice profile stored at ~/.gym/profiles/<name>.yaml.
type Profile struct {
	Name        string          `json:"name,omitempty"`
	Description string          `json:"description,omitempty"`
	Practice    ProfilePractice `json:"practice,omitempty"`
	// Agent names a coach definition in ~/.gym/agents to use with this profile.
	Agent string `json:"agent,omitempty"`
}

// ProfilePractice overrides practice preferences. Unset fields fall back to config.
type ProfilePractice struct {
	Target  string `json:"target,omitempty"`
	Minutes int    `json:"minutes,omitempty"`
	Cockpit *bool  `json:"cockpit,omitempty"`
}

// AgentDefinition is a named coach stored at ~/.gym/agents/<name>.yaml.
// Empty backend fields fall back to the legacy `agent:` block in config.yaml.
type AgentDefinition struct {
	Name          string   `json:"name,omitempty"`
	Description   string   `json:"description,omitempty"`
	Backend       string   `json:"backend,omitempty"`
	Model         string   `json:"model,omitempty"`
	CustomCommand []string `json:"customCommand,omitempty"`
	// Instructions are appended to the Socratic system prompt. They cannot
	// relax the coach's no-spoiler rules or exam restrictions.
	Instructions string `json:"instructions,omitempty"`
}

// ValidateName checks a profile or agent name is safe to use as a file name.
func ValidateName(name string) error {
	if !namePattern.MatchString(name) {
		return fmt.Errorf("invalid name %q (use lowercase letters, digits, '-' or '_', up to 64 chars)", name)
	}
	return nil
}

func ProfilesDir(gymDir string) string { return filepath.Join(gymDir, ProfilesDirName) }
func AgentsDir(gymDir string) string   { return filepath.Join(gymDir, AgentsDirName) }

func ProfilePath(gymDir, name string) string {
	return filepath.Join(ProfilesDir(gymDir), name+".yaml")
}

func AgentPath(gymDir, name string) string {
	return filepath.Join(AgentsDir(gymDir), name+".yaml")
}

func readNamed(path, kind, name string, out any) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("%s %q %w (expected %s)", kind, name, ErrNotFound, path)
		}
		return fmt.Errorf("read %s %q: %w", kind, name, err)
	}
	if err := yaml.UnmarshalStrict(data, out); err != nil {
		return fmt.Errorf("parse %s %s: %w", kind, path, err)
	}
	return nil
}

// LoadProfile reads and validates one profile.
func LoadProfile(gymDir, name string) (*Profile, error) {
	var p Profile
	path := ProfilePath(gymDir, name)
	if err := readNamed(path, "profile", name, &p); err != nil {
		return nil, err
	}
	if p.Name != "" && p.Name != name {
		return nil, fmt.Errorf("profile %s: name %q does not match file name %q", path, p.Name, name)
	}
	p.Name = name
	p.Practice.Target = strings.TrimSpace(p.Practice.Target)
	if p.Practice.Minutes < 0 {
		return nil, fmt.Errorf("profile %q: practice.minutes must be positive", name)
	}
	p.Agent = strings.TrimSpace(p.Agent)
	if p.Agent != "" {
		if err := ValidateName(p.Agent); err != nil {
			return nil, fmt.Errorf("profile %q: agent: %w", name, err)
		}
	}
	return &p, nil
}

// LoadAgent reads and validates one coach definition.
func LoadAgent(gymDir, name string) (*AgentDefinition, error) {
	var a AgentDefinition
	path := AgentPath(gymDir, name)
	if err := readNamed(path, "agent", name, &a); err != nil {
		return nil, err
	}
	if a.Name != "" && a.Name != name {
		return nil, fmt.Errorf("agent %s: name %q does not match file name %q", path, a.Name, name)
	}
	a.Name = name
	a.Backend = strings.ToLower(strings.TrimSpace(a.Backend))
	if a.Backend != "" && !isKnownBackend(a.Backend) {
		return nil, fmt.Errorf("agent %q: unknown backend %q (choose: %s)", name, a.Backend, strings.Join(KnownBackends, ", "))
	}
	a.Instructions = strings.TrimSpace(a.Instructions)
	if utf8.RuneCountInString(a.Instructions) > MaxInstructionsLen {
		return nil, fmt.Errorf("agent %q: instructions exceed %d characters", name, MaxInstructionsLen)
	}
	return &a, nil
}

func isKnownBackend(id string) bool {
	for _, b := range KnownBackends {
		if b == id {
			return true
		}
	}
	return false
}

// Listed is one profile or agent file found on disk; Err is set when it is invalid.
type Listed struct {
	Name string
	Err  error
}

func listNames(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read %s: %w", dir, err)
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name, ok := strings.CutSuffix(e.Name(), ".yaml")
		if !ok || strings.HasPrefix(name, ".") {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

// ListProfiles returns every profile file, flagging invalid ones.
func ListProfiles(gymDir string) ([]Listed, error) {
	names, err := listNames(ProfilesDir(gymDir))
	out := make([]Listed, 0, len(names))
	for _, n := range names {
		_, lerr := LoadProfile(gymDir, n)
		out = append(out, Listed{Name: n, Err: lerr})
	}
	return out, err
}

// ListAgents returns every coach definition file, flagging invalid ones.
func ListAgents(gymDir string) ([]Listed, error) {
	names, err := listNames(AgentsDir(gymDir))
	out := make([]Listed, 0, len(names))
	for _, n := range names {
		_, lerr := LoadAgent(gymDir, n)
		out = append(out, Listed{Name: n, Err: lerr})
	}
	return out, err
}

// Selection carries one-off overrides from command-line flags.
type Selection struct {
	Profile string
	Agent   string
}

// Source labels where a resolved value came from.
const (
	SourceFlag    = "flag"
	SourceProfile = "profile"
	SourceConfig  = "config"
	SourceDefault = "default"
)

// Coach is the effective coaching backend and persona for one question.
type Coach struct {
	// Name is the coach definition in use; empty means the legacy `agent:` block.
	Name          string
	Source        string
	Backend       string
	Model         string
	CustomCommand []string
	Instructions  string
}

// Label is a short human description of the coach.
func (c Coach) Label() string {
	if c.Name == "" {
		return c.Backend
	}
	return c.Name + " (" + c.Backend + ")"
}

// Resolved is the merged view of config.yaml, the selected profile, and its coach.
type Resolved struct {
	Config        *File
	Profile       *Profile
	ProfileSource string
	Practice      PracticeConfig
	Coach         Coach
}

// Resolve merges preferences: explicit selection > selected profile > config > defaults.
// Practice flags (duration, target, --cockpit) are applied on top by the caller.
func Resolve(gymDir string, sel Selection) (*Resolved, error) {
	r, err := ResolvePractice(gymDir, sel.Profile)
	if err != nil {
		return nil, err
	}
	return resolveCoach(gymDir, sel, r)
}

// ResolvePractice keeps offline practice independent of optional coach files.
func ResolvePractice(gymDir, profile string) (*Resolved, error) {
	cfg, err := Load(gymDir)
	if err != nil {
		return nil, err
	}
	r := &Resolved{Config: cfg, Practice: cfg.Practice}

	profileName, profileSrc := strings.TrimSpace(profile), SourceFlag
	if profileName == "" {
		profileName, profileSrc = strings.TrimSpace(cfg.Profile), SourceConfig
	}
	if profileName != "" {
		p, err := LoadProfile(gymDir, profileName)
		if err != nil {
			if profileSrc == SourceConfig && errors.Is(err, ErrNotFound) {
				return nil, fmt.Errorf("%w — fix it or run `gymctl profile use --clear`", err)
			}
			return nil, err
		}
		r.Profile, r.ProfileSource = p, profileSrc
		if p.Practice.Target != "" {
			r.Practice.Target = p.Practice.Target
		}
		if p.Practice.Minutes > 0 {
			r.Practice.Minutes = p.Practice.Minutes
		}
		if p.Practice.Cockpit != nil {
			r.Practice.Cockpit = *p.Practice.Cockpit
		}
	}

	return r, nil
}

func resolveCoach(gymDir string, sel Selection, r *Resolved) (*Resolved, error) {
	cfg := r.Config
	coach := Coach{
		Source:        SourceConfig,
		Backend:       cfg.Agent.Backend,
		Model:         cfg.Agent.Model,
		CustomCommand: cfg.Agent.CustomCommand,
	}
	agentName, agentSrc := strings.TrimSpace(sel.Agent), SourceFlag
	if agentName == "" && r.Profile != nil {
		agentName, agentSrc = r.Profile.Agent, SourceProfile
	}
	if agentName == "" {
		agentName, agentSrc = strings.TrimSpace(cfg.Coach), SourceConfig
	}
	if agentName != "" {
		def, err := LoadAgent(gymDir, agentName)
		if err != nil {
			if agentSrc == SourceConfig && errors.Is(err, ErrNotFound) {
				return nil, fmt.Errorf("%w — fix it or run `gymctl agent use --clear`", err)
			}
			return nil, err
		}
		coach.Name, coach.Source, coach.Instructions = def.Name, agentSrc, def.Instructions
		if def.Backend != "" {
			coach.Backend = def.Backend
		}
		if def.Model != "" {
			coach.Model = def.Model
		}
		if len(def.CustomCommand) > 0 {
			coach.CustomCommand = def.CustomCommand
		}
	}
	coach.Backend = strings.ToLower(strings.TrimSpace(coach.Backend))
	if coach.Backend == "" {
		coach.Backend = "auto"
	}
	if !isKnownBackend(coach.Backend) {
		return nil, fmt.Errorf("unknown backend %q", coach.Backend)
	}
	if coach.Backend == "custom" && (len(coach.CustomCommand) == 0 || strings.TrimSpace(coach.CustomCommand[0]) == "") {
		return nil, fmt.Errorf("coach %q uses backend \"custom\" but no customCommand is set", coach.Label())
	}
	r.Coach = coach
	return r, nil
}

// CoachTracker re-resolves the coach for each question and remembers the
// last valid result so a bad edit mid-session does not break coaching.
type CoachTracker struct {
	mu   sync.Mutex
	last *Coach
}

// Current resolves the coach now. If resolution fails and a previous coach
// is known, it returns that coach with a non-nil warning describing the error.
// If no coach has ever resolved, the resolution error is returned.
func (t *CoachTracker) Current(gymDir string, sel Selection) (coach Coach, warning error, err error) {
	r, rerr := Resolve(gymDir, sel)
	t.mu.Lock()
	defer t.mu.Unlock()
	if rerr == nil {
		c := r.Coach
		t.last = &c
		return c, nil, nil
	}
	if t.last == nil {
		return Coach{}, nil, rerr
	}
	return *t.last, rerr, nil
}

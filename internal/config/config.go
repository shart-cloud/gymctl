package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"sigs.k8s.io/yaml"
)

const Filename = "config.yaml"

// File represents user preferences stored at ~/.gym/config.yaml.
type File struct {
	Version  int            `yaml:"version" json:"version"`
	Agent    AgentConfig    `yaml:"agent" json:"agent"`
	Practice PracticeConfig `yaml:"practice,omitempty" json:"practice,omitempty"`
	// Profile selects ~/.gym/profiles/<name>.yaml (`gymctl profile use`).
	Profile string `yaml:"profile,omitempty" json:"profile,omitempty"`
	// Coach selects ~/.gym/agents/<name>.yaml (`gymctl agent use`).
	Coach string `yaml:"coach,omitempty" json:"coach,omitempty"`
	// LearnerState is the learner history file: YAML, or SQLite when it ends
	// in .db. Empty means ~/.gym/progress.yaml. --progress-file overrides it.
	LearnerState string `yaml:"learnerState,omitempty" json:"learnerState,omitempty"`
}

type PracticeConfig struct {
	Target  string `yaml:"target,omitempty" json:"target,omitempty"`
	Minutes int    `yaml:"minutes,omitempty" json:"minutes,omitempty"`
	// Cockpit picks the launch mode. Unset means the cockpit whenever the
	// build has the embedded terminal.
	Cockpit *bool `yaml:"cockpit,omitempty" json:"cockpit,omitempty"`
}

// AgentConfig configures which AI backend powers `gymctl coach` and `gymctl quiz`.
type AgentConfig struct {
	// Backend is one of: auto, claude, claude-acp, gemini, codex, codex-acp, custom.
	Backend       string   `yaml:"backend,omitempty" json:"backend,omitempty"`
	Model         string   `yaml:"model,omitempty" json:"model,omitempty"`
	CustomCommand []string `yaml:"customCommand,omitempty" json:"customCommand,omitempty"`
}

func Default() *File {
	return &File{
		Version: 1,
		Agent: AgentConfig{
			Backend: "auto",
		},
	}
}

func Load(gymDir string) (*File, error) {
	path := filepath.Join(gymDir, Filename)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Default(), nil
		}
		return nil, fmt.Errorf("read config: %w", err)
	}
	var cfg File
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	if cfg.Version == 0 {
		cfg.Version = 1
	}
	if strings.TrimSpace(cfg.Agent.Backend) == "" {
		cfg.Agent.Backend = "auto"
	}
	return &cfg, nil
}

func Save(gymDir string, cfg *File) error {
	if err := os.MkdirAll(gymDir, 0o755); err != nil {
		return fmt.Errorf("create gym dir: %w", err)
	}
	if cfg.Version == 0 {
		cfg.Version = 1
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	path := filepath.Join(gymDir, Filename)
	tmp, err := os.CreateTemp(gymDir, ".config-*.yaml")
	if err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // best-effort; gone after a successful rename
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("write config: %w", err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return fmt.Errorf("write config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	return os.Rename(tmp.Name(), path)
}

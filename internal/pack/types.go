package pack

// Manifest describes a gymctl skill pack loaded from pack.yaml.
type Manifest struct {
	APIVersion string       `yaml:"apiVersion" json:"apiVersion"`
	Kind       string       `yaml:"kind" json:"kind"`
	Metadata   PackMetadata `yaml:"metadata" json:"metadata"`
	Spec       PackSpec     `yaml:"spec" json:"spec"`
}

type PackMetadata struct {
	Name        string `yaml:"name" json:"name"`
	Version     string `yaml:"version,omitempty" json:"version,omitempty"`
	Title       string `yaml:"title,omitempty" json:"title,omitempty"`
	Description string `yaml:"description,omitempty" json:"description,omitempty"`
}

type PackSpec struct {
	TasksDir     string             `yaml:"tasksDir,omitempty" json:"tasksDir,omitempty"`
	ExamsDir     string             `yaml:"examsDir,omitempty" json:"examsDir,omitempty"`
	QuestionsDir string             `yaml:"questionsDir,omitempty" json:"questionsDir,omitempty"`
	Requires     PackRequirements   `yaml:"requires,omitempty" json:"requires,omitempty"`
	WorkspaceEnv []WorkspaceEnvRule `yaml:"workspaceEnv,omitempty" json:"workspaceEnv,omitempty"`
}

type PackRequirements struct {
	Tools    []string `yaml:"tools,omitempty" json:"tools,omitempty"`
	Optional []string `yaml:"optional,omitempty" json:"optional,omitempty"`
}

// WorkspaceEnvRule maps matching workspace files to an exported shell variable.
type WorkspaceEnvRule struct {
	Name       string   `yaml:"name" json:"name"`
	Globs      []string `yaml:"globs" json:"globs"`
	WhenSingle bool     `yaml:"whenSingle,omitempty" json:"whenSingle,omitempty"`
}

// RegistryFile persists installed/linked packs under ~/.gym/packs.yaml.
type RegistryFile struct {
	Version int           `yaml:"version" json:"version"`
	Packs   []PackBinding `yaml:"packs" json:"packs"`
}

// PackBinding links a named pack to a local directory or cloned repository.
type PackBinding struct {
	Name   string `yaml:"name" json:"name"`
	Source string `yaml:"source" json:"source"`
	Path   string `yaml:"path" json:"path"`
	Kind   string `yaml:"kind" json:"kind"` // "local" or "git"
}

// InstalledPack is a resolved pack with its parsed manifest (when present).
type InstalledPack struct {
	Binding      PackBinding `json:"binding"`
	Manifest     *Manifest   `json:"manifest,omitempty"`
	TasksDir     string      `json:"tasksDir"`
	ExamsDir     string      `json:"examsDir,omitempty"`
	QuestionsDir string      `json:"questionsDir,omitempty"`
}

// ToolStatus reports availability of one tool declared in pack.yaml.
type ToolStatus struct {
	Name     string `json:"name"`
	Required bool   `json:"required"`
	Found    bool   `json:"found"`
	Path     string `json:"path,omitempty"`
}

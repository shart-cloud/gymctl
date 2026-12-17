package pack

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/gofrs/flock"
	"sigs.k8s.io/yaml"
)

const (
	ManifestFilename = "pack.yaml"
	RegistryFilename = "packs.yaml"
)

// DefaultWorkspaceEnvRules provides standard capture/keylog shell variables
// when a pack manifest does not override workspaceEnv rules.
var DefaultWorkspaceEnvRules = []WorkspaceEnvRule{
	{
		Name:       "PCAP",
		Globs:      []string{"artifacts/*.pcap", "artifacts/*.pcapng", "artifacts/*.cap"},
		WhenSingle: true,
	},
	{
		Name:       "CAPTURE_FILE",
		Globs:      []string{"artifacts/*.pcap", "artifacts/*.pcapng", "artifacts/*.cap"},
		WhenSingle: true,
	},
	{
		Name:       "KEYLOG_FILE",
		Globs:      []string{"artifacts/*.keylog", "artifacts/*sslkey*.log", "artifacts/*keylog*.log"},
		WhenSingle: true,
	},
}

// LoadManifest reads pack.yaml from rootDir. Returns os.ErrNotExist if absent.
func LoadManifest(rootDir string) (*Manifest, error) {
	path := filepath.Join(rootDir, ManifestFilename)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var m Manifest
	if err := yaml.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if strings.TrimSpace(m.Metadata.Name) == "" {
		m.Metadata.Name = filepath.Base(rootDir)
	}
	if strings.TrimSpace(m.Spec.TasksDir) == "" {
		m.Spec.TasksDir = "tasks"
	}
	if strings.TrimSpace(m.Spec.ExamsDir) == "" {
		m.Spec.ExamsDir = "exams"
	}
	if strings.TrimSpace(m.Spec.QuestionsDir) == "" {
		m.Spec.QuestionsDir = "questions"
	}
	return &m, nil
}

// FindPackRoot walks upward from startDir (at most 5 levels) looking for pack.yaml.
// Returns the directory containing pack.yaml and the parsed manifest, or ("", nil).
func FindPackRoot(startDir string) (string, *Manifest) {
	abs, err := filepath.Abs(startDir)
	if err != nil {
		return "", nil
	}
	cur := abs
	for i := 0; i < 6; i++ {
		if m, err := LoadManifest(cur); err == nil {
			return cur, m
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return "", nil
}

// ResolvePackTasksDir returns the tasks directory for a pack root.
func ResolvePackTasksDir(rootDir string, m *Manifest) string {
	tasksSub := "tasks"
	if m != nil && strings.TrimSpace(m.Spec.TasksDir) != "" {
		tasksSub = m.Spec.TasksDir
	}
	candidate := filepath.Join(rootDir, tasksSub)
	if info, err := os.Stat(candidate); err == nil && info.IsDir() {
		return candidate
	}
	return rootDir
}

// ResolvePackExamsDir returns the exams directory for a pack root if it exists.
func ResolvePackExamsDir(rootDir string, m *Manifest) string {
	examsSub := "exams"
	if m != nil && strings.TrimSpace(m.Spec.ExamsDir) != "" {
		examsSub = m.Spec.ExamsDir
	}
	candidate := filepath.Join(rootDir, examsSub)
	if info, err := os.Stat(candidate); err == nil && info.IsDir() {
		return candidate
	}
	return ""
}

// ResolvePackQuestionsDir returns the questions directory for a pack root if it exists.
func ResolvePackQuestionsDir(rootDir string, m *Manifest) string {
	qSub := "questions"
	if m != nil && strings.TrimSpace(m.Spec.QuestionsDir) != "" {
		qSub = m.Spec.QuestionsDir
	}
	candidate := filepath.Join(rootDir, qSub)
	if info, err := os.Stat(candidate); err == nil && info.IsDir() {
		return candidate
	}
	return ""
}

// LoadRegistry reads ~/.gym/packs.yaml. Returns an empty registry if missing.
func LoadRegistry(gymDir string) (*RegistryFile, error) {
	path := filepath.Join(gymDir, RegistryFilename)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &RegistryFile{Version: 1}, nil
		}
		return nil, fmt.Errorf("read pack registry: %w", err)
	}
	var reg RegistryFile
	if err := yaml.Unmarshal(data, &reg); err != nil {
		return nil, fmt.Errorf("parse pack registry: %w", err)
	}
	if reg.Version == 0 {
		reg.Version = 1
	}
	return &reg, nil
}

// SaveRegistry atomically writes ~/.gym/packs.yaml.
func SaveRegistry(gymDir string, reg *RegistryFile) error {
	if err := os.MkdirAll(gymDir, 0o755); err != nil {
		return fmt.Errorf("create gym dir: %w", err)
	}
	if reg.Version == 0 {
		reg.Version = 1
	}
	data, err := yaml.Marshal(reg)
	if err != nil {
		return fmt.Errorf("marshal pack registry: %w", err)
	}
	path := filepath.Join(gymDir, RegistryFilename)
	tmp, err := os.CreateTemp(gymDir, ".packs-*.yaml")
	if err != nil {
		return fmt.Errorf("write pack registry: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("write pack registry: %w", err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return fmt.Errorf("write pack registry: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write pack registry: %w", err)
	}
	return os.Rename(tmp.Name(), path)
}

// ListInstalled loads every registered pack whose path still exists on disk.
func ListInstalled(gymDir string) ([]InstalledPack, error) {
	reg, err := LoadRegistry(gymDir)
	if err != nil {
		return nil, err
	}
	out := make([]InstalledPack, 0, len(reg.Packs))
	for _, b := range reg.Packs {
		info, err := os.Stat(b.Path)
		if err != nil || !info.IsDir() {
			continue
		}
		m, _ := LoadManifest(b.Path)
		out = append(out, InstalledPack{
			Binding:      b,
			Manifest:     m,
			TasksDir:     ResolvePackTasksDir(b.Path, m),
			ExamsDir:     ResolvePackExamsDir(b.Path, m),
			QuestionsDir: ResolvePackQuestionsDir(b.Path, m),
		})
	}
	return out, nil
}

// Lock a stable sibling file because SaveRegistry replaces the registry inode.
// Keep the lock through clone updates and deletion so a remove cannot invalidate
// a checkout while another process is registering it.
func lockRegistry(ctx context.Context, gymDir string) (func(), error) {
	if err := os.MkdirAll(gymDir, 0o755); err != nil {
		return nil, fmt.Errorf("create gym dir: %w", err)
	}
	lock := flock.New(filepath.Join(gymDir, RegistryFilename+".lock"))
	if _, err := lock.TryLockContext(ctx, 10*time.Millisecond); err != nil {
		return nil, fmt.Errorf("lock pack registry: %w", err)
	}
	return func() { _ = lock.Unlock() }, nil
}

// Add registers a local directory or clones a git repository as a skill pack.
func Add(ctx context.Context, gymDir, source, nameOverride string) (*InstalledPack, error) {
	source = strings.TrimSpace(source)
	if source == "" {
		return nil, fmt.Errorf("pack source is required")
	}

	unlock, err := lockRegistry(ctx, gymDir)
	if err != nil {
		return nil, err
	}
	defer unlock()

	expanded := expandHome(source)
	var packPath, kind string

	if info, err := os.Stat(expanded); err == nil && info.IsDir() {
		abs, err := filepath.Abs(expanded)
		if err != nil {
			return nil, fmt.Errorf("resolve pack path: %w", err)
		}
		packPath = abs
		kind = "local"
	} else if isGitSource(source) {
		cloneName := nameOverride
		if cloneName == "" {
			cloneName = deriveRepoName(source)
		}
		packsRoot := filepath.Join(gymDir, "packs")
		if err := os.MkdirAll(packsRoot, 0o755); err != nil {
			return nil, fmt.Errorf("create packs dir: %w", err)
		}
		dest := filepath.Join(packsRoot, cloneName)
		if _, err := os.Stat(dest); err == nil {
			// Compare the configured URL before Git applies insteadOf rewrites.
			origin, err := exec.CommandContext(ctx, "git", "-C", dest, "config", "--local", "--get", "remote.origin.url").Output()
			if err != nil {
				return nil, fmt.Errorf("read origin of existing pack clone %s: %w", dest, err)
			}
			if strings.TrimRight(strings.TrimSpace(string(origin)), "/") != strings.TrimRight(normalizeGitURL(source), "/") {
				return nil, fmt.Errorf("existing pack clone %s has a different origin; use --name to choose another directory", dest)
			}
			cmd := exec.CommandContext(ctx, "git", "-C", dest, "pull", "--ff-only", "origin")
			if out, err := cmd.CombinedOutput(); err != nil {
				return nil, fmt.Errorf("update existing pack clone %s: %w (%s)", dest, err, strings.TrimSpace(string(out)))
			}
		} else {
			cmd := exec.CommandContext(ctx, "git", "clone", "--depth", "1", normalizeGitURL(source), dest)
			if out, err := cmd.CombinedOutput(); err != nil {
				return nil, fmt.Errorf("clone pack %s: %w (%s)", source, err, strings.TrimSpace(string(out)))
			}
		}
		packPath = dest
		kind = "git"
	} else {
		return nil, fmt.Errorf("pack source %q not found as local directory and not recognized as a git URL", source)
	}

	m, err := LoadManifest(packPath)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}

	tasksDir := ResolvePackTasksDir(packPath, m)
	if info, err := os.Stat(tasksDir); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("pack at %s has no tasks directory", packPath)
	}

	name := strings.TrimSpace(nameOverride)
	if name == "" && m != nil && strings.TrimSpace(m.Metadata.Name) != "" {
		name = strings.TrimSpace(m.Metadata.Name)
	}
	if name == "" {
		name = filepath.Base(packPath)
	}

	reg, err := LoadRegistry(gymDir)
	if err != nil {
		return nil, err
	}

	binding := PackBinding{
		Name:   name,
		Source: source,
		Path:   packPath,
		Kind:   kind,
	}

	replaced := false
	for i := range reg.Packs {
		if strings.EqualFold(reg.Packs[i].Name, name) {
			reg.Packs[i] = binding
			replaced = true
			break
		}
	}
	if !replaced {
		reg.Packs = append(reg.Packs, binding)
	}
	sort.Slice(reg.Packs, func(i, j int) bool { return reg.Packs[i].Name < reg.Packs[j].Name })

	if err := SaveRegistry(gymDir, reg); err != nil {
		return nil, err
	}

	return &InstalledPack{
		Binding:      binding,
		Manifest:     m,
		TasksDir:     tasksDir,
		ExamsDir:     ResolvePackExamsDir(packPath, m),
		QuestionsDir: ResolvePackQuestionsDir(packPath, m),
	}, nil
}

// Remove unregisters a pack by name. For git-cloned packs under ~/.gym/packs,
// it also removes the cloned directory when deleteFiles is true.
func Remove(ctx context.Context, gymDir, name string, deleteFiles bool) error {
	unlock, err := lockRegistry(ctx, gymDir)
	if err != nil {
		return err
	}
	defer unlock()

	reg, err := LoadRegistry(gymDir)
	if err != nil {
		return err
	}
	kept := make([]PackBinding, 0, len(reg.Packs))
	var removed *PackBinding
	for i := range reg.Packs {
		if strings.EqualFold(reg.Packs[i].Name, name) {
			b := reg.Packs[i]
			removed = &b
			continue
		}
		kept = append(kept, reg.Packs[i])
	}
	if removed == nil {
		return fmt.Errorf("pack not found: %s", name)
	}
	reg.Packs = kept
	if err := SaveRegistry(gymDir, reg); err != nil {
		return err
	}
	if deleteFiles && removed.Kind == "git" {
		packsRoot := filepath.Join(gymDir, "packs")
		if strings.HasPrefix(filepath.Clean(removed.Path), filepath.Clean(packsRoot)+string(os.PathSeparator)) {
			_ = os.RemoveAll(removed.Path)
		}
	}
	return nil
}

// Doctor checks required and optional tools declared in the pack manifest.
func Doctor(p InstalledPack) []ToolStatus {
	if p.Manifest == nil {
		return nil
	}
	var out []ToolStatus
	for _, tool := range p.Manifest.Spec.Requires.Tools {
		path, err := exec.LookPath(tool)
		out = append(out, ToolStatus{
			Name:     tool,
			Required: true,
			Found:    err == nil,
			Path:     path,
		})
	}
	for _, tool := range p.Manifest.Spec.Requires.Optional {
		path, err := exec.LookPath(tool)
		out = append(out, ToolStatus{
			Name:     tool,
			Required: false,
			Found:    err == nil,
			Path:     path,
		})
	}
	return out
}

// ResolveWorkspaceEnv evaluates workspaceEnv glob rules against workDir.
func ResolveWorkspaceEnv(workDir string, rules []WorkspaceEnvRule) map[string]string {
	if len(rules) == 0 {
		rules = DefaultWorkspaceEnvRules
	}
	env := map[string]string{}
	for _, rule := range rules {
		if strings.TrimSpace(rule.Name) == "" {
			continue
		}
		var matches []string
		seen := map[string]bool{}
		for _, pattern := range rule.Globs {
			found, _ := filepath.Glob(filepath.Join(workDir, pattern))
			for _, f := range found {
				if !seen[f] {
					seen[f] = true
					matches = append(matches, f)
				}
			}
		}
		sort.Strings(matches)
		if rule.WhenSingle {
			if len(matches) == 1 {
				env[rule.Name] = matches[0]
			}
		} else if len(matches) > 0 {
			env[rule.Name] = matches[0]
		}
	}
	return env
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}

func isGitSource(s string) bool {
	return strings.HasPrefix(s, "http://") ||
		strings.HasPrefix(s, "https://") ||
		strings.HasPrefix(s, "git@") ||
		strings.HasPrefix(s, "ssh://") ||
		strings.HasPrefix(s, "github.com/")
}

func normalizeGitURL(s string) string {
	if strings.HasPrefix(s, "github.com/") {
		return "https://" + s
	}
	return s
}

func deriveRepoName(s string) string {
	s = strings.TrimSuffix(strings.TrimRight(s, "/"), ".git")
	if idx := strings.LastIndexAny(s, "/:"); idx >= 0 && idx+1 < len(s) {
		return s[idx+1:]
	}
	return "pack"
}

// Package author scaffolds new skill packs and exercises for gymctl authors.
//
// Scaffolds are plain files: a pack.yaml manifest, task.yaml exercise specs,
// Markdown hints and notes, and static artifacts. Everything a scaffold
// writes lives under one chosen root directory, and nothing that already
// exists is ever overwritten.
package author

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// MaxNameLength bounds pack and exercise names so they stay usable as
// directory names and progress keys.
const MaxNameLength = 63

var nameRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

// ValidateName checks that name is a lowercase slug such as "log-basics".
// kind ("pack" or "exercise") only shapes the error message.
func ValidateName(kind, name string) error {
	if name == "" {
		return fmt.Errorf("%s name is required", kind)
	}
	if len(name) > MaxNameLength {
		return fmt.Errorf("%s name %q is longer than %d characters", kind, name, MaxNameLength)
	}
	if !nameRE.MatchString(name) || strings.Contains(name, "--") {
		return fmt.Errorf("%s name %q must use lowercase letters, digits and single hyphens (e.g. log-basics)", kind, name)
	}
	return nil
}

// HumanizeName turns "log-basics" into "Log Basics".
func HumanizeName(name string) string {
	parts := strings.Split(name, "-")
	for i, part := range parts {
		if part == "" {
			continue
		}
		parts[i] = strings.ToUpper(part[:1]) + part[1:]
	}
	return strings.Join(parts, " ")
}

// ErrDestinationExists is returned when a scaffold root already holds files.
var ErrDestinationExists = errors.New("destination already exists")

// WriteTree creates every file in files (keyed by slash-separated paths
// relative to root) under root. root must not exist yet or be an empty
// directory. Paths that would escape root are rejected, existing files are
// never replaced, and on failure every file and directory WriteTree created is
// removed again. It returns the relative paths written, sorted.
func WriteTree(root string, files map[string][]byte) ([]string, error) {
	if strings.TrimSpace(root) == "" {
		return nil, fmt.Errorf("destination is required")
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve destination: %w", err)
	}

	rels := make([]string, 0, len(files))
	for rel := range files {
		local := filepath.FromSlash(rel)
		if !filepath.IsLocal(local) {
			return nil, fmt.Errorf("refusing to write %q outside %s", rel, absRoot)
		}
		rels = append(rels, rel)
	}
	sort.Strings(rels)

	rootCreated, err := prepareRoot(absRoot)
	if err != nil {
		return nil, err
	}

	var createdFiles, createdDirs []string
	cleanup := func() {
		for i := len(createdFiles) - 1; i >= 0; i-- {
			_ = os.Remove(createdFiles[i])
		}
		for i := len(createdDirs) - 1; i >= 0; i-- {
			_ = os.Remove(createdDirs[i])
		}
		if rootCreated {
			_ = os.Remove(absRoot)
		}
	}

	for _, rel := range rels {
		target := filepath.Join(absRoot, filepath.FromSlash(rel))
		dirs, err := mkdirTracked(absRoot, filepath.Dir(target))
		createdDirs = append(createdDirs, dirs...)
		if err != nil {
			cleanup()
			return nil, err
		}
		if err := writeNewFile(target, files[rel]); err != nil {
			cleanup()
			return nil, err
		}
		createdFiles = append(createdFiles, target)
	}
	return rels, nil
}

// prepareRoot creates root (and its parents) or accepts an existing empty
// directory. It reports whether root itself was created.
func prepareRoot(root string) (bool, error) {
	info, err := os.Lstat(root)
	switch {
	case err == nil:
		if !info.IsDir() {
			return false, fmt.Errorf("%w: %s is a file", ErrDestinationExists, root)
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			return false, fmt.Errorf("read destination: %w", err)
		}
		if len(entries) > 0 {
			return false, fmt.Errorf("%w: %s is not empty", ErrDestinationExists, root)
		}
		return false, nil
	case os.IsNotExist(err):
		if err := os.MkdirAll(filepath.Dir(root), 0o755); err != nil {
			return false, fmt.Errorf("create parent directory: %w", err)
		}
		if err := os.Mkdir(root, 0o755); err != nil {
			return false, fmt.Errorf("create destination: %w", err)
		}
		return true, nil
	default:
		return false, fmt.Errorf("inspect destination: %w", err)
	}
}

// mkdirTracked creates dir and any missing parents below root, returning the
// directories it created (outermost first).
func mkdirTracked(root, dir string) ([]string, error) {
	var missing []string
	for cur := dir; cur != root; cur = filepath.Dir(cur) {
		if _, err := os.Lstat(cur); err == nil {
			break
		}
		missing = append(missing, cur)
	}
	var created []string
	for i := len(missing) - 1; i >= 0; i-- {
		if err := os.Mkdir(missing[i], 0o755); err != nil {
			return created, fmt.Errorf("create %s: %w", missing[i], err)
		}
		created = append(created, missing[i])
	}
	return created, nil
}

func writeNewFile(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		if os.IsExist(err) {
			return fmt.Errorf("%w: %s", ErrDestinationExists, path)
		}
		return fmt.Errorf("create %s: %w", path, err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return fmt.Errorf("close %s: %w", path, err)
	}
	return nil
}

// yamlString quotes s as a YAML double-quoted scalar. JSON strings are valid
// YAML, so user-supplied titles can never break the document structure.
func yamlString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

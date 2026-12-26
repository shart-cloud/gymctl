package cli

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"gymctl/internal/focus"
	"gymctl/internal/scenario"
	"gymctl/internal/statefile"
	"gymctl/internal/variants"
)

const focusManifestFilename = "artifacts.json"

// focusMaterial is the data behind one focused repetition: the artifacts the
// learner inspects and the answer key the focused field is graded against.
type focusMaterial struct {
	key any
	// digest identifies the data. It is stored with the repetition so that a
	// changed exercise cannot be graded against an older workspace.
	digest []any
	// fresh means the data was produced by this call, so there is no stored
	// digest to compare it with.
	fresh bool
	// static means the generator could not run and the exercise's bundled
	// artifacts were used instead; note carries the reason.
	static bool
	note   string
	// capture means the artifacts include a packet capture, which tcpdump
	// may be forbidden to read below a hidden home directory.
	capture bool
	write   func(workspace string) error
	cleanup func()
}

// focusPrivateDir keeps a command-generated repetition's answer key and
// artifact manifest outside the workspace the learner works in.
func focusPrivateDir(gymDir, workspace string) string {
	return filepath.Join(gymDir, "state", ".focus", filepath.Base(workspace))
}

// focusRoot is where repetition workspaces are created. Captures go beside
// the relocated exercise workspaces when tcpdump cannot read ~/.gym.
func focusRoot(gymDir string, capture bool) (string, error) {
	root := filepath.Join(gymDir, "focus")
	if capture && tcpdumpDeniesHiddenHome() {
		parent := filepath.Dir(captureWorkspaces(gymDir))
		if err := os.Mkdir(parent, 0o700); err != nil && !os.IsExist(err) {
			return "", fmt.Errorf("create private workspace directory: %w", err)
		}
		if err := checkWorkspaceParent(parent); err != nil {
			return "", err
		}
		root = filepath.Join(parent, "focus")
	}
	return root, os.MkdirAll(root, 0o700)
}

func (o *focusOptions) material(ctx context.Context, entry *scenario.CatalogEntry, active *focus.Rep, gymDir string, seed int64, review bool) (*focusMaterial, error) {
	ex := entry.Exercise
	if ex.Spec.Generator.IsDeclarative() {
		v, err := variants.Generate(ex.Spec.Generator.Variants, variants.Options{Review: review, ExerciseName: ex.Metadata.Name, TaskDir: entry.Dir, Seed: seed})
		if err != nil {
			return nil, err
		}
		return &focusMaterial{
			key:    v.AnswerKey,
			digest: []any{v.Artifacts, v.AnswerKey},
			write: func(workspace string) error {
				return variants.WriteArtifacts(filepath.Join(workspace, "artifacts"), v.Artifacts)
			},
			cleanup: func() {},
		}, nil
	}
	if active != nil && !o.reset {
		return loadFocusMaterial(focusPrivateDir(gymDir, active.Workspace), active.Static)
	}
	return generateFocusMaterial(ctx, entry, gymDir, seed)
}

// loadFocusMaterial reads back what generateFocusMaterial stored. A command
// generator is run once per repetition: it may be slow, and nothing requires
// it to reproduce the same bytes for the same seed.
func loadFocusMaterial(private string, static bool) (*focusMaterial, error) {
	raw, err := os.ReadFile(filepath.Join(private, privateKeyFilename))
	if err != nil {
		return nil, fmt.Errorf("repetition answer key is missing; use --discard and start a new repetition")
	}
	var key any
	if err := json.Unmarshal(raw, &key); err != nil {
		return nil, fmt.Errorf("repetition answer key is unreadable; use --discard and start a new repetition")
	}
	manifest := map[string]string{}
	data, err := os.ReadFile(filepath.Join(private, focusManifestFilename))
	if err == nil {
		err = json.Unmarshal(data, &manifest)
	}
	if err != nil {
		return nil, fmt.Errorf("repetition manifest is unreadable; use --discard and start a new repetition")
	}
	return &focusMaterial{
		key:     key,
		digest:  []any{manifest, fmt.Sprintf("%x", sha256.Sum256(raw))},
		static:  static,
		write:   func(string) error { return fmt.Errorf("repetition data was already written") },
		cleanup: func() {},
	}, nil
}

func generateFocusMaterial(ctx context.Context, entry *scenario.CatalogEntry, gymDir string, seed int64) (*focusMaterial, error) {
	ex := entry.Exercise
	m := &focusMaterial{fresh: true, cleanup: func() {}}
	var src, keyPath string
	staging, genErr := runCommandGenerator(ctx, ex, entry.Dir, seed)
	if genErr == nil {
		m.cleanup = func() { _ = os.RemoveAll(staging) }
		src = staging
		keyPath = findGeneratedAnswerKey(staging, ex.Spec.Generator.AnswerKey)
		if keyPath == "" {
			m.cleanup()
			return nil, fmt.Errorf("generator wrote no answer key matching %q", ex.Spec.Generator.AnswerKey)
		}
	} else {
		keyPath = staticAnswerKey(ex, entry.Dir)
		if !generatorFallbackStatic(ex.Spec.Generator) || !hasStaticArtifacts(entry.Dir) || keyPath == "" {
			return nil, genErr
		}
		src = filepath.Join(entry.Dir, workspaceArtifactsDir)
		m.static = true
		// The command line, then the generator's last word on why it failed.
		lines := strings.Split(strings.TrimSpace(genErr.Error()), "\n")
		m.note = lines[0]
		if last := strings.TrimSpace(lines[len(lines)-1]); len(lines) > 1 && last != "" {
			m.note += ": " + last
		}
	}
	raw, err := os.ReadFile(keyPath)
	if err == nil {
		err = json.Unmarshal(raw, &m.key)
	}
	if err != nil {
		m.cleanup()
		return nil, fmt.Errorf("read generated answer key: %w", err)
	}
	manifest, err := hashArtifacts(src)
	if err != nil {
		m.cleanup()
		return nil, err
	}
	m.digest = []any{manifest, fmt.Sprintf("%x", sha256.Sum256(raw))}
	for name := range manifest {
		switch strings.ToLower(filepath.Ext(name)) {
		case ".pcap", ".pcapng", ".cap":
			m.capture = true
		}
	}
	m.write = func(workspace string) error {
		dst := filepath.Join(workspace, workspaceArtifactsDir)
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return err
		}
		// copyArtifacts leaves answer-key files behind.
		if err := copyArtifacts(src, dst); err != nil {
			return fmt.Errorf("copy generated artifacts: %w", err)
		}
		private := focusPrivateDir(gymDir, workspace)
		if err := os.MkdirAll(private, 0o700); err != nil {
			return err
		}
		if err := writePrivateAnswerKey(filepath.Join(private, privateKeyFilename), raw); err != nil {
			return fmt.Errorf("store private answer key: %w", err)
		}
		data, err := json.Marshal(manifest)
		if err != nil {
			return err
		}
		return statefile.WriteAtomic(filepath.Join(private, focusManifestFilename), data, 0o600)
	}
	return m, nil
}

// hashArtifacts maps each learner-visible file under dir to the SHA-256 of
// its bytes. Hashing bytes rather than text keeps captures and other binary
// artifacts in the repetition digest.
func hashArtifacts(dir string) (map[string]string, error) {
	manifest := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() || isAnswerKeyFile(d.Name()) {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		sum := sha256.New()
		if _, err := io.Copy(sum, f); err != nil {
			return fmt.Errorf("hash %s: %w", rel, err)
		}
		manifest[filepath.ToSlash(rel)] = fmt.Sprintf("%x", sum.Sum(nil))
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("hash generated artifacts: %w", err)
	}
	return manifest, nil
}

// focusPrompt lists the options of an authored multiple-choice field, which
// the full exercise shows in its answer form.
func focusPrompt(f scenario.AnswerField) string {
	if !f.IsMultipleChoice() {
		return f.Prompt
	}
	options := make([]string, 0, len(f.Choices))
	for _, c := range f.Choices {
		options = append(options, c.Key+") "+c.Text)
	}
	return f.Prompt + " Options: " + strings.Join(options, "  ")
}

func focusStaticNotice(reason string) string {
	notice := "Not fresh data: the exercise's generator could not run, so this repetition uses its bundled static artifacts. A pass counts once; passing the same data again records nothing."
	if reason != "" {
		notice += "\nGenerator: " + reason
	}
	return notice
}

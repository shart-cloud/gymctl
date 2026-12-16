package variants

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	mathrand "math/rand/v2"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/template"

	"gymctl/internal/scenario"
)

// Options configures a deterministic offline declarative variant run.
type Options struct {
	Review       bool
	ExerciseName string
	TaskDir      string
	Seed         int64
}

// Artifact holds a single rendered learner artifact with a validated relative
// POSIX path confined to the workspace artifacts directory.
type Artifact struct {
	RelPath string
	Content []byte
}

// Result contains the deterministic output of a declarative variant run.
// AnswerKey and AnswerKeyJSON are strictly separated from learner Artifacts so
// answers are never written into learner workspaces.
type Result struct {
	Seed          int64
	Choices       map[string]any
	Artifacts     []Artifact
	AnswerKey     map[string]any
	AnswerKeyJSON []byte
}

// Generate deterministically resolves author-defined choices for opts.Seed,
// renders templated learner artifacts, and renders the matching private answer
// key without executing any shell commands.
func Generate(spec *scenario.VariantSpec, opts Options) (*Result, error) {
	if err := scenario.ValidateVariantSpec(spec); err != nil {
		return nil, fmt.Errorf("invalid variant spec: %w", err)
	}
	if opts.Seed <= 0 {
		return nil, fmt.Errorf("variant seed must be > 0 (got %d)", opts.Seed)
	}

	selected := make(map[string]any, len(spec.Choices))
	for _, choice := range spec.Choices {
		val, err := resolveChoice(opts.ExerciseName, opts.Seed, choice)
		if err != nil {
			return nil, fmt.Errorf("resolve choice %q: %w", choice.Name, err)
		}
		selected[choice.Name] = val
	}

	// Learner artifact templates intentionally do NOT receive answerKey data.
	artifactData := map[string]any{
		"review":   opts.Review,
		"seed":     opts.Seed,
		"choices":  cloneValue(selected),
		"exercise": opts.ExerciseName,
	}

	renderedArtifacts := make([]Artifact, 0, len(spec.Artifacts))
	renderedPaths := make([]string, 0, len(spec.Artifacts))
	renderedMap := make(map[string]string, len(spec.Artifacts))

	for i, art := range spec.Artifacts {
		rawPath, err := renderTemplate(fmt.Sprintf("artifacts[%d].path", i), art.Path, artifactData)
		if err != nil {
			return nil, fmt.Errorf("render artifacts[%d].path: %w", i, err)
		}
		cleanPath, err := scenario.ValidateArtifactRelPath(rawPath)
		if err != nil {
			return nil, fmt.Errorf("artifacts[%d].path: %w", i, err)
		}
		renderedPaths = append(renderedPaths, cleanPath)

		tmplSrc := art.Template
		if strings.TrimSpace(art.TemplateFile) != "" {
			tmplSrc, err = readConfinedTemplateFile(opts.TaskDir, art.TemplateFile)
			if err != nil {
				return nil, fmt.Errorf("artifacts[%d].templateFile: %w", i, err)
			}
		}

		body, err := renderTemplate(fmt.Sprintf("artifacts[%d](%s)", i, cleanPath), tmplSrc, artifactData)
		if err != nil {
			return nil, fmt.Errorf("render artifact %q: %w", cleanPath, err)
		}

		renderedArtifacts = append(renderedArtifacts, Artifact{
			RelPath: cleanPath,
			Content: []byte(body),
		})
		renderedMap[cleanPath] = body
	}

	if err := scenario.CheckArtifactPathCollisions(renderedPaths); err != nil {
		return nil, fmt.Errorf("rendered artifacts: %w", err)
	}

	res := &Result{
		Seed:      opts.Seed,
		Choices:   selected,
		Artifacts: renderedArtifacts,
	}

	if len(spec.AnswerKey) > 0 {
		answerKeyData := map[string]any{
			"review":    opts.Review,
			"seed":      opts.Seed,
			"choices":   cloneValue(selected),
			"exercise":  opts.ExerciseName,
			"artifacts": renderedMap,
		}
		renderedKey, err := renderAnswerKeyMap(spec.AnswerKey, "answerKey", answerKeyData)
		if err != nil {
			return nil, err
		}
		encoded, err := json.MarshalIndent(renderedKey, "", "  ")
		if err != nil {
			return nil, fmt.Errorf("marshal answer key json: %w", err)
		}
		res.AnswerKey = renderedKey
		res.AnswerKeyJSON = append(encoded, '\n')
	}

	return res, nil
}

// WriteArtifacts safely writes rendered learner artifacts into dstDir.
// It enforces path confinement, rejects collisions and reserved answer-key
// filenames, and refuses to traverse or overwrite symlinks inside dstDir.
func WriteArtifacts(dstDir string, artifacts []Artifact) error {
	if strings.TrimSpace(dstDir) == "" {
		return fmt.Errorf("destination artifacts directory is empty")
	}

	cleanPaths := make([]string, len(artifacts))
	for i, art := range artifacts {
		clean, err := scenario.ValidateArtifactRelPath(art.RelPath)
		if err != nil {
			return fmt.Errorf("artifact[%d]: %w", i, err)
		}
		cleanPaths[i] = clean
	}
	if err := scenario.CheckArtifactPathCollisions(cleanPaths); err != nil {
		return err
	}

	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return fmt.Errorf("create artifacts dir: %w", err)
	}
	realDst, err := filepath.EvalSymlinks(dstDir)
	if err != nil {
		return fmt.Errorf("resolve artifacts dir: %w", err)
	}

	for i, art := range artifacts {
		clean := cleanPaths[i]
		parts := strings.Split(clean, "/")
		cur := realDst
		for _, dirSeg := range parts[:len(parts)-1] {
			cur = filepath.Join(cur, dirSeg)
			info, err := os.Lstat(cur)
			if err == nil {
				if info.Mode()&os.ModeSymlink != 0 {
					return fmt.Errorf("refusing to traverse symlink %q in artifacts dir", clean)
				}
				if !info.IsDir() {
					return fmt.Errorf("cannot create directory %q: path component is a file", clean)
				}
				continue
			}
			if !os.IsNotExist(err) {
				return fmt.Errorf("stat %q: %w", clean, err)
			}
			if err := os.Mkdir(cur, 0o755); err != nil {
				return fmt.Errorf("mkdir %q: %w", clean, err)
			}
		}

		target := filepath.Join(cur, parts[len(parts)-1])
		if info, err := os.Lstat(target); err == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("refusing to overwrite symlink %q in artifacts dir", clean)
			}
			if info.IsDir() {
				return fmt.Errorf("cannot write file %q: target is a directory", clean)
			}
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("stat %q: %w", clean, err)
		}

		rel, err := filepath.Rel(realDst, target)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return fmt.Errorf("artifact path %q escapes destination directory", clean)
		}

		if err := os.WriteFile(target, art.Content, 0o644); err != nil {
			return fmt.Errorf("write artifact %q: %w", clean, err)
		}
	}

	return nil
}

func choiceRNG(exerciseName string, seed int64, choiceName string) *mathrand.Rand {
	payload := fmt.Sprintf("gymctl-variants-v1\x00%s\x00%d\x00%s", exerciseName, seed, choiceName)
	digest := sha256.Sum256([]byte(payload))
	return mathrand.New(mathrand.NewChaCha8(digest))
}

func resolveChoice(exerciseName string, seed int64, choice scenario.VariantChoice) (any, error) {
	rng := choiceRNG(exerciseName, seed, choice.Name)

	if len(choice.Values) > 0 {
		n := len(choice.Values)
		if choice.Count == nil {
			return normalizeValue(choice.Values[rng.IntN(n)]), nil
		}
		count := *choice.Count
		indices := make([]int, n)
		for i := range indices {
			indices[i] = i
		}
		out := make([]any, count)
		for i := 0; i < count; i++ {
			j := i + rng.IntN(n-i)
			indices[i], indices[j] = indices[j], indices[i]
			out[i] = normalizeValue(choice.Values[indices[i]])
		}
		return out, nil
	}

	n, err := scenario.RangeCardinality(choice.Range)
	if err != nil {
		return nil, err
	}
	step := int64(1)
	if choice.Range.Step != nil {
		step = *choice.Range.Step
	}
	if choice.Count == nil {
		idx := rng.Uint64N(n)
		return rangeValueAt(choice.Range.Min, step, idx), nil
	}

	count := uint64(*choice.Count)
	out := make([]any, count)
	swaps := make(map[uint64]uint64, count)
	for i := uint64(0); i < count; i++ {
		j := i + rng.Uint64N(n-i)
		vi := i
		if mapped, ok := swaps[i]; ok {
			vi = mapped
		}
		vj := j
		if mapped, ok := swaps[j]; ok {
			vj = mapped
		}
		swaps[j] = vi
		out[i] = rangeValueAt(choice.Range.Min, step, vj)
	}
	return out, nil
}

func rangeValueAt(minVal, step int64, idx uint64) int64 {
	return int64(uint64(minVal) + idx*uint64(step))
}

func renderTemplate(name, src string, data map[string]any) (string, error) {
	tmpl, err := template.New(name).
		Option("missingkey=error").
		Funcs(templateFuncMap()).
		Parse(src)
	if err != nil {
		return "", fmt.Errorf("parse template: %w", err)
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return "", fmt.Errorf("execute template: %w", err)
	}
	return buf.String(), nil
}

func renderAnswerKeyMap(m map[string]any, prefix string, data map[string]any) (map[string]any, error) {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	out := make(map[string]any, len(m))
	for _, k := range keys {
		rendered, err := renderAnswerKeyValue(m[k], prefix+"."+k, data)
		if err != nil {
			return nil, err
		}
		out[k] = rendered
	}
	return out, nil
}

func renderAnswerKeyValue(v any, pathLabel string, data map[string]any) (any, error) {
	switch val := v.(type) {
	case string:
		rendered, err := renderTemplate(pathLabel, val, data)
		if err != nil {
			return nil, fmt.Errorf("render %s: %w", pathLabel, err)
		}
		return rendered, nil
	case map[string]any:
		return renderAnswerKeyMap(val, pathLabel, data)
	case []any:
		out := make([]any, len(val))
		for i, elem := range val {
			rendered, err := renderAnswerKeyValue(elem, fmt.Sprintf("%s[%d]", pathLabel, i), data)
			if err != nil {
				return nil, err
			}
			out[i] = rendered
		}
		return out, nil
	default:
		return normalizeValue(val), nil
	}
}

func readConfinedTemplateFile(taskDir, relPath string) (string, error) {
	if strings.TrimSpace(taskDir) == "" {
		return "", fmt.Errorf("templateFile %q requires a task directory", relPath)
	}
	cleanRel, err := scenario.ValidateTemplateRelPath(relPath)
	if err != nil {
		return "", err
	}

	absTaskDir, err := filepath.Abs(taskDir)
	if err != nil {
		return "", fmt.Errorf("resolve task dir: %w", err)
	}
	realTaskDir, err := filepath.EvalSymlinks(absTaskDir)
	if err != nil {
		return "", fmt.Errorf("resolve task dir symlinks: %w", err)
	}

	candidate := filepath.Join(realTaskDir, filepath.FromSlash(cleanRel))
	realCandidate, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", fmt.Errorf("open templateFile %q: %w", cleanRel, err)
	}

	rel, err := filepath.Rel(realTaskDir, realCandidate)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("templateFile %q escapes task directory", relPath)
	}

	info, err := os.Stat(realCandidate)
	if err != nil {
		return "", fmt.Errorf("stat templateFile %q: %w", cleanRel, err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("templateFile %q is a directory", cleanRel)
	}

	raw, err := os.ReadFile(realCandidate)
	if err != nil {
		return "", fmt.Errorf("read templateFile %q: %w", cleanRel, err)
	}
	return string(raw), nil
}

func normalizeValue(v any) any {
	switch val := v.(type) {
	case float64:
		if !math.IsNaN(val) && !math.IsInf(val, 0) && math.Trunc(val) == val && val >= -9007199254740992 && val <= 9007199254740992 {
			return int64(val)
		}
		return val
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, elem := range val {
			out[k] = normalizeValue(elem)
		}
		return out
	case []any:
		out := make([]any, len(val))
		for i, elem := range val {
			out[i] = normalizeValue(elem)
		}
		return out
	default:
		return val
	}
}

func cloneValue(v any) any {
	return normalizeValue(v)
}

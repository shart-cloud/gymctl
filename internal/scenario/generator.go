package scenario

import (
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	GeneratorModeCommand     = "command"
	GeneratorModeDeclarative = "declarative"

	// MaxVariantChoiceCount bounds distinct sampling without replacement so a
	// huge range cannot trigger unbounded allocations.
	MaxVariantChoiceCount = 10000
)

var variantChoiceNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// IsConfigured reports whether a generator spec defines either a command or
// declarative variants.
func (g *GeneratorSpec) IsConfigured() bool {
	if g == nil {
		return false
	}
	return len(g.Command) > 0 || g.Variants != nil
}

// IsCommand reports whether the generator uses external command execution.
func (g *GeneratorSpec) IsCommand() bool {
	if g == nil {
		return false
	}
	return len(g.Command) > 0 && g.Variants == nil
}

// IsDeclarative reports whether the generator uses offline declarative variants.
func (g *GeneratorSpec) IsDeclarative() bool {
	if g == nil {
		return false
	}
	return g.Variants != nil && len(g.Command) == 0
}

// ResolvedMode returns the normalized generator mode ("command" or
// "declarative") inferred from Mode or populated fields.
func (g *GeneratorSpec) ResolvedMode() string {
	if g == nil {
		return ""
	}
	if m := strings.ToLower(strings.TrimSpace(g.Mode)); m != "" {
		return m
	}
	if g.Variants != nil && len(g.Command) == 0 {
		return GeneratorModeDeclarative
	}
	if len(g.Command) > 0 && g.Variants == nil {
		return GeneratorModeCommand
	}
	return ""
}

// ValidateGeneratorSpec validates semantic rules for spec.generator.
func ValidateGeneratorSpec(gen *GeneratorSpec, envType string) error {
	if gen == nil {
		return nil
	}

	mode := strings.ToLower(strings.TrimSpace(gen.Mode))
	hasCommand := len(gen.Command) > 0
	hasVariants := gen.Variants != nil

	if hasCommand && hasVariants {
		return fmt.Errorf("generator cannot configure both command and variants")
	}

	switch mode {
	case "":
		if !hasCommand && !hasVariants {
			return fmt.Errorf("generator requires either command or variants")
		}
	case GeneratorModeCommand:
		if !hasCommand {
			return fmt.Errorf("generator mode %q requires non-empty command", mode)
		}
	case GeneratorModeDeclarative:
		if !hasVariants {
			return fmt.Errorf("generator mode %q requires variants", mode)
		}
	default:
		return fmt.Errorf("unsupported generator mode %q (expected %q or %q)", gen.Mode, GeneratorModeCommand, GeneratorModeDeclarative)
	}

	if hasCommand {
		if strings.TrimSpace(gen.Command[0]) == "" {
			return fmt.Errorf("generator command[0] must not be empty")
		}
		return nil
	}

	if trimmedEnv := strings.TrimSpace(envType); trimmedEnv != "" && trimmedEnv != "local" {
		return fmt.Errorf("declarative generator variants are only supported for local exercises (got environment %q)", envType)
	}

	return ValidateVariantSpec(gen.Variants)
}

// ValidateVariantSpec validates author-defined choices, artifact definitions,
// path safety, static output collisions, and answer key structure.
func ValidateVariantSpec(spec *VariantSpec) error {
	if spec == nil {
		return fmt.Errorf("variants spec is nil")
	}
	if len(spec.Choices) == 0 {
		return fmt.Errorf("variants requires at least one choice")
	}

	seenChoices := make(map[string]struct{}, len(spec.Choices))
	for i, c := range spec.Choices {
		if err := validateVariantChoice(c, seenChoices); err != nil {
			return fmt.Errorf("variants.choices[%d]: %w", i, err)
		}
	}

	if len(spec.Artifacts) == 0 {
		return fmt.Errorf("variants requires at least one artifact")
	}

	staticPaths := make([]string, 0, len(spec.Artifacts))
	for i, a := range spec.Artifacts {
		if err := validateVariantArtifact(a); err != nil {
			return fmt.Errorf("variants.artifacts[%d]: %w", i, err)
		}
		if !containsTemplateDelimiters(a.Path) {
			clean, err := ValidateArtifactRelPath(a.Path)
			if err != nil {
				return fmt.Errorf("variants.artifacts[%d].path: %w", i, err)
			}
			staticPaths = append(staticPaths, clean)
		}
	}

	if err := CheckArtifactPathCollisions(staticPaths); err != nil {
		return fmt.Errorf("variants.artifacts: %w", err)
	}

	if spec.AnswerKey != nil {
		if err := validateAnswerKeyMap(spec.AnswerKey, "variants.answerKey"); err != nil {
			return err
		}
	}

	return nil
}

func validateVariantChoice(c VariantChoice, seen map[string]struct{}) error {
	name := strings.TrimSpace(c.Name)
	if name == "" {
		return fmt.Errorf("choice name is required")
	}
	if name != c.Name || !variantChoiceNameRe.MatchString(name) {
		return fmt.Errorf("invalid choice name %q (must match ^[A-Za-z_][A-Za-z0-9_]*$)", c.Name)
	}
	if _, dup := seen[name]; dup {
		return fmt.Errorf("duplicate choice name %q", name)
	}
	seen[name] = struct{}{}

	hasValues := len(c.Values) > 0
	hasRange := c.Range != nil
	if hasValues && hasRange {
		return fmt.Errorf("choice %q cannot set both values and range", name)
	}
	if !hasValues && !hasRange {
		return fmt.Errorf("choice %q must specify non-empty values or range", name)
	}

	var available uint64
	if hasValues {
		for idx, v := range c.Values {
			if v == nil {
				return fmt.Errorf("choice %q values[%d] must not be null", name, idx)
			}
		}
		available = uint64(len(c.Values))
	} else {
		n, err := RangeCardinality(c.Range)
		if err != nil {
			return fmt.Errorf("choice %q range: %w", name, err)
		}
		available = n
	}

	if c.Count != nil {
		if *c.Count < 1 {
			return fmt.Errorf("choice %q count must be >= 1 (got %d)", name, *c.Count)
		}
		if *c.Count > MaxVariantChoiceCount {
			return fmt.Errorf("choice %q count %d exceeds maximum %d", name, *c.Count, MaxVariantChoiceCount)
		}
		if uint64(*c.Count) > available {
			return fmt.Errorf("choice %q count %d exceeds available options (%d)", name, *c.Count, available)
		}
	}

	return nil
}

// RangeCardinality returns the number of values in an inclusive stepped range.
func RangeCardinality(r *VariantIntRange) (uint64, error) {
	if r == nil {
		return 0, fmt.Errorf("range is nil")
	}
	step := int64(1)
	if r.Step != nil {
		step = *r.Step
	}
	if step <= 0 {
		return 0, fmt.Errorf("step must be >= 1 (got %d)", step)
	}
	if r.Min > r.Max {
		return 0, fmt.Errorf("min (%d) must be <= max (%d)", r.Min, r.Max)
	}
	// Compute (Max - Min) in unsigned space to avoid signed int64 overflow.
	span := uint64(r.Max) - uint64(r.Min)
	steps := span / uint64(step)
	if steps == ^uint64(0) {
		return 0, fmt.Errorf("range cardinality overflows uint64")
	}
	return steps + 1, nil
}

func validateVariantArtifact(a VariantArtifact) error {
	if strings.TrimSpace(a.Path) == "" {
		return fmt.Errorf("path is required")
	}
	if containsTemplateDelimiters(a.Path) {
		if err := validateTemplatedPathPreliminary(a.Path); err != nil {
			return fmt.Errorf("path: %w", err)
		}
	} else {
		if _, err := ValidateArtifactRelPath(a.Path); err != nil {
			return fmt.Errorf("path: %w", err)
		}
	}

	hasTemplate := a.Template != ""
	hasTemplateFile := strings.TrimSpace(a.TemplateFile) != ""
	if hasTemplate && hasTemplateFile {
		return fmt.Errorf("artifact %q cannot set both template and templateFile", a.Path)
	}
	if !hasTemplate && !hasTemplateFile {
		return fmt.Errorf("artifact %q must set either template or templateFile", a.Path)
	}
	if hasTemplateFile {
		if _, err := ValidateTemplateRelPath(a.TemplateFile); err != nil {
			return fmt.Errorf("templateFile: %w", err)
		}
	}
	return nil
}

func validateAnswerKeyMap(m map[string]any, prefix string) error {
	for k, v := range m {
		if strings.TrimSpace(k) == "" {
			return fmt.Errorf("%s contains empty key", prefix)
		}
		if nested, ok := v.(map[string]any); ok {
			if err := validateAnswerKeyMap(nested, prefix+"."+k); err != nil {
				return err
			}
		}
	}
	return nil
}

func containsTemplateDelimiters(s string) bool {
	return strings.Contains(s, "{{") || strings.Contains(s, "}}")
}

func validateTemplatedPathPreliminary(raw string) error {
	if strings.ContainsRune(raw, '\x00') {
		return fmt.Errorf("path %q contains NUL byte", raw)
	}
	if strings.Contains(raw, "\\") {
		return fmt.Errorf("path %q must use forward slashes", raw)
	}
	if strings.HasPrefix(raw, "/") || hasWindowsDrivePrefix(raw) {
		return fmt.Errorf("path %q must be relative", raw)
	}
	for _, seg := range strings.Split(raw, "/") {
		if seg == ".." {
			return fmt.Errorf("path %q escapes workspace directory", raw)
		}
	}
	return nil
}

// ValidateArtifactRelPath validates that raw is a safe relative file path
// confined inside the learner artifacts directory and does not look like an
// answer key file. Returns the cleaned POSIX-style relative path.
func ValidateArtifactRelPath(raw string) (string, error) {
	clean, err := validateConfinedRelPath(raw, "artifact")
	if err != nil {
		return "", err
	}
	for _, seg := range strings.Split(clean, "/") {
		if IsAnswerKeyFilename(seg) {
			return "", fmt.Errorf("artifact path %q uses reserved answer-key naming", raw)
		}
	}
	return clean, nil
}

// ValidateTemplateRelPath validates that raw is a safe relative file path
// confined inside the exercise task directory.
func ValidateTemplateRelPath(raw string) (string, error) {
	return validateConfinedRelPath(raw, "templateFile")
}

func validateConfinedRelPath(raw, label string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", fmt.Errorf("%s path is empty", label)
	}
	if raw != strings.TrimSpace(raw) {
		return "", fmt.Errorf("%s path %q must not have leading or trailing whitespace", label, raw)
	}
	if strings.ContainsRune(raw, '\x00') {
		return "", fmt.Errorf("%s path %q contains NUL byte", label, raw)
	}
	if strings.Contains(raw, "\\") {
		return "", fmt.Errorf("%s path %q must use forward slashes", label, raw)
	}
	if strings.HasPrefix(raw, "/") || filepath.IsAbs(raw) || hasWindowsDrivePrefix(raw) {
		return "", fmt.Errorf("%s path %q must be relative", label, raw)
	}
	if strings.HasSuffix(raw, "/") {
		return "", fmt.Errorf("%s path %q must name a file, not a directory", label, raw)
	}
	for _, seg := range strings.Split(raw, "/") {
		if seg == ".." {
			return "", fmt.Errorf("%s path %q escapes target directory", label, raw)
		}
	}

	clean := path.Clean(raw)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
		return "", fmt.Errorf("%s path %q escapes target directory", label, raw)
	}
	return clean, nil
}

func hasWindowsDrivePrefix(s string) bool {
	if len(s) < 2 {
		return false
	}
	c := s[0]
	return ((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')) && s[1] == ':'
}

// IsAnswerKeyFilename reports whether a path segment uses reserved answer-key
// naming that must never appear in learner workspaces.
func IsAnswerKeyFilename(name string) bool {
	lower := strings.ToLower(name)
	if strings.Contains(lower, "answer-key") || strings.Contains(lower, "answer_key") {
		return true
	}
	for _, suffix := range []string{".key.json", ".key.yaml", ".key.yml"} {
		if strings.HasSuffix(lower, suffix) {
			return true
		}
	}
	return false
}

// CheckArtifactPathCollisions detects duplicate paths (case-insensitive on
// normalized POSIX paths) and file-vs-directory prefix collisions (such as
// "data" and "data/sales.csv").
func CheckArtifactPathCollisions(paths []string) error {
	seenFiles := make(map[string]string, len(paths))
	seenDirs := make(map[string]string, len(paths))

	for _, p := range paths {
		clean := path.Clean(p)
		norm := strings.ToLower(clean)

		if prev, exists := seenFiles[norm]; exists {
			return fmt.Errorf("output path collision between %q and %q", prev, p)
		}
		if prev, exists := seenDirs[norm]; exists {
			return fmt.Errorf("output path collision: file %q collides with directory prefix of %q", p, prev)
		}

		// Record every parent directory segment and verify it does not collide
		// with an already-declared file.
		parts := strings.Split(norm, "/")
		for i := 1; i < len(parts); i++ {
			dirPrefix := strings.Join(parts[:i], "/")
			if prev, exists := seenFiles[dirPrefix]; exists {
				return fmt.Errorf("output path collision: directory prefix of %q collides with file %q", p, prev)
			}
			if _, exists := seenDirs[dirPrefix]; !exists {
				seenDirs[dirPrefix] = p
			}
		}

		seenFiles[norm] = p
	}
	return nil
}

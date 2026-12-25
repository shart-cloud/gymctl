package scenario

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// AnswerEnvPrefix starts the environment variable that answers one field:
// ANSWER_<KEY>, with the key upper-cased and every other character as "_".
const AnswerEnvPrefix = "ANSWER_"

// FieldType returns the field's grading type, "string" when unset. "text" is
// the same as "string".
func (f AnswerField) FieldType() string {
	t := strings.ToLower(strings.TrimSpace(f.Type))
	switch t {
	case "", "text":
		return "string"
	}
	return t
}

// TakesInput reports whether the learner types or picks a value for the field.
// file_sha256 fields are graded from a file instead.
func (f AnswerField) TakesInput() bool {
	return f.FieldType() != "file_sha256"
}

// EnvVar returns the environment variable that answers this field.
func (f AnswerField) EnvVar() string {
	return AnswerEnvVar(f.Key)
}

// AnswerEnvVar maps an answer key such as "c2_domain" to ANSWER_C2_DOMAIN.
func AnswerEnvVar(key string) string {
	var b strings.Builder
	b.WriteString(AnswerEnvPrefix)
	for _, r := range strings.TrimSpace(key) {
		switch {
		case r >= 'a' && r <= 'z':
			b.WriteRune(r - 'a' + 'A')
		case (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

// MatchChoice finds the choice an answer names: its key (A), value (syn) or
// text, ignoring case and surrounding space.
func (f AnswerField) MatchChoice(input string) (AnswerChoice, bool) {
	in := strings.TrimSpace(input)
	if in == "" {
		return AnswerChoice{}, false
	}
	for _, c := range f.Choices {
		if strings.EqualFold(in, c.Key) {
			return c, true
		}
	}
	for _, c := range f.Choices {
		if (c.Value != "" && normalizeChoiceValue(in) == normalizeChoiceValue(c.Value)) || strings.EqualFold(in, strings.TrimSpace(c.Text)) {
			return c, true
		}
	}
	return AnswerChoice{}, false
}

// ChoiceMatchesExpected reports whether choice c is the expected answer. The
// expected value may be the choice's value, key or text.
func ChoiceMatchesExpected(c AnswerChoice, expected string) bool {
	want := strings.TrimSpace(expected)
	if want == "" {
		return false
	}
	if c.Value != "" {
		return strings.EqualFold(want, c.Value)
	}
	return strings.EqualFold(want, c.Key) || strings.EqualFold(want, strings.TrimSpace(c.Text))
}

// IsMultipleChoice reports whether the learner picks from a list of options.
// A choice field whose options come from distractors has none until its
// answer key exists, and is answered by typing the value until then.
func (f AnswerField) IsMultipleChoice() bool {
	return f.FieldType() == "choice" && len(f.Choices) > 0
}

// ChoiceKeys lists the choice keys, for prompts such as "A-D".
func (f AnswerField) ChoiceKeys() []string {
	keys := make([]string, 0, len(f.Choices))
	for _, c := range f.Choices {
		keys = append(keys, c.Key)
	}
	return keys
}

// Environment variables a field grader command runs with, next to
// GYM_WORKDIR and GYM_ANSWER_KEY, which script checks also receive.
const (
	GraderValueEnv     = "GYM_ANSWER_VALUE"
	GraderFieldEnv     = "GYM_ANSWER_FIELD"
	GraderArtifactsEnv = "GYM_ARTIFACTS"
)

const (
	defaultGraderTimeout = 30 * time.Second
	maxGraderTimeout     = 5 * time.Minute
)

// TimeoutDuration returns how long the grader may run.
func (g *AnswerGrader) TimeoutDuration() time.Duration {
	if g == nil || strings.TrimSpace(g.Timeout) == "" {
		return defaultGraderTimeout
	}
	d, err := time.ParseDuration(strings.TrimSpace(g.Timeout))
	if err != nil || d <= 0 || d > maxGraderTimeout {
		return defaultGraderTimeout
	}
	return d
}

// Validate checks a grader's shape. It runs nothing.
func (g *AnswerGrader) Validate() error {
	if len(g.Command) == 0 || strings.TrimSpace(g.Command[0]) == "" {
		return fmt.Errorf("grader.command needs a program to run")
	}
	if t := strings.TrimSpace(g.Timeout); t != "" {
		d, err := time.ParseDuration(t)
		if err != nil || d <= 0 {
			return fmt.Errorf("grader.timeout %q is not a positive duration such as 30s", g.Timeout)
		}
		if d > maxGraderTimeout {
			return fmt.Errorf("grader.timeout %q is longer than %s", g.Timeout, maxGraderTimeout)
		}
	}
	return nil
}

var answerFieldTypes = map[string]bool{
	"string": true, "int": true, "number": true, "set": true, "choice": true, "file_sha256": true,
	TypeUTCTimestamp: true, TypeHostname: true,
}

var skillIDPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// BuildsOnSkill returns the skill a field builds on when buildsOn does not
// name another field of the same exercise, which always takes precedence.
func (spec *AnswerSpec) BuildsOnSkill(f AnswerField) string {
	if spec == nil || f.BuildsOn == "" {
		return ""
	}
	for _, other := range spec.Fields {
		if other.Key == f.BuildsOn {
			return ""
		}
	}
	return f.BuildsOn
}

// UnresolvedBuildsOn reports, by exercise name, every field whose buildsOn
// names a skill that no answer field in the given exercises teaches. A single
// exercise cannot be checked alone: the skill may live anywhere in its pack.
func UnresolvedBuildsOn(exercises []*Exercise) map[string][]string {
	taught := map[string]bool{}
	for _, ex := range exercises {
		if ex == nil || ex.Spec.Answers == nil {
			continue
		}
		for _, f := range ex.Spec.Answers.Fields {
			if skill := strings.TrimSpace(f.Skill); skill != "" {
				taught[skill] = true
			}
		}
	}
	issues := map[string][]string{}
	for _, ex := range exercises {
		if ex == nil || ex.Spec.Answers == nil {
			continue
		}
		for _, f := range ex.Spec.Answers.Fields {
			if skill := ex.Spec.Answers.BuildsOnSkill(f); skill != "" && !taught[skill] {
				issues[ex.Metadata.Name] = append(issues[ex.Metadata.Name], fmt.Sprintf("field %s builds on %q, which is neither an earlier field nor a skill taught in this pack", f.Key, skill))
			}
		}
	}
	return issues
}

// ValidateAnswerSpec checks the rules JSON schema cannot express: unique keys,
// known types, and well-formed choices on multiple-choice fields.
func ValidateAnswerSpec(spec *AnswerSpec) error {
	if spec == nil {
		return nil
	}
	seenKeys := map[string]bool{}
	seenEnv := map[string]string{}
	for i, f := range spec.Fields {
		key := strings.TrimSpace(f.Key)
		if key == "" {
			return fmt.Errorf("answers.fields[%d]: key is required", i)
		}
		if seenKeys[key] {
			return fmt.Errorf("answers.fields[%d]: duplicate key %q", i, key)
		}
		if f.BuildsOn != "" && !seenKeys[f.BuildsOn] {
			// Anything that is not an earlier field is read as a skill taught
			// elsewhere in the pack. UnresolvedBuildsOn checks that it exists.
			if f.BuildsOn == key || slices.ContainsFunc(spec.Fields[i:], func(later AnswerField) bool { return strings.TrimSpace(later.Key) == f.BuildsOn }) {
				return fmt.Errorf("field %s must build on an earlier field, got %q", key, f.BuildsOn)
			}
			if !skillIDPattern.MatchString(f.BuildsOn) {
				return fmt.Errorf("field %s must build on an earlier field or a skill id such as tshark-fields, got %q", key, f.BuildsOn)
			}
			if f.BuildsOn == strings.TrimSpace(f.Skill) {
				return fmt.Errorf("field %s cannot build on its own skill %q", key, f.BuildsOn)
			}
		}
		seenKeys[key] = true
		if other, ok := seenEnv[f.EnvVar()]; ok {
			return fmt.Errorf("answers.fields[%d]: keys %q and %q both map to %s", i, other, key, f.EnvVar())
		}
		seenEnv[f.EnvVar()] = key

		t := f.FieldType()
		if !answerFieldTypes[t] {
			return fmt.Errorf("answers.fields[%d] (%s): unknown type %q", i, key, f.Type)
		}
		if f.Grader != nil {
			if f.Expect != nil {
				return fmt.Errorf("answers.fields[%d] (%s): use either expect or grader, not both", i, key)
			}
			if t != "string" {
				return fmt.Errorf("answers.fields[%d] (%s): grader only applies to text fields", i, key)
			}
			if f.Contains || f.CaseInsensitive {
				return fmt.Errorf("answers.fields[%d] (%s): contains and caseInsensitive do not apply to a graded field; the grader decides", i, key)
			}
			if err := f.Grader.Validate(); err != nil {
				return fmt.Errorf("answers.fields[%d] (%s): %w", i, key, err)
			}
		}
		if f.Contains && t != "string" {
			return fmt.Errorf("answers.fields[%d] (%s): contains only applies to text fields", i, key)
		}
		if (f.Tolerance != nil || f.TolerancePercent != nil) && t != "number" {
			return fmt.Errorf("answers.fields[%d] (%s): tolerance only applies to number fields", i, key)
		}
		if f.Expect != nil && f.Expect.FromKey == "" && f.Expect.Value != nil {
			literal := fmt.Sprint(f.Expect.Value)
			switch t {
			case TypeUTCTimestamp:
				if _, err := ParseUTCTime(literal); err != nil {
					return fmt.Errorf("answers.fields[%d] (%s): expected value is not a UTC time such as 2025-11-02T02:30:14Z", i, key)
				}
			case TypeHostname:
				if _, err := NormalizeHostname(literal); err != nil {
					return fmt.Errorf("answers.fields[%d] (%s): expected value is not a host name", i, key)
				}
			}
		}
		if t != "choice" {
			if len(f.Choices) > 0 || f.Distractors != nil {
				return fmt.Errorf("answers.fields[%d] (%s): choices and distractors need type: choice", i, key)
			}
			continue
		}
		if f.Distractors != nil {
			if err := validateDistractors(f); err != nil {
				return fmt.Errorf("answers.fields[%d] (%s): %w", i, key, err)
			}
			continue
		}
		if len(f.Choices) < 2 {
			return fmt.Errorf("answers.fields[%d] (%s): a choice field needs at least 2 choices", i, key)
		}
		seenChoice := map[string]bool{}
		for j, c := range f.Choices {
			ck := strings.ToUpper(strings.TrimSpace(c.Key))
			if ck == "" || strings.TrimSpace(c.Text) == "" {
				return fmt.Errorf("answers.fields[%d] (%s).choices[%d]: key and text are required", i, key, j)
			}
			if seenChoice[ck] {
				return fmt.Errorf("answers.fields[%d] (%s): duplicate choice key %q", i, key, c.Key)
			}
			seenChoice[ck] = true
		}
		if f.Expect != nil && f.Expect.FromKey == "" && f.Expect.Value != nil {
			want := fmt.Sprint(f.Expect.Value)
			found := false
			for _, c := range f.Choices {
				if ChoiceMatchesExpected(c, want) {
					found = true
					break
				}
			}
			if !found {
				return fmt.Errorf("answers.fields[%d] (%s): expected value %q is not one of the choices", i, key, want)
			}
		}
	}
	return nil
}

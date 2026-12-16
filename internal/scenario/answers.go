package scenario

import (
	"fmt"
	"strings"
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

var answerFieldTypes = map[string]bool{
	"string": true, "int": true, "number": true, "set": true, "choice": true, "file_sha256": true,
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
			return fmt.Errorf("field %s must build on an earlier field, got %q", key, f.BuildsOn)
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
		if f.Contains && t != "string" {
			return fmt.Errorf("answers.fields[%d] (%s): contains only applies to text fields", i, key)
		}
		if (f.Tolerance != nil || f.TolerancePercent != nil) && t != "number" {
			return fmt.Errorf("answers.fields[%d] (%s): tolerance only applies to number fields", i, key)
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

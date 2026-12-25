package scenario

import (
	"fmt"
	"strconv"
	"strings"
)

// ParseAnswerInt reads an integer answer the way a learner writes one: plain
// decimal ("53972", "-4") or 0x-prefixed hex ("0xd2d4", "0XD2D4"). Other
// prefixes are not numbers here, so a leading zero stays decimal ("010" is 10)
// and "0b101" or "1e3" is rejected.
func ParseAnswerInt(raw string) (int64, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, fmt.Errorf("empty integer")
	}
	sign, digits := "", s
	if digits[0] == '+' || digits[0] == '-' {
		sign, digits = digits[:1], digits[1:]
	}
	if len(digits) > 2 && (digits[:2] == "0x" || digits[:2] == "0X") {
		return strconv.ParseInt(sign+digits[2:], 16, 64)
	}
	return strconv.ParseInt(sign+digits, 10, 64)
}

// AcceptedChoiceInputs lists everything MatchChoice accepts for the field, one
// entry per choice: its key first, then its value and text when they differ
// (for example "A (yes)", "B (no)").
func (f AnswerField) AcceptedChoiceInputs() []string {
	out := make([]string, 0, len(f.Choices))
	for _, c := range f.Choices {
		var alt []string
		for _, v := range []string{c.Value, c.Text} {
			v = strings.TrimSpace(v)
			if v == "" || strings.EqualFold(v, c.Key) {
				continue
			}
			if len(alt) == 1 && strings.EqualFold(alt[0], v) {
				continue
			}
			alt = append(alt, v)
		}
		if len(alt) == 0 {
			out = append(out, c.Key)
			continue
		}
		out = append(out, fmt.Sprintf("%s (%s)", c.Key, strings.Join(alt, " / ")))
	}
	return out
}

// AlsoAccepted is the value a learner may type for this choice instead of its
// key or its text, or "" when there is none.
func (c AnswerChoice) AlsoAccepted() string {
	v := strings.TrimSpace(c.Value)
	if v == "" || strings.EqualFold(v, c.Key) || strings.EqualFold(v, strings.TrimSpace(c.Text)) {
		return ""
	}
	return v
}

// Line is how a choice is listed for the learner: its key and text, then the
// value that is accepted as well, so every accepted input is on screen.
func (c AnswerChoice) Line() string {
	line := c.Key + "  " + c.Text
	if v := c.AlsoAccepted(); v != "" {
		line += "  (or " + v + ")"
	}
	return line
}

// NormalizeAnswer checks one typed answer against its field before it is
// saved. A multiple-choice answer becomes its choice key; an integer must be
// decimal or 0x hex; a UTC timestamp and a host name must read as one. Other
// types are stored as typed. The error names the field and the accepted
// forms, and never the expected answer.
func (f AnswerField) NormalizeAnswer(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", nil
	}
	switch {
	case f.IsMultipleChoice():
		c, ok := f.MatchChoice(v)
		if !ok {
			return "", fmt.Errorf("%s: %q is not one of the choices; accepted values: %s", f.Key, v, strings.Join(f.AcceptedChoiceInputs(), ", "))
		}
		return c.Key, nil
	case f.FieldType() == "int":
		if _, err := ParseAnswerInt(v); err != nil {
			return "", fmt.Errorf("%s: %q is not an integer; give a whole number in decimal, or in hex with a 0x prefix", f.Key, v)
		}
	case f.FieldType() == TypeUTCTimestamp:
		if _, err := ParseUTCTime(v); err != nil {
			return "", fmt.Errorf("%s: %q is not a UTC time; write it as %s", f.Key, v, UTCTimestampForms)
		}
	case f.FieldType() == TypeHostname:
		if _, err := NormalizeHostname(v); err != nil {
			return "", fmt.Errorf("%s: %q is not a host name; %w", f.Key, v, err)
		}
	}
	return v, nil
}

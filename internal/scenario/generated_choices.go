package scenario

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"math/rand/v2"
	"net/netip"
	"sort"
	"strconv"
	"strings"

	"github.com/itchyny/gojq"
)

const (
	defaultDistractorCount = 3
	maxDistractorCount     = 9
)

// validateDistractors checks a generated multiple-choice field: its options
// come from the answer key, so it needs expect.fromKey and no fixed choices.
func validateDistractors(f AnswerField) error {
	if len(f.Choices) > 0 {
		return errors.New("use choices or distractors, not both")
	}
	if f.Expect == nil || strings.TrimSpace(f.Expect.FromKey) == "" {
		return errors.New("distractors need expect.fromKey")
	}
	if n := f.Distractors.Count; n < 0 || n > maxDistractorCount {
		return fmt.Errorf("distractors.count must be 1-%d", maxDistractorCount)
	}
	for _, expr := range []string{f.Expect.FromKey, f.Distractors.FromKey} {
		if strings.TrimSpace(expr) == "" {
			continue
		}
		if _, err := gojq.Parse(expr); err != nil {
			return fmt.Errorf("invalid jq expression %q: %w", expr, err)
		}
	}
	return nil
}

// ResolveGeneratedChoices returns fields with the options of every distractors
// field filled in from the answer key. The options are the expected value and
// wrong values, shuffled by seed and the field key, so every caller that
// resolves the same attempt sees the same letters. A field whose expected
// value cannot be read, or that finds no wrong values, keeps no choices and is
// answered by typing.
func ResolveGeneratedChoices(fields []AnswerField, keyData any, seed int64) []AnswerField {
	out := make([]AnswerField, len(fields))
	copy(out, fields)
	for i, f := range out {
		if f.Distractors == nil || f.FieldType() != "choice" || f.Expect == nil {
			continue
		}
		out[i].Choices = nil
		want, ok := jqScalar(f.Expect.FromKey, keyData)
		if !ok {
			continue
		}
		out[i].Choices = buildGeneratedChoices(f, want, keyData, seed)
	}
	return out
}

func buildGeneratedChoices(f AnswerField, want string, keyData any, seed int64) []AnswerChoice {
	count := f.Distractors.Count
	if count == 0 {
		count = defaultDistractorCount
	}
	rng := choiceRand(seed, f.Key)
	kind := valueKind(want)

	seen := map[string]bool{normalizeChoiceValue(want): true}
	var wrong []string
	add := func(values []string) {
		for _, v := range values {
			n := normalizeChoiceValue(v)
			if len(wrong) == count || n == "" || seen[n] {
				continue
			}
			seen[n] = true
			wrong = append(wrong, v)
		}
	}

	if expr := strings.TrimSpace(f.Distractors.FromKey); expr != "" {
		add(jqScalars(expr, keyData))
	}
	pool := keyValuesOfKind(keyData, kind)
	shuffleStrings(rng, pool)
	near := nearMisses(rng, want, kind, count*3)
	if kind == kindInt {
		// Other numbers in the key (ports, seeds) make poor wrong counts.
		add(near)
	} else {
		add(pool)
		add(near)
	}
	if len(wrong) == 0 {
		return nil
	}

	values := append([]string{want}, wrong...)
	shuffleStrings(rng, values)
	choices := make([]AnswerChoice, len(values))
	for i, v := range values {
		choices[i] = AnswerChoice{Key: string(rune('A' + i)), Text: v, Value: v}
	}
	return choices
}

func choiceRand(seed int64, fieldKey string) *rand.Rand {
	h := fnv.New64a()
	_, _ = h.Write([]byte(fieldKey))
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], uint64(seed))
	_, _ = h.Write(b[:])
	return rand.New(rand.NewPCG(uint64(seed), h.Sum64())) //nolint:gosec // option order, not a secret
}

func shuffleStrings(rng *rand.Rand, s []string) {
	rng.Shuffle(len(s), func(i, j int) { s[i], s[j] = s[j], s[i] })
}

type choiceValueKind int

const (
	kindText choiceValueKind = iota
	kindInt
	kindIPv4
	kindIPv6
)

func valueKind(v string) choiceValueKind {
	if _, err := strconv.ParseInt(v, 10, 64); err == nil {
		return kindInt
	}
	if addr, err := netip.ParseAddr(v); err == nil {
		if addr.Is4() {
			return kindIPv4
		}
		return kindIPv6
	}
	return kindText
}

// normalizeChoiceValue compares values the way a learner would: IPv6 in its
// canonical form, everything else without case.
func normalizeChoiceValue(v string) string {
	v = strings.TrimSpace(v)
	if addr, err := netip.ParseAddr(v); err == nil {
		return addr.String()
	}
	return strings.ToLower(v)
}

// keyValuesOfKind lists the addresses in the answer key of the same kind as
// the answer, sorted. Other kinds give nothing: a filename or domain from a
// different question would be an obvious wrong option.
func keyValuesOfKind(keyData any, kind choiceValueKind) []string {
	if kind != kindIPv4 && kind != kindIPv6 {
		return nil
	}
	set := map[string]bool{}
	var walk func(v any)
	walk = func(v any) {
		switch val := v.(type) {
		case map[string]any:
			for _, child := range val {
				walk(child)
			}
		case []any:
			for _, child := range val {
				walk(child)
			}
		case string:
			if valueKind(val) == kind {
				set[val] = true
			}
		}
	}
	walk(keyData)
	out := make([]string, 0, len(set))
	for v := range set {
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

// nearMisses makes plausible wrong values: counts off by one or by a factor
// of two, and addresses in the same /24 or /64.
func nearMisses(rng *rand.Rand, want string, kind choiceValueKind, limit int) []string {
	var out []string
	switch kind {
	case kindInt:
		n, _ := strconv.ParseInt(want, 10, 64)
		for _, c := range []int64{n - 1, n + 1, n - 2, n + 2, n * 2, n / 2, n + 10, n - 10} {
			if c >= 0 && c != n {
				out = append(out, strconv.FormatInt(c, 10))
			}
		}
		shuffleStrings(rng, out)
	case kindIPv4:
		addr := netip.MustParseAddr(want).As4()
		for range limit {
			addr[3] = byte(1 + rng.IntN(254))
			out = append(out, netip.AddrFrom4(addr).String())
		}
	case kindIPv6:
		// Stay near the real last group: a random one would stand out
		// next to short generated addresses such as ::4e.
		addr := netip.MustParseAddr(want).As16()
		last := int(binary.BigEndian.Uint16(addr[14:]))
		for range limit {
			c := last + rng.IntN(511) - 255
			if c < 1 || c > math.MaxUint16 || c == last {
				continue
			}
			binary.BigEndian.PutUint16(addr[14:], uint16(c))
			out = append(out, netip.AddrFrom16(addr).String())
		}
	}
	return out
}

// jqScalar runs expr over the key and returns its first value as text.
func jqScalar(expr string, keyData any) (string, bool) {
	vals := jqScalars(expr, keyData)
	if len(vals) == 0 {
		return "", false
	}
	return vals[0], true
}

// jqScalars runs expr over the key and returns every scalar it yields, with
// lists flattened one level.
func jqScalars(expr string, keyData any) []string {
	query, err := gojq.Parse(expr)
	if err != nil {
		return nil
	}
	var out []string
	iter := query.Run(keyData)
	for {
		v, ok := iter.Next()
		if !ok {
			return out
		}
		if _, isErr := v.(error); isErr {
			return out
		}
		if list, isList := v.([]any); isList {
			for _, item := range list {
				if s, ok := scalarText(item); ok {
					out = append(out, s)
				}
			}
			continue
		}
		if s, ok := scalarText(v); ok {
			out = append(out, s)
		}
	}
}

func scalarText(v any) (string, bool) {
	switch val := v.(type) {
	case string:
		s := strings.TrimSpace(val)
		return s, s != ""
	case float64:
		if val == math.Trunc(val) {
			return strconv.FormatInt(int64(val), 10), true
		}
		return strconv.FormatFloat(val, 'f', -1, 64), true
	case int:
		return strconv.Itoa(val), true
	case int64:
		return strconv.FormatInt(val, 10), true
	case bool:
		return strconv.FormatBool(val), true
	}
	return "", false
}

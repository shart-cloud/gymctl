package variants

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"text/template"
)

func templateFuncMap() template.FuncMap {
	return template.FuncMap{
		"add":         tmplAdd,
		"sub":         tmplSub,
		"mul":         tmplMul,
		"div":         tmplDiv,
		"mod":         tmplMod,
		"sum":         tmplSum,
		"min":         tmplMin,
		"max":         tmplMax,
		"round":       tmplRound,
		"join":        tmplJoin,
		"sortStrings": tmplSortStrings,
		"upper":       strings.ToUpper,
		"lower":       strings.ToLower,
		"trim":        strings.TrimSpace,
		"replace":     strings.ReplaceAll,
		"sha256":      tmplSHA256,
	}
}

func toNumber(v any) (int64, float64, bool, error) {
	switch n := v.(type) {
	case int:
		return int64(n), float64(n), true, nil
	case int8:
		return int64(n), float64(n), true, nil
	case int16:
		return int64(n), float64(n), true, nil
	case int32:
		return int64(n), float64(n), true, nil
	case int64:
		return n, float64(n), true, nil
	case uint:
		if uint64(n) <= math.MaxInt64 {
			return int64(n), float64(n), true, nil
		}
		return 0, float64(n), false, nil
	case uint64:
		if n <= math.MaxInt64 {
			return int64(n), float64(n), true, nil
		}
		return 0, float64(n), false, nil
	case float32:
		return floatToNumber(float64(n))
	case float64:
		return floatToNumber(n)
	case string:
		s := strings.TrimSpace(n)
		if i, err := strconv.ParseInt(s, 10, 64); err == nil {
			return i, float64(i), true, nil
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return 0, 0, false, fmt.Errorf("non-numeric string %q", n)
		}
		return floatToNumber(f)
	default:
		return 0, 0, false, fmt.Errorf("non-numeric value of type %T", v)
	}
}

func floatToNumber(f float64) (int64, float64, bool, error) {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, 0, false, fmt.Errorf("invalid non-finite number %v", f)
	}
	if math.Trunc(f) == f && f >= -9007199254740992 && f <= 9007199254740992 {
		return int64(f), f, true, nil
	}
	return 0, f, false, nil
}

func flattenNumericArgs(args []any) ([]any, error) {
	var out []any
	for _, arg := range args {
		if arg == nil {
			return nil, fmt.Errorf("unexpected nil numeric argument")
		}
		rv := reflect.ValueOf(arg)
		if rv.Kind() == reflect.Slice || rv.Kind() == reflect.Array {
			for i := 0; i < rv.Len(); i++ {
				out = append(out, rv.Index(i).Interface())
			}
			continue
		}
		out = append(out, arg)
	}
	return out, nil
}

func tmplAdd(a, b any) (any, error) {
	ai, af, aInt, err := toNumber(a)
	if err != nil {
		return nil, fmt.Errorf("add: %w", err)
	}
	bi, bf, bInt, err := toNumber(b)
	if err != nil {
		return nil, fmt.Errorf("add: %w", err)
	}
	if aInt && bInt {
		return ai + bi, nil
	}
	return normalizeFloat(af + bf), nil
}

func tmplSub(a, b any) (any, error) {
	ai, af, aInt, err := toNumber(a)
	if err != nil {
		return nil, fmt.Errorf("sub: %w", err)
	}
	bi, bf, bInt, err := toNumber(b)
	if err != nil {
		return nil, fmt.Errorf("sub: %w", err)
	}
	if aInt && bInt {
		return ai - bi, nil
	}
	return normalizeFloat(af - bf), nil
}

func tmplMul(a, b any) (any, error) {
	ai, af, aInt, err := toNumber(a)
	if err != nil {
		return nil, fmt.Errorf("mul: %w", err)
	}
	bi, bf, bInt, err := toNumber(b)
	if err != nil {
		return nil, fmt.Errorf("mul: %w", err)
	}
	if aInt && bInt {
		return ai * bi, nil
	}
	return normalizeFloat(af * bf), nil
}

func tmplDiv(a, b any) (any, error) {
	ai, af, aInt, err := toNumber(a)
	if err != nil {
		return nil, fmt.Errorf("div: %w", err)
	}
	bi, bf, bInt, err := toNumber(b)
	if err != nil {
		return nil, fmt.Errorf("div: %w", err)
	}
	if bf == 0 {
		return nil, fmt.Errorf("div: division by zero")
	}
	if aInt && bInt && ai%bi == 0 {
		return ai / bi, nil
	}
	return normalizeFloat(af / bf), nil
}

func tmplMod(a, b any) (int64, error) {
	ai, _, aInt, err := toNumber(a)
	if err != nil || !aInt {
		return 0, fmt.Errorf("mod: first argument must be an integer")
	}
	bi, _, bInt, err := toNumber(b)
	if err != nil || !bInt {
		return 0, fmt.Errorf("mod: second argument must be an integer")
	}
	if bi == 0 {
		return 0, fmt.Errorf("mod: division by zero")
	}
	return ai % bi, nil
}

func tmplSum(args ...any) (any, error) {
	flat, err := flattenNumericArgs(args)
	if err != nil {
		return nil, fmt.Errorf("sum: %w", err)
	}
	if len(flat) == 0 {
		return int64(0), nil
	}
	allInt := true
	var intSum int64
	var floatSum float64
	for _, item := range flat {
		i, f, isInt, err := toNumber(item)
		if err != nil {
			return nil, fmt.Errorf("sum: %w", err)
		}
		if allInt && isInt {
			intSum += i
		} else {
			if allInt {
				floatSum = float64(intSum)
				allInt = false
			}
			floatSum += f
		}
	}
	if allInt {
		return intSum, nil
	}
	return normalizeFloat(floatSum), nil
}

func tmplMin(args ...any) (any, error) {
	return tmplExtreme("min", args, false)
}

func tmplMax(args ...any) (any, error) {
	return tmplExtreme("max", args, true)
}

func tmplExtreme(name string, args []any, wantMax bool) (any, error) {
	flat, err := flattenNumericArgs(args)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if len(flat) == 0 {
		return nil, fmt.Errorf("%s: requires at least one numeric argument", name)
	}
	bestInt, bestFloat, bestIsInt, err := toNumber(flat[0])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	for _, item := range flat[1:] {
		i, f, isInt, err := toNumber(item)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		better := f < bestFloat
		if wantMax {
			better = f > bestFloat
		}
		if better {
			bestInt, bestFloat, bestIsInt = i, f, isInt
		}
	}
	if bestIsInt {
		return bestInt, nil
	}
	return normalizeFloat(bestFloat), nil
}

func tmplRound(v any, decimals any) (any, error) {
	_, f, _, err := toNumber(v)
	if err != nil {
		return nil, fmt.Errorf("round: %w", err)
	}
	d, _, dInt, err := toNumber(decimals)
	if err != nil || !dInt || d < 0 || d > 12 {
		return nil, fmt.Errorf("round: decimals must be an integer in [0, 12]")
	}
	pow := math.Pow10(int(d))
	rounded := math.Round(f*pow) / pow
	if d == 0 {
		return int64(rounded), nil
	}
	return normalizeFloat(rounded), nil
}

func tmplJoin(items any, sep string) (string, error) {
	if items == nil {
		return "", nil
	}
	rv := reflect.ValueOf(items)
	if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
		return "", fmt.Errorf("join: expected slice or array, got %T", items)
	}
	parts := make([]string, rv.Len())
	for i := 0; i < rv.Len(); i++ {
		parts[i] = fmt.Sprint(rv.Index(i).Interface())
	}
	return strings.Join(parts, sep), nil
}

func tmplSortStrings(items any) ([]string, error) {
	if items == nil {
		return nil, nil
	}
	rv := reflect.ValueOf(items)
	if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
		return nil, fmt.Errorf("sortStrings: expected slice or array, got %T", items)
	}
	out := make([]string, rv.Len())
	for i := 0; i < rv.Len(); i++ {
		out[i] = fmt.Sprint(rv.Index(i).Interface())
	}
	sort.Strings(out)
	return out, nil
}

func tmplSHA256(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func normalizeFloat(f float64) any {
	if !math.IsNaN(f) && !math.IsInf(f, 0) && math.Trunc(f) == f && f >= -9007199254740992 && f <= 9007199254740992 {
		return int64(f)
	}
	return f
}

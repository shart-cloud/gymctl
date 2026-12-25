package scenario

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Answer field types whose values are compared by meaning, not as text.
const (
	// TypeUTCTimestamp accepts every usual spelling of one UTC instant.
	TypeUTCTimestamp = "utc_timestamp"
	// TypeHostname ignores letter case and one trailing dot.
	TypeHostname = "hostname"
)

// UTCTimestampForms describes what a utc_timestamp field accepts.
const UTCTimestampForms = "YYYY-MM-DDTHH:MM:SSZ (a space for T, +0000 for Z, no zone at all, fractional seconds and epoch seconds are also accepted)"

// UTCTime is a parsed utc_timestamp value.
type UTCTime struct {
	// HasDate is false for a time of day such as 02:30:14.
	HasDate bool
	// Nanos counts from the Unix epoch, or from midnight without a date.
	Nanos int64
	// Digits is the number of fractional-second digits written, or -1 when
	// the value stops at the minute.
	Digits int
}

var (
	utcTimePattern  = regexp.MustCompile(`^(?:(\d{4})-(\d{2})-(\d{2})(?:[Tt]|\s+))?(\d{1,2}):(\d{2})(?::(\d{2})(?:[.,](\d{1,9}))?)?\s*([Zz]|UTC|utc|GMT|gmt|[+-]\d{2}(?::?\d{2})?)?$`)
	utcEpochPattern = regexp.MustCompile(`^(\d{9,11})(?:\.(\d{1,9}))?$`)
)

const dayNanos = int64(24 * time.Hour)

// ParseUTCTime reads a UTC time the way tools print one: RFC 3339
// (2025-11-02T02:30:14Z), zeek-cut -u (2025-11-02T02:30:14+0000), a space
// for the T, no zone (read as UTC), fractional seconds, epoch seconds, or a
// time of day alone. A value with another offset is converted to UTC.
func ParseUTCTime(raw string) (UTCTime, error) {
	s := strings.TrimSpace(raw)
	if m := utcEpochPattern.FindStringSubmatch(s); m != nil {
		secs, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil {
			return UTCTime{}, fmt.Errorf("not a UTC time")
		}
		return UTCTime{HasDate: true, Nanos: secs*int64(time.Second) + fractionNanos(m[2]), Digits: len(m[2])}, nil
	}
	m := utcTimePattern.FindStringSubmatch(s)
	if m == nil {
		return UTCTime{}, fmt.Errorf("not a UTC time")
	}
	num := func(v string) int {
		n, _ := strconv.Atoi(v)
		return n
	}
	hour, minute, second := num(m[4]), num(m[5]), num(m[6])
	if hour > 23 || minute > 59 || second > 59 {
		return UTCTime{}, fmt.Errorf("not a UTC time")
	}
	t := UTCTime{Digits: len(m[7])}
	if m[6] == "" {
		t.Digits = -1
	}
	t.Nanos = int64(hour)*int64(time.Hour) + int64(minute)*int64(time.Minute) + int64(second)*int64(time.Second) + fractionNanos(m[7])
	t.Nanos -= zoneOffsetNanos(m[8])
	if m[1] == "" {
		t.Nanos = ((t.Nanos % dayNanos) + dayNanos) % dayNanos
		return t, nil
	}
	year, month, day := num(m[1]), num(m[2]), num(m[3])
	date := time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
	if date.Year() != year || int(date.Month()) != month || date.Day() != day {
		return UTCTime{}, fmt.Errorf("not a UTC time")
	}
	t.HasDate = true
	t.Nanos += date.Unix() * int64(time.Second)
	return t, nil
}

func fractionNanos(digits string) int64 {
	if digits == "" {
		return 0
	}
	n, _ := strconv.ParseInt((digits + "000000000")[:9], 10, 64)
	return n
}

// zoneOffsetNanos reads +HHMM, +HH:MM or +HH; Z, UTC, GMT and "" are zero.
func zoneOffsetNanos(zone string) int64 {
	if len(zone) < 3 || (zone[0] != '+' && zone[0] != '-') {
		return 0
	}
	digits := strings.ReplaceAll(zone[1:], ":", "")
	hours, _ := strconv.Atoi(digits[:2])
	minutes := 0
	if len(digits) == 4 {
		minutes, _ = strconv.Atoi(digits[2:])
	}
	offset := int64(hours)*int64(time.Hour) + int64(minutes)*int64(time.Minute)
	if zone[0] == '-' {
		return -offset
	}
	return offset
}

// unit is the size of the last place the value was written to.
func (t UTCTime) unit() int64 {
	if t.Digits < 0 {
		return int64(time.Minute)
	}
	unit := int64(time.Second)
	for range t.Digits {
		unit /= 10
	}
	return unit
}

// Matches reports whether got names the instant want does, compared to the
// precision want was written with: extra precision in got is cut off. When
// it does not match because of how got is written, problem says what is
// missing. It never describes want's value.
func (want UTCTime) Matches(got UTCTime) (ok bool, problem string) {
	if want.HasDate && !got.HasDate {
		return false, "give the date as well as the time of day"
	}
	gotNanos := got.Nanos
	if !want.HasDate && got.HasDate {
		gotNanos = ((gotNanos % dayNanos) + dayNanos) % dayNanos
	}
	if got.unit() <= want.unit() {
		return gotNanos-gotNanos%want.unit() == want.Nanos, ""
	}
	if gotNanos == want.Nanos {
		// Written more coarsely, but the places left out are all zero.
		return true, ""
	}
	if want.Nanos-want.Nanos%got.unit() == gotNanos {
		if got.Digits < 0 {
			return false, "give the seconds as well"
		}
		return false, "give the fractional seconds as well"
	}
	return false, ""
}

// NormalizeHostname lower-cases a host name and drops one trailing dot. A
// value that cannot be a bare host name (a URL, a name with a port or a
// path, or text with spaces) is an error that says so.
func NormalizeHostname(raw string) (string, error) {
	name := strings.ToLower(strings.TrimSpace(raw))
	name = strings.TrimSuffix(name, ".")
	switch {
	case name == "":
		return "", fmt.Errorf("empty host name")
	case strings.Contains(name, "://"):
		return "", fmt.Errorf("give the host name alone, without a scheme such as http://")
	case strings.ContainsAny(name, "/:"):
		return "", fmt.Errorf("give the host name alone, without a port or a path")
	case strings.ContainsAny(name, " \t\"'"):
		return "", fmt.Errorf("a host name has no spaces or quotes")
	}
	return name, nil
}

// InputHint says what a typed field accepts when that is not obvious from its
// prompt, or "" for free text.
func (f AnswerField) InputHint() string {
	switch f.FieldType() {
	case "int":
		return "whole number: decimal, or hex with a 0x prefix"
	case TypeUTCTimestamp:
		return "UTC time: " + UTCTimestampForms
	case TypeHostname:
		return "host name; letter case and a trailing dot do not matter"
	}
	return ""
}

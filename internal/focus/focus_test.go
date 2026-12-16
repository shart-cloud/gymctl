package focus

import (
	"testing"
	"time"
)

func TestSelectionAndDelayedRetry(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	h := &History{Fields: map[string]*Evidence{}}
	keys := []string{"a", "b"}
	h.Miss("b", now)
	h.Miss("a", now)
	if h.Next(keys, now) != "a" {
		t.Fatal("expected authored order")
	}
	for range 35 {
		h.Miss("b", now)
	}
	if len(h.Timeline) != 30 || h.Next(keys, now) != "b" {
		t.Fatal("expected bounded history and repeated miss priority")
	}
	h.Begin(Rep{Field: "a"}, now)
	h.Grade(true, now)
	due := now.Add(ReviewDelay)
	h.Begin(Rep{Field: "a"}, due.Add(-time.Second))
	if h.Grade(true, due) != "first-try" || h.Next(keys, due) != "a" {
		t.Fatal("an early start counted as a review or postponed it")
	}
	h.Begin(Rep{Field: "a"}, due)
	if !h.Active.Review {
		t.Fatal("expected review")
	}
	h.Grade(false, due)
	if h.Grade(true, due) != "corrected" || h.Fields["a"].Due != nil || h.Fields["a"].Stage != "practice" {
		t.Fatal("failed review must require another fresh repetition")
	}
}

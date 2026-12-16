// Package focus tracks short, unscored repetitions separately from exercise credit.
package focus

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"gymctl/internal/instruction"
)

const ReviewDelay = 24 * time.Hour

type Book struct {
	GuidedExercise string               `json:"guidedExercise,omitempty"`
	Goal           *instruction.Design  `json:"goal,omitempty"`
	Designs        []instruction.Design `json:"designs,omitempty"`
	Version        int                  `json:"version"`
	Exercises      map[string]*History  `json:"exercises"`
}

type History struct {
	Fields   map[string]*Evidence `json:"fields"`
	Active   *Rep                 `json:"active,omitempty"`
	Timeline []Event              `json:"timeline,omitempty"`
}

type Event struct {
	At      time.Time `json:"at"`
	Field   string    `json:"field"`
	Outcome string    `json:"outcome"`
}

type Evidence struct {
	ProbeMisses int        `json:"probeMisses,omitempty"`
	ProbePasses int        `json:"probePasses,omitempty"`
	Misses      int        `json:"misses"`
	Corrections int        `json:"corrections"`
	FirstTry    int        `json:"firstTry"`
	Stage       string     `json:"stage"`
	Due         *time.Time `json:"due,omitempty"`
}

type Rep struct {
	Guided       bool   `json:"guided,omitempty"`
	Demonstrated bool   `json:"demonstrated,omitempty"`
	Field        string `json:"field"`
	Seed         int64  `json:"seed"`
	Workspace    string `json:"workspace"`
	Digest       string `json:"digest"`
	Review       bool   `json:"review"`
	Retries      int    `json:"retries"`
}

func Load(progressPath string) (*Book, error) {
	data, err := os.ReadFile(progressPath + ".focus.json")
	if os.IsNotExist(err) {
		return &Book{Version: 1, Exercises: make(map[string]*History)}, nil
	}
	if err != nil {
		return nil, err
	}
	var b Book
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, fmt.Errorf("read focus history: %w", err)
	}
	if b.Version != 1 || b.Exercises == nil {
		return nil, fmt.Errorf("unsupported focus history")
	}
	for _, h := range b.Exercises {
		if h == nil || h.Fields == nil {
			return nil, fmt.Errorf("invalid focus history")
		}
		for _, e := range h.Fields {
			if e == nil {
				return nil, fmt.Errorf("invalid field evidence")
			}
		}
	}
	return &b, nil
}

func (b *Book) Save(progressPath string) error {
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(progressPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".focus-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(data)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), progressPath+".focus.json")
}

func (b *Book) For(name string) *History {
	if b.Exercises[name] == nil {
		b.Exercises[name] = &History{Fields: make(map[string]*Evidence)}
	}
	return b.Exercises[name]
}

func (h *History) record(key, outcome string, now time.Time) {
	h.Timeline = append(h.Timeline, Event{now, key, outcome})
	if len(h.Timeline) > 30 {
		h.Timeline = h.Timeline[len(h.Timeline)-30:]
	}
}

func (h *History) Miss(key string, now time.Time) {
	if h.Fields[key] == nil {
		h.Fields[key] = &Evidence{}
	}
	e := h.Fields[key]
	e.Misses++
	e.Stage, e.Due = "practice", nil

	h.record(key, "exercise-miss", now)
}

func (e *Evidence) Ready(now time.Time) bool { return e != nil && e.Due != nil && !now.Before(*e.Due) }

// Next prioritizes overdue reviews, then repeated misses. Authored order breaks ties.
func (h *History) Next(keys []string, now time.Time) string {
	var best string
	for _, key := range keys {
		e := h.Fields[key]
		if e == nil || (!e.Ready(now) && e.Stage != "practice") {
			continue
		}
		prev := h.Fields[best]
		if prev == nil || (e.Ready(now) && !prev.Ready(now)) || (e.Ready(now) == prev.Ready(now) && e.Misses > prev.Misses) {
			best = key
		}
	}
	return best
}

func (h *History) Begin(rep Rep, now time.Time) {
	if h.Fields[rep.Field] == nil {
		h.Fields[rep.Field] = &Evidence{Stage: "practice"}
	}
	rep.Review = h.Fields[rep.Field].Ready(now)
	h.Active = &rep
	h.record(rep.Field, "started", now)
}

func (h *History) Probe(field string, pass bool, now time.Time) string {
	e := h.Fields[field]
	if e == nil {
		e = &Evidence{Stage: "practice"}
		h.Fields[field] = e
	}
	outcome := "probe-missed"
	if pass {
		e.ProbePasses++
		outcome = "probe-passed"
	} else {
		e.ProbeMisses++
		e.Stage, e.Due = "practice", nil
	}
	h.record(field, outcome, now)
	return outcome
}

func (h *History) Demonstrate(now time.Time) {
	h.Active.Demonstrated = true
	h.record(h.Active.Field, "demonstration", now)
}

func (h *History) Grade(pass bool, now time.Time) string {
	rep := h.Active
	e := h.Fields[rep.Field]
	outcome := "retry"
	switch {
	case !pass:
		rep.Retries++
		e.Stage, e.Due = "practice", nil
	case rep.Demonstrated:
		e.Stage, e.Due = "practice", nil
		outcome = "assisted"
	case rep.Retries > 0:
		e.Corrections++
		outcome = "corrected"
	case rep.Review && e.Ready(now):
		e.FirstTry++
		e.Stage, e.Due = "reviewed", nil
		outcome = "reviewed"
	default:
		e.FirstTry++
		if e.Due == nil && e.Stage != "reviewed" {
			due := now.Add(ReviewDelay)
			e.Stage, e.Due = "scheduled", &due
		}
		outcome = "first-try"
	}
	h.record(rep.Field, outcome, now)
	if pass {
		h.Active = nil
	}
	return outcome
}

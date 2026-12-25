// Package focus tracks short, unscored repetitions separately from exercise credit.
package focus

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"sort"
	"time"

	"gymctl/internal/instruction"
	"gymctl/internal/statefile"
)

const ReviewDelay = 24 * time.Hour

type Book struct {
	GuidedExercise string               `json:"guidedExercise,omitempty"`
	Goal           *instruction.Design  `json:"goal,omitempty"`
	Designs        []instruction.Design `json:"designs,omitempty"`
	Version        int                  `json:"version"`
	Exercises      map[string]*History  `json:"exercises"`
	// base is the file as this book last read or wrote it. Save compares it
	// with the file on disk to notice another process's update.
	base []byte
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
	// StaticSeen is the digest of the last static (not freshly generated)
	// repetition that was passed, so the same data is never counted twice.
	StaticSeen string `json:"staticSeen,omitempty"`
	// Abandoned remembers a repetition that was closed after a miss or a
	// demonstration, so starting again on the same data resumes it instead
	// of counting as a new first try.
	Abandoned *Abandoned `json:"abandoned,omitempty"`
}

// Abandoned is what a discarded repetition had already cost.
type Abandoned struct {
	Digest       string `json:"digest"`
	Retries      int    `json:"retries,omitempty"`
	Demonstrated bool   `json:"demonstrated,omitempty"`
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
	// Resumed is how many of Retries were carried over from a discarded
	// repetition on the same data. They were counted when it was discarded.
	Resumed int `json:"resumed,omitempty"`
	// Static marks data copied from the exercise's bundled artifacts because
	// its generator could not run. Every static repetition has the same answer.
	Static bool `json:"static,omitempty"`
}

func historyFile(progressPath string) string { return progressPath + ".focus.json" }

// Lock takes the cross-process lock of the focus history for one
// load-modify-save cycle. Update is the usual way to hold it.
func Lock(progressPath string) (unlock func(), err error) {
	return statefile.Lock(historyFile(progressPath))
}

func Load(progressPath string) (*Book, error) {
	data, err := os.ReadFile(historyFile(progressPath))
	if os.IsNotExist(err) {
		return decode(nil)
	}
	if err != nil {
		return nil, err
	}
	return decode(data)
}

// decode reads a history file; nil data is a history nobody has written yet.
func decode(data []byte) (*Book, error) {
	if data == nil {
		return &Book{Version: 1, Exercises: make(map[string]*History)}, nil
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
	b.base = data
	return &b, nil
}

// Update runs one load-modify-save cycle on the focus history under its
// cross-process lock: fn sees the history as it is on disk and no other
// gymctl process can change it until the result is saved. A fn that returns
// an error saves nothing.
func Update(progressPath string, fn func(*Book) error) error {
	unlock, err := Lock(progressPath)
	if err != nil {
		return err
	}
	defer unlock()
	b, err := Load(progressPath)
	if err != nil {
		return err
	}
	before, err := json.Marshal(b)
	if err != nil {
		return err
	}
	if err := fn(b); err != nil {
		return err
	}
	if after, err := json.Marshal(b); err == nil && bytes.Equal(before, after) {
		// Nothing changed: leave the file, or its absence, as it is.
		return nil
	}
	return b.write(progressPath)
}

// Save writes the book under the history's cross-process lock.
//
// A command may keep a book in memory for a long time between Load and Save:
// a generator, a grader or the coach runs in between, far too long to hold a
// lock. So when another process has saved the history since this book read
// it, Save does not overwrite that update. It carries the other process's
// changes into this book first (see adopt) and then writes the result.
func (b *Book) Save(progressPath string) error {
	unlock, err := Lock(progressPath)
	if err != nil {
		return err
	}
	defer unlock()
	disk, err := os.ReadFile(historyFile(progressPath))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if !bytes.Equal(disk, b.base) {
		theirs, err := decode(disk)
		if err != nil {
			return err
		}
		old, err := decode(b.base)
		if err != nil {
			return err
		}
		b.adopt(old, theirs)
	}
	return b.write(progressPath)
}

func (b *Book) write(progressPath string) error {
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	if err := statefile.WriteAtomic(historyFile(progressPath), data, 0o600); err != nil {
		return err
	}
	b.base = data
	return nil
}

func sameJSON(a, b any) bool {
	x, errA := json.Marshal(a)
	y, errB := json.Marshal(b)
	return errA == nil && errB == nil && bytes.Equal(x, y)
}

// adopt carries into b what another process changed between old (the file
// this book read) and theirs (the file now on disk). Counters add up, new
// timeline events are merged in by time, and a setting this book did not
// touch takes the other process's value. Objects are updated in place, so
// histories and evidence the caller already holds stay valid.
func (b *Book) adopt(old, theirs *Book) {
	if b.GuidedExercise == old.GuidedExercise {
		b.GuidedExercise = theirs.GuidedExercise
	}
	if sameJSON(b.Goal, old.Goal) {
		b.Goal = theirs.Goal
	}
	for _, d := range theirs.Designs {
		if !slices.ContainsFunc(b.Designs, func(mine instruction.Design) bool { return mine.Name() == d.Name() }) {
			b.Designs = append(b.Designs, d)
		}
	}
	for name, th := range theirs.Exercises {
		ol := old.Exercises[name]
		if ol == nil {
			ol = &History{Fields: map[string]*Evidence{}}
		}
		if sameJSON(th, ol) {
			continue
		}
		b.For(name).adopt(ol, th)
	}
}

func (h *History) adopt(old, theirs *History) {
	if sameJSON(h.Active, old.Active) && !sameJSON(theirs.Active, old.Active) {
		h.Active = theirs.Active
	}
	// Events they recorded are the ones the old file did not have.
	type eventKey struct {
		at             int64
		field, outcome string
	}
	keyOf := func(ev Event) eventKey { return eventKey{ev.At.UnixNano(), ev.Field, ev.Outcome} }
	known := map[eventKey]int{}
	for _, ev := range old.Timeline {
		known[keyOf(ev)]++
	}
	added := false
	for _, ev := range theirs.Timeline {
		if known[keyOf(ev)] > 0 {
			known[keyOf(ev)]--
			continue
		}
		h.Timeline = append(h.Timeline, ev)
		added = true
	}
	if added {
		sort.SliceStable(h.Timeline, func(i, j int) bool { return h.Timeline[i].At.Before(h.Timeline[j].At) })
		if len(h.Timeline) > timelineLimit {
			h.Timeline = h.Timeline[len(h.Timeline)-timelineLimit:]
		}
	}
	for key, te := range theirs.Fields {
		oe := old.Fields[key]
		if oe == nil {
			oe = &Evidence{}
		}
		me := h.Fields[key]
		if me == nil {
			copied := *te
			h.Fields[key] = &copied
			continue
		}
		me.ProbeMisses += te.ProbeMisses - oe.ProbeMisses
		me.ProbePasses += te.ProbePasses - oe.ProbePasses
		me.Misses += te.Misses - oe.Misses
		me.Corrections += te.Corrections - oe.Corrections
		me.FirstTry += te.FirstTry - oe.FirstTry
		if me.Stage == oe.Stage && sameJSON(me.Due, oe.Due) {
			me.Stage, me.Due = te.Stage, te.Due
		}
		if me.StaticSeen == oe.StaticSeen {
			me.StaticSeen = te.StaticSeen
		}
		if sameJSON(me.Abandoned, oe.Abandoned) {
			me.Abandoned = te.Abandoned
		}
	}
}

// timelineLimit is how many events a history keeps.
const timelineLimit = 30

func (b *Book) For(name string) *History {
	if b.Exercises[name] == nil {
		b.Exercises[name] = &History{Fields: make(map[string]*Evidence)}
	}
	return b.Exercises[name]
}

func (h *History) record(key, outcome string, now time.Time) {
	h.Timeline = append(h.Timeline, Event{now, key, outcome})
	if len(h.Timeline) > timelineLimit {
		h.Timeline = h.Timeline[len(h.Timeline)-timelineLimit:]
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
	e := h.Fields[rep.Field]
	rep.Review = e.Ready(now)
	h.Active = &rep
	h.record(rep.Field, "started", now)
	h.resume()
}

// resume carries the misses of a discarded repetition into the active one
// when both are on the same data: the learner has already seen which values
// are wrong there, so a pass is a correction, not a first try.
func (h *History) resume() {
	rep := h.Active
	e := h.Fields[rep.Field]
	if e == nil || e.Abandoned == nil || e.Abandoned.Digest != rep.Digest || rep.Resumed > 0 {
		return
	}
	rep.Retries += e.Abandoned.Retries
	rep.Resumed = e.Abandoned.Retries
	rep.Demonstrated = rep.Demonstrated || e.Abandoned.Demonstrated
}

// Retarget points the active repetition at freshly written data. The misses
// of a repetition discarded on that same data come along.
func (h *History) Retarget(workspace, digest string, static bool) {
	h.Active.Workspace, h.Active.Digest, h.Active.Static = workspace, digest, static
	h.resume()
}

// Discard closes the active repetition without a pass. A repetition that was
// missed or demonstrated stays on record: the miss is counted in the field's
// evidence, and the next repetition on the same data starts where this one
// stopped. It returns the event recorded, or "" when nothing was active.
func (h *History) Discard(now time.Time) string {
	rep := h.Active
	if rep == nil {
		return ""
	}
	h.Active = nil
	e := h.Fields[rep.Field]
	if e == nil {
		e = &Evidence{Stage: "practice"}
		h.Fields[rep.Field] = e
	}
	outcome := "discarded"
	if rep.Retries > 0 || rep.Demonstrated {
		if rep.Retries > rep.Resumed {
			// Misses carried in were counted by the discard that carried them.
			e.Misses++
			outcome = "discarded-after-miss"
		}
		e.Stage, e.Due = "practice", nil
		e.Abandoned = &Abandoned{Digest: rep.Digest, Retries: rep.Retries, Demonstrated: rep.Demonstrated}
	}
	h.record(rep.Field, outcome, now)
	return outcome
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
	case rep.Static && e.StaticSeen == rep.Digest:
		// Recalling an answer already passed on identical data is not an
		// independent first try, and it cannot stand in for a delayed review.
		outcome = "repeated-data"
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
	if rep.Static && pass {
		// Later passes on this exact data would be recall, whatever help this one had.
		e.StaticSeen = rep.Digest
	}
	h.record(rep.Field, outcome, now)
	if pass {
		if e.Abandoned != nil && e.Abandoned.Digest == rep.Digest {
			e.Abandoned = nil
		}
		h.Active = nil
	}
	return outcome
}

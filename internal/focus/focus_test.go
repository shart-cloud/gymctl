package focus

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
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

func TestStaticDataCountsOnce(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name            string
		static          bool
		second, review  string
		firstTry, stage string
	}{
		{name: "fresh data keeps counting", second: "first-try", review: "reviewed", stage: "reviewed"},
		{name: "identical static data is recall", static: true, second: "repeated-data", review: "repeated-data", stage: "scheduled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &History{Fields: map[string]*Evidence{}}
			rep := Rep{Field: "a", Digest: "same", Static: tc.static}
			h.Begin(rep, now)
			if got := h.Grade(true, now); got != "first-try" {
				t.Fatalf("first pass: %s", got)
			}
			h.Begin(rep, now)
			if got := h.Grade(true, now); got != tc.second || h.Active != nil {
				t.Fatalf("second pass: %s, active %v", got, h.Active)
			}
			due := now.Add(ReviewDelay)
			h.Begin(rep, due)
			if got := h.Grade(true, due); got != tc.review || h.Fields["a"].Stage != tc.stage {
				t.Fatalf("review: %s, stage %s", got, h.Fields["a"].Stage)
			}
			if tc.static && (h.Fields["a"].FirstTry != 1 || !h.Fields["a"].Ready(due)) {
				t.Fatalf("static repeats changed evidence: %+v", h.Fields["a"])
			}
		})
	}
	// Different static data, such as an updated pack, is new evidence.
	h := &History{Fields: map[string]*Evidence{}}
	for i, digest := range []string{"one", "two"} {
		h.Begin(Rep{Field: "a", Digest: digest, Static: true}, now)
		if got := h.Grade(true, now); got != "first-try" || h.Fields["a"].FirstTry != i+1 {
			t.Fatalf("%s: %s %+v", digest, got, h.Fields["a"])
		}
	}
}

// Discarding a repetition after a miss must not turn a guessed answer on the
// same data into a first try.
func TestDiscardKeepsMisses(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	static := Rep{Field: "a", Digest: "same", Static: true}

	t.Run("same data resumes the misses", func(t *testing.T) {
		h := &History{Fields: map[string]*Evidence{}}
		h.Begin(static, now)
		h.Grade(false, now)
		h.Grade(false, now)
		if got := h.Discard(now); got != "discarded-after-miss" || h.Active != nil {
			t.Fatalf("discard: %s, active %v", got, h.Active)
		}
		e := h.Fields["a"]
		if e.Misses != 1 || e.Stage != "practice" || e.Due != nil {
			t.Fatalf("a discard after a miss must count as a miss: %+v", e)
		}
		h.Begin(static, now)
		if h.Active.Retries != 2 {
			t.Fatalf("misses not carried over: %+v", h.Active)
		}
		if got := h.Grade(true, now); got != "corrected" {
			t.Fatalf("pass after a discarded miss: %s", got)
		}
		if e.FirstTry != 0 || e.Due != nil || e.Corrections != 1 || e.Abandoned != nil {
			t.Fatalf("evidence after the correction: %+v", e)
		}
		if last := h.Timeline[len(h.Timeline)-1]; last.Outcome != "corrected" {
			t.Fatalf("timeline: %+v", h.Timeline)
		}
	})

	t.Run("discarding twice counts one miss", func(t *testing.T) {
		h := &History{Fields: map[string]*Evidence{}}
		h.Begin(static, now)
		h.Grade(false, now)
		h.Discard(now)
		h.Begin(static, now)
		if got := h.Discard(now); got != "discarded" {
			t.Fatalf("second discard: %s", got)
		}
		h.Begin(static, now)
		h.Grade(false, now)
		h.Discard(now)
		e := h.Fields["a"]
		if e.Misses != 2 || e.Abandoned == nil || e.Abandoned.Retries != 2 {
			t.Fatalf("evidence: %+v %+v", e, e.Abandoned)
		}
	})

	t.Run("a demonstration is carried too", func(t *testing.T) {
		h := &History{Fields: map[string]*Evidence{}}
		h.Begin(static, now)
		h.Demonstrate(now)
		h.Discard(now)
		h.Begin(static, now)
		if got := h.Grade(true, now); got != "assisted" {
			t.Fatalf("pass after a discarded demonstration: %s", got)
		}
	})

	t.Run("fresh data is unaffected", func(t *testing.T) {
		h := &History{Fields: map[string]*Evidence{}}
		h.Begin(Rep{Field: "a", Digest: "seed-1"}, now)
		h.Grade(false, now)
		h.Discard(now)
		h.Begin(Rep{Field: "a", Digest: "seed-2"}, now)
		if h.Active.Retries != 0 {
			t.Fatalf("misses carried onto new data: %+v", h.Active)
		}
		if got := h.Grade(true, now); got != "first-try" || h.Fields["a"].Due == nil {
			t.Fatalf("first try on fresh data: %s %+v", got, h.Fields["a"])
		}
	})

	t.Run("an untouched repetition leaves no trace", func(t *testing.T) {
		h := &History{Fields: map[string]*Evidence{}}
		h.Begin(static, now)
		if got := h.Discard(now); got != "discarded" {
			t.Fatalf("discard: %s", got)
		}
		if e := h.Fields["a"]; e.Misses != 0 || e.Abandoned != nil {
			t.Fatalf("evidence: %+v", e)
		}
		h.Begin(static, now)
		if got := h.Grade(true, now); got != "first-try" {
			t.Fatalf("first try: %s", got)
		}
		if h.Discard(now) != "" {
			t.Fatal("nothing was active")
		}
	})

	t.Run("regenerated data resumes on the same digest", func(t *testing.T) {
		h := &History{Fields: map[string]*Evidence{}}
		h.Begin(static, now)
		h.Grade(false, now)
		h.Discard(now)
		h.Begin(Rep{Field: "a", Digest: "other"}, now)
		h.Retarget("/w", "same", true)
		h.Retarget("/w2", "same", true)
		if h.Active.Retries != 1 {
			t.Fatalf("retries after retargeting: %+v", h.Active)
		}
	})
}

// Separate updaters of one history must not lose each other's work, whether
// they hold the lock for the whole cycle (Update) or keep a book in memory
// across a long step and save later (Load ... Save).
func TestConcurrentUpdatersLoseNothing(t *testing.T) {
	const workers, rounds = 6, 15
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name   string
		update func(path string, worker, round int) error
	}{
		{name: "locked cycles", update: func(path string, worker, round int) error {
			return Update(path, func(b *Book) error {
				b.For("drill").Miss("shared", now)
				b.For("drill").Miss(fmt.Sprintf("own-%d", worker), now)
				return nil
			})
		}},
		{name: "long-lived books", update: func(path string, worker, round int) error {
			b, err := Load(path)
			if err != nil {
				return err
			}
			h := b.For("drill")
			h.Miss("shared", now)
			h.Miss(fmt.Sprintf("own-%d", worker), now)
			// Another updater saves while this one is still working.
			time.Sleep(time.Duration(worker) * 100 * time.Microsecond)
			return b.Save(path)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "progress.yaml")
			var wg sync.WaitGroup
			errs := make(chan error, workers*rounds)
			for w := range workers {
				wg.Go(func() {
					for r := range rounds {
						if err := tc.update(path, w, r); err != nil {
							errs <- err
						}
					}
				})
			}
			wg.Wait()
			close(errs)
			for err := range errs {
				t.Fatal(err)
			}
			b, err := Load(path)
			if err != nil {
				t.Fatal(err)
			}
			fields := b.For("drill").Fields
			if got := fields["shared"].Misses; got != workers*rounds {
				t.Fatalf("shared field: %d misses recorded, want %d", got, workers*rounds)
			}
			for w := range workers {
				if got := fields[fmt.Sprintf("own-%d", w)].Misses; got != rounds {
					t.Fatalf("worker %d: %d misses recorded, want %d", w, got, rounds)
				}
			}
			if _, err := os.Stat(path + ".focus.json.lock"); err != nil {
				t.Fatalf("no lock file beside the history: %v", err)
			}
			leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".*.tmp"))
			if len(leftovers) != 0 {
				t.Fatalf("temporary files left behind: %v", leftovers)
			}
		})
	}
}

// The scenario from tutoring: the learner's `gymctl focus --check` holds a
// book while its grader runs; meanwhile the tutor's gym_check records misses.
// Both must be in the file afterwards, and the learner's own objects must
// reflect what was saved.
func TestSaveKeepsAnotherProcessUpdate(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "progress.yaml")
	if err := Update(path, func(b *Book) error {
		b.For("drill").Miss("port", now)
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	learner, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	h := learner.For("drill")
	h.Begin(Rep{Field: "port", Digest: "d1", Workspace: "/w"}, now)

	// The tutor's check, in another process, misses two fields meanwhile.
	if err := Update(path, func(b *Book) error {
		b.For("drill").Miss("port", now.Add(time.Second))
		b.For("drill").Miss("flag", now.Add(time.Second))
		b.For("other").Miss("ttl", now.Add(time.Second))
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	if got := h.Grade(true, now.Add(2*time.Second)); got != "first-try" {
		t.Fatalf("grade: %s", got)
	}
	if err := learner.Save(path); err != nil {
		t.Fatal(err)
	}
	// The caller's history is the saved one.
	if h.Fields["port"].Misses != 2 || h.Fields["flag"] == nil {
		t.Fatalf("the learner's book does not show the tutor's update: %+v", h.Fields["port"])
	}
	saved, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	drill := saved.For("drill")
	port := drill.Fields["port"]
	if port.Misses != 2 || port.FirstTry != 1 || port.Stage != "scheduled" || port.Due == nil {
		t.Fatalf("port evidence: %+v", port)
	}
	if drill.Fields["flag"].Misses != 1 || saved.For("other").Fields["ttl"].Misses != 1 {
		t.Fatalf("the tutor's misses were lost: %+v", drill.Fields)
	}
	if drill.Active != nil {
		t.Fatalf("the passed repetition came back: %+v", drill.Active)
	}
	var outcomes []string
	for _, ev := range drill.Timeline {
		outcomes = append(outcomes, ev.Field+":"+ev.Outcome)
	}
	want := "port:exercise-miss port:started port:exercise-miss flag:exercise-miss port:first-try"
	if got := strings.Join(outcomes, " "); got != want {
		t.Fatalf("timeline = %s\nwant       %s", got, want)
	}

	// A repetition another process started is adopted by a book that did not touch it.
	other, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := Update(path, func(b *Book) error {
		b.For("drill").Begin(Rep{Field: "flag", Digest: "d2"}, now)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	other.GuidedExercise = "drill"
	if err := other.Save(path); err != nil {
		t.Fatal(err)
	}
	saved, err = Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if saved.GuidedExercise != "drill" || saved.For("drill").Active == nil || saved.For("drill").Active.Field != "flag" {
		t.Fatalf("merged book: %+v active %+v", saved, saved.For("drill").Active)
	}
}

func TestUpdateSavesNothingOnError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "progress.yaml")
	failed := errors.New("stop")
	if err := Update(path, func(b *Book) error {
		b.For("drill").Miss("a", time.Now())
		return failed
	}); !errors.Is(err, failed) {
		t.Fatalf("err = %v", err)
	}
	if err := Update(path, func(*Book) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".focus.json"); !os.IsNotExist(err) {
		t.Fatalf("an update that changed nothing wrote the history: %v", err)
	}
}

package cli

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"

	"github.com/spf13/cobra"

	"gymctl/internal/agent"
	"gymctl/internal/config"
	internalexam "gymctl/internal/exam"
	"gymctl/internal/practice"
)

// coachSettings is the coach and backend one question runs with.
type coachSettings struct {
	Coach   config.Coach
	Backend agent.BackendInfo
}

// Label names the coach for headers: "terse · claude" or just the backend.
func (s coachSettings) Label() string {
	id := s.Backend.ID
	if id == "" {
		id = s.Coach.Backend
	}
	if s.Coach.Name == "" {
		return id
	}
	return s.Coach.Name + " · " + id
}

// coachResolution is the outcome of re-reading coach settings for one question.
type coachResolution struct {
	coachSettings
	// Warning is set when the files on disk are invalid and the last valid
	// coach is being used instead.
	Warning error
	// Recovered is set on the first valid read after a warning.
	Recovered bool
	// Changed is set when the coach differs from the previous question's.
	Changed bool
}

// coachSettingsError marks a profile or coach file problem, as opposed to a
// backend that is missing from PATH.
type coachSettingsError struct{ err error }

func (e *coachSettingsError) Error() string { return "coach settings: " + e.err.Error() }
func (e *coachSettingsError) Unwrap() error { return e.err }

// coachResolver re-resolves profiles and named coaches before every question,
// shared by `gymctl coach` and the cockpit. Explicit --agent/--model flags
// always win over files. A bad edit keeps the last valid coach in use.
type coachResolver struct {
	gymDir string
	sel    config.Selection
	// backend and model are explicit --agent/--model overrides.
	backend string
	model   string
	// lookup resolves a backend ID; tests replace it with a fake provider.
	lookup func(preferred string, custom []string) (agent.BackendInfo, error)

	mu       sync.Mutex
	last     *coachSettings
	degraded bool
}

func newCoachResolver(gymDir string, sel config.Selection, backend, model string) *coachResolver {
	return &coachResolver{
		gymDir:  gymDir,
		sel:     sel,
		backend: strings.TrimSpace(backend),
		model:   strings.TrimSpace(model),
		lookup:  agent.ResolveBackend,
	}
}

// Settings resolves the coach without checking exam locks.
func (r *coachResolver) Settings() (coachResolution, error) {
	cur, err := r.resolveNow()
	r.mu.Lock()
	defer r.mu.Unlock()
	if err != nil {
		if r.last == nil {
			return coachResolution{}, err
		}
		r.degraded = true
		return coachResolution{coachSettings: *r.last, Warning: err}, nil
	}
	res := coachResolution{
		coachSettings: cur,
		Recovered:     r.degraded,
		Changed:       r.last != nil && !sameCoachSettings(*r.last, cur),
	}
	r.last = &cur
	r.degraded = false
	return res, nil
}

// ForTurn checks the strict exam lock, then resolves the coach for one question.
func (r *coachResolver) ForTurn() (coachResolution, error) {
	if active, locked := internalexam.IsStrictExamActive(r.gymDir); locked {
		return coachResolution{}, fmt.Errorf("strict exam %s is active (%s remaining) — coaching is locked until `gymctl exam submit`",
			active.ID, active.Remaining(nowUTC()))
	}
	return r.Settings()
}

func (r *coachResolver) resolveNow() (coachSettings, error) {
	resolved, err := config.Resolve(r.gymDir, r.sel)
	if err != nil {
		return coachSettings{}, &coachSettingsError{err: err}
	}
	c := resolved.Coach
	if r.backend != "" {
		c.Backend = strings.ToLower(r.backend)
	}
	if r.model != "" {
		c.Model = r.model
	}
	info, err := r.lookup(c.Backend, c.CustomCommand)
	if err != nil {
		return coachSettings{}, err
	}
	return coachSettings{Coach: c, Backend: info}, nil
}

func sameCoachSettings(a, b coachSettings) bool {
	return a.Coach.Name == b.Coach.Name &&
		a.Coach.Model == b.Coach.Model &&
		a.Coach.Instructions == b.Coach.Instructions &&
		a.Backend.ID == b.Backend.ID &&
		slices.Equal(a.Coach.CustomCommand, b.Coach.CustomCommand)
}

func isCoachSettingsError(err error) bool {
	var target *coachSettingsError
	return errors.As(err, &target)
}

// coachResolutionNotice describes a warning, recovery or switch for display.
// It returns "" when the question runs with the same coach as before.
func coachResolutionNotice(res coachResolution) (text, detail, severity string) {
	switch {
	case res.Warning != nil:
		return "Coach settings invalid; using last valid coach " + res.Label(),
			res.Warning.Error() + " — fix the file and ask again", "warning"
	case res.Recovered:
		return "Coach settings valid again; using " + res.Label(), "", "info"
	case res.Changed:
		return "Coach settings reloaded; now using " + res.Label(), "", "info"
	}
	return "", "", ""
}

// printCoachResolution writes the plain-mode notice for a resolution, if any.
func printCoachResolution(w io.Writer, res coachResolution) {
	text, detail, severity := coachResolutionNotice(res)
	if text == "" {
		return
	}
	if severity == "warning" {
		ColorWarning.Fprintf(w, "⚠ %s\n", text)
		ColorDim.Fprintf(w, "  %s\n", detail)
		return
	}
	ColorInfo.Fprintf(w, "↻ %s\n", text)
}

// pinPracticeSelection applies an unfinished practice session's profile and
// learner file when the coached exercise is that session's current item.
// An explicit --profile that disagrees with the session is refused.
func pinPracticeSelection(cmd *cobra.Command, gymDir, exercise string, sel *config.Selection) error {
	if strings.TrimSpace(exercise) == "" {
		return nil
	}
	sess, err := practice.Load(gymDir)
	if errors.Is(err, practice.ErrNoSession) {
		return nil
	}
	if err != nil {
		return err
	}
	item, err := sess.Current()
	if err != nil || item.Exercise != exercise {
		return nil
	}
	if err := adoptSessionSettings(cmd, sess, sel.Profile); err != nil {
		return err
	}
	if sel.Profile == "" {
		sel.Profile = sess.Profile
	}
	return nil
}

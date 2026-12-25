package termemu

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

type Completion struct {
	Sequence int    `json:"sequence"`
	Group    string `json:"group"`
	ExitCode int    `json:"exitCode"`
}

type HookState struct {
	Demo     string       `json:"demo,omitempty"`
	Session  string       `json:"session"`
	Exercise string       `json:"exercise"`
	Recent   []Completion `json:"recent,omitempty"`
	Pending  string       `json:"pending,omitempty"`
}

// Hooks holds a single suggestion for Readline. The agent never writes to the PTY.
type Hooks struct {
	mu       sync.Mutex
	state    HookState
	dir      string
	changed  chan struct{}
	sequence int
	// demoAllowed decides which skills have a worked example. Nil allows none.
	demoAllowed func(skill string) bool
}

func NewHooks(exercise string) (*Hooks, error) {
	dir, err := os.MkdirTemp("", "gymctl-suggestion-*")
	if err != nil {
		return nil, err
	}
	var id [16]byte
	rand.Read(id[:])
	return &Hooks{changed: make(chan struct{}), dir: dir, state: HookState{Session: hex.EncodeToString(id[:]), Exercise: exercise}}, nil
}

func (h *Hooks) Close()       { _ = os.RemoveAll(h.dir) }
func (h *Hooks) Path() string { return filepath.Join(h.dir, "command") }

func (h *Hooks) Record(e Event) {
	if e.Kind != EventCommandEnd || !e.HasExitCode || e.Group == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	close(h.changed)
	h.changed = make(chan struct{})
	h.sequence++
	h.state.Recent = append(h.state.Recent, Completion{h.sequence, e.Group, e.ExitCode})
	if len(h.state.Recent) > 16 {
		h.state.Recent = h.state.Recent[1:]
	}
}

func (h *Hooks) pending() string {
	if _, err := os.Stat(h.Path()); err != nil {
		return ""
	}
	return h.state.Pending
}

func (h *Hooks) State() HookState {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.state
	s.Pending = h.pending()
	s.Recent = append([]Completion(nil), s.Recent...)
	return s
}

func (h *Hooks) Dismiss() {
	h.mu.Lock()
	defer h.mu.Unlock()
	_ = os.Remove(h.Path())
}

func (h *Hooks) Suggest(session, command string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if session != h.state.Session {
		return errors.New("cockpit changed, refresh the terminal snapshot")
	}
	if len(command) > 512 || strings.TrimSpace(command) == "" || strings.IndexFunc(command, func(r rune) bool { return r < ' ' || r > '~' }) >= 0 {
		return errors.New("send one printable ASCII command of up to 512 characters")
	}
	if h.pending() != "" {
		return errors.New("learner already has a pending suggestion")
	}
	tmp := filepath.Join(h.dir, "next")
	if err := os.WriteFile(tmp, []byte(command+"\n"), 0o600); err != nil {
		return errors.New("cannot stage suggestion")
	}
	if err := os.Rename(tmp, h.Path()); err != nil {
		return errors.New("cannot queue suggestion")
	}
	h.state.Pending = command
	return nil
}

func (h *Hooks) wait(ctx context.Context, session string, after int) ([]Completion, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if session != h.state.Session || after < 0 || after > h.sequence {
		return nil, errors.New("refresh the terminal snapshot")
	}
	if after == h.sequence {
		changed := h.changed
		h.mu.Unlock()
		select {
		case <-ctx.Done():
		case <-changed:
		}
		h.mu.Lock()
	}
	count := min(len(h.state.Recent), h.sequence-after)
	return append([]Completion{}, h.state.Recent[len(h.state.Recent)-count:]...), nil
}

// AllowDemos sets which skills may be demonstrated. The cockpit passes a
// lookup over the built-in examples and the installed packs' skill catalogs,
// so a request can only name an example that already exists on this machine.
// The request never carries a command.
func (h *Hooks) AllowDemos(allowed func(skill string) bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.demoAllowed = allowed
}

// ReserveDemo prevents a second request from replacing a live practice shell.
func (h *Hooks) ReserveDemo(session, skill string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if session != h.state.Session {
		return errors.New("refresh the terminal snapshot")
	}
	if h.demoAllowed == nil || !h.demoAllowed(skill) {
		return errors.New("unsupported demonstration skill")
	}
	if h.state.Demo != "" {
		return errors.New("a demonstration is already open")
	}
	h.state.Demo = skill
	return nil
}

func (h *Hooks) Demo() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.state.Demo
}

func (h *Hooks) EndDemo() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.state.Demo = ""
}

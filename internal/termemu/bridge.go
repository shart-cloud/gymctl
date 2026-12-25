package termemu

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// Bridge serves live terminal snapshots over a local 0600 Unix domain socket
// so `gymctl mcp` and `gymctl coach` can read the screen of the running
// cockpit or of the coach's shared shell. Each bridge has a socket of its
// own (see SocketDir): starting one never disturbs another surface, and
// closing one removes nothing but the socket it created.
type Bridge struct {
	sockPath string
	// created identifies the socket file this bridge bound, so Close can
	// tell it from a file somebody else put at the same path.
	created  os.FileInfo
	server   *http.Server
	listener net.Listener
}

// StartBridge serves a cockpit terminal without command hooks.
func StartBridge(gymDir string, getSnapshot func(maxLines int) (Snapshot, error)) (*Bridge, error) {
	return StartBridgeAs(gymDir, RoleCockpit, getSnapshot, nil)
}

// StartHookBridge serves a cockpit terminal and its command hooks.
func StartHookBridge(gymDir string, getSnapshot func(int) (Snapshot, error), hooks *Hooks) (*Bridge, error) {
	return StartBridgeAs(gymDir, RoleCockpit, getSnapshot, hooks)
}

// StartBridgeAs listens on a new socket owned by role. hooks may be nil; the
// command hook endpoints are then not served.
func StartBridgeAs(gymDir string, role Role, getSnapshot func(maxLines int) (Snapshot, error), hooks *Hooks) (*Bridge, error) {
	if err := os.MkdirAll(gymDir, 0o755); err != nil {
		return nil, fmt.Errorf("create gym dir: %w", err)
	}
	dir, prefix := SocketDir(gymDir)
	if !socketsInGymDir(gymDir, dir) {
		if err := prepareSocketDir(dir); err != nil {
			return nil, err
		}
	}
	removeStaleSockets(dir, prefix)

	sockPath := filepath.Join(dir, newSocketName(prefix, role))
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		return nil, fmt.Errorf("listen terminal socket %s: %w", sockPath, err)
	}
	if unix, ok := ln.(*net.UnixListener); ok {
		// Close removes the file itself, after checking it is still this one.
		unix.SetUnlinkOnClose(false)
	}
	created, err := os.Lstat(sockPath)
	if err == nil {
		err = os.Chmod(sockPath, 0o600)
	}
	if err != nil {
		_ = ln.Close()
		_ = os.Remove(sockPath)
		return nil, err
	}

	mux := http.NewServeMux()
	if hooks != nil {
		mux.HandleFunc("GET /events", func(w http.ResponseWriter, r *http.Request) {
			after, err := strconv.Atoi(r.URL.Query().Get("after"))
			if err != nil {
				http.Error(w, "invalid sequence", http.StatusBadRequest)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
			defer cancel()
			events, err := hooks.wait(ctx, r.URL.Query().Get("session"), after)
			if err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			_ = json.NewEncoder(w).Encode(events)
		})
		proposalHandler := func(w http.ResponseWriter, r *http.Request) {
			var p proposal
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&p); err != nil {
				http.Error(w, "invalid proposal", http.StatusBadRequest)
				return
			}
			var err error
			if r.URL.Path == "/demo" {
				err = hooks.ReserveDemo(p.Session, p.Skill)
			} else {
				err = hooks.Suggest(p.Session, p.Command)
			}
			if err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		}
		mux.HandleFunc("POST /suggest", proposalHandler)
		mux.HandleFunc("POST /demo", proposalHandler)
	}
	mux.HandleFunc("/snapshot", func(w http.ResponseWriter, r *http.Request) {
		maxLines := 100
		if raw := r.URL.Query().Get("lines"); raw != "" {
			if n, err := strconv.Atoi(raw); err == nil && n > 0 {
				maxLines = n
			}
		}
		snap, err := getSnapshot(maxLines)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		snap.Source = string(role)
		if hooks != nil && snap.Active {
			state := hooks.State()
			snap.Hooks = &state
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(snap)
	})

	srv := &http.Server{Handler: mux}
	b := &Bridge{sockPath: sockPath, created: created, server: srv, listener: ln}
	go func() { _ = srv.Serve(ln) }()
	return b, nil
}

// Path is the socket this bridge listens on.
func (b *Bridge) Path() string {
	if b == nil {
		return ""
	}
	return b.sockPath
}

// Close stops the bridge and removes its socket. A file at the same path
// that this bridge did not create is left alone.
func (b *Bridge) Close() {
	if b == nil {
		return
	}
	if now, err := os.Lstat(b.sockPath); err == nil && os.SameFile(b.created, now) {
		_ = os.Remove(b.sockPath)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if b.server.Shutdown(ctx) != nil {
		_ = b.server.Close()
	}
	_ = b.listener.Close()
}

// readerSockets lists the sockets a client may try, best first. Relocated
// sockets are only trusted inside a private directory of this user, so that
// nobody else can stand in for the learner's terminal.
func readerSockets(gymDir string) []socketEntry {
	dir, prefix := SocketDir(gymDir)
	if !socketsInGymDir(gymDir, dir) {
		if err := checkSocketDir(dir); err != nil {
			return nil
		}
	}
	return listSockets(dir, prefix)
}

// Live reports whether a surface of the given role is serving a bridge for
// the gym directory right now. A socket nobody listens on does not count.
func Live(gymDir string, role Role) bool {
	for _, entry := range readerSockets(gymDir) {
		if entry.role == role && !socketDead(entry.path) {
			return true
		}
	}
	return false
}

// FetchSnapshot reads the live terminal of the gym directory. With several
// surfaces running it returns the first active screen, the cockpit's before
// the coach's; Snapshot.Source names the surface. It returns Active=false
// without error when no surface is running, and skips sockets whose owner
// is gone.
func FetchSnapshot(ctx context.Context, gymDir string, maxLines int) (Snapshot, error) {
	if maxLines <= 0 {
		maxLines = 100
	}
	idle := Snapshot{Active: false}
	var lastErr error
	for _, entry := range readerSockets(gymDir) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://cockpit/snapshot?lines=%d", maxLines), nil)
		if err != nil {
			return Snapshot{}, err
		}
		resp, err := bridgeClient(entry.path).Do(req)
		if err != nil {
			continue
		}
		var snap Snapshot
		status := resp.StatusCode
		if status == http.StatusOK {
			err = json.NewDecoder(resp.Body).Decode(&snap)
		}
		_ = resp.Body.Close()
		switch {
		case status != http.StatusOK:
			lastErr = fmt.Errorf("terminal snapshot status %d", status)
		case err != nil:
			lastErr = err
		case snap.Active:
			return snap, nil
		case idle.Source == "":
			idle = snap
		}
	}
	if idle.Source != "" {
		return idle, nil
	}
	return idle, lastErr
}

func bridgeClient(sockPath string) *http.Client {
	return &http.Client{
		Timeout: 2 * time.Second,
		Transport: &http.Transport{DisableKeepAlives: true,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", sockPath)
			},
		},
	}
}

type proposal struct {
	Skill   string `json:"skill,omitempty"`
	Session string `json:"session"`
	Command string `json:"command"`
}

func SuggestCommand(ctx context.Context, gymDir, session, command string) error {
	return submitProposal(ctx, gymDir, "suggest", proposal{Session: session, Command: command})
}

func RequestDemo(ctx context.Context, gymDir, session, skill string) error {
	return submitProposal(ctx, gymDir, "demo", proposal{Session: session, Skill: skill})
}

func submitProposal(ctx context.Context, gymDir, endpoint string, p proposal) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	// A surface without command hooks does not serve the endpoint, and a
	// second cockpit refuses another cockpit's session: try the next one.
	result := errors.New("no live cockpit available")
	for _, entry := range readerSockets(gymDir) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://cockpit/"+endpoint, bytes.NewReader(raw))
		if err != nil {
			return err
		}
		resp, err := bridgeClient(entry.path).Do(req)
		if err != nil {
			continue
		}
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		_ = resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusNoContent:
			return nil
		case http.StatusConflict:
			result = errors.New(string(msg))
		default:
			if result.Error() == "no live cockpit available" {
				result = errors.New("start a practice cockpit with --agent-hooks")
			}
		}
	}
	return result
}

func WaitCommands(ctx context.Context, gymDir, session string, after int) ([]Completion, error) {
	result := errors.New("cockpit wait interrupted")
	for _, entry := range readerSockets(gymDir) {
		client := bridgeClient(entry.path)
		client.Timeout = 17 * time.Second
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://cockpit/events?session=%s&after=%d", url.QueryEscape(session), after), nil)
		if err != nil {
			return nil, err
		}
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		if resp.StatusCode != http.StatusOK {
			_ = resp.Body.Close()
			result = errors.New("refresh the snapshot of a cockpit running with --agent-hooks")
			continue
		}
		var events []Completion
		err = json.NewDecoder(resp.Body).Decode(&events)
		_ = resp.Body.Close()
		if err != nil {
			return nil, err
		}
		return events, nil
	}
	return nil, result
}

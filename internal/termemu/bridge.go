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

const SocketFilename = "cockpit.sock"

// Bridge serves live terminal snapshots over a local 0600 Unix domain socket
// so `gymctl mcp` and `gymctl coach` can read the running cockpit's screen.
type Bridge struct {
	sockPath string
	server   *http.Server
	listener net.Listener
}

func StartBridge(gymDir string, getSnapshot func(maxLines int) (Snapshot, error)) (*Bridge, error) {
	return StartHookBridge(gymDir, getSnapshot, nil)
}

func StartHookBridge(gymDir string, getSnapshot func(int) (Snapshot, error), hooks *Hooks) (*Bridge, error) {
	if err := os.MkdirAll(gymDir, 0o755); err != nil {
		return nil, fmt.Errorf("create gym dir: %w", err)
	}
	sockPath := filepath.Join(gymDir, SocketFilename)
	_ = os.Remove(sockPath)

	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		return nil, fmt.Errorf("listen cockpit socket %s: %w", sockPath, err)
	}
	if err := os.Chmod(sockPath, 0o600); err != nil {
		_ = ln.Close()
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
		if hooks != nil && snap.Active {
			state := hooks.State()
			snap.Hooks = &state
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(snap)
	})

	srv := &http.Server{Handler: mux}
	b := &Bridge{sockPath: sockPath, server: srv, listener: ln}
	go func() { _ = srv.Serve(ln) }()
	return b, nil
}

func (b *Bridge) Close() {
	if b == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if b.server.Shutdown(ctx) != nil {
		_ = b.server.Close()
	}
	_ = b.listener.Close()
	_ = os.Remove(b.sockPath)
}

// FetchSnapshot queries the running cockpit Unix socket. Returns Active=false
// without error when no cockpit is running.
func FetchSnapshot(ctx context.Context, gymDir string, maxLines int) (Snapshot, error) {
	sockPath := filepath.Join(gymDir, SocketFilename)
	if _, err := os.Stat(sockPath); err != nil {
		return Snapshot{Active: false}, nil
	}
	if maxLines <= 0 {
		maxLines = 100
	}

	client := bridgeClient(sockPath)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://cockpit/snapshot?lines=%d", maxLines), nil)
	if err != nil {
		return Snapshot{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return Snapshot{Active: false}, nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Snapshot{Active: false}, fmt.Errorf("cockpit snapshot status %d", resp.StatusCode)
	}
	var snap Snapshot
	if err := json.NewDecoder(resp.Body).Decode(&snap); err != nil {
		return Snapshot{}, err
	}
	return snap, nil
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
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://cockpit/"+endpoint, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	resp, err := bridgeClient(filepath.Join(gymDir, SocketFilename)).Do(req)
	if err != nil {
		return errors.New("no live cockpit available")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusConflict {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return errors.New(string(msg))
	}
	if resp.StatusCode != http.StatusNoContent {
		return errors.New("start a practice cockpit with --agent-hooks")
	}
	return nil
}

func WaitCommands(ctx context.Context, gymDir, session string, after int) ([]Completion, error) {
	client := bridgeClient(filepath.Join(gymDir, SocketFilename))
	client.Timeout = 17 * time.Second
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://cockpit/events?session=%s&after=%d", url.QueryEscape(session), after), nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("cockpit wait interrupted")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("refresh the snapshot of a cockpit running with --agent-hooks")
	}
	var events []Completion
	if err := json.NewDecoder(resp.Body).Decode(&events); err != nil {
		return nil, err
	}
	return events, nil
}

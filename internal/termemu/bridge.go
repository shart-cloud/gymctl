package termemu

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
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
	if err := os.MkdirAll(gymDir, 0o755); err != nil {
		return nil, fmt.Errorf("create gym dir: %w", err)
	}
	sockPath := filepath.Join(gymDir, SocketFilename)
	_ = os.Remove(sockPath)

	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		return nil, fmt.Errorf("listen cockpit socket %s: %w", sockPath, err)
	}
	_ = os.Chmod(sockPath, 0o600)

	mux := http.NewServeMux()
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
	_ = b.server.Shutdown(ctx)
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

	client := &http.Client{
		Timeout: 2 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", sockPath)
			},
		},
	}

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

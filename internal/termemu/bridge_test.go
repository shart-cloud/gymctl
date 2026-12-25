package termemu

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestBridgeSnapshotRoundTrip(t *testing.T) {
	gymDir := t.TempDir()

	// Before bridge starts, FetchSnapshot returns Active=false cleanly.
	snap, err := FetchSnapshot(context.Background(), gymDir, 50)
	if err != nil || snap.Active {
		t.Fatalf("expected inactive snapshot before bridge start, got %+v err=%v", snap, err)
	}

	bridge, err := StartBridge(gymDir, func(maxLines int) (Snapshot, error) {
		return Snapshot{
			Active:      true,
			Text:        "$ tshark -r $PCAP -Y http\n(0 packets)",
			PWD:         "/tmp/drill",
			PromptCount: 2,
			Cols:        90,
			Rows:        28,
		}, nil
	})
	if err != nil {
		t.Fatalf("StartBridge: %v", err)
	}
	defer bridge.Close()

	snap, err = FetchSnapshot(context.Background(), gymDir, 80)
	if err != nil {
		t.Fatalf("FetchSnapshot: %v", err)
	}
	if !snap.Active || snap.PWD != "/tmp/drill" || snap.PromptCount != 2 {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
}

func TestHookWait(t *testing.T) {
	h, err := NewHooks("test")
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	id := h.State().Session
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	go func() {
		h.Record(Event{Kind: EventCommandEnd, HasExitCode: true, Group: "filter", ExitCode: 1})
	}()
	got, err := h.wait(ctx, id, 0)
	if err != nil || len(got) != 1 || got[0].ExitCode != 1 {
		t.Fatal(got, err)
	}
	cancel()
	got, err = h.wait(ctx, id, 1)
	if err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
}

// A gym directory below a long home path does not fit in a Unix socket
// address. The bridge must still start, in a short private directory, and
// every reader must find it there.
func TestBridgeWithLongGymDir(t *testing.T) {
	home := filepath.Join(t.TempDir(), strings.Repeat("deep-home-directory/", 8))
	gymDir := filepath.Join(home, ".gym")
	if len(gymDir) <= maxSocketPath() {
		t.Fatalf("test path is not long enough: %d bytes", len(gymDir))
	}
	for _, tc := range []struct {
		name       string
		runtimeDir string
	}{
		{name: "runtime directory", runtimeDir: t.TempDir()},
		{name: "temp directory fallback"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDG_RUNTIME_DIR", tc.runtimeDir)
			t.Setenv("TMPDIR", t.TempDir())
			dir, prefix := SocketDir(gymDir)
			if strings.HasPrefix(dir, gymDir) {
				t.Fatalf("sockets stayed in the long gym dir: %s", dir)
			}
			if tc.runtimeDir != "" && dir != filepath.Join(tc.runtimeDir, "gymctl") {
				t.Fatalf("socket dir = %s, want it under the runtime directory", dir)
			}
			if _, other := SocketDir(gymDir + "-other"); other == prefix {
				t.Fatal("two gym directories share one socket prefix")
			}

			bridge, err := StartBridge(gymDir, func(int) (Snapshot, error) {
				return Snapshot{Active: true, Text: "$ tshark -r capture.pcap"}, nil
			})
			if err != nil {
				t.Fatalf("StartBridge with a long gym dir: %v", err)
			}
			defer bridge.Close()
			sock := bridge.Path()
			if len(sock) > maxSocketPath() {
				t.Fatalf("socket path %q is %d bytes, over the %d limit", sock, len(sock), maxSocketPath())
			}
			if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
				t.Fatalf("socket directory: %v, %v; want mode 0700", info, err)
			}
			if info, err := os.Stat(sock); err != nil || info.Mode().Perm() != 0o600 {
				t.Fatalf("socket: %v, %v; want mode 0600", info, err)
			}
			snap, err := FetchSnapshot(t.Context(), gymDir, 10)
			if err != nil || !snap.Active || snap.Text != "$ tshark -r capture.pcap" {
				t.Fatalf("FetchSnapshot = %+v, %v", snap, err)
			}
			bridge.Close()
			if _, err := os.Stat(sock); !os.IsNotExist(err) {
				t.Fatalf("socket left behind after Close: %v", err)
			}
		})
	}
}

// A relocated socket is only used inside a private directory of the user.
func TestBridgeRefusesSharedSocketDir(t *testing.T) {
	gymDir := filepath.Join(t.TempDir(), strings.Repeat("deep-home-directory/", 8), ".gym")
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	dir, _ := SocketDir(gymDir)
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if bridge, err := StartBridge(gymDir, func(int) (Snapshot, error) { return Snapshot{Active: true}, nil }); err == nil {
		bridge.Close()
		t.Fatal("StartBridge used a socket directory other users can enter")
	}
	if snap, err := FetchSnapshot(t.Context(), gymDir, 1); err != nil || snap.Active {
		t.Fatalf("FetchSnapshot trusted a shared directory: %+v, %v", snap, err)
	}
}

func TestSocketDirStaysInShortGymDir(t *testing.T) {
	gymDir := filepath.Join("/home/learner", ".gym")
	if dir, prefix := SocketDir(gymDir); dir != gymDir || prefix != socketPrefix {
		t.Fatalf("SocketDir = %s, %s; want the gym directory", dir, prefix)
	}
}

// shellScreen is a surface whose terminal can be opened and closed.
type shellScreen struct {
	open atomic.Bool
	text string
}

func (s *shellScreen) snapshot(int) (Snapshot, error) {
	if !s.open.Load() {
		return Snapshot{Active: false}, nil
	}
	return Snapshot{Active: true, Text: s.text}, nil
}

// The coach deck and the cockpit can run against one gym directory in any
// order. Neither may take the other's socket away, readers always reach a
// live terminal, and the cockpit's screen wins while both are up.
func TestBridgesOfTwoSurfaces(t *testing.T) {
	type step struct {
		// act is start-coach, start-cockpit, open-coach, close-coach or
		// close-cockpit; want is the surface a reader then sees ("" for none).
		act, want string
	}
	for _, tc := range []struct {
		name  string
		steps []step
	}{
		{name: "coach first, coach exits first", steps: []step{
			{"start-coach", ""}, {"start-cockpit", "cockpit"}, {"open-coach", "cockpit"},
			{"close-coach", "cockpit"}, {"close-cockpit", ""},
		}},
		{name: "coach first, cockpit exits first", steps: []step{
			{"start-coach", ""}, {"open-coach", "coach"}, {"start-cockpit", "cockpit"},
			{"close-cockpit", "coach"}, {"close-coach", ""},
		}},
		{name: "cockpit first, cockpit exits first", steps: []step{
			{"start-cockpit", "cockpit"}, {"start-coach", "cockpit"}, {"open-coach", "cockpit"},
			{"close-cockpit", "coach"}, {"close-coach", ""},
		}},
		{name: "cockpit first, coach exits first", steps: []step{
			{"start-cockpit", "cockpit"}, {"start-coach", "cockpit"},
			{"close-coach", "cockpit"}, {"close-cockpit", ""},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gymDir := t.TempDir()
			coach := &shellScreen{text: "coach shell"}
			cockpit := &shellScreen{text: "cockpit shell"}
			cockpit.open.Store(true)
			bridges := map[string]*Bridge{}
			defer func() {
				for _, bridge := range bridges {
					bridge.Close()
				}
			}()
			for i, st := range tc.steps {
				var err error
				switch st.act {
				case "start-coach":
					bridges["coach"], err = StartBridgeAs(gymDir, RoleCoach, coach.snapshot, nil)
				case "start-cockpit":
					bridges["cockpit"], err = StartHookBridge(gymDir, cockpit.snapshot, nil)
				case "open-coach":
					coach.open.Store(true)
				case "close-coach", "close-cockpit":
					name := strings.TrimPrefix(st.act, "close-")
					bridges[name].Close()
					delete(bridges, name)
				}
				if err != nil {
					t.Fatalf("step %d %s: %v", i, st.act, err)
				}
				for name, bridge := range bridges {
					if _, err := os.Stat(bridge.Path()); err != nil {
						t.Fatalf("after %s the %s socket is gone: %v", st.act, name, err)
					}
				}
				snap, err := FetchSnapshot(t.Context(), gymDir, 10)
				if err != nil {
					t.Fatalf("after %s: %v", st.act, err)
				}
				got := ""
				if snap.Active {
					got = snap.Source
				}
				if got != st.want {
					t.Fatalf("after %s a reader sees %q (%+v), want %q", st.act, got, snap, st.want)
				}
				if snap.Active && snap.Text != st.want+" shell" {
					t.Fatalf("after %s the screen is %q", st.act, snap.Text)
				}
			}
			if left := readerSockets(gymDir); len(left) != 0 {
				t.Fatalf("sockets left behind: %+v", left)
			}
		})
	}
}

// deadSocket leaves the socket file of an owner that died without cleaning up.
func deadSocket(t *testing.T, path string, age time.Duration) {
	t.Helper()
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-age)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
}

// A crashed owner leaves its socket behind. Readers skip it, and the next
// bridge to start removes it, along with the shared socket of older releases.
func TestBridgeAfterCrashedOwner(t *testing.T) {
	gymDir := t.TempDir()
	crashed := filepath.Join(gymDir, socketPrefix+"cockpit-999999-1"+socketSuffix)
	legacy := filepath.Join(gymDir, legacySocketFilename)
	recent := filepath.Join(gymDir, socketPrefix+"coach-999998-1"+socketSuffix)
	deadSocket(t, crashed, time.Minute)
	deadSocket(t, legacy, time.Minute)
	deadSocket(t, recent, 0)

	if snap, err := FetchSnapshot(t.Context(), gymDir, 5); err != nil || snap.Active {
		t.Fatalf("reader with only dead sockets: %+v, %v", snap, err)
	}
	if err := SuggestCommand(t.Context(), gymDir, "s", "ls"); err == nil || err.Error() != "no live cockpit available" {
		t.Fatalf("SuggestCommand with only dead sockets: %v", err)
	}

	screen := &shellScreen{text: "coach shell"}
	screen.open.Store(true)
	bridge, err := StartBridgeAs(gymDir, RoleCoach, screen.snapshot, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer bridge.Close()
	for _, path := range []string{crashed, legacy} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("stale socket %s was not removed: %v", filepath.Base(path), err)
		}
	}
	// Too young to be told from a socket whose owner is about to listen.
	if _, err := os.Lstat(recent); err != nil {
		t.Fatalf("a socket created a moment ago was removed: %v", err)
	}
	snap, err := FetchSnapshot(t.Context(), gymDir, 5)
	if err != nil || !snap.Active || snap.Source != "coach" {
		t.Fatalf("reader after a crashed cockpit: %+v, %v", snap, err)
	}
	if err := SuggestCommand(t.Context(), gymDir, "s", "ls"); err == nil || !strings.Contains(err.Error(), "--agent-hooks") {
		t.Fatalf("SuggestCommand against a surface without hooks: %v", err)
	}
}

// Close removes only the socket file the bridge created.
func TestBridgeCloseLeavesForeignSocket(t *testing.T) {
	gymDir := t.TempDir()
	screen := &shellScreen{}
	bridge, err := StartBridge(gymDir, screen.snapshot)
	if err != nil {
		t.Fatal(err)
	}
	path := bridge.Path()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	other, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()
	bridge.Close()
	if _, err := os.Lstat(path); err != nil {
		t.Fatalf("Close removed a socket it did not create: %v", err)
	}
}

// Command hooks reach the cockpit that serves them even while a coach
// bridge without hooks is listening too.
func TestHookRequestsSkipSurfaceWithoutHooks(t *testing.T) {
	gymDir := t.TempDir()
	hooks, err := NewHooks("demo")
	if err != nil {
		t.Fatal(err)
	}
	defer hooks.Close()
	screen := &shellScreen{}
	screen.open.Store(true)
	cockpit, err := StartHookBridge(gymDir, screen.snapshot, hooks)
	if err != nil {
		t.Fatal(err)
	}
	defer cockpit.Close()
	coach, err := StartBridgeAs(gymDir, RoleCoach, screen.snapshot, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer coach.Close()
	session := hooks.State().Session
	if err := SuggestCommand(t.Context(), gymDir, session, "ls -l"); err != nil {
		t.Fatalf("SuggestCommand: %v", err)
	}
	if got := hooks.State().Pending; got != "ls -l" {
		t.Fatalf("pending suggestion = %q", got)
	}
	if err := SuggestCommand(t.Context(), gymDir, "other-session", "ls"); err == nil {
		t.Fatal("a wrong session was accepted")
	}
}

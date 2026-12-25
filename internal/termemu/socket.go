package termemu

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// maxSocketPath is the longest Unix socket path the platform accepts:
// sun_path holds 108 bytes on Linux and 104 on the BSDs and macOS, one of
// which is the terminating NUL.
func maxSocketPath() int {
	if runtime.GOOS == "linux" {
		return 107
	}
	return 103
}

// Role names the surface that owns a terminal bridge.
type Role string

const (
	// RoleCockpit is the practice cockpit. Readers prefer its terminal.
	RoleCockpit Role = "cockpit"
	// RoleCoach is the standalone coach deck's shell.
	RoleCoach Role = "coach"
)

const (
	socketPrefix = "term-"
	socketSuffix = ".sock"
	// legacySocketFilename is the single shared socket of older releases. It
	// is never served any more, only cleaned up once nothing listens on it.
	legacySocketFilename = "cockpit.sock"
	// socketNameReserve is the room kept for the part of a socket name after
	// the directory's prefix: the longest role, a process id, a counter.
	socketNameReserve = len("cockpit-4194304-9999") + len(socketSuffix)
)

// SocketDir is where the terminal bridges of the gym directory listen, and
// the name prefix they share. Every owner listens on its own socket there,
// <prefix><role>-<pid>-<n>.sock, so no owner ever replaces or removes the
// socket of another; readers list the directory and pick a live one.
//
// The sockets live in the gym directory when that path fits in a socket
// address. A long gym directory (a deep home, a test sandbox) would make
// bind fail, so its sockets go into a private per-user directory with a
// short path instead: gymctl/ under $XDG_RUNTIME_DIR, or gymctl-<uid>/ under
// the temp directory, prefixed with a hash of the gym directory so that two
// gym directories never share one.
func SocketDir(gymDir string) (dir, prefix string) {
	fits := func(dir, prefix string) bool {
		return len(filepath.Join(dir, prefix))+socketNameReserve <= maxSocketPath()
	}
	if fits(gymDir, socketPrefix) {
		return filepath.Clean(gymDir), socketPrefix
	}
	abs, err := filepath.Abs(gymDir)
	if err != nil {
		abs = gymDir
	}
	sum := sha256.Sum256([]byte(filepath.Clean(abs)))
	prefix = socketPrefix + hex.EncodeToString(sum[:8]) + "-"
	dirs := shortSocketDirs()
	for _, dir := range dirs {
		if fits(dir, prefix) {
			return dir, prefix
		}
	}
	return dirs[len(dirs)-1], prefix
}

// socketSeq tells apart the bridges of one process.
var socketSeq atomic.Int64

func newSocketName(prefix string, role Role) string {
	return fmt.Sprintf("%s%s-%d-%d%s", prefix, role, os.Getpid(), socketSeq.Add(1), socketSuffix)
}

// socketRole reads the owner's role back from a socket name.
func socketRole(prefix, name string) (Role, bool) {
	rest, ok := strings.CutPrefix(name, prefix)
	if !ok || !strings.HasSuffix(rest, socketSuffix) {
		return "", false
	}
	for _, role := range []Role{RoleCockpit, RoleCoach} {
		if strings.HasPrefix(rest, string(role)+"-") {
			return role, true
		}
	}
	return "", false
}

type socketEntry struct {
	path    string
	role    Role
	created time.Time
}

// listSockets returns the bridge sockets of a gym directory: the cockpit's
// before the coach's, and the newest first within a role.
func listSockets(dir, prefix string) []socketEntry {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var found []socketEntry
	for _, entry := range entries {
		role, ok := socketRole(prefix, entry.Name())
		if !ok {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.IsDir() {
			continue
		}
		found = append(found, socketEntry{path: filepath.Join(dir, entry.Name()), role: role, created: info.ModTime()})
	}
	sort.SliceStable(found, func(i, j int) bool {
		if found[i].role != found[j].role {
			return found[i].role == RoleCockpit
		}
		return found[i].created.After(found[j].created)
	})
	return found
}

// staleSocketAge is how old a socket nobody answers on must be before it is
// removed. A socket exists for an instant before its owner starts listening;
// one that is this old and refuses connections was left by a crashed owner.
const staleSocketAge = 2 * time.Second

// socketDead reports whether nothing listens on the socket. A connection
// that merely times out belongs to a busy owner, not a dead one.
func socketDead(path string) bool {
	conn, err := net.DialTimeout("unix", path, 250*time.Millisecond)
	if err == nil {
		_ = conn.Close()
		return false
	}
	var netErr net.Error
	return !errors.As(err, &netErr) || !netErr.Timeout()
}

// removeStaleSockets deletes the sockets crashed owners left behind,
// including the shared socket of older releases. A socket is only removed
// after a connection attempt shows that nothing listens on it.
func removeStaleSockets(dir, prefix string) {
	var paths []string
	for _, entry := range listSockets(dir, prefix) {
		paths = append(paths, entry.path)
	}
	legacy := filepath.Join(dir, legacySocketFilename)
	if prefix != socketPrefix {
		legacy = filepath.Join(dir, "cockpit-"+strings.TrimPrefix(strings.TrimSuffix(prefix, "-"), socketPrefix)+socketSuffix)
	}
	paths = append(paths, legacy)
	for _, path := range paths {
		info, err := os.Lstat(path)
		if err != nil || info.Mode()&os.ModeSocket == 0 || time.Since(info.ModTime()) < staleSocketAge {
			continue
		}
		if !socketDead(path) {
			continue
		}
		// Only remove the file that was probed, not one a new owner bound since.
		if now, err := os.Lstat(path); err == nil && os.SameFile(info, now) {
			_ = os.Remove(path)
		}
	}
}

// shortSocketDirs lists the per-user directories for a relocated socket,
// best first.
func shortSocketDirs() []string {
	var dirs []string
	if runtimeDir := os.Getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(runtimeDir) {
		dirs = append(dirs, filepath.Join(runtimeDir, "gymctl"))
	}
	perUser := "gymctl-" + strconv.Itoa(os.Getuid())
	dirs = append(dirs, filepath.Join(os.TempDir(), perUser))
	if runtime.GOOS != "windows" && filepath.Clean(os.TempDir()) != "/tmp" {
		dirs = append(dirs, filepath.Join("/tmp", perUser))
	}
	return dirs
}

// socketsInGymDir reports whether the sockets of gymDir live in gymDir itself.
func socketsInGymDir(gymDir, dir string) bool {
	return dir == filepath.Clean(gymDir)
}

// prepareSocketDir makes sure the directory of a relocated socket exists and
// is private to the user: a real directory (not a link), owned by them, mode
// 0700. A shared temp directory lets anyone create the name first, so a
// directory that fails the check is refused, never used or repaired.
func prepareSocketDir(dir string) error {
	if err := os.Mkdir(dir, 0o700); err != nil && !os.IsExist(err) {
		return fmt.Errorf("create socket directory: %w", err)
	}
	return checkSocketDir(dir)
}

func checkSocketDir(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0o077 != 0 || !ownedByCurrentUser(info) {
		return fmt.Errorf("socket directory %s is not a private directory of this user (mode 0700)", dir)
	}
	return nil
}

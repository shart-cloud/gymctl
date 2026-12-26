// Package statefile guards the learner's state files (progress, focus
// history, tutor state) against the gymctl processes that share them: the
// CLI, the cockpit and the MCP server all read, change and rewrite the same
// files during one tutoring session.
package statefile

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/gofrs/flock"
)

// LockTimeout is how long Lock waits for another process to finish its
// update. Updates are a read, a small change and a write, so a lock that is
// still held after this long belongs to a process that is stuck.
const LockTimeout = 5 * time.Second

// Lock takes the cross-process lock of a state file for one
// load-modify-save cycle and returns the function that releases it. The lock
// is a sibling file, <path>.lock, because saving replaces the state file
// itself. It is not reentrant: release it before locking the same file again.
func Lock(path string) (unlock func(), err error) {
	return LockContext(context.Background(), path)
}

// LockContext is Lock bounded by ctx as well as by LockTimeout.
func LockContext(ctx context.Context, path string) (unlock func(), err error) {
	return LockFile(ctx, path+".lock", filepath.Base(path))
}

// LockFile is LockContext for a lock file that is not a sibling of what it
// guards: a workspace's answers are guarded by a lock outside the workspace,
// where archiving and resets cannot move or delete it. subject names what is
// guarded in the error a learner sees when the lock stays held.
func LockFile(ctx context.Context, lockPath, subject string) (unlock func(), err error) {
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		return nil, fmt.Errorf("create state directory: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, LockTimeout)
	defer cancel()
	lock := flock.New(lockPath)
	locked, err := lock.TryLockContext(ctx, 3*time.Millisecond)
	if err != nil || !locked {
		if errors.Is(err, context.DeadlineExceeded) || (err == nil && !locked) {
			return nil, &HeldError{Subject: subject, LockPath: lockPath}
		}
		return nil, fmt.Errorf("lock %s: %w", lockPath, err)
	}
	return func() { _ = lock.Unlock() }, nil
}

// TryLock takes the lock of path only if no process holds it, without
// waiting. ok is false, with no error, when another process holds it.
func TryLock(path string) (unlock func(), ok bool, err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, false, fmt.Errorf("create state directory: %w", err)
	}
	lock := flock.New(path + ".lock")
	locked, err := lock.TryLock()
	if err != nil {
		return nil, false, fmt.Errorf("lock %s.lock: %w", path, err)
	}
	if !locked {
		return nil, false, nil
	}
	return func() { _ = lock.Unlock() }, true, nil
}

// HeldError reports a lock that another process kept past the timeout.
type HeldError struct {
	Subject  string
	LockPath string
}

func (e *HeldError) Error() string {
	return fmt.Sprintf("%s is being updated by another gymctl process (lock %s is held): wait for it to finish, then run the command again", e.Subject, e.LockPath)
}

// WriteAtomic replaces path with data: readers see the old file or the new
// one, never a partial write. The data is written to a temporary file in the
// same directory, flushed, and renamed over path.
func WriteAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+"-*.tmp")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Chmod(perm)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

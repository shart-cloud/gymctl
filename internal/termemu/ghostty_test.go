//go:build ghostty

package termemu

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestGhosttyStartAndSnapshot(t *testing.T) {
	if !Available() {
		t.Fatal("expected Available() == true under -tags ghostty")
	}
	cwd, _ := os.Getwd()
	term, err := Start(Options{
		Cols:    60,
		Rows:    14,
		Command: "/bin/bash",
		Args:    []string{"--norc", "--noprofile"},
		Env:     []string{"PS1=gym$ "},
		Dir:     cwd,
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer term.Close()

	_, _ = term.WriteInput([]byte("echo GYMCTL_GHOSTTY_OK\n"))
	deadline := time.Now().Add(4 * time.Second)
	var snap Snapshot
	for time.Now().Before(deadline) {
		snap, err = term.Snapshot(30)
		if err == nil && strings.Contains(snap.Text, "GYMCTL_GHOSTTY_OK") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !snap.Active || !strings.Contains(snap.Text, "GYMCTL_GHOSTTY_OK") {
		t.Fatalf("expected GYMCTL_GHOSTTY_OK in snapshot, got %+v", snap)
	}
}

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

	// Generate enough output to create scrollback, then verify ScrollDelta/Top/Bottom.
	_, _ = term.WriteInput([]byte("seq 1 40; printf 'SCROLL_%s\\n' END\n"))
	deadline = time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		snap, err = term.Snapshot(100)
		if err == nil && strings.Contains(snap.Text, "SCROLL_END") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := term.ScrollTop(); err != nil {
		t.Fatalf("ScrollTop: %v", err)
	}
	if !term.IsScrolledUp() {
		t.Fatalf("expected IsScrolledUp() == true after ScrollTop()")
	}
	if err := term.ScrollDelta(5); err != nil {
		t.Fatalf("ScrollDelta: %v", err)
	}
	if err := term.ScrollBottom(); err != nil {
		t.Fatalf("ScrollBottom: %v", err)
	}
	if term.IsScrolledUp() {
		t.Fatalf("expected IsScrolledUp() == false after ScrollBottom()")
	}
}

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

func TestGhosttyAltScreenAndPaste(t *testing.T) {
	term, err := Start(Options{
		Cols:    60,
		Rows:    14,
		Command: "/bin/bash",
		Args:    []string{"--norc", "--noprofile"},
		Env:     []string{"PS1=gym$ "},
		Dir:     t.TempDir(),
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer term.Close()
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(4 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				snap, _ := term.Snapshot(30)
				t.Fatalf("timed out waiting for %s; screen:\n%s", what, snap.Text)
			}
			time.Sleep(25 * time.Millisecond)
		}
	}
	shows := func(text string) func() bool {
		return func() bool {
			snap, err := term.Snapshot(30)
			return err == nil && strings.Contains(snap.Text, text)
		}
	}

	if term.AltScreen() {
		t.Fatal("a shell prompt is not a full-screen program")
	}
	_, _ = term.WriteInput([]byte("printf '\\033[?1049h'\n"))
	waitFor("alternate screen", term.AltScreen)
	_, _ = term.WriteInput([]byte("printf '\\033[?1049l'; echo BACK\n"))
	waitFor("primary screen", func() bool { return !term.AltScreen() && shows("BACK")() })

	// settle waits for a fresh prompt, where readline has set its paste mode.
	settle := func(marker string) {
		t.Helper()
		_, _ = term.WriteInput([]byte("echo " + marker + "\n"))
		waitFor(marker, shows(marker+"\ngym$"))
		time.Sleep(200 * time.Millisecond)
	}

	// With bracketed paste, readline holds the lines until the learner presses Enter.
	_, _ = term.WriteInput([]byte("bind 'set enable-bracketed-paste on'\n"))
	settle("READY")
	if _, err := term.Paste([]byte("echo HELD_$((2+2))\necho ALSO\n")); err != nil {
		t.Fatalf("Paste: %v", err)
	}
	waitFor("pasted text on the prompt", shows("echo ALSO"))
	time.Sleep(200 * time.Millisecond)
	if shows("HELD_4")() {
		t.Fatal("a bracketed paste ran before Enter")
	}
	_, _ = term.WriteInput([]byte("\r"))
	waitFor("pasted lines to run after Enter", shows("HELD_4"))

	// Without it each pasted line runs as it arrives.
	_, _ = term.WriteInput([]byte("bind 'set enable-bracketed-paste off'\n"))
	settle("PLAIN")
	if _, err := term.Paste([]byte("echo RAN_$((1+1))\n")); err != nil {
		t.Fatalf("Paste: %v", err)
	}
	waitFor("plain paste to run", shows("RAN_2"))
}

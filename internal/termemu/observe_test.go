//go:build ghostty

package termemu

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestObservedShell(t *testing.T) {
	dir := t.TempDir()
	events := make(chan Event, 20)
	term, err := Start(Options{Observe: true, Dir: dir, Env: []string{"HOME=" + dir}, OnEvent: func(e Event) {
		if e.Kind == EventCommandEnd {
			events <- e
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	for _, tc := range []struct {
		line, group string
		code        int
	}{
		{"\ncat private-missing-file", "inspect", 1},
		{"grep needle /dev/null", "filter", 1},
		{"awk 'BEGIN{print 1}' | sort", "transform", 0},
		{"false; true", "other", 0},
		{"printf 'private-data'", "other", 0},
	} {
		if _, err := term.WriteInput([]byte(tc.line + "\n")); err != nil {
			t.Fatal(err)
		}
		select {
		case ev := <-events:
			if ev.Group != tc.group || !ev.HasExitCode || ev.ExitCode != tc.code {
				t.Fatalf("wanted %s %d, got %+v", tc.group, tc.code, ev)
			}
		case <-time.After(4 * time.Second):
			t.Fatal("missing completion", tc.group)
		}
	}
	term.Close()
	if _, err := os.Stat(filepath.Join(dir, ".bash_history")); !os.IsNotExist(err) {
		t.Fatal("unexpected history file")
	}
}

func TestReadlineSuggestion(t *testing.T) {
	dir := t.TempDir()
	h, err := NewHooks("orders")
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	term, err := Start(Options{Dir: dir, Observe: true, Hooks: h, Env: []string{"HOME=" + dir}, OnEvent: h.Record})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	wait := func(ready func() bool) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if ready() {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		snap, _ := term.Snapshot(10)
		t.Fatalf("timeout: %+v %+v", snap, h.State())
	}
	send := func(input string) {
		t.Helper()
		if _, err := term.WriteInput([]byte(input)); err != nil {
			t.Fatal(err)
		}
	}
	visible := func(text string) bool {
		snap, _ := term.Snapshot(10)
		return strings.Contains(snap.Text, text)
	}
	wait(func() bool { return visible("[observe]") })
	const proposal = "printf hello > result"
	if err := h.Suggest(h.State().Session, proposal); err != nil {
		t.Fatal(err)
	}
	send("draft\x1b[17~X")
	wait(func() bool { return visible("draftX") })
	if h.State().Pending != proposal {
		t.Fatal("overwrote learner input")
	}
	send("\x15\x1b[17~")
	wait(func() bool { return visible(proposal) && h.State().Pending == "" })
	result := filepath.Join(dir, "result")
	if _, err := os.Stat(result); !os.IsNotExist(err) || len(h.State().Recent) != 0 {
		t.Fatalf("executed before Enter: %+v", h.State())
	}
	send("-edited\r")
	wait(func() bool { return len(h.State().Recent) > 0 })
	data, err := os.ReadFile(result + "-edited")
	if err != nil || string(data) != "hello" || h.State().Recent[0].ExitCode != 0 {
		t.Fatal(err, string(data), h.State())
	}
}

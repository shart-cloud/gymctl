package mcpserver

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"gymctl/internal/instruction"
	"gymctl/internal/termemu"
)

func TestTerminalHooks(t *testing.T) {
	dir := t.TempDir()
	h, err := termemu.NewHooks("audit")
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.AllowDemos(instruction.IsBuiltinSkill)
	snap := func(int) (termemu.Snapshot, error) { return termemu.Snapshot{Active: true, Text: "draft"}, nil }
	bridge, err := termemu.StartHookBridge(dir, snap, h)
	if err != nil {
		t.Fatal(err)
	}
	defer bridge.Close()
	ctx := t.Context()
	state, err := termemu.FetchSnapshot(ctx, dir, 8)
	if err != nil || state.Hooks == nil || state.Hooks.Exercise != "audit" || state.Text != "draft" {
		t.Fatal(state, err)
	}
	id := state.Hooks.Session
	srv := New("test", &fakeBackend{})
	var demonstrated []string
	AddTerminalHooks(srv, func() (string, error) { return dir, nil }, func(_ context.Context, skill string) ([]string, error) {
		demonstrated = append(demonstrated, skill)
		return []string{"repetition csv/" + skill}, nil
	})
	a, b := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(ctx, a, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "test"}, nil)
	s, err := client.Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	call := func(name string, args map[string]any, fail bool) string {
		t.Helper()
		res, err := s.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || res.IsError != fail {
			t.Fatalf("%s: %+v %v", name, res, err)
		}
		return res.Content[0].(*mcp.TextContent).Text
	}
	propose := func(session, line string, fail bool) {
		t.Helper()
		call("gym_terminal_suggest", map[string]any{"session": session, "command": line}, fail)
	}
	demo := func(session, skill string, fail bool) string {
		return call("gym_demo_run", map[string]any{"session": session, "skill": skill}, fail)
	}
	demo("stale", "row-filtering", true)
	demo(id, "unknown", true)
	if len(demonstrated) != 0 {
		t.Fatalf("a refused demo was counted as assistance: %v", demonstrated)
	}
	// A demo that starts is assistance, and the agent is told what it marked.
	if got := demo(id, "row-filtering", false); len(demonstrated) != 1 || demonstrated[0] != "row-filtering" || !strings.Contains(got, "countedAsAssisted") || !strings.Contains(got, "repetition csv/row-filtering") {
		t.Fatalf("demo was not recorded as assistance: %v\n%s", demonstrated, got)
	}
	demo(id, "weighted-totals", true)
	if h.Demo() != "row-filtering" {
		t.Fatal("lost pending demo")
	}
	h.EndDemo()
	demo(id, "weighted-totals", false)
	propose("stale", "pwd", true)
	for _, bad := range []string{" ", "a\nb", "cat\r", "ls\x1b", "a\t", strings.Repeat("x", 513)} {
		propose(id, bad, true)
	}
	propose(id, "head orders.txt", false)
	propose(id, "pwd", true)
	if h.State().Pending != "head orders.txt" {
		t.Fatal(h.State())
	}
	h.Dismiss()
	propose(id, "pwd", false)
	for range 20 {
		h.Record(termemu.Event{Kind: termemu.EventCommandEnd, Group: "inspect", HasExitCode: true, ExitCode: 1})
	}
	got := call("gym_terminal_wait", map[string]any{"session": id, "after": 19}, false)
	if !strings.Contains(got, "20") || strings.Contains(got, "19") || len(h.State().Recent) != 16 {
		t.Fatal(got)
	}
	call("gym_terminal_wait", map[string]any{"session": "stale", "after": 0}, true)
	bridge.Close()
	plain, err := termemu.StartBridge(dir, snap)
	if err != nil {
		t.Fatal(err)
	}
	defer plain.Close()
	demo(id, "row-filtering", true)
	propose(id, "pwd", true)
}

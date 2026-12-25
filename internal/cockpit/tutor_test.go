package cockpit

import (
	"errors"
	"maps"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"gymctl/internal/scenario"
)

func TestShellShortcut(t *testing.T) {
	for _, tt := range []struct {
		name, keys, want string
		open             bool
	}{
		{"tutor", "/tutor\r", "", true},
		{"path", "/tmp/file\r", "/tmp/file\r", false},
		{"longer path", "/tutor/data\r", "/tutor/data\r", false},
		{"argument", "cat /tutor\r", "cat /tutor\r", false},
		{"partial", "/tu\r", "/tu\r", false},
		{"edited", "/tut\x7ftor\r", "", true},
		{"next line", "pwd\r/tutor\r", "pwd\r", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var s ShellShortcut
			var got strings.Builder
			opened := false
			for _, r := range tt.keys {
				raw, open := s.Input([]byte(string(r)))
				got.Write(raw)
				opened = opened || open == "/tutor"
			}
			if got.String() != tt.want || opened != tt.open {
				t.Fatalf("forwarded %q, tutor=%v", got.String(), opened)
			}
		})
	}
}

func TestShellShortcutPassthrough(t *testing.T) {
	var s ShellShortcut
	for _, r := range "/tu" {
		s.Input([]byte(string(r)))
	}
	// A full-screen program took over: the held prefix and the rest of the
	// search reach it, and Enter does not open the tutor.
	got := string(s.Passthrough([]byte("t")))
	for _, key := range []string{"o", "r", "\r"} {
		got += string(s.Passthrough([]byte(key)))
	}
	if got != "/tutor\r" || s.Pending() != "" {
		t.Fatalf("forwarded %q, pending %q", got, s.Pending())
	}
	// Back at a fresh prompt the command works again.
	var command string
	for _, r := range "/tutor\r" {
		_, command = s.Input([]byte(string(r)))
	}
	if command != "/tutor" {
		t.Fatalf("command = %q after leaving the full-screen program", command)
	}
}

func TestShellShortcutPaste(t *testing.T) {
	command := "/answers user=root\necho done"
	if !IsMultilinePaste(command) || IsMultilinePaste("/answers user=root") {
		t.Fatal("only text with control characters bypasses the shortcut")
	}
	var s ShellShortcut
	if _, refused := s.Paste(command, false); !refused {
		t.Fatal("pasted command lines must not reach the shell")
	}
	if held, refused := s.Paste(command, true); refused || len(held) != 0 {
		t.Fatal("a full-screen program receives any paste")
	}
	s.Input([]byte("/"))
	held, refused := s.Paste("tmp\nls", false)
	if refused || string(held) != "/" || s.Pending() != "" {
		t.Fatalf("held %q, refused %v, pending %q", held, refused, s.Pending())
	}
	// The pasted text left the prompt mid-line, so a slash is not a command.
	if raw, _ := s.Input([]byte("/")); string(raw) != "/" {
		t.Fatalf("mid-line slash held back: %q", raw)
	}
	s.Paste("ls\n", false)
	if raw, _ := s.Input([]byte("/")); len(raw) != 0 || s.Pending() != "/" {
		t.Fatal("a paste ending in a line break returns to the start of a line")
	}
}

func TestAnswerEditorKeepsShellEdits(t *testing.T) {
	const key = "account"
	ex := &scenario.Exercise{}
	ex.Spec.Answers = &scenario.AnswerSpec{Fields: []scenario.AnswerField{{Key: key}}}
	disk := map[string]string{key: "old"}
	saves := 0
	editor := NewAnswerEditor(ex, disk, func(values map[string]string) error {
		saves++
		disk = map[string]string{}
		for k, v := range values {
			disk[k] = v
		}
		return nil
	})
	// The learner rewrites the answer file from the shell.
	disk = map[string]string{key: "from-shell"}
	if err := editor.Save(); err != nil || saves != 0 || disk[key] != "from-shell" {
		t.Fatalf("an untouched form rewrote the file: saves=%d disk=%v err=%v", saves, disk, err)
	}
	editor.Reload(disk)
	if editor.answerValues[key] != "from-shell" {
		t.Fatalf("reload kept %q", editor.answerValues[key])
	}
	editor.Paste("!")
	editor.Reload(map[string]string{key: "ignored"})
	if editor.answerValues[key] != "from-shell!" {
		t.Fatalf("reload dropped an unsaved edit: %q", editor.answerValues[key])
	}
	if err := editor.Save(); err != nil || saves != 1 || disk[key] != "from-shell!" {
		t.Fatalf("edit not saved: saves=%d disk=%v err=%v", saves, disk, err)
	}
}

// The form is not the only writer of the answers file. Saving it writes the
// fields the learner edited in the form onto what is on disk at that moment.
func TestAnswerEditorSaveMergesOntoDisk(t *testing.T) {
	ex := &scenario.Exercise{}
	ex.Spec.Answers = &scenario.AnswerSpec{Fields: []scenario.AnswerField{{Key: "a"}, {Key: "b"}, {Key: "c"}}}
	disk := map[string]string{"c": "kept"}
	failNext := false
	editor := NewAnswerEditor(ex, disk, func(values map[string]string) error {
		if failNext {
			return errors.New("disk full")
		}
		disk = map[string]string{}
		for k, v := range values {
			disk[k] = v
		}
		return nil
	})
	editor.SetLoader(func() map[string]string { return disk })

	// The learner edits field A in the form...
	editor.Paste("from-form")
	if !editor.Dirty() {
		t.Fatal("a typed value is an unsaved edit")
	}
	// ...and meanwhile field B is written from the shell, and C is changed.
	disk = map[string]string{"b": "from-shell", "c": "changed-outside"}
	if err := editor.Save(); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"a": "from-form", "b": "from-shell", "c": "changed-outside"}
	if !maps.Equal(disk, want) {
		t.Fatalf("saved answers = %v, want %v", disk, want)
	}
	if !maps.Equal(editor.answerValues, want) || editor.Dirty() {
		t.Fatalf("form after the save = %v dirty=%v", editor.answerValues, editor.Dirty())
	}

	// A reload during an edit shows outside changes and keeps the edit.
	editor.Paste("!")
	editor.Reload(map[string]string{"a": "overwritten", "b": "newer", "c": "changed-outside"})
	if editor.answerValues["a"] != "from-form!" || editor.answerValues["b"] != "newer" {
		t.Fatalf("reload during an edit = %v", editor.answerValues)
	}

	// /answers key=value saves that key and leaves an outside change alone.
	disk["c"] = "tutor"
	if msg := editor.Set("b=typed"); !strings.HasPrefix(msg, "Saved b") {
		t.Fatalf("Set: %s", msg)
	}
	want = map[string]string{"a": "from-form!", "b": "typed", "c": "tutor"}
	if !maps.Equal(disk, want) {
		t.Fatalf("after Set = %v, want %v", disk, want)
	}

	// Clearing a field in the form clears it on disk, and only that field.
	editor.answerCursor = 0
	editor.Key(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	if err := editor.Save(); err != nil {
		t.Fatal(err)
	}
	if disk["a"] != "" || disk["b"] != "typed" || disk["c"] != "tutor" {
		t.Fatalf("after clearing a = %v", disk)
	}

	// A failed save keeps the edit pending and the file untouched.
	failNext = true
	if msg := editor.Set("b=again"); !strings.HasPrefix(msg, "Save failed") {
		t.Fatalf("failed Set: %s", msg)
	}
	if editor.Dirty() || editor.answerValues["b"] != "typed" || disk["b"] != "typed" {
		t.Fatalf("failed Set left %v dirty=%v disk=%v", editor.answerValues, editor.Dirty(), disk)
	}
}

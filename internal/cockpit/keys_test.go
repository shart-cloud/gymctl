package cockpit

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

// The embedded shell dropped every key that carries no text unless it was
// on a short list, so Ctrl+E, Ctrl+P, Alt+B, Shift+Tab and the function keys
// did nothing and an editor such as nano could not be saved or left.
func TestEncodeKeyReachesShellAndEditors(t *testing.T) {
	for _, tc := range []struct {
		name string
		key  tea.KeyPressMsg
		want string
	}{
		{"text", tea.KeyPressMsg{Code: 'a', Text: "a"}, "a"},
		{"enter", tea.KeyPressMsg{Code: tea.KeyEnter}, "\r"},
		{"ctrl+c", tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}, "\x03"},
		{"ctrl+e end of line", tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl}, "\x05"},
		{"ctrl+p previous command", tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl}, "\x10"},
		{"ctrl+x leaves nano", tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl}, "\x18"},
		{"ctrl+o saves in nano", tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl}, "\x0f"},
		{"ctrl+] telnet escape", tea.KeyPressMsg{Code: ']', Mod: tea.ModCtrl}, "\x1d"},
		{"alt+b word back", tea.KeyPressMsg{Code: 'b', Mod: tea.ModAlt}, "\x1bb"},
		{"alt+. last argument", tea.KeyPressMsg{Code: '.', Mod: tea.ModAlt}, "\x1b."},
		{"alt+backspace", tea.KeyPressMsg{Code: tea.KeyBackspace, Mod: tea.ModAlt}, "\x1b\x7f"},
		{"shift+tab", tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}, "\x1b[Z"},
		{"insert", tea.KeyPressMsg{Code: tea.KeyInsert}, "\x1b[2~"},
		{"f1", tea.KeyPressMsg{Code: tea.KeyF1}, "\x1bOP"},
		{"f5", tea.KeyPressMsg{Code: tea.KeyF5}, "\x1b[15~"},
		{"f10 leaves htop", tea.KeyPressMsg{Code: tea.KeyF10}, "\x1b[21~"},
		{"ctrl+right word forward", tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModCtrl}, "\x1b[1;5C"},
		{"alt+left", tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModAlt}, "\x1b[1;3D"},
		{"plain up", tea.KeyPressMsg{Code: tea.KeyUp}, "\x1b[A"},
		{"ctrl+1 has no control byte", tea.KeyPressMsg{Code: '1', Mod: tea.ModCtrl}, ""},
		{"super+a is not the shell's", tea.KeyPressMsg{Code: 'a', Mod: tea.ModSuper}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := string(EncodeKey(tc.key)); got != tc.want {
				t.Fatalf("EncodeKey = %q, want %q", got, tc.want)
			}
		})
	}
}

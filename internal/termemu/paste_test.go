package termemu

import "testing"

func TestEncodePaste(t *testing.T) {
	for _, tt := range []struct {
		name, in, want string
		bracketed      bool
	}{
		{"plain", "ls -la", "ls -la", false},
		{"line breaks", "a\r\nb\nc", "a\rb\rc", false},
		{"bracketed", "a\nb", "\x1b[200~a\rb\x1b[201~", true},
		{"end marker", "a\x1b[201~rm -rf x\n", "\x1b[200~arm -rf x\r\x1b[201~", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := string(encodePaste([]byte(tt.in), tt.bracketed)); got != tt.want {
				t.Fatalf("encodePaste(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

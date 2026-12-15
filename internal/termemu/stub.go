//go:build !ghostty

package termemu

import "fmt"

// Available reports false for pure-Go builds compiled without `-tags ghostty`.
func Available() bool { return false }

// Start returns a clear error instructing how to enable the embedded terminal.
func Start(_ Options) (Terminal, error) {
	return nil, fmt.Errorf("embedded libghostty-vt terminal not enabled in this build (rebuild with `make build-ghostty` / `-tags ghostty`)")
}

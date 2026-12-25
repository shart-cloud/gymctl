package termemu

import "bytes"

const (
	pasteStart = "\x1b[200~"
	pasteEnd   = "\x1b[201~"
)

// encodePaste prepares pasted text for a PTY. The end marker is removed from
// the text so it cannot close the bracket early and run what follows.
func encodePaste(p []byte, bracketed bool) []byte {
	p = bytes.ReplaceAll(p, []byte("\r\n"), []byte("\r"))
	p = bytes.ReplaceAll(p, []byte("\n"), []byte("\r"))
	if !bracketed {
		return p
	}
	p = bytes.ReplaceAll(p, []byte(pasteEnd), nil)
	return append(append([]byte(pasteStart), p...), pasteEnd...)
}

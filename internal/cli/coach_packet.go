package cli

import (
	"fmt"
	"slices"
	"strings"

	"gymctl/internal/scenario"
)

// coachPacketBytes is the most the pinned preview shows (eight rows of
// sixteen) and so the most the coach is given.
const coachPacketBytes = 128

// coachPacketSkills are the skills practised by reading header bytes.
var coachPacketSkills = []string{"hex-decode", "header-ip", "header-tcp", "header-ipv6", "bpf-byte-offsets"}

// wantsCoachPacket reports whether an exercise is about reading raw bytes:
// a hex tag, or a byte-level skill on a field or in its skill list.
func wantsCoachPacket(ex *scenario.Exercise) bool {
	if slices.Contains(ex.Spec.Tags, "hex") || slices.Contains(ex.Spec.Tags, "hex-decode") {
		return true
	}
	for _, id := range exerciseSkillIDs(ex) {
		if slices.Contains(coachPacketSkills, id) {
			return true
		}
	}
	return false
}

type coachPacket struct {
	source string
	data   []byte
}

func (p coachPacket) prompt() string {
	if len(p.data) == 0 {
		return "No packet or hex dump is displayed. The brief and file names do not mean the learner has opened an artifact. Before asking about unseen output, explain how to access it or ask what is visible. Use only self-contained text unless a visual is confirmed."
	}
	n := min(len(p.data), coachPacketBytes)
	var b strings.Builder
	fmt.Fprintf(&b, "The coach deck can show a pinned hex preview of frame 1 (%s, %d bytes total). Small terminals may hide or truncate it. Refer to the HEX panel conditionally and confirm visibility before relying on it. A bundled example may differ from a generated attempt. The panel shows at most the first %d bytes, given here so you can name offsets accurately (offset in hex, then the bytes). Point at offsets and ask what the learner reads there; do not decode a field's value for them.\n", p.source, len(p.data), n)
	for i := 0; i < n; i += 16 {
		fmt.Fprintf(&b, "%04x  % x\n", i, p.data[i:min(n, i+16)])
	}
	return strings.TrimRight(b.String(), "\n")
}

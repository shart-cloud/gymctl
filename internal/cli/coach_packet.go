package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gymctl/internal/hexdrill"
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

// Only use the bundled example before a workspace exists. A generated attempt
// may have different bytes even when the file name is identical.
func loadCoachPacket(entry *scenario.CatalogEntry, workDir string) coachPacket {
	if !wantsCoachPacket(entry.Exercise) {
		return coachPacket{}
	}
	root, source := workDir, "workspace"
	if _, err := os.Stat(workDir); os.IsNotExist(err) {
		root, source = entry.Dir, "bundled example"
	}
	dir := filepath.Join(root, workspaceArtifactsDir)
	files, err := os.ReadDir(dir)
	if err != nil {
		return coachPacket{}
	}
	var path string
	for _, file := range files {
		if !strings.EqualFold(filepath.Ext(file.Name()), ".pcap") {
			continue
		}
		info, err := file.Info()
		if path != "" || err != nil || !info.Mode().IsRegular() || info.Size() > 16<<20 {
			return coachPacket{}
		}
		path = filepath.Join(dir, file.Name())
	}
	if path == "" {
		return coachPacket{}
	}
	frames, err := hexdrill.LoadPCAPFrames(path, 1)
	if err != nil || len(frames[0]) == 0 {
		return coachPacket{}
	}
	return coachPacket{source: source, data: frames[0]}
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

func (p coachPacket) lines(width, height int) []string {
	if len(p.data) == 0 || width < 16 || height < 2 {
		return nil
	}
	cols := 16
	for cols > 2 && cols*3+8 > width {
		cols /= 2
	}
	n := min(len(p.data), cols*min(8, height-1), coachPacketBytes)
	title := fmt.Sprintf("HEX · frame 1 · %s · %d/%d bytes", p.source, n, len(p.data))
	lines := []string{coachCyanStyle.Render(trimPlainText(title, width))}
	for i := 0; i < n; i += cols {
		lines = append(lines, coachAmberStyle.Render(fmt.Sprintf("%04x  ", i))+fmt.Sprintf("% x", p.data[i:min(n, i+cols)]))
	}
	return lines
}

package cli

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bloomfx.dev/bloom"
	"github.com/charmbracelet/x/ansi"

	"gymctl/internal/coachui"
	"gymctl/internal/scenario"
)

func testCoachTUIModel() coachTUIModel {
	focus := &bloom.Focus{}
	m := coachTUIModel{
		deck:      coachui.NewModel(),
		tier:      1,
		title:     "Decode the header fields by hand",
		name:      "gx-ia-decode-fields-001",
		backendID: "claude",
		focus:     focus,
		helpOpen:  true,
	}
	m.ui = bloom.New(bloom.WithFocus(focus))
	return m
}

func TestCoachTUILayoutAndHelpModal(t *testing.T) {
	m := testCoachTUIModel()
	m.width, m.height = 110, 32
	rendered := ansi.Strip(bloom.Render(110, 32, m.layout()))
	for _, want := range []string{"GYMCTL COACH", "/deeper", "enter"} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("coach layout missing %q:\n%s", want, rendered)
		}
	}
	help := ansi.Strip(bloom.Render(100, 32, m.helpNode()))
	for _, want := range []string{"GYMCTL COACH", "STREAM", "COMMANDS", "gym_ui", "close help"} {
		if !strings.Contains(help, want) {
			t.Fatalf("coach help missing %q:\n%s", want, help)
		}
	}
}

func TestCoachPacketPreview(t *testing.T) {
	root := t.TempDir()
	entry := &scenario.CatalogEntry{Dir: root, Exercise: &scenario.Exercise{}}
	entry.Exercise.Spec.Tags = []string{"hex"}
	work := filepath.Join(root, "work")
	write := func(dir string, b byte) {
		dir = filepath.Join(dir, workspaceArtifactsDir)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 40)
		binary.LittleEndian.PutUint32(buf, 0xa1b2c3d4)
		buf[20] = 1
		buf[32] = 2
		buf[36] = 2
		if err := os.WriteFile(filepath.Join(dir, "sample.pcap"), append(buf, b, 0xab), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(root, 0xda)
	m := testCoachTUIModel()
	m.width, m.height = 85, 24
	m.packet = loadCoachPacket(entry, work)
	for _, frame := range []int{0, 4, 8} {
		m.frame = frame
		rendered := ansi.Strip(bloom.Render(85, 24, m.layout()))
		for _, want := range []string{"bundled example", "0000  da ab", "you › ▏"} {
			if !strings.Contains(rendered, want) {
				t.Fatalf("missing %q in %s", want, rendered)
			}
		}
	}
	if err := os.Mkdir(work, 0o755); err != nil {
		t.Fatal(err)
	}
	if p := loadCoachPacket(entry, work); len(p.data) != 0 || !strings.Contains(p.prompt(), "No packet") {
		t.Fatal("unexpected fallback to bundled bytes")
	}
	write(work, 0xbe)
	p := loadCoachPacket(entry, work)
	if p.source != "workspace" || len(p.data) != 2 || p.data[0] != 0xbe {
		t.Fatalf("wrong packet: %v", p)
	}
}

package hexdrill

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestGenerateAllTopicsProduceValidSeamsAndFields(t *testing.T) {
	for _, topic := range AvailableTopics {
		for seed := int64(1); seed <= 6; seed++ {
			ch := Generate(topic, seed)
			if ch == nil || len(ch.Raw) < 40 {
				t.Fatalf("topic=%s seed=%d produced invalid frame", topic, seed)
			}
			if len(ch.Layers) < 3 {
				t.Fatalf("topic=%s seed=%d expected >=3 layers, got %d", topic, seed, len(ch.Layers))
			}
			if len(ch.TrueSeams) != len(ch.Layers)-1 {
				t.Fatalf("topic=%s seed=%d expected %d seams, got %v", topic, seed, len(ch.Layers)-1, ch.TrueSeams)
			}
			// Verify contiguous non-overlapping layers spanning the entire frame.
			cur := 0
			for i, l := range ch.Layers {
				if l.Start != cur {
					t.Fatalf("topic=%s seed=%d layer %d (%s) starts at %d, want %d", topic, seed, i, l.Name, l.Start, cur)
				}
				if l.End <= l.Start {
					t.Fatalf("topic=%s seed=%d layer %d has empty range [%d,%d)", topic, seed, i, l.Start, l.End)
				}
				cur = l.End
			}
			if cur != len(ch.Raw) {
				t.Fatalf("topic=%s seed=%d layers end at %d, frame len %d", topic, seed, cur, len(ch.Raw))
			}
			if len(ch.Fields) == 0 {
				t.Fatalf("topic=%s seed=%d expected >=1 field challenge", topic, seed)
			}
			for _, f := range ch.Fields {
				if !CheckFieldAnswer(f, f.Expected[0]) {
					t.Fatalf("expected canonical answer %q to pass for %q", f.Expected[0], f.Prompt)
				}
			}
		}
	}
}

func TestLoadPCAPFramesAndDissect(t *testing.T) {
	ch := Generate("ipv6", 1)
	dir := t.TempDir()
	pcapPath := filepath.Join(dir, "sample.pcap")

	// Write minimal valid little-endian libpcap header + 1 packet record.
	var buf []byte
	hdr := make([]byte, 24)
	binary.LittleEndian.PutUint32(hdr[0:4], 0xa1b2c3d4)
	binary.LittleEndian.PutUint16(hdr[4:6], 2)
	binary.LittleEndian.PutUint16(hdr[6:8], 4)
	binary.LittleEndian.PutUint32(hdr[16:20], 65535)
	binary.LittleEndian.PutUint32(hdr[20:24], 1) // Ethernet
	buf = append(buf, hdr...)

	rec := make([]byte, 16)
	binary.LittleEndian.PutUint32(rec[8:12], uint32(len(ch.Raw)))
	binary.LittleEndian.PutUint32(rec[12:16], uint32(len(ch.Raw)))
	buf = append(buf, rec...)
	buf = append(buf, ch.Raw...)

	if err := os.WriteFile(pcapPath, buf, 0o644); err != nil {
		t.Fatal(err)
	}

	frames, err := LoadPCAPFrames(pcapPath, 10)
	if err != nil {
		t.Fatalf("LoadPCAPFrames failed: %v", err)
	}
	if len(frames) != 1 {
		t.Fatalf("expected 1 frame, got %d", len(frames))
	}
	dissected := DissectEthernetFrame(frames[0], "PCAP #1", 1)
	if len(dissected.TrueSeams) != len(ch.TrueSeams) {
		t.Fatalf("dissected seams %v != generated seams %v", dissected.TrueSeams, ch.TrueSeams)
	}
}

func TestModelSeamPlacementAndGrading(t *testing.T) {
	var recordedPass *bool
	m := NewModel(Config{
		Topic:       "ipv6",
		InitialSeed: 1,
		OnResult: func(ch *PacketChallenge, passed bool, stage string, elapsedSec int64, failed []string) {
			if stage == "seams" {
				p := passed
				recordedPass = &p
			}
		},
	})

	// Place every true seam via cursor + 's', then press 'c' to grade.
	for _, seam := range m.challenge.TrueSeams {
		m.cursor = seam
		next, _ := m.Update(tea.KeyPressMsg{Code: 's', Text: "s"})
		m = next.(Model)
	}
	next, _ := m.Update(tea.KeyPressMsg{Code: 'c', Text: "c"})
	m = next.(Model)

	if !m.graded || !m.lastGrade.Passed {
		t.Fatalf("expected exact seam grade PASS, got %+v", m.lastGrade)
	}
	if recordedPass == nil || !*recordedPass {
		t.Fatalf("expected OnResult callback with passed=true")
	}
	view := m.View()
	if view.Content == "" {
		t.Fatalf("expected non-empty rendered View")
	}
}

package termemu

import (
	"context"
	"testing"
)

func TestBridgeSnapshotRoundTrip(t *testing.T) {
	gymDir := t.TempDir()

	// Before bridge starts, FetchSnapshot returns Active=false cleanly.
	snap, err := FetchSnapshot(context.Background(), gymDir, 50)
	if err != nil || snap.Active {
		t.Fatalf("expected inactive snapshot before bridge start, got %+v err=%v", snap, err)
	}

	bridge, err := StartBridge(gymDir, func(maxLines int) (Snapshot, error) {
		return Snapshot{
			Active:      true,
			Text:        "$ tshark -r $PCAP -Y http\n(0 packets)",
			PWD:         "/tmp/drill",
			PromptCount: 2,
			Cols:        90,
			Rows:        28,
		}, nil
	})
	if err != nil {
		t.Fatalf("StartBridge: %v", err)
	}
	defer bridge.Close()

	snap, err = FetchSnapshot(context.Background(), gymDir, 80)
	if err != nil {
		t.Fatalf("FetchSnapshot: %v", err)
	}
	if !snap.Active || snap.PWD != "/tmp/drill" || snap.PromptCount != 2 {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
}

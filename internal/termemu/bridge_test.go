package termemu

import (
	"context"
	"testing"
	"time"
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

func TestHookWait(t *testing.T) {
	h, err := NewHooks("test")
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	id := h.State().Session
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	go func() {
		h.Record(Event{Kind: EventCommandEnd, HasExitCode: true, Group: "filter", ExitCode: 1})
	}()
	got, err := h.wait(ctx, id, 0)
	if err != nil || len(got) != 1 || got[0].ExitCode != 1 {
		t.Fatal(got, err)
	}
	cancel()
	got, err = h.wait(ctx, id, 1)
	if err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
}

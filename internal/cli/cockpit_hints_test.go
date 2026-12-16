package cli

import "testing"

func TestCockpitHintConfirmation(t *testing.T) {
	newPracticeHarness(t)
	b := liveMCPBackend{}
	const name = "practice-alpha"
	preview, err := b.HintLadder(t.Context(), name, false)
	if err != nil || preview.HintsUsed != 0 || len(preview.UnlockedHints) != 0 {
		t.Fatalf("preview: %+v, %v", preview, err)
	}
	stale := *preview
	stale.NextHintCost++
	if _, err := b.hintLadder(t.Context(), name, true, &stale); err == nil {
		t.Fatal("accepted a different point cost")
	}
	after, err := b.hintLadder(t.Context(), name, true, preview)
	if err != nil || after.HintsUsed != 1 || len(after.UnlockedHints) != 1 {
		t.Fatalf("unlock: %+v, %v", after, err)
	}
	reopened, err := b.HintLadder(t.Context(), name, false)
	if err != nil || reopened.HintsUsed != 1 || reopened.UnlockedHints[0] != "hint" {
		t.Fatalf("reopen: %+v, %v", reopened, err)
	}
}

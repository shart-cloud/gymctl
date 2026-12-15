package agent

import (
	"strings"
	"testing"
)

func TestWithCoachInstructions(t *testing.T) {
	base := "BASE RULES"
	if got := WithCoachInstructions(base, "  "); got != base {
		t.Fatalf("empty instructions changed prompt: %q", got)
	}
	got := WithCoachInstructions(base, "Be terse.")
	if !strings.HasPrefix(got, base) || !strings.HasSuffix(got, "Be terse.") || !strings.Contains(got, "never override") {
		t.Fatalf("unexpected composition: %q", got)
	}
}

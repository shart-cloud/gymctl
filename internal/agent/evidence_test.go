package agent

import (
	"strings"
	"testing"
	"time"
)

func TestFormatAttemptEvidence(t *testing.T) {
	tests := []struct {
		name    string
		ev      *AttemptEvidence
		want    []string
		notWant []string
	}{
		{name: "nil", ev: nil},
		{name: "no attempts", ev: &AttemptEvidence{Exercise: "ex", Window: 5}, want: []string{"No recorded attempts yet"}},
		{
			name: "summary",
			ev: &AttemptEvidence{
				Exercise: "ex", Window: 5, Attempts: 3, Passes: 2, ColdSolves: 1,
				LastPassed: true, LastDurationSeconds: 372, LastChecksPassed: 4, LastChecksTotal: 4,
				LastAttemptAt:      time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC),
				FastestPassSeconds: 250, HintsUsed: 3, MaxCoachTier: 2,
			},
			want:    []string{"Attempts considered: 3", "passed 2", "cold solves 1", "passed in 6m12s", "checks 4/4", "2026-12-01", "Fastest pass: 4m10s", "3 hints", "L2", "never to reveal answers"},
			notWant: []string{"seed", "answer:"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FormatAttemptEvidence(tt.ev)
			if tt.ev == nil {
				if got != "" || WithAttemptEvidence("prompt", nil) != "prompt" {
					t.Fatalf("nil evidence must leave prompt unchanged, got %q", got)
				}
				return
			}
			for _, w := range tt.want {
				if !strings.Contains(got, w) {
					t.Errorf("missing %q in:\n%s", w, got)
				}
			}
			for _, w := range tt.notWant {
				if strings.Contains(strings.ToLower(got), w) {
					t.Errorf("unexpected %q in:\n%s", w, got)
				}
			}
			if p := WithAttemptEvidence("Q", tt.ev); !strings.HasPrefix(p, "Q\n\n") {
				t.Errorf("evidence must follow the prompt, got %q", p)
			}
		})
	}
}

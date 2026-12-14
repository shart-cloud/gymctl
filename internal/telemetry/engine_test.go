package telemetry

import (
	"testing"
)

func TestBuildProfileSeparatesStrongAndWeakTopics(t *testing.T) {
	events := []Event{
		// Strong on stimulus-response / icmp
		{Kind: EventCheckPass, Exercise: "gx-ia-stimulus-response-001", Track: "gx-ia", Objective: "6.1", Tags: []string{"gx-ia", "stimulus-response", "icmp"}},
		{Kind: EventQuizPass, Exercise: "gx-ia-stimulus-response-001", Track: "gx-ia", Objective: "6.1", Tags: []string{"stimulus-response", "icmp"}},

		// Weak on tls / decryption (failed checks + coach question + hint)
		{Kind: EventCheckFail, Exercise: "gx-ia-tls-decrypt-001", Track: "gx-ia", Objective: "1.1", Tags: []string{"gx-ia", "tls", "decryption"}, FailedChecks: []string{"portal_password", "bearer_token"}},
		{Kind: EventHintUsed, Exercise: "gx-ia-tls-decrypt-001", Track: "gx-ia", Objective: "1.1", Tags: []string{"tls", "decryption"}, Tier: 1},
		{Kind: EventCoachUsed, Exercise: "gx-ia-tls-decrypt-001", Track: "gx-ia", Objective: "1.1", Tags: []string{"tls", "decryption"}, Note: "why is my tshark http filter empty?"},
		{Kind: EventQuizFail, Exercise: "gx-ia-tls-decrypt-001", Track: "gx-ia", Objective: "1.1", Tags: []string{"tls", "decryption"}},
	}

	prof := BuildProfile(events, "gx-ia")
	if prof.TotalEvents != len(events) {
		t.Fatalf("expected %d events, got %d", len(events), prof.TotalEvents)
	}

	foundStrong := false
	for _, s := range prof.StrongTopics {
		if s.Topic == "stimulus-response" {
			foundStrong = true
		}
	}
	if !foundStrong {
		t.Fatalf("expected stimulus-response in StrongTopics, got %+v", prof.StrongTopics)
	}

	foundWeak := false
	for _, w := range prof.WeakTopics {
		if w.Topic == "tls" && len(w.FailedChecks) > 0 && len(w.CoachQuestions) == 1 {
			foundWeak = true
		}
	}
	if !foundWeak {
		t.Fatalf("expected tls in WeakTopics with failed checks and coach question, got %+v", prof.WeakTopics)
	}
}

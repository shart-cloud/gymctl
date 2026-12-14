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

func TestSeedBaselineIdempotentAndBlendsWithPractice(t *testing.T) {
	dir := t.TempDir()
	entries := []BaselineEntry{
		{Topic: "ipv6", Tags: []string{"ipv6"}, Rating: 1, MaxRating: 5},
		{Topic: "silk", Tags: []string{"silk"}, Rating: 2, MaxRating: 5},
		{Topic: "tcpdump", Tags: []string{"tcpdump"}, Rating: 5, MaxRating: 5},
	}
	if err := SeedBaseline(dir, "gx-ia", "gcia-2026", entries); err != nil {
		t.Fatalf("SeedBaseline failed: %v", err)
	}
	// Re-seeding with the same source must replace cleanly without duplicating.
	if err := SeedBaseline(dir, "gx-ia", "gcia-2026", entries); err != nil {
		t.Fatalf("re-seed failed: %v", err)
	}
	f, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Events) != 3 {
		t.Fatalf("expected 3 idempotent baseline events, got %d", len(f.Events))
	}

	prof := BuildProfile(f.Events, "gx-ia")
	if len(prof.WeakTopics) != 2 {
		t.Fatalf("expected 2 weak baseline topics (ipv6, silk), got %+v", prof.WeakTopics)
	}
	if len(prof.StrongTopics) != 1 || prof.StrongTopics[0].Topic != "tcpdump" {
		t.Fatalf("expected tcpdump in strong topics, got %+v", prof.StrongTopics)
	}

	// Recording a slow pass on wireshark must appear in SlowTopics.
	if err := Record(dir, Event{
		Kind:            EventCheckPass,
		Track:           "gx-ia",
		Tags:            []string{"wireshark"},
		DurationSeconds: 900,
		TargetSeconds:   576,
	}); err != nil {
		t.Fatal(err)
	}
	f, _ = Load(dir)
	prof = BuildProfile(f.Events, "gx-ia")
	if len(prof.SlowTopics) != 1 || prof.SlowTopics[0].Topic != "wireshark" {
		t.Fatalf("expected wireshark in SlowTopics, got %+v", prof.SlowTopics)
	}

	removed, err := ClearBaseline(dir, "gx-ia", "gcia-2026")
	if err != nil {
		t.Fatal(err)
	}
	if removed != 3 {
		t.Fatalf("expected 3 removed baseline events, got %d", removed)
	}
}

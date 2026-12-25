package exam

import (
	"strings"
	"testing"
	"time"
)

func TestExamSessionLifecycleAndStrictGuardrail(t *testing.T) {
	gymDir := t.TempDir()
	now := time.Now().UTC()

	s := &Session{
		ID:                  "gx-ia-test-1",
		ExamID:              "gx-ia",
		ExamName:            "GIAC Experienced Intrusion Analyst",
		Mode:                ModeStrict,
		Backend:             "local",
		DurationMinutes:     60,
		PassingScorePercent: 71,
		Seed:                42,
		Status:              StatusActive,
		StartedAt:           now.Format(time.RFC3339),
		DeadlineAt:          now.Add(60 * time.Minute).Format(time.RFC3339),
		LastFocusAt:         now.Add(-2 * time.Minute).Format(time.RFC3339),
		CurrentIndex:        0,
		Questions: []QuestionState{
			{Index: 1, Exercise: "gx-ia-tls-decrypt-001", Domain: "Advanced Analysis Techniques", Seed: 1001, ChecksPassed: 6, ChecksTotal: 6, Passed: true},
			{Index: 2, Exercise: "gx-ia-stimulus-response-001", Domain: "Network Traffic Analysis", Seed: 1002, Flagged: true, ChecksPassed: 4, ChecksTotal: 7, Passed: false},
		},
	}

	if err := SaveSession(gymDir, s); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	if err := SetActiveSession(gymDir, s.ID); err != nil {
		t.Fatalf("SetActiveSession: %v", err)
	}

	active, locked := IsStrictExamActive(gymDir)
	if !locked || active == nil || active.ID != s.ID {
		t.Fatalf("expected strict exam lock active, got locked=%v", locked)
	}

	s.AccrueCurrentTime(now)
	if s.Questions[0].ActiveSeconds < 110 {
		t.Fatalf("expected accrued time >=110s, got %d", s.Questions[0].ActiveSeconds)
	}

	s.Status = StatusSubmitted
	s.SubmittedAt = now.Format(time.RFC3339)
	s.TotalScorePercent = 50
	s.Passed = false
	if err := SaveSession(gymDir, s); err != nil {
		t.Fatalf("SaveSession submitted: %v", err)
	}
	if err := ClearActiveSession(gymDir); err != nil {
		t.Fatalf("ClearActiveSession: %v", err)
	}

	if _, locked := IsStrictExamActive(gymDir); locked {
		t.Fatalf("strict exam lock should be cleared after submit")
	}

	report := s.RenderScorecard()
	for _, want := range []string{"# Exam Scorecard", "FAIL", "gx-ia-tls-decrypt-001", "Advanced Analysis Techniques", "★"} {
		if !strings.Contains(report, want) {
			t.Fatalf("scorecard missing %q:\n%s", want, report)
		}
	}
}

func TestPaceSecondsAt(t *testing.T) {
	s := &Session{DurationMinutes: 240, Questions: []QuestionState{
		{Exercise: "a", PaceSeconds: 400, EstimatedMinutes: 10},
		{Exercise: "b", EstimatedMinutes: 30},
	}}
	if got := s.PaceSecondsAt(0); got != 400 {
		t.Fatalf("recorded pace = %d, want 400", got)
	}
	// A session saved before pace shares were recorded splits the clock evenly.
	if got := s.PaceSecondsAt(1); got != 7200 {
		t.Fatalf("fallback pace = %d, want an even split of 7200", got)
	}
	if got, ok := s.PaceSecondsFor("a"); !ok || got != 400 {
		t.Fatalf("PaceSecondsFor(a) = %d, %t", got, ok)
	}
	if _, ok := s.PaceSecondsFor("missing"); ok {
		t.Fatal("PaceSecondsFor found a question that is not in the session")
	}
	if got := s.PaceSecondsAt(5); got != 0 {
		t.Fatalf("out-of-range pace = %d, want 0", got)
	}
}

func TestScorecardMarksUnopenedQuestionsAndShortfall(t *testing.T) {
	s := &Session{
		ID: "gx-ia-1", ExamName: "Sample", DurationMinutes: 20, PassingScorePercent: 71, TargetChallenges: 25,
		Questions: []QuestionState{
			{Index: 1, Exercise: "opened", Domain: "D", Visited: true, Passed: true, ChecksPassed: 2, ChecksTotal: 2, PaceSeconds: 700},
			{Index: 2, Exercise: "skipped", Domain: "D", PaceSeconds: 500},
		},
	}
	card := s.RenderScorecard()
	for _, want := range []string{
		"**Questions:** 2 of 25 target | **Never opened (scored zero):** 1",
		"| 1 | PASS | 2/2 | 0s | 11m40s |",
		"| 2 | NOT OPENED | — | 0s | 8m20s |",
	} {
		if !strings.Contains(card, want) {
			t.Errorf("scorecard is missing %q:\n%s", want, card)
		}
	}
}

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

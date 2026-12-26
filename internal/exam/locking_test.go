package exam

import (
	"errors"
	"strings"
	"sync"
	"testing"
)

func activeSession(id string) *Session {
	return &Session{ID: id, Status: StatusActive, Mode: ModePractice, Questions: []QuestionState{{Index: 1, Exercise: "a"}, {Index: 2, Exercise: "b"}}}
}

func TestUpdateSessionLosesNoChange(t *testing.T) {
	gymDir := t.TempDir()
	if err := SaveSession(gymDir, activeSession("s1")); err != nil {
		t.Fatal(err)
	}
	const workers, rounds = 8, 20
	var wg sync.WaitGroup
	errs := make(chan error, workers*rounds)
	for range workers {
		wg.Go(func() {
			for range rounds {
				if _, err := UpdateSession(gymDir, "s1", func(s *Session) error {
					s.Questions[0].ActiveSeconds++
					return nil
				}); err != nil {
					errs <- err
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	s, err := LoadSession(gymDir, "s1")
	if err != nil || s.Questions[0].ActiveSeconds != workers*rounds {
		t.Fatalf("%d of %d updates survived: %v", s.Questions[0].ActiveSeconds, workers*rounds, err)
	}
	if _, err := UpdateSession(gymDir, "s1", func(*Session) error { return errors.New("no") }); err == nil {
		t.Fatal("a failed update reported success")
	}
}

func TestSaveSessionKeepsWhatEndedTheExam(t *testing.T) {
	gymDir := t.TempDir()
	stale := activeSession("s1")
	if err := SaveSession(gymDir, stale); err != nil {
		t.Fatal(err)
	}
	// Another process claims the session for submission: a save of an older
	// copy keeps the claim.
	if _, err := UpdateSession(gymDir, "s1", func(s *Session) error {
		s.Submitting = &SubmitClaim{Token: "t", PID: 1, StartedAt: "now"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	stale.Questions[0].Flagged = true
	if err := SaveSession(gymDir, stale); err != nil {
		t.Fatal(err)
	}
	if s, err := LoadSession(gymDir, "s1"); err != nil || s.Submitting == nil || s.Submitting.Token != "t" || !s.Questions[0].Flagged {
		t.Fatalf("claim lost by a stale save: %+v %v", s, err)
	}
	for _, ended := range []string{StatusSubmitted, StatusAborted} {
		if _, err := UpdateSession(gymDir, "s1", func(s *Session) error {
			s.Status, s.Submitting = ended, nil
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		copyOfActive := activeSession("s1")
		if err := SaveSession(gymDir, copyOfActive); err == nil || !strings.Contains(err.Error(), "already "+ended) {
			t.Fatalf("an active copy replaced a session that was %s: %v", ended, err)
		}
		if s, err := LoadSession(gymDir, "s1"); err != nil || s.Status != ended {
			t.Fatalf("session after the refused save: %+v %v", s, err)
		}
	}
}

func TestOperationLock(t *testing.T) {
	gymDir := t.TempDir()
	if err := SaveSession(gymDir, activeSession("s1")); err != nil {
		t.Fatal(err)
	}
	end, err := BeginOperation(t.Context(), gymDir, "s1")
	if err != nil {
		t.Fatal(err)
	}
	s, err := UpdateSession(gymDir, "s1", func(s *Session) error {
		s.Submitting = &SubmitClaim{Token: "t", PID: 42, StartedAt: "2026-12-26T10:00:00Z"}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if claim := SubmissionInProgress(gymDir, s); claim == nil || claim.PID != 42 {
		t.Fatalf("live submission not reported: %+v", claim)
	}
	_, err = BeginOperation(t.Context(), gymDir, "s1")
	var submitting *SubmittingError
	if !errors.As(err, &submitting) {
		t.Fatalf("second operation during a submission: %v", err)
	}
	for _, want := range []string{"s1", "another gymctl process", "pid 42", "run the command again"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
	// The submitter is gone without committing: its claim is stale, and the
	// next operation removes it.
	end()
	if claim := SubmissionInProgress(gymDir, s); claim != nil {
		t.Fatalf("claim of a finished process still counts: %+v", claim)
	}
	end, err = BeginOperation(t.Context(), gymDir, "s1")
	if err != nil {
		t.Fatal(err)
	}
	defer end()
	if s, err := LoadSession(gymDir, "s1"); err != nil || s.Submitting != nil {
		t.Fatalf("stale claim kept: %+v %v", s, err)
	}
}

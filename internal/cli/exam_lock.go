package cli

import (
	"context"
	"errors"
	"fmt"
	"time"

	internalexam "gymctl/internal/exam"
)

// A strict exam measures what the learner can do alone, so while one is
// active nothing may teach, hint, quiz or show a verdict. Every command and
// MCP tool asks the helpers in this file; none decides for itself.

// strictExamLock returns the refusal for a feature that a strict exam locks,
// or nil when no strict exam is active. feature completes "... — <feature>
// locked ...", for example "hints are" or "coaching is".
func strictExamLock(feature string) error {
	gymDir, err := resolveGymDir()
	if err != nil {
		return nil
	}
	return strictExamLockAt(gymDir, feature, nowUTC())
}

func strictExamLockAt(gymDir, feature string, now time.Time) error {
	active, locked := internalexam.IsStrictExamActive(gymDir)
	if !locked {
		return nil
	}
	return errStrictExamLocked{fmt.Sprintf("strict exam %s is active (%s remaining) — %s locked until the exam ends: finish it with `gymctl exam submit` or cancel it with `gymctl exam abort`",
		active.ID, active.Remaining(now), feature)}
}

// errStrictExamLocked is the refusal of a feature that a strict exam locks.
// It is a rule, not a failure: an interactive surface shows the message as
// it is, without an error prefix or error colours.
type errStrictExamLocked struct{ message string }

func (e errStrictExamLocked) Error() string { return e.message }

// examRefusal returns the message of err when it is a strict exam's refusal
// or its "graded at submission" note, neither of which is a failure.
func examRefusal(err error) (string, bool) {
	var locked errStrictExamLocked
	if errors.As(err, &locked) {
		return locked.message, true
	}
	var deferred errExamGradedAtSubmit
	if errors.As(err, &deferred) {
		return deferred.note, true
	}
	return "", false
}

// errExamGradedAtSubmit carries the note shown in place of a verdict.
type errExamGradedAtSubmit struct{ note string }

func (e errExamGradedAtSubmit) Error() string { return e.note }

// strictExamCheck decides what a check of the named exercise may do while a
// strict exam is active. It returns a note, and no error, for a question of
// that exam: the work is saved and graded at submission, and no verdict of
// any kind is shown before then. Any other exercise is refused. Outside a
// strict exam it returns "", nil and the check runs as usual.
func strictExamCheck(exercise string) (string, error) {
	gymDir, err := resolveGymDir()
	if err != nil {
		return "", nil
	}
	if err := examSubmissionGuard(exercise); err != nil {
		return "", err
	}
	active, locked := internalexam.IsStrictExamActive(gymDir)
	if !locked {
		return "", nil
	}
	for _, q := range active.Questions {
		if q.Exercise == exercise {
			return fmt.Sprintf("Saved; graded when the exam is submitted. %s is question %d of strict exam %s, so no result is shown until `gymctl exam submit`.",
				exercise, q.Index, active.ID), nil
		}
	}
	return "", strictExamLockAt(gymDir, "checking exercises outside the exam is", nowUTC())
}

// activeExamQuestionState returns the named exercise's question in the active
// exam, strict or practice.
func activeExamQuestionState(exercise string) (internalexam.QuestionState, bool) {
	gymDir, err := resolveGymDir()
	if err != nil {
		return internalexam.QuestionState{}, false
	}
	active, err := internalexam.LoadActiveSession(gymDir)
	if err != nil || active == nil {
		return internalexam.QuestionState{}, false
	}
	for _, q := range active.Questions {
		if q.Exercise == exercise {
			return q, true
		}
	}
	return internalexam.QuestionState{}, false
}

// strictExamVerdictGate is strictExamCheck for callers that can only fail:
// the note of an exam question comes back as an errExamGradedAtSubmit.
func strictExamVerdictGate(exercise string) error {
	note, err := strictExamCheck(exercise)
	if err != nil {
		return err
	}
	if note != "" {
		return errExamGradedAtSubmit{note: note}
	}
	return nil
}

// StrictExamLock is the MCP server's gate: it refuses every tool that is not
// on the server's strict-exam allow-list.
func (liveMCPBackend) StrictExamLock(_ context.Context, tool string) error {
	return strictExamLock("the " + tool + " tool is")
}

// examSubmissionGuard refuses a check or a saved answer for a question of an
// exam that another gymctl process is submitting at this moment. The graders
// are reading that workspace: a change now might or might not be graded, and
// a check would count against an attempt that is being recorded. It returns
// nil for any other exercise and when no submission is running.
func examSubmissionGuard(exercise string) error {
	gymDir, err := resolveGymDir()
	if err != nil {
		return nil
	}
	active, err := internalexam.LoadActiveSession(gymDir)
	if err != nil || active == nil || active.Submitting == nil {
		return nil
	}
	for _, q := range active.Questions {
		if q.Exercise != exercise {
			continue
		}
		if claim := internalexam.SubmissionInProgress(gymDir, active); claim != nil {
			return &internalexam.SubmittingError{SessionID: active.ID, Claim: *claim}
		}
	}
	return nil
}

package cli

import (
	"errors"
	"strings"
	"testing"

	"gymctl/internal/coachui"
)

// A strict exam that begins while the coach deck is open: its check saves
// without a verdict and its chat says the coach is locked. Neither is shown
// as an error.
func TestCoachDeckShowsExamRefusalsPlainly(t *testing.T) {
	m := coachTUIModel{deck: coachui.NewModel()}
	note := "Saved; graded when the exam is submitted. tutor-frag-001 is question 1 of strict exam zz-exam-1."
	next, _ := m.updateModel(coachTUICheckMsg{err: errExamGradedAtSubmit{note: note}})
	m = next.(coachTUIModel)
	if m.status != note || strings.Contains(m.status, "error") || strings.Contains(m.status, "passing") {
		t.Fatalf("check status = %q", m.status)
	}
	lock := errStrictExamLocked{"strict exam zz-exam-1 is active (1h remaining) — coaching is " + strictLockSuffix}
	m.deck.StartTurn("why")
	next, _ = m.updateModel(coachTUIReplyMsg{err: lock})
	m = next.(coachTUIModel)
	if m.status != lock.message || strings.Contains(m.status, "coach error") {
		t.Fatalf("coach status = %q", m.status)
	}
	if turn := m.deck.Turns[len(m.deck.Turns)-1]; turn.Err != "" || len(turn.Notices) == 0 {
		t.Fatalf("the refusal is a failed turn: %+v", turn)
	}
	// Anything else is still an error.
	next, _ = m.updateModel(coachTUICheckMsg{err: errors.New("no such exercise")})
	if got := next.(coachTUIModel).status; got != "check error: no such exercise" {
		t.Fatalf("status = %q", got)
	}
}

package cockpit

import (
	"errors"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// LockedError is what a Config callback returns for something a strict exam
// locks. It is a rule of the exam, not a failure, so the cockpit shows the
// message as it is: no error prefix and no failure colours.
type LockedError struct{ Message string }

func (e LockedError) Error() string { return e.Message }

// lockedMessage returns the message of a strict-exam refusal, or "" when err
// is anything else.
func lockedMessage(err error) string {
	var locked LockedError
	if errors.As(err, &locked) {
		return sentence(locked.Message)
	}
	return ""
}

// examLock asks whether a strict exam locks a feature at this moment and
// returns the message to show, or "". feature completes "<feature> locked
// until the exam ends", for example "hints are". The answer is asked every
// time, because an exam can start or end in the embedded shell while the
// cockpit is open.
func (m *Model) examLock(feature string) string {
	if m.cfg.ExamLock == nil {
		if m.cfg.StrictLocked {
			return "A strict exam is active — " + feature + " locked until the exam ends."
		}
		return ""
	}
	err := m.cfg.ExamLock(feature)
	m.cfg.StrictLocked = err != nil
	if err == nil {
		return ""
	}
	return sentence(err.Error())
}

// lockedPanel is how a panel shows a feature the exam locks.
func lockedPanel(message string, width int) string {
	return amber.Render("LOCKED") + "\n\n" + ansi.Wrap(message, width, "")
}

// sentence starts s with a capital letter.
func sentence(s string) string {
	r, size := utf8.DecodeRuneInString(s)
	if size == 0 || unicode.IsUpper(r) {
		return s
	}
	return string(unicode.ToUpper(r)) + s[size:]
}

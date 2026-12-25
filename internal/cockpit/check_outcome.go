package cockpit

import (
	"fmt"

	"gymctl/internal/mcpserver"
)

// checkOutcomeKind is how one check result reads to the learner.
type checkOutcomeKind int

const (
	checkFailed checkOutcomeKind = iota
	checkPassed
	// checkUngraded: the answer's grader could not run. That is a problem
	// with the exercise or its tools, not a wrong answer.
	checkUngraded
)

// describeCheck says how the check panel shows one result, the way
// `gymctl check` and `gymctl grade` print it: a grader that could not run is
// a harness problem, never a plain failure, and a check that failed for a
// reason an earlier check already gave only points at that check, so one
// unmet precondition is explained once.
func describeCheck(c mcpserver.SafeCheckOutcome) (checkOutcomeKind, string) {
	switch {
	case c.Ungraded:
		return checkUngraded, c.Message
	case c.Passed:
		return checkPassed, c.Message
	case c.BlockedBy != "":
		return checkFailed, fmt.Sprintf("blocked by the same problem as %q", c.BlockedBy)
	}
	return checkFailed, c.Message
}

// onlyUngraded reports whether nothing in the summary failed except graders
// that could not run. Such a check says nothing about the learner's work.
func onlyUngraded(sum *mcpserver.CheckSummary) bool {
	if sum == nil || sum.AllPassed {
		return false
	}
	if sum.CouldNotGrade {
		return true
	}
	ungraded := false
	for _, c := range sum.Checks {
		switch kind, _ := describeCheck(c); kind {
		case checkFailed:
			return false
		case checkUngraded:
			ungraded = true
		}
	}
	return ungraded
}

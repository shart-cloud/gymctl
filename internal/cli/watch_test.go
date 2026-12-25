package cli

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"gymctl/internal/checks"
	"gymctl/internal/scenario"
)

// The watch view reports a blocked check and an ungradable answer the way
// `gymctl check` does: one reason is given once, and a grader that could not
// run is a harness problem, not a failure.
func TestWatchFrameMatchesCheckOutput(t *testing.T) {
	entry := &scenario.CatalogEntry{Exercise: &scenario.Exercise{}}
	entry.Exercise.Metadata.Title = "Watch me"
	const reason = "artifacts/capture.pcap is missing"
	blocked := checks.Report{
		Results: []checks.Result{
			{Name: "capture_present", Message: reason},
			{Name: "syn_count", Message: reason, BlockedBy: "capture_present"},
			{Name: "ports", Message: reason, BlockedBy: "capture_present"},
		},
		FailedNames: []string{"capture_present", "syn_count", "ports"},
	}
	for _, verbose := range []bool{false, true} {
		var out bytes.Buffer
		renderWatchFrame(&out, entry, blocked, time.Now(), "", &watchOptions{verbose: verbose})
		text := out.String()
		// The reason belongs to the first check only, and as before a watch
		// frame prints reasons with --verbose.
		wantReason := 0
		if verbose {
			wantReason = 1
		}
		if got := strings.Count(text, reason); got != wantReason {
			t.Errorf("verbose=%v: reason shown %d times, want %d:\n%s", verbose, got, wantReason, text)
		}
		if strings.Count(text, `blocked by the same problem as "capture_present"`) != 2 || strings.Contains(text, couldNotGradeNote) {
			t.Errorf("verbose=%v: dependent checks are not shown as blocked:\n%s", verbose, text)
		}
	}

	ungraded := checks.Report{
		Results: []checks.Result{
			{Name: "syn_count", Passed: true},
			{Name: "filter", Ungraded: true, Message: "could not grade filter: tcpdump is not installed"},
		},
		PassedCount:   1,
		UngradedNames: []string{"filter"},
	}
	var out bytes.Buffer
	renderWatchFrame(&out, entry, ungraded, time.Now(), "", &watchOptions{})
	text := out.String()
	if !strings.Contains(text, "could not grade filter: tcpdump is not installed") || !strings.Contains(text, couldNotGradeNote) {
		t.Errorf("a grader that could not run is not explained:\n%s", text)
	}
	if strings.Contains(text, FormatCheckResult("filter", false, "")) {
		t.Errorf("an ungradable answer is shown as a plain failure:\n%s", text)
	}
}

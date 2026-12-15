package ttyfx

import (
	"bytes"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestDisabledForBuffers(t *testing.T) {
	var b bytes.Buffer
	if Enabled(&b) {
		t.Fatal("expected buffer writer to disable ttyfx")
	}
	PlayVerdict(&b, Verdict{Passed: true, Title: "CHECK PASS", PassedCount: 3, TotalCount: 3})
	FlashLine(&b, true, "CORRECT", "nice")
	EmitHook(&b, true, "title", "body")
	if b.Len() != 0 {
		t.Fatalf("expected no output for non-TTY, got %q", b.String())
	}
}

func TestRenderVerdictBoxWidthAndContent(t *testing.T) {
	v := Verdict{Passed: true, Title: "CHECK PASS", Subtitle: "3/3 checks · demo", Detail: "clean sweep", PassedCount: 3, TotalCount: 3}
	lines := renderVerdictBox(60, 5, 14, v, 0.75)
	if len(lines) != 5 {
		t.Fatalf("expected 5 lines, got %d", len(lines))
	}
	for i, ln := range lines {
		plain := ansi.Strip(ln)
		if got := len([]rune(plain)); got != 60 {
			t.Fatalf("line %d width = %d, want 60: %q", i, got, plain)
		}
	}
	plain := ansi.Strip(strings.Join(lines, "\n"))
	for _, want := range []string{"CHECK PASS", "3/3 checks", "100%", "clean sweep"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("missing %q in:\n%s", want, plain)
		}
	}

	fail := renderVerdictBox(60, 3, 12, Verdict{Passed: false, Title: "NOT YET", Subtitle: "2/3 checks", Detail: "next: c2", PassedCount: 2, TotalCount: 3}, 0.5)
	failPlain := ansi.Strip(strings.Join(fail, "\n"))
	for _, want := range []string{"NOT YET", "2/3 checks", "next: c2", "67%"} {
		if !strings.Contains(failPlain, want) {
			t.Fatalf("missing %q in:\n%s", want, failPlain)
		}
	}

	// A fully failing check must not display 100% while the animation completes.
	zero := renderVerdictBox(60, 11, 12, Verdict{Passed: false, Title: "NOT YET", PassedCount: 0, TotalCount: 7}, 1)
	zeroPlain := ansi.Strip(strings.Join(zero, "\n"))
	if !strings.Contains(zeroPlain, "  0%") {
		t.Fatalf("expected 0%% for 0/7, got:\n%s", zeroPlain)
	}
	if strings.Contains(zeroPlain, "100%") {
		t.Fatalf("unexpected 100%% for 0/7:\n%s", zeroPlain)
	}
}

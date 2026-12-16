package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestMarkdown(t *testing.T) {
	source := "# Inspect the ledger\n\nRead **both** rows in `sales.csv`.\n\n1. Sum units\n2. Calculate revenue\n\n```sh\ncat artifacts/quarterly-sales-summary.csv\n```"
	rendered := Markdown(source, 30)
	plain := ansi.Strip(rendered)
	if plain == rendered || strings.ContainsAny(plain, "*`") {
		t.Fatalf("expected styled Markdown, got %q", rendered)
	}
	for _, want := range []string{"Inspect the ledger", "both", "sales.csv", "Sum units", "Calculate revenue", "cat artifacts"} {
		if !strings.Contains(plain, want) {
			t.Errorf("missing %q in %q", want, plain)
		}
	}
	for line := range strings.SplitSeq(rendered, "\n") {
		if ansi.StringWidth(line) > 30 {
			t.Errorf("overflow: %q", line)
		}
	}
}

func TestPrintMarkdownPreservesRedirectedOutput(t *testing.T) {
	const source = "**Total** in `sales.csv`"
	var out strings.Builder
	PrintMarkdown(&out, source)
	if out.String() != source+"\n" {
		t.Fatalf("got %q", out.String())
	}
}

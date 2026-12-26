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

// Exercise descriptions are plain text: a placeholder in angle brackets and
// an indented example under a sentence must reach the learner as written.
func TestMarkdownKeepsPlaceholdersAndIndentedExamples(t *testing.T) {
	source := "Write filters on `tcp[13]`, not display filters.\n" +
		"    tcpdump -nn -r \"$CAPTURE_FILE\" '<filter>' | wc -l\n\n" +
		"Your tasks:\n  1. SYN only, see <https://example.org/flags>.\n  2. Export ANSWER_<KEY> first.\n\n" +
		"Report your findings in this form:\n    syn_only_filter=<bpf filter>\n    null_filter=<bpf filter>\n\n" +
		"Use `<n>` for a count and a \\<b> for bold.\n\n```sh\necho '<kept>'\n```"
	plain := ansi.Strip(Markdown(source, 60))
	for _, want := range []string{
		"'<filter>' | wc -l", "ANSWER_<KEY> first", "syn_only_filter=<bpf filter>\n", "null_filter=<bpf filter>",
		"<n>", "<b>", "echo '<kept>'", "https://example.org/flags",
	} {
		if !strings.Contains(strings.ReplaceAll(plain, " \n", "\n"), want) && !strings.Contains(trimLines(plain), want) {
			t.Errorf("missing %q in:\n%s", want, plain)
		}
	}
	if strings.Contains(plain, `\<`) {
		t.Errorf("an escape is visible:\n%s", plain)
	}
	// The example is on a line of its own, not folded into the sentence.
	for line := range strings.SplitSeq(plain, "\n") {
		if strings.Contains(line, "display filters") && strings.Contains(line, "tcpdump") {
			t.Errorf("example folded into its sentence: %q", line)
		}
	}
}

func trimLines(s string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " ")
	}
	return strings.Join(lines, "\n")
}

func TestKeepLiteral(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"placeholder", "use <filter> here", `use \<filter> here`},
		{"comparison stays", "size < 2 KB and a<b", `size < 2 KB and a\<b`},
		{"code span", "type `<n>` then <n>", "type `<n>` then \\<n>"},
		{"autolink", "see <https://example.org> and <a@b.org>", "see <https://example.org> and <a@b.org>"},
		{"already escaped", `a \<b> c`, `a \<b> c`},
		{"indented example", "Run:\n    cmd <x>\nthen <y>", "Run:\n\n    cmd <x>\nthen \\<y>"},
		{"list continuation", "- item\n    more <x>", "- item\n    more \\<x>"},
		{"fence", "```\n<raw>\n```\n<x>", "```\n<raw>\n```\n\\<x>"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := keepLiteral(tt.in); got != tt.want {
				t.Errorf("keepLiteral(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

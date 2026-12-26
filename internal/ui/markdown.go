package ui

import (
	"fmt"
	"io"
	"os"
	"strings"

	"charm.land/glamour/v2"
	"charm.land/glamour/v2/styles"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/term"
)

// Markdown renders a compact block for a terminal pane. Leave the foreground
// to the terminal so ordinary text stays legible on light backgrounds too.
func Markdown(source string, width int) string {
	style := styles.DarkStyleConfig
	style.Document.Margin = new(uint)
	style.Document.Color = nil
	style.Document.BlockPrefix = ""
	style.Document.BlockSuffix = ""
	style.CodeBlock.Margin = new(uint)
	style.H2.Prefix, style.H3.Prefix, style.H4.Prefix = "▍ ", "▍ ", "▍ "
	style.H5.Prefix, style.H6.Prefix = "▍ ", "▍ "
	r, err := glamour.NewTermRenderer(glamour.WithStyles(style), glamour.WithWordWrap(width), glamour.WithTableWrap(true))
	if err == nil {
		if rendered, err := r.Render(keepLiteral(source)); err == nil {
			return strings.Trim(ansi.Hardwrap(rendered, width, true), "\n")
		}
	}
	return ansi.Wrap(source, width, "")
}

// MarkdownWidth returns zero when the caller should preserve plain output.
func MarkdownWidth(w io.Writer, limit int) int {
	f, ok := w.(*os.File)
	if !ok || os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return 0
	}
	width, _, err := term.GetSize(int(f.Fd()))
	if err != nil || width < 24 {
		return 0
	}
	return min(limit, width-2)
}

func PrintMarkdown(w io.Writer, source string) {
	if width := MarkdownWidth(w, 88); width > 0 {
		source = Markdown(source, width)
	}
	fmt.Fprintln(w, source)
}

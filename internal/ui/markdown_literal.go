package ui

import (
	"regexp"
	"strings"
)

var (
	listItem = regexp.MustCompile(`^\s*([-*+]|\d+[.)])\s`)
	// autolink is the one angle-bracket form Markdown renders: <https://…>
	// or <name@host>.
	autolink = regexp.MustCompile(`^<([A-Za-z][A-Za-z0-9+.-]*:[^\s<>]*|[^\s<>@]+@[^\s<>]+)>`)
)

// keepLiteral prepares exercise text for the Markdown renderer so that what
// the author wrote is what the learner reads. Exercise descriptions are
// plain text with Markdown habits: a placeholder such as <filter> would be
// dropped as an HTML tag, and an indented example right under a sentence
// would be folded into that sentence. Placeholders are escaped, and such an
// example becomes the code block it was meant to be.
func keepLiteral(source string) string {
	var out []string
	fence := ""
	inList, inCode := false, false
	previous := ""
	for line := range strings.SplitSeq(source, "\n") {
		trimmed := strings.TrimSpace(line)
		if fence != "" {
			if strings.HasPrefix(trimmed, fence) {
				fence = ""
			}
			out, previous = append(out, line), line
			continue
		}
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			fence = trimmed[:3]
			inCode = false
			out, previous = append(out, line), line
			continue
		}
		indented := strings.HasPrefix(line, "    ") || strings.HasPrefix(line, "\t")
		switch {
		case trimmed == "":
			// A blank line keeps the block it is in.
		case listItem.MatchString(line):
			inList, inCode = true, false
		case !indented:
			inList, inCode = false, false
		case !inList && !inCode:
			// An indented line under a sentence starts an example.
			if strings.TrimSpace(previous) != "" {
				out = append(out, "")
			}
			inCode = true
		}
		if !inCode || trimmed == "" {
			line = escapePlaceholders(line)
		}
		out, previous = append(out, line), line
	}
	return strings.Join(out, "\n")
}

// escapePlaceholders escapes each "<" that would open an HTML tag, outside
// inline code spans, so the text between the brackets is shown.
func escapePlaceholders(line string) string {
	if !strings.Contains(line, "<") {
		return line
	}
	var b strings.Builder
	for i := 0; i < len(line); {
		switch c := line[i]; {
		case c == '`':
			run := 1
			for i+run < len(line) && line[i+run] == '`' {
				run++
			}
			ticks := line[i : i+run]
			if end := strings.Index(line[i+run:], ticks); end >= 0 {
				// A closed code span is literal already.
				b.WriteString(line[i : i+run+end+run])
				i += run + end + run
				continue
			}
			b.WriteString(ticks)
			i += run
		case c == '\\' && i+1 < len(line):
			b.WriteString(line[i : i+2])
			i += 2
		case c == '<' && opensTag(line[i:]):
			b.WriteString(`\<`)
			i++
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}

func opensTag(rest string) bool {
	if len(rest) < 2 || autolink.MatchString(rest) {
		return false
	}
	c := rest[1]
	return c == '/' || c == '!' || c == '?' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

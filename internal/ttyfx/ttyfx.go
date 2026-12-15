// Package ttyfx renders inline, in-place ANSI verdict animations and emits
// structured terminal effects (OSC 9;4 progress + OSC 777 notifications) that
// gymctl's embedded libghostty-vt cockpit intercepts to animate its chrome.
package ttyfx

import (
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"time"

	"golang.org/x/term"
)

// Verdict is the content of an inline check/answer verdict banner.
type Verdict struct {
	Passed      bool
	Title       string
	Subtitle    string
	Detail      string
	PassedCount int
	TotalCount  int
}

// Enabled reports whether inline animations should be drawn for w. It must be
// a TTY, not TERM=dumb, and not disabled via GYMCTL_NO_FX or GYMCTL_FX=off.
func Enabled(w io.Writer) bool {
	if fxDisabled() {
		return false
	}
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	if !term.IsTerminal(int(f.Fd())) {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("TERM")), "dumb") {
		return false
	}
	return true
}

func fxDisabled() bool {
	if strings.TrimSpace(os.Getenv("GYMCTL_NO_FX")) != "" {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("GYMCTL_FX"))) {
	case "0", "off", "false", "no", "none":
		return true
	}
	return false
}

func wantsNotify() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("GYMCTL_NOTIFY"))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func terminalWidth(w io.Writer) int {
	width := 88
	if f, ok := w.(*os.File); ok {
		if tw, _, err := term.GetSize(int(f.Fd())); err == nil && tw > 0 {
			width = tw
		}
	}
	if width < 44 {
		width = 44
	}
	return width
}

func truncRunes(s string, width int) string {
	if width <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= width {
		return s
	}
	if width == 1 {
		return "…"
	}
	return string(r[:width-1]) + "…"
}

func padRunes(s string, width int) string {
	s = truncRunes(s, width)
	n := len([]rune(s))
	if n >= width {
		return s
	}
	return s + strings.Repeat(" ", width-n)
}

func sgr(code, text string) string {
	if text == "" {
		return ""
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

func fg(code int, text string) string {
	return sgr(fmt.Sprintf("38;5;%d", code), text)
}

func badge(style, text string) string {
	return sgr(style, text)
}

func borderPalette(passed bool) []int {
	if passed {
		return []int{82, 78, 51, 45, 39, 51, 78, 82}
	}
	return []int{196, 203, 214, 208, 160, 208, 214, 203}
}

func pulseColor(passed bool, frame int) int {
	pal := borderPalette(passed)
	if frame < 0 {
		frame = -frame
	}
	return pal[(frame/2)%len(pal)]
}

func easeOutCubic(t float64) float64 {
	if t < 0 {
		t = 0
	}
	if t > 1 {
		t = 1
	}
	return 1 - math.Pow(1-t, 3)
}

func renderBar(width int, ratio float64, frame int, passed bool) string {
	if width < 4 {
		width = 4
	}
	if ratio < 0 {
		ratio = 0
	}
	if ratio > 1 {
		ratio = 1
	}
	filled := int(math.Round(ratio * float64(width)))
	var b strings.Builder
	for i := 0; i < width; i++ {
		if i < filled {
			col := pulseColor(passed, frame+i)
			b.WriteString(fg(col, "█"))
		} else {
			b.WriteString(fg(238, "░"))
		}
	}
	return b.String()
}

// renderVerdictBox renders one animation frame at width cells. The returned
// lines are equal-width, already styled, and safe to redraw in place.
func renderVerdictBox(width int, frame, totalFrames int, v Verdict, progress float64) []string {
	if width < 40 {
		width = 40
	}
	innerW := width - 4
	borderCol := pulseColor(v.Passed, frame)

	// Top and bottom borders with a moving highlight band.
	sweep := 0
	if width > 6 {
		sweep = (frame * 3) % (width - 2)
	}
	borderLine := func(left, right string) string {
		var b strings.Builder
		b.WriteString(fg(borderCol, left))
		for i := 0; i < width-2; i++ {
			ch := "─"
			col := borderCol
			if i >= sweep && i < sweep+4 {
				ch = "━"
				col = 231
			}
			b.WriteString(fg(col, ch))
		}
		b.WriteString(fg(borderCol, right))
		return b.String()
	}

	// Title line: highlighted badge + subtitle.
	symbol := "✦"
	bgCol := 82
	if !v.Passed {
		symbol = "▲"
		bgCol = 196
		if (frame/2)%2 == 1 {
			bgCol = 203
		}
	}
	titleText := " " + symbol + " " + strings.ToUpper(v.Title) + " "
	titleStyled := badge(fmt.Sprintf("1;38;5;16;48;5;%d", bgCol), titleText)
	titleWidth := len([]rune(titleText))
	sub := truncRunes(v.Subtitle, maxInt(0, innerW-titleWidth-2))
	line1 := titleStyled
	if sub != "" {
		line1 += "  " + fg(pulseColor(v.Passed, frame), sub)
	}

	// Progress bar line. The bar fills toward the real pass ratio (so 0/7
	// stays empty), while the percentage always reports the checks passed.
	barW := maxInt(8, innerW-7)
	pct := int(math.Round(progress * 100))
	if v.TotalCount > 0 {
		ratio := float64(v.PassedCount) / float64(v.TotalCount)
		pct = int(math.Round(ratio * 100))
		bar := renderBar(barW, ratio*progress, frame, v.Passed)
		line2 := bar + fg(244, fmt.Sprintf(" %3d%%", pct))
		detail := v.Detail
		if detail == "" {
			if v.Passed {
				detail = "clean sweep — ready for the next drill"
			} else {
				detail = "try gymctl check --verbose for details"
			}
		}
		line3 := fg(244, "→ "+truncRunes(detail, maxInt(0, innerW-2)))
		lines := []string{line1, line2, line3}
		return wrapBox(width, borderLine, lines, innerW)
	}
	bar := renderBar(barW, progress, frame, v.Passed)
	line2 := bar + fg(244, fmt.Sprintf(" %3d%%", pct))
	detail := v.Detail
	if detail == "" {
		detail = "done"
	}
	line3 := fg(244, "→ "+truncRunes(detail, maxInt(0, innerW-2)))
	return wrapBox(width, borderLine, []string{line1, line2, line3}, innerW)
}

func wrapBox(width int, borderLine func(string, string) string, content []string, innerW int) []string {
	side := fg(240, "│")
	lines := make([]string, 0, len(content)+2)
	lines = append(lines, borderLine("╭", "╮"))
	for _, ln := range content {
		lines = append(lines, side+" "+padStyled(ln, innerW)+" "+side)
	}
	lines = append(lines, borderLine("╰", "╯"))
	return lines
}

// padStyled pads a styled line with spaces to visible width innerW. It tracks
// ANSI SGR sequences without allocating a full width library parse.
func padStyled(s string, width int) string {
	vis := visibleWidth(s)
	if vis >= width {
		return s
	}
	return s + strings.Repeat(" ", width-vis)
}

func visibleWidth(s string) int {
	n := 0
	inEsc := false
	for _, r := range s {
		if r == '\x1b' {
			inEsc = true
			continue
		}
		if inEsc {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
				inEsc = false
			}
			continue
		}
		n++
	}
	return n
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// PlayVerdict animates an in-place banner and leaves the final frame on screen.
// It is a no-op when inline effects are disabled or w is not a TTY.
func PlayVerdict(w io.Writer, v Verdict) {
	if !Enabled(w) {
		return
	}
	width := terminalWidth(w) - 4
	if width > 66 {
		width = 66
	}
	if width < 40 {
		width = 40
	}
	frames := 14
	delay := 35 * time.Millisecond
	if !v.Passed {
		frames = 12
		delay = 38 * time.Millisecond
	}
	if v.Title == "" {
		if v.Passed {
			v.Title = "CHECK PASS"
		} else {
			v.Title = "NOT YET"
		}
	}

	fmt.Fprint(w, "\x1b[?25l")
	defer fmt.Fprint(w, "\x1b[?25h")

	linesPerFrame := 5
	for f := 0; f < frames; f++ {
		t := float64(f+1) / float64(frames-1)
		if t > 1 {
			t = 1
		}
		progress := easeOutCubic(t)
		if f == frames-1 {
			progress = 1
		}
		lines := renderVerdictBox(width, f, frames, v, progress)
		if f > 0 {
			fmt.Fprintf(w, "\x1b[%dA\r", linesPerFrame)
		}
		for _, ln := range lines {
			fmt.Fprint(w, ln+"\n")
		}
		time.Sleep(delay)
	}
}

// FlashLine animates a single-line verdict for quiz answers and leaves the
// final styled line on screen.
func FlashLine(w io.Writer, passed bool, title, detail string) {
	if !Enabled(w) {
		return
	}
	width := terminalWidth(w)
	frames := 10
	delay := 28 * time.Millisecond
	if title == "" {
		if passed {
			title = "CORRECT"
		} else {
			title = "NOT QUITE"
		}
	}
	render := func(frame int, final bool) string {
		bg := 82
		symbol := "✓"
		if passed {
			if !final && (frame/2)%2 == 1 {
				bg = 78
			}
		} else {
			bg = 196
			symbol = "✗"
			if frame/2%2 == 1 {
				bg = 203
			}
		}
		titleText := " " + symbol + " " + strings.ToUpper(title) + " "
		badgeWidth := len([]rune(titleText))
		detailText := strings.TrimSpace(detail)
		avail := width - badgeWidth - 3
		if avail < 0 {
			avail = 0
		}
		detailText = truncRunes(detailText, avail)
		line := badge(fmt.Sprintf("1;38;5;16;48;5;%d", bg), titleText)
		if detailText != "" {
			line += "  " + fg(244, detailText)
		}
		if passed && !final {
			spark := []string{"✦", "✧", "✦"}[frame%3]
			if visibleWidth(line)+2 < width {
				line += " " + fg(pulseColor(true, frame), spark)
			}
		} else if passed && final && visibleWidth(line)+2 < width {
			line += " " + fg(82, "✦")
		}
		return line
	}

	fmt.Fprint(w, "\x1b[?25l")
	defer fmt.Fprint(w, "\x1b[?25h")
	for f := 0; f < frames; f++ {
		fmt.Fprint(w, "\r\x1b[2K"+render(f, false))
		time.Sleep(delay)
	}
	fmt.Fprint(w, "\r\x1b[2K"+render(frames-1, true)+"\n")
}

// EmitProgressStart reports indeterminate work to any terminal supporting
// OSC 9;4 (and triggers the cockpit's "working" terminal border hook).
func EmitProgressStart(w io.Writer) {
	if !Enabled(w) {
		return
	}
	fmt.Fprint(w, "\x1b]9;4;3\x07")
}

func sanitizeOSC(s string) string {
	s = strings.ReplaceAll(s, ";", ",")
	s = strings.ReplaceAll(s, "\x07", " ")
	s = strings.ReplaceAll(s, "\x1b", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	return strings.TrimSpace(s)
}

// EmitHook sends structured terminal effects so an outer VT client (the
// embedded libghostty-vt cockpit) can animate on pass/fail in real time.
func EmitHook(w io.Writer, passed bool, title, body string) {
	if !Enabled(w) {
		return
	}
	state := 1 // TerminalProgressStateSet
	if !passed {
		state = 2 // TerminalProgressStateError
	}
	fmt.Fprintf(w, "\x1b]9;4;%d;100\x07", state)
	if strings.TrimSpace(os.Getenv("GYMCTL_COCKPIT")) != "" || wantsNotify() {
		if title == "" {
			title = "gymctl"
		}
		fmt.Fprintf(w, "\x1b]777;notify;%s;%s\x07", sanitizeOSC(title), sanitizeOSC(body))
	}
	// Clear the outer terminal tab's progress bar; the embedded cockpit already
	// captured the pass/error state above and ignores the removal event.
	fmt.Fprint(w, "\x1b]9;4;0\x07")
}

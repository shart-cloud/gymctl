package tui

import (
	"fmt"
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
)

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func spinner(frame int) string {
	if frame < 0 {
		frame = -frame
	}
	return spinnerFrames[(frame/2)%len(spinnerFrames)]
}

func gradientText(text string, frame int, stops ...color.Color) string {
	runes := []rune(text)
	if len(runes) == 0 {
		return ""
	}
	if len(stops) == 0 {
		stops = []color.Color{ColorAccent, ColorSecondary}
	}
	steps := len(runes)
	if steps < 4 {
		steps = 4
	}
	palette := lipgloss.Blend1D(steps, stops...)
	if len(palette) == 0 {
		return text
	}
	offset := frame / 6
	var b strings.Builder
	for i, r := range runes {
		c := palette[(i+offset)%len(palette)]
		b.WriteString(lipgloss.NewStyle().Bold(true).Foreground(c).Render(string(r)))
	}
	return b.String()
}

func animatedBar(current, total, width int, frame int) string {
	if total <= 0 {
		return StyleBarEmpty.Render("no exercises")
	}
	if width < 4 {
		width = 4
	}
	filled := (current * width) / total
	if filled > width {
		filled = width
	}
	pct := (current * 100) / total
	palette := lipgloss.Blend1D(width, ColorAccent, ColorSecondary, ColorAccent)
	phase := frame / 3
	var b strings.Builder
	for i := 0; i < width; i++ {
		if i < filled {
			c := ColorAccent
			if len(palette) > 0 {
				c = palette[(i+phase)%len(palette)]
			}
			b.WriteString(lipgloss.NewStyle().Foreground(c).Render("█"))
		} else {
			b.WriteString(StyleBarEmpty.Render("░"))
		}
	}
	return b.String() + StyleHighlight.Render(fmt.Sprintf(" %d%%", pct))
}

// shimmerSweep renders a thin rule with a moving highlight band.
func shimmerSweep(width int, frame int) string {
	if width < 8 {
		width = 8
	}
	band := width / 5
	if band < 3 {
		band = 3
	}
	pos := (frame / 2) % (width + band)
	var b strings.Builder
	for i := 0; i < width; i++ {
		if i >= pos-band && i <= pos {
			b.WriteString(lipgloss.NewStyle().Foreground(ColorAccent).Render("─"))
		} else {
			b.WriteString(StyleTicketBorder.Render("─"))
		}
	}
	return b.String()
}

func pulseDot(frame int, c color.Color) string {
	if (frame/4)%2 == 0 {
		return lipgloss.NewStyle().Bold(true).Foreground(c).Render("●")
	}
	return lipgloss.NewStyle().Foreground(c).Render("◉")
}

func sparkle(frame int, phase int) string {
	if (frame/3+phase)%4 == 0 {
		return lipgloss.NewStyle().Foreground(ColorAccent).Render("✦")
	}
	return lipgloss.NewStyle().Foreground(ColorFaint).Render("·")
}

package cockpit

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"gymctl/internal/ui"
)

var (
	accent   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("86"))
	amber    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("222"))
	muted    = lipgloss.NewStyle().Foreground(lipgloss.Color("246"))
	selected = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("17")).Background(lipgloss.Color("86"))
	// neutral marks a state that is neither a pass nor a failure.
	neutral = lipgloss.NewStyle().Bold(true)
)

func meter(value, total, width int) string {
	filled := min(width, max(0, value*width/max(1, total)))
	return accent.Render(strings.Repeat("━", filled)) + muted.Render(strings.Repeat("─", width-filled))
}

func (m Model) brief(width int) []string {
	if lines, ok := m.briefLines[width]; ok {
		return lines
	}
	ctx := m.cfg.Context
	if ctx == nil {
		return nil
	}
	var b strings.Builder
	title, description := ctx.Title, ctx.Description
	ex := m.cfg.Exercise
	if ex != nil && ex.Spec.Brief != nil {
		if summary := ex.Spec.Brief.Summary; summary != "" {
			title = summary
		}
		if text := ex.Spec.Brief.Description; text != "" {
			description = text
		}
	}
	var meta []string
	for _, item := range []string{ctx.Objective, strings.ToUpper(ctx.Difficulty), ctx.EstimatedTime} {
		if item != "" {
			meta = append(meta, item)
		}
	}
	if ex != nil && ex.Spec.Points > 0 {
		meta = append(meta, fmt.Sprintf("%d pts", ex.Spec.Points))
	}
	b.WriteString(accent.Render(ansi.Wrap(title, width, "")) + "\n\n")
	b.WriteString(ui.Markdown(description, width))
	if len(ctx.WorkspaceFiles) > 0 {
		b.WriteString("\n\n" + muted.Render("FILES") + "\n")
		for _, file := range ctx.WorkspaceFiles {
			b.WriteString(accent.Render("↳ ") + ansi.Wrap(file, width-2, "") + "\n")
		}
	}
	if ex != nil && len(ex.Spec.LearningOutcomes) > 0 {
		b.WriteString("\n" + muted.Render("OBJECTIVES") + "\n")
		for _, goal := range ex.Spec.LearningOutcomes {
			b.WriteString(accent.Render("◇ ") + strings.ReplaceAll(ui.Markdown(goal, width-2), "\n", "\n  ") + "\n")
		}
	}
	if len(meta) > 0 {
		b.WriteString("\n\n" + amber.Render(ansi.Wrap(strings.Join(meta, "  ·  "), width, "")))
	}
	lines := strings.Split(strings.TrimRight(b.String(), "\n"), "\n")
	m.briefLines[width] = lines
	return lines
}

func (m AnswerEditor) View(width, height int, focused bool) string {
	if len(m.answerFields) == 0 {
		return ansi.Wrap("Write your solution in the terminal, then press Ctrl+K to check.", width, "")
	}
	var lines []string
	count, focus := 0, 0
	for i, f := range m.answerFields {
		value := m.answerValues[f.Key]
		if value != "" {
			count++
		}
		prompt := f.Prompt
		if prompt == "" {
			prompt = f.Key
		} else {
			prompt = f.Key + " · " + prompt
		}
		label := fmt.Sprintf("%02d  ", i+1)
		row := muted.Render(label)
		active := i == m.answerCursor
		if active {
			row = accent.Render(label)
		}
		lines = append(lines, strings.Split(row+strings.ReplaceAll(ansi.Wrap(prompt, width-4, ""), "\n", "\n    "), "\n")...)
		if active {
			focus = len(lines)
			if focused {
				value += "▏"
			}
			lines = append(lines, accent.Render("  › ")+tail(value, width-4))
		} else if value != "" {
			lines = append(lines, accent.Render("  ✓ ")+tail(value, width-4))
		} else {
			lines = append(lines, muted.Render("    —"))
		}
		for _, c := range f.Choices {
			mark := "  ○ "
			if strings.EqualFold(m.answerValues[f.Key], c.Key) {
				mark = accent.Render("  ● ")
			}
			lines = append(lines, strings.Split(mark+ansi.Wrap(c.Line(), width-4, ""), "\n")...)
		}
		lines = append(lines, "")
	}
	n := max(1, height-3)
	start := min(max(0, focus-n/2), max(0, len(lines)-n))
	return fmt.Sprintf("%s  %d/%d filled\n%s\n\n%s", accent.Render("ANSWERS"), count, len(m.answerFields), meter(count, len(m.answerFields), width), strings.Join(lines[start:min(len(lines), start+n)], "\n"))
}

func tail(s string, width int) string {
	if lipgloss.Width(s) <= width {
		return s
	}
	return ansi.TruncateLeft(s, lipgloss.Width(s)-width+1, "…")
}

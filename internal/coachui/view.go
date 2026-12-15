package coachui

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"charm.land/lipgloss/v2"

	"gymctl/internal/agent"
	"gymctl/internal/gymui"
)

type boxBorder struct {
	tl, tr, bl, br, h, v string
}

var (
	borderRounded = boxBorder{"╭", "╮", "╰", "╯", "─", "│"}
	borderDouble  = boxBorder{"╔", "╗", "╚", "╝", "═", "║"}
)

const (
	colText   = "252"
	colDim    = "244"
	colFaint  = "240"
	colCyan   = "86"
	colAmber  = "220"
	colViolet = "177"
	colGreen  = "82"
	colRed    = "196"
	colPink   = "212"
)

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func styleFg(color string) lipgloss.Style {
	return lipgloss.NewStyle().Foreground(lipgloss.Color(color))
}

func styleBold(color string) lipgloss.Style {
	return lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(color))
}

func pulseColor(base string, frame int) string {
	sets := map[string][]string{
		colCyan:   {colCyan, "45", "39", "45"},
		colAmber:  {colAmber, "214", "208", "214"},
		colViolet: {colViolet, "141", "135", "141"},
		colGreen:  {colGreen, "78", "46", "78"},
		colRed:    {colRed, "203", "160", "203"},
	}
	set, ok := sets[base]
	if !ok || len(set) == 0 {
		return base
	}
	if frame < 0 {
		frame = -frame
	}
	return set[(frame/3)%len(set)]
}

func plainTruncate(s string, width int) string {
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

func plainPadRight(s string, width int) string {
	s = plainTruncate(s, width)
	n := len([]rune(s))
	if n >= width {
		return s
	}
	return s + strings.Repeat(" ", width-n)
}

func wrapPlain(s string, width int) []string {
	if width < 4 {
		width = 4
	}
	words := strings.Fields(strings.TrimSpace(s))
	if len(words) == 0 {
		return []string{""}
	}
	var out []string
	cur := ""
	for _, w := range words {
		wr := []rune(w)
		if len(wr) > width {
			if cur != "" {
				out = append(out, cur)
				cur = ""
			}
			for len(wr) > width {
				out = append(out, string(wr[:width]))
				wr = wr[width:]
			}
			cur = string(wr)
			continue
		}
		if cur == "" {
			cur = w
		} else if len([]rune(cur))+1+len(wr) <= width {
			cur += " " + w
		} else {
			out = append(out, cur)
			cur = w
		}
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}

func wrapLinesText(text string, width int) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	rawLines := strings.Split(text, "\n")
	var out []string
	for _, ln := range rawLines {
		if strings.TrimSpace(ln) == "" {
			out = append(out, "")
			continue
		}
		out = append(out, wrapPlain(ln, width)...)
	}
	return out
}

func stripInline(s string) string {
	s = strings.ReplaceAll(s, "**", "")
	s = strings.ReplaceAll(s, "`", "")
	// Collapse simple markdown links [text](url) to text.
	for {
		start := strings.Index(s, "[")
		if start < 0 {
			break
		}
		mid := strings.Index(s[start:], "](")
		if mid < 0 {
			break
		}
		end := strings.Index(s[start+mid:], ")")
		if end < 0 {
			break
		}
		label := s[start+1 : start+mid]
		s = s[:start] + label + s[start+mid+end+1:]
	}
	return s
}

func collapseSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// renderBox draws a fixed-width box with a title embedded in the top border.
// Every input line must already fit within width-4 visible cells.
func renderBox(width int, b boxBorder, borderCol, titleCol, title string, lines []string) []string {
	if width < 12 {
		width = 12
	}
	contentW := width - 4
	bs := styleFg(borderCol)
	ts := styleBold(titleCol)
	var out []string
	if strings.TrimSpace(title) == "" {
		out = append(out, bs.Render(b.tl+strings.Repeat(b.h, width-2)+b.tr))
	} else {
		title = plainTruncate(title, max(0, contentW-2))
		rem := width - 5 - len([]rune(title))
		if rem < 0 {
			rem = 0
		}
		out = append(out, bs.Render(b.tl+b.h+" ")+ts.Render(title)+bs.Render(" "+strings.Repeat(b.h, rem)+b.tr))
	}
	for _, ln := range lines {
		if w := lipgloss.Width(ln); w < contentW {
			ln += strings.Repeat(" ", contentW-w)
		}
		out = append(out, bs.Render(b.v)+" "+ln+" "+bs.Render(b.v))
	}
	out = append(out, bs.Render(b.bl+strings.Repeat(b.h, width-2)+b.br))
	return out
}

func colorForTone(tone string) string {
	switch strings.ToLower(strings.TrimSpace(tone)) {
	case gymui.ToneHint:
		return colViolet
	case gymui.ToneSuccess:
		return colGreen
	case gymui.ToneWarn:
		return colAmber
	case gymui.ToneDanger:
		return colRed
	default:
		return colCyan
	}
}

func iconForTone(tone string) string {
	switch strings.ToLower(strings.TrimSpace(tone)) {
	case gymui.ToneHint:
		return "✦"
	case gymui.ToneSuccess:
		return "✓"
	case gymui.ToneWarn:
		return "▲"
	case gymui.ToneDanger:
		return "✗"
	default:
		return "◆"
	}
}

func stateIcon(state string, frame int) (string, string) {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "done", "completed", "success", "pass":
		return "✓", colGreen
	case "doing", "in_progress", "active", "running":
		return spinnerFrames[(frame/2)%len(spinnerFrames)], colAmber
	case "warn", "warning":
		return "!", colAmber
	case "fail", "failed", "error":
		return "✗", colRed
	case "todo", "pending", "":
		return "○", colDim
	default:
		return "◇", colCyan
	}
}

// View renders the default size transcript.
func (m Model) View() string {
	return m.ViewSize(m.Width, m.Height)
}

// ViewSize renders the coach transcript into the given width and height.
func (m Model) ViewSize(width, height int) string {
	if width < 20 {
		width = 20
	}
	if height < 4 {
		height = 4
	}
	var lines []string
	if len(m.Turns) == 0 {
		lines = m.renderEmpty(width)
	} else {
		for i := range m.Turns {
			turnLines := m.renderTurn(&m.Turns[i], width)
			lines = append(lines, turnLines...)
			if i < len(m.Turns)-1 {
				lines = append(lines, "")
			}
		}
	}
	maxScroll := 0
	if len(lines) > height {
		maxScroll = len(lines) - height
	}
	scroll := m.Scroll
	if scroll > maxScroll {
		scroll = maxScroll
	}
	start := len(lines) - height - scroll
	if start < 0 {
		start = 0
	}
	end := start + height
	if end > len(lines) {
		end = len(lines)
	}
	visible := append([]string(nil), lines[start:end]...)
	// Pad to keep callers' layout stable.
	for len(visible) < height {
		visible = append(visible, "")
	}
	if scroll > 0 && len(visible) > 0 {
		visible[len(visible)-1] = styleFg(colAmber).Render("  ▲ scrolled up — End to follow")
	}
	return strings.Join(visible, "\n")
}

func (m Model) renderEmpty(width int) []string {
	contentW := max(8, width-4)
	lines := []string{
		styleFg(colDim).Render("Ask a question below. ACP streaming updates appear here:"),
		styleFg(colDim).Render("plans · thoughts · tool cards · markdown · generative components."),
	}
	_ = contentW
	return renderBox(width, borderRounded, colViolet, colViolet, "COACH STAGE", lines)
}

func (m Model) renderTurn(t *Turn, width int) []string {
	contentW := max(8, width-4)
	var out []string

	if strings.TrimSpace(t.User) != "" {
		userLines := make([]string, 0)
		for _, ln := range wrapLinesText(stripInline(t.User), contentW) {
			userLines = append(userLines, styleFg(colText).Render(ln))
		}
		// pad lines to content width manually on unstyled tail? renderBox pads
		// based on lipgloss.Width, so styled lines are measured correctly.
		out = append(out, renderBox(width, borderRounded, colAmber, colAmber, "YOU", userLines)...)
		out = append(out, "")
	}

	// Assistant header with live state.
	header := "◆ COACH"
	if t.Tier > 0 {
		header += fmt.Sprintf(" · L%d", t.Tier)
	}
	headerStyled := styleBold(colCyan).Render(header)
	status := ""
	switch {
	case t.Err != "":
		status = styleBold(colRed).Render("  ✗ error")
	case t.Done:
		status = styleBold(colGreen).Render("  ✓ done")
	default:
		sp := spinnerFrames[(m.Frame/2)%len(spinnerFrames)]
		dots := []string{"·  ", "·· ", "···"}[((m.Frame / 4) % 3)]
		liveCol := pulseColor(colAmber, m.Frame)
		detail := "thinking"
		if strings.TrimSpace(t.Message.String()) != "" {
			detail = "streaming"
		}
		if hasActiveTool(t) {
			detail = "tool running"
		}
		status = styleBold(liveCol).Render("  "+sp+" ACP LIVE") + styleFg(colDim).Render(" · "+detail+" "+dots)
	}
	out = append(out, headerStyled+status)

	if len(t.Plan) > 0 {
		out = append(out, m.renderPlan(t, width)...)
	}
	if strings.TrimSpace(t.Thought.String()) != "" {
		out = append(out, m.renderThought(t, width)...)
	}
	for i := range t.Tools {
		out = append(out, m.renderTool(&t.Tools[i], width)...)
	}
	for i := range t.UI {
		out = append(out, m.renderUIBlock(&t.UI[i], width)...)
	}
	if msg := t.Message.String(); strings.TrimSpace(msg) != "" {
		out = append(out, m.renderMarkdown(msg, width, !t.Done && t.Err == "")...)
	} else if !t.Done && t.Err == "" && len(t.Plan) == 0 && len(t.Tools) == 0 && len(t.UI) == 0 && strings.TrimSpace(t.Thought.String()) == "" {
		// Immediate feedback before first token.
		out = append(out, styleFg(colDim).Render("  "+spinnerFrames[(m.Frame/2)%len(spinnerFrames)]+" waiting for first ACP update…"))
	}
	for _, n := range t.Notices {
		for i, ln := range wrapPlain(n, max(8, width-4)) {
			prefix := "  ⚑ "
			if i > 0 {
				prefix = "    "
			}
			out = append(out, styleFg(colAmber).Render(prefix)+styleFg(colDim).Render(ln))
		}
	}
	if t.Err != "" {
		errLines := make([]string, 0)
		for _, ln := range wrapPlain(t.Err, contentW) {
			errLines = append(errLines, styleFg(colRed).Render(ln))
		}
		out = append(out, renderBox(width, borderRounded, colRed, colRed, "ERROR", errLines)...)
	}
	if t.Usage != nil {
		out = append(out, m.renderUsage(t.Usage, width)...)
	}
	return out
}

func hasActiveTool(t *Turn) bool {
	for _, tool := range t.Tools {
		s := strings.ToLower(tool.Call.Status)
		if s == "" || s == "pending" || s == "in_progress" {
			return true
		}
	}
	return false
}

func (m Model) renderPlan(t *Turn, width int) []string {
	contentW := max(8, width-4)
	total := len(t.Plan)
	done := 0
	active := false
	for _, e := range t.Plan {
		switch strings.ToLower(e.Status) {
		case "completed", "done":
			done++
		case "in_progress", "doing", "active":
			active = true
		}
	}
	borderCol := colAmber
	if active {
		borderCol = pulseColor(colAmber, m.Frame)
	}
	title := fmt.Sprintf("PLAN %d/%d", done, total)
	var lines []string
	barW := min(18, max(6, contentW-8))
	filled := 0
	if total > 0 {
		filled = (done * barW) / total
	}
	bar := styleFg(colAmber).Render(strings.Repeat("▰", filled)) + styleFg(colFaint).Render(strings.Repeat("▱", barW-filled))
	pct := 0
	if total > 0 {
		pct = (done * 100) / total
	}
	lines = append(lines, bar+styleFg(colDim).Render(fmt.Sprintf("  %d%%", pct)))
	for _, e := range t.Plan {
		var icon, col string
		switch strings.ToLower(e.Status) {
		case "completed", "done":
			icon, col = "✓", colGreen
		case "in_progress", "doing", "active":
			icon, col = spinnerFrames[(m.Frame/2)%len(spinnerFrames)], colAmber
		case "pending":
			icon, col = "○", colDim
		default:
			icon, col = "○", colDim
		}
		text := stripInline(e.Content)
		wrapped := wrapPlain(text, max(8, contentW-2))
		for i, ln := range wrapped {
			if i == 0 {
				lines = append(lines, styleBold(col).Render(icon)+" "+styleFg(colText).Render(ln))
			} else {
				lines = append(lines, "  "+styleFg(colText).Render(ln))
			}
		}
		if len(wrapped) == 0 {
			lines = append(lines, styleBold(col).Render(icon))
		}
	}
	return renderBox(width, borderRounded, borderCol, colAmber, title, lines)
}

func (m Model) renderThought(t *Turn, width int) []string {
	contentW := max(8, width-4)
	raw := strings.TrimSpace(t.Thought.String())
	if raw == "" {
		return nil
	}
	wrapped := wrapLinesText(stripInline(raw), contentW)
	title := "THINKING"
	if !m.ShowThoughts {
		title += " · t expand"
	} else {
		title += " · t collapse"
	}
	if !t.Done && m.Frame-t.ThoughtUpdatedFrame < 12 {
		title += " " + spinnerFrames[(m.Frame/2)%len(spinnerFrames)]
	}
	var shown []string
	if m.ShowThoughts {
		const maxLines = 12
		if len(wrapped) > maxLines {
			wrapped = wrapped[len(wrapped)-maxLines:]
			wrapped[0] = "… " + wrapped[0]
		}
		shown = wrapped
	} else {
		const maxLines = 2
		if len(wrapped) > maxLines {
			wrapped = wrapped[len(wrapped)-maxLines:]
			wrapped[0] = "… " + wrapped[0]
		}
		shown = wrapped
	}
	ts := lipgloss.NewStyle().Italic(true).Foreground(lipgloss.Color("141"))
	lines := make([]string, 0, len(shown))
	for _, ln := range shown {
		lines = append(lines, ts.Render(ln))
	}
	borderCol := colViolet
	if !t.Done && m.Frame-t.ThoughtUpdatedFrame < 12 {
		borderCol = pulseColor(colViolet, m.Frame)
	}
	return renderBox(width, borderRounded, borderCol, colViolet, title, lines)
}

func toolKindIcon(kind string) string {
	switch strings.ToLower(kind) {
	case "read":
		return "▤"
	case "edit":
		return "✎"
	case "delete":
		return "⌫"
	case "move":
		return "⇄"
	case "search":
		return "⌕"
	case "execute":
		return "▶"
	case "think":
		return "◇"
	case "fetch":
		return "↧"
	default:
		return "◆"
	}
}

func toolStatus(status string, frame int) (string, string) {
	switch strings.ToLower(status) {
	case "completed", "done":
		return "✓ done", colGreen
	case "failed", "error":
		return "✗ failed", colRed
	case "in_progress", "running":
		return spinnerFrames[(frame/2)%len(spinnerFrames)] + " running", colAmber
	case "pending", "":
		return spinnerFrames[(frame/2)%len(spinnerFrames)] + " pending", colCyan
	default:
		return "◇ " + status, colCyan
	}
}

func toolPreview(tc agent.ToolCall) string {
	for _, c := range tc.Content {
		if strings.TrimSpace(c.Text) != "" {
			return collapseSpace(c.Text)
		}
		if c.Type == "diff" && c.Path != "" {
			return c.Path + " (diff)"
		}
	}
	if len(tc.RawOutput) > 0 {
		return compactJSON(tc.RawOutput)
	}
	if len(tc.RawInput) > 0 {
		return compactJSON(tc.RawInput)
	}
	return ""
}

func compactJSON(raw json.RawMessage) string {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return collapseSpace(string(raw))
	}
	s := collapseSpace(string(raw))
	if pretty, err := json.Marshal(v); err == nil {
		s = collapseSpace(string(pretty))
	}
	return s
}

func (m Model) renderTool(tool *Tool, width int) []string {
	contentW := max(8, width-4)
	tc := tool.Call
	label := strings.TrimSpace(tc.Name)
	if label == "" {
		label = strings.TrimSpace(tc.Title)
	}
	if label == "" {
		label = tc.ID
	}
	kind := strings.ToLower(strings.TrimSpace(tc.Kind))
	title := toolKindIcon(kind) + " " + label
	if kind != "" && !strings.Contains(strings.ToLower(label), kind) {
		title = toolKindIcon(kind) + " " + kind + " · " + label
	}
	statusText, statusCol := toolStatus(tc.Status, m.Frame)
	borderCol := statusCol
	s := strings.ToLower(tc.Status)
	if s == "in_progress" || s == "running" || s == "pending" || s == "" {
		if m.Frame-tool.UpdatedFrame < 16 || s == "in_progress" || s == "running" {
			borderCol = pulseColor(colAmber, m.Frame)
		}
	}
	var lines []string
	titleLine := styleBold(colCyan).Render(plainTruncate(title, max(6, contentW-len([]rune(statusText))-3))) +
		styleFg(statusCol).Render("  "+plainTruncate(statusText, max(4, contentW/2)))
	lines = append(lines, titleLine)
	if preview := toolPreview(tc); preview != "" {
		preview = plainTruncate(preview, contentW)
		lines = append(lines, styleFg(colDim).Render(preview))
	}
	return renderBox(width, borderRounded, borderCol, colCyan, "", lines)
}

func (m Model) renderUsage(u *agent.Usage, width int) []string {
	if u == nil {
		return nil
	}
	if u.Size <= 0 {
		return []string{styleFg(colDim).Render(fmt.Sprintf("  ctx %d tokens", u.Used))}
	}
	ratio := float64(u.Used) / float64(u.Size)
	if ratio < 0 {
		ratio = 0
	}
	if ratio > 1 {
		ratio = 1
	}
	barW := 14
	if width < 50 {
		barW = 8
	}
	filled := int(math.Round(ratio * float64(barW)))
	col := colGreen
	if ratio >= 0.55 {
		col = colAmber
	}
	if ratio >= 0.8 {
		col = colRed
	}
	bar := styleFg(col).Render(strings.Repeat("█", filled)) + styleFg(colFaint).Render(strings.Repeat("░", barW-filled))
	parts := []string{
		styleFg(colDim).Render("  ctx "),
		bar,
		styleFg(colDim).Render(fmt.Sprintf(" %s/%s", shortTokens(u.Used), shortTokens(u.Size))),
	}
	if u.Cost > 0 {
		cur := u.Currency
		if cur == "" {
			cur = "USD"
		}
		parts = append(parts, styleFg(colDim).Render(fmt.Sprintf(" · %.4f %s", u.Cost, cur)))
	}
	line := strings.Join(parts, "")
	if lipgloss.Width(line) > width {
		return []string{styleFg(colDim).Render(fmt.Sprintf("  ctx %s/%s", shortTokens(u.Used), shortTokens(u.Size)))}
	}
	return []string{line}
}

func shortTokens(n int64) string {
	if n >= 1000000 {
		return fmt.Sprintf("%.1fM", float64(n)/1000000)
	}
	if n >= 1000 {
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	}
	return fmt.Sprintf("%d", n)
}

func (m Model) renderMarkdown(text string, width int, active bool) []string {
	contentW := max(8, width-4)
	src := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	var out []string
	inCode := false
	codeLang := ""
	var codeLines []string
	flushCode := func() {
		if !inCode && len(codeLines) == 0 {
			return
		}
		title := "code"
		if codeLang != "" {
			title = "code · " + codeLang
		}
		inner := make([]string, 0, len(codeLines))
		codeStyle := lipgloss.NewStyle().Foreground(lipgloss.Color(colText)).Background(lipgloss.Color("236"))
		for _, cl := range codeLines {
			plain := plainPadRight(plainTruncate(cl, contentW-2), contentW-2)
			inner = append(inner, codeStyle.Render(" "+plain+" "))
		}
		out = append(out, renderBox(width, borderRounded, colFaint, colCyan, title, inner)...)
		codeLines = nil
		codeLang = ""
	}

	accent := styleBold(colCyan)
	for _, raw := range src {
		trim := strings.TrimSpace(raw)
		if strings.HasPrefix(trim, "```") {
			if !inCode {
				inCode = true
				codeLang = strings.TrimSpace(strings.TrimPrefix(trim, "```"))
				codeLines = nil
			} else {
				inCode = false
				flushCode()
			}
			continue
		}
		if inCode {
			codeLines = append(codeLines, raw)
			continue
		}
		if trim == "" {
			if len(out) > 0 && out[len(out)-1] != "" {
				out = append(out, "")
			}
			continue
		}
		// Heading.
		if strings.HasPrefix(trim, "#") {
			level := 0
			for level < len(trim) && trim[level] == '#' {
				level++
			}
			if level > 0 && (level == len(trim) || trim[level] == ' ') {
				content := stripInline(strings.TrimSpace(trim[level:]))
				for i, ln := range wrapPlain(content, max(8, contentW-2)) {
					if i == 0 {
						out = append(out, accent.Render("▍ ")+styleBold(colText).Render(ln))
					} else {
						out = append(out, "  "+styleBold(colText).Render(ln))
					}
				}
				continue
			}
		}
		// Blockquote.
		if strings.HasPrefix(trim, "> ") {
			content := stripInline(strings.TrimSpace(strings.TrimPrefix(trim, ">")))
			for i, ln := range wrapPlain(content, max(8, contentW-2)) {
				if i == 0 {
					out = append(out, styleFg(colDim).Render("▕ "+ln))
				} else {
					out = append(out, styleFg(colDim).Render("  "+ln))
				}
			}
			continue
		}
		// Bullet.
		if strings.HasPrefix(trim, "- ") || strings.HasPrefix(trim, "* ") {
			content := stripInline(strings.TrimSpace(trim[2:]))
			for i, ln := range wrapPlain(content, max(8, contentW-2)) {
				if i == 0 {
					out = append(out, styleBold(colAmber).Render("• ")+styleFg(colText).Render(ln))
				} else {
					out = append(out, "  "+styleFg(colText).Render(ln))
				}
			}
			continue
		}
		// Numbered list.
		if idx := numberedPrefix(trim); idx > 0 {
			prefix := trim[:idx]
			content := stripInline(strings.TrimSpace(trim[idx:]))
			wrapW := max(8, contentW-len([]rune(prefix)))
			for i, ln := range wrapPlain(content, wrapW) {
				if i == 0 {
					out = append(out, styleBold(colAmber).Render(prefix)+styleFg(colText).Render(ln))
				} else {
					out = append(out, strings.Repeat(" ", len([]rune(prefix)))+styleFg(colText).Render(ln))
				}
			}
			continue
		}
		// Normal paragraph line.
		for _, ln := range wrapPlain(stripInline(raw), contentW) {
			out = append(out, styleFg(colText).Render(ln))
		}
	}
	if inCode || len(codeLines) > 0 {
		inCode = false
		flushCode()
	}
	if active && len(out) > 0 {
		cursor := "▌"
		if (m.Frame/4)%2 == 0 {
			cursor = " "
		}
		// Append the cursor to the final line. Only safe for plain lines; for
		// styled lines we add a fresh indicator line if width permits.
		if lipgloss.Width(out[len(out)-1])+1 < contentW {
			out[len(out)-1] += styleBold(colGreen).Render(cursor)
		} else {
			out = append(out, styleBold(colGreen).Render(cursor))
		}
	}
	return out
}

func numberedPrefix(s string) int {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 || i >= len(s) || s[i] != '.' {
		return 0
	}
	if i+1 < len(s) && s[i+1] == ' ' {
		return i + 2
	}
	return 0
}

func (m Model) renderUIBlock(block *UIBlock, width int) []string {
	spec := gymui.Normalize(block.Spec)
	contentW := max(8, width-4)
	toneCol := colorForTone(spec.Tone)
	borderCol := toneCol
	if age := m.Frame - block.CreatedFrame; age >= 0 && age < 24 {
		borderCol = pulseColor(toneCol, m.Frame)
	}
	title := strings.TrimSpace(spec.Title)
	if title == "" {
		title = spec.Kind
	}
	title = "✦ " + title
	var lines []string
	bodyStyle := styleFg(colText)
	appendBody := func(text string) {
		for _, ln := range wrapLinesText(stripInline(text), contentW) {
			lines = append(lines, bodyStyle.Render(ln))
		}
	}
	appendDetail := func(text string, indent int) {
		if strings.TrimSpace(text) == "" {
			return
		}
		pad := strings.Repeat(" ", indent)
		for _, ln := range wrapPlain(stripInline(text), max(6, contentW-indent)) {
			lines = append(lines, styleFg(colDim).Render(pad+ln))
		}
	}

	switch spec.Kind {
	case gymui.KindCallout:
		body := strings.TrimSpace(spec.Body)
		if body == "" {
			body = spec.Title
		}
		for i, ln := range wrapPlain(stripInline(body), max(8, contentW-2)) {
			if i == 0 {
				lines = append(lines, styleBold(toneCol).Render(iconForTone(spec.Tone)+" ")+styleFg(colText).Render(ln))
			} else {
				lines = append(lines, "  "+styleFg(colText).Render(ln))
			}
		}
	case gymui.KindChecklist:
		if strings.TrimSpace(spec.Body) != "" {
			appendBody(spec.Body)
		}
		for _, item := range spec.Items {
			icon, col := stateIcon(item.State, m.Frame)
			label := stripInline(item.Label)
			if strings.TrimSpace(label) == "" {
				label = stripInline(item.Value)
			} else if strings.TrimSpace(item.Value) != "" {
				label += " — " + stripInline(item.Value)
			}
			wrapped := wrapPlain(label, max(8, contentW-2))
			for i, ln := range wrapped {
				if i == 0 {
					lines = append(lines, styleBold(col).Render(icon)+" "+styleFg(colText).Render(ln))
				} else {
					lines = append(lines, "  "+styleFg(colText).Render(ln))
				}
			}
			appendDetail(item.Detail, 4)
		}
	case gymui.KindKV:
		if strings.TrimSpace(spec.Body) != "" {
			appendBody(spec.Body)
			lines = append(lines, "")
		}
		labelW := 4
		for _, it := range spec.Items {
			if l := len([]rune(stripInline(it.Label))); l > labelW {
				labelW = l
			}
		}
		if maxW := max(6, contentW/3); labelW > maxW {
			labelW = maxW
		}
		if labelW > 18 {
			labelW = 18
		}
		for _, it := range spec.Items {
			left := plainPadRight(plainTruncate(stripInline(it.Label), labelW), labelW)
			right := stripInline(it.Value)
			if strings.TrimSpace(right) == "" {
				right = "—"
			}
			if strings.TrimSpace(it.Detail) != "" && len([]rune(it.Label)) <= 6 {
				// keep short rows compact; details render underneath for clarity
			}
			avail := max(4, contentW-labelW-2)
			line := styleBold(colCyan).Render(left) + "  " + styleFg(colText).Render(plainTruncate(right, avail))
			lines = append(lines, line)
			appendDetail(it.Detail, labelW+2)
		}
	case gymui.KindLadder:
		if strings.TrimSpace(spec.Body) != "" {
			appendBody(spec.Body)
			lines = append(lines, "")
		}
		for i, it := range spec.Items {
			icon, col := stateIcon(itemState(it), m.Frame)
			label := stripInline(it.Label)
			value := stripInline(it.Value)
			text := label
			if strings.TrimSpace(value) != "" {
				text += "  ·  " + value
			}
			wrapped := wrapPlain(text, max(8, contentW-2))
			for j, ln := range wrapped {
				if j == 0 {
					lines = append(lines, styleBold(col).Render(icon)+" "+styleFg(colText).Render(ln))
				} else {
					lines = append(lines, "  "+styleFg(colText).Render(ln))
				}
			}
			if strings.TrimSpace(it.Detail) != "" {
				detailW := max(6, contentW-5)
				for _, dln := range wrapPlain(stripInline(it.Detail), detailW) {
					lines = append(lines, styleFg(colFaint).Render("│ ")+styleFg(colDim).Render(dln))
				}
			}
			if i < len(spec.Items)-1 {
				lines = append(lines, styleFg(colFaint).Render("│"))
			}
		}
	case gymui.KindCode:
		if strings.TrimSpace(spec.Body) != "" {
			appendBody(spec.Body)
		}
		codeStyle := lipgloss.NewStyle().Foreground(lipgloss.Color(colText)).Background(lipgloss.Color("236"))
		if spec.Lang != "" {
			lines = append(lines, styleFg(colDim).Render("  "+spec.Lang))
		}
		for _, cl := range strings.Split(strings.ReplaceAll(spec.Code, "\r\n", "\n"), "\n") {
			inner := contentW - 2
			if inner < 4 {
				inner = 4
			}
			padded := plainPadRight(plainTruncate(cl, inner), inner)
			lines = append(lines, codeStyle.Render(" "+padded+" "))
		}
	case gymui.KindMeter:
		if strings.TrimSpace(spec.Body) != "" {
			appendBody(spec.Body)
		}
		barW := min(28, max(8, contentW-8))
		age := m.Frame - block.CreatedFrame
		if age < 0 {
			age = 0
		}
		t := float64(age) / 18.0
		if t > 1 {
			t = 1
		}
		ease := 1 - math.Pow(1-t, 3)
		filled := int(math.Round(float64(spec.Percent) / 100.0 * ease * float64(barW)))
		if filled < 0 {
			filled = 0
		}
		if filled > barW {
			filled = barW
		}
		fillCol := toneCol
		if spec.Percent >= 80 {
			fillCol = colAmber
		}
		if spec.Percent >= 95 {
			fillCol = colRed
		}
		bar := styleBold(fillCol).Render(strings.Repeat("█", filled)) + styleFg(colFaint).Render(strings.Repeat("░", barW-filled))
		lines = append(lines, bar+styleFg(colDim).Render(fmt.Sprintf("  %d%%", spec.Percent)))
	case gymui.KindCard:
		if strings.TrimSpace(spec.Body) != "" {
			appendBody(spec.Body)
		}
		for _, it := range spec.Items {
			icon, col := stateIcon(it.State, m.Frame)
			label := stripInline(it.Label)
			if strings.TrimSpace(it.Value) != "" {
				label += " — " + stripInline(it.Value)
			}
			lines = append(lines, styleBold(col).Render(icon)+" "+styleFg(colText).Render(plainTruncate(label, max(6, contentW-2))))
			appendDetail(it.Detail, 4)
		}
	default:
		if strings.TrimSpace(spec.Body) != "" {
			appendBody(spec.Body)
		}
	}
	if strings.TrimSpace(spec.Footer) != "" {
		for _, ln := range wrapPlain(stripInline(spec.Footer), contentW) {
			lines = append(lines, styleFg(colDim).Render(ln))
		}
	}
	if len(lines) == 0 {
		lines = append(lines, styleFg(colDim).Render("(empty component)"))
	}
	return renderBox(width, borderDouble, borderCol, toneCol, title, lines)
}

func itemState(it gymui.Item) string {
	if strings.TrimSpace(it.State) != "" {
		return it.State
	}
	return "todo"
}

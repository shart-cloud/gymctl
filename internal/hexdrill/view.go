package hexdrill

import (
	"encoding/binary"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

var stackPalette = map[int]string{
	1:  "39",  // ETH cyan
	2:  "51",  // VLAN aqua
	3:  "220", // IPv4 amber
	4:  "214", // IPv6 orange
	5:  "177", // EXT violet
	6:  "205", // FRAG pink
	7:  "82",  // TCP green
	8:  "114", // UDP teal
	9:  "117", // ICMP blue
	10: "252", // DATA grey
	99: "160", // Garbage / corruption
}

func paletteColor(id int) string {
	if c, ok := stackPalette[id]; ok {
		return c
	}
	return "252"
}

func plainTruncate(s string, n int) string {
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	if n == 1 {
		return "…"
	}
	return string(r[:n-1]) + "…"
}

func plainPadRight(s string, n int) string {
	s = plainTruncate(s, n)
	r := []rune(s)
	if len(r) >= n {
		return s
	}
	return s + strings.Repeat(" ", n-len(r))
}

func wrapPlain(s string, width int) []string {
	if width < 8 {
		width = 8
	}
	words := strings.Fields(strings.TrimSpace(s))
	if len(words) == 0 {
		return []string{""}
	}
	var lines []string
	cur := ""
	for _, w := range words {
		if len([]rune(w)) > width {
			if cur != "" {
				lines = append(lines, cur)
				cur = ""
			}
			r := []rune(w)
			for len(r) > width {
				lines = append(lines, string(r[:width]))
				r = r[width:]
			}
			cur = string(r)
			continue
		}
		if cur == "" {
			cur = w
		} else if len([]rune(cur))+1+len([]rune(w)) <= width {
			cur += " " + w
		} else {
			lines = append(lines, cur)
			cur = w
		}
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}

func clipLines(s string, maxLines int) string {
	if maxLines <= 0 {
		return ""
	}
	lines := strings.Split(s, "\n")
	if len(lines) <= maxLines {
		return s
	}
	return strings.Join(lines[:maxLines], "\n")
}

func padBlockLines(s string, width int) string {
	lines := strings.Split(s, "\n")
	for i, ln := range lines {
		if w := lipgloss.Width(ln); w < width {
			lines[i] = ln + strings.Repeat(" ", width-w)
		}
	}
	return strings.Join(lines, "\n")
}

// View renders the whole arcade screen.
func (m Model) View() tea.View {
	w, h := m.width, m.height
	if w <= 0 {
		w = 124
	}
	if h <= 0 {
		h = 36
	}
	if w < 100 {
		w = 100
	}
	if h < 28 {
		h = 28
	}

	if m.screen == ScreenIntro {
		return m.finishView(m.renderIntro(w, h), w, h, "SEAMSWEEP — packet arcade")
	}
	if m.screen == ScreenGameOver {
		return m.finishView(m.renderGameOver(w, h), w, h, "SEAMSWEEP — run over")
	}

	header := m.renderHeader(w)
	bodyH := h - 2
	if bodyH < 16 {
		bodyH = 16
	}

	rightW := 40
	if w < 124 {
		rightW = 32
	}
	leftW := w - rightW

	hexBorder := lipgloss.Color("86")
	if m.cleared {
		hexBorder = lipgloss.Color("82")
	}
	if m.flashTicks > 0 && m.flashColor != "" {
		hexBorder = lipgloss.Color(m.flashColor)
	}
	if m.overlay == OverlayAtlas {
		hexBorder = lipgloss.Color("212")
	}
	if m.shakeTicks > 0 {
		hexBorder = lipgloss.Color("196")
	}

	hexPane := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(hexBorder).
		Width(leftW).
		Height(bodyH).
		Padding(0, 1).
		Render(m.renderHexPane(leftW-4, bodyH-2))

	rightBorder := lipgloss.Color("220")
	if m.mode == ModeFields {
		rightBorder = lipgloss.Color("212")
	}
	if m.stack.Height() >= m.stack.H-2 {
		rightBorder = lipgloss.Color("196")
	}
	if m.flashTicks > 0 && m.flashColor != "" {
		rightBorder = lipgloss.Color(m.flashColor)
	}
	if m.shakeTicks > 0 {
		rightBorder = lipgloss.Color("196")
	}
	rightPane := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(rightBorder).
		Width(rightW).
		Height(bodyH).
		Padding(0, 1).
		Render(m.renderSidePanel(rightW-4, bodyH-2))

	body := lipgloss.JoinHorizontal(lipgloss.Top, hexPane, rightPane)
	footer := m.renderFooter(w)
	content := header + "\n" + body + "\n" + footer

	// Floating modal overlays via Lip Gloss v2 Compositor.
	modalTitle := ""
	modalBody := ""
	modalW := min(104, w-8)
	modalH := min(26, h-4)
	borderColor := "212"
	switch {
	case m.overlay == OverlayAtlas:
		modalTitle = "FIELD ATLAS — every decoded field (↑↓ scroll · y tshark filter · Y hex · Esc close)"
		modalBody = m.renderAtlasModal(modalW-4, modalH-2)
		borderColor = "212"
	case m.overlay == OverlayHelp:
		modalW = min(104, w-8)
		modalH = min(30, h-4)
		modalTitle = "SEAMSWEEP — controls, scoring & telemetry (Esc close)"
		modalBody = m.renderHelpModal(modalW-4, modalH-2)
		borderColor = "86"
	case m.overlay == OverlayPause:
		modalW = min(78, w-8)
		modalH = min(12, h-4)
		modalTitle = "PAUSED — packet pressure suspended (Esc/p resume · R restart · q quit)"
		modalBody = m.renderPauseModal(modalW-4, modalH-2)
		borderColor = "220"
	case m.mode == ModeFields:
		modalW = min(84, w-8)
		modalH = min(21, h-4)
		modalTitle = "FIELD QUIZ — decode by hand (Enter grade · ? highlight bytes · Esc return)"
		modalBody = m.renderQuizModal(modalW-4, modalH-2)
		borderColor = "212"
	}
	if modalTitle != "" {
		modalHeader := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(borderColor)).Render(modalTitle) + "\n"
		modalBox := lipgloss.NewStyle().
			Border(lipgloss.DoubleBorder()).
			BorderForeground(lipgloss.Color(borderColor)).
			Background(lipgloss.Color("235")).
			Width(modalW).
			Height(modalH).
			Padding(0, 1).
			Render(modalHeader + modalBody)
		mx := max(1, (w-modalW)/2)
		my := max(1, (h-modalH)/2)
		comp := lipgloss.NewCompositor(
			lipgloss.NewLayer(content).ID("base").Z(0),
			lipgloss.NewLayer(modalBox).ID("modal").X(mx).Y(my).Z(10),
		)
		content = comp.Render()
	}

	title := "SEAMSWEEP — " + m.challenge.Title
	return m.finishView(content, w, h, title)
}

func (m Model) finishView(content string, w, h int, title string) tea.View {
	v := tea.NewView(content)
	v.AltScreen = true
	v.WindowTitle = title

	if m.screen == ScreenIntro {
		v.ProgressBar = nil
		v.ProgramStatus = &tea.ProgramStatus{State: tea.ProgramStateIdle, App: "gymctl-hex", Title: "SEAMSWEEP", Message: "Press Space to start"}
		return v
	}
	if m.screen == ScreenGameOver {
		pct := 0
		v.ProgressBar = tea.NewProgressBar(tea.ProgressBarError, pct)
		v.ProgramStatus = &tea.ProgramStatus{State: tea.ProgramStateDone, App: "gymctl-hex", Title: "SEAMSWEEP", Message: m.gameOverReason}
		return v
	}
	total := len(m.challenge.TrueSeams)
	if total > 0 {
		pct := (len(m.placedSeams) * 100) / total
		if pct > 100 {
			pct = 100
		}
		barKind := tea.ProgressBarDefault
		if m.flashTicks > 0 && m.flashColor == "196" {
			barKind = tea.ProgressBarError
		}
		v.ProgressBar = tea.NewProgressBar(barKind, pct)
	}
	msg := fmt.Sprintf("LV %d · %d pts · combo ×%d", m.level, m.score, m.multiplier())
	state := tea.ProgramStateIdle
	if m.cleared {
		state = tea.ProgramStateDone
		msg = "Packet clean! Press Enter"
	}
	if m.screen == ScreenGameOver {
		state = tea.ProgramStateDone
	}
	v.ProgramStatus = &tea.ProgramStatus{State: state, App: "gymctl-hex", Title: "SEAMSWEEP", Message: msg}
	return v
}

func (m Model) renderHeader(width int) string {
	titleStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("231")).Background(lipgloss.Color("24")).Padding(0, 1)
	dimStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("250")).Background(lipgloss.Color("235"))
	valStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("220")).Background(lipgloss.Color("235"))

	scoreColor := "82"
	if m.combo >= 6 {
		scoreColor = "220"
	}
	if m.combo >= 10 {
		scoreColor = "196"
	}
	comboStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(scoreColor)).Background(lipgloss.Color("235"))
	scoreStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("231")).Background(lipgloss.Color("235"))

	hullPct := 0
	if m.maxHull > 0 {
		hullPct = m.hull * 100 / m.maxHull
	}
	hullColor := "82"
	if hullPct <= 55 {
		hullColor = "220"
	}
	if hullPct <= 25 {
		hullColor = "196"
	}
	hullCells := 8
	hullFilled := (hullPct*hullCells + 99) / 100
	if hullFilled > hullCells {
		hullFilled = hullCells
	}
	hullBar := lipgloss.NewStyle().Foreground(lipgloss.Color(hullColor)).Background(lipgloss.Color("235")).Render(strings.Repeat("█", hullFilled) + strings.Repeat("░", hullCells-hullFilled))

	breachSecs := (m.breachTicks*40 + 999) / 1000
	breachTotalSecs := m.breachTotal * 40 / 1000
	if breachTotalSecs < 1 {
		breachTotalSecs = 1
	}
	breachFill := 8 - (m.breachTicks*8)/max(1, m.breachTotal)
	if breachFill < 0 {
		breachFill = 0
	}
	if breachFill > 8 {
		breachFill = 8
	}
	breachColor := "82"
	if breachFill >= 5 {
		breachColor = "220"
	}
	if breachFill >= 7 {
		breachColor = "196"
	}
	breachBar := lipgloss.NewStyle().Foreground(lipgloss.Color(breachColor)).Background(lipgloss.Color("235")).Render(strings.Repeat("█", breachFill) + strings.Repeat("░", 8-breachFill))

	decayTotal := decayTicksForLevel(m.level)
	if decayTotal <= 0 {
		decayTotal = 1
	}
	filled := (m.decayTicks * 8) / decayTotal
	if filled > 8 {
		filled = 8
	}
	decayColor := "82"
	if filled >= 5 {
		decayColor = "220"
	}
	if filled >= 7 {
		decayColor = "196"
	}
	decayBar := lipgloss.NewStyle().Foreground(lipgloss.Color(decayColor)).Background(lipgloss.Color("235")).Render(strings.Repeat("█", filled) + strings.Repeat("░", 8-filled))

	segments := []string{
		titleStyle.Render("▰ SEAMSWEEP"),
		dimStyle.Render(" LV ") + valStyle.Render(fmt.Sprintf("%02d", m.level)),
		dimStyle.Render("  SCORE ") + scoreStyle.Render(fmt.Sprintf("%06d", m.score)),
		dimStyle.Render("  COMBO ") + comboStyle.Render(fmt.Sprintf("×%d", m.multiplier())) + dimStyle.Render(fmt.Sprintf(" (%d)", m.combo)),
		dimStyle.Render("  BEST ") + valStyle.Render(fmt.Sprintf("%06d", max(m.bestScore, m.score))),
		dimStyle.Render("  HULL ") + hullBar + lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(hullColor)).Background(lipgloss.Color("235")).Render(fmt.Sprintf(" %3d%%", hullPct)),
		dimStyle.Render("  BREACH ") + breachBar + lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(breachColor)).Background(lipgloss.Color("235")).Render(fmt.Sprintf(" %2ds", breachSecs)),
		dimStyle.Render("  DECAY ") + decayBar,
	}
	if m.adaptive != "" {
		segments = append(segments, lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("117")).Background(lipgloss.Color("235")).Render("  ADAPTIVE▸"+m.adaptive))
	} else if m.cfg.Topic != "" && m.cfg.Topic != "all" && m.cfg.Topic != "adaptive" {
		segments = append(segments, dimStyle.Render("  TOPIC ")+valStyle.Render(m.cfg.Topic))
	}
	if len(m.cfg.PCAPFrames) > 0 {
		segments = append(segments, dimStyle.Render(fmt.Sprintf("  PKT %d/%d", m.pcapIdx+1, len(m.cfg.PCAPFrames))))
	}

	bar := strings.Join(segments, "")
	bg := "235"
	if m.flashTicks > 0 && m.flashColor != "" {
		bg = m.flashColor
	}
	st := lipgloss.NewStyle().Background(lipgloss.Color(bg)).Width(width)
	if bg != "235" {
		return st.Bold(true).Foreground(lipgloss.Color("16")).Render(" " + plainTruncate(plainStripSpaces(m.compactHeader()), width-1))
	}
	if lipgloss.Width(bar) > width {
		bar = plainTruncate(m.compactHeader(), max(10, width-1))
	}
	return st.Render(bar)
}

func plainStripSpaces(s string) string { return strings.TrimSpace(s) }

func (m Model) compactHeader() string {
	combo := m.multiplier()
	breachSecs := (m.breachTicks*40 + 999) / 1000
	txt := fmt.Sprintf("SEAMSWEEP  LV %02d  SCORE %06d  COMBO ×%d (%d)  BEST %06d  HULL %d/%d  BREACH %ds  DECAY %d%%",
		m.level, m.score, combo, m.combo, max(m.bestScore, m.score), m.hull, m.maxHull, breachSecs, (m.decayTicks*100)/max(1, decayTicksForLevel(m.level)))
	if m.adaptive != "" {
		txt += "  ADAPTIVE▸" + m.adaptive
	}
	return txt
}

func (m Model) renderHexPane(innerW, innerH int) string {
	var b strings.Builder
	titleStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("86"))
	dim := lipgloss.NewStyle().Foreground(lipgloss.Color("244"))

	title := m.challenge.Title
	if m.cleared {
		title = "✓ " + title
	}
	meta := fmt.Sprintf(" · %d seams · %d fields", len(m.challenge.TrueSeams), len(m.allFields))
	if len(m.placedSeams) > 0 || m.cleared {
		meta += fmt.Sprintf(" · %d/%d locked", len(m.placedSeams), len(m.challenge.TrueSeams))
	}
	if m.adaptive != "" {
		meta += " · focus:" + m.adaptive
	}
	topLine := titleStyle.Render(plainTruncate(title, max(10, innerW-len(meta)-4))) + dim.Render(plainTruncate(meta, max(0, innerW-20)))
	b.WriteString(topLine + "\n")

	if m.bannerTicks > 0 && m.bannerText != "" {
		bannerStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("16")).Background(lipgloss.Color(m.bannerColor)).Width(min(innerW, 64)).Align(lipgloss.Center)
		b.WriteString(bannerStyle.Render(" "+m.bannerText+" ") + "\n")
	} else {
		// tag line keeps the pane from jumping when the banner disappears
		tags := "[" + strings.Join(m.challenge.Tags, " · ") + "]"
		if m.adaptive != "" {
			tags += "  ADAPTIVE FOCUS"
		}
		b.WriteString(dim.Render(plainTruncate(tags, innerW)) + "\n")
	}

	// Header row for hex dump. On narrow terminals drop the ASCII column so
	// each 16-byte row stays on one line.
	compact := innerW < 80
	hdrText := "OFF   │ 00 01 02 03 04 05 06 07  08 09 0A 0B 0C 0D 0E 0F │ ASCII    │ ⚑"
	if compact {
		hdrText = "OFF   00 01 02 03 04 05 06 07  08 09 0A 0B 0C 0D 0E 0F  ⚑"
	}
	hdr := lipgloss.NewStyle().Foreground(lipgloss.Color("244")).Render(plainTruncate(hdrText, innerW))
	b.WriteString(hdr + "\n")
	b.WriteString(dim.Render(strings.Repeat("─", min(innerW, 78))) + "\n")

	raw := m.challenge.Raw
	hlStart, hlEnd := -1, -1
	if m.mode == ModeFields && m.fieldCursor < len(m.challenge.Fields) && m.fieldHints[m.fieldCursor] {
		hlStart = m.challenge.Fields[m.fieldCursor].ByteStart
		hlEnd = m.challenge.Fields[m.fieldCursor].ByteEnd
	}
	if m.overlay == OverlayAtlas && len(m.allFields) > 0 && m.atlasCur >= 0 && m.atlasCur < len(m.allFields) {
		f := m.allFields[m.atlasCur]
		hlStart, hlEnd = f.Offset, f.End()
	}

	for row := 0; row < len(raw); row += 16 {
		b.WriteString(dim.Render(fmt.Sprintf("%04X  ", row)))
		if !compact {
			b.WriteString(dim.Render("│ "))
		}
		var ascii strings.Builder
		for col := 0; col < 16; col++ {
			off := row + col
			if col == 8 {
				b.WriteString(" ")
			}
			if off >= len(raw) {
				b.WriteString("   ")
				continue
			}
			val := raw[off]
			cell := fmt.Sprintf("%02x", val)
			st, chStyle := m.hexCellStyles(off, hlStart, hlEnd)
			b.WriteString(st.Render(cell))
			if col != 15 {
				b.WriteString(" ")
			}
			if !compact {
				ch := '.'
				if val >= 0x20 && val <= 0x7e {
					ch = rune(val)
				}
				ascii.WriteString(chStyle.Render(string(ch)))
			}
		}
		// row clue: remaining seams in this 16-byte row (minesweeper clue)
		remaining := 0
		for _, s := range m.challenge.TrueSeams {
			if !m.placedSeams[s] && s >= row && s < row+16 {
				remaining++
			}
		}
		clue := "·"
		clueColor := "238"
		if remaining > 0 {
			clue = fmt.Sprintf("⚑%d", remaining)
			clueColor = "220"
			if remaining >= 2 {
				clueColor = "214"
			}
		}
		if m.cleared {
			clue = "✓"
			clueColor = "82"
		}
		if m.radarTicks > 0 && m.radarRow == row {
			clue = "◎" + clue
			clueColor = "117"
		}
		clueStyle := lipgloss.NewStyle().Bold(remaining > 0).Foreground(lipgloss.Color(clueColor))
		if compact {
			b.WriteString("  " + clueStyle.Render(clue) + "\n")
		} else {
			asciiStr := ascii.String()
			b.WriteString(" │ " + asciiStr + " │ " + clueStyle.Render(clue) + "\n")
		}
	}

	// status / legend line under the grid
	b.WriteString("\n")
	if m.overlay != OverlayAtlas && m.mode != ModeFields {
		if m.cleared {
			b.WriteString(lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("82")).Render("★ PACKET CLEAN — Enter next packet · f Field Atlas · v Field Quiz") + "\n")
		} else if m.bannerTicks > 0 {
			b.WriteString(lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(m.bannerColor)).Render(plainTruncate(m.bannerText, innerW)) + "\n")
		} else {
			legend := "dim = layer not yet reached · ⚑ seams left/row · Space/S lock · a/d/w/z/e steer stack"
			b.WriteString(dim.Render(plainTruncate(legend, innerW)) + "\n")
		}
	}
	if m.radarTicks > 0 && m.radarText != "" && innerH > 18 {
		b.WriteString(lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("117")).Render(plainTruncate(m.radarText, innerW)) + "\n")
	}
	return clipLines(b.String(), max(innerH, 8))
}

func (m Model) hexCellStyles(off, hlStart, hlEnd int) (lipgloss.Style, lipgloss.Style) {
	rawVal := byte(0)
	if off >= 0 && off < len(m.challenge.Raw) {
		rawVal = m.challenge.Raw[off]
	}
	_ = rawVal
	fg := "252"
	isLockedSeam := m.placedSeams[off]
	isWrong := m.wrongSeams[off]
	isCursor := off == m.cursor
	isHighlight := hlStart >= 0 && off >= hlStart && off < hlEnd
	burst := m.bursts[off] > 0
	radar := m.radarTicks > 0 && m.radarRow >= 0 && off/16 == m.radarRow/16

	if m.graded || m.cleared {
		if l := m.layerAt(off); l != nil {
			fg = l.Color
		}
	} else {
		if l := m.layerAt(off); l != nil {
			if l.Start == 0 || m.placedSeams[l.Start] {
				fg = l.Color
			} else {
				fg = "245"
			}
		}
	}

	st := lipgloss.NewStyle().Foreground(lipgloss.Color(fg))
	if radar {
		st = st.Bold(true).Foreground(lipgloss.Color("117"))
	}
	if burst {
		st = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("231")).Background(lipgloss.Color("82"))
	}
	if isWrong {
		st = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("231")).Background(lipgloss.Color("160"))
	}
	if isLockedSeam {
		st = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("16")).Background(lipgloss.Color("82"))
	}
	if isHighlight {
		st = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("231")).Background(lipgloss.Color("125"))
	}
	if isCursor {
		st = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("16")).Background(lipgloss.Color("86"))
	}
	if m.flashTicks > 0 && m.flashColor != "" && !isCursor && !isLockedSeam && !isHighlight {
		// light edge flash so cells stay readable
		if m.flashColor == "196" {
			st = st.Background(lipgloss.Color("236"))
		}
	}
	return st, st
}

func (m Model) renderSidePanel(innerW, innerH int) string {
	var lines []string
	add := func(s string) { lines = append(lines, s) }
	bold := lipgloss.NewStyle().Bold(true)
	dim := lipgloss.NewStyle().Foreground(lipgloss.Color("244"))

	// --- Layer Stack (Tetris well) ---
	nextLabel := "—"
	if m.stack.Active != nil {
		nextLabel = m.stack.Active.Spec.Label
		if len(m.stack.Queue) > 0 {
			nextLabel += " ▸ " + m.stack.Queue[0].Label
		}
	} else if len(m.stack.Queue) > 0 {
		nextLabel = m.stack.Queue[0].Label
	}
	add(bold.Foreground(lipgloss.Color("220")).Render("LAYER STACK") +
		dim.Render(fmt.Sprintf(" · H %d/%d · %s", m.stack.Height(), m.stack.H, plainTruncate(nextLabel, max(6, innerW-24)))))
	if m.stack.Active != nil {
		kind := m.stack.Active.Spec.Kind
		color := paletteColor(m.stack.Active.Spec.Color)
		add(dim.Render("ACTIVE ") + lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(color)).Render(fmt.Sprintf("%s %s (%s)", kind, m.stack.Active.Spec.Label, colorName(m.stack.Active.Spec.Color))))
	} else {
		add(dim.Render("Lock a seam to drop its protocol layer piece"))
	}

	cells := m.stack.RenderCells()
	flashRows := map[int]bool{}
	if m.stackFlashTick > 0 {
		for _, r := range m.stackFlashRows {
			flashRows[r] = true
		}
	}
	wellLeftPad := max(0, (innerW-22)/2)
	for y := 0; y < m.stack.H; y++ {
		var row strings.Builder
		if y == 0 {
			row.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color("240")).Render("▐"))
		} else {
			row.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color("238")).Render("▐"))
		}
		if flashRows[y] {
			row.WriteString(lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("231")).Background(lipgloss.Color("51")).Render(strings.Repeat("█", m.stack.W*2)))
		} else {
			for x := 0; x < m.stack.W; x++ {
				v := cells[y][x]
				glyph, col := "· ", "238"
				switch {
				case v == -1:
					glyph, col = "░░", "240"
				case v == 99:
					glyph, col = "▓▓", "160"
				case v > 0:
					glyph, col = "██", paletteColor(v)
				}
				row.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color(col)).Render(glyph))
			}
		}
		row.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color("240")).Render("▌"))
		add(strings.Repeat(" ", wellLeftPad) + row.String())
	}
	add(dim.Render(fmt.Sprintf("w rotate · a/d move · z soft · e drop · height %d/%d", m.stack.Height(), m.stack.H)))
	add(dim.Render(strings.Repeat("─", max(8, innerW))))

	// --- Byte Inspector ---
	if m.showInspector && m.cursor >= 0 && m.cursor < len(m.challenge.Raw) {
		val := m.challenge.Raw[m.cursor]
		add(bold.Foreground(lipgloss.Color("86")).Render("BYTE INSPECTOR"))
		add(dim.Render(plainTruncate(fmt.Sprintf("0x%02X dec%d hex0x%02X bin %04b %04b", m.cursor, m.cursor, val, val>>4, val&0x0F), innerW)))
		line := ""
		if m.cursor+2 <= len(m.challenge.Raw) {
			u16 := binary.BigEndian.Uint16(m.challenge.Raw[m.cursor : m.cursor+2])
			line += fmt.Sprintf("u16 0x%04X", u16)
		}
		if m.cursor+4 <= len(m.challenge.Raw) {
			u32 := binary.BigEndian.Uint32(m.challenge.Raw[m.cursor : m.cursor+4])
			line += fmt.Sprintf(" u32 0x%08X", u32)
		}
		if line != "" {
			add(dim.Render(plainTruncate(line, innerW)))
		}
		if f, ok := m.fieldAtCursor(); ok {
			add(lipgloss.NewStyle().Foreground(lipgloss.Color("252")).Render("▸ " + plainTruncate(f.Name, max(8, innerW-4))))
			add(dim.Render("  " + plainTruncate(f.Value, max(8, innerW-2))))
		}
	} else if !m.showInspector {
		add(bold.Foreground(lipgloss.Color("244")).Render("BYTE INSPECTOR HIDDEN"))
		add(dim.Render("Blind exam mode — press B to reveal"))
	}
	add(dim.Render(strings.Repeat("─", max(8, innerW))))

	// --- Hint / radar line (optional) ---
	if m.radarTicks > 0 && m.radarText != "" {
		add(lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("117")).Render(plainTruncate(m.radarText, innerW)))
	} else if m.hintLevel > 0 && !m.cleared && m.hintLevel <= len(m.challenge.Layers) {
		hint := m.challenge.Layers[m.hintLevel-1].SeamHint
		for i, ln := range wrapPlain(hint, innerW) {
			if i >= 2 {
				break
			}
			add(lipgloss.NewStyle().Foreground(lipgloss.Color("117")).Render("HINT: " + ln))
		}
	}

	// --- Feed / status notice ---
	add(bold.Foreground(lipgloss.Color("212")).Render("COMBAT FEED"))
	if len(m.toasts) > 0 {
		start := 0
		if len(m.toasts) > 4 {
			start = len(m.toasts) - 4
		}
		for _, t := range m.toasts[start:] {
			add(lipgloss.NewStyle().Foreground(lipgloss.Color(t.color)).Render(plainTruncate(t.text, innerW)))
		}
	}
	if m.statusNotice != "" {
		for _, ln := range wrapPlain(m.statusNotice, innerW) {
			add(dim.Render(ln))
		}
	}

	// Wrap to the inner width first, then trim so the pane border never
	// overflows when a long hint/status wraps onto extra visual lines.
	wrapped := lipgloss.NewStyle().Width(max(8, innerW)).Render(strings.Join(lines, "\n"))
	return clipLines(wrapped, max(innerH, 12))
}

func colorName(c int) string {
	switch c {
	case 1:
		return "cyan"
	case 2:
		return "aqua"
	case 3:
		return "amber"
	case 4:
		return "orange"
	case 5:
		return "violet"
	case 6:
		return "pink"
	case 7:
		return "green"
	case 8:
		return "teal"
	case 9:
		return "blue"
	case 10:
		return "grey"
	case 99:
		return "corrupt"
	default:
		return "block"
	}
}

func (m Model) fieldAtCursor() (FieldInfo, bool) {
	for _, f := range m.allFields {
		if m.cursor >= f.Offset && m.cursor < f.End() {
			return f, true
		}
	}
	return FieldInfo{}, false
}

func (m Model) renderFooter(width int) string {
	badgeText := "[HUNT]"
	badgeColor := "86"
	help := "arrows/hjkl move · Space/S lock · f atlas · v quiz · H hint · r radar · a/d/w/z/e stack · ? help · q quit"
	if m.mode == ModeFields {
		badgeText = "[QUIZ]"
		badgeColor = "212"
		help = "type answer · Enter grade · ? highlight bytes · ↑↓ select · Esc return"
	} else if m.overlay == OverlayAtlas {
		badgeText = "[ATLAS]"
		badgeColor = "212"
		help = "↑↓ scroll fields · y tshark filter · Y raw hex · Esc close"
	} else if m.cleared {
		badgeText = "[CLEAN]"
		badgeColor = "82"
		help = "Enter/space next packet · f Field Atlas · v Field Quiz · q quit"
	} else if m.overlay == OverlayPause {
		badgeText = "[PAUSE]"
		badgeColor = "220"
		help = "Esc/p resume · R restart run · q quit"
	}
	if width < 118 && m.overlay == OverlayNone && m.mode != ModeFields && !m.cleared {
		help = "hjkl move · Space/S lock · f atlas · v quiz · H hint · r radar · ? help · q quit"
	}
	badge := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("16")).Background(lipgloss.Color(badgeColor)).Render(" " + badgeText + " ")
	body := lipgloss.NewStyle().Foreground(lipgloss.Color("248")).Render(" " + help)
	line := badge + body
	if lipgloss.Width(line) < width {
		line += strings.Repeat(" ", width-lipgloss.Width(line))
	}
	return plainTruncateANSI(line, width)
}

// plainTruncateANSI is only used as a hard safety cap; lipgloss width is used
// when available.
func plainTruncateANSI(s string, width int) string {
	if lipgloss.Width(s) <= width {
		return s
	}
	return s
}

func (m Model) renderAtlasModal(innerW, innerH int) string {
	var b strings.Builder
	dim := lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	bold := lipgloss.NewStyle().Bold(true)

	rows := max(5, innerH-6)
	top := m.atlasTop
	if m.atlasCur < top {
		top = m.atlasCur
	}
	if m.atlasCur >= top+rows {
		top = m.atlasCur - rows + 1
	}
	if top < 0 {
		top = 0
	}

	cols := []int{6, 3, 6, 20, 19, 17, 20}
	tableW := 0
	for _, w := range cols {
		tableW += w
	}
	tableW += len(cols) - 1
	headerCells := []string{"OFF", "SZ", "LAYER", "FIELD", "VALUE", "HEX", "TSHARK"}
	b.WriteString(dim.Render(atlasRow(headerCells, cols)) + "\n")
	b.WriteString(dim.Render(strings.Repeat("─", min(innerW, tableW))) + "\n")
	if len(m.allFields) == 0 {
		b.WriteString(dim.Render("No decoded fields for this frame.") + "\n")
	}
	end := min(len(m.allFields), top+rows)
	for i := top; i < end; i++ {
		f := m.allFields[i]
		hexStr := f.HexBytes(m.challenge.Raw)
		cells := []string{
			fmt.Sprintf("%04X", f.Offset), fmt.Sprintf("%d", f.Length), f.Layer,
			f.Name, f.Value, hexStr, f.Tshark,
		}
		row := atlasRow(cells, cols)
		row = plainTruncate(row, innerW)
		if i == m.atlasCur {
			st := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("231")).Background(lipgloss.Color("24"))
			b.WriteString(st.Render(plainPadRight(row, min(innerW, tableW))) + "\n")
		} else {
			b.WriteString(row + "\n")
		}
	}
	// fill remaining rows so selected detail stays anchored
	for i := end; i < top+rows; i++ {
		b.WriteString("\n")
	}
	b.WriteString(dim.Render(strings.Repeat("─", min(innerW, tableW))) + "\n")
	if len(m.allFields) > 0 && m.atlasCur >= 0 && m.atlasCur < len(m.allFields) {
		f := m.allFields[m.atlasCur]
		b.WriteString(bold.Render(fmt.Sprintf("%s  [%s]  %d/%d", f.Name, f.Layer, m.atlasCur+1, len(m.allFields))) + "\n")
		for i, ln := range wrapPlain(f.Explain, innerW) {
			if i >= 2 {
				break
			}
			b.WriteString(ln + "\n")
		}
		b.WriteString(dim.Render(fmt.Sprintf("filter: %s   raw: %s", f.Tshark, plainTruncate(f.HexBytes(m.challenge.Raw), max(10, innerW-4)))) + "\n")
	}
	return clipLines(b.String(), innerH)
}

func atlasRow(cells []string, widths []int) string {
	parts := make([]string, len(widths))
	for i, w := range widths {
		cell := ""
		if i < len(cells) {
			cell = cells[i]
		}
		parts[i] = plainPadRight(plainTruncate(cell, w), w)
	}
	return strings.Join(parts, " ")
}

func (m Model) renderHelpModal(innerW, innerH int) string {
	var b strings.Builder
	bold := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("86"))
	dim := lipgloss.NewStyle().Foreground(lipgloss.Color("244"))

	b.WriteString(bold.Render("HOW TO PLAY") + "\n")
	lines := []string{
		"1. Read the raw packet bytes. Each protocol header boundary is a SEAM.",
		"2. Move the cursor over a seam and press Space/S/Enter to lock it.",
		"3. Wrong seam = checksum failure (hull damage, combo reset, garbage row). Clean carves take no damage.",
		"4. Every locked seam drops a protocol-shaped tetromino into LAYER STACK.",
		"5. Steer falling pieces with a/d (move), w (rotate), z (soft drop), e (hard drop).",
		"6. Fill complete rows to clear them for combo points — don't let the stack top out.",
		"7. Each packet has a BREACH timer — carve every seam before it fires or take damage.",
		"8. Decay adds garbage rows on its own clock; both threats stop when the packet is carved clean.",
		"9. Row clues on the right of the hex dump (⚑N) show seams left in that 16-byte row.",
		"10. f = Field Atlas (every field in the packet) · v = Field Quiz (type decoded values).",
		"11. H = layer hint · r = radar distance to nearest unfound seam · B = blind exam mode.",
	}
	for _, ln := range lines {
		for _, w := range wrapPlain(ln, innerW) {
			b.WriteString(w + "\n")
		}
	}
	b.WriteString("\n" + bold.Render("SCORING") + "\n")
	scoring := []string{
		"Seam lock: 100 × combo multiplier   Field decode: 250 × multiplier",
		"Packet clean: 500 × level (+250 no mistakes, +250 no hints)",
		"Line clear: 500 × level × rows² (DOUBLE/TRIPLE/TETRIS!)",
		"Combo increments on every correct seam/field; mistakes and wrong flags reset it.",
	}
	for _, ln := range scoring {
		for _, w := range wrapPlain(ln, innerW) {
			b.WriteString(dim.Render(w) + "\n")
		}
	}
	b.WriteString("\n" + bold.Render("TELEMETRY TIE-IN") + "\n")
	tel := []string{
		"Every packet clear/fail, field answer, hint, radar scan, and run summary is sent to ~/.gym/telemetry.yaml.",
		"Weak topics (for example ipv6, tcp-options, fragmentation, vlan) become ADAPTIVE focus packets.",
		"Then run: gymctl telemetry gx-ia · gymctl readiness gx-ia · gymctl cheatsheet gx-ia",
	}
	if len(m.cfg.AdaptiveTags) > 0 {
		tel = append(tel, "Active telemetry focus queue: "+strings.Join(m.cfg.AdaptiveTags, ", "))
	}
	for _, ln := range tel {
		for _, w := range wrapPlain(ln, innerW) {
			b.WriteString(dim.Render(w) + "\n")
		}
	}
	return clipLines(b.String(), innerH)
}

func (m Model) renderPauseModal(innerW, innerH int) string {
	var b strings.Builder
	bold := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("220"))
	dim := lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	b.WriteString(bold.Render("SYSTEM PAUSED") + "\n\n")
	fmt.Fprintf(&b, "Score %d · Level %d · Packets %d · Best combo %d\n", m.score, m.level, m.packetsDone, m.bestCombo)
	fmt.Fprintf(&b, "Hull %d/%d · Damage %d · Breaches %d · Wrong flags %d · Hints %d\n", m.hull, m.maxHull, m.damageTaken, m.breaches, m.wrongFlags, m.hintsUsed)
	if m.adaptive != "" {
		fmt.Fprintf(&b, "Adaptive focus: %s\n", m.adaptive)
	}
	b.WriteString("\n" + dim.Render("Esc/p/Enter resume · R restart run · q quit") + "\n")
	if len(m.challenge.TrueSeams) > 0 {
		b.WriteString(dim.Render(fmt.Sprintf("Packet: %s (%d seams)", m.challenge.Title, len(m.challenge.TrueSeams))) + "\n")
	}
	return clipLines(b.String(), innerH)
}

func (m Model) renderQuizModal(innerW, innerH int) string {
	var b strings.Builder
	bold := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("212"))
	dim := lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	green := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("82"))
	red := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("196"))

	answered := 0
	correct := 0
	for _, ok := range m.fieldResults {
		answered++
		if ok {
			correct++
		}
	}
	fmt.Fprintf(&b, "%s  %d/%d answered · %d correct\n", bold.Render("FIELD QUIZ"), answered, len(m.challenge.Fields), correct)
	b.WriteString(dim.Render(strings.Repeat("─", min(innerW, 74))) + "\n")
	if len(m.challenge.Fields) == 0 {
		return clipLines(b.String()+"No field questions for this frame.\n", innerH)
	}
	// Show up to 5 questions around the cursor.
	start := 0
	if m.fieldCursor > 2 {
		start = m.fieldCursor - 2
	}
	end := min(len(m.challenge.Fields), start+5)
	if end-start < 5 && start > 0 {
		start = max(0, end-5)
	}
	for i := start; i < end; i++ {
		f := m.challenge.Fields[i]
		prefix := "  "
		if i == m.fieldCursor {
			prefix = "▸ "
		}
		badge := "[ ]"
		if res, ok := m.fieldResults[i]; ok {
			if res {
				badge = green.Render("[✓]")
			} else {
				badge = red.Render("[✗]")
			}
		}
		prompt := plainTruncate(f.Prompt, max(12, innerW-14))
		fmt.Fprintf(&b, "%s%s %s\n", prefix, badge, prompt)
		if res, ok := m.fieldResults[i]; ok {
			for j, ln := range wrapPlain(f.Explain, max(12, innerW-6)) {
				if j >= 1 {
					break
				}
				if res {
					b.WriteString(green.Render("      ✓ "+ln) + "\n")
				} else {
					b.WriteString(red.Render("      ✗ expected "+f.Expected[0]+" — "+ln) + "\n")
				}
			}
		}
	}
	cur := m.challenge.Fields[m.fieldCursor]
	b.WriteString("\n" + bold.Render("Q: "+plainTruncate(cur.Prompt, max(12, innerW-4))) + "\n")
	if _, answeredCur := m.fieldResults[m.fieldCursor]; answeredCur {
		b.WriteString(dim.Render("answered: "+plainTruncate(cur.Explain, max(12, innerW-12))) + "\n")
	}
	b.WriteString(dim.Render("bytes 0x"+fmt.Sprintf("%02X", cur.ByteStart)+"..0x"+fmt.Sprintf("%02X", max(cur.ByteStart, cur.ByteEnd-1))+"  (? highlights in hex dump)") + "\n")
	answer := m.fieldInput
	if answer == "" {
		answer = "▏"
	} else {
		answer += "█"
	}
	b.WriteString("\n" + lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("231")).Background(lipgloss.Color("237")).Width(min(innerW, 60)).Render(" answer> "+answer) + "\n")
	return clipLines(b.String(), innerH)
}

var seamSweepArt = []string{
	" ███████ ███████  █████  ███    ███ ███████ ██     ██ ███████ ███████ ██████ ",
	" ██      ██      ██   ██ ████  ████ ██      ██     ██ ██      ██      ██   ██",
	" ███████ █████   ███████ ██ ████ ██ ███████ ██  █  ██ █████   █████   ██████ ",
	"      ██ ██      ██   ██ ██  ██  ██      ██ ██  ███ ██ ██      ██      ██   ",
	" ███████ ███████ ██   ██ ██      ██ ███████  ███ ███  ███████ ███████ ██     ",
}

func (m Model) renderIntro(w, h int) string {
	dim := lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	artColors := []string{"51", "45", "39", "33", "27"}
	var artLines []string
	for i, ln := range seamSweepArt {
		st := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(artColors[min(i, len(artColors)-1)]))
		artLines = append(artLines, st.Render(ln))
	}
	sub := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("220")).Render("HEX PACKET ARCADE  //  TETRIS × MINESWEEPER × BYTE-LEVEL PROTOCOL SURGERY")
	var info strings.Builder
	info.WriteString(lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("86")).Render("MISSION") + "\n")
	info.WriteString("Read the raw packet. Lock every protocol header seam before decay floods the stack.\n")
	info.WriteString("Each correct seam spawns a protocol-shaped tetromino in the LAYER STACK. Steer pieces, clear rows, bank combos.\n")
	info.WriteString("Carving the packet clean stops its BREACH timer and decay — mistakes cost HULL. Press f for the Field Atlas of every decoded field.\n\n")
	info.WriteString(lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("86")).Render("CONTROLS") + "\n")
	info.WriteString("arrows/hjkl move cursor · Space/S lock seam · a/d/w/z/e steer falling layer piece\n")
	info.WriteString("f Field Atlas · v Field Quiz · H hint · r radar · B blind mode · ? help · q quit\n\n")
	info.WriteString(lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("117")).Render("LEARNING TELEMETRY") + "\n")
	if len(m.cfg.AdaptiveTags) > 0 {
		info.WriteString("Adaptive focus from ~/.gym/telemetry.yaml: " + strings.Join(m.cfg.AdaptiveTags, ", ") + "\n")
	} else {
		info.WriteString("No weak topics yet — after this run, telemetry shapes adaptive packets and cheat sheets.\n")
	}
	modeLine := "topics: " + m.cfg.Topic
	if len(m.cfg.PCAPFrames) > 0 {
		modeLine = fmt.Sprintf("pcap: %d frames (%s)", len(m.cfg.PCAPFrames), m.cfg.PCAPPath)
	} else {
		modeLine += fmt.Sprintf(" · seed %d", m.seed)
	}
	if m.cfg.BestScore > 0 {
		modeLine += fmt.Sprintf(" · best %d", m.cfg.BestScore)
	}
	info.WriteString(dim.Render(modeLine) + "\n")

	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("86")).
		Background(lipgloss.Color("235")).
		Width(min(96, w-8)).
		Padding(1, 2).
		Render(info.String())

	promptColor := "220"
	if (m.introTicks/8)%2 == 1 {
		promptColor = "82"
	}
	prompt := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(promptColor)).Render("▶ PRESS SPACE / ENTER TO JACK IN ◀")
	contentLines := []string{
		"",
		"",
		strings.Join(artLines, "\n"),
		lipgloss.NewStyle().Width(78).Align(lipgloss.Center).Render(sub),
		"",
		box,
		"",
		lipgloss.NewStyle().Width(w).Align(lipgloss.Center).Render(prompt),
		"",
	}
	content := strings.Join(contentLines, "\n")
	return lipgloss.NewStyle().Width(w).Align(lipgloss.Center).Render(content)
}

func (m Model) renderGameOver(w, h int) string {
	panicStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("231")).Background(lipgloss.Color("160")).Padding(0, 2)
	reason := m.gameOverReason
	if reason == "" {
		reason = "SIGNAL LOST"
	}
	title := "SEAMSWEEP // PACKET LOST"
	if m.packetsDone > 0 && reason == "STACK OVERFLOW" {
		title = "SEAMSWEEP // STACK OVERFLOW"
	}
	var b strings.Builder
	b.WriteString(lipgloss.NewStyle().Width(w).Align(lipgloss.Center).Render(panicStyle.Render(title)) + "\n\n")

	scoreLine := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("220")).Render(fmt.Sprintf("FINAL SCORE  %06d", m.score))
	bestLine := lipgloss.NewStyle().Foreground(lipgloss.Color("250")).Render(fmt.Sprintf("BEST %06d", m.bestScore))
	if m.newBest {
		bestLine = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("82")).Render("★ NEW HIGH SCORE ★")
	}
	acc := 0
	if m.fieldAsked > 0 {
		acc = (m.fieldRight * 100) / m.fieldAsked
	}
	bestMult := 1 + m.bestCombo/2
	if bestMult > 12 {
		bestMult = 12
	}
	stats := []string{
		scoreLine + "   " + bestLine,
		"",
		fmt.Sprintf("  Why            %s", reason),
		fmt.Sprintf("  Packets clean  %d   ·   Level reached  %d", m.packetsDone, m.level),
		fmt.Sprintf("  Best combo     ×%d  (%d chain)", bestMult, m.bestCombo),
		fmt.Sprintf("  Wrong seams    %d   ·   Hints/radar  %d", m.wrongFlags, m.hintsUsed),
		fmt.Sprintf("  Fields decoded %d/%d  (%d%%)", m.fieldRight, m.fieldAsked, acc),
		fmt.Sprintf("  Time           %ds  ·  seed %d", m.runStartElapsed(), m.seed),
	}
	if len(m.drilledTags) > 0 {
		tags := make([]string, 0, len(m.drilledTags))
		for t := range m.drilledTags {
			tags = append(tags, t)
		}
		sortStrings(tags)
		if len(tags) > 6 {
			tags = tags[:6]
		}
		stats = append(stats, "  Topics drilled "+strings.Join(tags, ", "))
	}
	stats = append(stats, "")
	stats = append(stats, "Telemetry saved to ~/.gym/telemetry.yaml — weak topics now bias adaptive packets.")
	stats = append(stats, "gymctl telemetry gx-ia · gymctl readiness gx-ia · gymctl cheatsheet gx-ia")
	stats = append(stats, "")
	stats = append(stats, lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("86")).Render("r / Enter = new run   ·   q = quit"))

	box := lipgloss.NewStyle().
		Border(lipgloss.DoubleBorder()).
		BorderForeground(lipgloss.Color("196")).
		Background(lipgloss.Color("235")).
		Width(min(84, w-8)).
		Padding(1, 2).
		Render(strings.Join(stats, "\n"))

	content := lipgloss.NewStyle().Width(w).Align(lipgloss.Center).Render(b.String() + box)
	lines := strings.Split(content, "\n")
	topPad := max(0, (h-len(lines))/2)
	if topPad > 0 {
		content = strings.Repeat("\n", topPad) + content
	}
	return content
}

func (m Model) runStartElapsed() int64 {
	return int64(time.Since(m.runStart).Seconds())
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

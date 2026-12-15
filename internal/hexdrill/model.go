package hexdrill

import (
	"encoding/binary"
	"fmt"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

type Mode int

const (
	ModeSeams Mode = iota
	ModeFields
)

// Config configures the Bubble Tea hex seam-finder & field-extractor TUI.
type Config struct {
	Topic       string
	InitialSeed int64
	PCAPPath    string
	PCAPFrames  [][]byte
	BlindMode   bool // Hides byte/bit inspector initially
	OnResult    func(ch *PacketChallenge, passed bool, stage string, elapsedSec int64, failedNotes []string)
}

type Model struct {
	cfg           Config
	width         int
	height        int
	mode          Mode
	seed          int64
	pcapIdx       int
	challenge     *PacketChallenge
	cursor        int
	placedSeams   map[int]bool
	graded        bool
	lastGrade     SeamGrade
	hintLevel     int
	showInspector bool
	roundStart    time.Time
	statusNotice  string

	// Field extraction sub-mode
	fieldCursor   int
	fieldInput    string
	fieldResults  map[int]bool // true = correct, false = wrong
	fieldHints    map[int]bool // highlights field bytes
	fieldsChecked bool

	// Session totals
	roundsPassed int
	roundsTotal  int
}

func NewModel(cfg Config) Model {
	seed := cfg.InitialSeed
	if seed == 0 {
		seed = time.Now().UnixNano() % 100000
		if seed <= 0 {
			seed = 42
		}
	}
	m := Model{
		cfg:           cfg,
		mode:          ModeSeams,
		seed:          seed,
		showInspector: !cfg.BlindMode,
	}
	m.loadCurrentPacket()
	return m
}

func (m *Model) loadCurrentPacket() {
	if len(m.cfg.PCAPFrames) > 0 {
		if m.pcapIdx < 0 {
			m.pcapIdx = len(m.cfg.PCAPFrames) - 1
		} else if m.pcapIdx >= len(m.cfg.PCAPFrames) {
			m.pcapIdx = 0
		}
		title := fmt.Sprintf("PCAP Packet #%d/%d", m.pcapIdx+1, len(m.cfg.PCAPFrames))
		m.challenge = DissectEthernetFrame(m.cfg.PCAPFrames[m.pcapIdx], title, int64(m.pcapIdx+1))
	} else {
		m.challenge = Generate(m.cfg.Topic, m.seed)
	}
	m.cursor = 0
	m.placedSeams = map[int]bool{}
	m.graded = false
	m.lastGrade = SeamGrade{}
	m.hintLevel = 0
	m.roundStart = time.Now()
	m.fieldCursor = 0
	m.fieldInput = ""
	m.fieldResults = map[int]bool{}
	m.fieldHints = map[int]bool{}
	m.fieldsChecked = false
	m.statusNotice = fmt.Sprintf("Mark %d protocol seam(s) with s/Space, then press c to grade", len(m.challenge.TrueSeams))
}

func (m Model) Init() tea.Cmd {
	return nil
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	if key == "ctrl+c" {
		return m, tea.Quit
	}
	if m.mode == ModeFields {
		return m.handleFieldKey(msg)
	}

	rawLen := len(m.challenge.Raw)
	if rawLen == 0 {
		if key == "q" {
			return m, tea.Quit
		}
		return m, nil
	}

	switch key {
	case "q", "esc":
		return m, tea.Quit
	case "h", "left":
		if m.cursor > 0 {
			m.cursor--
		}
	case "l", "right":
		if m.cursor < rawLen-1 {
			m.cursor++
		}
	case "k", "up":
		if m.cursor >= 16 {
			m.cursor -= 16
		}
	case "j", "down":
		if m.cursor+16 < rawLen {
			m.cursor += 16
		} else {
			m.cursor = rawLen - 1
		}
	case "w":
		m.cursor = min(rawLen-1, m.cursor+4)
	case "b":
		m.cursor = max(0, m.cursor-4)
	case "0":
		m.cursor = (m.cursor / 16) * 16
	case "$":
		m.cursor = min(rawLen-1, (m.cursor/16)*16+15)
	case "g":
		m.cursor = 0
	case "G":
		m.cursor = rawLen - 1
	case "s", "space", "enter":
		if m.cursor == 0 {
			m.statusNotice = "Byte 0x00 is always frame start — mark where each NEXT protocol layer begins"
			return m, nil
		}
		if m.placedSeams[m.cursor] {
			delete(m.placedSeams, m.cursor)
			m.statusNotice = fmt.Sprintf("Removed seam at 0x%02X (%d)", m.cursor, m.cursor)
		} else {
			m.placedSeams[m.cursor] = true
			m.statusNotice = fmt.Sprintf("Marked seam at 0x%02X (%d) — %d/%d placed", m.cursor, m.cursor, len(m.placedSeams), len(m.challenge.TrueSeams))
		}
		m.graded = false
	case "x":
		m.placedSeams = map[int]bool{}
		m.graded = false
		m.statusNotice = "Cleared all seam markers"
	case "c":
		m.gradeSeams()
	case "H":
		if m.hintLevel < len(m.challenge.Layers) {
			m.hintLevel++
			layer := m.challenge.Layers[m.hintLevel-1]
			m.statusNotice = fmt.Sprintf("Hint L%d: %s", m.hintLevel, layer.SeamHint)
		} else {
			m.statusNotice = "All layer hints shown — press c to grade"
		}
	case "B":
		m.showInspector = !m.showInspector
		if m.showInspector {
			m.statusNotice = "Byte/Bit Inspector ON"
		} else {
			m.statusNotice = "Blind Exam Mode (Byte Inspector hidden)"
		}
	case "y":
		return m.yankHexSelection(false)
	case "Y":
		return m.yankHexSelection(true)
	case "f", "tab":
		if len(m.challenge.Fields) == 0 {
			m.statusNotice = "No field-extraction questions for this frame"
			return m, nil
		}
		m.mode = ModeFields
		m.statusNotice = "Field Mode: type value, Enter grades, ? highlights bytes, Esc returns to Seams"
	case "n":
		if len(m.cfg.PCAPFrames) > 0 {
			m.pcapIdx++
		} else {
			m.seed++
		}
		m.loadCurrentPacket()
	case "p":
		if len(m.cfg.PCAPFrames) > 0 {
			m.pcapIdx--
		} else if m.seed > 1 {
			m.seed--
		}
		m.loadCurrentPacket()
	}
	return m, nil
}

func (m *Model) gradeSeams() {
	m.lastGrade = GradeSeams(m.placedSeams, m.challenge.TrueSeams)
	m.graded = true
	m.roundsTotal++
	if m.lastGrade.Passed {
		m.roundsPassed++
		m.statusNotice = fmt.Sprintf("PERFECT! All %d seams exact — press f for Field Extraction or n for next packet", len(m.challenge.TrueSeams))
	} else {
		m.statusNotice = fmt.Sprintf("Seam diff: %d matched · %d missed · %d extra — inspect layer math on right",
			len(m.lastGrade.Matched), len(m.lastGrade.Missed), len(m.lastGrade.Extra))
	}

	if m.cfg.OnResult != nil {
		elapsed := int64(time.Since(m.roundStart).Seconds())
		var failed []string
		for _, off := range m.lastGrade.Missed {
			failed = append(failed, fmt.Sprintf("missed_seam_0x%02x", off))
		}
		for _, off := range m.lastGrade.Extra {
			failed = append(failed, fmt.Sprintf("extra_seam_0x%02x", off))
		}
		m.cfg.OnResult(m.challenge, m.lastGrade.Passed, "seams", elapsed, failed)
	}
}

func (m Model) handleFieldKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	switch key {
	case "esc", "tab":
		m.mode = ModeSeams
		m.statusNotice = "Back to Seam Mode"
		return m, nil
	case "up":
		if m.fieldCursor > 0 {
			m.fieldCursor--
			m.fieldInput = ""
		}
		return m, nil
	case "down":
		if m.fieldCursor < len(m.challenge.Fields)-1 {
			m.fieldCursor++
			m.fieldInput = ""
		}
		return m, nil
	case "?":
		m.fieldHints[m.fieldCursor] = true
		f := m.challenge.Fields[m.fieldCursor]
		m.cursor = f.ByteStart
		m.statusNotice = fmt.Sprintf("Highlighted bytes 0x%02X..0x%02X for question #%d", f.ByteStart, max(f.ByteStart, f.ByteEnd-1), m.fieldCursor+1)
		return m, nil
	case "backspace":
		if len(m.fieldInput) > 0 {
			m.fieldInput = m.fieldInput[:len(m.fieldInput)-1]
		}
		return m, nil
	case "space":
		m.fieldInput += " "
		return m, nil
	case "enter":
		if m.fieldCursor < len(m.challenge.Fields) {
			f := m.challenge.Fields[m.fieldCursor]
			ok := CheckFieldAnswer(f, m.fieldInput)
			m.fieldResults[m.fieldCursor] = ok
			m.fieldHints[m.fieldCursor] = true
			m.cursor = f.ByteStart
			if ok {
				m.statusNotice = fmt.Sprintf("✓ Correct! %s", f.Explain)
			} else {
				m.statusNotice = fmt.Sprintf("✗ Expected %s — %s", f.Expected[0], f.Explain)
			}
			m.fieldInput = ""
			if m.fieldCursor < len(m.challenge.Fields)-1 {
				m.fieldCursor++
			}
			if len(m.fieldResults) == len(m.challenge.Fields) && !m.fieldsChecked {
				m.fieldsChecked = true
				allOK := true
				var failed []string
				for i, q := range m.challenge.Fields {
					if !m.fieldResults[i] {
						allOK = false
						failed = append(failed, q.Prompt)
					}
				}
				if m.cfg.OnResult != nil {
					m.cfg.OnResult(m.challenge, allOK, "fields", int64(time.Since(m.roundStart).Seconds()), failed)
				}
			}
		}
		return m, nil
	default:
		if msg.Text != "" {
			m.fieldInput += msg.Text
		}
	}
	return m, nil
}

func (m Model) View() tea.View {
	w, h := m.width, m.height
	if w < 80 {
		w = 116
	}
	if h < 20 {
		h = 34
	}

	header := m.renderHeader(w)
	bodyH := h - 4
	if bodyH < 12 {
		bodyH = 12
	}

	leftW := 78
	if w < 118 {
		leftW = max(76, (w*62)/100)
	}
	rightW := w - leftW - 4
	if rightW < 28 {
		rightW = 28
	}

	hexPane := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("86")).
		Width(leftW).
		Height(bodyH).
		Padding(0, 1).
		Render(m.renderHexDump(leftW - 4))

	rightBorder := lipgloss.Color("220")
	if m.mode == ModeFields {
		rightBorder = lipgloss.Color("212")
	}
	inspectorPane := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(rightBorder).
		Width(rightW).
		Height(bodyH).
		Padding(0, 1).
		Render(m.renderSidePanel(rightW-4, bodyH-2))

	body := lipgloss.JoinHorizontal(lipgloss.Top, hexPane, inspectorPane)
	footer := m.renderFooter(w)

	v := tea.NewView(header + "\n" + body + "\n" + footer)
	v.AltScreen = true
	v.WindowTitle = "gymctl hex — " + m.challenge.Title

	// Bubble Tea v2.3 native terminal progress bar (OSC 9;4) & program status (OSC 7501).
	totalSeams := len(m.challenge.TrueSeams)
	if m.graded {
		if m.lastGrade.Passed {
			v.ProgressBar = tea.NewProgressBar(tea.ProgressBarDefault, 100)
			v.ProgramStatus = &tea.ProgramStatus{State: tea.ProgramStateDone, App: "gymctl-hex", Title: m.challenge.Title, Message: "All seams exact"}
		} else {
			pct := 10
			if totalSeams > 0 {
				pct = max(10, (len(m.lastGrade.Matched)*100)/totalSeams)
			}
			v.ProgressBar = tea.NewProgressBar(tea.ProgressBarError, pct)
			v.ProgramStatus = &tea.ProgramStatus{State: tea.ProgramStateIdle, App: "gymctl-hex", Title: m.challenge.Title, Message: "Seam diff"}
		}
	} else if totalSeams > 0 {
		pct := min(100, (len(m.placedSeams)*100)/totalSeams)
		v.ProgressBar = tea.NewProgressBar(tea.ProgressBarDefault, pct)
		v.ProgramStatus = &tea.ProgramStatus{State: tea.ProgramStateIdle, App: "gymctl-hex", Title: m.challenge.Title}
	}
	return v
}

func (m Model) yankHexSelection(asFilter bool) (tea.Model, tea.Cmd) {
	if asFilter {
		filter := layerTsharkFilter(m.layerAt(m.cursor))
		m.statusNotice = "Yanked tshark filter (OSC 52): " + filter
		return m, tea.SetClipboard(filter)
	}
	if m.graded {
		if l := m.layerAt(m.cursor); l != nil && l.End <= len(m.challenge.Raw) {
			var parts []string
			for _, b := range m.challenge.Raw[l.Start:l.End] {
				parts = append(parts, fmt.Sprintf("%02x", b))
			}
			hexStr := strings.Join(parts, " ")
			m.statusNotice = fmt.Sprintf("Yanked %s hex (%dB) to clipboard (OSC 52)", l.Short, l.End-l.Start)
			return m, tea.SetClipboard(hexStr)
		}
	}
	if m.cursor >= 0 && m.cursor < len(m.challenge.Raw) {
		clip := fmt.Sprintf("0x%02X", m.cursor)
		m.statusNotice = fmt.Sprintf("Yanked offset %s (dec %d) to clipboard (OSC 52)", clip, m.cursor)
		return m, tea.SetClipboard(clip)
	}
	return m, nil
}

func layerTsharkFilter(l *Layer) string {
	if l == nil {
		return "frame"
	}
	switch l.Short {
	case "ETH":
		return "eth"
	case "VLAN":
		return "vlan"
	case "IPv4":
		if strings.Contains(l.Name, "options") {
			return "ip.hdr_len > 20"
		}
		return "ip"
	case "IPv6":
		return "ipv6"
	case "EXT":
		return "ipv6.nxt == 0 || ipv6.nxt == 43 || ipv6.nxt == 60"
	case "FRAG6":
		return "ipv6.fraghdr"
	case "TCP":
		return "tcp"
	case "UDP":
		return "udp"
	case "ICMP":
		return "icmp"
	case "ICMP6":
		return "icmpv6"
	default:
		return "data"
	}
}

func (m Model) renderHeader(width int) string {
	modeLabel := "SEAM HUNT"
	if m.mode == ModeFields {
		modeLabel = "FIELD EXTRACT"
	} else if m.graded {
		if m.lastGrade.Passed {
			modeLabel = "GRADED PASS"
		} else {
			modeLabel = "GRADED DIFF"
		}
	}
	score := ""
	if m.roundsTotal > 0 {
		score = fmt.Sprintf("  |  score %d/%d", m.roundsPassed, m.roundsTotal)
	}
	bar := fmt.Sprintf(" gymctl hex  |  %s  |  seed %d  |  %d bytes  |  [%s]%s",
		m.challenge.Title, m.challenge.Seed, len(m.challenge.Raw), modeLabel, score)
	return lipgloss.NewStyle().
		Bold(true).
		Foreground(lipgloss.Color("230")).
		Background(lipgloss.Color("62")).
		Width(width).
		Render(bar)
}

func (m Model) renderHexDump(innerW int) string {
	var b strings.Builder
	hdr := lipgloss.NewStyle().Foreground(lipgloss.Color("244")).Render("Off   00 01 02 03 04 05 06 07  08 09 0A 0B 0C 0D 0E 0F  ASCII")
	b.WriteString(hdr + "\n")
	b.WriteString(strings.Repeat("─", min(innerW, 73)) + "\n")

	// Sorted user-placed seams so we can color segments dynamically before grading.
	userSeams := sortedMapKeys(m.placedSeams)
	segmentPalette := []string{"39", "220", "177", "82", "51", "209", "252"}

	// Active highlighted field range if in Field Mode + hinted/answered.
	hlStart, hlEnd := -1, -1
	if m.mode == ModeFields && m.fieldCursor < len(m.challenge.Fields) && m.fieldHints[m.fieldCursor] {
		hlStart = m.challenge.Fields[m.fieldCursor].ByteStart
		hlEnd = m.challenge.Fields[m.fieldCursor].ByteEnd
	}

	raw := m.challenge.Raw
	for row := 0; row < len(raw); row += 16 {
		b.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color("244")).Render(fmt.Sprintf("%04X  ", row)))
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
			cellText := fmt.Sprintf("%02x", val)
			isSeam := m.placedSeams[off]
			isTrueSeam := containsInt(m.challenge.TrueSeams, off)

			// Pick byte color from true layer if graded, else from user's placed segments.
			colorCode := "252"
			if m.graded {
				if l := m.layerAt(off); l != nil {
					colorCode = l.Color
				}
			} else {
				seg := 0
				for _, s := range userSeams {
					if off >= s {
						seg++
					}
				}
				colorCode = segmentPalette[seg%len(segmentPalette)]
			}

			st := lipgloss.NewStyle().Foreground(lipgloss.Color(colorCode))
			if off >= hlStart && off < hlEnd {
				st = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("231")).Background(lipgloss.Color("125"))
			}
			if m.graded && isTrueSeam && isSeam {
				st = st.Underline(true).Bold(true)
			} else if m.graded && isTrueSeam && !isSeam {
				st = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("231")).Background(lipgloss.Color("166"))
			} else if m.graded && !isTrueSeam && isSeam {
				st = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("231")).Background(lipgloss.Color("160"))
			} else if isSeam {
				st = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("16")).Background(lipgloss.Color("226"))
			}

			if off == m.cursor {
				st = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("16")).Background(lipgloss.Color("86"))
			}

			sep := " "
			if col == 15 {
				sep = ""
			}
			b.WriteString(st.Render(cellText) + sep)

			ch := '.'
			if val >= 0x20 && val <= 0x7e {
				ch = rune(val)
			}
			if off == m.cursor {
				ascii.WriteString(lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("16")).Background(lipgloss.Color("86")).Render(string(ch)))
			} else {
				ascii.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color(colorCode)).Render(string(ch)))
			}
		}

		b.WriteString("  " + ascii.String() + "\n")
	}

	b.WriteString("\n")
	if m.graded {
		b.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color("244")).Render("Legend: underline=matched seam · orange=missed seam · red=extra seam"))
	} else {
		b.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color("244")).Render("Legend: cyan=cursor · yellow=your seam · colors split at each seam you place"))
	}
	return b.String()
}

func (m Model) renderSidePanel(innerW, innerH int) string {
	var b strings.Builder

	if m.showInspector && m.cursor >= 0 && m.cursor < len(m.challenge.Raw) {
		val := m.challenge.Raw[m.cursor]
		prevSeam := 0
		for _, s := range sortedMapKeys(m.placedSeams) {
			if s <= m.cursor {
				prevSeam = s
			}
		}
		relOff := m.cursor - prevSeam
		b.WriteString(lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("86")).Render("Byte Inspector") + "\n")
		fmt.Fprintf(&b, "Offset: 0x%02X (dec %d · seam+%d)\n", m.cursor, m.cursor, relOff)
		fmt.Fprintf(&b, "Hex:    0x%02X  Dec: %d  Bin: %04b_%04b\n", val, val, val>>4, val&0x0F)
		fmt.Fprintf(&b, "Nibble: hi=%d (0x%X)  lo=%d (0x%X)\n", val>>4, val>>4, val&0x0F, val&0x0F)
		if m.cursor+2 <= len(m.challenge.Raw) {
			u16 := binary.BigEndian.Uint16(m.challenge.Raw[m.cursor : m.cursor+2])
			fmt.Fprintf(&b, "uint16: 0x%04X (%d)\n", u16, u16)
		}
		if m.cursor+4 <= len(m.challenge.Raw) {
			u32 := binary.BigEndian.Uint32(m.challenge.Raw[m.cursor : m.cursor+4])
			fmt.Fprintf(&b, "uint32: 0x%08X (%d)\n", u32, u32)
		}
		b.WriteString(strings.Repeat("─", max(10, innerW)) + "\n")
	} else if !m.showInspector {
		b.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color("244")).Render("Inspector hidden (Blind Exam Mode · press B to toggle)") + "\n")
		b.WriteString(strings.Repeat("─", max(10, innerW)) + "\n")
	}

	if m.mode == ModeFields {
		b.WriteString(lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("212")).Render("Field Extraction") + "\n")
		b.WriteString("Up/Down select · ? highlight bytes · Enter grade\n\n")
		for i, f := range m.challenge.Fields {
			prefix := "  "
			if i == m.fieldCursor {
				prefix = "▸ "
			}
			badge := "[ ]"
			if res, answered := m.fieldResults[i]; answered {
				if res {
					badge = lipgloss.NewStyle().Foreground(lipgloss.Color("82")).Render("[✓]")
				} else {
					badge = lipgloss.NewStyle().Foreground(lipgloss.Color("196")).Render("[✗]")
				}
			}
			fmt.Fprintf(&b, "%s%s %s\n", prefix, badge, f.Prompt)
			if _, answered := m.fieldResults[i]; answered {
				fmt.Fprintf(&b, "      %s\n", lipgloss.NewStyle().Foreground(lipgloss.Color("244")).Render(f.Explain))
			}
		}
		fmt.Fprintf(&b, "\nanswer> %s█\n", m.fieldInput)
		return b.String()
	}

	// Seams status & layer map.
	userSeams := sortedMapKeys(m.placedSeams)
	b.WriteString(lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("220")).Render(
		fmt.Sprintf("Seams (%d / %d placed)", len(userSeams), len(m.challenge.TrueSeams))) + "\n")
	if len(userSeams) == 0 {
		b.WriteString("  (none yet — move to header boundary & press s)\n")
	} else {
		var labels []string
		for _, off := range userSeams {
			labels = append(labels, fmt.Sprintf("0x%02X(%d)", off, off))
		}
		b.WriteString("  " + strings.Join(labels, ", ") + "\n")
	}

	if m.hintLevel > 0 && !m.graded {
		b.WriteString("\n" + lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("117")).Render("Hints:") + "\n")
		for i := 0; i < m.hintLevel && i < len(m.challenge.Layers); i++ {
			fmt.Fprintf(&b, "  • %s\n", m.challenge.Layers[i].SeamHint)
		}
	}

	if m.graded {
		b.WriteString("\n")
		if m.lastGrade.Passed {
			b.WriteString(lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("82")).Render("✓ ALL SEAMS EXACT") + "\n")
		} else {
			b.WriteString(lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("196")).Render("✗ SEAM MISMATCH") + "\n")
			if len(m.lastGrade.Missed) > 0 {
				fmt.Fprintf(&b, "  Missed: %s\n", formatOffsetList(m.lastGrade.Missed))
			}
			if len(m.lastGrade.Extra) > 0 {
				fmt.Fprintf(&b, "  Extra:  %s\n", formatOffsetList(m.lastGrade.Extra))
			}
		}
		b.WriteString("\n" + lipgloss.NewStyle().Bold(true).Render("True Protocol Layers:") + "\n")
		for _, l := range m.challenge.Layers {
			tag := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(l.Color)).Render(fmt.Sprintf("%-5s", l.Short))
			fmt.Fprintf(&b, " %s 0x%02X..0x%02X  %s\n", tag, l.Start, max(l.Start, l.End-1), l.Name)
		}
		b.WriteString("\nPress f for Field Extraction or n for next packet.\n")
	}

	_ = innerH
	return b.String()
}

func (m Model) renderFooter(width int) string {
	badge := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("86")).Render(" [SEAMS] ")
	help := "hjkl/wb move · s mark · c grade · f fields · y/Y yank · H hint · B blind · n next · q quit"
	if m.mode == ModeFields {
		badge = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("212")).Render(" [FIELDS] ")
		help = "Type answer · Enter grade · ? highlight bytes · Up/Down switch · Esc seams"
	}
	notice := ""
	if m.statusNotice != "" {
		notice = "  |  " + m.statusNotice
	}
	return badge + lipgloss.NewStyle().Foreground(lipgloss.Color("248")).Render(help+notice)
}

func (m Model) layerAt(off int) *Layer {
	for i := range m.challenge.Layers {
		l := &m.challenge.Layers[i]
		if off >= l.Start && off < l.End {
			return l
		}
	}
	return nil
}

func sortedMapKeys(m map[int]bool) []int {
	out := make([]int, 0, len(m))
	for k, v := range m {
		if v {
			out = append(out, k)
		}
	}
	sort.Ints(out)
	return out
}

func containsInt(list []int, target int) bool {
	for _, v := range list {
		if v == target {
			return true
		}
	}
	return false
}

func formatOffsetList(offs []int) string {
	parts := make([]string, 0, len(offs))
	for _, o := range offs {
		parts = append(parts, fmt.Sprintf("0x%02X(%d)", o, o))
	}
	return strings.Join(parts, ", ")
}

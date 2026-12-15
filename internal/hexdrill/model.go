package hexdrill

import (
	"fmt"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

type Mode int

const (
	ModeSeams Mode = iota
	ModeFields
)

// Screen selects the top-level game screen.
type Screen int

const (
	ScreenPlay Screen = iota
	ScreenIntro
	ScreenGameOver
)

// Overlay selects a floating modal over the play field.
type Overlay int

const (
	OverlayNone Overlay = iota
	OverlayAtlas
	OverlayHelp
	OverlayPause
)

// RunSummary captures the final state of one arcade run.
type RunSummary struct {
	Activity       string   `json:"activity,omitempty"`
	Score          int      `json:"score"`
	Hull           int      `json:"hull"`
	MaxHull        int      `json:"maxHull"`
	DamageTaken    int      `json:"damageTaken"`
	Breaches       int      `json:"breaches"`
	BestCombo      int      `json:"bestCombo"`
	PacketsCleared int      `json:"packetsCleared"`
	Level          int      `json:"level"`
	SeamsLocked    int      `json:"seamsLocked"`
	WrongFlags     int      `json:"wrongFlags"`
	HintsUsed      int      `json:"hintsUsed"`
	FieldsAnswered int      `json:"fieldsAnswered"`
	FieldsCorrect  int      `json:"fieldsCorrect"`
	ElapsedSeconds int64    `json:"elapsedSeconds"`
	NewBest        bool     `json:"newBest"`
	Reason         string   `json:"reason"`
	Seed           int64    `json:"seed"`
	Topic          string   `json:"topic"`
	Topics         []string `json:"topics,omitempty"`
	BlindMode      bool     `json:"blindMode,omitempty"`
	PCAP           bool     `json:"pcap,omitempty"`
}

// Config configures the Bubble Tea hex seam-finder & field-extractor TUI.
type Config struct {
	Activity     string
	StartMode    Mode
	Topic        string
	InitialSeed  int64
	PCAPPath     string
	PCAPFrames   [][]byte
	BlindMode    bool // Hides byte/bit inspector initially
	AdaptiveTags []string
	BestScore    int
	ShowIntro    bool
	OnResult     func(ch *PacketChallenge, passed bool, stage string, elapsedSec int64, failedNotes []string)
	OnHint       func(ch *PacketChallenge, kind string, level int)
	OnField      func(ch *PacketChallenge, f FieldChallenge, passed bool)
	OnRunEnd     func(summary RunSummary)
}

type tickMsg struct{}

type toast struct {
	text  string
	color string
	life  int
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

	// Session totals (legacy compatibility + arcade run state)
	roundsPassed int
	roundsTotal  int

	screen     Screen
	overlay    Overlay
	allFields  []FieldInfo
	atlasCur   int
	atlasTop   int
	frame      int
	roundIndex int
	adaptive   string // active adaptive focus tag label

	stack       Stack
	score       int
	bestScore   int
	combo       int
	bestCombo   int
	level       int
	hull        int
	maxHull     int
	damageTaken int
	breaches    int
	breachTicks int
	breachTotal int
	packetsDone int
	seamsLocked int
	wrongFlags  int
	hintsUsed   int
	scansUsed   int
	fieldAsked  int
	fieldRight  int
	newBest     bool

	cleared         bool
	completedReport bool
	roundMistakes   int
	decayTicks      int
	stackTicks      int
	runStart        time.Time
	runEnded        bool
	gameOverReason  string
	drilledTags     map[string]bool

	bursts         map[int]int // byte offset -> remaining flash ticks
	wrongSeams     map[int]bool
	toasts         []toast
	bannerText     string
	bannerColor    string
	bannerTicks    int
	radarText      string
	radarRow       int
	radarTicks     int
	stackFlashRows []int
	stackFlashTick int
	flashTicks     int
	flashColor     string
	shakeTicks     int
	introTicks     int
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
		width:         124,
		height:        36,
		mode:          ModeSeams,
		seed:          seed,
		showInspector: !cfg.BlindMode,
		screen:        ScreenPlay,
		overlay:       OverlayNone,
		bestScore:     cfg.BestScore,
		runStart:      time.Now(),
	}
	if cfg.ShowIntro {
		m.screen = ScreenIntro
	}
	m.resetRunState()
	m.loadCurrentPacket()
	return m
}

func (m *Model) resetRunState() {
	m.stack = NewStack(StackW, StackH, m.seed)
	m.score = 0
	m.combo = 0
	m.bestCombo = 0
	m.level = 1
	m.maxHull = 100
	m.hull = m.maxHull
	m.damageTaken = 0
	m.breaches = 0
	m.packetsDone = 0
	m.seamsLocked = 0
	m.wrongFlags = 0
	m.hintsUsed = 0
	m.scansUsed = 0
	m.fieldAsked = 0
	m.fieldRight = 0
	m.newBest = false
	m.roundIndex = 0
	m.cleared = false
	m.completedReport = false
	m.roundMistakes = 0
	m.runEnded = false
	m.gameOverReason = ""
	m.drilledTags = map[string]bool{}
	m.toasts = nil
	m.bannerText = ""
	m.bannerTicks = 0
	m.overlay = OverlayNone
	m.runStart = time.Now()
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
		m.adaptive = ""
	} else {
		topic, focus := m.topicForRound()
		m.adaptive = focus
		m.challenge = Generate(topic, m.seed)
	}
	m.allFields = ExtractFields(m.challenge.Raw)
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
	m.cleared = false
	m.completedReport = false
	m.roundMistakes = 0
	m.decayTicks = 0
	m.breachTotal = breachTicksForLevel(m.level)
	m.breachTicks = m.breachTotal
	m.wrongSeams = map[int]bool{}
	m.bursts = map[int]int{}
	m.radarText = ""
	m.radarTicks = 0
	m.radarRow = -1
	m.stackFlashRows = nil
	m.stackFlashTick = 0
	m.overlay = OverlayNone
	m.mode = m.cfg.StartMode
	if m.mode == ModeFields && len(m.challenge.Fields) == 0 {
		m.mode = ModeSeams
	}
	for _, t := range m.challenge.Tags {
		m.drilledTags[t] = true
	}
	if m.mode == ModeFields {
		m.statusNotice = "FIELD QUIZ: type the decoded value · Enter grades · ? highlights bytes · Esc inspects hex"
	} else {
		m.statusNotice = fmt.Sprintf("Lock %d protocol seam(s) with Space/S · read the bytes, steer the falling layer stack", len(m.challenge.TrueSeams))
		if len(m.challenge.TrueSeams) == 0 {
			m.statusNotice = "No seams in this frame — press Enter for next packet"
		}
	}
}

func (m *Model) topicForRound() (topic, focus string) {
	base := strings.ToLower(strings.TrimSpace(m.cfg.Topic))
	if base != "" && base != "adaptive" {
		return base, ""
	}
	if len(m.cfg.AdaptiveTags) > 0 {
		type cand struct {
			topic string
			tag   string
		}
		seen := map[string]bool{}
		var cands []cand
		for _, rawTag := range m.cfg.AdaptiveTags {
			tag := strings.ToLower(strings.TrimSpace(rawTag))
			if tag == "" || seen[tag] {
				continue
			}
			t := topicForAdaptiveTag(tag)
			if t == "" {
				continue
			}
			seen[tag] = true
			cands = append(cands, cand{topic: t, tag: tag})
		}
		if len(cands) > 0 {
			c := cands[m.roundIndex%len(cands)]
			return c.topic, c.tag
		}
	}
	if base == "adaptive" || base == "" {
		return "all", ""
	}
	return base, ""
}

func topicForAdaptiveTag(tag string) string {
	switch strings.ToLower(strings.TrimSpace(tag)) {
	case "ipv6", "icmpv6", "udp":
		return "ipv6"
	case "ipv4", "ip-header", "ip":
		return "ipv4"
	case "vlan", "802.1q", "qinq", "icmp":
		return "vlan"
	case "frag", "fragmentation":
		return "frag"
	case "tcp", "tcp-options":
		return "tcp"
	case "link-layer", "hex-decode", "hex", "protocol-analysis":
		return "all"
	default:
		return ""
	}
}

func (m Model) Init() tea.Cmd {
	return tickCmd()
}

func tickCmd() tea.Cmd {
	return tea.Tick(40*time.Millisecond, func(time.Time) tea.Msg { return tickMsg{} })
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil
	case tickMsg:
		m.advanceFrame()
		return m, tickCmd()
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m *Model) advanceFrame() {
	m.frame++
	if m.bannerTicks > 0 {
		m.bannerTicks--
	}
	if m.flashTicks > 0 {
		m.flashTicks--
	}
	if m.shakeTicks > 0 {
		m.shakeTicks--
	}
	if m.radarTicks > 0 {
		m.radarTicks--
	}
	if m.stackFlashTick > 0 {
		m.stackFlashTick--
		if m.stackFlashTick == 0 {
			m.stackFlashRows = nil
		}
	}
	for off, t := range m.bursts {
		if t <= 1 {
			delete(m.bursts, off)
		} else {
			m.bursts[off] = t - 1
		}
	}
	if len(m.toasts) > 0 {
		kept := m.toasts[:0]
		for _, t := range m.toasts {
			t.life--
			if t.life > 0 {
				kept = append(kept, t)
			}
		}
		m.toasts = kept
	}

	if m.screen == ScreenIntro {
		m.introTicks++
		return
	}
	if m.screen != ScreenPlay || m.overlay != OverlayNone || m.mode == ModeFields || m.cleared {
		return
	}

	// Packet breach pressure: an uncarved packet attacks on a timer. Locking
	// every seam before it fires is the "clean carve" that takes no damage.
	m.breachTicks--
	if m.breachTicks <= 0 {
		m.breaches++
		m.damage(damageForBreach(m.level), "PACKET BREACH")
		if m.screen != ScreenPlay {
			return
		}
		m.addGarbage(1)
		if m.screen != ScreenPlay {
			return
		}
		m.breachTotal = breachTicksForLevel(m.level)
		m.breachTicks = m.breachTotal / 2
		if m.breachTicks < 4 {
			m.breachTicks = 4
		}
		m.statusNotice = "PACKET BREACH — the frame fired back. Carve it clean to stop the damage."
	}

	// Packet decay pressure: garbage rises periodically, forcing fast reads.
	m.decayTicks++
	if m.decayTicks >= decayTicksForLevel(m.level) {
		m.decayTicks = 0
		m.addGarbage(1)
		if m.screen != ScreenPlay {
			return
		}
		m.pushToast("PACKET DECAY ▸ garbage row!", "214", 34)
		m.flash("196", 6)
		m.shakeTicks = 5
		m.damage(damageForDecay(m.level), "DECAY")
		if m.screen != ScreenPlay {
			return
		}
		m.statusNotice = "Decay garbage rose! Clear seams fast to stop the stack overflow."
	}

	// Tetris gravity for the active layer piece.
	m.stackTicks++
	if m.stack.Active != nil {
		if m.stackTicks >= stackDropTicksForLevel(m.level) {
			m.stackTicks = 0
			locked, res := m.stack.StepDown()
			if locked {
				m.handleLock(res)
			}
		}
	} else if m.stack.HasQueued() {
		spawned, topOut := m.stack.TrySpawn()
		if spawned && topOut {
			m.endRun("STACK OVERFLOW")
		}
	}
}

func decayTicksForLevel(level int) int {
	sec := 24 - (level-1)*2
	if sec < 10 {
		sec = 10
	}
	return sec * 1000 / 40
}

func stackDropTicksForLevel(level int) int {
	ms := 760 - (level-1)*60
	if ms < 150 {
		ms = 150
	}
	return ms / 40
}

// breachTicksForLevel is how long a packet can stay uncarved before it fires
// back. Higher levels attack faster; a clean carve resets the clock.
func breachTicksForLevel(level int) int {
	sec := 45 - (level-1)*3
	if sec < 20 {
		sec = 20
	}
	return sec * 1000 / 40
}

func damageForWrongSeam(level int) int  { return 16 + (level-1)*2 }
func damageForAuditFail(level int) int  { return 22 + (level-1)*3 }
func damageForWrongField(level int) int { return 8 + (level - 1) }
func damageForDecay(level int) int      { return 5 + (level - 1) }
func damageForBreach(level int) int     { return 18 + (level-1)*2 }

// damage applies hull loss and the shared hit feedback (flash, shake, banner).
// It ends the run when the hull reaches zero.
func (m *Model) damage(amount int, reason string) {
	if amount <= 0 || m.screen != ScreenPlay {
		return
	}
	m.hull -= amount
	if m.hull < 0 {
		m.hull = 0
	}
	m.damageTaken += amount
	m.flash("196", 8)
	m.shakeTicks = max(m.shakeTicks, 7)
	m.banner(fmt.Sprintf("HULL -%d  %s", amount, reason), "196")
	m.pushToast(fmt.Sprintf("▼ HULL -%d  %s", amount, reason), "196", 36)
	if m.hull <= 0 {
		m.endRun("HULL BREACH")
	}
}

func (m Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	if key == "ctrl+c" {
		if m.screen != ScreenIntro {
			m.finalizeRun("aborted")
		}
		return m, tea.Quit
	}

	if m.screen == ScreenIntro {
		if key == "q" || key == "esc" {
			return m, tea.Quit
		}
		m.screen = ScreenPlay
		m.statusNotice = fmt.Sprintf("Find %d seams · Space/S locks a seam · WASD-ish steers falling layers", len(m.challenge.TrueSeams))
		return m, nil
	}

	if m.screen == ScreenGameOver {
		switch key {
		case "r", "R", "enter", "space":
			m.restartRun()
		case "q", "esc":
			return m, tea.Quit
		}
		return m, nil
	}

	if m.overlay != OverlayNone {
		return m.handleOverlayKey(msg)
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
	case "q":
		m.finalizeRun("quit")
		return m, tea.Quit
	case "?":
		m.overlay = OverlayHelp
		return m, nil
	case "p":
		m.overlay = OverlayPause
		return m, nil
	case "esc":
		m.overlay = OverlayPause
		return m, nil
	case "f", "tab":
		m.overlay = OverlayAtlas
		m.atlasCur = 0
		m.atlasTop = 0
		m.syncAtlasCursor()
		m.statusNotice = "Field Atlas open — every decoded field in this packet"
		return m, nil
	case "v":
		if len(m.challenge.Fields) == 0 {
			m.statusNotice = "No field-extraction questions for this frame"
			return m, nil
		}
		m.mode = ModeFields
		m.statusNotice = "FIELD QUIZ: type the decoded value · Enter grades · ? highlights bytes · Esc returns"
		return m, nil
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
	case "0":
		m.cursor = (m.cursor / 16) * 16
	case "$":
		m.cursor = min(rawLen-1, (m.cursor/16)*16+15)
	case "g":
		m.cursor = 0
	case "G":
		m.cursor = rawLen - 1
	case "s", "space", "enter":
		if m.cleared {
			if key == "enter" || key == "space" || key == "s" || key == "n" {
				m.advancePacket()
			}
			return m, nil
		}
		m.flagSeam(m.cursor)
	case "c":
		m.gradeSeams()
	case "x":
		if len(m.wrongSeams) > 0 {
			m.wrongSeams = map[int]bool{}
			m.statusNotice = "Purged corruption markers"
		}
	case "H":
		m.useLayerHint()
	case "r":
		m.useRadar()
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
	case "n":
		if m.cleared || (m.cfg.StartMode == ModeFields && m.fieldsChecked) {
			m.advancePacket()
		} else {
			m.statusNotice = "Clear this packet first — then Enter/n advances"
		}
	case "w":
		m.stack.Rotate()
	case "a":
		m.stack.Move(-1)
	case "d":
		m.stack.Move(1)
	case "z":
		if m.stack.Active != nil {
			locked, res := m.stack.StepDown()
			if locked {
				m.handleLock(res)
			}
		}
	case "e":
		if m.stack.Active != nil {
			dropped, res := m.stack.HardDrop()
			if dropped > 0 {
				m.pushToast(fmt.Sprintf("HARD DROP +%d", dropped), "86", 18)
			}
			m.handleLock(res)
		}
	}
	return m, nil
}

func (m Model) handleOverlayKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	switch m.overlay {
	case OverlayAtlas:
		fields := m.allFields
		switch key {
		case "esc", "f", "tab", "q":
			m.overlay = OverlayNone
			m.statusNotice = "Closed Field Atlas"
		case "up", "k":
			if m.atlasCur > 0 {
				m.atlasCur--
				m.syncAtlasCursor()
			}
		case "down", "j":
			if m.atlasCur < len(fields)-1 {
				m.atlasCur++
				m.syncAtlasCursor()
			}
		case "pgup", "ctrl+b":
			m.atlasCur = max(0, m.atlasCur-10)
			m.syncAtlasCursor()
		case "pgdown", "ctrl+f":
			m.atlasCur = min(max(0, len(fields)-1), m.atlasCur+10)
			m.syncAtlasCursor()
		case "home", "g":
			m.atlasCur = 0
			m.syncAtlasCursor()
		case "end", "G":
			m.atlasCur = max(0, len(fields)-1)
			m.syncAtlasCursor()
		case "y", "enter":
			if len(fields) > 0 && m.atlasCur < len(fields) {
				f := fields[m.atlasCur]
				clip := f.Tshark
				if clip == "" {
					clip = "frame"
				}
				m.statusNotice = "Yanked tshark field filter (OSC 52): " + clip
				return m, tea.SetClipboard(clip)
			}
		case "Y":
			if len(fields) > 0 && m.atlasCur < len(fields) {
				f := fields[m.atlasCur]
				clip := f.HexBytes(m.challenge.Raw)
				m.statusNotice = fmt.Sprintf("Yanked %s raw hex (OSC 52)", f.Name)
				return m, tea.SetClipboard(clip)
			}
		}
	case OverlayHelp:
		if key == "esc" || key == "?" || key == "q" || key == "enter" {
			m.overlay = OverlayNone
			m.statusNotice = "Back to the hunt"
		}
	case OverlayPause:
		switch key {
		case "esc", "p", "enter", "space":
			m.overlay = OverlayNone
			m.statusNotice = "Resumed"
		case "R":
			m.finalizeRun("restart")
			m.restartRun()
		case "q":
			m.finalizeRun("quit")
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m *Model) syncAtlasCursor() {
	if len(m.allFields) == 0 {
		return
	}
	if m.atlasCur < 0 {
		m.atlasCur = 0
	}
	if m.atlasCur >= len(m.allFields) {
		m.atlasCur = len(m.allFields) - 1
	}
	f := m.allFields[m.atlasCur]
	if f.Offset >= 0 && f.Offset < len(m.challenge.Raw) {
		m.cursor = f.Offset
	}
	// Keep selection in view (modal shows ~16 rows).
	visible := 16
	if m.atlasCur < m.atlasTop {
		m.atlasTop = m.atlasCur
	}
	if m.atlasCur >= m.atlasTop+visible {
		m.atlasTop = m.atlasCur - visible + 1
	}
	if m.atlasTop < 0 {
		m.atlasTop = 0
	}
}

func (m *Model) flagSeam(off int) {
	if off <= 0 {
		m.statusNotice = "Byte 0x00 is always frame start — lock where each NEXT protocol layer begins"
		return
	}
	if m.placedSeams[off] {
		m.statusNotice = fmt.Sprintf("Seam 0x%02X already locked", off)
		return
	}
	if containsInt(m.challenge.TrueSeams, off) {
		m.placedSeams[off] = true
		m.seamsLocked++
		m.combo++
		if m.combo > m.bestCombo {
			m.bestCombo = m.combo
		}
		mult := m.multiplier()
		pts := 100 * mult
		m.score += pts
		m.bursts[off] = 14
		if off > 0 {
			m.bursts[off-1] = 7
		}
		layer := m.layerStartingAt(off)
		if layer == nil {
			layer = m.layerAt(off)
		}
		label := "SEAM"
		if layer != nil {
			label = layer.Short
			spec := pieceForLayer(layer)
			m.stack.Enqueue(spec)
			if m.stack.Active == nil {
				spawned, topOut := m.stack.TrySpawn()
				if spawned && topOut {
					m.endRun("STACK OVERFLOW")
					return
				}
			}
		}
		m.pushToast(fmt.Sprintf("+%d %s LOCKED ×%d", pts, label, mult), "82", 26)
		m.statusNotice = fmt.Sprintf("✓ Seam 0x%02X (%s) locked — %d/%d · +%d pts · combo ×%d",
			off, label, len(m.placedSeams), len(m.challenge.TrueSeams), pts, mult)
		if len(m.placedSeams) == len(m.challenge.TrueSeams) {
			m.completeRound()
		}
		return
	}
	// Mine-sweeper penalty: a wrong flag is a checksum failure.
	m.wrongFlags++
	m.roundMistakes++
	m.combo = 0
	m.wrongSeams[off] = true
	hit := damageForWrongSeam(m.level)
	m.damage(hit, "WRONG SEAM")
	m.pushToast("✗ WRONG SEAM → CORRUPTION", "196", 34)
	m.statusNotice = fmt.Sprintf("✗ 0x%02X is not a header seam — hull -%d, garbage row rises!", off, hit)
	if m.cfg.OnResult != nil {
		m.cfg.OnResult(m.challenge, false, "seams", int64(time.Since(m.roundStart).Seconds()),
			[]string{fmt.Sprintf("wrong_seam_0x%02x", off)})
	}
	m.addGarbage(1)
	if m.screen != ScreenPlay {
		return
	}
}

func (m *Model) gradeSeams() {
	m.lastGrade = GradeSeams(m.placedSeams, m.challenge.TrueSeams)
	m.graded = true
	if m.lastGrade.Passed {
		m.completeRound()
		return
	}
	m.roundsTotal++
	m.combo = 0
	m.statusNotice = fmt.Sprintf("Audit: %d matched · %d missed · %d extra",
		len(m.lastGrade.Matched), len(m.lastGrade.Missed), len(m.lastGrade.Extra))
	var failed []string
	for _, off := range m.lastGrade.Missed {
		failed = append(failed, fmt.Sprintf("missed_seam_0x%02x", off))
	}
	for _, off := range m.lastGrade.Extra {
		failed = append(failed, fmt.Sprintf("extra_seam_0x%02x", off))
	}
	if m.cfg.OnResult != nil {
		m.cfg.OnResult(m.challenge, false, "seams", int64(time.Since(m.roundStart).Seconds()), failed)
	}
	m.damage(damageForAuditFail(m.level), "AUDIT FAILED")
	if m.screen != ScreenPlay {
		return
	}
	m.addGarbage(1)
}

func (m *Model) completeRound() {
	if m.cleared {
		return
	}
	m.lastGrade = GradeSeams(m.placedSeams, m.challenge.TrueSeams)
	m.graded = true
	m.cleared = true
	m.roundsTotal++
	m.roundsPassed++
	m.packetsDone++
	m.roundIndex++

	bonus := 500 * m.level
	if m.roundMistakes == 0 {
		bonus += 250
	}
	if m.hintLevel == 0 && m.scansUsed == 0 {
		bonus += 250
	}
	m.score += bonus
	m.combo++
	if m.combo > m.bestCombo {
		m.bestCombo = m.combo
	}
	m.banner(fmt.Sprintf("PACKET CLEAN  +%d", bonus), "82")
	m.pushToast(fmt.Sprintf("PACKET CLEAN +%d", bonus), "82", 40)
	m.bursts[m.cursor] = 14

	if !m.completedReport {
		m.completedReport = true
		if m.cfg.OnResult != nil {
			m.cfg.OnResult(m.challenge, true, "seams", int64(time.Since(m.roundStart).Seconds()), nil)
		}
	}

	newLevel := 1 + m.packetsDone/3
	if newLevel > m.level {
		m.level = newLevel
		m.banner(fmt.Sprintf("LEVEL %d  ▸  SPEED UP", m.level), "220")
		m.pushToast(fmt.Sprintf("LEVEL %d — decay accelerates!", m.level), "220", 44)
	}
	m.statusNotice = "★ PACKET CLEAN! Enter → next packet · f Field Atlas · v Field Quiz"

	// Final payload layer drops as a bonus piece.
	if last := m.lastLayer(); last != nil {
		m.stack.Enqueue(pieceForLayer(last))
		if m.stack.Active == nil {
			spawned, topOut := m.stack.TrySpawn()
			if spawned && topOut {
				m.endRun("STACK OVERFLOW")
			}
		}
	}
}

func (m *Model) advancePacket() {
	if len(m.cfg.PCAPFrames) > 0 {
		m.pcapIdx++
	} else {
		m.seed++
	}
	m.loadCurrentPacket()
}

func (m *Model) handleLock(res LockResult) {
	if res.TopOut {
		m.endRun("STACK OVERFLOW")
		return
	}
	if len(res.Rows) > 0 {
		lines := len(res.Rows)
		m.combo += lines
		if m.combo > m.bestCombo {
			m.bestCombo = m.combo
		}
		base := 500 * m.level
		pts := base * lines * lines
		m.score += pts
		name := "LINE CLEAR"
		color := "220"
		switch lines {
		case 2:
			name = "DOUBLE!"
			color = "214"
		case 3:
			name = "TRIPLE!!"
			color = "212"
		case 4:
			name = "TETRIS!!!"
			color = "51"
		}
		m.stackFlashRows = append([]int(nil), res.Rows...)
		m.stackFlashTick = 12
		m.banner(fmt.Sprintf("%s  +%d", name, pts), color)
		m.pushToast(fmt.Sprintf("%s ×%d rows +%d", name, lines, pts), color, 42)
		m.flash(color, 5)
		m.shakeTicks = 6
	}
	// Spawn the next queued piece.
	if m.stack.Active == nil && m.stack.HasQueued() {
		spawned, topOut := m.stack.TrySpawn()
		if spawned && topOut {
			m.endRun("STACK OVERFLOW")
			return
		}
	}
	if m.stack.Height() >= m.stack.H {
		m.endRun("STACK OVERFLOW")
	}
}

func (m *Model) addGarbage(n int) {
	topOut := m.stack.AddGarbage(n)
	if topOut {
		m.endRun("STACK OVERFLOW")
	}
}

func (m Model) handleFieldKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	switch key {
	case "esc", "tab":
		m.mode = ModeSeams
		m.statusNotice = "Back to the seam hunt"
		return m, nil
	case "up", "k":
		if m.fieldCursor > 0 {
			m.fieldCursor--
			m.fieldInput = ""
		}
		return m, nil
	case "down", "j":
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
		if m.cfg.StartMode == ModeFields && m.fieldsChecked && strings.TrimSpace(m.fieldInput) == "" {
			m.advancePacket()
			return m, nil
		}
		if m.fieldCursor < len(m.challenge.Fields) {
			f := m.challenge.Fields[m.fieldCursor]
			ok := CheckFieldAnswer(f, m.fieldInput)
			wasAnswered := false
			if _, exists := m.fieldResults[m.fieldCursor]; exists {
				wasAnswered = true
			}
			m.fieldResults[m.fieldCursor] = ok
			m.fieldHints[m.fieldCursor] = true
			m.cursor = f.ByteStart
			if !wasAnswered {
				m.fieldAsked++
				if ok {
					m.fieldRight++
					m.combo++
					if m.combo > m.bestCombo {
						m.bestCombo = m.combo
					}
					pts := 250 * m.multiplier()
					m.score += pts
					m.bursts[f.ByteStart] = 12
					m.pushToast(fmt.Sprintf("+%d FIELD DECODED", pts), "82", 28)
					m.statusNotice = fmt.Sprintf("✓ Correct! +%d · %s", pts, f.Explain)
				} else {
					m.combo = 0
					hit := damageForWrongField(m.level)
					m.damage(hit, "FIELD MISMATCH")
					m.pushToast("✗ FIELD MISMATCH", "196", 28)
					m.statusNotice = fmt.Sprintf("✗ Field mismatch — hull -%d · expected %s — %s", hit, f.Expected[0], f.Explain)
					if m.screen != ScreenPlay {
						m.fieldInput = ""
						return m, nil
					}
				}
				if m.cfg.OnField != nil {
					m.cfg.OnField(m.challenge, f, ok)
				}
				m.fieldInput = ""
				if m.fieldCursor < len(m.challenge.Fields)-1 {
					m.fieldCursor++
				}
			} else {
				m.statusNotice = fmt.Sprintf("%s — %s", map[bool]string{true: "✓ Correct", false: "✗ Not quite"}[ok], f.Explain)
				m.fieldInput = ""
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
				if allOK {
					bonus := 500 * m.level
					m.score += bonus
					m.banner(fmt.Sprintf("ALL FIELDS DECODED  +%d", bonus), "82")
					m.pushToast(fmt.Sprintf("PERFECT FIELD SWEEP +%d", bonus), "82", 44)
					m.combo += 2
					if m.combo > m.bestCombo {
						m.bestCombo = m.combo
					}
					if m.cfg.StartMode == ModeFields {
						m.packetsDone++
						m.cleared = true
						newLevel := 1 + m.packetsDone/3
						if newLevel > m.level {
							m.level = newLevel
						}
					}
				}
				if m.cfg.StartMode == ModeFields {
					m.roundIndex++
					m.statusNotice = "All fields graded! Enter → next packet · Esc → inspect hex"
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

func (m *Model) useLayerHint() {
	if m.hintLevel >= len(m.challenge.Layers) {
		m.statusNotice = "All layer hints shown — read the byte lengths and lock the seam"
		return
	}
	m.hintLevel++
	m.hintsUsed++
	m.score = max(0, m.score-25*m.level)
	layer := m.challenge.Layers[m.hintLevel-1]
	m.statusNotice = fmt.Sprintf("HINT L%d: %s", m.hintLevel, layer.SeamHint)
	m.pushToast(fmt.Sprintf("HINT L%d −%d pts", m.hintLevel, 25*m.level), "117", 30)
	if m.cfg.OnHint != nil {
		m.cfg.OnHint(m.challenge, "layer_hint", m.hintLevel)
	}
}

func (m *Model) useRadar() {
	var nearest = -1
	bestDist := 1 << 30
	for _, s := range m.challenge.TrueSeams {
		if m.placedSeams[s] {
			continue
		}
		d := s - m.cursor
		if d < 0 {
			d = -d
		}
		if d < bestDist {
			bestDist = d
			nearest = s
		}
	}
	if nearest < 0 {
		m.statusNotice = "RADAR: no unfound seams remain"
		return
	}
	m.scansUsed++
	m.hintsUsed++
	m.score = max(0, m.score-40*m.level)
	dir := "east"
	if nearest < m.cursor {
		dir = "west"
	}
	m.radarText = fmt.Sprintf("RADAR ▸ seam in row 0x%02X · %d bytes %s", (nearest/16)*16, bestDist, dir)
	m.radarRow = (nearest / 16) * 16
	m.radarTicks = 70
	m.pushToast(fmt.Sprintf("RADAR SCAN −%d pts", 40*m.level), "117", 30)
	m.statusNotice = fmt.Sprintf("RADAR ▸ nearest unfound seam is %d byte(s) %s (row 0x%02X)", bestDist, dir, m.radarRow)
	if m.cfg.OnHint != nil {
		m.cfg.OnHint(m.challenge, "radar", 1)
	}
}

func (m Model) yankHexSelection(asFilter bool) (tea.Model, tea.Cmd) {
	if asFilter {
		filter := layerTsharkFilter(m.layerAt(m.cursor))
		m.statusNotice = "Yanked tshark filter (OSC 52): " + filter
		return m, tea.SetClipboard(filter)
	}
	if m.graded {
		if l := m.layerAt(m.cursor); l != nil && l.End <= len(m.challenge.Raw) {
			hexStr := hexBytes(m.challenge.Raw[l.Start:l.End])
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

func (m *Model) restartRun() {
	m.seed++
	m.resetRunState()
	m.loadCurrentPacket()
	m.screen = ScreenPlay
	m.statusNotice = fmt.Sprintf("New run — seed %d · find %d seams before decay fills the stack", m.seed, len(m.challenge.TrueSeams))
}

func (m *Model) endRun(reason string) {
	if m.screen == ScreenGameOver {
		return
	}
	m.gameOverReason = reason
	m.screen = ScreenGameOver
	m.finalizeRun(reason)
	if !m.completedReport {
		m.completedReport = true
		var failed []string
		for _, s := range m.challenge.TrueSeams {
			if !m.placedSeams[s] {
				failed = append(failed, fmt.Sprintf("missed_seam_0x%02x", s))
			}
		}
		if len(failed) == 0 {
			failed = append(failed, "run_ended_before_clear")
		}
		if m.cfg.OnResult != nil {
			m.cfg.OnResult(m.challenge, false, "seams", int64(time.Since(m.roundStart).Seconds()), failed)
		}
	}
}

func (m *Model) finalizeRun(reason string) {
	if m.runEnded {
		return
	}
	m.runEnded = true
	elapsed := int64(time.Since(m.runStart).Seconds())
	if m.score > m.bestScore && m.score > 0 {
		m.bestScore = m.score
		m.newBest = true
	}
	topics := make([]string, 0, len(m.drilledTags))
	for t := range m.drilledTags {
		topics = append(topics, t)
	}
	sort.Strings(topics)
	activity := strings.ToLower(strings.TrimSpace(m.cfg.Activity))
	if activity == "" {
		if m.cfg.StartMode == ModeFields {
			activity = "fields"
		} else {
			activity = "seamsweep"
		}
	}
	summary := RunSummary{
		Activity:       activity,
		Score:          m.score,
		Hull:           m.hull,
		MaxHull:        m.maxHull,
		DamageTaken:    m.damageTaken,
		Breaches:       m.breaches,
		BestCombo:      m.bestCombo,
		PacketsCleared: m.packetsDone,
		Level:          m.level,
		SeamsLocked:    m.seamsLocked,
		WrongFlags:     m.wrongFlags,
		HintsUsed:      m.hintsUsed,
		FieldsAnswered: m.fieldAsked,
		FieldsCorrect:  m.fieldRight,
		ElapsedSeconds: elapsed,
		NewBest:        m.newBest,
		Reason:         reason,
		Seed:           m.seed,
		Topic:          m.cfg.Topic,
		Topics:         topics,
		BlindMode:      m.cfg.BlindMode,
		PCAP:           len(m.cfg.PCAPFrames) > 0,
	}
	if m.cfg.OnRunEnd != nil {
		m.cfg.OnRunEnd(summary)
	}
}

func (m *Model) banner(text, color string) {
	m.bannerText = text
	m.bannerColor = color
	m.bannerTicks = 36
}

func (m *Model) pushToast(text, color string, life int) {
	m.toasts = append(m.toasts, toast{text: text, color: color, life: life})
	if len(m.toasts) > 5 {
		m.toasts = m.toasts[len(m.toasts)-5:]
	}
}

func (m *Model) flash(color string, ticks int) {
	m.flashColor = color
	m.flashTicks = ticks
}

func (m *Model) multiplier() int {
	mult := 1 + m.combo/2
	if mult > 12 {
		mult = 12
	}
	return mult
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

func (m Model) layerStartingAt(off int) *Layer {
	for i := range m.challenge.Layers {
		l := &m.challenge.Layers[i]
		if l.Start == off {
			return l
		}
	}
	return nil
}

func (m Model) lastLayer() *Layer {
	if len(m.challenge.Layers) == 0 {
		return nil
	}
	return &m.challenge.Layers[len(m.challenge.Layers)-1]
}

func pieceForLayer(l *Layer) PieceSpec {
	if l == nil {
		return PieceSpec{Kind: "O", Color: 8, Label: "DATA"}
	}
	var (
		kind  string
		color int
	)
	switch l.Short {
	case "ETH":
		kind, color = "I", 1
	case "VLAN":
		kind, color = "O", 2
	case "IPv4":
		kind, color = "L", 3
	case "IPv6":
		kind, color = "T", 4
	case "EXT":
		kind, color = "S", 5
	case "FRAG6":
		kind, color = "Z", 6
	case "TCP":
		kind, color = "J", 7
	case "UDP":
		kind, color = "O", 8
	case "ICMP", "ICMP6":
		kind, color = "T", 9
	default:
		kind, color = "Z", 10
	}
	return PieceSpec{Kind: kind, Color: color, Label: l.Short}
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

func containsInt(list []int, target int) bool {
	for _, v := range list {
		if v == target {
			return true
		}
	}
	return false
}

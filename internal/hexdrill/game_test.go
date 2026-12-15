package hexdrill

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func keyStr(s string) tea.KeyPressMsg {
	if len(s) == 1 {
		r := rune(s[0])
		return tea.KeyPressMsg{Code: r, Text: s}
	}
	switch s {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "space":
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "pgup":
		return tea.KeyPressMsg{Code: tea.KeyPgUp}
	case "pgdown":
		return tea.KeyPressMsg{Code: tea.KeyPgDown}
	default:
		r := []rune(s)[0]
		return tea.KeyPressMsg{Code: r, Text: s}
	}
}

func TestExtractFieldsForGeneratedFrames(t *testing.T) {
	for _, topic := range AvailableTopics {
		for seed := int64(1); seed <= 6; seed++ {
			ch := Generate(topic, seed)
			fields := ExtractFields(ch.Raw)
			if len(fields) < 6 {
				t.Fatalf("topic=%s seed=%d expected >=6 fields, got %d", topic, seed, len(fields))
			}
			seenTshark := map[string]bool{}
			for _, f := range fields {
				if f.Offset < 0 || f.Length <= 0 || f.End() > len(ch.Raw) {
					t.Fatalf("topic=%s seed=%d field %q out of bounds [%d,%d) raw=%d", topic, seed, f.Name, f.Offset, f.End(), len(ch.Raw))
				}
				if f.Name == "" || f.Layer == "" || f.Tshark == "" {
					t.Fatalf("topic=%s seed=%d incomplete field: %+v", topic, seed, f)
				}
				if f.HexBytes(ch.Raw) == "" {
					t.Fatalf("topic=%s seed=%d field %q produced empty hex", topic, seed, f.Name)
				}
				seenTshark[f.Tshark] = true
			}
			rawHas := func(s string) bool { return strings.Contains(string(ch.Raw), s) }
			_ = rawHas
			switch topic {
			case "ipv4", "tcp":
				if !seenTshark["ip.ttl"] && ch.Topic == "ipv4" {
					t.Fatalf("topic=%s seed=%d missing ip.ttl field", topic, seed)
				}
			case "ipv6":
				if !seenTshark["ipv6.src"] || !seenTshark["ipv6.dst"] {
					t.Fatalf("topic=%s seed=%d missing IPv6 address fields", topic, seed)
				}
			}
		}
	}
	// TCP options must be enumerated when a generated packet has a full
	// option block (MSS + Window Scale + SACK-Permitted + Timestamps).
	wants := []string{"tcp.options.mss_val", "tcp.options.wscale.shift", "tcp.options.sack_perm", "tcp.options.timestamp.tsval"}
	allSeen := map[string]bool{}
	for seed := int64(1); seed <= 24; seed++ {
		fields := ExtractFields(Generate("tcp", seed).Raw)
		for _, f := range fields {
			allSeen[f.Tshark] = true
		}
	}
	for _, want := range wants {
		if !allSeen[want] {
			t.Fatalf("no generated TCP packet enumerated field %s", want)
		}
	}
}

func TestStackLineClearGarbageAndTopOut(t *testing.T) {
	s := NewStack(6, 6, 1)
	// Fill bottom row except cols 1..4; a horizontal I piece spans the gap,
	// fills the row, and clears it.
	for x := 0; x < 6; x++ {
		s.Grid[5][x] = 1
	}
	for x := 1; x <= 4; x++ {
		s.Grid[5][x] = 0
	}
	s.Enqueue(PieceSpec{Kind: "I", Color: 7, Label: "test"})
	spawned, topOut := s.TrySpawn()
	if !spawned || topOut {
		t.Fatalf("expected clean spawn, spawned=%v topOut=%v", spawned, topOut)
	}
	_, res := s.HardDrop()
	if res.TopOut {
		t.Fatalf("unexpected top-out on hard drop")
	}
	if len(res.Rows) != 1 || res.Rows[0] != 5 {
		t.Fatalf("expected row 5 cleared, got %+v", res.Rows)
	}
	if s.Height() != 0 {
		t.Fatalf("expected empty stack after line clear, height=%d", s.Height())
	}

	// Garbage rises from the bottom with holes and pushes existing blocks up.
	s.Grid[5][0] = 2
	if top := s.AddGarbage(1); top {
		t.Fatalf("unexpected top-out single garbage")
	}
	if s.Grid[4][0] != 2 {
		t.Fatalf("expected existing block pushed to row 4, got %v", s.Grid[4])
	}
	holes := 0
	for _, v := range s.Grid[5] {
		if v == 0 {
			holes++
		}
	}
	if holes == 0 {
		t.Fatalf("expected at least one hole in garbage row")
	}

	// Filling the top row makes garbage overflow.
	for x := 0; x < 6; x++ {
		s.Grid[0][x] = 1
	}
	if top := s.AddGarbage(1); !top {
		t.Fatalf("expected top-out when top row occupied and garbage added")
	}
}

func TestGameSeamLockSpawnsPiecesCompletesPacketAndAdvances(t *testing.T) {
	var passCalled bool
	var lastCh *PacketChallenge
	m := NewModel(Config{
		Topic:       "ipv4",
		InitialSeed: 3,
		OnResult: func(ch *PacketChallenge, passed bool, stage string, elapsed int64, failed []string) {
			if stage == "seams" && passed {
				passCalled = true
				lastCh = ch
			}
		},
	})
	if len(m.challenge.TrueSeams) == 0 {
		t.Fatal("expected seams in generated packet")
	}
	for _, seam := range m.challenge.TrueSeams {
		m.cursor = seam
		next, _ := m.Update(keyStr("s"))
		m = next.(Model)
	}
	if !m.cleared || !m.graded || !passCalled {
		t.Fatalf("expected cleared/graded/pass callback, cleared=%v graded=%v pass=%v", m.cleared, m.graded, passCalled)
	}
	if m.score <= 0 || m.combo == 0 {
		t.Fatalf("expected score/combo from seam locks, score=%d combo=%d", m.score, m.combo)
	}
	if !m.stack.HasQueued() && m.stack.Height() == 0 {
		t.Fatalf("expected locked seams to feed layer stack pieces")
	}
	if lastCh == nil || lastCh.Topic == "" {
		t.Fatalf("expected callback on generated challenge, got %+v", lastCh)
	}
	view := m.View()
	if view.Content == "" || !strings.Contains(view.Content, "SEAMSWEEP") {
		t.Fatalf("expected rendered SEAMSWEEP view")
	}
	oldSeed := m.seed
	next, _ := m.Update(keyStr("enter"))
	m = next.(Model)
	if m.cleared || m.seed != oldSeed+1 {
		t.Fatalf("expected next packet after Enter, cleared=%v seed=%d old=%d", m.cleared, m.seed, oldSeed)
	}
}

func TestWrongSeamPenaltyAndGameOverRestart(t *testing.T) {
	var summary *RunSummary
	m := NewModel(Config{
		Topic:       "ipv6",
		InitialSeed: 1,
		OnRunEnd: func(s RunSummary) {
			copy := s
			summary = &copy
		},
	})
	// Keep flagging non-seam offsets until the packet's counterattack kills
	// the run (wrong seams are the primary damage source).
	for off := 1; off < len(m.challenge.Raw) && m.screen == ScreenPlay; off++ {
		if containsInt(m.challenge.TrueSeams, off) {
			continue
		}
		m.cursor = off
		next, _ := m.Update(keyStr("s"))
		m = next.(Model)
	}
	if m.wrongFlags < 3 {
		t.Fatalf("expected multiple wrong flags, got %d", m.wrongFlags)
	}
	if m.hull != 0 {
		t.Fatalf("expected hull depleted, got %d", m.hull)
	}
	if m.damageTaken < m.maxHull {
		t.Fatalf("expected damage taken >= max hull, got %d", m.damageTaken)
	}
	if m.screen != ScreenGameOver {
		t.Fatalf("expected game over screen, got %v", m.screen)
	}
	if summary == nil || summary.Reason != "HULL BREACH" || summary.Hull != 0 {
		t.Fatalf("expected run summary with HULL BREACH and 0 hull, got %+v", summary)
	}
	if !strings.Contains(m.View().Content, "PACKET LOST") {
		t.Fatalf("expected game over art in View")
	}
	next, _ := m.Update(keyStr("r"))
	m = next.(Model)
	if m.screen != ScreenPlay || m.hull != m.maxHull || m.score != 0 || m.damageTaken != 0 {
		t.Fatalf("expected fresh run after restart, screen=%v hull=%d/%d damage=%d score=%d", m.screen, m.hull, m.maxHull, m.damageTaken, m.score)
	}
}

func TestFieldAtlasQuizAndFieldTelemetry(t *testing.T) {
	var fieldPasses, fieldFails int
	var fieldsResult *bool
	m := NewModel(Config{
		Topic:       "ipv6",
		InitialSeed: 1,
		OnField: func(ch *PacketChallenge, f FieldChallenge, passed bool) {
			if passed {
				fieldPasses++
			} else {
				fieldFails++
			}
		},
		OnResult: func(ch *PacketChallenge, passed bool, stage string, elapsed int64, failed []string) {
			if stage == "fields" {
				p := passed
				fieldsResult = &p
			}
		},
	})
	// Open Field Atlas.
	next, _ := m.Update(keyStr("f"))
	m = next.(Model)
	if m.overlay != OverlayAtlas {
		t.Fatalf("expected atlas overlay, got %v", m.overlay)
	}
	view := m.View()
	if !strings.Contains(view.Content, "FIELD ATLAS") || !strings.Contains(view.Content, "Destination MAC") {
		t.Fatalf("expected Field Atlas modal with decoded fields")
	}
	if len(m.allFields) < 6 {
		t.Fatalf("expected many decoded fields, got %d", len(m.allFields))
	}
	oldCur := m.atlasCur
	next, _ = m.Update(keyStr("j"))
	m = next.(Model)
	if m.atlasCur != oldCur+1 {
		t.Fatalf("expected atlas cursor to move, before=%d after=%d", oldCur, m.atlasCur)
	}
	next, cmd := m.Update(keyStr("y"))
	m = next.(Model)
	if cmd == nil {
		t.Fatalf("expected y in atlas to yank tshark filter via clipboard command")
	}
	next, _ = m.Update(keyStr("esc"))
	m = next.(Model)
	if m.overlay != OverlayNone {
		t.Fatalf("expected atlas closed")
	}

	// Open Field Quiz and answer every field correctly.
	next, _ = m.Update(keyStr("v"))
	m = next.(Model)
	if m.mode != ModeFields {
		t.Fatalf("expected ModeFields quiz")
	}
	next, _ = m.Update(keyStr("?"))
	m = next.(Model)
	if !m.fieldHints[m.fieldCursor] {
		t.Fatalf("expected ? to highlight field bytes")
	}
	for i := range m.challenge.Fields {
		if m.fieldCursor != i {
			m.fieldCursor = i
		}
		m.fieldInput = m.challenge.Fields[i].Expected[0]
		next, _ = m.Update(keyStr("enter"))
		m = next.(Model)
	}
	if fieldPasses != len(m.challenge.Fields) || fieldFails != 0 {
		t.Fatalf("expected all fields passed via OnField, passes=%d fails=%d", fieldPasses, fieldFails)
	}
	if fieldsResult == nil || !*fieldsResult {
		t.Fatalf("expected OnResult fields pass callback, got %v", fieldsResult)
	}
	if m.score <= 0 {
		t.Fatalf("expected score from quiz answers")
	}
	next, _ = m.Update(keyStr("esc"))
	m = next.(Model)
	if m.mode != ModeSeams {
		t.Fatalf("expected escape back to seams")
	}
}

func TestAdaptiveFocusAndExplicitTopic(t *testing.T) {
	m := NewModel(Config{
		Topic:        "adaptive",
		InitialSeed:  1,
		AdaptiveTags: []string{"tcp-options", "fragmentation"},
		ShowIntro:    true,
	})
	if m.screen != ScreenIntro {
		t.Fatalf("expected intro screen when ShowIntro")
	}
	if intro := m.View().Content; !strings.Contains(intro, "HEX PACKET ARCADE") || !strings.Contains(intro, "tcp-options") {
		t.Fatalf("expected intro to show adaptive telemetry focus")
	}
	next, _ := m.Update(keyStr("space"))
	m = next.(Model)
	if m.screen != ScreenPlay {
		t.Fatalf("expected space to start play")
	}
	if m.adaptive != "tcp-options" || (m.challenge.Topic != "tcp" && m.challenge.Topic != "ipv6") {
		t.Fatalf("expected adaptive focus tcp-options (tcp/ipv6 packet), got adaptive=%q topic=%q", m.adaptive, m.challenge.Topic)
	}
	if !strings.Contains(m.View().Content, "ADAPTIVE") {
		t.Fatalf("expected ADAPTIVE badge in game view")
	}
	// Clearing a packet rotates the adaptive focus queue.
	for _, seam := range m.challenge.TrueSeams {
		m.cursor = seam
		next, _ := m.Update(keyStr("s"))
		m = next.(Model)
	}
	next, _ = m.Update(keyStr("enter"))
	m = next.(Model)
	if m.adaptive != "fragmentation" || m.challenge.Topic != "frag" {
		t.Fatalf("expected rotated adaptive focus fragmentation/frag, got adaptive=%q topic=%q", m.adaptive, m.challenge.Topic)
	}

	explicit := NewModel(Config{
		Topic:        "all",
		InitialSeed:  1,
		AdaptiveTags: []string{"tcp-options"},
	})
	if explicit.adaptive != "" {
		t.Fatalf("explicit --topic all must not override with adaptive focus, got %q", explicit.adaptive)
	}
}

func TestRenderAllOverlaysAndNarrowWidths(t *testing.T) {
	m := NewModel(Config{Topic: "ipv4", InitialSeed: 1})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 28})
	for _, ov := range []Overlay{OverlayHelp, OverlayPause} {
		m.overlay = ov
		if v := m.View(); v.Content == "" {
			t.Fatalf("overlay %v produced empty view", ov)
		}
	}
	m.overlay = OverlayNone
	m.mode = ModeFields
	if v := m.View(); !strings.Contains(v.Content, "FIELD QUIZ") {
		t.Fatalf("expected quiz modal in view")
	}
	m.mode = ModeSeams
	m.overlay = OverlayAtlas
	if v := m.View(); !strings.Contains(v.Content, "FIELD ATLAS") {
		t.Fatalf("expected atlas modal in view")
	}
}

func TestDecayAddsGarbageAndStackTopOutEndsRun(t *testing.T) {
	var summary *RunSummary
	m := NewModel(Config{
		Topic:       "ipv4",
		InitialSeed: 3,
		OnRunEnd: func(s RunSummary) {
			copy := s
			summary = &copy
		},
	})
	m.decayTicks = decayTicksForLevel(m.level) - 1
	m.advanceFrame()
	if m.stack.Height() != 1 {
		t.Fatalf("expected one garbage row after decay tick, height=%d", m.stack.Height())
	}
	for x := 0; x < m.stack.W; x++ {
		m.stack.Grid[0][x] = 1
	}
	m.decayTicks = decayTicksForLevel(m.level) - 1
	m.advanceFrame()
	if m.screen != ScreenGameOver || m.gameOverReason != "STACK OVERFLOW" {
		t.Fatalf("expected STACK OVERFLOW game over, screen=%v reason=%q", m.screen, m.gameOverReason)
	}
	if summary == nil || summary.Reason != "STACK OVERFLOW" {
		t.Fatalf("expected run summary for stack overflow, got %+v", summary)
	}
}

func TestHintRadarAndLineClearScoring(t *testing.T) {
	var hintKinds []string
	m := NewModel(Config{
		Topic:       "ipv6",
		InitialSeed: 1,
		OnHint: func(ch *PacketChallenge, kind string, level int) {
			hintKinds = append(hintKinds, kind)
		},
	})
	next, _ := m.Update(keyStr("H"))
	m = next.(Model)
	if m.hintLevel != 1 || m.hintsUsed != 1 {
		t.Fatalf("expected layer hint level 1, got level=%d hints=%d", m.hintLevel, m.hintsUsed)
	}
	next, _ = m.Update(keyStr("r"))
	m = next.(Model)
	if m.scansUsed != 1 || m.radarTicks <= 0 || m.radarText == "" {
		t.Fatalf("expected radar scan state, scans=%d ticks=%d text=%q", m.scansUsed, m.radarTicks, m.radarText)
	}
	if len(hintKinds) != 2 || hintKinds[0] != "layer_hint" || hintKinds[1] != "radar" {
		t.Fatalf("expected layer_hint + radar callbacks, got %v", hintKinds)
	}

	beforeScore := m.score
	beforeCombo := m.combo
	m.handleLock(LockResult{Rows: []int{10, 11}})
	wantGain := 500 * m.level * 2 * 2
	if m.score-beforeScore != wantGain {
		t.Fatalf("expected double line clear +%d, got %d", wantGain, m.score-beforeScore)
	}
	if m.combo != beforeCombo+2 || m.stackFlashTick == 0 {
		t.Fatalf("expected combo +2 and stack flash, combo=%d flash=%d", m.combo, m.stackFlashTick)
	}
}

func TestPacketBreachTimerDamagesUncarvedPacket(t *testing.T) {
	var summary *RunSummary
	m := NewModel(Config{
		Topic:       "ipv4",
		InitialSeed: 7,
		OnRunEnd: func(s RunSummary) {
			copy := s
			summary = &copy
		},
	})
	startHull := m.hull
	if m.breachTicks <= 0 || m.breachTotal <= 0 {
		t.Fatalf("expected a breach timer on a fresh packet, ticks=%d total=%d", m.breachTicks, m.breachTotal)
	}
	// Force the timer to fire exactly once.
	m.breachTicks = 1
	m.decayTicks = 0
	m.advanceFrame()
	want := startHull - damageForBreach(m.level)
	if m.hull != want {
		t.Fatalf("expected breach to deal %d damage, hull=%d want=%d", damageForBreach(m.level), m.hull, want)
	}
	if m.breaches != 1 {
		t.Fatalf("expected 1 breach recorded, got %d", m.breaches)
	}
	if m.screen != ScreenPlay {
		t.Fatalf("expected run to survive one breach, screen=%v", m.screen)
	}
	if summary != nil {
		t.Fatalf("unexpected run summary after a survivable breach: %+v", summary)
	}
}

func TestCleanCarveTakesNoDamage(t *testing.T) {
	m := NewModel(Config{Topic: "ipv6", InitialSeed: 3})
	for _, seam := range m.challenge.TrueSeams {
		m.cursor = seam
		next, _ := m.Update(keyStr("s"))
		m = next.(Model)
	}
	if !m.cleared {
		t.Fatal("expected packet to be carved clean")
	}
	startHull := m.hull
	for i := 0; i < 200; i++ {
		m.advanceFrame()
	}
	if m.hull != startHull || m.damageTaken != 0 {
		t.Fatalf("expected a clean carve to take no damage, hull=%d damage=%d", m.hull, m.damageTaken)
	}
}

func TestWrongFieldAnswerDamagesHull(t *testing.T) {
	m := NewModel(Config{Topic: "ipv6", InitialSeed: 5})
	if len(m.challenge.Fields) == 0 {
		t.Skip("generated packet has no field questions")
	}
	next, _ := m.Update(keyStr("v"))
	m = next.(Model)
	if m.mode != ModeFields {
		t.Fatalf("expected field quiz mode")
	}
	startHull := m.hull
	m.fieldInput = "definitely-not-the-answer"
	next, _ = m.Update(keyStr("enter"))
	m = next.(Model)
	want := startHull - damageForWrongField(m.level)
	if m.hull != want {
		t.Fatalf("expected wrong field to deal %d damage, hull=%d want=%d", damageForWrongField(m.level), m.hull, want)
	}
}

func TestRunSummaryTracksSeamsLockedAndWrongFlags(t *testing.T) {
	var summary *RunSummary
	m := NewModel(Config{
		Topic:       "ipv4",
		InitialSeed: 3,
		OnRunEnd: func(s RunSummary) {
			cp := s
			summary = &cp
		},
	})
	if len(m.challenge.TrueSeams) == 0 {
		t.Fatal("expected seams in generated packet")
	}

	// Trigger one wrong seam flag first.
	for off := 1; off < len(m.challenge.Raw); off++ {
		if !containsInt(m.challenge.TrueSeams, off) {
			m.cursor = off
			next, _ := m.Update(keyStr("s"))
			m = next.(Model)
			break
		}
	}
	// Lock every true seam to clear the packet.
	for _, seam := range m.challenge.TrueSeams {
		m.cursor = seam
		next, _ := m.Update(keyStr("s"))
		m = next.(Model)
	}
	// Quit cleanly and confirm RunSummary carries honest seam counts.
	next, _ := m.Update(keyStr("q"))
	m = next.(Model)

	if summary == nil {
		t.Fatal("expected OnRunEnd summary on quit")
	}
	if summary.Activity != "seamsweep" {
		t.Fatalf("activity = %q, want seamsweep", summary.Activity)
	}
	if summary.SeamsLocked != len(m.challenge.TrueSeams) {
		t.Fatalf("seamsLocked = %d, want %d", summary.SeamsLocked, len(m.challenge.TrueSeams))
	}
	if summary.WrongFlags != 1 {
		t.Fatalf("wrongFlags = %d, want 1", summary.WrongFlags)
	}
	if summary.PacketsCleared != 1 {
		t.Fatalf("packetsCleared = %d, want 1", summary.PacketsCleared)
	}
}

func TestStartModeFieldsAdvancesPacketsAndTracksActivity(t *testing.T) {
	var summary *RunSummary
	m := NewModel(Config{
		Activity:    "fields",
		StartMode:   ModeFields,
		Topic:       "ipv6",
		InitialSeed: 1,
		OnRunEnd: func(s RunSummary) {
			cp := s
			summary = &cp
		},
	})
	if m.mode != ModeFields {
		t.Fatalf("expected initial mode ModeFields, got %v", m.mode)
	}
	initialSeed := m.seed
	for i := range m.challenge.Fields {
		m.fieldCursor = i
		m.fieldInput = m.challenge.Fields[i].Expected[0]
		next, _ := m.Update(keyStr("enter"))
		m = next.(Model)
	}
	if !m.fieldsChecked || !m.cleared || m.packetsDone != 1 {
		t.Fatalf("expected fields sweep to complete packet, fieldsChecked=%v cleared=%v packetsDone=%d", m.fieldsChecked, m.cleared, m.packetsDone)
	}
	// Empty Enter after all fields are checked advances directly to the next packet in ModeFields.
	next, _ := m.Update(keyStr("enter"))
	m = next.(Model)
	if m.seed != initialSeed+1 || m.mode != ModeFields {
		t.Fatalf("expected next packet in ModeFields, seed=%d (old=%d) mode=%v", m.seed, initialSeed, m.mode)
	}
	// Esc back to hex and quit to trigger summary.
	next, _ = m.Update(keyStr("esc"))
	m = next.(Model)
	next, _ = m.Update(keyStr("q"))
	m = next.(Model)

	if summary == nil {
		t.Fatal("expected OnRunEnd summary")
	}
	if summary.Activity != "fields" {
		t.Fatalf("activity = %q, want fields", summary.Activity)
	}
	if summary.PacketsCleared != 1 || summary.FieldsAnswered == 0 || summary.FieldsCorrect != summary.FieldsAnswered {
		t.Fatalf("unexpected fields summary: %+v", summary)
	}
}

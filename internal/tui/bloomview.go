package tui

import (
	"fmt"
	"strings"
	"time"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/fx"
	"bloomfx.dev/bloom/on"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"gymctl/internal/pet"
	"gymctl/internal/scenario"
)

const (
	idHomeProgress bloom.ID = "home-progress"
	idHomeTracks   bloom.ID = "home-tracks"
	idTrackList    bloom.ID = "track-list"
	idExerciseList bloom.ID = "exercise-list"
	idDetailBrief  bloom.ID = "detail-brief"
	idHelpDialog   bloom.ID = "help-dialog"
	idToast        bloom.ID = "toast"
)

func (m Model) bloomView() tea.View {
	w, h := m.width, m.height
	if w <= 0 {
		w = 100
	}
	if h <= 0 {
		h = 32
	}
	if m.ui == nil {
		v := tea.NewView("gymctl shell — bloom root not initialized")
		v.AltScreen = true
		return v
	}
	v := m.ui.View(w, h, m.bloomScreen())
	v.AltScreen = true
	v.ReportFocus = true
	v.WindowTitle = "gymctl shell · jerry's gym"
	if m.selectedEx != nil {
		v.WindowTitle = "gymctl · " + m.selectedEx.Metadata.Name
	}
	if m.view == viewCheckRun && m.checkRunning {
		v.ProgressBar = tea.NewProgressBar(tea.ProgressBarIndeterminate, 0)
		v.ProgramStatus = &tea.ProgramStatus{State: tea.ProgramStateWorking, App: "gymctl", Title: "gymctl shell", Message: "running checks"}
	} else {
		done, total := m.overallProgress()
		pct := 0
		if total > 0 {
			pct = (done * 100) / total
		}
		v.ProgressBar = tea.NewProgressBar(tea.ProgressBarDefault, pct)
		v.ProgramStatus = &tea.ProgramStatus{State: tea.ProgramStateIdle, App: "gymctl", Title: "gymctl shell", Message: m.bloomContextLabel()}
	}
	return v
}

func (m Model) bloomScreen() bloom.Child {
	return bloom.MinSize(64, 18, m.bloomLayout())
}

func (m Model) phaseFloat() float64 {
	if m.phase == nil {
		return 0
	}
	return m.phase.Float()
}

func truncateRunes(s string, maxLen int) string {
	r := []rune(s)
	if len(r) <= maxLen {
		return s
	}
	if maxLen <= 1 {
		return string(r[:maxLen])
	}
	return string(r[:maxLen-1]) + "…"
}

func (m Model) bloomContextLabel() string {
	switch m.view {
	case viewHome:
		return "mission control"
	case viewTrackSelect:
		return "select a track"
	case viewExerciseList:
		return "track · " + m.selectedTrack
	case viewExerciseDetail:
		if m.selectedEx != nil {
			return m.selectedEx.Metadata.Name
		}
		return "exercise"
	case viewHintPeek:
		return "free hint"
	case viewStartConfirm:
		return "confirm start"
	case viewCheckRun:
		if m.checkRunning {
			return "running check"
		}
		return "check"
	}
	return ""
}

func (m Model) bloomHeader() bloom.Child {
	brand := gradientText("gymctl", m.frame, ColorAccent, ColorSecondary, ColorSuccess)
	title := brand + StyleSecondary.Render(" · jerry's gym")
	ctx := m.bloomContextLabel()
	live := pulseDot(m.frame, ColorSuccess) + StyleFooter.Render(" live")
	return bloom.Row(
		bloom.Auto(bloom.Text(title).Style(lipgloss.NewStyle().Padding(0, 1))),
		bloom.Space(),
		bloom.Auto(bloom.Text(ctx).Style(StyleFooter).Truncate()),
		bloom.Fixed(1, bloom.Text(" ")),
		bloom.Auto(bloom.Text(live).Style(lipgloss.NewStyle().Padding(0, 1))),
	)
}

func (m Model) keyChip(key, label, actionKey string) bloom.Child {
	chip := bloom.Text(key).Style(StyleKeyCap)
	if actionKey != "" {
		chip = chip.On(on.Click(on.Msg(footerActionMsg{key: actionKey})))
	}
	return bloom.Row(
		bloom.Auto(chip),
		bloom.Auto(bloom.Text(" "+label).Style(StyleFooter).Truncate()),
	)
}

func (m Model) bloomFooter() bloom.Child {
	var chips []bloom.Child
	switch m.view {
	case viewHome:
		chips = []bloom.Child{
			m.keyChip("enter", "browse", "enter"),
			m.keyChip("?", "help", "?"),
			m.keyChip("q", "quit", "q"),
		}
	case viewTrackSelect:
		chips = []bloom.Child{
			m.keyChip("↑↓/jk", "move", "down"),
			m.keyChip("enter", "select", "enter"),
			m.keyChip("1-9", "quick", "1"),
			m.keyChip("b", "back", "b"),
			m.keyChip("?", "help", "?"),
			m.keyChip("q", "quit", "q"),
		}
	case viewExerciseList:
		chips = []bloom.Child{
			m.keyChip("↑↓/jk", "move", "down"),
			m.keyChip("enter", "open", "enter"),
			m.keyChip("1-9", "quick", "1"),
			m.keyChip("b", "back", "b"),
			m.keyChip("?", "help", "?"),
			m.keyChip("q", "quit", "q"),
		}
	case viewExerciseDetail:
		chips = []bloom.Child{
			m.keyChip("s", "start", "s"),
			m.keyChip("r", "reset", "r"),
			m.keyChip("h", "hint", "h"),
			m.keyChip("c", "check", "c"),
			m.keyChip("e", "env", "e"),
			m.keyChip("k", "kubeconfig", "k"),
			m.keyChip("1-9", "ssh", "1"),
			m.keyChip("b", "back", "b"),
			m.keyChip("?", "help", "?"),
			m.keyChip("q", "quit", "q"),
		}
	case viewHintPeek:
		chips = []bloom.Child{
			m.keyChip("↑↓", "scroll", "down"),
			m.keyChip("b/esc", "back", "b"),
			m.keyChip("?", "help", "?"),
			m.keyChip("q", "quit", "q"),
		}
	case viewStartConfirm:
		chips = []bloom.Child{
			m.keyChip("↑↓", "choose", "down"),
			m.keyChip("enter", "confirm", "enter"),
			m.keyChip("esc", "cancel", "esc"),
			m.keyChip("?", "help", "?"),
		}
	case viewCheckRun:
		chips = []bloom.Child{
			m.keyChip("↑↓", "scroll", "down"),
			m.keyChip("esc", "back", "esc"),
			m.keyChip("?", "help", "?"),
			m.keyChip("q", "quit", "q"),
		}
	}
	grid := bloom.Wrap(append([]bloom.Child{bloom.Text(" ")}, chips...)...).Gap(2, 0)
	return bloom.Box(lipgloss.NewStyle().Padding(0, 1), grid)
}

func (m Model) progressBarNode(current, total, maxWidth int) bloom.Child {
	return bloom.LayoutFunc(func(ctx bloom.Context) bloom.Child {
		w := maxWidth
		if ctx.Width() > 0 && ctx.Width() < w {
			w = ctx.Width()
		}
		if w < 8 {
			w = 8
		}
		return bloom.Text(animatedBar(current, total, w, m.frame)).NoWrap()
	})
}

func trackRowID(i int) bloom.ID {
	return bloom.ID(fmt.Sprintf("home-track-%d", i))
}

func panelTitle(s string) bloom.TextNode {
	return bloom.Text(s).Style(StylePanelTitle)
}

func (m Model) bloomLayout() bloom.Child {
	var body bloom.Child
	switch m.view {
	case viewHome:
		body = m.bloomHome()
	case viewTrackSelect:
		body = m.bloomTrackSelect()
	case viewExerciseList:
		body = m.bloomExerciseList()
	case viewExerciseDetail:
		body = m.bloomExerciseDetail()
	case viewHintPeek:
		body = m.bloomHintPeek()
	case viewStartConfirm:
		body = m.bloomStartConfirm()
	case viewCheckRun:
		body = m.bloomCheckRun()
	default:
		body = m.bloomHome()
	}

	base := bloom.Column(
		bloom.Fixed(1, m.bloomHeader()),
		bloom.Fill(body),
		bloom.Auto(m.bloomFooter()),
	)

	// Ambient glyph drift in empty cells makes the dashboard feel alive without
	// competing with content.
	ambient := bloom.Transition(1, base, fx.Drift{
		Time:   time.Duration(m.frame) * 80 * time.Millisecond,
		Color:  ColorAccent,
		Amount: 0.06,
		Cover:  0.06,
		Scale:  34,
		Speed:  0.35,
		Seed:   7,
	})

	var layers []bloom.LayerNode
	if m.helpPresence != nil && m.helpPresence.Visible() {
		layers = append(layers, bloom.Layer(m.bloomHelp()).
			ID(idHelpDialog).
			Size(68, 0).
			Modal().
			Backdrop(fx.Dim{Amount: 0.55}).
			Shadow(1, 1, fx.Dim{Amount: 0.35}).
			Presence(*m.helpPresence, fx.Fade{}, fx.Slide{From: bloom.Bottom, Cells: 6}))
	}
	if m.toast != nil && m.toast.Visible() {
		msg := truncateRunes(m.toastText, 58)
		toast := bloom.Box(StyleToast, bloom.Text(msg).Style(lipgloss.NewStyle().Foreground(ColorText)).Truncate())
		layers = append(layers, bloom.Layer(toast).
			ID(idToast).
			Anchor(bloom.End, bloom.End).
			Margin(1).
			Presence(*m.toast, fx.Fade{}, fx.Slide{From: bloom.Right, Cells: 10}))
	}
	if len(layers) == 0 {
		return ambient
	}
	return bloom.Overlay(ambient, layers...)
}

func (m Model) bloomBodyWrap(child bloom.Child) bloom.Child {
	return bloom.Box(lipgloss.NewStyle().Padding(0, 1), child)
}

func (m Model) bloomHome() bloom.Child {
	done, total := m.overallProgress()
	pct := 0
	if total > 0 {
		pct = (done * 100) / total
	}

	var progressBody bloom.Child = bloom.Column(
		m.progressBarNode(done, total, 40),
		bloom.Text(fmt.Sprintf("%d of %d exercises complete · %d tracks",
			done, total, len(m.tracks))).Style(StyleBody),
	).Gap(1)
	if active := m.activeExerciseName(); active != "" {
		progressBody = bloom.Column(
			progressBody,
			bloom.Row(
				bloom.Auto(bloom.Text("▸ ").Style(StylePulse)),
				bloom.Auto(bloom.Text("active: ").Style(StyleBody)),
				bloom.Auto(bloom.Text(active).Style(StyleHighlight)),
				bloom.Auto(bloom.Text("  enter to browse").Style(StyleFooter)),
			),
		).Gap(1)
	}
	progressBox := bloom.Box(StylePanelHot, progressBody).
		ID(idHomeProgress).
		Edge(bloom.Top, bloom.Start, panelTitle(" mission control ")).
		Edge(bloom.Top, bloom.End, bloom.Text(fmt.Sprintf(" %d%% ", pct)).Style(StyleChip)).
		BorderFx(m.phaseFloat(), fx.Chase{From: ColorAccent, To: ColorSecondary})

	trackRows := make([]bloom.Child, 0, len(m.tracks))
	for i, t := range m.tracks {
		row := bloom.Row(
			bloom.Auto(bloom.Text("▸ ").Style(StyleSecondary)),
			bloom.Auto(bloom.Text(t.name).Style(StyleBody).HoverStyle(StyleRowHover)),
			bloom.Auto(bloom.Text("  ")),
			bloom.Auto(bloom.Text(animatedBar(t.completed, t.total, 16, m.frame+i*3)).NoWrap()),
		).ID(trackRowID(i)).On(on.Click(on.Msg(trackPickMsg{name: t.name})))
		trackRows = append(trackRows, row)
	}
	if len(trackRows) == 0 {
		trackRows = append(trackRows, bloom.Text("No tracks found.").Style(StyleDim))
	}
	tracksBox := bloom.Box(StylePanel, bloom.Column(trackRows...).Gap(0)).
		ID(idHomeTracks).
		Edge(bloom.Top, bloom.Start, panelTitle(" tracks ")).
		Edge(bloom.Top, bloom.End, bloom.Text(" click to open ").Style(StyleFooter))

	// Jerry sprite + caption.
	sprite := pet.Sprite(pet.Idle, m.frame)
	petLines := make([]bloom.Child, 0, len(sprite)+1)
	for _, ln := range sprite {
		petLines = append(petLines, bloom.Text(ln).Style(StyleDim))
	}
	petLines = append(petLines, bloom.Row(
		bloom.Auto(bloom.Text("jerry").Style(StyleSecondary)),
		bloom.Auto(bloom.Text(" · idling · watching the cluster").Style(StyleFooter)),
	))
	petBox := bloom.Box(StylePanel, bloom.Column(petLines...)).
		Edge(bloom.Top, bloom.Start, panelTitle(" jerry ")).
		BorderFx(m.phaseFloat(), fx.Pulse{Color: ColorSecondary})

	greetingBox := bloom.Box(StylePanel, bloom.Text(m.greeting).Style(StyleBody)).
		Edge(bloom.Top, bloom.Start, panelTitle(" today "))

	left := bloom.Column(bloom.Auto(progressBox), bloom.Fill(tracksBox)).Gap(1)
	right := bloom.Column(bloom.Auto(greetingBox), bloom.Auto(petBox), bloom.Space()).Gap(1)
	return m.bloomBodyWrap(bloom.Row(
		bloom.Grow(2, left).Min(42),
		bloom.Fixed(36, right).Collapsible(1),
	).Gap(1))
}

func (m Model) bloomTrackSelect() bloom.Child {
	rows := make([]bloom.Child, 0, len(m.tracks))
	if len(m.tracks) == 0 {
		rows = append(rows, bloom.Text("No tracks discovered in tasks catalog.").Style(StyleDim))
	}
	for i, t := range m.tracks {
		line := fmt.Sprintf("%d. %s  ·  %d/%d complete", i+1, t.name, t.completed, t.total)
		var row bloom.FlexNode
		if i == m.trackCursor {
			row = bloom.Row(
				bloom.Auto(bloom.Text("> "+line).Style(lipgloss.NewStyle().Bold(true).Foreground(ColorAccent))),
				bloom.Auto(bloom.Text("  "+animatedBar(t.completed, t.total, 14, m.frame+i*2)).NoWrap()),
				bloom.Auto(bloom.Text(" "+pulseDot(m.frame, ColorAccent))),
			).On(on.Click(on.Msg(trackClickedMsg{index: i})))
			rows = append(rows, bloom.Box(StyleRowSelected, row))
		} else {
			row = bloom.Row(
				bloom.Auto(bloom.Text("  "+line).Style(StyleBody).HoverStyle(StyleRowHover)),
				bloom.Auto(bloom.Text("  "+animatedBar(t.completed, t.total, 14, m.frame+i*2)).NoWrap()),
			).On(on.Click(on.Msg(trackClickedMsg{index: i})))
			rows = append(rows, row)
		}
	}
	panel := bloom.Box(StylePanelHot, bloom.Column(rows...).Gap(0)).
		ID(idTrackList).
		Edge(bloom.Top, bloom.Start, panelTitle(" tracks ")).
		Edge(bloom.Top, bloom.End, bloom.Text(fmt.Sprintf(" %d tracks ", len(m.tracks))).Style(StyleFooter)).
		BorderFx(m.phaseFloat(), fx.Chase{From: ColorAccent, To: ColorSecondary})
	return m.bloomBodyWrap(bloom.Column(
		bloom.Row(
			bloom.Auto(bloom.Text("◆ ").Style(StyleSecondary)),
			bloom.Auto(bloom.Text("select a track").Style(StyleSectionTitle)),
			bloom.Auto(bloom.Text("  "+spinner(m.frame)).Style(StyleFooter)),
		),
		bloom.Fill(panel),
	).Gap(1))
}

func statusIconFor(m Model, name string) (string, lipgloss.Style) {
	if st, ok := m.prog.Exercises[name]; ok {
		switch st.Status {
		case "completed":
			return "✓", StyleSuccess
		case "started", "in_progress":
			return "◉", StyleWarning
		}
	}
	return "◌", StyleDim
}

func (m Model) bloomExerciseList() bloom.Child {
	exercises := m.trackExercises()
	visRows := m.visibleListRows()
	start := m.listScroll
	if start < 0 {
		start = 0
	}
	if start >= len(exercises) && len(exercises) > 0 {
		start = len(exercises) - 1
	}
	end := start + visRows
	if end > len(exercises) {
		end = len(exercises)
	}

	rows := make([]bloom.Child, 0, end-start)
	for i := start; i < end; i++ {
		entry := exercises[i]
		ex := entry.Exercise
		name := ex.Metadata.Name
		locked := m.isLocked(ex)
		icon, iconStyle := statusIconFor(m, name)
		title := ex.Metadata.Title
		if title == "" {
			title = name
		}
		if locked {
			prereqs := strings.Join(ex.Spec.Prerequisites, ", ")
			row := bloom.Row(
				bloom.Auto(bloom.Text(icon+" ").Style(iconStyle)),
				bloom.Auto(bloom.Text(fmt.Sprintf("%d. %s", i+1, title)).Style(StyleDim)),
				bloom.Auto(bloom.Text("  [needs: "+prereqs+"]").Style(StyleDim)),
			).On(on.Click(on.Msg(exerciseClickedMsg{index: i})))
			if i == m.exerciseCursor {
				rows = append(rows, bloom.Box(StyleRowSelected, row))
			} else {
				rows = append(rows, row)
			}
			continue
		}
		diff := ex.Spec.Difficulty
		timeStr := ""
		if ex.Spec.EstimatedTime != "" {
			timeStr = " · " + ex.Spec.EstimatedTime
		}
		parts := []bloom.Child{
			bloom.Auto(bloom.Text(icon + " ").Style(iconStyle)),
			bloom.Auto(bloom.Text(fmt.Sprintf("%d. %s", i+1, title)).Style(StyleBody).HoverStyle(StyleRowHover)),
		}
		if diff != "" {
			parts = append(parts, bloom.Auto(bloom.Text("  "+diff).Style(DifficultyStyle(diff))))
		}
		if timeStr != "" {
			parts = append(parts, bloom.Auto(bloom.Text(timeStr).Style(StyleDim)))
		}
		row := bloom.Row(parts...).On(on.Click(on.Msg(exerciseClickedMsg{index: i})))
		if i == m.exerciseCursor {
			row = bloom.Row(
				bloom.Auto(bloom.Text("> ").Style(StylePulse)),
				bloom.Auto(bloom.Text(icon+" ").Style(iconStyle)),
				bloom.Auto(bloom.Text(fmt.Sprintf("%d. %s", i+1, title)).Style(lipgloss.NewStyle().Bold(true).Foreground(ColorAccent))),
			).On(on.Click(on.Msg(exerciseClickedMsg{index: i})))
			if diff != "" {
				// Keep the details in the selected row too.
				selectedParts := []bloom.Child{
					bloom.Auto(bloom.Text("> ").Style(StylePulse)),
					bloom.Auto(bloom.Text(icon + " ").Style(iconStyle)),
					bloom.Auto(bloom.Text(fmt.Sprintf("%d. %s", i+1, title)).Style(lipgloss.NewStyle().Bold(true).Foreground(ColorAccent))),
					bloom.Auto(bloom.Text("  " + diff).Style(DifficultyStyle(diff))),
				}
				if timeStr != "" {
					selectedParts = append(selectedParts, bloom.Auto(bloom.Text(timeStr).Style(StyleDim)))
				}
				row = bloom.Row(selectedParts...).On(on.Click(on.Msg(exerciseClickedMsg{index: i})))
			}
			rows = append(rows, bloom.Box(StyleRowSelected, row))
		} else {
			rows = append(rows, row)
		}
	}
	if len(exercises) == 0 {
		rows = append(rows, bloom.Text("No exercises in this track.").Style(StyleDim))
	}

	trackDone := 0
	for _, entry := range exercises {
		if st, ok := m.prog.Exercises[entry.Exercise.Metadata.Name]; ok && st.Status == "completed" {
			trackDone++
		}
	}
	indicator := fmt.Sprintf(" %d/%d complete ", trackDone, len(exercises))
	if len(exercises) > visRows {
		indicator = fmt.Sprintf(" %d–%d of %d ", start+1, end, len(exercises))
	}
	panel := bloom.Box(StylePanelHot, bloom.Column(rows...).Gap(0)).
		ID(idExerciseList).
		Edge(bloom.Top, bloom.Start, panelTitle(" "+m.selectedTrack+" ")).
		Edge(bloom.Top, bloom.End, bloom.Text(indicator).Style(StyleFooter)).
		BorderFx(m.phaseFloat(), fx.Chase{From: ColorAccent, To: ColorSecondary})

	return m.bloomBodyWrap(bloom.Column(
		bloom.Row(
			bloom.Auto(bloom.Text("◆ ").Style(StyleSecondary)),
			bloom.Auto(bloom.Text(m.selectedTrack).Style(StyleTrack)),
			bloom.Auto(bloom.Text("  "+animatedBar(trackDone, len(exercises), 18, m.frame)).NoWrap()),
		),
		bloom.Fill(panel),
	).Gap(1))
}

func (m Model) briefLayout(ex *scenario.Exercise) bloom.Child {
	var summary, description string
	if ex != nil && ex.Spec.Brief != nil {
		summary = ex.Spec.Brief.Summary
		description = ex.Spec.Brief.Description
	}
	if summary == "" && ex != nil {
		summary = ex.Metadata.Title
	}
	if summary == "" && ex != nil {
		summary = ex.Metadata.Name
	}
	if description == "" && ex != nil {
		description = ex.Spec.Description
	}

	headerParts := []bloom.Child{
		bloom.Auto(bloom.Text(strings.ToLower(summary)).Style(StyleSectionTitle)),
		bloom.Space(),
	}
	if ex != nil && ex.Spec.Difficulty != "" {
		headerParts = append(headerParts, bloom.Auto(bloom.Text("● ").Style(StyleHighlight)),
			bloom.Auto(bloom.Text(ex.Spec.Difficulty).Style(DifficultyStyle(ex.Spec.Difficulty))))
	}

	var rows []bloom.Child
	rows = append(rows, bloom.Row(headerParts...))
	rows = append(rows, bloom.Text(description).Style(StyleBody))

	if ex != nil && len(ex.Spec.LearningOutcomes) > 0 {
		outcomes := make([]bloom.Child, 0, len(ex.Spec.LearningOutcomes))
		for _, lo := range ex.Spec.LearningOutcomes {
			outcomes = append(outcomes, bloom.Text("• "+lo).Style(StyleBody))
		}
		rows = append(rows, bloom.Column(outcomes...).Gap(0))
	}
	if ex != nil && len(ex.Spec.Tags) > 0 {
		rows = append(rows, bloom.Text("tags: "+strings.Join(ex.Spec.Tags, ", ")).Style(StyleDim))
	}
	var meta []string
	if ex != nil && ex.Spec.EstimatedTime != "" {
		meta = append(meta, "⏱ "+ex.Spec.EstimatedTime)
	}
	if ex != nil && ex.Spec.Points > 0 {
		meta = append(meta, fmt.Sprintf("★ %d pts", ex.Spec.Points))
	}
	if len(meta) > 0 {
		rows = append(rows, bloom.Text(strings.Join(meta, "   ")).Style(StyleDim))
	}
	return bloom.Box(StylePanel, bloom.Column(rows...).Gap(1)).
		ID(idDetailBrief).
		Edge(bloom.Top, bloom.Start, panelTitle(" brief ")).
		BorderFx(m.phaseFloat(), fx.Chase{From: ColorAccent, To: ColorSecondary})
}

func (m Model) bloomDetailPet() bloom.Child {
	sprite := pet.Sprite(m.petMood, m.frame)
	lines := make([]bloom.Child, 0, len(sprite)+2)
	for i, ln := range sprite {
		right := ""
		if m.petMood == pet.Celebrate {
			if i == 0 {
				right = "  " + sparkle(m.frame, 0)
			} else if i == 1 {
				right = " " + sparkle(m.frame, 2)
			}
		}
		if i == 1 && m.petMood == pet.Thinking {
			right = " " + StyleSecondary.Render(spinner(m.frame))
		}
		lines = append(lines, bloom.Text(ln+right).Style(StyleDim))
	}
	moodStyle := StylePulse
	switch m.petMood {
	case pet.Happy, pet.Celebrate:
		moodStyle = StyleStatusGood
	case pet.Sad:
		moodStyle = StyleStatusBad
	case pet.Thinking:
		moodStyle = StyleSecondary
	}
	lines = append(lines, bloom.Row(
		bloom.Auto(bloom.Text("jerry").Style(moodStyle)),
		bloom.Auto(bloom.Text(" · "+m.petMood.Label()).Style(StyleFooter)),
	))
	box := bloom.Box(StylePanel, bloom.Column(lines...)).
		Edge(bloom.Top, bloom.Start, panelTitle(" jerry ")).
		BorderFx(m.phaseFloat(), fx.Pulse{Color: ColorSecondary})
	if m.petMood == pet.Celebrate || m.petMood == pet.Thinking {
		box = box.BorderFx(m.phaseFloat(), fx.Comet{Color: ColorAccent, Length: 10})
	}
	return box
}

func (m Model) bloomSessionInfo() bloom.Child {
	rows := []bloom.Child{}
	if m.selectedEx != nil {
		ex := m.selectedEx
		meta := ex.Metadata
		if meta.Track != "" {
			rows = append(rows, bloom.Row(
				bloom.Auto(bloom.Text("track     ").Style(StyleFooter)),
				bloom.Auto(bloom.Text(meta.Track).Style(StyleHighlight)),
			))
		}
		if meta.GXObjective != "" {
			rows = append(rows, bloom.Row(
				bloom.Auto(bloom.Text("objective ").Style(StyleFooter)),
				bloom.Auto(bloom.Text(meta.GXObjective).Style(StyleHighlight)),
			))
		}
		if ex.Spec.Difficulty != "" {
			rows = append(rows, bloom.Row(
				bloom.Auto(bloom.Text("difficulty").Style(StyleFooter)),
				bloom.Auto(bloom.Text(" "+ex.Spec.Difficulty).Style(DifficultyStyle(ex.Spec.Difficulty))),
			))
		}
		if ex.Spec.EstimatedTime != "" {
			rows = append(rows, bloom.Row(
				bloom.Auto(bloom.Text("estimate  ").Style(StyleFooter)),
				bloom.Auto(bloom.Text(ex.Spec.EstimatedTime).Style(StyleBody)),
			))
		}
		st, has := m.prog.Exercises[meta.Name]
		status := st.Status
		if status == "" {
			status = "unseen"
		}
		statusStyle := StyleBody
		switch status {
		case "completed":
			statusStyle = StyleStatusGood
		case "in_progress", "started":
			statusStyle = StyleWarning
		}
		rows = append(rows, bloom.Row(
			bloom.Auto(bloom.Text("status    ").Style(StyleFooter)),
			bloom.Auto(bloom.Text(status).Style(statusStyle)),
		))
		if has && st.Readiness != "" {
			rows = append(rows, bloom.Row(
				bloom.Auto(bloom.Text("readiness ").Style(StyleFooter)),
				bloom.Auto(bloom.Text(st.Readiness).Style(StyleSecondary)),
			))
		}
		if has && (st.Attempts > 0 || st.HintsUsed > 0 || st.Resets > 0 || st.Score > 0) {
			stats := fmt.Sprintf("attempts %d · hints %d · resets %d", st.Attempts, st.HintsUsed, st.Resets)
			if st.Score > 0 {
				stats += fmt.Sprintf(" · score %d", st.Score)
			}
			rows = append(rows, bloom.Text(stats).Style(StyleFooter))
		}
		if has && st.NextReviewAt != "" {
			rows = append(rows, bloom.Row(
				bloom.Auto(bloom.Text("next rev  ").Style(StyleFooter)),
				bloom.Auto(bloom.Text(st.NextReviewAt).Style(StyleFooter)),
			))
		}
	}
	if len(rows) == 0 {
		rows = append(rows, bloom.Text("No session metadata").Style(StyleDim))
	}
	return bloom.Box(StylePanel, bloom.Column(rows...).Gap(0)).
		Edge(bloom.Top, bloom.Start, panelTitle(" session "))
}

func (m Model) bloomExerciseDetail() bloom.Child {
	var leftParts []bloom.Child
	leftParts = append(leftParts, m.briefLayout(m.selectedEx))

	envContent := strings.TrimSpace(m.renderEnvironmentPanel(m.selectedEx))
	if envContent == "" {
		envContent = StyleDim.Render("No environment info available")
	}
	leftParts = append(leftParts, bloom.Box(StylePanel, bloom.Text(envContent).Style(StyleBody)).
		Edge(bloom.Top, bloom.Start, panelTitle(" environment ")))

	if m.statusLine != "" {
		style := StyleBody
		switch {
		case strings.Contains(m.statusLine, "failed") || strings.Contains(m.statusLine, "error"):
			style = StyleStatusBad
		case strings.Contains(m.statusLine, "complete"):
			style = StyleStatusGood
		}
		leftParts = append(leftParts, bloom.Box(StylePanel, bloom.Text(m.statusLine).Style(style)).
			Edge(bloom.Top, bloom.Start, panelTitle(" latest ")))
	}
	left := bloom.Column(leftParts...).Gap(1)

	right := bloom.Column(
		bloom.Auto(m.bloomSessionInfo()),
		bloom.Auto(m.bloomDetailPet()),
		bloom.Space(),
	).Gap(1)

	return m.bloomBodyWrap(bloom.Row(
		bloom.Grow(2, left).Min(44),
		bloom.Fixed(34, right).Collapsible(1),
	).Gap(1))
}

func (m Model) bloomHintPeek() bloom.Child {
	freeHintCount := 0
	if m.selectedEx != nil {
		for _, h := range m.selectedEx.Spec.Hints {
			if h.Cost == 0 {
				freeHintCount++
			}
		}
	}
	title := "Free Hint"
	if freeHintCount > 1 {
		title = fmt.Sprintf("Free Hints (%d available)", freeHintCount)
	}
	lines := strings.Split(m.hintContent, "\n")
	visRows := m.visibleHintRows()
	start := m.hintScroll
	if start < 0 {
		start = 0
	}
	if start > len(lines) {
		start = max(0, len(lines)-1)
	}
	end := start + visRows
	if end > len(lines) {
		end = len(lines)
	}
	rows := make([]bloom.Child, 0, end-start)
	for _, line := range lines[start:end] {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "$") || strings.HasPrefix(line, "    ") {
			rows = append(rows, bloom.Text(line).Style(StyleHighlight))
		} else if line == "" {
			rows = append(rows, bloom.Text(" "))
		} else {
			rows = append(rows, bloom.Text(line).Style(StyleBody))
		}
	}
	indicator := fmt.Sprintf(" line %d/%d ", m.hintScroll+1, len(lines))
	panel := bloom.Box(StylePanelHot, bloom.Column(rows...).Gap(0)).
		Edge(bloom.Top, bloom.Start, panelTitle(" "+title+" ")).
		Edge(bloom.Top, bloom.End, bloom.Text(indicator).Style(StyleFooter)).
		BorderFx(m.phaseFloat(), fx.Chase{From: ColorAccent, To: ColorSecondary})
	return m.bloomBodyWrap(bloom.Fill(panel))
}

func (m Model) bloomStartConfirm() bloom.Child {
	ex := m.selectedEx
	primaryAction := "Start exercise"
	if ex != nil {
		switch {
		case ex.Spec.Environment.Type == "kubernetes" &&
			ex.Spec.Environment.Kubernetes != nil &&
			ex.Spec.Environment.Kubernetes.Provider == "vagrant":
			primaryAction = "Start VMs & SSH into control plane"
		case ex.Spec.Environment.Type == "docker":
			primaryAction = "Start docker environment"
		case ex.Spec.Environment.Type == "kubernetes":
			primaryAction = "Start cluster & open workstation shell"
		}
	}
	choices := []string{primaryAction, "Exit TUI — continue in terminal"}
	rows := []bloom.Child{
		bloom.Row(bloom.Text("Start Exercise").Style(StyleSectionTitle)),
		bloom.Row(bloom.Text("How would you like to proceed?").Style(StyleBody)),
	}
	for i, c := range choices {
		line := "  " + c
		if i == m.startChoice {
			line = "> " + c
			rows = append(rows, bloom.Box(StyleRowSelected, bloom.Text(line).Style(
				lipgloss.NewStyle().Bold(true).Foreground(ColorAccent),
			).On(on.Click(on.Msg(startChoiceMsg{index: i})))))
		} else {
			rows = append(rows, bloom.Text(line).Style(StyleBody).HoverStyle(StyleRowHover).
				On(on.Click(on.Msg(startChoiceMsg{index: i}))))
		}
	}
	rows = append(rows, bloom.Row(
		bloom.Auto(bloom.Text("↑↓").Style(StyleKeyCap)),
		bloom.Auto(bloom.Text(" choose  ").Style(StyleFooter)),
		bloom.Auto(bloom.Text("enter").Style(StyleKeyCap).On(on.Click(on.Msg(footerActionMsg{key: "enter"})))),
		bloom.Auto(bloom.Text(" confirm  ").Style(StyleFooter)),
		bloom.Auto(bloom.Text("esc").Style(StyleKeyCap).On(on.Click(on.Msg(footerActionMsg{key: "esc"})))),
		bloom.Auto(bloom.Text(" cancel").Style(StyleFooter)),
	))
	panel := bloom.Box(StyleHelp.Width(68), bloom.Column(rows...).Gap(1)).
		Edge(bloom.Top, bloom.Start, panelTitle(" start exercise ")).
		Edge(bloom.Top, bloom.End, bloom.Text(" enter confirm ").Style(StyleFooter))
	return bloom.Centered(panel)
}

func (m Model) bloomCheckRun() bloom.Child {
	name := ""
	if m.selectedEx != nil {
		name = m.selectedEx.Metadata.Name
	}
	title := "check · " + name
	titleNode := bloom.Text(title).Style(StyleCardTitle)
	borderFx := false
	if m.checkRunning {
		titleNode = bloom.Text(" " + spinner(m.frame) + " " + title + " ").Style(StyleSecondary)
		borderFx = true
	}
	var output bloom.Child
	if len(m.checkOutput) == 0 {
		output = bloom.Text("waiting for output…").Style(StyleDim)
	} else {
		start := m.checkScroll
		if start < 0 {
			start = 0
		}
		if start > len(m.checkOutput) {
			start = max(0, len(m.checkOutput)-1)
		}
		output = bloom.List(len(m.checkOutput), func(i int) bloom.Child {
			return bloom.Text(m.checkOutput[i]).Style(StyleBody).NoWrap()
		}).Offset(start)
	}
	left := bloom.Box(StylePanel, output).Edge(bloom.Top, bloom.Start, titleNode)
	if borderFx {
		left = bloom.Box(StylePanel, output).
			Edge(bloom.Top, bloom.Start, titleNode).
			Edge(bloom.Top, bloom.End, bloom.Text(" streaming ").Style(StyleFooter)).
			BorderFx(m.phaseFloat(), fx.Comet{Color: ColorAccent, Length: 12})
	}
	side := bloom.Column(
		bloom.Fill(m.bloomDetailPet()),
	).Gap(1)
	return m.bloomBodyWrap(bloom.Row(
		bloom.Grow(2, left).Min(38),
		bloom.Fixed(30, side).Collapsible(1),
	).Gap(1))
}

func (m Model) bloomHelp() bloom.Child {
	row := func(key, desc string) bloom.Child {
		return bloom.Row(
			bloom.Auto(bloom.Text(key).Style(StyleKeyCap)),
			bloom.Auto(bloom.Text(" "+desc).Style(StyleBody)),
		)
	}
	section := func(s string) bloom.Child {
		return bloom.Row(bloom.Text(s).Style(StylePanelTitle))
	}
	line := func(s string, st lipgloss.Style) bloom.Child {
		return bloom.Row(bloom.Text(s).Style(st))
	}
	rows := []bloom.Child{
		line("gymctl shell", StyleSectionTitle),
		line("A live Bloom-laid-out mission control for Jerry's Gym.", StyleBody),
		line(" ", StyleBody),
		section("NAVIGATION"),
		row("enter", "choose / open selected item"),
		row("↑↓ / jk / tab", "move cursor"),
		row("1-9", "quick-select track, exercise, or SSH node"),
		row("b / esc", "go back / close a panel"),
		row("? ", "toggle this help"),
		row("q / ctrl+c", "quit"),
		line(" ", StyleBody),
		section("EXERCISE ACTIONS"),
		row("s", "start exercise environment"),
		row("r", "reset exercise environment"),
		row("h", "peek at free hint"),
		row("c", "run streaming checks"),
		row("e / k", "print env exports / export kubeconfig"),
		line(" ", StyleBody),
		section("MOTION & TERMINAL"),
		line("Panels, layers, toasts & borders: bloom.", StyleDim),
		line("Terminal progress/status: OSC 9;4 · 7501.", StyleDim),
		line(" ", StyleBody),
		bloom.Row(
			bloom.Auto(bloom.Text("esc").Style(StyleKeyCap).On(on.Click(on.Msg(footerActionMsg{key: "esc"})))),
			bloom.Auto(bloom.Text(" or ").Style(StyleFooter)),
			bloom.Auto(bloom.Text("?").Style(StyleKeyCap).On(on.Click(on.Msg(footerActionMsg{key: "?"})))),
			bloom.Auto(bloom.Text(" close help").Style(StyleFooter)),
		),
	}
	return bloom.Box(StyleHelp.Width(68), bloom.Column(rows...).Gap(0))
}

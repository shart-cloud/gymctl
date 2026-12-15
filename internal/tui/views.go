package tui

import (
	"fmt"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"gymctl/internal/environment"
	"gymctl/internal/pet"
	"gymctl/internal/scenario"
)

func (m Model) renderEnvironmentPanel(ex *scenario.Exercise) string {
	if ex == nil || ex.Spec.Environment.Type != "kubernetes" {
		return ""
	}
	state := m.exState
	if state == nil {
		return StyleDim.Render("Environment: not started yet")
	}

	var b strings.Builder
	provider := state.Provider
	if provider == "" {
		provider = "kubernetes"
	}
	b.WriteString(StyleBody.Render(fmt.Sprintf("Provider: %s", provider)) + "\n")

	if ex.Spec.Environment.Kubernetes != nil && ex.Spec.Environment.Kubernetes.Provider == "vagrant" {
		mode := environment.ResolveVagrantBootstrapMode(ex.Spec.Environment.Kubernetes)
		b.WriteString(StyleBody.Render(fmt.Sprintf("Mode: %s", mode)) + "\n")
	}

	if state.Kubeconfig != "" {
		b.WriteString(StyleBody.Render("Kubeconfig: ready") + "\n")
	} else {
		b.WriteString(StyleDim.Render("Kubeconfig: not exported") + "\n")
	}

	nodes := m.selectedNodeRefs()
	if len(nodes) > 0 {
		for i, node := range nodes {
			runtimeName := state.Nodes[node]
			b.WriteString(StyleDim.Render(fmt.Sprintf("[%d] ssh %s (%s)", i+1, node, runtimeName)) + "\n")
		}
	}

	return strings.TrimRight(b.String(), "\n")
}

// View implements tea.Model.
func (m Model) View() tea.View {
	return m.bloomView()
}

func (m Model) viewHome() string {
	var b strings.Builder
	b.WriteString("\n")

	width := m.width
	if width <= 0 {
		width = 88
	}
	ruleW := width - 4
	if ruleW > 92 {
		ruleW = 92
	}
	if ruleW < 20 {
		ruleW = 20
	}

	brand := gradientText("gymctl", m.frame, ColorAccent, ColorSecondary, ColorSuccess)
	b.WriteString("  " + brand + StyleSecondary.Render(" · jerry's gym"))
	if m.hasFocus || m.frame > 0 {
		b.WriteString("   " + pulseDot(m.frame, ColorSuccess) + StyleFooter.Render(" live"))
	}
	b.WriteString("\n")
	b.WriteString("  " + shimmerSweep(ruleW, m.frame) + "\n\n")

	done, total := m.overallProgress()

	barWidth := 38
	if m.width > 0 && m.width-24 < barWidth {
		barWidth = m.width - 24
	}
	if barWidth < 10 {
		barWidth = 10
	}
	bar := animatedBar(done, total, barWidth, m.frame)
	progressText := fmt.Sprintf("%s\n%s", bar,
		StyleBody.Render(fmt.Sprintf("%s of %s exercises complete · %d tracks",
			StyleHighlight.Render(fmt.Sprintf("%d", done)),
			StyleHighlight.Render(fmt.Sprintf("%d", total)),
			len(m.tracks))))
	if active := m.activeExerciseName(); active != "" {
		progressText += "\n" + pulseDot(m.frame, ColorAccent) + " " +
			StyleBody.Render("active: ") + StyleHighlight.Render(active) + StyleFooter.Render(" — press enter to browse")
	}

	tracksBody := "No tracks found."
	if len(m.tracks) > 0 {
		lines := make([]string, 0, len(m.tracks))
		for i, track := range m.tracks {
			trackProgress := animatedBar(track.completed, track.total, 18, m.frame+i*3)
			lines = append(lines, fmt.Sprintf("%s %s  %s",
				StyleSecondary.Render("▸"),
				StyleBody.Render(track.name),
				trackProgress))
		}
		tracksBody = strings.Join(lines, "\n")
	}

	b.WriteString("  " + renderPanel("mission control", progressText) + "\n\n")
	b.WriteString("  " + renderPanel("tracks", tracksBody) + "\n\n")
	b.WriteString("  " + renderPanel("jerry says", StyleBody.Render(m.greeting)) + "\n\n")
	b.WriteString("  " + renderPanel("controls", strings.Join([]string{
		StyleKeyCap.Render("enter") + StyleFooter.Render("  browse exercises"),
		StyleKeyCap.Render("q") + StyleFooter.Render("      quit"),
	}, "\n")) + "\n\n")

	// Jerry idles at the bottom of the home screen, blinking.
	for _, ln := range pet.Sprite(pet.Idle, m.frame) {
		b.WriteString("  " + StyleDim.Render(ln) + "\n")
	}
	b.WriteString("  " + StyleSecondary.Render("jerry") + StyleFooter.Render(" · idling · watching the cluster"))

	return b.String()
}

func (m Model) viewTrackSelect() string {
	var b strings.Builder

	b.WriteString("\n")
	b.WriteString("  " + StyleSecondary.Render("◆ ") + StyleSectionTitle.Render("select a track") + "  " + StyleFooter.Render(spinner(m.frame)) + "\n")
	b.WriteString("  " + shimmerSweep(min(60, max(20, m.width-8)), m.frame) + "\n\n")

	var lines []string
	if len(m.tracks) == 0 {
		lines = append(lines, StyleDim.Render("No tracks discovered in tasks catalog."))
	}

	for i, t := range m.tracks {
		shortBar := animatedBar(t.completed, t.total, 14, m.frame+i*2)
		line := fmt.Sprintf("%d. %s  ·  %d/%d complete", i+1, t.name, t.completed, t.total)
		if i == m.trackCursor {
			lines = append(lines, StyleSelected.Render("> "+line)+"  "+shortBar+" "+pulseDot(m.frame, ColorAccent))
		} else {
			lines = append(lines, "  "+StyleBody.Render(line)+"  "+shortBar)
		}
	}
	b.WriteString("  " + renderPanel("tracks", strings.Join(lines, "\n")) + "\n")

	b.WriteString("\n")
	b.WriteString("  " + StyleKey.Render("[↑↓/jk/tab]") + StyleFooter.Render(" Move") + "   ")
	b.WriteString(StyleKey.Render("[Enter]") + StyleFooter.Render(" Select") + "   ")
	b.WriteString(StyleKey.Render("[1-9]") + StyleFooter.Render(" Quick Select") + "   ")
	b.WriteString(StyleKey.Render("[b]") + StyleFooter.Render(" Back") + "   ")
	b.WriteString(StyleKey.Render("[q]") + StyleFooter.Render(" Quit") + "\n")

	return b.String()
}

func (m Model) viewExerciseList() string {
	var b strings.Builder
	exercises := m.trackExercises()
	visRows := m.visibleListRows()

	b.WriteString("\n")
	exercisesAll := m.trackExercises()
	trackDone := 0
	for _, entry := range exercisesAll {
		if st, ok := m.prog.Exercises[entry.Exercise.Metadata.Name]; ok && st.Status == "completed" {
			trackDone++
		}
	}
	b.WriteString("  " + StyleTrack.Render(m.selectedTrack) + "  " + animatedBar(trackDone, len(exercisesAll), 18, m.frame) + "\n")
	b.WriteString("  " + shimmerSweep(min(60, max(20, m.width-8)), m.frame) + "\n\n")

	start := m.listScroll
	end := start + visRows
	if end > len(exercises) {
		end = len(exercises)
	}

	var lines []string
	for i := start; i < end; i++ {
		entry := exercises[i]
		ex := entry.Exercise
		name := ex.Metadata.Name
		locked := m.isLocked(ex)

		var statusIcon string
		if st, ok := m.prog.Exercises[name]; ok {
			switch st.Status {
			case "completed":
				statusIcon = StyleSuccess.Render("✓")
			case "started", "in_progress":
				statusIcon = StyleWarning.Render("◉")
			default:
				statusIcon = StyleDim.Render("◌")
			}
		} else {
			statusIcon = StyleDim.Render("◌")
		}

		diff := DifficultyStyle(ex.Spec.Difficulty).Render(ex.Spec.Difficulty)
		timeStr := ""
		if ex.Spec.EstimatedTime != "" {
			timeStr = StyleDim.Render(" · " + ex.Spec.EstimatedTime)
		}

		title := ex.Metadata.Title
		if title == "" {
			title = name
		}

		var lineContent string
		if locked {
			prereqs := strings.Join(ex.Spec.Prerequisites, ", ")
			lineContent = fmt.Sprintf("%s  %s%s  [needs: %s]",
				statusIcon,
				StyleDim.Render(title),
				timeStr,
				StyleDim.Render(prereqs),
			)
		} else {
			lineContent = fmt.Sprintf("%s  %s  %s%s",
				statusIcon,
				title,
				diff,
				timeStr,
			)
		}

		if i == m.exerciseCursor {
			lines = append(lines, StyleSelected.Render(fmt.Sprintf("> %d. %s", i+1, lineContent))+" "+pulseDot(m.frame, ColorAccent))
		} else {
			lines = append(lines, fmt.Sprintf("  %d. %s", i+1, lineContent))
		}
	}
	if len(exercises) == 0 {
		lines = append(lines, StyleDim.Render("No exercises in this track."))
	}

	scrollHint := ""
	if len(exercises) > visRows {
		indicator := fmt.Sprintf("showing %d–%d of %d", start+1, end, len(exercises))
		if m.listScroll > 0 {
			indicator = "↑ " + indicator
		}
		if end < len(exercises) {
			indicator += " ↓"
		}
		scrollHint = "\n  " + StyleDim.Render(indicator)
	}

	b.WriteString("  " + renderPanel("exercises", strings.Join(lines, "\n")+scrollHint) + "\n")

	b.WriteString("\n")
	b.WriteString("  " + StyleKey.Render("[↑↓/jk]") + StyleFooter.Render(" Move") + "   ")
	b.WriteString(StyleKey.Render("[Enter]") + StyleFooter.Render(" Open") + "   ")
	b.WriteString(StyleKey.Render("[1-9]") + StyleFooter.Render(" Quick Open") + "   ")
	b.WriteString(StyleKey.Render("[b]") + StyleFooter.Render(" Back") + "   ")
	b.WriteString(StyleKey.Render("[q]") + StyleFooter.Render(" Quit") + "\n")

	return b.String()
}

func (m Model) viewExerciseDetail() string {
	var b strings.Builder
	ex := m.selectedEx

	b.WriteString("\n")
	b.WriteString(m.renderBrief(ex) + "\n")

	var brief []string

	if len(ex.Spec.LearningOutcomes) > 0 {
		for _, lo := range ex.Spec.LearningOutcomes {
			brief = append(brief, "• "+StyleBody.Render(lo))
		}
	}

	if len(ex.Spec.Tags) > 0 {
		brief = append(brief, StyleDim.Render("tags: "+strings.Join(ex.Spec.Tags, ", ")))
	}

	meta := []string{}
	if ex.Spec.EstimatedTime != "" {
		meta = append(meta, "⏱ "+ex.Spec.EstimatedTime)
	}
	if ex.Spec.Points > 0 {
		meta = append(meta, fmt.Sprintf("★ %d pts", ex.Spec.Points))
	}
	if len(meta) > 0 {
		brief = append(brief, StyleDim.Render(strings.Join(meta, "   ")))
	}
	if len(brief) > 0 {
		b.WriteString("  " + renderPanel("brief", strings.Join(brief, "\n")) + "\n")
	}

	b.WriteString("\n")
	envContent := strings.TrimSpace(m.renderEnvironmentPanel(ex))
	if envContent == "" {
		envContent = StyleDim.Render("No environment info available")
	}
	b.WriteString("  " + renderPanel("environment", envContent) + "\n")
	b.WriteString("\n")
	b.WriteString(m.renderPetBlock() + "\n\n")

	locked := m.isLocked(ex)
	if locked {
		b.WriteString("  " + StyleDim.Render("[s] Start (locked)") + "   ")
		b.WriteString(StyleDim.Render("[r] Reset (locked)") + "   ")
	} else {
		b.WriteString("  " + StyleKey.Render("[s]") + StyleFooter.Render(" Start") + "   ")
		b.WriteString(StyleKey.Render("[r]") + StyleFooter.Render(" Reset") + "   ")
	}

	hasFreeHint := false
	for _, h := range ex.Spec.Hints {
		if h.Cost == 0 {
			hasFreeHint = true
			break
		}
	}
	if hasFreeHint {
		b.WriteString(StyleKey.Render("[h]") + StyleFooter.Render(" Hint") + "   ")
	}
	b.WriteString(StyleKey.Render("[c]") + StyleFooter.Render(" Check") + "   ")
	b.WriteString(StyleKey.Render("[e]") + StyleFooter.Render(" Env") + "   ")
	b.WriteString(StyleKey.Render("[k]") + StyleFooter.Render(" Kubeconfig") + "   ")
	b.WriteString(StyleKey.Render("[b]") + StyleFooter.Render(" Back") + "   ")
	b.WriteString(StyleKey.Render("[q]") + StyleFooter.Render(" Quit") + "\n")

	if m.statusLine != "" {
		b.WriteString("\n")
		statusStyle := StyleDim
		switch {
		case strings.Contains(m.statusLine, "failed") || strings.Contains(m.statusLine, "error"):
			statusStyle = StyleError
		case strings.Contains(m.statusLine, "complete"):
			statusStyle = StyleSuccess
		}
		b.WriteString("  " + renderPanel("latest", statusStyle.Render(m.statusLine)) + "\n")
	}

	return b.String()
}

// renderBrief renders the flat, minimal exercise brief: a bold lowercase title,
// a difficulty marker, a thin rule, and the word-wrapped description. No
// box-art, no ticket metadata. Reads from Brief data when present.
func (m Model) renderBrief(ex *scenario.Exercise) string {
	width := m.width - 4
	if width < 50 {
		width = 50
	}
	if width > 96 {
		width = 96
	}

	var summary, description string
	if t := ex.Spec.Brief; t != nil {
		summary = t.Summary
		description = t.Description
	}
	if summary == "" {
		summary = ex.Metadata.Title
	}
	if summary == "" {
		summary = ex.Metadata.Name
	}
	if description == "" {
		description = ex.Spec.Description
	}

	var b strings.Builder

	title := StyleSectionTitle.Render(strings.ToLower(summary))
	if diff := ex.Spec.Difficulty; diff != "" {
		marker := StyleHighlight.Render("●") + " " + DifficultyStyle(diff).Render(diff)
		gap := width - lipgloss.Width(title) - lipgloss.Width(marker)
		if gap < 2 {
			gap = 2
		}
		b.WriteString("  " + title + strings.Repeat(" ", gap) + marker + "\n")
	} else {
		b.WriteString("  " + title + "\n")
	}

	b.WriteString("  " + StyleTicketBorder.Render(strings.Repeat("─", width)) + "\n")

	for _, line := range wordWrap(description, width) {
		if line == "" {
			b.WriteString("\n")
		} else {
			b.WriteString("  " + StyleBody.Render(line) + "\n")
		}
	}

	return b.String()
}

// petMoodForSelected returns Jerry's resting mood for the selected exercise:
// celebrate when it's solved, otherwise nervously watching you poke at his mess.
// Lifecycle actions (check/reset/shell) override this via the petMood field.
func (m Model) petMoodForSelected() pet.Mood {
	if m.selectedEx != nil {
		if st, ok := m.prog.Exercises[m.selectedEx.Metadata.Name]; ok && st.Status == "completed" {
			return pet.Celebrate
		}
	}
	return pet.Nervous
}

// renderPetBlock draws Jerry's animated sprite plus a mood caption. The frame
// counter (driven by tickMsg) makes him blink.
func (m Model) renderPetBlock() string {
	var b strings.Builder
	sprite := pet.Sprite(m.petMood, m.frame)
	for i, ln := range sprite {
		left := "  "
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
		b.WriteString(left + StyleDim.Render(ln) + right + "\n")
	}
	moodColor := ColorAccent
	switch m.petMood {
	case pet.Happy, pet.Celebrate:
		moodColor = ColorSuccess
	case pet.Sad:
		moodColor = ColorError
	case pet.Thinking:
		moodColor = ColorSecondary
	}
	b.WriteString("  " + lipgloss.NewStyle().Bold(true).Foreground(moodColor).Render("jerry") +
		StyleFooter.Render(" · "+m.petMood.Label()))
	return b.String()
}

// viewCheckRun renders the streaming-check pane: a live scroll of `gymctl check`
// output with Jerry thinking beside it, then his verdict once the run finishes.
func (m Model) viewCheckRun() string {
	var b strings.Builder

	name := ""
	if m.selectedEx != nil {
		name = m.selectedEx.Metadata.Name
	}
	title := "check · " + name
	if m.checkRunning {
		title = "running check · " + name
	}
	b.WriteString("\n")
	if m.checkRunning {
		b.WriteString("  " + StyleSecondary.Render(spinner(m.frame)+" ") + StyleSecondary.Bold(true).Render(title) + "  " + StyleFooter.Render("streaming…") + "\n")
		b.WriteString("  " + shimmerSweep(min(64, max(20, m.width-8)), m.frame) + "\n")
	} else {
		b.WriteString("  " + StyleCardTitle.Render(title) + "\n")
	}
	if !m.checkRunning && m.statusLine != "" {
		b.WriteString("  " + StyleDim.Render(m.statusLine) + "\n")
	}
	b.WriteString("\n")

	// Jerry — thinking while the check runs, verdict once it lands.
	b.WriteString(m.renderPetBlock() + "\n\n")

	// Scrollable output window.
	rows := m.visibleCheckRows()
	total := len(m.checkOutput)
	maxScroll := total - rows
	if maxScroll < 0 {
		maxScroll = 0
	}
	start := m.checkScroll
	if start > maxScroll {
		start = maxScroll
	}
	if start < 0 {
		start = 0
	}
	end := start + rows
	if end > total {
		end = total
	}

	if total == 0 {
		b.WriteString("  " + StyleDim.Render("waiting for output…") + "\n")
	} else {
		for _, ln := range m.checkOutput[start:end] {
			b.WriteString("  " + StyleBody.Render(ln) + "\n")
		}
	}

	// Footer.
	b.WriteString("\n")
	scrollHelp := StyleKey.Render("↑/↓") + StyleFooter.Render(" scroll   ")
	if m.checkRunning {
		b.WriteString("  " + StyleFooter.Render("running…   ") + scrollHelp +
			StyleKey.Render("esc") + StyleFooter.Render(" back (keeps running)"))
	} else {
		var pos string
		if !m.checkFollow && maxScroll > 0 {
			pos = StyleFooter.Render(fmt.Sprintf("[%d/%d]   ", end, total))
		}
		b.WriteString("  " + pos + scrollHelp + StyleKey.Render("esc") + StyleFooter.Render(" back"))
	}

	return b.String()
}

// renderPanel renders a flat panel: a dim lowercase title over the body, no
// border and no fill — the de-boxed, codex-style look.
func renderPanel(title, body string) string {
	header := StyleCardTitle.Render(title)
	content := StyleCardBody.Render(strings.TrimSpace(body))
	return header + "\n" + content
}

func (m Model) viewHintPeek() string {
	var b strings.Builder

	freeHintCount := 0
	for _, h := range m.selectedEx.Spec.Hints {
		if h.Cost == 0 {
			freeHintCount++
		}
	}
	hintTitle := "Free Hint"
	if freeHintCount > 1 {
		hintTitle = fmt.Sprintf("Free Hints (%d available)", freeHintCount)
	}

	b.WriteString("\n")
	b.WriteString("  " + StyleSectionTitle.Render(hintTitle) + "\n")
	b.WriteString("  " + StyleDim.Render(strings.Repeat("─", 60)) + "\n\n")

	lines := strings.Split(m.hintContent, "\n")
	visRows := m.visibleHintRows()
	start := m.hintScroll
	end := start + visRows
	if end > len(lines) {
		end = len(lines)
	}

	for _, line := range lines[start:end] {
		if strings.HasPrefix(strings.TrimSpace(line), "$") || strings.HasPrefix(line, "    ") {
			b.WriteString("  " + StyleHighlight.Render(line) + "\n")
		} else {
			b.WriteString("  " + StyleBody.Render(line) + "\n")
		}
	}

	if len(lines) > visRows {
		b.WriteString("\n")
		b.WriteString("  " + StyleDim.Render(
			fmt.Sprintf("[↑↓/jk · PgUp/PgDn — line %d/%d]", m.hintScroll+1, len(lines))) + "\n")
	}

	b.WriteString("\n")
	b.WriteString("  " + StyleKey.Render("[b/Esc]") + StyleFooter.Render(" Back") + "\n")

	return b.String()
}

func (m Model) viewStartConfirm() string {
	var b strings.Builder

	b.WriteString("\n")
	b.WriteString("  " + StyleSectionTitle.Render("Start Exercise") + "\n\n")
	b.WriteString("  " + StyleBody.Render("How would you like to proceed?") + "\n\n")

	primaryAction := "Start exercise"
	ex := m.selectedEx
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

	choices := []string{
		primaryAction,
		"Exit TUI — continue in terminal",
	}

	for i, c := range choices {
		if i == m.startChoice {
			b.WriteString(StyleSelected.Render("> "+c) + "\n")
		} else {
			b.WriteString("  " + StyleBody.Render(c) + "\n")
		}
	}

	b.WriteString("\n")
	b.WriteString("  " + StyleKey.Render("[↑↓]") + StyleFooter.Render(" Choose") + "   ")
	b.WriteString(StyleKey.Render("[Enter]") + StyleFooter.Render(" Confirm") + "   ")
	b.WriteString(StyleKey.Render("[Esc]") + StyleFooter.Render(" Cancel") + "\n")

	return b.String()
}

func wordWrap(text string, width int) []string {
	var lines []string
	for i, paragraph := range strings.Split(strings.TrimRight(text, "\n"), "\n\n") {
		paragraph = strings.TrimSpace(strings.ReplaceAll(paragraph, "\n", " "))
		if i > 0 {
			lines = append(lines, "")
		}
		if paragraph == "" {
			continue
		}
		words := strings.Fields(paragraph)
		current := ""
		currentLen := 0
		for _, word := range words {
			wordLen := utf8.RuneCountInString(word)
			if current == "" {
				current = word
				currentLen = wordLen
			} else if currentLen+1+wordLen <= width {
				current += " " + word
				currentLen += 1 + wordLen
			} else {
				lines = append(lines, current)
				current = word
				currentLen = wordLen
			}
		}
		if current != "" {
			lines = append(lines, current)
		}
	}
	return lines
}

package cockpit

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"gymctl/internal/learner"
)

// CoachingSignal contains only classified events and counts, never terminal text.
type CoachingSignal struct {
	Trigger  string
	Group    string
	Streak   int
	Passed   int
	Total    int
	Previous string
}

type SelectMove func(context.Context, CoachingSignal) (string, error)

type coaching struct {
	outcomes                                        learner.Teaching
	situation                                       string
	demo                                            string
	offer                                           string
	demoSeen                                        bool
	requests, shown, recovered, improved, unchanged int
	lastAt                                          int64
	lastMove, cue, trigger                          string
	baseline, total                                 int
	cancel                                          context.CancelFunc
}

type moveMsg struct {
	request int
	move    string
}

func (c *coaching) clear() {
	if c.cancel != nil {
		c.cancel()
		c.cancel = nil
	}
	c.offer = ""
	c.cue = ""
	c.trigger = ""
}

func (c coaching) summary() string {
	if c.shown == 0 {
		return ""
	}
	return fmt.Sprintf("After %d nudges · %d returns to zero · %d higher check scores · %d repeated setbacks", c.shown, c.recovered, c.improved, c.unchanged)
}

func (m *Model) finishMove(result string, progress bool) {
	c := &m.coaching
	if c.cue != "" {
		counts := c.outcomes.Counts(c.situation, c.lastMove)
		if progress {
			counts.Progress++
		} else {
			counts.Setbacks++
		}
		m.observation.add(m.currentQuestionElapsedSec(), "After "+c.lastMove+" · "+result)
	}
	c.clear()
}

func (m *Model) coachCommand() tea.Cmd {
	if !m.cfg.AutoCoach {
		return nil
	}
	o, c := &m.observation, &m.coaching
	if o.streak == 0 {
		if c.trigger == "shell" {
			if c.cue != "" {
				c.recovered++
			}
			m.finishMove("exit returned to zero", true)
		}
		return nil
	}
	if o.streak < 3 {
		return nil
	}
	if c.trigger == "shell" && c.cue != "" && o.commands-c.baseline >= 3 {
		c.unchanged++
		m.finishMove("three more nonzero exits", false)
	}
	return m.considerMove(CoachingSignal{Trigger: "shell", Group: o.lastGroup, Streak: o.streak})
}

func (m *Model) coachCheck(passed, total int, solved bool) tea.Cmd {
	c := &m.coaching
	old := m.checkSummary
	if c.demo != "" {
		if old != nil && total == old.TotalCount && total > 0 {
			counts := c.outcomes.Counts("checks", c.demo)
			if passed > old.PassedCount {
				counts.Progress++
			} else {
				counts.Setbacks++
			}
		}
		c.demo = ""
	}
	if !m.cfg.AutoCoach || total <= 0 {
		return nil
	}
	stalled := old != nil && old.TotalCount == total && passed <= old.PassedCount
	if c.trigger == "checks" && c.total == total && c.cue != "" {
		if passed > c.baseline {
			c.improved++
			m.finishMove("more checks passed", true)
		} else {
			c.unchanged++
			m.finishMove("check score did not rise", false)
		}
	} else {
		c.clear()
	}
	if solved || !stalled {
		return nil
	}
	return m.considerMove(CoachingSignal{Trigger: "checks", Passed: passed, Total: total})
}

func (m *Model) considerMove(s CoachingSignal) tea.Cmd {
	c := &m.coaching
	now := m.currentQuestionElapsedSec()
	if m.observation.quiet || m.coachRunning || m.checkRunning || c.trigger != "" || (c.requests > 0 && now-c.lastAt < 60) {
		return nil
	}
	if m.cfg.Hooks != nil && m.cfg.Hooks.State().Pending != "" {
		return nil
	}
	c.requests++
	c.lastAt = now
	c.trigger = s.Trigger
	c.baseline, c.total = s.Passed, s.Total
	c.situation = s.Trigger
	choices := []string{"isolate", "predict"}
	if s.Trigger == "checks" {
		choices = []string{"compare", "isolate"}
		if m.demo == nil && m.canDemo() && m.cfg.Exercise != nil && m.cfg.Exercise.Spec.Answers != nil && c.lastMove != "offer-demo" {
			for _, f := range m.cfg.Exercise.Spec.Answers.Fields {
				if m.offersDemo(f.Skill) && !slices.Contains(choices, "demo-"+f.Skill) {
					choices = append(choices, "demo-"+f.Skill)
				}
			}
		}
	} else if s.Group == "filter" {
		c.situation = "filter"
		choices = []string{"match", "predict", "isolate"}
	}
	if move := m.cfg.Teaching.Suggest(c.situation, c.lastMove, choices); move != "" {
		m.observation.add(now, "From saved practice · "+move)
		if skill, ok := strings.CutPrefix(move, "demo-"); ok {
			c.offer = skill
			move = "offer-demo"
		}
		m.showMove(move)
		return nil
	}
	s.Previous = c.lastMove
	choose := m.cfg.SelectMove
	if choose == nil || c.requests > 6 {
		m.showMove("")
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	c.cancel = cancel
	request := c.requests
	return func() tea.Msg {
		defer cancel()
		if ctx.Err() != nil {
			return moveMsg{request: request}
		}
		move, err := choose(ctx, s)
		if err != nil || ctx.Err() != nil {
			move = ""
		}
		return moveMsg{request, strings.TrimSpace(move)}
	}
}

func (m *Model) showMove(move string) {
	c := &m.coaching
	if c.cancel != nil {
		c.cancel()
		c.cancel = nil
	}
	if move == "quiet" {
		c.clear()
		return
	}
	if c.trigger == "checks" {
		if move != "compare" && move != "isolate" && c.offer == "" {
			move = "compare"
			if c.lastMove == move {
				move = "isolate"
			}
		}
	} else {
		c.baseline = m.observation.commands
		if move != "predict" && move != "isolate" && (move != "match" || c.situation != "filter") {
			move = "isolate"
			if c.situation == "filter" {
				move = "match"
			}
			if c.lastMove == move {
				move = "predict"
			}
		}
	}
	switch move {
	case "match":
		c.cue = "Expected no matches? Test one known row first."
	case "predict":
		c.cue = "Predict one output line. What did you get instead?"
	case "isolate":
		c.cue = "Run one step alone. Where does its output first differ?"
	case "offer-demo":
		c.cue = "Try the " + c.offer + " example · F8 to open"
	case "compare":
		c.cue = "Pick one failing check. Which file and value does it read?"
	}
	c.outcomes.Counts(c.situation, move).Shown++
	c.lastMove = move
	c.shown++
	m.observation.add(m.currentQuestionElapsedSec(), "Jerry · "+c.cue)
}

// StopCoaching cancels an outstanding selection when the cockpit closes.
func (m Model) StopCoaching() { m.coaching.clear() }

// Count a demo only after the learner advances it following an incomplete
// check. Opening a background terminal alone provides no evidence.
func (m *Model) demoAdvanced(skill string) {
	c := &m.coaching
	if !m.cfg.Observe || c.demoSeen {
		return
	}
	c.demoSeen = true
	c.clear()
	if old := m.checkSummary; old != nil && !old.AllPassed && old.TotalCount > 0 {
		c.demo = "demo-" + skill
		c.outcomes.Counts("checks", c.demo).Shown++
	}
}

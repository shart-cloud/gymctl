package cockpit

import (
	"strings"
	"testing"

	"gymctl/internal/mcpserver"
	"gymctl/internal/scenario"
)

func TestCockpitViewAndVimCommands(t *testing.T) {
	ex := &scenario.Exercise{
		Metadata: scenario.ExerciseMeta{Name: "gx-ia-tls-decrypt-001", Title: "Decrypt TLS"},
		Spec: scenario.ExerciseSpec{
			Answers: &scenario.AnswerSpec{
				Fields: []scenario.AnswerField{
					{Key: "portal_password", Prompt: "POSTed login password", Type: "string"},
				},
			},
		},
	}
	m := NewModel(Config{
		Exercise: ex,
		Context: &mcpserver.ExerciseContext{
			Name:        "gx-ia-tls-decrypt-001",
			Title:       "Decrypt TLS",
			Objective:   "1.1",
			Difficulty:  "advanced",
			Description: "Decrypt three sessions.",
		},
		WorkDir:   "/tmp/ws",
		InitialKV: map[string]string{"portal_password": "secret"},
	})
	m.width = 120
	m.height = 32

	// All tabs render cleanly.
	for _, tab := range []Tab{TabBrief, TabAnswers, TabChecks, TabCoach} {
		m.activeTab = tab
		v := m.View()
		if !strings.Contains(v.Content, "gx-ia-tls-decrypt-001") {
			t.Fatalf("tab %d view missing exercise name", tab)
		}
	}

	// :zen hides left drawer; :brief pops it back out.
	next, _ := m.executeCommand("zen")
	m2 := next.(Model)
	if m2.drawerOpen {
		t.Fatalf("expected :zen to hide left drawer")
	}

	next, _ = m2.executeCommand("brief")
	m3 := next.(Model)
	if !m3.drawerOpen || m3.activeTab != TabBrief {
		t.Fatalf("expected :brief to pop out Brief tab, got open=%v tab=%d", m3.drawerOpen, m3.activeTab)
	}

	// Running :brief again toggles it back off.
	next, _ = m3.executeCommand("brief")
	m4 := next.(Model)
	if m4.drawerOpen {
		t.Fatalf("expected second :brief to tuck drawer back away")
	}

	// :answers opens inline answer form in ModePanel.
	next, _ = m4.executeCommand("answers")
	m5 := next.(Model)
	if !m5.drawerOpen || m5.activeTab != TabAnswers || m5.mode != ModePanel {
		t.Fatalf("expected :answers -> open=true tab=TabAnswers mode=ModePanel")
	}
}

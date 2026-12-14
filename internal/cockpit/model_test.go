package cockpit

import (
	"strings"
	"testing"

	"gymctl/internal/mcpserver"
	"gymctl/internal/scenario"
)

func TestCockpitViewRendersAllTabs(t *testing.T) {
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

	for _, tab := range []Tab{TabBrief, TabAnswers, TabChecks, TabCoach} {
		m.activeTab = tab
		v := m.View()
		if !strings.Contains(v.Content, "gx-ia-tls-decrypt-001") {
			t.Fatalf("tab %d view missing exercise name", tab)
		}
	}
}

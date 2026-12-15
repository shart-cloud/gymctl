package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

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

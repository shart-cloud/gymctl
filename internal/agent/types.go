package agent

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// BackendInfo describes an available ACP or CLI coaching backend.
type BackendInfo struct {
	ID        string   `json:"id"`
	Kind      string   `json:"kind"` // "acp" or "cli"
	Available bool     `json:"available"`
	Command   []string `json:"command,omitempty"`
	Note      string   `json:"note,omitempty"`
}

// RunRequest configures a single coaching or viva grading turn.
type RunRequest struct {
	Backend       string
	Model         string
	CustomCommand []string
	GymctlBin     string
	TasksDir      string
	Teaching      bool
	// Learner adds the read-only learner evidence tools without the
	// teaching tools. Teaching implies it.
	Learner      bool
	ProgressFile string
	SystemPrompt string
	UserPrompt   string
	OnChunk      func(string)
	OnEvent      func(Event)
}

// DetectBackends inspects PATH and reports every supported agent backend.
func DetectBackends() []BackendInfo {
	has := func(bin string) bool {
		_, err := exec.LookPath(bin)
		return err == nil
	}

	hasNpx := has("npx")

	claudeACPCmd := []string{"claude-agent-acp"}
	claudeACPAvail := has("claude-agent-acp")
	claudeACPNote := "Claude Code over ACP"
	if !claudeACPAvail && has("claude") && hasNpx {
		claudeACPCmd = []string{"npx", "-y", "@agentclientprotocol/claude-agent-acp"}
		claudeACPAvail = true
		claudeACPNote = "Claude Code over ACP (via npx)"
	}

	codexACPCmd := []string{"codex-acp"}
	codexACPAvail := has("codex-acp")
	codexACPNote := "Codex over ACP"
	if !codexACPAvail && has("codex") && hasNpx {
		codexACPCmd = []string{"npx", "-y", "@agentclientprotocol/codex-acp"}
		codexACPAvail = true
		codexACPNote = "Codex over ACP (via npx)"
	}

	return []BackendInfo{
		{
			ID:        "claude",
			Kind:      "cli",
			Available: has("claude"),
			Command:   []string{"claude"},
			Note:      "Native Claude Code CLI sandboxed to gymctl MCP tools (fastest)",
		},
		{
			ID:        "gemini",
			Kind:      "acp",
			Available: has("gemini"),
			Command:   []string{"gemini", "--acp"},
			Note:      "Gemini CLI over native ACP + gymctl MCP",
		},
		{
			ID:        "claude-acp",
			Kind:      "acp",
			Available: claudeACPAvail,
			Command:   claudeACPCmd,
			Note:      claudeACPNote,
		},
		{
			ID:        "codex-acp",
			Kind:      "acp",
			Available: codexACPAvail,
			Command:   codexACPCmd,
			Note:      codexACPNote,
		},
		{
			ID:        "codex",
			Kind:      "cli",
			Available: has("codex"),
			Command:   []string{"codex"},
			Note:      "Native Codex CLI (read-only sandbox)",
		},
	}
}

// ResolveBackend picks a concrete backend from preference ("auto" or an explicit ID).
func ResolveBackend(preferred string, customCmd []string) (BackendInfo, error) {
	pref := strings.ToLower(strings.TrimSpace(preferred))
	if pref == "custom" {
		if len(customCmd) == 0 {
			return BackendInfo{}, fmt.Errorf("agent.backend is \"custom\" but agent.customCommand is empty in ~/.gym/config.yaml")
		}
		return BackendInfo{
			ID:        "custom",
			Kind:      "acp",
			Available: true,
			Command:   customCmd,
			Note:      "Custom ACP command",
		}, nil
	}

	backends := DetectBackends()
	if pref == "" || pref == "auto" {
		for _, b := range backends {
			if b.Available {
				return b, nil
			}
		}
		return BackendInfo{}, fmt.Errorf("no supported AI backend found on PATH (install claude, gemini, or codex — or connect any agent to `gymctl mcp`)")
	}

	for _, b := range backends {
		if strings.EqualFold(b.ID, pref) {
			if !b.Available {
				return BackendInfo{}, fmt.Errorf("configured backend %q is not available on PATH", pref)
			}
			return b, nil
		}
	}
	return BackendInfo{}, fmt.Errorf("unknown agent backend %q (choose: auto, claude, gemini, claude-acp, codex-acp, codex, custom)", pref)
}

// Run dispatches the coaching/viva turn to the resolved ACP or CLI backend.
func Run(ctx context.Context, req RunRequest) (string, error) {
	backend, err := ResolveBackend(req.Backend, req.CustomCommand)
	if err != nil {
		return "", err
	}
	switch backend.Kind {
	case "acp":
		return runACP(ctx, backend, req)
	case "cli":
		switch backend.ID {
		case "claude":
			return runClaudeCLI(ctx, req)
		case "codex":
			return runCodexCLI(ctx, req)
		}
	}
	return "", fmt.Errorf("unsupported backend kind %q (%s)", backend.Kind, backend.ID)
}

// MCPArgs returns the arguments the coach's gymctl MCP server starts with.
func (r RunRequest) MCPArgs() []string { return r.mcpArgs() }

func (r RunRequest) mcpArgs() []string {
	var args []string
	if strings.TrimSpace(r.TasksDir) != "" {
		args = append(args, "--tasks-dir", r.TasksDir)
	}
	if r.ProgressFile != "" {
		args = append(args, "--progress-file", r.ProgressFile)
	}
	args = append(args, "mcp")
	switch {
	case r.Teaching:
		args = append(args, "--teach", "--learner")
	case r.Learner:
		args = append(args, "--learner")
	}
	return args
}

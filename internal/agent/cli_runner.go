package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// runClaudeCLI uses the locally installed Claude Code CLI with a temporary
// --mcp-config pointing at `gymctl mcp` and hard --disallowedTools blocking all
// filesystem/shell access so it cannot bypass the spoiler-proof MCP boundary.
func runClaudeCLI(ctx context.Context, req RunRequest) (string, error) {
	sandboxDir, err := os.MkdirTemp("", "gymctl-claude-*")
	if err != nil {
		return "", fmt.Errorf("create sandbox dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(sandboxDir) }()

	args := []string{
		"-p",
		"--output-format", "stream-json",
		"--verbose",
		"--disallowedTools", "Bash,Read,Edit,Write,Glob,Grep,NotebookEdit,WebFetch,WebSearch",
	}

	if req.GymctlBin != "" {
		mcpArgs := []string{"mcp"}
		if strings.TrimSpace(req.TasksDir) != "" {
			mcpArgs = []string{"--tasks-dir", req.TasksDir, "mcp"}
		}
		mcpCfg := map[string]any{
			"mcpServers": map[string]any{
				"gymctl": map[string]any{
					"command": req.GymctlBin,
					"args":    mcpArgs,
				},
			},
		}
		rawCfg, err := json.Marshal(mcpCfg)
		if err != nil {
			return "", fmt.Errorf("marshal mcp config: %w", err)
		}
		cfgPath := filepath.Join(sandboxDir, "mcp.json")
		if err := os.WriteFile(cfgPath, rawCfg, 0o600); err != nil {
			return "", fmt.Errorf("write mcp config: %w", err)
		}
		args = append(args,
			"--mcp-config", cfgPath,
			"--strict-mcp-config",
			"--allowedTools", "mcp__gymctl__*",
		)
	}

	if strings.TrimSpace(req.Model) != "" {
		args = append(args, "--model", req.Model)
	}
	if strings.TrimSpace(req.SystemPrompt) != "" {
		args = append(args, "--append-system-prompt", req.SystemPrompt)
	}

	args = append(args, req.UserPrompt)

	cmd := exec.CommandContext(ctx, "claude", args...)
	cmd.Dir = sandboxDir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", fmt.Errorf("claude stdout pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("start claude cli: %w", err)
	}

	var accumulated strings.Builder
	var finalResult string
	emitted := false

	emitMessage := func(text string) {
		if text == "" {
			return
		}
		accumulated.WriteString(text)
		emitted = true
		if req.OnEvent != nil {
			req.OnEvent(Event{Kind: EventMessage, Text: text})
		} else if req.OnChunk != nil {
			req.OnChunk(text)
		}
	}

	type claudeBlock struct {
		Type      string          `json:"type"`
		Text      string          `json:"text"`
		Thinking  string          `json:"thinking"`
		ID        string          `json:"id"`
		Name      string          `json:"name"`
		Input     json.RawMessage `json:"input"`
		ToolUseID string          `json:"tool_use_id"`
		Content   json.RawMessage `json:"content"`
		IsError   bool            `json:"is_error"`
	}
	type claudeEvent struct {
		Type    string `json:"type"`
		Result  string `json:"result"`
		Message struct {
			Content []claudeBlock `json:"content"`
		} `json:"message"`
	}
	toolKindFor := func(name string) string {
		lower := strings.ToLower(name)
		switch {
		case strings.Contains(lower, "check"):
			return "execute"
		case strings.Contains(lower, "hint"):
			return "think"
		case strings.Contains(lower, "context"):
			return "read"
		case strings.Contains(lower, "ui"):
			return "think"
		case strings.Contains(lower, "read"):
			return "read"
		case strings.Contains(lower, "write"), strings.Contains(lower, "edit"):
			return "edit"
		default:
			return "execute"
		}
	}
	toolResultText := func(raw json.RawMessage) string {
		if len(raw) == 0 {
			return ""
		}
		var str string
		if err := json.Unmarshal(raw, &str); err == nil {
			return str
		}
		var blocks []claudeBlock
		if err := json.Unmarshal(raw, &blocks); err == nil {
			var parts []string
			for _, b := range blocks {
				if b.Type == "text" && b.Text != "" {
					parts = append(parts, b.Text)
				}
			}
			return strings.Join(parts, "\n")
		}
		return string(raw)
	}

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var ev claudeEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		switch ev.Type {
		case "assistant":
			firstTextInEvent := true
			for _, block := range ev.Message.Content {
				switch block.Type {
				case "text":
					if block.Text != "" {
						if accumulated.Len() > 0 && firstTextInEvent {
							emitMessage("\n\n")
						}
						emitMessage(block.Text)
						firstTextInEvent = false
					}
				case "thinking":
					if block.Thinking != "" && req.OnEvent != nil {
						req.OnEvent(Event{Kind: EventThought, Text: block.Thinking})
					}
				case "tool_use":
					if req.OnEvent != nil {
						name := block.Name
						tc := &ToolCall{
							ID:       block.ID,
							Name:     name,
							Title:    name,
							Kind:     toolKindFor(name),
							Status:   "in_progress",
							RawInput: append(json.RawMessage(nil), block.Input...),
						}
						req.OnEvent(Event{Kind: EventToolCall, Tool: tc})
					}
				}
			}
		case "user":
			for _, block := range ev.Message.Content {
				if block.Type == "tool_result" && req.OnEvent != nil {
					status := "completed"
					if block.IsError {
						status = "failed"
					}
					text := toolResultText(block.Content)
					tc := &ToolCall{
						ID:     block.ToolUseID,
						Status: status,
					}
					if text != "" {
						tc.Content = []ToolContent{{Type: "text", Text: text}}
					}
					req.OnEvent(Event{Kind: EventToolUpdate, Tool: tc})
				}
			}
		case "result":
			if ev.Result != "" {
				finalResult = ev.Result
			}
		}
	}

	waitErr := cmd.Wait()
	if waitErr != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = finalResult
		}
		return "", fmt.Errorf("claude cli failed: %w (%s)", waitErr, msg)
	}

	out := strings.TrimSpace(accumulated.String())
	if out == "" && finalResult != "" {
		out = strings.TrimSpace(finalResult)
		if !emitted {
			emitMessage(out)
		}
	}
	return out, nil
}

// runCodexCLI invokes `codex exec` in a read-only isolated directory with safe
// context embedded directly in the prompt.
func runCodexCLI(ctx context.Context, req RunRequest) (string, error) {
	sandboxDir, err := os.MkdirTemp("", "gymctl-codex-*")
	if err != nil {
		return "", fmt.Errorf("create sandbox dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(sandboxDir) }()

	outPath := filepath.Join(sandboxDir, "last-message.txt")
	args := []string{
		"exec",
		"--sandbox", "read-only",
		"--skip-git-repo-check",
		"-o", outPath,
	}
	if strings.TrimSpace(req.Model) != "" {
		args = append(args, "-m", req.Model)
	}

	prompt := req.UserPrompt
	if strings.TrimSpace(req.SystemPrompt) != "" {
		prompt = req.SystemPrompt + "\n\n---\n\n" + req.UserPrompt
	}
	args = append(args, prompt)

	cmd := exec.CommandContext(ctx, "codex", args...)
	cmd.Dir = sandboxDir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("codex cli failed: %w (%s)", err, strings.TrimSpace(stderr.String()))
	}

	raw, err := os.ReadFile(outPath)
	if err != nil {
		return "", fmt.Errorf("read codex output: %w", err)
	}
	out := strings.TrimSpace(string(raw))
	if req.OnChunk != nil && out != "" {
		req.OnChunk(out)
	}
	return out, nil
}

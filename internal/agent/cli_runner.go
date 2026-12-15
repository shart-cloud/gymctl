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
	defer os.RemoveAll(sandboxDir)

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

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var ev struct {
			Type    string `json:"type"`
			Result  string `json:"result"`
			Message struct {
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"message"`
		}
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		switch ev.Type {
		case "assistant":
			for _, block := range ev.Message.Content {
				if block.Type == "text" && block.Text != "" {
					accumulated.WriteString(block.Text)
					emitted = true
					if req.OnChunk != nil {
						req.OnChunk(block.Text)
					}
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
		if !emitted && req.OnChunk != nil {
			req.OnChunk(out)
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
	defer os.RemoveAll(sandboxDir)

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

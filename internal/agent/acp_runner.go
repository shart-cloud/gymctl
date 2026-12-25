package agent

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"sync"

	acp "github.com/coder/acp-go-sdk"
)

// sandboxedACPClient implements acp.Client with a strict spoiler-proof boundary:
// raw filesystem/terminal requests are denied, and permission prompts only
// approve gymctl's own MCP tools.
type sandboxedACPClient struct {
	mu        sync.Mutex
	buf       strings.Builder
	afterTool bool
	onChunk   func(string)
	onEvent   func(Event)
}

func (c *sandboxedACPClient) SessionUpdate(_ context.Context, params acp.SessionNotification) error {
	events := eventsFromUpdate(params.Update)
	if len(events) == 0 {
		return nil
	}

	c.mu.Lock()
	var chunkText string
	for i, ev := range events {
		switch ev.Kind {
		case EventToolCall:
			c.afterTool = c.buf.Len() > 0
		case EventMessage:
			if ev.Text == "" {
				continue
			}
			// Separate the agent's pre-tool commentary from its answer.
			if c.afterTool && !strings.HasSuffix(c.buf.String(), "\n") && !strings.HasPrefix(ev.Text, "\n") {
				events[i].Text = "\n\n" + ev.Text
			}
			c.afterTool = false
			chunkText += events[i].Text
			c.buf.WriteString(events[i].Text)
		}
	}
	chunkCb := c.onChunk
	eventCb := c.onEvent
	c.mu.Unlock()

	if chunkText != "" && chunkCb != nil {
		chunkCb(chunkText)
	}
	if eventCb != nil {
		for _, ev := range events {
			eventCb(ev)
		}
	}
	return nil
}

func (c *sandboxedACPClient) RequestPermission(_ context.Context, params acp.RequestPermissionRequest) (acp.RequestPermissionResponse, error) {
	// Only auto-allow tool calls belonging to gymctl's spoiler-proof MCP server.
	title := ""
	if rawTitle, ok := params.ToolCall.Title.Value(); ok {
		title = strings.ToLower(rawTitle)
	}
	isGymMCP := strings.Contains(title, "gymctl") || strings.Contains(title, "gym_")

	if isGymMCP {
		for _, opt := range params.Options {
			if opt.Kind == acp.PermissionOptionKindAllowOnce || opt.Kind == acp.PermissionOptionKindAllowAlways {
				return acp.RequestPermissionResponse{
					Outcome: acp.NewRequestPermissionOutcomeSelected(opt.OptionId),
				}, nil
			}
		}
	}

	// Reject any non-MCP shell/file tool call so the tutor can never read answer keys.
	for _, opt := range params.Options {
		if opt.Kind == acp.PermissionOptionKindRejectOnce || opt.Kind == acp.PermissionOptionKindRejectAlways {
			return acp.RequestPermissionResponse{
				Outcome: acp.NewRequestPermissionOutcomeSelected(opt.OptionId),
			}, nil
		}
	}
	return acp.RequestPermissionResponse{
		Outcome: acp.NewRequestPermissionOutcomeCancelled(),
	}, nil
}

func (c *sandboxedACPClient) ReadTextFile(_ context.Context, _ acp.ReadTextFileRequest) (acp.ReadTextFileResponse, error) {
	return acp.ReadTextFileResponse{}, fmt.Errorf("filesystem access disabled in gymctl coach mode; use gymctl MCP tools")
}

func (c *sandboxedACPClient) WriteTextFile(_ context.Context, _ acp.WriteTextFileRequest) (acp.WriteTextFileResponse, error) {
	return acp.WriteTextFileResponse{}, fmt.Errorf("filesystem write disabled in gymctl coach mode")
}

func (c *sandboxedACPClient) CreateTerminal(_ context.Context, _ acp.CreateTerminalRequest) (acp.CreateTerminalResponse, error) {
	return acp.CreateTerminalResponse{}, fmt.Errorf("terminal execution disabled in gymctl coach mode")
}

func (c *sandboxedACPClient) KillTerminal(_ context.Context, _ acp.KillTerminalRequest) (acp.KillTerminalResponse, error) {
	return acp.KillTerminalResponse{}, fmt.Errorf("terminal execution disabled in gymctl coach mode")
}

func (c *sandboxedACPClient) TerminalOutput(_ context.Context, _ acp.TerminalOutputRequest) (acp.TerminalOutputResponse, error) {
	return acp.TerminalOutputResponse{}, fmt.Errorf("terminal execution disabled in gymctl coach mode")
}

func (c *sandboxedACPClient) ReleaseTerminal(_ context.Context, _ acp.ReleaseTerminalRequest) (acp.ReleaseTerminalResponse, error) {
	return acp.ReleaseTerminalResponse{}, fmt.Errorf("terminal execution disabled in gymctl coach mode")
}

func (c *sandboxedACPClient) WaitForTerminalExit(_ context.Context, _ acp.WaitForTerminalExitRequest) (acp.WaitForTerminalExitResponse, error) {
	return acp.WaitForTerminalExitResponse{}, fmt.Errorf("terminal execution disabled in gymctl coach mode")
}

func (c *sandboxedACPClient) CompleteElicitation(_ context.Context, _ acp.CompleteElicitationNotification) error {
	return nil
}

func (c *sandboxedACPClient) CreateElicitation(_ context.Context, _ acp.CreateElicitationRequest) (acp.CreateElicitationResponse, error) {
	return acp.CreateElicitationResponse{}, fmt.Errorf("elicitation not supported")
}

func runACP(ctx context.Context, backend BackendInfo, req RunRequest) (string, error) {
	if len(backend.Command) == 0 {
		return "", fmt.Errorf("empty ACP command for backend %s", backend.ID)
	}

	// Isolate the agent's working directory so relative paths cannot see ~/.gym/state.
	sandboxCwd, err := os.MkdirTemp("", "gymctl-acp-cwd-*")
	if err != nil {
		return "", fmt.Errorf("create sandbox cwd: %w", err)
	}
	defer func() { _ = os.RemoveAll(sandboxCwd) }()

	cmd := exec.CommandContext(ctx, backend.Command[0], backend.Command[1:]...)
	cmd.Dir = sandboxCwd
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return "", fmt.Errorf("acp stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", fmt.Errorf("acp stdout pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("start ACP backend %s: %w", backend.ID, err)
	}
	defer func() {
		_ = stdin.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}()

	client := &sandboxedACPClient{onChunk: req.OnChunk, onEvent: req.OnEvent}
	conn := acp.NewClientSideConnection(client, stdin, stdout)
	// Keep normal connection shutdown diagnostics out of the coaching stream.
	conn.SetLogger(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn})))

	if _, err := conn.Initialize(ctx, acp.InitializeRequest{
		ProtocolVersion: acp.ProtocolVersionNumber,
		ClientInfo: &acp.Implementation{
			Name:    "gymctl",
			Version: "1.0.0",
		},
		ClientCapabilities: acp.ClientCapabilities{},
	}); err != nil {
		return "", fmt.Errorf("ACP initialize (%s): %w (%s)", backend.ID, err, strings.TrimSpace(stderr.String()))
	}

	var mcpServers []acp.McpServer
	if req.GymctlBin != "" {
		mcpArgs := req.mcpArgs()
		if req.OnEvent != nil {
			// Tool calls are streamed to a deck that renders gym_ui components.
			mcpArgs = append(mcpArgs, "--deck")
		}
		mcpServers = append(mcpServers, acp.McpServer{
			Stdio: &acp.McpServerStdio{
				Name:    "gymctl",
				Command: req.GymctlBin,
				Args:    mcpArgs,
				Env:     []acp.EnvVariable{},
			},
		})
	}

	sess, err := conn.NewSession(ctx, acp.NewSessionRequest{
		Cwd:        sandboxCwd,
		McpServers: mcpServers,
	})
	if err != nil {
		return "", fmt.Errorf("ACP new session (%s): %w (%s)", backend.ID, err, strings.TrimSpace(stderr.String()))
	}

	fullPrompt := req.UserPrompt
	if strings.TrimSpace(req.SystemPrompt) != "" {
		fullPrompt = req.SystemPrompt + "\n\n---\n\n" + req.UserPrompt
	}

	if _, err := conn.Prompt(ctx, acp.PromptRequest{
		SessionId: sess.SessionId,
		Prompt:    []acp.ContentBlock{acp.TextBlock(fullPrompt)},
	}); err != nil {
		return "", fmt.Errorf("ACP prompt (%s): %w (%s)", backend.ID, err, strings.TrimSpace(stderr.String()))
	}

	client.mu.Lock()
	out := client.buf.String()
	client.mu.Unlock()
	return strings.TrimSpace(out), nil
}

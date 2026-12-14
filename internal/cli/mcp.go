package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"

	"gymctl/internal/mcpserver"
)

func newMCPCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Run the local spoiler-proof MCP server for AI agents",
		Long: `Starts a local stdio Model Context Protocol (MCP) server exposing
spoiler-proof exercise context, checks, hints, objectives, and the Question Engine.

Connect Claude Code, Gemini CLI, Codex, or T3 Code to get live Socratic coaching
without ever exposing raw answer keys.`,
		// Silence normal startup banners — stdout is reserved for MCP JSON-RPC.
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Name() == "setup" {
				return nil
			}
			if resolved, err := resolveTasksDirectories(); err == nil && len(resolved) > 0 {
				tasksDir = joinTasksDirs(resolved)
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			srv := mcpserver.New(Version, liveMCPBackend{})
			return srv.Run(cmd.Context(), &mcp.StdioTransport{})
		},
	}

	cmd.AddCommand(newMCPSetupCmd())
	return cmd
}

func newMCPSetupCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "setup",
		Short: "Print 1-line MCP registration commands for Claude, Gemini, Codex, and editors",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			bin := "gymctl"
			if exe, err := os.Executable(); err == nil {
				if abs, err := filepath.Abs(exe); err == nil {
					bin = abs
				}
			}

			out := cmd.OutOrStdout()
			ColorHeader.Fprintln(out, "Connect your agent to gymctl MCP (spoiler-proof local server)")
			fmt.Fprintln(out)

			ColorBold.Fprintln(out, "Claude Code:")
			fmt.Fprintf(out, "  claude mcp add gymctl -- %s mcp\n\n", bin)

			ColorBold.Fprintln(out, "Codex CLI:")
			fmt.Fprintf(out, "  codex mcp add gymctl -- %s mcp\n\n", bin)

			ColorBold.Fprintln(out, "Gemini CLI (~/.gemini/settings.json):")
			fmt.Fprintf(out, "  \"mcpServers\": { \"gymctl\": { \"command\": %q, \"args\": [\"mcp\"] } }\n\n", bin)

			ColorBold.Fprintln(out, "Generic MCP JSON (Cursor / VS Code / T3 Code):")
			fmt.Fprintf(out, "  {\n    \"command\": %q,\n    \"args\": [\"mcp\"]\n  }\n", bin)
			return nil
		},
	}
}

func joinTasksDirs(dirs []string) string {
	out := ""
	for i, d := range dirs {
		if i > 0 {
			out += ","
		}
		out += d
	}
	return out
}

package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"

	"gymctl/internal/learner"
	"gymctl/internal/mcpserver"
)

func newMCPCmd() *cobra.Command {
	var share, teach, deck bool
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Run the local spoiler-proof MCP server for AI agents",
		Long: `Starts a local stdio Model Context Protocol (MCP) server exposing
spoiler-proof exercise search and start, context, answer saving, checks, hints,
objectives, readiness, telemetry and the Question Engine. The server sends
connecting agents the teaching loop to follow as its MCP instructions.

Connect Claude Code, Gemini CLI, Codex, or T3 Code to get live Socratic coaching
without ever exposing raw answer keys.

  gymctl mcp                     core tutoring tools
  gymctl mcp --teach             plus skill plans and focused repetitions on any pack skill
  gymctl mcp --learner           plus read-only learner evidence and review plans
  gymctl mcp --teach --learner   everything an AI tutor needs

gym_terminal_snapshot reads the learner's shared terminal: the terminal of
` + "`gymctl cockpit`" + `, or the embedded shell of ` + "`gymctl coach`" + ` unless that was
started with --private-shell. The other terminal tools (gym_terminal_suggest,
gym_terminal_wait, gym_demo_run) need the learner to work inside
` + "`gymctl cockpit --agent-hooks`" + `.`,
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
			srv := mcpserver.New(Version, liveMCPBackend{deck: deck})
			mcpserver.AddTerminalHooks(srv, resolveGymDir, recordDemonstration)
			if teach {
				mcpserver.AddTeachingTools(srv, teachActivity)
			}
			if share {
				mcpserver.AddLearnerTools(srv, func(ctx context.Context, name string) (learner.Report, error) {
					path, err := lessonPath()
					if err != nil {
						return learner.Report{}, err
					}
					return learnerReport(ctx, path, name)
				}, skillPlanForTrack)
			}
			return srv.Run(cmd.Context(), &mcp.StdioTransport{})
		},
	}

	cmd.Flags().BoolVar(&teach, "teach", false, "Allow skill planning and focused repetitions on pack skills and generated CSV activities: creation, grading and reset in new practice directories")
	cmd.Flags().BoolVar(&share, "learner", false, "Expose read-only learner evidence, session counts and lesson recommendations")
	cmd.Flags().BoolVar(&deck, "deck", false, "Set by gymctl's own coach and cockpit, which render gym_ui components")
	_ = cmd.Flags().MarkHidden("deck")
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
			fmt.Fprintf(out, "  claude mcp add gymctl -- %s mcp --teach --learner\n\n", bin)

			ColorBold.Fprintln(out, "Codex CLI:")
			fmt.Fprintf(out, "  codex mcp add gymctl -- %s mcp --teach --learner\n\n", bin)

			ColorBold.Fprintln(out, "Gemini CLI (~/.gemini/settings.json):")
			fmt.Fprintf(out, "  \"mcpServers\": { \"gymctl\": { \"command\": %q, \"args\": [\"mcp\", \"--teach\", \"--learner\"] } }\n\n", bin)

			ColorBold.Fprintln(out, "Generic MCP JSON (Cursor / VS Code / T3 Code):")
			fmt.Fprintf(out, "  {\n    \"command\": %q,\n    \"args\": [\"mcp\", \"--teach\", \"--learner\"]\n  }\n\n", bin)

			ColorBold.Fprintln(out, "Flags (drop either one to expose less):")
			fmt.Fprintln(out, "  (none)      exercises, context, answers, checks, hints, objectives, questions, readiness, telemetry")
			fmt.Fprintln(out, "  --teach     lets the agent plan what to teach next and create, grade and reset focused repetitions on any pack skill")
			fmt.Fprintln(out, "  --learner   shares read-only learner evidence, session history and review recommendations")
			fmt.Fprintln(out)
			ColorBold.Fprintln(out, "Live terminal tools:")
			fmt.Fprintln(out, "  The agent can read your terminal while you work inside `gymctl cockpit`, or in the")
			fmt.Fprintln(out, "  embedded shell of `gymctl coach` (start it with --private-shell to keep that local).")
			fmt.Fprintln(out, "  With `gymctl cockpit --agent-hooks` it can also wait for commands, queue editable")
			fmt.Fprintln(out, "  suggestions (F6 inserts, F7 dismisses) and open a skill's worked example from an")
			fmt.Fprintln(out, "  installed pack (F8).")
			fmt.Fprintln(out)
			ColorDim.Fprintln(out, "The server tells a connecting agent how to tutor: find a weak topic, start an exercise,")
			ColorDim.Fprintln(out, "hint before telling, check, quiz, record. Answers are graded here and never sent to the agent.")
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

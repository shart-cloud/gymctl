package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"gymctl/internal/agent"
	"gymctl/internal/config"
)

func newAgentCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:               "agent",
		Short:             "Manage named coach definitions (~/.gym/agents/*.yaml)",
		Args:              cobra.NoArgs,
		PersistentPreRunE: noTasksPreRun,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAgentShow(cmd, "")
		},
	}
	cmd.AddCommand(newAgentListCmd(), newAgentUseCmd(), newAgentShowCmd())
	return cmd
}

func newAgentListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List named coach definitions",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			gymDir, err := resolveGymDir()
			if err != nil {
				return err
			}
			cfg, err := config.Load(gymDir)
			if err != nil {
				return err
			}
			items, err := config.ListAgents(gymDir)
			if err != nil {
				return err
			}
			printListed(cmd.OutOrStdout(), "coach definitions", config.AgentsDir(gymDir), items, cfg.Coach, func(name string) string {
				a, err := config.LoadAgent(gymDir, name)
				if err != nil {
					return ""
				}
				backend := a.Backend
				if backend == "" {
					backend = "config backend"
				}
				if a.Description == "" {
					return "[" + backend + "]"
				}
				return "[" + backend + "] " + a.Description
			})
			return nil
		},
	}
}

func newAgentUseCmd() *cobra.Command {
	var clear bool
	cmd := &cobra.Command{
		Use:   "use <name>",
		Short: "Select the default named coach",
		Args: func(cmd *cobra.Command, args []string) error {
			if clear {
				return cobra.NoArgs(cmd, args)
			}
			return cobra.ExactArgs(1)(cmd, args)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			gymDir, err := resolveGymDir()
			if err != nil {
				return err
			}
			cfg, err := config.Load(gymDir)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if clear {
				cfg.Coach = ""
				if err := config.Save(gymDir, cfg); err != nil {
					return err
				}
				ColorSuccess.Fprintln(out, "Coach definition cleared; using the config.yaml agent block")
				return nil
			}
			name := strings.TrimSpace(args[0])
			if _, err := config.LoadAgent(gymDir, name); err != nil {
				return err
			}
			cfg.Coach = name
			if err := config.Save(gymDir, cfg); err != nil {
				return err
			}
			ColorSuccess.Fprintf(out, "Coach set to %q\n", name)
			if cfg.Profile != "" {
				if p, err := config.LoadProfile(gymDir, cfg.Profile); err == nil && p.Agent != "" && p.Agent != name {
					ColorDim.Fprintf(out, "Profile %q selects coach %q, which takes precedence.\n", p.Name, p.Agent)
				}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&clear, "clear", false, "Stop using a named coach")
	return cmd
}

func newAgentShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show [name]",
		Short: "Show the effective coach (or a named coach definition)",
		Args:  cobra.RangeArgs(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := ""
			if len(args) == 1 {
				name = strings.TrimSpace(args[0])
			}
			return runAgentShow(cmd, name)
		},
	}
}

func runAgentShow(cmd *cobra.Command, name string) error {
	gymDir, err := resolveGymDir()
	if err != nil {
		return err
	}
	r, err := config.Resolve(gymDir, config.Selection{Agent: name})
	if err != nil {
		return err
	}
	c := r.Coach
	out := cmd.OutOrStdout()
	if c.Name == "" {
		ColorHeader.Fprintln(out, "Coach: config agent block")
	} else {
		ColorHeader.Fprintf(out, "Coach: %s (%s)\n", c.Name, coachSource(c))
		ColorDim.Fprintf(out, "  %s\n", config.AgentPath(gymDir, c.Name))
	}
	fmt.Fprintf(out, "  Backend:  %s\n", c.Backend)
	if c.Model != "" {
		fmt.Fprintf(out, "  Model:    %s\n", c.Model)
	}
	if len(c.CustomCommand) > 0 {
		fmt.Fprintf(out, "  Command:  %s\n", strings.Join(c.CustomCommand, " "))
	}
	if resolved, err := agent.ResolveBackend(c.Backend, c.CustomCommand); err == nil {
		ColorSuccess.Fprintf(out, "  Active:   %s (%s)\n", resolved.ID, resolved.Kind)
	} else {
		ColorWarning.Fprintf(out, "  Active:   none (%v)\n", err)
	}
	if c.Instructions != "" {
		fmt.Fprintln(out)
		ColorBold.Fprintln(out, "Instructions:")
		for _, line := range strings.Split(c.Instructions, "\n") {
			fmt.Fprintf(out, "  %s\n", line)
		}
	}
	return nil
}

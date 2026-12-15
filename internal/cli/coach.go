package cli

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"gymctl/internal/agent"
	"gymctl/internal/config"
	internalexam "gymctl/internal/exam"
	"gymctl/internal/mcpserver"
	"gymctl/internal/questions"
	"gymctl/internal/telemetry"
	"gymctl/internal/termemu"
)

type coachOptions struct {
	exercise string
	backend  string
	model    string
	deeper   bool
	noCheck  bool
	tui      bool
	plain    bool
}

func newCoachCmd() *cobra.Command {
	opts := &coachOptions{}

	cmd := &cobra.Command{
		Use:     "coach [question...]",
		Aliases: []string{"tutor", "ask"},
		Short:   "Socratic coaching and post-solve debrief for the active drill",
		Long: `Ask a Socratic coach about your active exercise without spoiling answers.

Examples:
  gymctl coach "why is my tshark http filter empty?"
  gymctl coach --deeper
  gymctl coach                      # interactive session
  gymctl coach use claude           # save preferred backend
  gymctl coach status               # inspect detected ACP/CLI backends`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runCoach(cmd, args, opts)
		},
	}

	cmd.Flags().StringVarP(&opts.exercise, "exercise", "e", "", "Exercise name (defaults to active exercise)")
	cmd.Flags().StringVar(&opts.backend, "agent", "", "Override agent backend (claude|gemini|claude-acp|codex-acp|codex|auto)")
	cmd.Flags().StringVar(&opts.model, "model", "", "Override model passed to the agent backend")
	cmd.Flags().BoolVarP(&opts.deeper, "deeper", "d", false, "Escalate one Socratic tier (L1 -> L2 -> L3 -> L4)")
	cmd.Flags().BoolVar(&opts.noCheck, "no-check", false, "Skip running checks before coaching")
	cmd.Flags().BoolVar(&opts.tui, "tui", false, "Open the interactive Bubble Tea coach deck (default on a TTY)")
	cmd.Flags().BoolVar(&opts.plain, "plain", false, "Use the plain line-oriented coaching loop instead of the TUI")

	cmd.AddCommand(newCoachUseCmd(), newCoachStatusCmd())
	return cmd
}

func newCoachUseCmd() *cobra.Command {
	var model string
	cmd := &cobra.Command{
		Use:   "use <backend>",
		Short: "Save default AI backend (auto|claude|gemini|claude-acp|codex-acp|codex)",
		Args:  cobra.ExactArgs(1),
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			backendID := strings.ToLower(strings.TrimSpace(args[0]))
			if backendID != "auto" && backendID != "custom" {
				if _, err := agent.ResolveBackend(backendID, nil); err != nil {
					return err
				}
			}
			gymDir, err := resolveGymDir()
			if err != nil {
				return err
			}
			cfg, err := config.Load(gymDir)
			if err != nil {
				return err
			}
			cfg.Agent.Backend = backendID
			if model != "" {
				cfg.Agent.Model = model
			}
			if err := config.Save(gymDir, cfg); err != nil {
				return err
			}
			ColorSuccess.Fprintf(cmd.OutOrStdout(), "Coach backend set to %q\n", backendID)
			return nil
		},
	}
	cmd.Flags().StringVar(&model, "model", "", "Optional default model")
	return cmd
}

func newCoachStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show configured and detected ACP/CLI coaching backends",
		Args:  cobra.NoArgs,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			return nil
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
			detected := agent.DetectBackends()
			resolved, resErr := agent.ResolveBackend(cfg.Agent.Backend, cfg.Agent.CustomCommand)

			out := cmd.OutOrStdout()
			ColorHeader.Fprintln(out, "Coach Configuration")
			fmt.Fprintf(out, "  Configured backend: %s\n", cfg.Agent.Backend)
			if cfg.Agent.Model != "" {
				fmt.Fprintf(out, "  Configured model:   %s\n", cfg.Agent.Model)
			}
			if resErr == nil {
				ColorSuccess.Fprintf(out, "  Active backend:     %s (%s)\n", resolved.ID, resolved.Kind)
			} else {
				ColorWarning.Fprintf(out, "  Active backend:     none (%v)\n", resErr)
			}
			fmt.Fprintln(out)
			ColorBold.Fprintln(out, "Detected backends:")
			for _, b := range detected {
				if b.Available {
					ColorSuccess.Fprintf(out, "  ✓ %-12s [%-3s] %s\n", b.ID, b.Kind, b.Note)
				} else {
					ColorDim.Fprintf(out, "  ◌ %-12s [%-3s] not on PATH\n", b.ID, b.Kind)
				}
			}
			fmt.Fprintln(out)
			ColorDim.Fprintln(out, "Switch backend: gymctl coach use <backend>")
			ColorDim.Fprintln(out, "External agent: gymctl mcp setup")
			return nil
		},
	}
}

func runCoach(cmd *cobra.Command, args []string, opts *coachOptions) error {
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}

	gymDir, err := resolveGymDir()
	if err != nil {
		return err
	}
	if active, locked := internalexam.IsStrictExamActive(gymDir); locked {
		return fmt.Errorf("strict exam %s is active (%s remaining) — coaching is locked until `gymctl exam submit`",
			active.ID, active.Remaining(nowUTC()))
	}
	cfg, err := config.Load(gymDir)
	if err != nil {
		return err
	}
	backendPref := cfg.Agent.Backend
	if strings.TrimSpace(opts.backend) != "" {
		backendPref = opts.backend
	}
	modelPref := cfg.Agent.Model
	if strings.TrimSpace(opts.model) != "" {
		modelPref = opts.model
	}

	resolvedBackend, err := agent.ResolveBackend(backendPref, cfg.Agent.CustomCommand)
	if err != nil {
		return err
	}

	backend := liveMCPBackend{}
	ec, err := backend.ExerciseContext(ctx, opts.exercise)
	if err != nil {
		return err
	}

	tier := ec.CoachTier
	if tier < 1 {
		tier = 1
	}
	if opts.deeper && !ec.Solved && tier < 4 {
		tier++
		ec.CoachTier = tier
		_ = backend.RecordCoachTier(ctx, ec.Name, tier)
	}

	var checkSummary *mcpserver.CheckSummary
	if !opts.noCheck {
		checkSummary, _ = backend.RunCheck(ctx, ec.Name)
	}

	exePath, _ := os.Executable()
	out := cmd.OutOrStdout()

	runAgentTurn := func(question string, onEvent func(agent.Event), onChunk func(string)) (string, int, error) {
		if !ec.Solved {
			_ = backend.RecordCoachTier(ctx, ec.Name, tier)
			if entry, err := backend.resolveExercise(ec.Name); err == nil {
				recordExerciseTelemetry(entry.Exercise, telemetry.EventCoachUsed, nil, question, tier, 0)
			}
		}
		var termSnap *termemu.Snapshot
		if snap, err := backend.TerminalSnapshot(ctx, 80); err == nil && snap.Active {
			termSnap = &snap
		}
		sysPrompt := agent.BuildSocraticSystemPrompt(ec, tier)
		userPrompt := agent.BuildCoachUserPrompt(ec, checkSummary, termSnap, question)
		req := agent.RunRequest{
			Backend:       resolvedBackend.ID,
			Model:         modelPref,
			CustomCommand: cfg.Agent.CustomCommand,
			GymctlBin:     exePath,
			TasksDir:      tasksDir,
			SystemPrompt:  sysPrompt,
			UserPrompt:    userPrompt,
			OnChunk:       onChunk,
			OnEvent:       onEvent,
		}
		// CLI backends that cannot emit structured events stream via OnChunk;
		// synthesize message events so the TUI deck still streams live.
		if resolvedBackend.Kind == "cli" && onEvent != nil && onChunk == nil {
			req.OnChunk = func(chunk string) {
				onEvent(agent.Event{Kind: agent.EventMessage, Text: chunk})
			}
		}
		reply, err := agent.Run(ctx, req)
		return reply, tier, err
	}

	askOnce := func(question string) error {
		modeLabel := fmt.Sprintf("Socratic L%d", tier)
		if ec.Solved {
			modeLabel = "Post-Solve Debrief"
		}
		ColorDim.Fprintf(out, "[%s · %s · %s]\n", ec.Name, modeLabel, resolvedBackend.ID)
		_, _, err := runAgentTurn(question, nil, func(chunk string) { fmt.Fprint(out, chunk) })
		fmt.Fprintln(out)
		return err
	}

	escalateTier := func() int {
		if !ec.Solved && tier < 4 {
			tier++
			ec.CoachTier = tier
			_ = backend.RecordCoachTier(ctx, ec.Name, tier)
		}
		return tier
	}
	resetTier := func() int {
		tier = 1
		ec.CoachTier = 1
		if st, err := questions.LoadTutorState(gymDir); err == nil {
			st.CoachTiers[ec.Name] = 1
			_ = questions.SaveTutorState(gymDir, st)
		}
		return tier
	}
	checkNow := func() (int, int, error) {
		sum, err := backend.RunCheck(ctx, ec.Name)
		if err != nil {
			return 0, 0, err
		}
		checkSummary = sum
		return sum.PassedCount, sum.TotalCount, nil
	}

	// Single-turn mode when a question (or --deeper) is provided on the command line.
	if len(args) > 0 || opts.deeper {
		q := strings.TrimSpace(strings.Join(args, " "))
		if q == "" {
			if ec.Solved {
				q = "Give me a concise post-solve debrief: fastest exam-day workflow for this drill and one sharp counterfactual twist."
			} else {
				q = "I'm stuck on this drill. Guide me from where my checks currently stand without spoiling the answer."
			}
		}
		return askOnce(q)
	}

	// Interactive TUI deck (default on a real terminal) or plain REPL.
	useTUI := opts.tui || (!opts.plain && term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd())))
	if useTUI {
		return runCoachTUI(cmd, ec, resolvedBackend, tier, runAgentTurn, escalateTier, resetTier, checkNow)
	}

	ColorHeader.Fprintf(out, "Coach — %s (%s)\n", ec.Title, ec.Name)
	if ec.Solved {
		ColorSuccess.Fprintln(out, "Mode: Post-Solve Debrief (exercise already passed)")
	} else {
		ColorDim.Fprintf(out, "Mode: Socratic L%d · /deeper escalates · /check runs checks · /quit exits\n", tier)
	}
	fmt.Fprintln(out)

	reader := bufio.NewReader(cmd.InOrStdin())
	for {
		fmt.Fprint(out, "you> ")
		line, readErr := reader.ReadString('\n')
		input := strings.TrimSpace(line)
		if input == "" {
			if readErr != nil {
				return nil
			}
			continue
		}
		switch strings.ToLower(input) {
		case "/quit", "/exit", "quit", "exit":
			return nil
		case "/deeper", "/d":
			before := tier
			got := escalateTier()
			if got != before {
				ColorInfo.Fprintf(out, "Escalated to Socratic L%d.\n", got)
			} else {
				ColorDim.Fprintln(out, "Already at maximum coaching tier (L4).")
			}
			continue
		case "/reset":
			resetTier()
			ColorInfo.Fprintln(out, "Reset coaching tier to L1.")
			continue
		case "/check":
			if passed, total, err := checkNow(); err == nil {
				fmt.Fprintf(out, "Checks: %d/%d passing\n", passed, total)
				if checkSummary != nil {
					for _, c := range checkSummary.Checks {
						fmt.Fprintln(out, FormatCheckResult(c.Name, c.Passed, c.Message))
					}
				}
			}
			continue
		}

		fmt.Fprintln(out)
		if err := askOnce(input); err != nil {
			ColorError.Fprintf(out, "coach error: %v\n", err)
		}
		fmt.Fprintln(out)

		if readErr != nil {
			return nil
		}
	}
}

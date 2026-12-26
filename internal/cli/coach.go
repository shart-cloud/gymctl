package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"gymctl/internal/agent"
	"gymctl/internal/config"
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
	profile  string
	as       string
	evidence bool
	// privateShell keeps the embedded shell's screen out of coach questions.
	privateShell bool
	// printPrompt prints the assembled prompts instead of asking a model.
	printPrompt bool
}

// Non-interactive tasks share the selected provider but keep their own prompts.
func preferredCoach(backend, model string) (config.Coach, error) {
	dir, err := resolveGymDir()
	if err != nil {
		return config.Coach{}, err
	}
	r, err := config.Resolve(dir, config.Selection{})
	if err != nil {
		return config.Coach{}, err
	}
	if strings.TrimSpace(backend) != "" {
		r.Coach.Backend = backend
	}
	if strings.TrimSpace(model) != "" {
		r.Coach.Model = model
	}
	return r.Coach, nil
}

func newCoachCmd() *cobra.Command {
	opts := &coachOptions{}

	cmd := &cobra.Command{
		Use:     "coach [question...]",
		Aliases: []string{"tutor", "ask"},
		Short:   "Socratic coaching and post-solve debrief for the active drill",
		Long: `Ask a Socratic coach about your active exercise without spoiling answers.

With no active exercise, interactive coaching lets you choose one for this session.

Examples:
  gymctl coach -e jerry-broken-layers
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
	cmd.Flags().StringVar(&opts.profile, "profile", "", "Use this practice profile for one run")
	cmd.Flags().StringVar(&opts.as, "as", "", "Use this named coach definition for one run (see `gymctl agent list`)")
	cmd.Flags().BoolVar(&opts.evidence, "evidence", false, "Share remembered patterns, focus field and practice counts on this exercise with the coach")

	cmd.Flags().BoolVar(&opts.privateShell, "private-shell", false, "Keep the embedded shell's output local: no terminal snapshot in questions or for gym_terminal_snapshot")
	cmd.Flags().BoolVar(&opts.printPrompt, "print-prompt", false, "Print the system and user prompts for the question instead of asking a model")
	_ = cmd.Flags().MarkHidden("print-prompt")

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
			if cfg.Coach != "" {
				ColorDim.Fprintf(cmd.OutOrStdout(), "Coach definition %q is selected; its backend, if set, takes precedence.\n", cfg.Coach)
			}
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
			effective, err := config.Resolve(gymDir, config.Selection{})
			if err != nil {
				return err
			}
			coach := effective.Coach
			detected := agent.DetectBackends()
			resolved, resErr := agent.ResolveBackend(coach.Backend, coach.CustomCommand)

			out := cmd.OutOrStdout()
			ColorHeader.Fprintln(out, "Coach Configuration")
			if coach.Name != "" {
				fmt.Fprintf(out, "  Coach definition:   %s (from %s)\n", coach.Name, coach.Source)
			}
			fmt.Fprintf(out, "  Configured backend: %s\n", coach.Backend)
			if coach.Model != "" {
				fmt.Fprintf(out, "  Configured model:   %s\n", coach.Model)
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
			ColorDim.Fprintln(out, "Named coaches:  gymctl agent list")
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
	interactive := term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
	exerciseName := strings.TrimSpace(opts.exercise)
	if exerciseName == "" {
		if current, err := loadCurrentExercise(); err == nil {
			exerciseName = current
		} else if interactive && len(args) == 0 && !opts.deeper && !isJSONOutput() {
			entries, err := loadCatalogEntries()
			if err != nil {
				return err
			}
			entries = filterScaffoldEntries(entries, false)
			if opts.plain {
				var names []string
				for _, entry := range entries {
					names = append(names, entry.Exercise.Metadata.Name)
				}
				exerciseName, err = choosePlainCoachExercise(cmd.InOrStdin(), cmd.OutOrStdout(), names)
			} else {
				exerciseName, err = pickCoachExercise(ctx, entries)
			}
			if err != nil || exerciseName == "" {
				return err
			}
		} else {
			return fmt.Errorf("no active exercise set (use `gymctl coach -e <name>` or `gymctl start <name>`)")
		}
	}
	// Precedence: --agent/--model > --as > profile's coach > selected coach > legacy agent block.
	// An unfinished practice session pins its profile and learner file for its current item.
	sel := config.Selection{Profile: strings.TrimSpace(opts.profile), Agent: strings.TrimSpace(opts.as)}
	if err := pinPracticeSelection(cmd, gymDir, exerciseName, &sel); err != nil {
		return err
	}
	coaches := newCoachResolver(gymDir, sel, opts.backend, opts.model)
	// The first read must succeed; later bad edits fall back to it.
	start, err := coaches.ForTurn()
	if err != nil {
		return err
	}

	backend := liveMCPBackend{}
	ec, err := backend.ExerciseContext(ctx, exerciseName)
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

	useTUI := len(args) == 0 && !opts.deeper && !opts.printPrompt && (opts.tui || (!opts.plain && interactive))
	var packet coachPacket
	if useTUI {
		if entry, err := backend.resolveExercise(ec.Name); err == nil {
			if dir, err := resolveWorkDir(ec.Name); err == nil {
				packet = loadCoachPacket(entry, dir)
			}
		}
	}

	var checkSummary *mcpserver.CheckSummary
	if !opts.noCheck && !useTUI {
		checkSummary, _ = backend.RunCheck(ctx, ec.Name)
	}

	exePath, _ := os.Executable()
	out := cmd.OutOrStdout()
	// The coach deck fills this in once it knows what became of its shell's
	// snapshot bridge. Without a deck there is no shell of the coach's own.
	share := newCoachShare(shareNone)

	// runAgentTurn re-reads coach settings, checks the strict exam lock and
	// runs one question. onSettings reports warnings, recovery and switches.
	runAgentTurn := func(question string, packet coachPacket, onSettings func(coachResolution), onEvent func(agent.Event), onChunk func(string)) (string, int, error) {
		res, err := coaches.ForTurn()
		if err != nil {
			return "", tier, err
		}
		if onSettings != nil {
			onSettings(res)
		}
		entry, entryErr := backend.resolveExercise(ec.Name)
		if !ec.Solved && !opts.printPrompt {
			_ = backend.RecordCoachTier(ctx, ec.Name, tier)
			if entryErr == nil {
				recordExerciseTelemetry(entry.Exercise, telemetry.EventCoachUsed, nil, question, tier, 0)
			}
		}
		// The embedded shell is shared with the coach unless the learner
		// asked for a private one.
		var termSnap *termemu.Snapshot
		if !opts.privateShell {
			if snap, err := backend.TerminalSnapshot(ctx, 80); err == nil {
				// The prompt below describes what this very read found.
				share.observe(snap)
				if share.readable(snap) {
					termSnap = &snap
				}
			}
		}
		// The TUI prepares the workspace after launch. Check the current
		// artifacts only when the learner actually asks for help.
		current := ec
		summary := checkSummary
		if useTUI {
			if fresh, err := backend.ExerciseContext(ctx, ec.Name); err == nil {
				fresh.CoachTier = tier
				current = fresh
			}
			if !opts.noCheck {
				summary, _ = backend.RunCheck(ctx, ec.Name)
			}
		}
		turn := coachTurn{
			context:      current,
			tier:         tier,
			instructions: res.Coach.Instructions,
			packet:       packet,
			checks:       summary,
			terminal:     termSnap,
			share:        share.state(),
			question:     question,
		}
		var learnerFile string
		var learnerTools bool
		if entryErr == nil {
			turn.knowledge = coachKnowledge(ctx, entry)
			learnerFile, learnerTools = coachLearnerFile(entry.Exercise)
			turn.knowledge.LearnerTools = learnerTools
		}
		sysPrompt, userPrompt := buildCoachPrompts(turn)
		if opts.evidence {
			if ev, err := loadCoachEvidence(ctx, ec.Name); err == nil {
				userPrompt = agent.WithAttemptEvidence(userPrompt, ev)
			}
		}
		req := agent.RunRequest{
			Backend:       res.Backend.ID,
			Model:         res.Coach.Model,
			CustomCommand: res.Coach.CustomCommand,
			GymctlBin:     exePath,
			TasksDir:      tasksDir,
			Learner:       learnerTools,
			ProgressFile:  learnerFile,
			SystemPrompt:  sysPrompt,
			UserPrompt:    userPrompt,
			OnChunk:       onChunk,
			OnEvent:       onEvent,
		}
		if opts.printPrompt {
			fmt.Fprintf(out, "=== MCP SERVER ===\ngymctl %s\n\n=== SYSTEM PROMPT ===\n%s\n\n=== USER PROMPT ===\n%s", strings.Join(req.MCPArgs(), " "), sysPrompt, userPrompt)
			return "", tier, nil
		}
		// CLI backends that cannot emit structured events stream via OnChunk;
		// synthesize message events so the TUI deck still streams live.
		if res.Backend.Kind == "cli" && onEvent != nil && onChunk == nil {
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
		onSettings := func(res coachResolution) {
			printCoachResolution(out, res)
			ColorDim.Fprintf(out, "[%s · %s · %s]\n", ec.Name, modeLabel, res.Label())
		}
		_, _, err := runAgentTurn(question, packet, onSettings, nil, func(chunk string) { fmt.Fprint(out, chunk) })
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
		_ = questions.UpdateTutorState(gymDir, func(st *questions.TutorStateFile) error {
			st.CoachTiers[ec.Name] = 1
			return nil
		})
		return tier
	}
	started := time.Now()
	checkNow := func() (int, int, error) {
		if useTUI {
			entry, err := backend.resolveExercise(ec.Name)
			if err != nil {
				return 0, 0, err
			}
			// A strict exam that began after the deck opened shows no
			// verdict here either.
			if err := strictExamVerdictGate(ec.Name); err != nil {
				return 0, 0, err
			}
			report, err := evaluateExercise(ctx, entry.Exercise, entry.Dir)
			if err != nil {
				return 0, 0, err
			}
			_, err = finishCheck(entry.Exercise, report, int64(time.Since(started).Seconds()), nil)
			return report.PassedCount, len(report.Results), err
		}
		sum, err := backend.RunCheck(ctx, ec.Name)
		if err != nil {
			return 0, 0, err
		}
		checkSummary = sum
		return sum.PassedCount, sum.TotalCount, nil
	}

	// Single-turn mode when a question (or --deeper) is provided on the command line.
	if len(args) > 0 || opts.deeper || opts.printPrompt {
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
	if useTUI {
		return runCoachTUI(cmd, ec, packet, start.Label(), tier, !opts.privateShell, share, runAgentTurn, escalateTier, resetTier, checkNow)
	}

	ColorHeader.Fprintf(out, "Coach — %s (%s)\n", ec.Title, ec.Name)
	ColorDim.Fprintf(out, "Coach: %s · settings reload before each question\n", start.Label())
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

func choosePlainCoachExercise(in io.Reader, out io.Writer, names []string) (string, error) {
	if len(names) == 0 {
		return "", fmt.Errorf("no exercises available for coaching")
	}
	fmt.Fprintln(out, "No active exercise. Choose one for this coach session only.")
	scanner := bufio.NewScanner(in)
	matches := names
	for {
		shown := matches[:min(10, len(matches))]
		for i, name := range shown {
			fmt.Fprintf(out, "  %2d  %s\n", i+1, name)
		}
		if len(matches) > len(shown) {
			fmt.Fprintf(out, "  … %d more\n", len(matches)-len(shown))
		}
		fmt.Fprint(out, "Number or search text (Enter to quit)> ")
		if !scanner.Scan() {
			return "", scanner.Err()
		}
		query := strings.ToLower(strings.TrimSpace(scanner.Text()))
		if query == "" {
			return "", nil
		}
		if n, err := strconv.Atoi(query); err == nil && n >= 1 && n <= len(shown) {
			return shown[n-1], nil
		}
		matches = nil
		for _, name := range names {
			if strings.EqualFold(name, query) {
				return name, nil
			}
			if strings.Contains(strings.ToLower(name), query) {
				matches = append(matches, name)
			}
		}
		if len(matches) == 0 {
			fmt.Fprintln(out, "No matches. Try another search.")
		}
	}
}

package cli

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"gymctl/internal/agent"
	"gymctl/internal/config"
	"gymctl/internal/questions"
	"gymctl/internal/scenario"
	"gymctl/internal/telemetry"
	"gymctl/internal/ttyfx"
)

type quizOptions struct {
	count   int
	mode    string
	seed    int64
	backend string
	model   string
	noAI    bool
}

var verdictScoreRe = regexp.MustCompile(`(?i)VERDICT:\s*(PASS|NEEDS\s+WORK)\s*\((\d+)\s*/\s*100\)`)

func newQuizCmd() *cobra.Command {
	opts := &quizOptions{}

	cmd := &cobra.Command{
		Use:     "quiz [track-or-exercise]",
		Aliases: []string{"viva"},
		Short:   "Run a stochastic MCQ, viva, and counterfactual quiz session",
		Long: `Launch a stochastic Question Engine round anchored to your active exercise
or across a track/exam.

Examples:
  gymctl quiz                       # post-solve viva & twists for current exercise
  gymctl quiz gx-ia --count 3       # 3 stochastic GX-IA questions (mixed)
  gymctl quiz gx-ia --mode mcq      # instant deterministic MCQ sprint
  gymctl quiz gx-ia --mode viva     # oral/counterfactual probes graded by coach`,
		Args: cobra.RangeArgs(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runQuiz(cmd, args, opts)
		},
	}

	cmd.Flags().IntVarP(&opts.count, "count", "n", 3, "Number of questions in this round")
	cmd.Flags().StringVarP(&opts.mode, "mode", "m", "mixed", "Question mode: mixed|mcq|viva|counterfactual|short_answer")
	cmd.Flags().Int64Var(&opts.seed, "seed", 0, "Seed for reproducible question selection")
	cmd.Flags().StringVar(&opts.backend, "agent", "", "Override AI grading backend for viva/counterfactual questions")
	cmd.Flags().StringVar(&opts.model, "model", "", "Override model for AI grading")
	cmd.Flags().BoolVar(&opts.noAI, "no-ai", false, "Self-check mode (reveal rubric instead of calling an AI grader)")

	return cmd
}

func runQuiz(cmd *cobra.Command, args []string, opts *quizOptions) error {
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}

	selOpts := questions.SelectOptions{
		Mode:  opts.mode,
		Count: opts.count,
		Seed:  opts.seed,
	}

	if len(args) == 1 {
		target := strings.TrimSpace(args[0])
		if entries, err := loadCatalogEntries(); err == nil {
			if entry, found := scenario.FindByName(entries, target); found {
				selOpts.Exercise = entry.Exercise.Metadata.Name
				selOpts.Track = entry.Exercise.Metadata.Track
			} else {
				selOpts.Track = target
			}
		} else {
			selOpts.Track = target
		}
	} else if cur, err := loadCurrentExercise(); err == nil {
		selOpts.Exercise = cur
		if entries, err := loadCatalogEntries(); err == nil {
			if entry, found := scenario.FindByName(entries, cur); found {
				selOpts.Track = entry.Exercise.Metadata.Track
			}
		}
	}

	backend := liveMCPBackend{}
	selected, err := backend.SelectQuestions(ctx, selOpts)
	if err != nil {
		return err
	}

	gymDir, _ := resolveGymDir()
	cfg, _ := config.Load(gymDir)
	backendPref := "auto"
	modelPref := ""
	var customCmd []string
	if cfg != nil {
		backendPref = cfg.Agent.Backend
		modelPref = cfg.Agent.Model
		customCmd = cfg.Agent.CustomCommand
	}
	if strings.TrimSpace(opts.backend) != "" {
		backendPref = opts.backend
	}
	if strings.TrimSpace(opts.model) != "" {
		modelPref = opts.model
	}

	var resolvedAgent *agent.BackendInfo
	if !opts.noAI {
		if b, err := agent.ResolveBackend(backendPref, customCmd); err == nil {
			resolvedAgent = &b
		}
	}

	out := cmd.OutOrStdout()
	reader := bufio.NewReader(cmd.InOrStdin())
	exePath, _ := os.Executable()

	ColorHeader.Fprintf(out, "Quiz Session (%d question(s) · mode=%s)\n", len(selected), opts.mode)
	if resolvedAgent != nil {
		ColorDim.Fprintf(out, "Viva grader: %s (%s)\n", resolvedAgent.ID, resolvedAgent.Kind)
	} else {
		ColorDim.Fprintln(out, "Viva grader: self-check rubric mode")
	}
	fmt.Fprintln(out)

	passedTotal := 0
	for i, q := range selected {
		headerMeta := string(q.Type)
		if q.Objective != "" {
			headerMeta += " · obj " + q.Objective
		}
		if q.Exercise != "" {
			headerMeta += " · " + q.Exercise
		}
		ColorBold.Fprintf(out, "Q%d/%d [%s]\n", i+1, len(selected), headerMeta)
		fmt.Fprintln(out, strings.TrimSpace(q.Prompt))
		fmt.Fprintln(out)

		if len(q.Choices) > 0 {
			for _, ch := range q.Choices {
				fmt.Fprintf(out, "  %s) %s\n", strings.ToUpper(ch.Key), ch.Text)
			}
			fmt.Fprintln(out)
		}

		fmt.Fprint(out, "answer> ")
		line, readErr := reader.ReadString('\n')
		ans := strings.TrimSpace(line)
		if strings.EqualFold(ans, "/quit") || strings.EqualFold(ans, "quit") {
			fmt.Fprintln(out, "\nQuiz ended early.")
			break
		}

		var passed bool
		var score int
		var feedback string
		var fxLabel, fxDetail string
		fxFlashed := false

		switch q.Type {
		case questions.TypeMCQ, questions.TypeShortAnswer:
			var detail string
			passed, detail = questions.GradeDeterministic(q, ans)
			if passed {
				score = 100
				fxLabel = "CORRECT"
			} else {
				score = 0
				fxLabel = "NOT QUITE"
				fxDetail = detail
			}
			if ttyfx.Enabled(out) {
				ttyfx.FlashLine(out, passed, fxLabel, fxDetail)
				fxFlashed = true
			} else if passed {
				ColorSuccess.Fprintln(out, "✓ Correct")
			} else {
				ColorError.Fprintf(out, "✗ Incorrect (%s)\n", detail)
			}
			if q.Explanation != "" {
				ColorDim.Fprintf(out, "  %s\n", strings.TrimSpace(q.Explanation))
			}
			feedback = detail

		default:
			if ans == "" {
				ColorWarning.Fprintln(out, "◌ Skipped.")
				fxLabel, fxDetail = "SKIPPED", "no answer submitted"
			} else if resolvedAgent != nil {
				sysPrompt, userPrompt := agent.BuildVivaGradePrompts(q, ans)
				fmt.Fprintln(out)
				reply, runErr := agent.Run(ctx, agent.RunRequest{
					Backend:       resolvedAgent.ID,
					Model:         modelPref,
					CustomCommand: customCmd,
					GymctlBin:     exePath,
					TasksDir:      tasksDir,
					SystemPrompt:  sysPrompt,
					UserPrompt:    userPrompt,
					OnChunk: func(chunk string) {
						fmt.Fprint(out, chunk)
					},
				})
				fmt.Fprintln(out)
				if runErr != nil {
					ColorWarning.Fprintf(out, "Grader unavailable (%v); showing rubric instead:\n", runErr)
					printRubric(out, q)
				} else {
					passed, score = parseVivaVerdict(reply)
					feedback = firstLine(reply)
				}
			} else {
				printRubric(out, q)
				fmt.Fprint(out, "Did your answer hit the rubric? [y/N]: ")
				selfLine, _ := reader.ReadString('\n')
				if strings.HasPrefix(strings.ToLower(strings.TrimSpace(selfLine)), "y") {
					passed = true
					score = 100
				}
			}
			if passed {
				fxLabel = "VIVA PASS"
				fxDetail = fmt.Sprintf("%d/100", score)
			} else {
				fxLabel = "VIVA NEEDS WORK"
				fxDetail = "review the rubric and try again"
			}
		}

		if passed {
			passedTotal++
		}
		_ = backend.RecordQuizResult(ctx, questions.QuizAttemptRecord{
			QuestionID: q.ID,
			Type:       q.Type,
			Track:      q.Track,
			Objective:  q.Objective,
			Exercise:   q.Exercise,
			Passed:     passed,
			Score:      score,
			Feedback:   feedback,
		})
		evKind := telemetry.EventQuizFail
		if passed {
			evKind = telemetry.EventQuizPass
		}
		recordTelemetryEvent(telemetry.Event{
			Kind:      evKind,
			Exercise:  q.Exercise,
			Track:     q.Track,
			Objective: q.Objective,
			Tags:      q.Tags,
			Note:      q.ID,
		})
		if ttyfx.Enabled(out) {
			if !fxFlashed {
				ttyfx.FlashLine(out, passed, fxLabel, fxDetail)
			}
			ttyfx.EmitHook(out, passed, "gymctl quiz", fmt.Sprintf("%s · %s", fxLabel, q.ID))
		}
		fmt.Fprintln(out)

		if readErr != nil {
			break
		}
	}

	ColorHeader.Fprintf(out, "Session complete: %d/%d passed\n", passedTotal, len(selected))
	return nil
}

func printRubric(out interface{ Write([]byte) (int, error) }, q questions.Question) {
	if len(q.Rubric) > 0 {
		ColorInfo.Fprintln(out, "Rubric:")
		for _, item := range q.Rubric {
			fmt.Fprintf(out, "  • %s\n", item)
		}
	}
	if q.Explanation != "" {
		ColorDim.Fprintf(out, "Note: %s\n", strings.TrimSpace(q.Explanation))
	}
}

func parseVivaVerdict(reply string) (passed bool, score int) {
	m := verdictScoreRe.FindStringSubmatch(reply)
	if len(m) == 3 {
		verdict := strings.ToUpper(strings.TrimSpace(m[1]))
		if n, err := strconv.Atoi(m[2]); err == nil {
			score = n
		}
		return verdict == "PASS" || score >= 70, score
	}
	upper := strings.ToUpper(reply)
	if strings.Contains(upper, "VERDICT: PASS") {
		return true, 85
	}
	return false, 0
}

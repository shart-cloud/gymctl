package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"gymctl/internal/agent"
	"gymctl/internal/config"
	"gymctl/internal/questions"
	"gymctl/internal/scenario"
	"gymctl/internal/ttyfx"
)

type quizOptions struct {
	count      int
	mode       string
	objective  string
	skill      string
	difficulty string
	seed       int64
	backend    string
	model      string
	noAI       bool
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
  gymctl quiz gx-ia --mode viva     # oral/counterfactual probes graded by coach
  gymctl quiz gx-ia --objective 7   # only domain 7 questions
  gymctl quiz gx-ia --json < answers.txt   # one answer per line, JSON report

Multiple-choice options are shuffled per round (reproducible with --seed).
With --json nothing is prompted: answers are read one per line from stdin and
a JSON report is printed. Unanswered questions are listed without answers.`,
		Args: cobra.RangeArgs(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runQuiz(cmd, args, opts)
		},
	}

	cmd.Flags().IntVarP(&opts.count, "count", "n", 3, "Number of questions in this round")
	cmd.Flags().StringVarP(&opts.mode, "mode", "m", "mixed", "Question mode: mixed|mcq|viva|counterfactual|short_answer")
	cmd.Flags().Int64Var(&opts.seed, "seed", 0, "Seed for reproducible question selection and choice order")
	cmd.Flags().StringVar(&opts.objective, "objective", "", "Only questions on this objective (7.2) or domain (7)")
	cmd.Flags().StringVar(&opts.skill, "skill", "", "Only questions on this skill or tag")
	cmd.Flags().StringVar(&opts.difficulty, "difficulty", "", "Only questions of this difficulty")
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
	if err := strictExamLock("quizzes are"); err != nil {
		return err
	}

	selOpts := questions.SelectOptions{
		Mode:       opts.mode,
		Count:      opts.count,
		Seed:       opts.seed,
		Objective:  opts.objective,
		Skill:      opts.skill,
		Difficulty: opts.difficulty,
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
	selection, err := backend.SelectQuestions(ctx, selOpts)
	if err != nil {
		return err
	}
	selected := selection.Questions
	jsonMode := outputFormat == "json"
	if len(selected) == 0 {
		if jsonMode {
			return writeQuizReport(cmd.OutOrStdout(), quizReport{
				Mode:      opts.mode,
				Questions: []quizReportQuestion{},
				Reason:    selection.Reason,
				Available: &selection.Available,
			})
		}
		return fmt.Errorf("%s", selection.Reason)
	}

	var coach config.Coach
	var resolvedAgent *agent.BackendInfo
	if !opts.noAI {
		coach, err = preferredCoach(opts.backend, opts.model)
		if err != nil {
			ColorWarning.Fprintf(cmd.ErrOrStderr(), "Coach settings: %v; using self-check mode.\n", err)
		} else if b, err := agent.ResolveBackend(coach.Backend, coach.CustomCommand); err == nil {
			resolvedAgent = &b
		}
	}

	out := cmd.OutOrStdout()
	if jsonMode {
		// Only the JSON report goes to stdout; answers are read without prompts.
		out = io.Discard
	}
	report := quizReport{Mode: opts.mode, Seed: selection.Seed, Total: len(selected)}
	reader := bufio.NewReader(cmd.InOrStdin())
	exePath, _ := os.Executable()

	ColorHeader.Fprintf(out, "Quiz Session (%d question(s) · mode=%s)\n", len(selected), opts.mode)
	if resolvedAgent != nil {
		ColorDim.Fprintf(out, "Viva grader: %s (%s)\n", resolvedAgent.ID, resolvedAgent.Kind)
	} else {
		ColorDim.Fprintln(out, "Viva grader: self-check rubric mode")
	}
	fmt.Fprintln(out)

	passedTotal, answeredTotal := 0, 0
	for i, q := range selected {
		report.Questions = append(report.Questions, quizReportQuestion{
			ID:         q.ID,
			Type:       q.Type,
			Objective:  q.Objective,
			Exercise:   q.Exercise,
			Difficulty: q.Difficulty,
			Prompt:     strings.TrimSpace(q.Prompt),
			Choices:    q.Choices,
		})
		entry := &report.Questions[i]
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
		if readErr != nil && ans == "" {
			// Input ended before this question was answered: it is not an attempt.
			fmt.Fprintln(out, "\nInput ended; the remaining questions were not answered.")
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
			} else if jsonMode && resolvedAgent == nil {
				// No grader and no prompt to self-check against: report the
				// rubric and leave the answer ungraded and unrecorded.
				entry.Answered, entry.Answer, entry.Rubric = true, ans, q.Rubric
				entry.Explanation = strings.TrimSpace(q.Explanation)
				answeredTotal++
				if readErr != nil {
					break
				}
				continue
			} else if resolvedAgent != nil {
				sysPrompt, userPrompt := agent.BuildVivaGradePrompts(q, ans)
				fmt.Fprintln(out)
				reply, runErr := agent.Run(ctx, agent.RunRequest{
					Backend:       resolvedAgent.ID,
					Model:         coach.Model,
					CustomCommand: coach.CustomCommand,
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
			switch {
			case ans == "":
				// keep the SKIPPED label set above
			case passed:
				fxLabel = "VIVA PASS"
				fxDetail = fmt.Sprintf("%d/100", score)
			default:
				fxLabel = "VIVA NEEDS WORK"
				fxDetail = "review the rubric and try again"
			}
		}

		answeredTotal++
		if passed {
			passedTotal++
		}
		graded := passed
		entry.Answered, entry.Answer, entry.Passed, entry.Score = true, ans, &graded, score
		entry.Explanation = strings.TrimSpace(q.Explanation)
		if q.Deterministic() {
			entry.CorrectAnswer = q.CorrectAnswer()
		} else {
			entry.Rubric, entry.Feedback = q.Rubric, feedback
		}
		// RecordQuizResult saves tutor state and emits the quiz telemetry event.
		_ = backend.RecordQuizResult(ctx, questions.QuizAttemptRecord{
			QuestionID: q.ID,
			Type:       q.Type,
			Track:      q.Track,
			Objective:  q.Objective,
			Skill:      q.Skill,
			Tags:       q.Tags,
			Exercise:   q.Exercise,
			Passed:     passed,
			Score:      score,
			Feedback:   feedback,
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

	if jsonMode {
		report.Answered, report.Passed = answeredTotal, passedTotal
		return writeQuizReport(cmd.OutOrStdout(), report)
	}
	ColorHeader.Fprintf(out, "Session complete: %d/%d passed", passedTotal, answeredTotal)
	if unanswered := len(selected) - answeredTotal; unanswered > 0 {
		ColorHeader.Fprintf(out, " (%d of %d not answered)", unanswered, len(selected))
	}
	fmt.Fprintln(out)
	return nil
}

// quizReport is the `gymctl quiz --json` document.
type quizReport struct {
	Mode      string                  `json:"mode"`
	Seed      int64                   `json:"seed,omitempty"`
	Total     int                     `json:"total"`
	Answered  int                     `json:"answered"`
	Passed    int                     `json:"passed"`
	Reason    string                  `json:"reason,omitempty"`
	Available *questions.Availability `json:"available,omitempty"`
	Questions []quizReportQuestion    `json:"questions"`
}

// quizReportQuestion carries the correct answer, explanation and rubric only
// once the question has been answered.
type quizReportQuestion struct {
	ID            string                 `json:"id"`
	Type          questions.QuestionType `json:"type"`
	Objective     string                 `json:"objective,omitempty"`
	Exercise      string                 `json:"exercise,omitempty"`
	Difficulty    string                 `json:"difficulty,omitempty"`
	Prompt        string                 `json:"prompt"`
	Choices       []questions.Choice     `json:"choices,omitempty"`
	Answered      bool                   `json:"answered"`
	Answer        string                 `json:"answer,omitempty"`
	Passed        *bool                  `json:"passed,omitempty"`
	Score         int                    `json:"score,omitempty"`
	Feedback      string                 `json:"feedback,omitempty"`
	CorrectAnswer string                 `json:"correctAnswer,omitempty"`
	Explanation   string                 `json:"explanation,omitempty"`
	Rubric        []string               `json:"rubric,omitempty"`
}

func writeQuizReport(w io.Writer, report quizReport) error {
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return fmt.Errorf("encode quiz report: %w", err)
	}
	_, err = fmt.Fprintln(w, string(data))
	return err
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

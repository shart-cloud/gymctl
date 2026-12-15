package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/spf13/cobra"

	"gymctl/internal/agent"
	"gymctl/internal/coachui"
	"gymctl/internal/cockpit"
	"gymctl/internal/config"
	internalexam "gymctl/internal/exam"
	"gymctl/internal/mcpserver"
	"gymctl/internal/progress"
	"gymctl/internal/scenario"
	"gymctl/internal/telemetry"
	"gymctl/internal/termemu"
)

type cockpitController struct {
	mu       sync.Mutex
	gymDir   string
	exercise *scenario.Exercise
	workDir  string
	session  *internalexam.Session
	term     termemu.Terminal
}

func (c *cockpitController) snapshot(maxLines int) (termemu.Snapshot, error) {
	c.mu.Lock()
	t := c.term
	c.mu.Unlock()
	if t == nil {
		return termemu.Snapshot{Active: false}, nil
	}
	return t.Snapshot(maxLines)
}

func (c *cockpitController) closeTerminal() {
	c.mu.Lock()
	t := c.term
	c.term = nil
	c.mu.Unlock()
	if t != nil {
		t.Close()
	}
}

func (c *cockpitController) current() (*scenario.Exercise, string, *internalexam.Session) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.exercise, c.workDir, c.session
}

func startCockpitTerminal(ctx context.Context, ex *scenario.Exercise, workDir string, cols, rows uint16, onEvent func(termemu.Event)) (termemu.Terminal, error) {
	if !termemu.Available() {
		return nil, nil
	}
	if cols < 20 {
		cols = 80
	}
	if rows < 6 {
		rows = 24
	}
	envMap, _, _ := collectExerciseEnv(ctx, ex)
	envMap["GYMCTL_COCKPIT"] = "1"
	envSlice := make([]string, 0, len(envMap)+1)
	for k, v := range envMap {
		envSlice = append(envSlice, k+"="+v)
	}
	return termemu.Start(termemu.Options{
		Cols:    cols,
		Rows:    rows,
		Env:     envSlice,
		Dir:     workDir,
		OnEvent: onEvent,
	})
}

func resolveAnswerPath(ex *scenario.Exercise, workDir string) string {
	ansFile := "answer.txt"
	if ex != nil && ex.Spec.Answers != nil && strings.TrimSpace(ex.Spec.Answers.File) != "" {
		ansFile = ex.Spec.Answers.File
	}
	if filepath.IsAbs(ansFile) {
		return ansFile
	}
	return filepath.Join(workDir, ansFile)
}

func computeCockpitTargetSec(ex *scenario.Exercise, sess *internalexam.Session) int64 {
	if sess != nil && sess.Status == internalexam.StatusActive && sess.DurationMinutes > 0 && len(sess.Questions) > 0 {
		return int64(sess.DurationMinutes*60) / int64(len(sess.Questions))
	}
	if ex != nil {
		return int64(estimatedMinutes(ex.Spec.EstimatedTime)) * 60
	}
	return 0
}

func newCockpitCmd() *cobra.Command {
	var seed int64
	var sel config.Selection
	var evidence bool
	cmd := &cobra.Command{
		Use:   "cockpit [exercise-name]",
		Short: "Launch the split-pane CyberLive cockpit (embedded libghostty-vt terminal + brief/answers/checks/coach/exam)",
		Args:  cobra.RangeArgs(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}

			gymDir, err := resolveGymDir()
			if err != nil {
				return err
			}

			var activeExam *internalexam.Session
			strictLocked := false
			if s, err := internalexam.LoadActiveSession(gymDir); err == nil && s != nil {
				activeExam = s
				strictLocked = strings.EqualFold(s.Mode, internalexam.ModeStrict)
			}

			name := ""
			if len(args) == 1 {
				name = args[0]
			} else if activeExam != nil && activeExam.CurrentIndex >= 0 && activeExam.CurrentIndex < len(activeExam.Questions) {
				name = activeExam.Questions[activeExam.CurrentIndex].Exercise
			} else {
				current, err := loadCurrentExercise()
				if err != nil {
					return WrapErrorWithHint(
						fmt.Errorf("no active exercise set"),
						"Start an exercise or pass a name to cockpit",
						"gymctl cockpit <exercise-name>",
					)
				}
				name = current
			}

			entries, err := loadCatalogEntries()
			if err != nil {
				return err
			}
			entry, found := scenario.FindByName(entries, name)
			if !found {
				return fmt.Errorf("exercise not found: %s", name)
			}
			ex := entry.Exercise

			// Validate explicit selections before preparing a workspace or starting
			// a terminal. A practice session pins its profile for its current item.
			if err := pinPracticeSelection(cmd, gymDir, ex.Metadata.Name, &sel); err != nil {
				return err
			}
			explicit := sel.Profile != "" || sel.Agent != ""
			coaches := newCoachResolver(gymDir, sel, "", "")
			if _, err := coaches.Settings(); err != nil {
				if explicit && isCoachSettingsError(err) {
					return err
				}
				ColorWarning.Fprintf(cmd.ErrOrStderr(), "⚠ coach: %v\n", err)
			}

			workDir, err := resolveWorkDir(ex.Metadata.Name)
			if err != nil {
				return err
			}
			if ex.Spec.Environment.Type == "local" {
				fresh := seed > 0 || !hasWorkspaceArtifacts(workDir)
				workDir, err = prepareLocalWorkspaceWithOptions(ctx, ex, entry.Dir, localWorkspaceOptions{
					Fresh: fresh,
					Seed:  seed,
				})
				if err != nil {
					return err
				}
				_ = writeCurrentExercise(ex.Metadata.Name)
				_ = rememberCurrentTasksDirs()
			} else {
				_ = os.MkdirAll(workDir, 0o755)
			}

			backend := liveMCPBackend{}
			exCtx, err := backend.ExerciseContext(ctx, ex.Metadata.Name)
			if err != nil {
				return err
			}

			var program *tea.Program
			sendVT := func(ev termemu.Event) {
				if program != nil {
					program.Send(cockpit.VTEventMsg{Event: ev})
				}
			}
			term, err := startCockpitTerminal(ctx, ex, workDir, 80, 24, sendVT)
			if err != nil {
				return fmt.Errorf("start embedded terminal: %w", err)
			}

			ctrl := &cockpitController{
				gymDir:   gymDir,
				exercise: ex,
				workDir:  workDir,
				session:  activeExam,
				term:     term,
			}
			defer ctrl.closeTerminal()

			var bridge *termemu.Bridge
			if termemu.Available() {
				bridge, _ = termemu.StartBridge(gymDir, ctrl.snapshot)
				if bridge != nil {
					defer bridge.Close()
				}
			}

			initialKV := readExistingKV(resolveAnswerPath(ex, workDir))
			exePath, _ := os.Executable()

			m := cockpit.NewModel(cockpit.Config{
				Exercise:      ex,
				Context:       exCtx,
				WorkDir:       workDir,
				ExamSession:   activeExam,
				Terminal:      term,
				InitialKV:     initialKV,
				StrictLocked:  strictLocked,
				TargetSeconds: computeCockpitTargetSec(ex, activeExam),
				SaveAnswers: func(values map[string]string) error {
					curEx, curWorkDir, _ := ctrl.current()
					if curEx == nil || curEx.Spec.Answers == nil {
						return nil
					}
					return writeKVAnswers(resolveAnswerPath(curEx, curWorkDir), curEx.Spec.Answers.Fields, values)
				},
				RunCheck: func(runCtx context.Context, elapsedSec int64) (*mcpserver.CheckSummary, error) {
					curEx, _, curSess := ctrl.current()
					if curEx == nil {
						return nil, fmt.Errorf("no active exercise")
					}
					sum, err := backend.RunCheck(runCtx, curEx.Metadata.Name)
					if err != nil || sum == nil {
						return sum, err
					}
					targetSec := computeCockpitTargetSec(curEx, curSess)
					var failed []string
					for _, c := range sum.Checks {
						if !c.Passed {
							failed = append(failed, c.Name)
						}
					}
					if sum.AllPassed {
						recordTelemetryEvent(telemetry.Event{
							Kind:            telemetry.EventCheckPass,
							Exercise:        curEx.Metadata.Name,
							Track:           curEx.Metadata.Track,
							Objective:       curEx.Metadata.GXObjective,
							Tags:            curEx.Spec.Tags,
							DurationSeconds: elapsedSec,
							TargetSeconds:   targetSec,
						})
						if progressPath, pErr := resolveProgressFile(); pErr == nil {
							if pf, lErr := progress.Load(progressPath); lErr == nil {
								st := pf.Exercises[curEx.Metadata.Name]
								coachTierUsed := 0
								if curCtx, cErr := backend.ExerciseContext(runCtx, curEx.Metadata.Name); cErr == nil && curCtx != nil {
									coachTierUsed = curCtx.CoachTier
								}
								examID := ""
								if curSess != nil {
									examID = curSess.ID
								}
								var attemptSeed int64
								if attempt, err := loadAttemptState(curEx.Metadata.Name); err == nil && attempt != nil && attempt.Generated {
									attemptSeed = attempt.Seed
								}
								progress.RecordAttempt(pf, progress.AttemptRecord{
									Seed:            attemptSeed,
									ExamSessionID:   examID,
									Exercise:        curEx.Metadata.Name,
									CompletedAt:     nowUTC().Format(time.RFC3339Nano),
									DurationSeconds: elapsedSec,
									HintsUsed:       st.HintsUsed,
									CoachTierUsed:   coachTierUsed,
									Passed:          true,
									ChecksPassed:    sum.PassedCount,
									ChecksTotal:     sum.TotalCount,
								}, targetSec)
								_ = progress.Save(progressPath, pf)
							}
						}
					} else {
						recordTelemetryEvent(telemetry.Event{
							Kind:            telemetry.EventCheckFail,
							Exercise:        curEx.Metadata.Name,
							Track:           curEx.Metadata.Track,
							Objective:       curEx.Metadata.GXObjective,
							Tags:            curEx.Spec.Tags,
							FailedChecks:    failed,
							DurationSeconds: elapsedSec,
							TargetSeconds:   targetSec,
						})
					}
					return sum, nil
				},
				AskCoach: func(askCtx context.Context, question string, snap *termemu.Snapshot, escalate bool) (string, int, error) {
					// Re-resolve per question so profile/agent edits apply live while a
					// running request keeps the coach it started with.
					res, err := coaches.ForTurn()
					if err != nil {
						return "", 0, err
					}
					if text, detail, severity := coachResolutionNotice(res); text != "" && program != nil {
						program.Send(coachui.EventMsg{Event: agent.Event{
							Kind:     agent.EventNotice,
							Severity: severity,
							Text:     text,
							Detail:   detail,
						}})
					}
					curEx, _, _ := ctrl.current()
					if curEx == nil {
						return "", 0, fmt.Errorf("no active exercise")
					}
					curCtx, err := backend.ExerciseContext(askCtx, curEx.Metadata.Name)
					if err != nil {
						return "", 0, err
					}
					tier := curCtx.CoachTier
					if tier < 1 {
						tier = 1
					}
					if escalate && tier < 4 {
						tier++
					}
					_ = backend.RecordCoachTier(askCtx, curEx.Metadata.Name, tier)
					if !curCtx.Solved {
						recordExerciseTelemetry(curEx, telemetry.EventCoachUsed, nil, question, tier, 0)
					}
					curCtx.CoachTier = tier

					sum, _ := backend.RunCheck(askCtx, curEx.Metadata.Name)
					sysPrompt := agent.WithCoachInstructions(agent.BuildSocraticSystemPrompt(curCtx, tier), res.Coach.Instructions)
					userPrompt := agent.BuildCoachUserPrompt(curCtx, sum, snap, question)
					if evidence {
						if ev, err := loadCoachEvidence(curEx.Metadata.Name); err == nil {
							userPrompt = agent.WithAttemptEvidence(userPrompt, ev)
						}
					}

					reply, err := agent.Run(askCtx, agent.RunRequest{
						Backend:       res.Backend.ID,
						Model:         res.Coach.Model,
						CustomCommand: res.Coach.CustomCommand,
						GymctlBin:     exePath,
						TasksDir:      tasksDir,
						SystemPrompt:  sysPrompt,
						UserPrompt:    userPrompt,
						OnEvent: func(ev agent.Event) {
							if program != nil {
								program.Send(coachui.EventMsg{Event: ev})
							}
						},
					})
					return reply, tier, err
				},
				SwitchExamQuestion: func(swCtx context.Context, targetIdx int, cols, rows uint16) (*cockpit.QuestionPayload, error) {
					sess, err := internalexam.LoadActiveSession(gymDir)
					if err != nil {
						return nil, fmt.Errorf("no active exam session")
					}
					nextEntry, nextWorkDir, err := activateExamQuestion(swCtx, gymDir, sess, targetIdx)
					if err != nil {
						return nil, err
					}
					nextCtx, err := backend.ExerciseContext(swCtx, nextEntry.Exercise.Metadata.Name)
					if err != nil {
						return nil, err
					}
					nextTerm, err := startCockpitTerminal(swCtx, nextEntry.Exercise, nextWorkDir, cols, rows, sendVT)
					if err != nil {
						return nil, fmt.Errorf("restart embedded terminal: %w", err)
					}

					ctrl.mu.Lock()
					oldTerm := ctrl.term
					ctrl.exercise = nextEntry.Exercise
					ctrl.workDir = nextWorkDir
					ctrl.session = sess
					ctrl.term = nextTerm
					ctrl.mu.Unlock()
					if oldTerm != nil {
						oldTerm.Close()
					}

					return &cockpit.QuestionPayload{
						Exercise:      nextEntry.Exercise,
						Context:       nextCtx,
						WorkDir:       nextWorkDir,
						ExamSession:   sess,
						Terminal:      nextTerm,
						InitialKV:     readExistingKV(resolveAnswerPath(nextEntry.Exercise, nextWorkDir)),
						TargetSeconds: computeCockpitTargetSec(nextEntry.Exercise, sess),
					}, nil
				},
				ToggleExamFlag: func(targetIdx int) (*internalexam.Session, string, error) {
					sess, err := internalexam.LoadActiveSession(gymDir)
					if err != nil {
						return nil, "", fmt.Errorf("no active exam session")
					}
					if targetIdx < 0 || targetIdx >= len(sess.Questions) {
						return nil, "", fmt.Errorf("question %d out of range", targetIdx+1)
					}
					sess.Questions[targetIdx].Flagged = !sess.Questions[targetIdx].Flagged
					if err := internalexam.SaveSession(gymDir, sess); err != nil {
						return nil, "", err
					}
					ctrl.mu.Lock()
					ctrl.session = sess
					ctrl.mu.Unlock()
					state := "unflagged"
					if sess.Questions[targetIdx].Flagged {
						state = "flagged ★"
					}
					return sess, fmt.Sprintf("Q%d (%s) %s", sess.Questions[targetIdx].Index, sess.Questions[targetIdx].Exercise, state), nil
				},
				SubmitExam: func(subCtx context.Context) (*internalexam.Session, string, error) {
					sess, scorecard, reportPath, err := submitActiveExam(subCtx, gymDir)
					if err != nil {
						return nil, "", err
					}
					ctrl.mu.Lock()
					ctrl.session = sess
					ctrl.mu.Unlock()
					return sess, scorecard + fmt.Sprintf("\nSaved: %s\n", reportPath), nil
				},
			})

			program = tea.NewProgram(m)
			_, err = program.Run()
			// Accrue final active time if user quits cockpit mid-exam.
			if sess, sErr := internalexam.LoadActiveSession(gymDir); sErr == nil && sess != nil {
				sess.AccrueCurrentTime(nowUTC())
				_ = internalexam.SaveSession(gymDir, sess)
			}
			return err
		},
	}

	cmd.Flags().Int64Var(&seed, "seed", 0, "Optional seed for procedural generation before opening cockpit")
	cmd.Flags().StringVar(&sel.Profile, "profile", "", "Use this practice profile's coach for the session")
	cmd.Flags().StringVar(&sel.Agent, "as", "", "Use this named coach definition for the session")
	cmd.Flags().BoolVar(&evidence, "evidence", false, "Share derived counts from your recent attempts on the current exercise with the coach")
	return cmd
}

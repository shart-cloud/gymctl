package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/spf13/cobra"

	"gymctl/internal/agent"
	"gymctl/internal/cockpit"
	"gymctl/internal/config"
	internalexam "gymctl/internal/exam"
	"gymctl/internal/mcpserver"
	"gymctl/internal/scenario"
	"gymctl/internal/telemetry"
	"gymctl/internal/termemu"
)

func newCockpitCmd() *cobra.Command {
	var seed int64
	cmd := &cobra.Command{
		Use:   "cockpit [exercise-name]",
		Short: "Launch the split-pane CyberLive cockpit (embedded libghostty-vt terminal + brief/answers/checks/coach)",
		Args:  cobra.RangeArgs(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}

			name := ""
			if len(args) == 1 {
				name = args[0]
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

			gymDir, err := resolveGymDir()
			if err != nil {
				return err
			}

			backend := liveMCPBackend{}
			exCtx, err := backend.ExerciseContext(ctx, ex.Metadata.Name)
			if err != nil {
				return err
			}

			var activeExam *internalexam.Session
			strictLocked := false
			if s, err := internalexam.LoadActiveSession(gymDir); err == nil && s != nil {
				activeExam = s
				strictLocked = strings.EqualFold(s.Mode, internalexam.ModeStrict)
			}

			// Start embedded libghostty-vt terminal when compiled with `-tags ghostty`.
			var term termemu.Terminal
			var bridge *termemu.Bridge
			if termemu.Available() {
				envMap, _, _ := collectExerciseEnv(ctx, ex)
				envSlice := make([]string, 0, len(envMap))
				for k, v := range envMap {
					envSlice = append(envSlice, k+"="+v)
				}
				term, err = termemu.Start(termemu.Options{
					Cols: 80,
					Rows: 24,
					Env:  envSlice,
					Dir:  workDir,
				})
				if err != nil {
					return fmt.Errorf("start embedded terminal: %w", err)
				}
				defer term.Close()

				bridge, _ = termemu.StartBridge(gymDir, term.Snapshot)
				if bridge != nil {
					defer bridge.Close()
				}
			}

			ansFile := "answer.txt"
			if ex.Spec.Answers != nil && strings.TrimSpace(ex.Spec.Answers.File) != "" {
				ansFile = ex.Spec.Answers.File
			}
			ansPath := ansFile
			if !filepath.IsAbs(ansPath) {
				ansPath = filepath.Join(workDir, ansPath)
			}
			initialKV := readExistingKV(ansPath)

			cfgFile, _ := config.Load(gymDir)
			exePath, _ := os.Executable()

			m := cockpit.NewModel(cockpit.Config{
				Exercise:     ex,
				Context:      exCtx,
				WorkDir:      workDir,
				ExamSession:  activeExam,
				Terminal:     term,
				InitialKV:    initialKV,
				StrictLocked: strictLocked,
				SaveAnswers: func(values map[string]string) error {
					if ex.Spec.Answers == nil {
						return nil
					}
					return writeKVAnswers(ansPath, ex.Spec.Answers.Fields, values)
				},
				RunCheck: func(runCtx context.Context) (*mcpserver.CheckSummary, error) {
					return backend.RunCheck(runCtx, ex.Metadata.Name)
				},
				AskCoach: func(askCtx context.Context, question string, snap *termemu.Snapshot, escalate bool) (string, int, error) {
					curCtx, err := backend.ExerciseContext(askCtx, ex.Metadata.Name)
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
					_ = backend.RecordCoachTier(askCtx, ex.Metadata.Name, tier)
					if !curCtx.Solved {
						recordExerciseTelemetry(ex, telemetry.EventCoachUsed, nil, question, tier, 0)
					}
					curCtx.CoachTier = tier

					sum, _ := backend.RunCheck(askCtx, ex.Metadata.Name)
					sysPrompt := agent.BuildSocraticSystemPrompt(curCtx, tier)
					userPrompt := agent.BuildCoachUserPrompt(curCtx, sum, snap, question)

					backendPref := "auto"
					modelPref := ""
					var customCmd []string
					if cfgFile != nil {
						backendPref = cfgFile.Agent.Backend
						modelPref = cfgFile.Agent.Model
						customCmd = cfgFile.Agent.CustomCommand
					}
					reply, err := agent.Run(askCtx, agent.RunRequest{
						Backend:       backendPref,
						Model:         modelPref,
						CustomCommand: customCmd,
						GymctlBin:     exePath,
						TasksDir:      tasksDir,
						SystemPrompt:  sysPrompt,
						UserPrompt:    userPrompt,
					})
					return reply, tier, err
				},
			})

			p := tea.NewProgram(m)
			_, err = p.Run()
			return err
		},
	}

	cmd.Flags().Int64Var(&seed, "seed", 0, "Optional seed for procedural generation before opening cockpit")
	return cmd
}

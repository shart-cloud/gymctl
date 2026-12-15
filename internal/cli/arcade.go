package cli

import (
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/spf13/cobra"

	"gymctl/internal/arcade"
	internalexam "gymctl/internal/exam"
	"gymctl/internal/hexdrill"
	"gymctl/internal/telemetry"
)

// arcadeNow and runHexProgram are replaceable in tests for deterministic timestamps
// and headless TUI verification.
var (
	arcadeNow     = func() time.Time { return time.Now().UTC() }
	runHexProgram = func(m hexdrill.Model) error {
		_, err := tea.NewProgram(m).Run()
		return err
	}
	arcadeRunSeq uint64
)

type hexLaunchOptions struct {
	activity  string
	startMode hexdrill.Mode
	topic     string
	seed      int64
	pcapPath  string
	blind     bool
	track     string
	noIntro   bool
}

type arcadeProgressOptions struct {
	activity string
	limit    int
}

// arcadePreRun validates global output flags and skips root's catalog discovery
// so arcade commands always work offline without an installed exercise catalog.
func arcadePreRun(cmd *cobra.Command, args []string) error {
	if outputJSON {
		outputFormat = "json"
	}
	if strings.TrimSpace(outputFormat) == "" {
		outputFormat = "table"
	}
	outputFormat = strings.ToLower(strings.TrimSpace(outputFormat))
	return validateOutputFormat()
}

func newArcadeCmd() *cobra.Command {
	opts := &hexLaunchOptions{
		activity:  arcade.ActivitySeamSweep,
		startMode: hexdrill.ModeSeams,
	}

	cmd := &cobra.Command{
		Use:   "arcade",
		Short: "Offline hex-packet arcade drills and progress (separate from exam readiness)",
		Long: `Launch offline hex-packet training activities built on SEAMSWEEP, or inspect
your local arcade personal bests, accuracy, and recent practice.

Arcade runs are saved where your learner history is kept: ~/.gym/arcade.yaml
with YAML history, or the arcade_runs table of your SQLite learner database
(see gymctl setup --sqlite). They feed adaptive topic telemetry while staying
strictly separate from exercise passes and exam readiness. No exercise catalog
is required.

Activities:
  gymctl arcade              Launch SEAMSWEEP seam-carving & layer-stack survival
  gymctl arcade hex [pcap]   Launch SEAMSWEEP (compatible with ` + "`gymctl hex`" + `)
  gymctl arcade fields [pcap] Launch Field Quiz manual header field decoding
  gymctl arcade progress     Show offline arcade personal bests, accuracy & recent runs
  gymctl arcade list         List available offline arcade activities

Examples:
  gymctl arcade
  gymctl arcade --topic ipv6 --no-intro --seed 42
  gymctl arcade fields --topic tcp --no-intro
  gymctl arcade progress
  gymctl arcade progress --json`,
		Args:              cobra.NoArgs,
		PersistentPreRunE: arcadePreRun,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runHexActivity(cmd, *opts, "arcade")
		},
	}

	addHexLaunchFlags(cmd, opts)
	cmd.AddCommand(
		newArcadeHexCmd(),
		newArcadeFieldsCmd(),
		newArcadeProgressCmd(),
		newArcadeListCmd(),
	)
	return cmd
}

func newArcadeHexCmd() *cobra.Command {
	opts := &hexLaunchOptions{
		activity:  arcade.ActivitySeamSweep,
		startMode: hexdrill.ModeSeams,
	}

	cmd := &cobra.Command{
		Use:     "hex [pcap-file]",
		Aliases: []string{"seamsweep", "seams", "dissect"},
		Short:   "Launch SEAMSWEEP hex-packet seam-carving survival",
		Args:    cobra.RangeArgs(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			launch := *opts
			if len(args) == 1 && strings.TrimSpace(launch.pcapPath) == "" {
				launch.pcapPath = args[0]
			}
			return runHexActivity(cmd, launch, "arcade")
		},
	}

	addHexLaunchFlags(cmd, opts)
	return cmd
}

func newArcadeFieldsCmd() *cobra.Command {
	opts := &hexLaunchOptions{
		activity:  arcade.ActivityFields,
		startMode: hexdrill.ModeFields,
	}

	cmd := &cobra.Command{
		Use:     "fields [pcap-file]",
		Aliases: []string{"field-quiz", "decode"},
		Short:   "Launch Field Quiz manual protocol header decoding over raw hex",
		Args:    cobra.RangeArgs(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			launch := *opts
			if len(args) == 1 && strings.TrimSpace(launch.pcapPath) == "" {
				launch.pcapPath = args[0]
			}
			return runHexActivity(cmd, launch, "arcade")
		},
	}

	addHexLaunchFlags(cmd, opts)
	return cmd
}

func newArcadeListCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List available offline arcade activities",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			items := arcade.Catalog()
			if isJSONOutput() {
				return writeJSON(cmd.OutOrStdout(), struct {
					Offline               bool                  `json:"offline"`
					CountsTowardExercises bool                  `json:"countsTowardExercises"`
					CountsTowardReadiness bool                  `json:"countsTowardReadiness"`
					Activities            []arcade.ActivityInfo `json:"activities"`
				}{
					Offline:               true,
					CountsTowardExercises: false,
					CountsTowardReadiness: false,
					Activities:            items,
				})
			}
			return arcade.RenderActivities(cmd.OutOrStdout(), items)
		},
	}
}

func newArcadeProgressCmd() *cobra.Command {
	opts := &arcadeProgressOptions{}

	cmd := &cobra.Command{
		Use:     "progress",
		Aliases: []string{"stats", "status"},
		Short:   "Show offline arcade personal bests, accuracy, and recent practice",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("limit") && opts.limit <= 0 {
				return fmt.Errorf("--limit must be positive")
			}
			gymDir, err := resolveGymDir()
			if err != nil {
				return err
			}
			learnerState, err := resolveProgressFile()
			if err != nil {
				return err
			}
			report, err := arcade.LoadProgress(gymDir, arcade.ProgressOptions{
				Activity:     opts.activity,
				RecentLimit:  opts.limit,
				LearnerState: learnerState,
			})
			if err != nil {
				return err
			}
			if isJSONOutput() {
				return writeJSON(cmd.OutOrStdout(), report)
			}
			return arcade.RenderProgress(cmd.OutOrStdout(), report)
		},
	}

	cmd.Flags().StringVar(&opts.activity, "activity", "", "Filter by arcade activity (seamsweep|fields)")
	cmd.Flags().IntVar(&opts.limit, "limit", arcade.DefaultRecentLimit, "Maximum number of recent runs to show")
	return cmd
}

func addHexLaunchFlags(cmd *cobra.Command, opts *hexLaunchOptions) {
	cmd.Flags().StringVar(&opts.topic, "topic", "adaptive", "Packet topic: adaptive|all|ipv6|ipv4|vlan|frag|tcp (adaptive drills weak telemetry topics)")
	cmd.Flags().Int64Var(&opts.seed, "seed", 0, "Deterministic packet seed (0 = random)")
	cmd.Flags().StringVar(&opts.pcapPath, "pcap", "", "Dissect packets from a real libpcap (.pcap) file")
	cmd.Flags().BoolVar(&opts.blind, "blind", false, "Start with Byte/Bit Inspector hidden (exam mode)")
	cmd.Flags().StringVar(&opts.track, "track", "gx-ia", "Track label for telemetry recording and adaptive focus")
	cmd.Flags().BoolVar(&opts.noIntro, "no-intro", false, "Skip the title screen and start hunting immediately")
}

func checkStrictExamForArcade(gymDir string) error {
	if active, locked := internalexam.IsStrictExamActive(gymDir); locked {
		return fmt.Errorf("strict exam %s is active (%s remaining) — arcade training is locked until `gymctl exam submit`",
			active.ID, active.Remaining(arcadeNow()))
	}
	return nil
}

func runHexActivity(cmd *cobra.Command, opts hexLaunchOptions, entrypoint string) error {
	if isJSONOutput() {
		return fmt.Errorf("interactive arcade TUI does not support JSON output (use `gymctl arcade progress --json` or `gymctl arcade list --json`)")
	}

	gymDir, err := resolveGymDir()
	if err != nil {
		return err
	}
	if err := checkStrictExamForArcade(gymDir); err != nil {
		return err
	}
	learnerState, err := resolveProgressFile()
	if err != nil {
		return err
	}

	var frames [][]byte
	if strings.TrimSpace(opts.pcapPath) != "" {
		frames, err = hexdrill.LoadPCAPFrames(opts.pcapPath, 64)
		if err != nil {
			return err
		}
	}

	topic := opts.topic
	if !cmd.Flags().Changed("topic") {
		topic = "adaptive"
	}
	activity := opts.activity
	if activity == "" {
		activity = arcade.ActivitySeamSweep
	}
	adaptiveTags := hexAdaptiveTags(opts.track)
	best := loadBestScoreForActivity(gymDir, learnerState, activity)

	var lastSummary *hexdrill.RunSummary
	var savedRun bool
	var recordErr error

	m := hexdrill.NewModel(hexdrill.Config{
		Activity:     activity,
		StartMode:    opts.startMode,
		Topic:        topic,
		InitialSeed:  opts.seed,
		PCAPPath:     opts.pcapPath,
		PCAPFrames:   frames,
		BlindMode:    opts.blind,
		AdaptiveTags: adaptiveTags,
		BestScore:    best,
		ShowIntro:    !opts.noIntro && strings.TrimSpace(opts.pcapPath) == "" && opts.startMode == hexdrill.ModeSeams,
		OnResult: func(ch *hexdrill.PacketChallenge, passed bool, stage string, elapsedSec int64, failedNotes []string) {
			ev := telemetry.Event{
				Track:           opts.track,
				Domain:          "Protocol Analysis",
				Objective:       "7.2",
				Tags:            uniqueTags(append(append([]string(nil), ch.Tags...), "hex-decode")),
				FailedChecks:    failedNotes,
				DurationSeconds: elapsedSec,
			}
			switch stage {
			case "fields":
				ev.Exercise = fmt.Sprintf("hex-%s-fields", ch.Topic)
				ev.TargetSeconds = 180
				if passed {
					ev.Kind = telemetry.EventQuizPass
				} else {
					ev.Kind = telemetry.EventQuizFail
				}
			default:
				ev.Exercise = fmt.Sprintf("hex-%s-seams", ch.Topic)
				ev.TargetSeconds = 120
				if passed {
					ev.Kind = telemetry.EventCheckPass
				} else {
					ev.Kind = telemetry.EventCheckFail
				}
			}
			recordTelemetryEvent(ev)
		},
		OnHint: func(ch *hexdrill.PacketChallenge, kind string, level int) {
			recordTelemetryEvent(telemetry.Event{
				Kind:      telemetry.EventHintUsed,
				Exercise:  fmt.Sprintf("hex-%s-%s", ch.Topic, kind),
				Track:     opts.track,
				Domain:    "Protocol Analysis",
				Objective: "7.2",
				Tags:      uniqueTags(append(append([]string(nil), ch.Tags...), "hex-decode")),
				Tier:      level,
				Note:      kind,
			})
		},
		OnField: func(ch *hexdrill.PacketChallenge, f hexdrill.FieldChallenge, passed bool) {
			kind := telemetry.EventQuizFail
			var failed []string
			if passed {
				kind = telemetry.EventQuizPass
			} else {
				failed = []string{f.Prompt}
			}
			recordTelemetryEvent(telemetry.Event{
				Kind:         kind,
				Exercise:     fmt.Sprintf("hex-%s-codex", ch.Topic),
				Track:        opts.track,
				Domain:       "Protocol Analysis",
				Objective:    "7.2",
				Tags:         uniqueTags(append(append([]string(nil), ch.Tags...), "field-decode")),
				FailedChecks: failed,
				Note:         f.Prompt,
			})
		},
		OnRunEnd: func(summary hexdrill.RunSummary) {
			s := summary
			lastSummary = &s

			now := arcadeNow()
			seq := atomic.AddUint64(&arcadeRunSeq, 1)
			runID := arcade.NewRunID(now, seq)
			rec := arcade.RunRecordFromSummary(runID, entrypoint, opts.track, now, summary)
			if !rec.HasActivity() && (rec.Reason == "quit" || rec.Reason == "aborted") {
				return
			}

			if err := arcade.RecordRunIn(gymDir, learnerState, rec); err != nil {
				recordErr = err
				return
			}
			savedRun = true
			if rec.Activity == arcade.ActivitySeamSweep && rec.Score > 0 {
				_ = arcade.SaveHexBest(gymDir, rec.Score)
			}

			kind := telemetry.EventCheckFail
			var failed []string
			if summary.PacketsCleared > 0 {
				kind = telemetry.EventCheckPass
			} else {
				failed = []string{summary.Reason}
			}
			tags := summary.Topics
			if len(tags) == 0 {
				tags = []string{"hex-decode"}
			}
			tags = append(tags, "hex-decode", "seamsweep")
			if rec.Activity == arcade.ActivityFields {
				tags = append(tags, arcade.ActivityFields)
			}
			note := fmt.Sprintf("activity=%s score=%d packets=%d level=%d best_combo=%d fields=%d/%d reason=%s",
				rec.Activity, summary.Score, summary.PacketsCleared, summary.Level, summary.BestCombo, summary.FieldsCorrect, summary.FieldsAnswered, summary.Reason)
			recordTelemetryEvent(telemetry.Event{
				Timestamp:       rec.CompletedAt,
				Kind:            kind,
				Exercise:        "hex-arcade-run",
				Track:           opts.track,
				Domain:          "Protocol Analysis",
				Objective:       "7.2",
				Tags:            uniqueTags(tags),
				FailedChecks:    failed,
				Note:            note,
				DurationSeconds: summary.ElapsedSeconds,
				TargetSeconds:   180,
				Source:          arcade.TelemetrySourcePrefix + rec.ID,
			})
		},
	})

	if err := runHexProgram(m); err != nil {
		return err
	}
	if recordErr != nil {
		return fmt.Errorf("save arcade progress: %w", recordErr)
	}
	if lastSummary != nil {
		out := cmd.OutOrStdout()
		label := strings.ToUpper(arcade.ActivityName(activity))
		fmt.Fprintf(out, "%s run over (%s): score=%d packets=%d best_combo=%d hull=%d/%d damage=%d\n",
			label, lastSummary.Reason, lastSummary.Score, lastSummary.PacketsCleared, lastSummary.BestCombo, lastSummary.Hull, lastSummary.MaxHull, lastSummary.DamageTaken)
		if savedRun {
			fmt.Fprintf(out, "Arcade progress saved to %s — next: gymctl arcade progress · gymctl telemetry %s\n", arcade.Location(learnerState), opts.track)
		}
	}
	return nil
}

func loadBestScoreForActivity(gymDir, learnerState, activity string) int {
	report, err := arcade.LoadProgress(gymDir, arcade.ProgressOptions{Activity: activity, RecentLimit: 1, LearnerState: learnerState})
	if err == nil && report != nil && report.Bests.BestScore > 0 {
		return report.Bests.BestScore
	}
	if activity == arcade.ActivitySeamSweep {
		return arcade.LoadHexBest(gymDir)
	}
	return 0
}

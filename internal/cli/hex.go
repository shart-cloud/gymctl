package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/spf13/cobra"

	"gymctl/internal/hexdrill"
	"gymctl/internal/telemetry"
)

func newHexCmd() *cobra.Command {
	var topic string
	var seed int64
	var pcapPath string
	var blind bool
	var track string
	var noIntro bool

	cmd := &cobra.Command{
		Use:     "hex [pcap-file]",
		Aliases: []string{"seams", "dissect", "seamsweep"},
		Short:   "SEAMSWEEP — roguelike hex-packet survival: carve seams clean or take hull damage",
		Long: `Launch SEAMSWEEP, an arcade hex packet dissector for hands-on protocol
muscle memory. A packet is shown as a raw byte grid; every protocol header
seam is a hidden charge. Lock the seams you can prove from the bytes before
packet decay floods the stack.

It is Tetris × Minesweeper × byte-level protocol surgery:
  • Hex grid — arrows/hjkl move, Space/S locks a seam, ⚑ row clues show seams left.
  • LAYER STACK — every locked seam drops a protocol-shaped tetromino; steer
    pieces with a/d (move), w (rotate), z (soft drop), e (hard drop) and clear rows.
  • Survival loop: each packet has a BREACH timer and decay clock. Carve every
    seam clean and you take no damage; wrong seams, wrong fields, decay, and
    expired breach timers cost HULL. At 0 HULL the run ends.
  • f opens the Field Atlas listing every decoded field (offset, bytes, value,
    tshark filter, explanation). v opens the Field Quiz to decode values by hand.
  • Every seam grade, field answer, hint, radar scan, and run summary feeds
    ~/.gym/telemetry.yaml. Weak telemetry topics (ipv6, tcp-options,
    fragmentation, vlan, ...) automatically become adaptive focus packets.

Generates randomized Ethernet / 802.1Q / QinQ / IPv4 (options + fragmentation)
/ IPv6 (extension header chains + ICMPv6 NDP) / TCP / UDP frames, OR dissects
packets from any real libpcap (.pcap) file.

Examples:
  gymctl hex
  gymctl hex --topic ipv6
  gymctl hex --topic frag --blind
  gymctl hex --no-intro --seed 42
  gymctl hex --pcap "$CAPTURE_FILE"`,
		Args: cobra.RangeArgs(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 && strings.TrimSpace(pcapPath) == "" {
				pcapPath = args[0]
			}

			var frames [][]byte
			if strings.TrimSpace(pcapPath) != "" {
				var err error
				frames, err = hexdrill.LoadPCAPFrames(pcapPath, 64)
				if err != nil {
					return err
				}
			}
			if !cmd.Flags().Changed("topic") {
				topic = "adaptive"
			}
			adaptiveTags := hexAdaptiveTags(track)
			best := loadHexBest()
			var lastSummary *hexdrill.RunSummary

			m := hexdrill.NewModel(hexdrill.Config{
				Topic:        topic,
				InitialSeed:  seed,
				PCAPPath:     pcapPath,
				PCAPFrames:   frames,
				BlindMode:    blind,
				AdaptiveTags: adaptiveTags,
				BestScore:    best,
				ShowIntro:    !noIntro && strings.TrimSpace(pcapPath) == "",
				OnResult: func(ch *hexdrill.PacketChallenge, passed bool, stage string, elapsedSec int64, failedNotes []string) {
					ev := telemetry.Event{
						Track:           track,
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
						Track:     track,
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
						Track:        track,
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
					if summary.NewBest {
						saveHexBest(summary.Score)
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
					recordTelemetryEvent(telemetry.Event{
						Kind:            kind,
						Exercise:        "hex-arcade-run",
						Track:           track,
						Domain:          "Protocol Analysis",
						Objective:       "7.2",
						Tags:            uniqueTags(append(tags, "hex-decode", "seamsweep")),
						FailedChecks:    failed,
						Note:            fmt.Sprintf("score=%d packets=%d level=%d best_combo=%d fields=%d/%d reason=%s", summary.Score, summary.PacketsCleared, summary.Level, summary.BestCombo, summary.FieldsCorrect, summary.FieldsAnswered, summary.Reason),
						DurationSeconds: summary.ElapsedSeconds,
						TargetSeconds:   180,
					})
				},
			})

			p := tea.NewProgram(m)
			_, err := p.Run()
			if err != nil {
				return err
			}
			if lastSummary != nil {
				out := cmd.OutOrStdout()
				fmt.Fprintf(out, "SEAMSWEEP run over (%s): score=%d packets=%d best_combo=%d hull=%d/%d damage=%d\n",
					lastSummary.Reason, lastSummary.Score, lastSummary.PacketsCleared, lastSummary.BestCombo, lastSummary.Hull, lastSummary.MaxHull, lastSummary.DamageTaken)
				fmt.Fprintf(out, "Telemetry saved to ~/.gym/telemetry.yaml — next: gymctl telemetry %s\n", track)
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&topic, "topic", "adaptive", "Packet topic: adaptive|all|ipv6|ipv4|vlan|frag|tcp (adaptive drills weak telemetry topics)")
	cmd.Flags().Int64Var(&seed, "seed", 0, "Deterministic packet seed (0 = random)")
	cmd.Flags().StringVar(&pcapPath, "pcap", "", "Dissect packets from a real libpcap (.pcap) file")
	cmd.Flags().BoolVar(&blind, "blind", false, "Start with Byte/Bit Inspector hidden (exam mode)")
	cmd.Flags().StringVar(&track, "track", "gx-ia", "Track label for telemetry recording and adaptive focus")
	cmd.Flags().BoolVar(&noIntro, "no-intro", false, "Skip the title screen and start hunting immediately")
	return cmd
}

func uniqueTags(tags []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(tags))
	for _, t := range tags {
		clean := strings.ToLower(strings.TrimSpace(t))
		if clean == "" || seen[clean] {
			continue
		}
		seen[clean] = true
		out = append(out, clean)
	}
	return out
}

func hexAdaptiveTags(track string) []string {
	prof, err := loadTelemetryProfile(track)
	if err != nil || prof == nil {
		return nil
	}
	known := map[string]bool{
		"ipv6": true, "ipv4": true, "ip-header": true, "ip": true,
		"vlan": true, "qinq": true, "frag": true, "fragmentation": true,
		"tcp": true, "tcp-options": true, "udp": true, "icmp": true,
		"icmpv6": true, "link-layer": true, "hex-decode": true,
	}
	var tags []string
	seen := map[string]bool{}
	add := func(topic string) {
		t := strings.ToLower(strings.TrimSpace(topic))
		if t == "" || seen[t] || !known[t] {
			return
		}
		seen[t] = true
		tags = append(tags, t)
	}
	for _, t := range prof.WeakTopics {
		add(t.Topic)
	}
	for _, t := range prof.DevelopingTopics {
		if t.Score < 70 {
			add(t.Topic)
		}
	}
	if len(tags) > 6 {
		tags = tags[:6]
	}
	return tags
}

func hexBestPath() (string, error) {
	gymDir, err := resolveGymDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(gymDir, "hex_best"), nil
}

func loadHexBest() int {
	path, err := hexBestPath()
	if err != nil {
		return 0
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func saveHexBest(score int) {
	if score <= 0 {
		return
	}
	path, err := hexBestPath()
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	_ = os.WriteFile(path, []byte(strconv.Itoa(score)+"\n"), 0o644)
}

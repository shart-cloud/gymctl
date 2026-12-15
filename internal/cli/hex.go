package cli

import (
	"fmt"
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

	cmd := &cobra.Command{
		Use:     "hex [pcap-file]",
		Aliases: []string{"seams", "dissect"},
		Short:   "Interactive Bubble Tea hex-packet trainer: find protocol header seams and decode fields by hand",
		Long: `Launch an interactive Bubble Tea hex packet dissector for hands-on protocol
muscle memory. Generates randomized Ethernet / 802.1Q / QinQ / IPv4 (with options
and fragmentation) / IPv6 (with extension header chains and ICMPv6 NDP) / TCP / UDP
frames, OR dissects packets from any real libpcap (.pcap) file.

Mark protocol header boundaries ("seams") with Vim motions (hjkl, w/b, s/Space),
grade your seams (c), then extract header fields by hand (f). Every graded round
records local learning telemetry into ~/.gym/telemetry.yaml.

Examples:
  gymctl hex
  gymctl hex --topic ipv6
  gymctl hex --topic frag --blind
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

			m := hexdrill.NewModel(hexdrill.Config{
				Topic:       topic,
				InitialSeed: seed,
				PCAPPath:    pcapPath,
				PCAPFrames:  frames,
				BlindMode:   blind,
				OnResult: func(ch *hexdrill.PacketChallenge, passed bool, stage string, elapsedSec int64, failedNotes []string) {
					kind := telemetry.EventCheckFail
					if passed {
						kind = telemetry.EventCheckPass
					}
					recordTelemetryEvent(telemetry.Event{
						Kind:            kind,
						Exercise:        fmt.Sprintf("hex-%s-%s", ch.Topic, stage),
						Track:           track,
						Domain:          "Protocol Analysis",
						Tags:            ch.Tags,
						FailedChecks:    failedNotes,
						DurationSeconds: elapsedSec,
						TargetSeconds:   180, // 3-minute speed target for hex seam + field decode
					})
				},
			})

			p := tea.NewProgram(m)
			_, err := p.Run()
			return err
		},
	}

	cmd.Flags().StringVar(&topic, "topic", "all", "Packet topic: all|ipv6|ipv4|vlan|frag|tcp")
	cmd.Flags().Int64Var(&seed, "seed", 0, "Deterministic packet seed (0 = random)")
	cmd.Flags().StringVar(&pcapPath, "pcap", "", "Dissect packets from a real libpcap (.pcap) file")
	cmd.Flags().BoolVar(&blind, "blind", false, "Start with Byte/Bit Inspector hidden (exam mode)")
	cmd.Flags().StringVar(&track, "track", "gx-ia", "Track label for telemetry recording")
	return cmd
}

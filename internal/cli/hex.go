package cli

import (
	"strings"

	"github.com/spf13/cobra"

	"gymctl/internal/arcade"
	"gymctl/internal/hexdrill"
)

func newHexCmd() *cobra.Command {
	opts := &hexLaunchOptions{
		activity:  arcade.ActivitySeamSweep,
		startMode: hexdrill.ModeSeams,
	}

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
  • Runs are saved with your learner history: ~/.gym/arcade.yaml, or your SQLite
    learner database (view with ` + "`gymctl arcade progress`" + `), and feed ~/.gym/telemetry.yaml for adaptive topic focus without affecting
    exercise passes or exam readiness.

Generates randomized Ethernet / 802.1Q / QinQ / IPv4 (options + fragmentation)
/ IPv6 (extension header chains + ICMPv6 NDP) / TCP / UDP frames, OR dissects
packets from any real libpcap (.pcap) file.

Examples:
  gymctl hex
  gymctl hex --topic ipv6
  gymctl hex --topic frag --blind
  gymctl hex --no-intro --seed 42
  gymctl hex --pcap "$CAPTURE_FILE"`,
		Args:              cobra.RangeArgs(0, 1),
		PersistentPreRunE: arcadePreRun,
		RunE: func(cmd *cobra.Command, args []string) error {
			launch := *opts
			if len(args) == 1 && strings.TrimSpace(launch.pcapPath) == "" {
				launch.pcapPath = args[0]
			}
			return runHexActivity(cmd, launch, "hex")
		},
	}

	addHexLaunchFlags(cmd, opts)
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

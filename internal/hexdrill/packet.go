package hexdrill

import (
	"encoding/binary"
	"fmt"
	"math/rand"
	"net"
	"os"
	"sort"
	"strings"
)

// Layer describes one contiguous protocol header or payload slice in a raw frame.
type Layer struct {
	Name     string
	Short    string
	Start    int // inclusive byte offset
	End      int // exclusive byte offset
	SeamHint string
	Color    string // ANSI 256 color code
}

// FieldChallenge tests manual header field extraction on the active packet.
type FieldChallenge struct {
	Prompt    string
	Expected  []string // normalized lowercase accepted values
	ByteStart int
	ByteEnd   int
	Explain   string
}

// PacketChallenge is a self-contained raw frame with ground-truth layer seams
// and manual decoding questions.
type PacketChallenge struct {
	Seed      int64
	Topic     string
	Title     string
	Tags      []string
	Raw       []byte
	Layers    []Layer
	TrueSeams []int // sorted layer start offsets (> 0 && < len(Raw))
	Fields    []FieldChallenge
}

// AvailableTopics lists the procedural hex-dissection categories.
var AvailableTopics = []string{"all", "ipv6", "ipv4", "vlan", "frag", "tcp"}

// Generate builds a deterministic procedural packet challenge for the given
// topic and seed. Every packet has exact RFC header fields and ground-truth seams.
func Generate(topic string, seed int64) *PacketChallenge {
	if seed == 0 {
		seed = 1
	}
	rng := rand.New(rand.NewSource(seed))
	t := strings.ToLower(strings.TrimSpace(topic))

	type genFn func(*rand.Rand, int64) *PacketChallenge
	var pool []genFn
	switch t {
	case "ipv6":
		pool = []genFn{genIPv6ExtTCP, genIPv6FragUDP, genIPv6ICMPv6NDP}
	case "ipv4":
		pool = []genFn{genIPv4OptionsTCP, genVLANIPv4Frag, genQinQIPv4ICMP}
	case "vlan":
		pool = []genFn{genVLANIPv4Frag, genQinQIPv4ICMP}
	case "frag":
		pool = []genFn{genVLANIPv4Frag, genIPv6FragUDP}
	case "tcp":
		pool = []genFn{genIPv4OptionsTCP, genIPv6ExtTCP}
	default:
		pool = []genFn{
			genIPv6ExtTCP,
			genIPv4OptionsTCP,
			genIPv6FragUDP,
			genVLANIPv4Frag,
			genIPv6ICMPv6NDP,
			genQinQIPv4ICMP,
		}
	}

	idx := int(seed) % len(pool)
	if idx < 0 {
		idx = -idx
	}
	ch := pool[idx](rng, seed)
	ch.TrueSeams = extractSeams(ch.Layers, len(ch.Raw))
	return ch
}

func extractSeams(layers []Layer, totalLen int) []int {
	seen := map[int]bool{}
	var seams []int
	for i := 1; i < len(layers); i++ {
		off := layers[i].Start
		if off > 0 && off < totalLen && !seen[off] {
			seen[off] = true
			seams = append(seams, off)
		}
	}
	sort.Ints(seams)
	return seams
}

// DissectEthernetFrame parses any real Ethernet frame (e.g. from a .pcap file)
// into exact protocol layers, seam hints, and field challenges.
func DissectEthernetFrame(raw []byte, title string, seed int64) *PacketChallenge {
	ch := &PacketChallenge{
		Seed:  seed,
		Topic: "pcap",
		Title: title,
		Tags:  []string{"hex-decode", "link-layer"},
		Raw:   append([]byte(nil), raw...),
	}
	if len(raw) < 14 {
		ch.Layers = []Layer{{Name: "Truncated Frame", Short: "RAW", Start: 0, End: len(raw), Color: "245"}}
		return ch
	}

	etherType := binary.BigEndian.Uint16(raw[12:14])
	ch.Layers = append(ch.Layers, Layer{
		Name:     fmt.Sprintf("Ethernet II (14B · EtherType 0x%04X)", etherType),
		Short:    "ETH",
		Start:    0,
		End:      14,
		SeamHint: fmt.Sprintf("Ethernet II is always 14 bytes (6B dst MAC + 6B src MAC + 2B EtherType 0x%04X at 0x0C..0x0D)", etherType),
		Color:    "39",
	})
	off := 14

	// Unwrap 802.1Q (0x8100) / 802.1ad QinQ (0x88A8) VLAN tags.
	for (etherType == 0x8100 || etherType == 0x88A8) && off+4 <= len(raw) {
		tci := binary.BigEndian.Uint16(raw[off : off+2])
		vid := tci & 0x0FFF
		nextET := binary.BigEndian.Uint16(raw[off+2 : off+4])
		tagType := "802.1Q VLAN"
		if etherType == 0x88A8 {
			tagType = "802.1ad QinQ"
		}
		ch.Layers = append(ch.Layers, Layer{
			Name:     fmt.Sprintf("%s (4B · VID=%d · Next 0x%04X)", tagType, vid, nextET),
			Short:    "VLAN",
			Start:    off,
			End:      off + 4,
			SeamHint: fmt.Sprintf("EtherType 0x%04X adds a 4-byte tag (TCI=0x%04X -> VID=%d, inner EtherType=0x%04X)", etherType, tci, vid, nextET),
			Color:    "51",
		})
		ch.Fields = append(ch.Fields, FieldChallenge{
			Prompt:    fmt.Sprintf("%s ID (decimal)", tagType),
			Expected:  []string{fmt.Sprintf("%d", vid)},
			ByteStart: off,
			ByteEnd:   off + 2,
			Explain:   fmt.Sprintf("TCI at 0x%02X..0x%02X is 0x%04X; lower 12 bits (& 0x0FFF) = %d", off, off+1, tci, vid),
		})
		ch.Tags = appendUnique(ch.Tags, "vlan")
		off += 4
		etherType = nextET
	}

	var l4Proto uint8
	hasL4 := false

	switch etherType {
	case 0x0800: // IPv4
		if off+20 <= len(raw) {
			ch.Tags = appendUnique(ch.Tags, "ip-header")
			verIHL := raw[off]
			ihl := int(verIHL & 0x0F)
			hdrLen := ihl * 4
			if hdrLen < 20 || off+hdrLen > len(raw) {
				hdrLen = min(20, len(raw)-off)
			}
			flagsFrag := binary.BigEndian.Uint16(raw[off+6 : off+8])
			mf := (flagsFrag & 0x2000) != 0
			fragOffBytes := int(flagsFrag&0x1FFF) * 8
			ttl := raw[off+8]
			proto := raw[off+9]
			srcIP := net.IP(raw[off+12 : off+16]).String()
			dstIP := net.IP(raw[off+16 : off+20]).String()

			optNote := ""
			if hdrLen > 20 {
				optNote = fmt.Sprintf(" incl %dB options", hdrLen-20)
			}
			ch.Layers = append(ch.Layers, Layer{
				Name:     fmt.Sprintf("IPv4 (IHL=%d -> %dB%s · Proto=%d · %s -> %s)", ihl, hdrLen, optNote, proto, srcIP, dstIP),
				Short:    "IPv4",
				Start:    off,
				End:      off + hdrLen,
				SeamHint: fmt.Sprintf("IPv4 byte 0x%02X = 0x%02X -> IHL=%d -> %d*4 = %d bytes; next layer starts at 0x%02X", off, verIHL, ihl, ihl, hdrLen, off+hdrLen),
				Color:    "220",
			})
			ch.Fields = append(ch.Fields,
				FieldChallenge{
					Prompt:    "IPv4 header length in bytes",
					Expected:  []string{fmt.Sprintf("%d", hdrLen), fmt.Sprintf("%db", hdrLen)},
					ByteStart: off,
					ByteEnd:   off + 1,
					Explain:   fmt.Sprintf("Byte 0x%02X = 0x%02X; low nibble IHL=%d -> %d * 4 = %d bytes", off, verIHL, ihl, ihl, hdrLen),
				},
				FieldChallenge{
					Prompt:    "IPv4 TTL (decimal)",
					Expected:  []string{fmt.Sprintf("%d", ttl)},
					ByteStart: off + 8,
					ByteEnd:   off + 9,
					Explain:   fmt.Sprintf("TTL is at IPv4+8 (offset 0x%02X) = 0x%02X = %d", off+8, ttl, ttl),
				},
			)
			if mf || fragOffBytes > 0 {
				ch.Tags = appendUnique(ch.Tags, "fragmentation")
				ch.Fields = append(ch.Fields, FieldChallenge{
					Prompt:    "IPv4 fragment offset in bytes",
					Expected:  []string{fmt.Sprintf("%d", fragOffBytes), fmt.Sprintf("%db", fragOffBytes)},
					ByteStart: off + 6,
					ByteEnd:   off + 8,
					Explain:   fmt.Sprintf("Flags+Frag at 0x%02X..0x%02X = 0x%04X; lower 13 bits (%d) * 8 = %d bytes", off+6, off+7, flagsFrag, flagsFrag&0x1FFF, fragOffBytes),
				})
			}
			off += hdrLen
			// Non-first fragments carry raw fragmented payload, not a new L4 header.
			if fragOffBytes == 0 {
				l4Proto = proto
				hasL4 = true
			}
		}

	case 0x86DD: // IPv6
		if off+40 <= len(raw) {
			ch.Tags = appendUnique(ch.Tags, "ipv6")
			nextHdr := raw[off+6]
			hopLimit := raw[off+7]
			ch.Layers = append(ch.Layers, Layer{
				Name:     fmt.Sprintf("IPv6 Fixed Header (40B · NextHdr=%d %s · HopLimit=%d)", nextHdr, protoName(nextHdr), hopLimit),
				Short:    "IPv6",
				Start:    off,
				End:      off + 40,
				SeamHint: fmt.Sprintf("IPv6 base header is ALWAYS 40 bytes (0x%02X..0x%02X); Next Header at +6 (0x%02X) = %d (%s)", off, off+39, off+6, nextHdr, protoName(nextHdr)),
				Color:    "214",
			})
			ch.Fields = append(ch.Fields, FieldChallenge{
				Prompt:    "IPv6 base header Next Header value (decimal or name)",
				Expected:  protoAliases(nextHdr),
				ByteStart: off + 6,
				ByteEnd:   off + 7,
				Explain:   fmt.Sprintf("IPv6+6 (offset 0x%02X) = 0x%02X = %d (%s)", off+6, nextHdr, nextHdr, protoName(nextHdr)),
			})
			off += 40

			// Walk IPv6 Extension Header chain!
			isNonZeroFrag := false
			for off < len(raw) {
				switch nextHdr {
				case 0, 43, 60: // Hop-by-Hop, Routing, Destination Options
					if off+2 > len(raw) {
						goto doneIPv6Ext
					}
					nxt := raw[off]
					extLenUnits := int(raw[off+1])
					extBytes := (extLenUnits + 1) * 8
					if off+extBytes > len(raw) {
						extBytes = len(raw) - off
					}
					extName := protoName(nextHdr)
					ch.Layers = append(ch.Layers, Layer{
						Name:     fmt.Sprintf("IPv6 %s Ext (%dB · HdrExtLen=%d · Next=%d %s)", extName, extBytes, extLenUnits, nxt, protoName(nxt)),
						Short:    "EXT",
						Start:    off,
						End:      off + extBytes,
						SeamHint: fmt.Sprintf("%s length = (HdrExtLen+1)*8 = (%d+1)*8 = %d bytes; NextHdr at 0x%02X = %d (%s)", extName, extLenUnits, extBytes, off, nxt, protoName(nxt)),
						Color:    "177",
					})
					ch.Fields = append(ch.Fields, FieldChallenge{
						Prompt:    fmt.Sprintf("IPv6 %s extension header length in bytes", extName),
						Expected:  []string{fmt.Sprintf("%d", extBytes), fmt.Sprintf("%db", extBytes)},
						ByteStart: off + 1,
						ByteEnd:   off + 2,
						Explain:   fmt.Sprintf("Hdr Ext Len at 0x%02X = %d -> (%d + 1) * 8 = %d bytes", off+1, extLenUnits, extLenUnits, extBytes),
					})
					off += extBytes
					nextHdr = nxt
				case 44: // Fragment Header (always 8 bytes)
					if off+8 > len(raw) {
						goto doneIPv6Ext
					}
					ch.Tags = appendUnique(ch.Tags, "fragmentation")
					nxt := raw[off]
					offFlag := binary.BigEndian.Uint16(raw[off+2 : off+4])
					fragOffBytes := int(offFlag>>3) * 8
					mFlag := (offFlag & 0x0001) != 0
					ch.Layers = append(ch.Layers, Layer{
						Name:     fmt.Sprintf("IPv6 Fragment Ext (8B · Off=%dB M=%v · Next=%d %s)", fragOffBytes, mFlag, nxt, protoName(nxt)),
						Short:    "FRAG6",
						Start:    off,
						End:      off + 8,
						SeamHint: fmt.Sprintf("IPv6 Fragment header (44) is always 8 bytes (0x%02X..0x%02X); upper 13 bits of +2..+3 give offset=%dB, NextHdr=%d (%s)", off, off+7, fragOffBytes, nxt, protoName(nxt)),
						Color:    "205",
					})
					ch.Fields = append(ch.Fields, FieldChallenge{
						Prompt:    "IPv6 Fragment offset in bytes",
						Expected:  []string{fmt.Sprintf("%d", fragOffBytes), fmt.Sprintf("%db", fragOffBytes)},
						ByteStart: off + 2,
						ByteEnd:   off + 4,
						Explain:   fmt.Sprintf("Bytes 0x%02X..0x%02X = 0x%04X; upper 13 bits (%d) * 8 = %d bytes (M=%v)", off+2, off+3, offFlag, offFlag>>3, fragOffBytes, mFlag),
					})
					off += 8
					nextHdr = nxt
					if fragOffBytes > 0 {
						isNonZeroFrag = true
						goto doneIPv6Ext
					}
				default:
					goto doneIPv6Ext
				}
			}
		doneIPv6Ext:
			if !isNonZeroFrag {
				l4Proto = nextHdr
				hasL4 = true
			}
		}
	}

	if hasL4 && off < len(raw) {
		switch l4Proto {
		case 6: // TCP
			if off+20 <= len(raw) {
				ch.Tags = appendUnique(ch.Tags, "tcp")
				srcPort := binary.BigEndian.Uint16(raw[off : off+2])
				dstPort := binary.BigEndian.Uint16(raw[off+2 : off+4])
				dataOffNibble := int(raw[off+12] >> 4)
				hdrLen := dataOffNibble * 4
				if hdrLen < 20 || off+hdrLen > len(raw) {
					hdrLen = min(20, len(raw)-off)
				}
				flags := raw[off+13]
				flagStr := tcpFlagsString(flags)
				ch.Layers = append(ch.Layers, Layer{
					Name:     fmt.Sprintf("TCP (DataOff=%d -> %dB · %d -> %d · [%s])", dataOffNibble, hdrLen, srcPort, dstPort, flagStr),
					Short:    "TCP",
					Start:    off,
					End:      off + hdrLen,
					SeamHint: fmt.Sprintf("TCP byte +12 (0x%02X) = 0x%02X -> high nibble=%d -> %d*4 = %d bytes; payload starts at 0x%02X", off+12, raw[off+12], dataOffNibble, dataOffNibble, hdrLen, off+hdrLen),
					Color:    "82",
				})
				ch.Fields = append(ch.Fields,
					FieldChallenge{
						Prompt:    "TCP header length in bytes",
						Expected:  []string{fmt.Sprintf("%d", hdrLen), fmt.Sprintf("%db", hdrLen)},
						ByteStart: off + 12,
						ByteEnd:   off + 13,
						Explain:   fmt.Sprintf("TCP+12 at 0x%02X = 0x%02X; high nibble=%d -> %d * 4 = %d bytes", off+12, raw[off+12], dataOffNibble, dataOffNibble, hdrLen),
					},
					FieldChallenge{
						Prompt:    "TCP destination port (decimal)",
						Expected:  []string{fmt.Sprintf("%d", dstPort)},
						ByteStart: off + 2,
						ByteEnd:   off + 4,
						Explain:   fmt.Sprintf("TCP+2..+3 at 0x%02X..0x%02X = 0x%04X = %d", off+2, off+3, dstPort, dstPort),
					},
					FieldChallenge{
						Prompt:    "TCP flags byte (hex e.g. 0x18 or names e.g. PSH,ACK)",
						Expected:  tcpFlagAliases(flags),
						ByteStart: off + 13,
						ByteEnd:   off + 14,
						Explain:   fmt.Sprintf("TCP+13 at 0x%02X = 0x%02X (%08b) = %s", off+13, flags, flags, flagStr),
					},
				)
				off += hdrLen
			}

		case 17: // UDP
			if off+8 <= len(raw) {
				ch.Tags = appendUnique(ch.Tags, "udp")
				srcPort := binary.BigEndian.Uint16(raw[off : off+2])
				dstPort := binary.BigEndian.Uint16(raw[off+2 : off+4])
				udpLen := binary.BigEndian.Uint16(raw[off+4 : off+6])
				ch.Layers = append(ch.Layers, Layer{
					Name:     fmt.Sprintf("UDP (8B · %d -> %d · Len=%d)", srcPort, dstPort, udpLen),
					Short:    "UDP",
					Start:    off,
					End:      off + 8,
					SeamHint: fmt.Sprintf("UDP header is always 8 bytes (0x%02X..0x%02X); dst port=%d", off, off+7, dstPort),
					Color:    "114",
				})
				ch.Fields = append(ch.Fields, FieldChallenge{
					Prompt:    "UDP destination port (decimal)",
					Expected:  []string{fmt.Sprintf("%d", dstPort)},
					ByteStart: off + 2,
					ByteEnd:   off + 4,
					Explain:   fmt.Sprintf("UDP+2..+3 at 0x%02X..0x%02X = 0x%04X = %d", off+2, off+3, dstPort, dstPort),
				})
				off += 8
			}

		case 1: // ICMPv4
			if off+8 <= len(raw) {
				ch.Tags = appendUnique(ch.Tags, "icmp")
				icmpType, icmpCode := raw[off], raw[off+1]
				ch.Layers = append(ch.Layers, Layer{
					Name:     fmt.Sprintf("ICMPv4 (8B · Type=%d Code=%d)", icmpType, icmpCode),
					Short:    "ICMP",
					Start:    off,
					End:      off + 8,
					SeamHint: fmt.Sprintf("ICMPv4 header is 8 bytes (0x%02X..0x%02X): Type=%d Code=%d", off, off+7, icmpType, icmpCode),
					Color:    "117",
				})
				ch.Fields = append(ch.Fields, FieldChallenge{
					Prompt:    "ICMPv4 Type (decimal)",
					Expected:  []string{fmt.Sprintf("%d", icmpType)},
					ByteStart: off,
					ByteEnd:   off + 1,
					Explain:   fmt.Sprintf("ICMP+0 at 0x%02X = %d (Code=%d)", off, icmpType, icmpCode),
				})
				off += 8
			}

		case 58: // ICMPv6
			if off+4 <= len(raw) {
				ch.Tags = appendUnique(ch.Tags, "icmpv6")
				icmpType, icmpCode := raw[off], raw[off+1]
				hdrLen := 8
				name := fmt.Sprintf("ICMPv6 (Type=%d Code=%d)", icmpType, icmpCode)
				switch icmpType {
				case 135: // Neighbor Solicitation: 4B base + 4B reserved + 16B target = 24B
					hdrLen = 24
					name = "ICMPv6 Neighbor Solicitation (24B · Type=135)"
				case 136: // Neighbor Advertisement: 24B
					hdrLen = 24
					name = "ICMPv6 Neighbor Advertisement (24B · Type=136)"
				case 134: // Router Advertisement: 16B
					hdrLen = 16
					name = "ICMPv6 Router Advertisement (16B · Type=134)"
				}
				if off+hdrLen > len(raw) {
					hdrLen = len(raw) - off
				}
				ch.Layers = append(ch.Layers, Layer{
					Name:     name,
					Short:    "ICMP6",
					Start:    off,
					End:      off + hdrLen,
					SeamHint: fmt.Sprintf("ICMPv6 Type %d (%dB fixed header from 0x%02X..0x%02X) followed by NDP TLV options", icmpType, hdrLen, off, off+hdrLen-1),
					Color:    "117",
				})
				ch.Fields = append(ch.Fields, FieldChallenge{
					Prompt:    "ICMPv6 Type (decimal)",
					Expected:  []string{fmt.Sprintf("%d", icmpType)},
					ByteStart: off,
					ByteEnd:   off + 1,
					Explain:   fmt.Sprintf("ICMPv6+0 at 0x%02X = 0x%02X = %d (%s)", off, icmpType, icmpType, icmpv6TypeName(icmpType)),
				})
				off += hdrLen
			}
		}
	}

	if off < len(raw) {
		label := "Payload"
		if etherType == 0x86DD && l4Proto == 58 {
			label = "NDP Options / Payload"
		}
		ch.Layers = append(ch.Layers, Layer{
			Name:     fmt.Sprintf("%s (%dB)", label, len(raw)-off),
			Short:    "DATA",
			Start:    off,
			End:      len(raw),
			SeamHint: fmt.Sprintf("%s occupies remaining bytes 0x%02X..0x%02X", label, off, len(raw)-1),
			Color:    "252",
		})
	}

	ch.TrueSeams = extractSeams(ch.Layers, len(ch.Raw))
	return ch
}

// LoadPCAPFrames reads Ethernet frames from a standard libpcap (.pcap) file.
func LoadPCAPFrames(path string, maxFrames int) ([][]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read pcap: %w", err)
	}
	if len(data) < 24 {
		return nil, fmt.Errorf("file too small to be a libpcap capture (%d bytes)", len(data))
	}

	var bo binary.ByteOrder
	magicLE := binary.LittleEndian.Uint32(data[0:4])
	magicBE := binary.BigEndian.Uint32(data[0:4])
	switch {
	case magicLE == 0xa1b2c3d4 || magicLE == 0xa1b23c4d:
		bo = binary.LittleEndian
	case magicBE == 0xa1b2c3d4 || magicBE == 0xa1b23c4d:
		bo = binary.BigEndian
	default:
		return nil, fmt.Errorf("unsupported capture magic 0x%08X (standard libpcap .pcap required; convert pcapng with `editcap -F pcap`)", magicBE)
	}

	linkType := bo.Uint32(data[20:24])
	if linkType != 1 {
		return nil, fmt.Errorf("unsupported pcap link-layer type %d (only Ethernet LinkType=1 supported)", linkType)
	}

	if maxFrames <= 0 {
		maxFrames = 64
	}
	var frames [][]byte
	off := 24
	for off+16 <= len(data) && len(frames) < maxFrames {
		inclLen := int(bo.Uint32(data[off+8 : off+12]))
		off += 16
		if inclLen < 0 || off+inclLen > len(data) {
			break
		}
		frame := append([]byte(nil), data[off:off+inclLen]...)
		frames = append(frames, frame)
		off += inclLen
	}
	if len(frames) == 0 {
		return nil, fmt.Errorf("no packets found in %s", path)
	}
	return frames, nil
}

// --- Procedural Packet Builders ---

func randMAC(rng *rand.Rand) []byte {
	b := make([]byte, 6)
	for i := range b {
		b[i] = byte(rng.Intn(256))
	}
	b[0] = (b[0] & 0xFE) | 0x02 // locally administered unicast
	return b
}

func buildEth(dst, src []byte, etherType uint16) []byte {
	out := make([]byte, 14)
	copy(out[0:6], dst)
	copy(out[6:12], src)
	binary.BigEndian.PutUint16(out[12:14], etherType)
	return out
}

func buildVLAN(pcp uint16, vid uint16, innerEtherType uint16) []byte {
	out := make([]byte, 4)
	tci := ((pcp & 0x7) << 13) | (vid & 0x0FFF)
	binary.BigEndian.PutUint16(out[0:2], tci)
	binary.BigEndian.PutUint16(out[2:4], innerEtherType)
	return out
}

func ipv4Checksum(hdr []byte) uint16 {
	var sum uint32
	for i := 0; i+1 < len(hdr); i += 2 {
		sum += uint32(binary.BigEndian.Uint16(hdr[i : i+2]))
	}
	for (sum >> 16) != 0 {
		sum = (sum & 0xFFFF) + (sum >> 16)
	}
	return ^uint16(sum)
}

func buildIPv4(ihl int, dscp uint8, id uint16, df, mf bool, fragOffUnits uint16, ttl, proto uint8, src, dst [4]byte, payloadLen int, rng *rand.Rand) []byte {
	if ihl < 5 {
		ihl = 5
	}
	hdrLen := ihl * 4
	hdr := make([]byte, hdrLen)
	hdr[0] = byte(0x40 | (ihl & 0x0F))
	hdr[1] = dscp << 2
	binary.BigEndian.PutUint16(hdr[2:4], uint16(hdrLen+payloadLen))
	binary.BigEndian.PutUint16(hdr[4:6], id)
	var ff uint16 = fragOffUnits & 0x1FFF
	if df {
		ff |= 0x4000
	}
	if mf {
		ff |= 0x2000
	}
	binary.BigEndian.PutUint16(hdr[6:8], ff)
	hdr[8] = ttl
	hdr[9] = proto
	copy(hdr[12:16], src[:])
	copy(hdr[16:20], dst[:])
	// Fill IPv4 options (e.g. Record Route / NOP padding) if IHL > 5.
	for i := 20; i < hdrLen; i++ {
		if i == 20 {
			hdr[i] = 0x07 // Record Route option type
		} else if i == 21 {
			hdr[i] = byte(hdrLen - 20)
		} else if i == 22 {
			hdr[i] = 0x04
		} else {
			hdr[i] = byte(rng.Intn(256))
		}
	}
	csum := ipv4Checksum(hdr)
	binary.BigEndian.PutUint16(hdr[10:12], csum)
	return hdr
}

func buildIPv6(nextHdr, hopLimit uint8, payloadLen int, src, dst [16]byte, rng *rand.Rand) []byte {
	hdr := make([]byte, 40)
	flow := uint32(rng.Intn(1 << 20))
	vtf := (uint32(6) << 28) | (uint32(rng.Intn(16)) << 20) | flow
	binary.BigEndian.PutUint32(hdr[0:4], vtf)
	binary.BigEndian.PutUint16(hdr[4:6], uint16(payloadLen))
	hdr[6] = nextHdr
	hdr[7] = hopLimit
	copy(hdr[8:24], src[:])
	copy(hdr[24:40], dst[:])
	return hdr
}

func buildTCP(srcPort, dstPort uint16, dataOff int, flags uint8, win uint16, rng *rand.Rand) []byte {
	if dataOff < 5 {
		dataOff = 5
	}
	hdrLen := dataOff * 4
	hdr := make([]byte, hdrLen)
	binary.BigEndian.PutUint16(hdr[0:2], srcPort)
	binary.BigEndian.PutUint16(hdr[2:4], dstPort)
	binary.BigEndian.PutUint32(hdr[4:8], rng.Uint32())
	binary.BigEndian.PutUint32(hdr[8:12], rng.Uint32())
	hdr[12] = byte(dataOff << 4)
	hdr[13] = flags
	binary.BigEndian.PutUint16(hdr[14:16], win)
	binary.BigEndian.PutUint16(hdr[16:18], uint16(rng.Intn(0xFFFF)))
	// Realistic TCP options (MSS, Window Scale, SACK-Permitted, Timestamps)
	// packed as complete TLVs so the byte stream always parses cleanly.
	opts := buildTCPOptions(hdrLen-20, rng)
	copy(hdr[20:], opts)
	return hdr
}

func buildTCPOptions(avail int, rng *rand.Rand) []byte {
	if avail <= 0 {
		return nil
	}
	tsval := rng.Uint32()
	tsecr := rng.Uint32()
	wscale := byte(7)
	blocks := [][]byte{
		{0x02, 0x04, 0x05, 0xb4}, // MSS 1460
		{0x03, 0x03, wscale},     // Window Scale
		{0x04, 0x02},             // SACK-Permitted
		{0x08, 0x0a, byte(tsval >> 24), byte(tsval >> 16), byte(tsval >> 8), byte(tsval), byte(tsecr >> 24), byte(tsecr >> 16), byte(tsecr >> 8), byte(tsecr)}, // Timestamps
	}
	out := make([]byte, 0, avail)
	for _, blk := range blocks {
		if len(out)+len(blk) > avail {
			break
		}
		out = append(out, blk...)
	}
	for len(out) < avail {
		out = append(out, 0x01) // NOP padding to 4-byte alignment
	}
	return out
}

func buildUDP(srcPort, dstPort uint16, payloadLen int, rng *rand.Rand) []byte {
	hdr := make([]byte, 8)
	binary.BigEndian.PutUint16(hdr[0:2], srcPort)
	binary.BigEndian.PutUint16(hdr[2:4], dstPort)
	binary.BigEndian.PutUint16(hdr[4:6], uint16(8+payloadLen))
	binary.BigEndian.PutUint16(hdr[6:8], uint16(rng.Intn(0xFFFF)))
	return hdr
}

func genIPv4OptionsTCP(rng *rand.Rand, seed int64) *PacketChallenge {
	ihl := 6 + rng.Intn(3)     // 6..8 -> 24..32 bytes (IPv4 options!)
	dataOff := 6 + rng.Intn(5) // 6..10 -> 24..40 bytes (full TCP options!)
	ttl := []uint8{48, 57, 64, 118, 128}[rng.Intn(5)]
	dstPort := []uint16{80, 443, 8080, 8443, 22, 445}[rng.Intn(6)]
	srcPort := uint16(32768 + rng.Intn(28000))
	flagChoices := []uint8{0x02, 0x12, 0x18, 0x10, 0x11, 0x14}
	flags := flagChoices[rng.Intn(len(flagChoices))]
	payload := []byte("GET /beacon?id=7f3a HTTP/1.1\r\n")

	tcp := buildTCP(srcPort, dstPort, dataOff, flags, uint16(16384+rng.Intn(40000)), rng)
	ip := buildIPv4(ihl, 0, uint16(rng.Intn(0xFFFF)), true, false, 0, ttl, 6,
		[4]byte{10, byte(rng.Intn(200) + 1), byte(rng.Intn(200) + 1), byte(rng.Intn(200) + 2)},
		[4]byte{172, 16, byte(rng.Intn(50) + 1), byte(rng.Intn(200) + 2)},
		len(tcp)+len(payload), rng)
	eth := buildEth(randMAC(rng), randMAC(rng), 0x0800)

	raw := concatBytes(eth, ip, tcp, payload)
	ch := DissectEthernetFrame(raw, "IPv4 Options + TCP Options Seam Hunt", seed)
	ch.Topic = "ipv4"
	return ch
}

func genVLANIPv4Frag(rng *rand.Rand, seed int64) *PacketChallenge {
	vid := uint16([]int{10, 20, 42, 100, 210, 305, 409}[rng.Intn(7)])
	ihl := 5 + rng.Intn(2) // 5 or 6
	fragUnits := uint16([]int{0, 185, 64, 128}[rng.Intn(4)])
	mf := fragUnits == 0 || rng.Intn(2) == 0
	ttl := []uint8{64, 128, 52, 255}[rng.Intn(4)]

	payload := []byte("EXFIL-CHUNK-DATA-0123456789abcdef")
	var l4 []byte
	if fragUnits == 0 {
		l4 = buildUDP(uint16(40000+rng.Intn(20000)), 53, len(payload), rng)
	}
	ip := buildIPv4(ihl, 0, uint16(0x1000+rng.Intn(0xE000)), false, mf, fragUnits, ttl, 17,
		[4]byte{192, 168, byte(rng.Intn(50) + 1), byte(rng.Intn(200) + 2)},
		[4]byte{10, 99, byte(rng.Intn(20) + 1), byte(rng.Intn(200) + 2)},
		len(l4)+len(payload), rng)
	eth := buildEth(randMAC(rng), randMAC(rng), 0x8100)
	vlan := buildVLAN(uint16(rng.Intn(6)), vid, 0x0800)

	raw := concatBytes(eth, vlan, ip, l4, payload)
	ch := DissectEthernetFrame(raw, "802.1Q VLAN + Fragmented IPv4", seed)
	ch.Topic = "frag"
	return ch
}

func genIPv6ExtTCP(rng *rand.Rand, seed int64) *PacketChallenge {
	extType := []uint8{0, 60}[rng.Intn(2)] // Hop-by-Hop or Destination Options
	extUnits := rng.Intn(3)                // 0 -> 8B, 1 -> 16B, 2 -> 24B
	extBytes := (extUnits + 1) * 8
	ext := make([]byte, extBytes)
	ext[0] = 6 // Next Header = TCP
	ext[1] = byte(extUnits)
	for i := 2; i < extBytes; i++ {
		ext[i] = 0x01 // PadN filler
	}

	dataOff := 5 + rng.Intn(3) // 20..28B
	dstPort := []uint16{443, 22, 8443, 5000}[rng.Intn(4)]
	flags := []uint8{0x02, 0x12, 0x18}[rng.Intn(3)]
	payload := []byte("TLS-CLIENT-HELLO-STUB\x00\x01")
	tcp := buildTCP(uint16(45000+rng.Intn(15000)), dstPort, dataOff, flags, 64240, rng)

	src := [16]byte{0x20, 0x01, 0x0d, 0xb8, 0x00, 0x01, 0x00, 0x00, 0, 0, 0, 0, 0, 0, 0, byte(rng.Intn(200) + 2)}
	dst := [16]byte{0x20, 0x01, 0x0d, 0xb8, 0x00, 0x02, 0x00, 0x00, 0, 0, 0, 0, 0, 0, 0, byte(rng.Intn(200) + 2)}
	ipv6 := buildIPv6(extType, 64, len(ext)+len(tcp)+len(payload), src, dst, rng)
	eth := buildEth(randMAC(rng), randMAC(rng), 0x86DD)

	raw := concatBytes(eth, ipv6, ext, tcp, payload)
	ch := DissectEthernetFrame(raw, "IPv6 + Extension Header Chain + TCP", seed)
	ch.Topic = "ipv6"
	return ch
}

func genIPv6FragUDP(rng *rand.Rand, seed int64) *PacketChallenge {
	// DestOpts (8B or 16B) -> Fragment (8B) -> UDP (or non-first frag payload)
	destUnits := rng.Intn(2)
	destLen := (destUnits + 1) * 8
	destExt := make([]byte, destLen)
	destExt[0] = 44 // Fragment Header next
	destExt[1] = byte(destUnits)
	for i := 2; i < destLen; i++ {
		destExt[i] = 0x00
	}

	fragUnits := uint16([]int{0, 160, 96}[rng.Intn(3)])
	fragExt := make([]byte, 8)
	fragExt[0] = 17 // UDP next
	fragExt[1] = 0
	mBit := uint16(1)
	if fragUnits > 0 && rng.Intn(2) == 0 {
		mBit = 0
	}
	binary.BigEndian.PutUint16(fragExt[2:4], (fragUnits<<3)|mBit)
	binary.BigEndian.PutUint32(fragExt[4:8], rng.Uint32())

	payload := []byte("DNS-TUNNEL-IPV6-FRAGMENT")
	var l4 []byte
	if fragUnits == 0 {
		l4 = buildUDP(uint16(50000+rng.Intn(10000)), 53, len(payload), rng)
	}
	src := [16]byte{0xfd, 0x00, 0x10, 0x33, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, byte(rng.Intn(90) + 10)}
	dst := [16]byte{0xfd, 0x00, 0x10, 0x33, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0x53}
	ipv6 := buildIPv6(60, 64, len(destExt)+len(fragExt)+len(l4)+len(payload), src, dst, rng)
	eth := buildEth(randMAC(rng), randMAC(rng), 0x86DD)

	raw := concatBytes(eth, ipv6, destExt, fragExt, l4, payload)
	ch := DissectEthernetFrame(raw, "IPv6 DestOpts + Fragment Header + UDP", seed)
	ch.Topic = "ipv6"
	return ch
}

func genIPv6ICMPv6NDP(rng *rand.Rand, seed int64) *PacketChallenge {
	icmpType := []uint8{135, 136}[rng.Intn(2)] // NS or NA
	icmp := make([]byte, 24)
	icmp[0] = icmpType
	icmp[1] = 0
	binary.BigEndian.PutUint16(icmp[2:4], uint16(rng.Intn(0xFFFF)))
	if icmpType == 136 {
		icmp[4] = 0x60 // Solicited + Override flags
	}
	target := [16]byte{0xfe, 0x80, 0, 0, 0, 0, 0, 0, 0x02, 0x11, 0x22, 0xff, 0xfe, 0x33, 0x44, byte(rng.Intn(200) + 1)}
	copy(icmp[8:24], target[:])

	// Source/Target Link-Layer Address NDP Option (8B: Type=1/2, Len=1, MAC=6B)
	ndpOpt := make([]byte, 8)
	ndpOpt[0] = 1
	if icmpType == 136 {
		ndpOpt[0] = 2
	}
	ndpOpt[1] = 1
	copy(ndpOpt[2:8], randMAC(rng))

	src := [16]byte{0xfe, 0x80, 0, 0, 0, 0, 0, 0, 0x02, 0xaa, 0xbb, 0xff, 0xfe, 0xcc, 0xdd, 0x01}
	dst := [16]byte{0xff, 0x02, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0x01, 0xff, 0x33, 0x44, target[15]}
	dstMAC := []byte{0x33, 0x33, 0xff, 0x33, 0x44, target[15]}
	ipv6 := buildIPv6(58, 255, len(icmp)+len(ndpOpt), src, dst, rng)
	eth := buildEth(dstMAC, randMAC(rng), 0x86DD)

	raw := concatBytes(eth, ipv6, icmp, ndpOpt)
	ch := DissectEthernetFrame(raw, "IPv6 ICMPv6 NDP (Solicited-Node Multicast)", seed)
	ch.Topic = "ipv6"
	return ch
}

func genQinQIPv4ICMP(rng *rand.Rand, seed int64) *PacketChallenge {
	outerVID := uint16([]int{100, 200, 300}[rng.Intn(3)])
	innerVID := uint16([]int{15, 25, 55, 99}[rng.Intn(4)])
	ihl := 5 + rng.Intn(2)
	icmp := make([]byte, 8)
	icmp[0] = []uint8{8, 0, 3}[rng.Intn(3)]
	icmp[1] = 0
	if icmp[0] == 3 {
		icmp[1] = []uint8{1, 3, 13}[rng.Intn(3)]
	}
	binary.BigEndian.PutUint16(icmp[4:6], uint16(rng.Intn(0xFFFF)))
	binary.BigEndian.PutUint16(icmp[6:8], uint16(rng.Intn(100)+1))
	payload := []byte("ICMP-PING-PAYLOAD-123456")

	ip := buildIPv4(ihl, 0, uint16(rng.Intn(0xFFFF)), false, false, 0, 64, 1,
		[4]byte{10, 10, 10, byte(rng.Intn(200) + 1)},
		[4]byte{10, 20, 30, byte(rng.Intn(200) + 1)},
		len(icmp)+len(payload), rng)
	eth := buildEth(randMAC(rng), randMAC(rng), 0x88A8)
	outer := buildVLAN(0, outerVID, 0x8100)
	inner := buildVLAN(0, innerVID, 0x0800)

	raw := concatBytes(eth, outer, inner, ip, icmp, payload)
	ch := DissectEthernetFrame(raw, "802.1ad QinQ Double-VLAN + IPv4 + ICMP", seed)
	ch.Topic = "vlan"
	return ch
}

func concatBytes(parts ...[]byte) []byte {
	total := 0
	for _, p := range parts {
		total += len(p)
	}
	out := make([]byte, 0, total)
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func appendUnique(list []string, v string) []string {
	for _, item := range list {
		if item == v {
			return list
		}
	}
	return append(list, v)
}

func protoName(p uint8) string {
	switch p {
	case 0:
		return "Hop-by-Hop"
	case 1:
		return "ICMP"
	case 6:
		return "TCP"
	case 17:
		return "UDP"
	case 43:
		return "Routing"
	case 44:
		return "Fragment"
	case 58:
		return "ICMPv6"
	case 60:
		return "DestOpts"
	default:
		return fmt.Sprintf("Proto-%d", p)
	}
}

func protoAliases(p uint8) []string {
	out := []string{fmt.Sprintf("%d", p), fmt.Sprintf("0x%02x", p)}
	switch p {
	case 0:
		out = append(out, "hop-by-hop", "hbh", "hopopt")
	case 1:
		out = append(out, "icmp", "icmpv4")
	case 6:
		out = append(out, "tcp")
	case 17:
		out = append(out, "udp")
	case 43:
		out = append(out, "routing")
	case 44:
		out = append(out, "fragment", "frag")
	case 58:
		out = append(out, "icmpv6", "icmp6")
	case 60:
		out = append(out, "destopts", "destination", "destination options", "dstopts")
	}
	return out
}

func icmpv6TypeName(t uint8) string {
	switch t {
	case 128:
		return "Echo Request"
	case 129:
		return "Echo Reply"
	case 133:
		return "Router Solicitation"
	case 134:
		return "Router Advertisement"
	case 135:
		return "Neighbor Solicitation"
	case 136:
		return "Neighbor Advertisement"
	default:
		return "ICMPv6"
	}
}

func tcpFlagsString(f uint8) string {
	names := []struct {
		bit  uint8
		name string
	}{
		{0x80, "CWR"},
		{0x40, "ECE"},
		{0x20, "URG"},
		{0x10, "ACK"},
		{0x08, "PSH"},
		{0x04, "RST"},
		{0x02, "SYN"},
		{0x01, "FIN"},
	}
	var out []string
	for _, n := range names {
		if f&n.bit != 0 {
			out = append(out, n.name)
		}
	}
	if len(out) == 0 {
		return "NONE"
	}
	return strings.Join(out, ",")
}

func tcpFlagAliases(f uint8) []string {
	out := []string{
		fmt.Sprintf("0x%02x", f),
		fmt.Sprintf("0x%x", f),
		fmt.Sprintf("%02x", f),
		fmt.Sprintf("%d", f),
		strings.ToLower(tcpFlagsString(f)),
	}
	// Also accept reversed flag order (e.g. "syn,ack" and "ack,syn", "psh,ack" and "ack,psh").
	parts := strings.Split(strings.ToLower(tcpFlagsString(f)), ",")
	if len(parts) == 2 {
		out = append(out, parts[1]+","+parts[0], parts[0]+"+"+parts[1], parts[1]+"+"+parts[0], parts[0]+" "+parts[1], parts[1]+" "+parts[0])
	}
	return out
}

// GradeSeams compares learner-placed byte seam offsets against the packet's
// ground-truth protocol boundaries.
type SeamGrade struct {
	Matched []int
	Missed  []int
	Extra   []int
	Passed  bool
}

func GradeSeams(placed map[int]bool, trueSeams []int) SeamGrade {
	truth := map[int]bool{}
	for _, s := range trueSeams {
		truth[s] = true
	}
	g := SeamGrade{}
	for _, s := range trueSeams {
		if placed[s] {
			g.Matched = append(g.Matched, s)
		} else {
			g.Missed = append(g.Missed, s)
		}
	}
	for s := range placed {
		if placed[s] && !truth[s] {
			g.Extra = append(g.Extra, s)
		}
	}
	sort.Ints(g.Matched)
	sort.Ints(g.Missed)
	sort.Ints(g.Extra)
	g.Passed = len(g.Missed) == 0 && len(g.Extra) == 0
	return g
}

// CheckFieldAnswer reports whether userAnswer matches any accepted answer for f.
func CheckFieldAnswer(f FieldChallenge, userAnswer string) bool {
	norm := strings.ToLower(strings.TrimSpace(userAnswer))
	norm = strings.ReplaceAll(norm, " ", "")
	for _, exp := range f.Expected {
		if norm == strings.ReplaceAll(strings.ToLower(strings.TrimSpace(exp)), " ", "") {
			return true
		}
	}
	return false
}

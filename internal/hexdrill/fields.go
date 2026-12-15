package hexdrill

import (
	"encoding/binary"
	"fmt"
	"net"
	"sort"
	"strings"
)

// FieldInfo is one decoded protocol field inside a raw frame. The Field Atlas
// uses these to show every field in the packet — offset, raw bytes, decoded
// value, matching tshark display filter, and a short explanation.
type FieldInfo struct {
	Name    string
	Layer   string
	Offset  int
	Length  int
	Tshark  string
	Value   string
	Explain string
}

// End returns the exclusive end offset of the field.
func (f FieldInfo) End() int { return f.Offset + f.Length }

// HexBytes renders the field's raw bytes as space-separated lowercase hex.
func (f FieldInfo) HexBytes(raw []byte) string {
	if f.Offset < 0 || f.Offset >= len(raw) {
		return ""
	}
	end := f.End()
	if end > len(raw) {
		end = len(raw)
	}
	return hexBytes(raw[f.Offset:end])
}

func hexBytes(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	parts := make([]string, len(b))
	for i, v := range b {
		parts[i] = fmt.Sprintf("%02x", v)
	}
	return strings.Join(parts, " ")
}

func trimHex(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	return s[:max-1] + "…"
}

// ExtractFields decodes every header field in an Ethernet frame for the Field
// Atlas. It intentionally walks the bytes independently of DissectEthernetFrame
// so the atlas remains useful on arbitrary real-world frames from a pcap.
func ExtractFields(raw []byte) []FieldInfo {
	var out []FieldInfo
	add := func(name, layer string, off, length int, tshark, value, explain string) {
		if off < 0 || length <= 0 || off >= len(raw) {
			return
		}
		if off+length > len(raw) {
			length = len(raw) - off
		}
		if length <= 0 {
			return
		}
		out = append(out, FieldInfo{
			Name:    name,
			Layer:   layer,
			Offset:  off,
			Length:  length,
			Tshark:  tshark,
			Value:   value,
			Explain: explain,
		})
	}

	if len(raw) < 14 {
		add("Frame payload", "RAW", 0, len(raw), "frame", fmt.Sprintf("%d bytes (truncated frame)", len(raw)), "Frame shorter than the 14-byte Ethernet header.")
		return out
	}

	etherType := binary.BigEndian.Uint16(raw[12:14])
	add("Destination MAC", "ETH", 0, 6, "eth.dst", formatMAC(raw[0:6]), "6-byte destination link-layer address at offset 0.")
	add("Source MAC", "ETH", 6, 6, "eth.src", formatMAC(raw[6:12]), "6-byte source link-layer address at offset 6.")
	add("EtherType", "ETH", 12, 2, "eth.type", fmt.Sprintf("0x%04X (%s)", etherType, etherTypeName(etherType)), "Identifies the next protocol: 0x0800 IPv4, 0x86DD IPv6, 0x8100/0x88A8 VLAN.")

	off := 14
	for (etherType == 0x8100 || etherType == 0x88A8) && off+4 <= len(raw) {
		tci := binary.BigEndian.Uint16(raw[off : off+2])
		pcp := (tci >> 13) & 0x7
		dei := (tci >> 12) & 0x1
		vid := tci & 0x0FFF
		nextET := binary.BigEndian.Uint16(raw[off+2 : off+4])
		tagName := "802.1Q VLAN"
		if etherType == 0x88A8 {
			tagName = "802.1ad QinQ"
		}
		add(fmt.Sprintf("%s TCI (PCP=%d DEI=%d VID=%d)", tagName, pcp, dei, vid), "VLAN", off, 2, "vlan.id", fmt.Sprintf("0x%04X -> VID %d, PCP %d, DEI %d", tci, vid, pcp, dei), "16-bit Tag Control Information: 3-bit PCP, 1-bit DEI, 12-bit VLAN ID.")
		add(fmt.Sprintf("%s Inner EtherType", tagName), "VLAN", off+2, 2, "vlan.ethertype", fmt.Sprintf("0x%04X (%s)", nextET, etherTypeName(nextET)), "EtherType that follows this 4-byte VLAN tag.")
		off += 4
		etherType = nextET
	}

	var l4Proto uint8
	hasL4 := false
	payloadStart := len(raw)

	switch etherType {
	case 0x0800:
		if off+20 <= len(raw) {
			verIHL := raw[off]
			version := verIHL >> 4
			ihl := int(verIHL & 0x0F)
			hdrLen := ihl * 4
			if hdrLen < 20 || off+hdrLen > len(raw) {
				hdrLen = min(20, len(raw)-off)
			}
			tos := raw[off+1]
			totalLen := binary.BigEndian.Uint16(raw[off+2 : off+4])
			id := binary.BigEndian.Uint16(raw[off+4 : off+6])
			flagsFrag := binary.BigEndian.Uint16(raw[off+6 : off+8])
			df := (flagsFrag & 0x4000) != 0
			mf := (flagsFrag & 0x2000) != 0
			reserved := (flagsFrag & 0x8000) != 0
			fragOffBytes := int(flagsFrag&0x1FFF) * 8
			ttl := raw[off+8]
			proto := raw[off+9]
			csum := binary.BigEndian.Uint16(raw[off+10 : off+12])

			add("Version + IHL", "IPv4", off, 1, "ip.version", fmt.Sprintf("v%d, IHL=%d (%d-byte header)", version, ihl, hdrLen), "High nibble is IP version (4); low nibble is IHL in 32-bit words, so header bytes = IHL × 4.")
			add("DSCP + ECN", "IPv4", off+1, 1, "ip.dsfield", fmt.Sprintf("0x%02X (DSCP %d, ECN %d)", tos, tos>>2, tos&0x03), "Differentiated Services field: 6-bit DSCP + 2-bit ECN.")
			add("Total Length", "IPv4", off+2, 2, "ip.len", fmt.Sprintf("%d bytes", totalLen), "Entire IPv4 datagram length (header + payload), in bytes.")
			add("Identification", "IPv4", off+4, 2, "ip.id", fmt.Sprintf("0x%04X (%d)", id, id), "16-bit datagram identifier used to group fragments.")
			add("Flags", "IPv4", off+6, 2, "ip.flags", fmt.Sprintf("reserved=%v DF=%v MF=%v", reserved, df, mf), "Top 3 bits of the flags/fragment word: bit 15 reserved, bit 14 Don't Fragment, bit 13 More Fragments.")
			add("Fragment Offset", "IPv4", off+6, 2, "ip.frag_offset", fmt.Sprintf("%d bytes (%d units)", fragOffBytes, flagsFrag&0x1FFF), "Lower 13 bits × 8 bytes gives the payload offset of this fragment.")
			add("TTL", "IPv4", off+8, 1, "ip.ttl", fmt.Sprintf("%d", ttl), "Time To Live: decremented by each router; common initial values are 64, 128, 255.")
			add("Protocol", "IPv4", off+9, 1, "ip.proto", fmt.Sprintf("%d (%s)", proto, protoName(proto)), "Next-layer protocol: 1 ICMP, 6 TCP, 17 UDP.")
			add("Header Checksum", "IPv4", off+10, 2, "ip.checksum", fmt.Sprintf("0x%04X", csum), "One's-complement checksum over the IPv4 header only.")
			add("Source IPv4", "IPv4", off+12, 4, "ip.src", net.IP(raw[off+12:off+16]).String(), "32-bit source address.")
			add("Destination IPv4", "IPv4", off+16, 4, "ip.dst", net.IP(raw[off+16:off+20]).String(), "32-bit destination address.")
			if hdrLen > 20 {
				add("IPv4 Options", "IPv4", off+20, hdrLen-20, "ip.opt", fmt.Sprintf("%d bytes", hdrLen-20), "Optional header extensions; IHL > 5 signals their presence.")
			}
			off += hdrLen
			if fragOffBytes == 0 {
				l4Proto = proto
				hasL4 = true
			}
		}

	case 0x86DD:
		if off+40 <= len(raw) {
			vtf := binary.BigEndian.Uint32(raw[off : off+4])
			version := vtf >> 28
			tclass := (vtf >> 20) & 0xFF
			flow := vtf & 0xFFFFF
			plen := binary.BigEndian.Uint16(raw[off+4 : off+6])
			nextHdr := raw[off+6]
			hopLimit := raw[off+7]

			add("Version", "IPv6", off, 4, "ipv6.version", fmt.Sprintf("v%d, TC=0x%02X, Flow=0x%05X", version, tclass, flow), "First 4 bytes pack version (6), traffic class, and 20-bit flow label.")
			add("Payload Length", "IPv6", off+4, 2, "ipv6.plen", fmt.Sprintf("%d bytes", plen), "Length of everything after the fixed 40-byte header, including extension headers.")
			add("Next Header", "IPv6", off+6, 1, "ipv6.nxt", fmt.Sprintf("%d (%s)", nextHdr, protoName(nextHdr)), "First next-header value; may name an extension header rather than TCP/UDP.")
			add("Hop Limit", "IPv6", off+7, 1, "ipv6.hlim", fmt.Sprintf("%d", hopLimit), "IPv6 equivalent of TTL; decremented per hop.")
			add("Source IPv6", "IPv6", off+8, 16, "ipv6.src", net.IP(raw[off+8:off+24]).String(), "128-bit source address.")
			add("Destination IPv6", "IPv6", off+24, 16, "ipv6.dst", net.IP(raw[off+24:off+40]).String(), "128-bit destination address.")
			off += 40

			isNonZeroFrag := false
			for off < len(raw) {
				switch nextHdr {
				case 0, 43, 60:
					if off+2 > len(raw) {
						goto doneIPv6
					}
					nxt := raw[off]
					extUnits := int(raw[off+1])
					extBytes := (extUnits + 1) * 8
					if off+extBytes > len(raw) {
						extBytes = len(raw) - off
					}
					extName := protoName(nextHdr)
					filter := map[uint8]string{0: "ipv6.hopopts", 43: "ipv6.routing", 60: "ipv6.dstopts"}[nextHdr]
					add(extName+" Next Header", "EXT", off, 1, filter+".nxt", fmt.Sprintf("%d (%s)", nxt, protoName(nxt)), "Next Header field of the extension header.")
					add(extName+" Header Ext Len", "EXT", off+1, 1, filter+".len", fmt.Sprintf("%d -> (%d+1)*8 = %d bytes", extUnits, extUnits, extBytes), "Length in 8-octet units, not counting the first 8 bytes.")
					if extBytes > 2 {
						add(extName+" Options / Padding", "EXT", off+2, extBytes-2, filter, fmt.Sprintf("%d bytes", extBytes-2), "Option TLVs / padding carried inside the extension header.")
					}
					off += extBytes
					nextHdr = nxt
				case 44:
					if off+8 > len(raw) {
						goto doneIPv6
					}
					nxt := raw[off]
					offFlag := binary.BigEndian.Uint16(raw[off+2 : off+4])
					fragOffBytes := int(offFlag>>3) * 8
					mFlag := (offFlag & 0x0001) != 0
					ident := binary.BigEndian.Uint32(raw[off+4 : off+8])
					add("Fragment Next Header", "FRAG6", off, 1, "ipv6.fraghdr.nxt", fmt.Sprintf("%d (%s)", nxt, protoName(nxt)), "Protocol header after the 8-byte fragment header.")
					add("Fragment Offset", "FRAG6", off+2, 2, "ipv6.fraghdr.offset", fmt.Sprintf("%d bytes (%d units)", fragOffBytes, offFlag>>3), "Upper 13 bits (after the 2 reserved bits) × 8 bytes.")
					add("Fragment More Flag", "FRAG6", off+3, 1, "ipv6.fraghdr.more", fmt.Sprintf("%v", mFlag), "Low bit of the offset word: 1 means more fragments follow.")
					add("Fragment Identification", "FRAG6", off+4, 4, "ipv6.fraghdr.ident", fmt.Sprintf("0x%08X", ident), "32-bit fragment identification value.")
					off += 8
					nextHdr = nxt
					if fragOffBytes > 0 {
						isNonZeroFrag = true
						goto doneIPv6
					}
				default:
					goto doneIPv6
				}
			}
		doneIPv6:
			if !isNonZeroFrag {
				l4Proto = nextHdr
				hasL4 = true
			}
		}
	}

	if hasL4 && off < len(raw) {
		switch l4Proto {
		case 6:
			if off+20 <= len(raw) {
				srcPort := binary.BigEndian.Uint16(raw[off : off+2])
				dstPort := binary.BigEndian.Uint16(raw[off+2 : off+4])
				seq := binary.BigEndian.Uint32(raw[off+4 : off+8])
				ack := binary.BigEndian.Uint32(raw[off+8 : off+12])
				dataOffNibble := int(raw[off+12] >> 4)
				hdrLen := dataOffNibble * 4
				if hdrLen < 20 || off+hdrLen > len(raw) {
					hdrLen = min(20, len(raw)-off)
				}
				flags := raw[off+13]
				window := binary.BigEndian.Uint16(raw[off+14 : off+16])
				csum := binary.BigEndian.Uint16(raw[off+16 : off+18])
				urgent := binary.BigEndian.Uint16(raw[off+18 : off+20])

				add("Source Port", "TCP", off, 2, "tcp.srcport", fmt.Sprintf("%d", srcPort), "16-bit source port.")
				add("Destination Port", "TCP", off+2, 2, "tcp.dstport", fmt.Sprintf("%d", dstPort), "16-bit destination port.")
				add("Sequence Number", "TCP", off+4, 4, "tcp.seq", fmt.Sprintf("%d", seq), "32-bit sequence number of the first payload byte.")
				add("Acknowledgment Number", "TCP", off+8, 4, "tcp.ack", fmt.Sprintf("%d", ack), "32-bit ACK number, meaningful when the ACK flag is set.")
				add("Data Offset + Reserved", "TCP", off+12, 1, "tcp.hdr_len", fmt.Sprintf("DataOff=%d -> %d bytes (NS=%d)", dataOffNibble, hdrLen, (raw[off+12]>>0)&1), "High nibble × 4 = TCP header length in bytes; low nibble holds reserved bits + NS.")
				add("Flags", "TCP", off+13, 1, "tcp.flags", fmt.Sprintf("0x%02X (%s)", flags, tcpFlagsString(flags)), "Control bits: CWR ECE URG ACK PSH RST SYN FIN.")
				add("Window Size", "TCP", off+14, 2, "tcp.window_size_value", fmt.Sprintf("%d", window), "Advertised receive window (before any window scaling).")
				add("Checksum", "TCP", off+16, 2, "tcp.checksum", fmt.Sprintf("0x%04X", csum), "16-bit checksum over pseudo-header + TCP segment.")
				add("Urgent Pointer", "TCP", off+18, 2, "tcp.urgent_pointer", fmt.Sprintf("%d", urgent), "Points to urgent data when URG is set.")
				parseTCPOptions(raw, off+20, off+hdrLen, add)
				off += hdrLen
			}

		case 17:
			if off+8 <= len(raw) {
				srcPort := binary.BigEndian.Uint16(raw[off : off+2])
				dstPort := binary.BigEndian.Uint16(raw[off+2 : off+4])
				udpLen := binary.BigEndian.Uint16(raw[off+4 : off+6])
				csum := binary.BigEndian.Uint16(raw[off+6 : off+8])
				add("Source Port", "UDP", off, 2, "udp.srcport", fmt.Sprintf("%d", srcPort), "16-bit source port.")
				add("Destination Port", "UDP", off+2, 2, "udp.dstport", fmt.Sprintf("%d", dstPort), "16-bit destination port.")
				add("Length", "UDP", off+4, 2, "udp.length", fmt.Sprintf("%d bytes", udpLen), "UDP header + payload length in bytes.")
				add("Checksum", "UDP", off+6, 2, "udp.checksum", fmt.Sprintf("0x%04X", csum), "16-bit checksum over pseudo-header + UDP datagram.")
				off += 8
			}

		case 1:
			if off+8 <= len(raw) {
				icmpType, icmpCode := raw[off], raw[off+1]
				csum := binary.BigEndian.Uint16(raw[off+2 : off+4])
				add("Type", "ICMP", off, 1, "icmp.type", fmt.Sprintf("%d (%s)", icmpType, icmpv4TypeName(icmpType)), "ICMPv4 message type.")
				add("Code", "ICMP", off+1, 1, "icmp.code", fmt.Sprintf("%d", icmpCode), "Sub-type refining the ICMP type.")
				add("Checksum", "ICMP", off+2, 2, "icmp.checksum", fmt.Sprintf("0x%04X", csum), "16-bit ICMP checksum.")
				add("Rest of Header", "ICMP", off+4, 4, "icmp.rest", hexBytes(raw[off+4:off+8]), "Echo identifier/sequence or unused/next-hop MTU depending on type.")
				off += 8
			}

		case 58:
			if off+4 <= len(raw) {
				icmpType, icmpCode := raw[off], raw[off+1]
				csum := binary.BigEndian.Uint16(raw[off+2 : off+4])
				hdrLen := 8
				switch icmpType {
				case 135, 136:
					hdrLen = 24
				case 134:
					hdrLen = 16
				}
				if off+hdrLen > len(raw) {
					hdrLen = len(raw) - off
				}
				add("Type", "ICMP6", off, 1, "icmpv6.type", fmt.Sprintf("%d (%s)", icmpType, icmpv6TypeName(icmpType)), "ICMPv6 message type.")
				add("Code", "ICMP6", off+1, 1, "icmpv6.code", fmt.Sprintf("%d", icmpCode), "Sub-type refining the ICMPv6 type.")
				add("Checksum", "ICMP6", off+2, 2, "icmpv6.checksum", fmt.Sprintf("0x%04X", csum), "16-bit ICMPv6 checksum (includes IPv6 pseudo-header).")
				if hdrLen >= 8 {
					add("Message Body", "ICMP6", off+4, min(4, hdrLen-4), "icmpv6.rest", hexBytes(raw[off+4:off+min(8, hdrLen)]), "Type-specific flags / reserved bytes.")
				}
				if (icmpType == 135 || icmpType == 136) && hdrLen >= 24 {
					add("Target Address", "ICMP6", off+8, 16, "icmpv6.ndp.target", net.IP(raw[off+8:off+24]).String(), "128-bit target address being solicited or advertised.")
				} else if icmpType == 134 && hdrLen >= 16 {
					add("Router Advertisement Body", "ICMP6", off+4, 12, "icmpv6.ra", hexBytes(raw[off+4:off+16]), "NDP Router Advertisement flags, lifetime, and reachability values.")
				}
				off += hdrLen
			}
		}
	}

	if off < len(raw) {
		payloadStart = off
		layer := "DATA"
		if etherType == 0x86DD && l4Proto == 58 {
			layer = "DATA"
			add("NDP Options", "DATA", off, len(raw)-off, "icmpv6.opt", fmt.Sprintf("%d bytes", len(raw)-off), "Neighbor Discovery option TLVs (e.g. Source/Target Link-Layer Address).")
		} else {
			add("Payload", "DATA", off, len(raw)-off, "data.data", fmt.Sprintf("%d bytes: %s", len(raw)-off, previewASCII(raw[off:])), "Remaining bytes after the parsed headers.")
		}
		_ = layer
	}
	if payloadStart > len(raw) {
		payloadStart = len(raw)
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Offset != out[j].Offset {
			return out[i].Offset < out[j].Offset
		}
		return out[i].Length > out[j].Length
	})
	return out
}

func parseTCPOptions(raw []byte, start, end int, add func(name, layer string, off, length int, tshark, value, explain string)) {
	if end > len(raw) {
		end = len(raw)
	}
	off := start
	for off < end {
		kind := raw[off]
		switch kind {
		case 0: // EOL
			add("TCP Option EOL", "TCP", off, 1, "tcp.options", "End of Option List (kind 0)", "Signals the end of the TCP options list; remaining option bytes are padding.")
			return
		case 1: // NOP
			add("TCP Option NOP", "TCP", off, 1, "tcp.options", "NOP (kind 1)", "One-byte padding used to align later options.")
			off++
		default:
			if off+1 >= end {
				add("TCP Option (truncated)", "TCP", off, end-off, "tcp.options", fmt.Sprintf("kind %d (truncated)", kind), "Option header is truncated before its length byte.")
				return
			}
			optLen := int(raw[off+1])
			if optLen < 2 || off+optLen > end {
				add(fmt.Sprintf("TCP Option kind %d", kind), "TCP", off, 1, "tcp.options", fmt.Sprintf("kind %d, bad length %d", kind, optLen), "Malformed or truncated TCP option.")
				return
			}
			body := raw[off+2 : off+optLen]
			switch kind {
			case 2:
				if len(body) >= 2 {
					mss := binary.BigEndian.Uint16(body[:2])
					add("TCP MSS", "TCP", off+2, 2, "tcp.options.mss_val", fmt.Sprintf("%d bytes", mss), "Maximum Segment Size option (kind 2, len 4): largest TCP payload a host accepts.")
				}
			case 3:
				if len(body) >= 1 {
					add("TCP Window Scale", "TCP", off+2, 1, "tcp.options.wscale.shift", fmt.Sprintf("shift %d (multiplier ×%d)", body[0], 1<<min(int(body[0]), 14)), "Window Scale option (kind 3, len 3): receive window is shifted left by this count.")
				}
			case 4:
				add("TCP SACK Permitted", "TCP", off, optLen, "tcp.options.sack_perm", "present (kind 4, len 2)", "Selective ACK Permitted option: both sides may use SACK blocks.")
			case 5:
				add("TCP SACK Blocks", "TCP", off+2, optLen-2, "tcp.options.sack", fmt.Sprintf("%d bytes of block edges", optLen-2), "Selective ACK option carrying pairs of 32-bit sequence numbers.")
			case 8:
				if len(body) >= 8 {
					tsval := binary.BigEndian.Uint32(body[:4])
					tsecr := binary.BigEndian.Uint32(body[4:8])
					add("TCP Timestamps TSval", "TCP", off+2, 4, "tcp.options.timestamp.tsval", fmt.Sprintf("%d", tsval), "Timestamp value clock from sender (kind 8, len 10).")
					add("TCP Timestamps TSecr", "TCP", off+6, 4, "tcp.options.timestamp.tsecr", fmt.Sprintf("%d", tsecr), "Echoed timestamp value from the peer.")
				}
			default:
				add(fmt.Sprintf("TCP Option kind %d", kind), "TCP", off, optLen, "tcp.options", fmt.Sprintf("%s (kind %d, len %d)", trimHex(hexBytes(raw[off:off+optLen]), 32), kind, optLen), "Unknown TCP option kind; decoded as kind/length/value.")
			}
			off += optLen
		}
	}
}

func formatMAC(b []byte) string {
	if len(b) < 6 {
		return hexBytes(b)
	}
	parts := make([]string, 6)
	for i := 0; i < 6; i++ {
		parts[i] = fmt.Sprintf("%02x", b[i])
	}
	return strings.Join(parts, ":")
}

func etherTypeName(et uint16) string {
	switch et {
	case 0x0800:
		return "IPv4"
	case 0x86DD:
		return "IPv6"
	case 0x8100:
		return "802.1Q VLAN"
	case 0x88A8:
		return "802.1ad QinQ"
	case 0x0806:
		return "ARP"
	default:
		return "Unknown"
	}
}

func icmpv4TypeName(t uint8) string {
	switch t {
	case 0:
		return "Echo Reply"
	case 3:
		return "Destination Unreachable"
	case 8:
		return "Echo Request"
	case 11:
		return "Time Exceeded"
	default:
		return "ICMP"
	}
}

func previewASCII(b []byte) string {
	var sb strings.Builder
	for _, c := range b {
		if c >= 0x20 && c <= 0x7e {
			sb.WriteByte(c)
		} else {
			sb.WriteByte('.')
		}
		if sb.Len() >= 28 {
			sb.WriteString("…")
			break
		}
	}
	return sb.String()
}

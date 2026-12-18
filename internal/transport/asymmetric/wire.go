package asymmetric

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
)

const (
	protoTCP uint8 = 6
	protoUDP uint8 = 17

	ipv4HeaderLen = 20
	udpHeaderLen  = 8
	tcpHeaderLen  = 20

	tcpFlagSYN uint8 = 0x02
	tcpFlagACK uint8 = 0x10
	tcpFlagPSH uint8 = 0x08
)

// BuildIPv4UDP constructs a complete IPv4 + UDP packet with valid RFC 1071 checksums.
func BuildIPv4UDP(srcIP, dstIP net.IP, srcPort, dstPort uint16, ttl uint8, ipID uint16, payload []byte) ([]byte, error) {
	return BuildIPv4UDPInto(nil, srcIP, dstIP, srcPort, dstPort, ttl, ipID, payload)
}

// BuildIPv4UDPInto writes an IPv4 + UDP packet directly into dst when cap(dst) is large enough.
func BuildIPv4UDPInto(dst []byte, srcIP, dstIP net.IP, srcPort, dstPort uint16, ttl uint8, ipID uint16, payload []byte) ([]byte, error) {
	s4 := srcIP.To4()
	d4 := dstIP.To4()
	if s4 == nil || d4 == nil {
		return nil, errors.New("BuildIPv4UDP requires valid IPv4 source and destination addresses")
	}
	udpLen := udpHeaderLen + len(payload)
	totalLen := ipv4HeaderLen + udpLen
	if totalLen > 65535 {
		return nil, fmt.Errorf("UDP packet total length %d exceeds IPv4 limit", totalLen)
	}
	if ttl == 0 {
		ttl = DefaultTTL
	}

	var pkt []byte
	if cap(dst) >= totalLen {
		pkt = dst[:totalLen]
		clear(pkt[:ipv4HeaderLen+udpHeaderLen])
	} else {
		pkt = make([]byte, totalLen)
	}

	// IPv4 header
	pkt[0] = (4 << 4) | 5 // Version 4, IHL 5 (20 bytes)
	pkt[1] = 0            // DSCP/ECN
	binary.BigEndian.PutUint16(pkt[2:4], uint16(totalLen))
	binary.BigEndian.PutUint16(pkt[4:6], ipID)
	binary.BigEndian.PutUint16(pkt[6:8], 0x4000) // Don't Fragment (DF)
	pkt[8] = ttl
	pkt[9] = protoUDP
	copy(pkt[12:16], s4)
	copy(pkt[16:20], d4)
	binary.BigEndian.PutUint16(pkt[10:12], internetChecksum(pkt[:ipv4HeaderLen]))

	// UDP header
	udp := pkt[ipv4HeaderLen:]
	binary.BigEndian.PutUint16(udp[0:2], srcPort)
	binary.BigEndian.PutUint16(udp[2:4], dstPort)
	binary.BigEndian.PutUint16(udp[4:6], uint16(udpLen))
	copy(udp[udpHeaderLen:], payload)

	csum := transportChecksum(s4, d4, protoUDP, udp)
	if csum == 0 {
		csum = 0xffff
	}
	binary.BigEndian.PutUint16(udp[6:8], csum)
	return pkt, nil
}

// BuildIPv4FakeTCP constructs a stateless IPv4 + TCP (PSH+ACK) segment carrying payload
// with valid IPv4 and TCP pseudo-header checksums.
func BuildIPv4FakeTCP(srcIP, dstIP net.IP, srcPort, dstPort uint16, ttl uint8, ipID uint16, seq, ack uint32, payload []byte) ([]byte, error) {
	return BuildIPv4FakeTCPInto(nil, srcIP, dstIP, srcPort, dstPort, ttl, ipID, seq, ack, payload)
}

// BuildIPv4FakeTCPInto writes a stateless IPv4 + TCP (PSH+ACK) segment directly into dst
// when cap(dst) is large enough, avoiding per-packet heap allocations.
func BuildIPv4FakeTCPInto(dst []byte, srcIP, dstIP net.IP, srcPort, dstPort uint16, ttl uint8, ipID uint16, seq, ack uint32, payload []byte) ([]byte, error) {
	return buildIPv4FakeTCPFlagsInto(dst, srcIP, dstIP, srcPort, dstPort, ttl, ipID, seq, ack, tcpFlagPSH|tcpFlagACK, payload)
}

// BuildIPv4FakeTCPSYN constructs a stateless IPv4 + TCP SYN probe segment carrying payload.
func BuildIPv4FakeTCPSYN(srcIP, dstIP net.IP, srcPort, dstPort uint16, ttl uint8, ipID uint16, seq uint32, payload []byte) ([]byte, error) {
	return buildIPv4FakeTCPFlagsInto(nil, srcIP, dstIP, srcPort, dstPort, ttl, ipID, seq, 0, tcpFlagSYN, payload)
}

// BuildIPv4FakeTCPSYNInto writes a stateless IPv4 + TCP SYN segment directly into dst.
func BuildIPv4FakeTCPSYNInto(dst []byte, srcIP, dstIP net.IP, srcPort, dstPort uint16, ttl uint8, ipID uint16, seq uint32, payload []byte) ([]byte, error) {
	return buildIPv4FakeTCPFlagsInto(dst, srcIP, dstIP, srcPort, dstPort, ttl, ipID, seq, 0, tcpFlagSYN, payload)
}

func buildIPv4FakeTCPFlagsInto(dst []byte, srcIP, dstIP net.IP, srcPort, dstPort uint16, ttl uint8, ipID uint16, seq, ack uint32, flags uint8, payload []byte) ([]byte, error) {
	s4 := srcIP.To4()
	d4 := dstIP.To4()
	if s4 == nil || d4 == nil {
		return nil, errors.New("BuildIPv4FakeTCP requires valid IPv4 source and destination addresses")
	}
	tcpLen := tcpHeaderLen + len(payload)
	totalLen := ipv4HeaderLen + tcpLen
	if totalLen > 65535 {
		return nil, fmt.Errorf("Fake-TCP packet total length %d exceeds IPv4 limit", totalLen)
	}
	if ttl == 0 {
		ttl = DefaultTTL
	}

	var pkt []byte
	if cap(dst) >= totalLen {
		pkt = dst[:totalLen]
		clear(pkt[:ipv4HeaderLen+tcpHeaderLen])
	} else {
		pkt = make([]byte, totalLen)
	}

	// IPv4 header
	pkt[0] = (4 << 4) | 5
	pkt[1] = 0
	binary.BigEndian.PutUint16(pkt[2:4], uint16(totalLen))
	binary.BigEndian.PutUint16(pkt[4:6], ipID)
	binary.BigEndian.PutUint16(pkt[6:8], 0x4000) // DF
	pkt[8] = ttl
	pkt[9] = protoTCP
	copy(pkt[12:16], s4)
	copy(pkt[16:20], d4)
	binary.BigEndian.PutUint16(pkt[10:12], internetChecksum(pkt[:ipv4HeaderLen]))

	// TCP header (20 bytes, configurable flags, window 65535)
	tcp := pkt[ipv4HeaderLen:]
	binary.BigEndian.PutUint16(tcp[0:2], srcPort)
	binary.BigEndian.PutUint16(tcp[2:4], dstPort)
	binary.BigEndian.PutUint32(tcp[4:8], seq)
	binary.BigEndian.PutUint32(tcp[8:12], ack)
	tcp[12] = 5 << 4 // Data offset = 5 (20 bytes)
	tcp[13] = flags
	binary.BigEndian.PutUint16(tcp[14:16], 65535)
	copy(tcp[tcpHeaderLen:], payload)

	csum := transportChecksum(s4, d4, protoTCP, tcp)
	binary.BigEndian.PutUint16(tcp[16:18], csum)
	return pkt, nil
}

// ParseIPv4Packet validates an incoming raw IPv4 packet for expectedProto and expectedDstPort
// and returns the source IP, source port, and inner transport payload slice.
func ParseIPv4Packet(raw []byte, expectedProto uint8, expectedDstPort uint16) (net.IP, uint16, []byte, bool) {
	if len(raw) < ipv4HeaderLen {
		return nil, 0, nil, false
	}
	if raw[0]>>4 != 4 {
		return nil, 0, nil, false
	}
	ihl := int(raw[0]&0x0f) * 4
	if ihl < ipv4HeaderLen || len(raw) < ihl {
		return nil, 0, nil, false
	}
	totalLen := int(binary.BigEndian.Uint16(raw[2:4]))
	if totalLen < ihl || totalLen > len(raw) {
		return nil, 0, nil, false
	}
	if raw[9] != expectedProto {
		return nil, 0, nil, false
	}
	srcIP := make(net.IP, 4)
	copy(srcIP, raw[12:16])

	l4 := raw[ihl:totalLen]
	switch expectedProto {
	case protoUDP:
		if len(l4) < udpHeaderLen {
			return nil, 0, nil, false
		}
		srcPort := binary.BigEndian.Uint16(l4[0:2])
		dstPort := binary.BigEndian.Uint16(l4[2:4])
		if dstPort != expectedDstPort {
			return nil, 0, nil, false
		}
		udpLen := int(binary.BigEndian.Uint16(l4[4:6]))
		if udpLen < udpHeaderLen || udpLen > len(l4) {
			return nil, 0, nil, false
		}
		return srcIP, srcPort, l4[udpHeaderLen:udpLen], true

	case protoTCP:
		if len(l4) < tcpHeaderLen {
			return nil, 0, nil, false
		}
		srcPort := binary.BigEndian.Uint16(l4[0:2])
		dstPort := binary.BigEndian.Uint16(l4[2:4])
		if dstPort != expectedDstPort {
			return nil, 0, nil, false
		}
		dataOff := int(l4[12]>>4) * 4
		if dataOff < tcpHeaderLen || dataOff > len(l4) {
			return nil, 0, nil, false
		}
		return srcIP, srcPort, l4[dataOff:], true

	default:
		return nil, 0, nil, false
	}
}

func internetChecksum(data []byte) uint16 {
	var sum uint32
	n := len(data)
	for i := 0; i+1 < n; i += 2 {
		sum += uint32(binary.BigEndian.Uint16(data[i : i+2]))
	}
	if n%2 == 1 {
		sum += uint32(data[n-1]) << 8
	}
	for (sum >> 16) != 0 {
		sum = (sum & 0xffff) + (sum >> 16)
	}
	return ^uint16(sum)
}

func transportChecksum(srcIP, dstIP []byte, proto uint8, segment []byte) uint16 {
	var sum uint32
	sum += uint32(binary.BigEndian.Uint16(srcIP[0:2]))
	sum += uint32(binary.BigEndian.Uint16(srcIP[2:4]))
	sum += uint32(binary.BigEndian.Uint16(dstIP[0:2]))
	sum += uint32(binary.BigEndian.Uint16(dstIP[2:4]))
	sum += uint32(proto)
	sum += uint32(len(segment))

	n := len(segment)
	for i := 0; i+1 < n; i += 2 {
		sum += uint32(binary.BigEndian.Uint16(segment[i : i+2]))
	}
	if n%2 == 1 {
		sum += uint32(segment[n-1]) << 8
	}
	for (sum >> 16) != 0 {
		sum = (sum & 0xffff) + (sum >> 16)
	}
	return ^uint16(sum)
}

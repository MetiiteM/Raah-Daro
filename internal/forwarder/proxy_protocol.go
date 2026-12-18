package forwarder

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"strings"
)

const (
	// ProxyProtocolNone disables PROXY protocol headers on forwarded connections.
	ProxyProtocolNone = ""
	ProxyProtocolV1   = "v1"
	// ProxyProtocolV2 enables HAProxy binary PROXY protocol v2 headers on forwarded TCP streams.
	ProxyProtocolV2 = "v2"

	proxyV2VersionCmdProxy byte = 0x21
	proxyV2VersionCmdLocal byte = 0x20

	proxyV2FamUnspec     byte = 0x00
	proxyV2FamTCPv4      byte = 0x11
	proxyV2FamUDPv4      byte = 0x12
	proxyV2FamTCPv6      byte = 0x21
	proxyV2FamUDPv6      byte = 0x22
	proxyV2HeaderMinLen       = 16
	proxyV2IPv4AddrBytes      = 12
	proxyV2IPv6AddrBytes      = 36
)

var proxyV2Signature = [12]byte{0x0D, 0x0A, 0x0D, 0x0A, 0x00, 0x0D, 0x0A, 0x51, 0x55, 0x49, 0x54, 0x0A}

// NormalizeProxyProtocol validates and canonicalizes a proxy_protocol config setting.
func NormalizeProxyProtocol(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "none", "off", "false":
		return ProxyProtocolNone, nil
	case "v1":
		return ProxyProtocolV1, nil
	case "v2", "proxy_v2", "proxy-v2":
		return ProxyProtocolV2, nil
	default:
		return "", fmt.Errorf("unsupported proxy_protocol %q (expected off, v1 or v2)", raw)
	}
}

// EncodeProxyV2TCP builds a binary HAProxy PROXY Protocol v2 header for a proxied TCP connection.
// If clientAddr is not a valid IP:port (for instance in-memory pipes), a valid 16-byte v2 LOCAL header is returned.
func EncodeProxyV2TCP(clientAddr, destAddr string) []byte {
	src, srcOK := parseNormalizedAddrPort(clientAddr)
	dst, dstOK := parseNormalizedAddrPort(destAddr)

	if !srcOK {
		hdr := make([]byte, proxyV2HeaderMinLen)
		copy(hdr[:12], proxyV2Signature[:])
		hdr[12] = proxyV2VersionCmdLocal
		hdr[13] = proxyV2FamUnspec
		binary.BigEndian.PutUint16(hdr[14:16], 0)
		return hdr
	}

	if !dstOK {
		if src.Addr().Is4() {
			dst = netip.AddrPortFrom(netip.IPv4Unspecified(), 0)
		} else {
			dst = netip.AddrPortFrom(netip.IPv6Unspecified(), 0)
		}
	}

	// Both endpoints pure IPv4 -> compact 12-byte AF_INET payload
	if src.Addr().Is4() && dst.Addr().Is4() {
		hdr := make([]byte, proxyV2HeaderMinLen+proxyV2IPv4AddrBytes)
		copy(hdr[:12], proxyV2Signature[:])
		hdr[12] = proxyV2VersionCmdProxy
		hdr[13] = proxyV2FamTCPv4
		binary.BigEndian.PutUint16(hdr[14:16], proxyV2IPv4AddrBytes)

		s4 := src.Addr().As4()
		d4 := dst.Addr().As4()
		copy(hdr[16:20], s4[:])
		copy(hdr[20:24], d4[:])
		binary.BigEndian.PutUint16(hdr[24:26], src.Port())
		binary.BigEndian.PutUint16(hdr[26:28], dst.Port())
		return hdr
	}

	// IPv6 or dual-stack mixed v4/v6 -> 36-byte AF_INET6 payload using canonical ::ffff:a.b.c.d mapping
	hdr := make([]byte, proxyV2HeaderMinLen+proxyV2IPv6AddrBytes)
	copy(hdr[:12], proxyV2Signature[:])
	hdr[12] = proxyV2VersionCmdProxy
	hdr[13] = proxyV2FamTCPv6
	binary.BigEndian.PutUint16(hdr[14:16], proxyV2IPv6AddrBytes)

	s16 := src.Addr().As16()
	d16 := dst.Addr().As16()
	copy(hdr[16:32], s16[:])
	copy(hdr[32:48], d16[:])
	binary.BigEndian.PutUint16(hdr[48:50], src.Port())
	binary.BigEndian.PutUint16(hdr[50:52], dst.Port())
	return hdr
}

// ParsedProxyV2 represents a decoded PROXY Protocol v2 header (primarily used by tests and diagnostics).
type ParsedProxyV2 struct {
	IsLocal   bool
	Family    byte
	Protocol  byte
	Src       netip.AddrPort
	Dst       netip.AddrPort
	HeaderLen int
}

// ReadProxyV2Header parses a binary PROXY Protocol v2 header from r (discarding unknown TLV extensions cleanly).
func ReadProxyV2Header(r io.Reader) (ParsedProxyV2, error) {
	var base [proxyV2HeaderMinLen]byte
	if _, err := io.ReadFull(r, base[:]); err != nil {
		return ParsedProxyV2{}, err
	}
	if string(base[:12]) != string(proxyV2Signature[:]) {
		return ParsedProxyV2{}, errors.New("invalid PROXY v2 signature")
	}
	verCmd := base[12]
	if verCmd>>4 != 0x2 {
		return ParsedProxyV2{}, fmt.Errorf("unsupported PROXY version %d", verCmd>>4)
	}
	cmd := verCmd & 0x0F
	if cmd != 0x0 && cmd != 0x1 {
		return ParsedProxyV2{}, fmt.Errorf("unsupported PROXY v2 command 0x%x", cmd)
	}

	famProto := base[13]
	fam := famProto >> 4
	proto := famProto & 0x0F
	payloadLen := int(binary.BigEndian.Uint16(base[14:16]))
	if payloadLen > 4096 {
		return ParsedProxyV2{}, fmt.Errorf("PROXY v2 payload too large: %d", payloadLen)
	}

	payload := make([]byte, payloadLen)
	if payloadLen > 0 {
		if _, err := io.ReadFull(r, payload); err != nil {
			return ParsedProxyV2{}, err
		}
	}

	out := ParsedProxyV2{
		IsLocal:   cmd == 0x0,
		Family:    fam,
		Protocol:  proto,
		HeaderLen: proxyV2HeaderMinLen + payloadLen,
	}
	if cmd == 0x0 || fam == 0x0 {
		return out, nil
	}

	switch fam {
	case 0x1: // AF_INET
		if len(payload) < proxyV2IPv4AddrBytes {
			return ParsedProxyV2{}, errors.New("truncated IPv4 PROXY v2 address block")
		}
		var s4, d4 [4]byte
		copy(s4[:], payload[0:4])
		copy(d4[:], payload[4:8])
		sPort := binary.BigEndian.Uint16(payload[8:10])
		dPort := binary.BigEndian.Uint16(payload[10:12])
		out.Src = netip.AddrPortFrom(netip.AddrFrom4(s4), sPort)
		out.Dst = netip.AddrPortFrom(netip.AddrFrom4(d4), dPort)
	case 0x2: // AF_INET6
		if len(payload) < proxyV2IPv6AddrBytes {
			return ParsedProxyV2{}, errors.New("truncated IPv6 PROXY v2 address block")
		}
		var s16, d16 [16]byte
		copy(s16[:], payload[0:16])
		copy(d16[:], payload[16:32])
		sPort := binary.BigEndian.Uint16(payload[32:34])
		dPort := binary.BigEndian.Uint16(payload[34:36])
		out.Src = netip.AddrPortFrom(netip.AddrFrom16(s16).Unmap(), sPort)
		out.Dst = netip.AddrPortFrom(netip.AddrFrom16(d16).Unmap(), dPort)
	default:
		return ParsedProxyV2{}, fmt.Errorf("unsupported PROXY v2 address family 0x%x", fam)
	}

	return out, nil
}

func parseNormalizedAddrPort(raw string) (netip.AddrPort, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return netip.AddrPort{}, false
	}
	ap, err := netip.ParseAddrPort(s)
	if err != nil {
		return netip.AddrPort{}, false
	}
	addr := ap.Addr().WithZone("").Unmap()
	if !addr.IsValid() {
		return netip.AddrPort{}, false
	}
	return netip.AddrPortFrom(addr, ap.Port()), true
}

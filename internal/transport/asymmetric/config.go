package asymmetric

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

// WireProfile selects the Layer-4 outer header encapsulation for asymmetric L3 packets.
type WireProfile string

const (
	// WireProfileUDP encapsulates encrypted QUIC datagrams inside raw IPv4/UDP packets.
	WireProfileUDP WireProfile = "udp"

	// WireProfileFakeTCP encapsulates encrypted QUIC datagrams inside stateless
	// IPv4/TCP (PSH+ACK) segments for networks where UDP is filtered before TCP.
	WireProfileFakeTCP WireProfile = "fake-tcp"
)

const (
	DefaultTTL          = 64
	DefaultMTU          = 1350
	DefaultSocketBuffer = 4 * 1024 * 1024
	DefaultCooldown     = 15 * time.Second
	DefaultMaxFailures  = 3
	maxExpandedIPs      = 4096
)

// Config configures a peer-bound asymmetric L3 PacketConn for emergency tunnel transport.
// Destination traffic is strictly locked to PeerAddr; SourceIPs may be empty for one-way
// asymmetric mode (using the host's real local IPv4 address on outbound packets).
type Config struct {
	LocalAddr       string      `json:"local_addr" yaml:"local_addr"`
	PeerAddr        string      `json:"peer_addr" yaml:"peer_addr"`
	ReturnAddr      string      `json:"return_addr,omitempty" yaml:"return_addr,omitempty"`
	SourceIPs       []string    `json:"source_ips,omitempty" yaml:"source_ips,omitempty"`
	WireProfile     WireProfile `json:"wire_profile,omitempty" yaml:"wire_profile,omitempty"`
	ObfsKey         string      `json:"obfs_key,omitempty" yaml:"obfs_key,omitempty"`
	PadMax          int         `json:"pad_max,omitempty" yaml:"pad_max,omitempty"`
	FECGroup        int
	Interface       string        `json:"interface,omitempty" yaml:"interface,omitempty"`
	TTL             uint8         `json:"ttl,omitempty" yaml:"ttl,omitempty"`
	MTU             int           `json:"mtu,omitempty" yaml:"mtu,omitempty"`
	ReadBufferSize  int           `json:"read_buffer_size,omitempty" yaml:"read_buffer_size,omitempty"`
	WriteBufferSize int           `json:"write_buffer_size,omitempty" yaml:"write_buffer_size,omitempty"`
	Cooldown        time.Duration `json:"cooldown,omitempty" yaml:"cooldown,omitempty"`
	MaxFailures     int           `json:"max_failures,omitempty" yaml:"max_failures,omitempty"`
}

// NormalizedConfig is a validated, parsed representation of Config ready for runtime use.
type NormalizedConfig struct {
	LocalIP         net.IP
	LocalPort       uint16
	PeerIP          net.IP
	PeerPort        uint16
	ReturnIP        net.IP
	ReturnPort      uint16
	SourceIPs       []net.IP
	WireProfile     WireProfile
	ObfsKey         string
	PadMax          int
	Interface       string
	TTL             uint8
	MTU             int
	ReadBufferSize  int
	WriteBufferSize int
	Cooldown        time.Duration
	MaxFailures     int
}

// NormalizeWireProfile validates and normalizes a wire profile name.
func NormalizeWireProfile(raw string) (WireProfile, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", string(WireProfileFakeTCP), "faketcp", "tcp":
		return WireProfileFakeTCP, nil
	case string(WireProfileUDP):
		return WireProfileUDP, nil
	default:
		return "", fmt.Errorf("invalid asymmetric wire profile %q (expected udp|fake-tcp)", raw)
	}
}

// Normalized validates Config and parses IPv4 endpoints and optional source IP ranges.
func (c Config) Normalized() (NormalizedConfig, error) {
	localIP, localPort, err := parseIPv4HostPort(c.LocalAddr)
	if err != nil {
		return NormalizedConfig{}, fmt.Errorf("invalid local_addr %q: %w", c.LocalAddr, err)
	}
	peerIP, peerPort, err := parseIPv4HostPort(c.PeerAddr)
	if err != nil {
		return NormalizedConfig{}, fmt.Errorf("invalid peer_addr %q: %w", c.PeerAddr, err)
	}
	if peerIP.IsUnspecified() {
		return NormalizedConfig{}, errors.New("peer_addr must specify a concrete IPv4 address")
	}
	if localPort == 0 {
		return NormalizedConfig{}, errors.New("local_addr must specify a non-zero port")
	}

	var returnIP net.IP
	var returnPort uint16
	if rawRet := strings.TrimSpace(c.ReturnAddr); rawRet != "" {
		spec := rawRet
		if _, _, splitErr := net.SplitHostPort(spec); splitErr != nil {
			spec = net.JoinHostPort(spec, "0")
		}
		rIP, rPort, rErr := parseIPv4HostPort(spec)
		if rErr != nil || rIP.IsUnspecified() {
			return NormalizedConfig{}, fmt.Errorf("invalid return_addr %q: expected concrete IPv4[:port]", c.ReturnAddr)
		}
		returnIP = rIP
		returnPort = rPort
	}

	profile, err := NormalizeWireProfile(string(c.WireProfile))
	if err != nil {
		return NormalizedConfig{}, err
	}

	var expanded []net.IP
	if len(c.SourceIPs) > 0 {
		expanded, err = ExpandIPSpecs(c.SourceIPs)
		if err != nil {
			return NormalizedConfig{}, err
		}
	}

	ttl := c.TTL
	if ttl == 0 {
		ttl = DefaultTTL
	}
	mtu := c.MTU
	if mtu <= 0 {
		mtu = DefaultMTU
	}
	if mtu < 576 || mtu > 65000 {
		return NormalizedConfig{}, fmt.Errorf("mtu %d out of valid range [576, 65000]", mtu)
	}

	readBuf := c.ReadBufferSize
	if readBuf <= 0 {
		readBuf = DefaultSocketBuffer
	}
	writeBuf := c.WriteBufferSize
	if writeBuf <= 0 {
		writeBuf = DefaultSocketBuffer
	}
	cooldown := c.Cooldown
	if cooldown <= 0 {
		cooldown = DefaultCooldown
	}
	maxFail := c.MaxFailures
	if maxFail <= 0 {
		maxFail = DefaultMaxFailures
	}
	padMax := c.PadMax
	if padMax < 0 {
		return NormalizedConfig{}, fmt.Errorf("pad_max %d cannot be negative", padMax)
	}
	if padMax == 0 {
		padMax = DefaultPadMax
	} else if padMax > MaxPadMax {
		padMax = MaxPadMax
	}

	return NormalizedConfig{
		LocalIP:         localIP,
		LocalPort:       localPort,
		PeerIP:          peerIP,
		PeerPort:        peerPort,
		ReturnIP:        returnIP,
		ReturnPort:      returnPort,
		SourceIPs:       expanded,
		WireProfile:     profile,
		ObfsKey:         c.ObfsKey,
		PadMax:          padMax,
		Interface:       strings.TrimSpace(c.Interface),
		TTL:             ttl,
		MTU:             mtu,
		ReadBufferSize:  readBuf,
		WriteBufferSize: writeBuf,
		Cooldown:        cooldown,
		MaxFailures:     maxFail,
	}, nil
}

// ExpandIPSpecs parses single IPv4 addresses, "start-end" ranges, and CIDR blocks
// into a deduplicated slice of IPv4 addresses (capped at 4096 entries total).
func ExpandIPSpecs(specs []string) ([]net.IP, error) {
	seen := make(map[uint32]struct{})
	out := make([]net.IP, 0, len(specs))

	addIP := func(v uint32) error {
		if _, dup := seen[v]; dup {
			return nil
		}
		if len(out) >= maxExpandedIPs {
			return fmt.Errorf("expanded source_ips exceeds maximum of %d addresses", maxExpandedIPs)
		}
		seen[v] = struct{}{}
		ip := make(net.IP, 4)
		binary.BigEndian.PutUint32(ip, v)
		out = append(out, ip)
		return nil
	}

	for _, raw := range specs {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		switch {
		case strings.Contains(s, "/"):
			_, ipNet, err := net.ParseCIDR(s)
			if err != nil {
				return nil, fmt.Errorf("invalid CIDR %q: %w", s, err)
			}
			base := ipNet.IP.To4()
			if base == nil {
				return nil, fmt.Errorf("CIDR %q must be IPv4", s)
			}
			ones, bits := ipNet.Mask.Size()
			if bits != 32 {
				return nil, fmt.Errorf("CIDR %q must be IPv4", s)
			}
			hostBits := uint(32 - ones)
			if hostBits > 12 {
				return nil, fmt.Errorf("CIDR %q is too large (max /20)", s)
			}
			count := uint32(1) << hostBits
			start := binary.BigEndian.Uint32(base)
			for i := uint32(0); i < count; i++ {
				// Skip network and broadcast addresses for prefixes shorter than /31.
				if ones <= 30 && (i == 0 || i == count-1) {
					continue
				}
				if err := addIP(start + i); err != nil {
					return nil, err
				}
			}
		case strings.Contains(s, "-"):
			parts := strings.Split(s, "-")
			if len(parts) != 2 {
				return nil, fmt.Errorf("invalid IPv4 range %q", s)
			}
			startIP := net.ParseIP(strings.TrimSpace(parts[0])).To4()
			endIP := net.ParseIP(strings.TrimSpace(parts[1])).To4()
			if startIP == nil || endIP == nil {
				return nil, fmt.Errorf("invalid IPv4 range %q", s)
			}
			start := binary.BigEndian.Uint32(startIP)
			end := binary.BigEndian.Uint32(endIP)
			if end < start {
				return nil, fmt.Errorf("IPv4 range %q has end < start", s)
			}
			if uint64(end)-uint64(start)+1 > maxExpandedIPs {
				return nil, fmt.Errorf("IPv4 range %q exceeds maximum of %d addresses", s, maxExpandedIPs)
			}
			for v := start; ; v++ {
				if err := addIP(v); err != nil {
					return nil, err
				}
				if v == end {
					break
				}
			}
		default:
			ip := net.ParseIP(s).To4()
			if ip == nil {
				return nil, fmt.Errorf("invalid IPv4 address %q", s)
			}
			if err := addIP(binary.BigEndian.Uint32(ip)); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

func parseIPv4HostPort(addr string) (net.IP, uint16, error) {
	host, portStr, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return nil, 0, err
	}
	portNum, err := strconv.Atoi(portStr)
	if err != nil || portNum < 0 || portNum > 65535 {
		return nil, 0, fmt.Errorf("invalid port %q", portStr)
	}
	if host == "" {
		return net.IPv4zero.To4(), uint16(portNum), nil
	}
	ip := net.ParseIP(host).To4()
	if ip == nil {
		return nil, 0, fmt.Errorf("address %q must be a literal IPv4 address", host)
	}
	return ip, uint16(portNum), nil
}

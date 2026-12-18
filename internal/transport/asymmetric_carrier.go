package transport

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"raah-daro/internal/identity"
	"raah-daro/internal/peer"
	"raah-daro/internal/stealth"
	"raah-daro/internal/transport/asymmetric"
)

// AsymmetricQUICCarrier runs Raah-Daro's native QUIC + pinned Ed25519 mTLS 1.3
// carrier over a peer-bound asymmetric L3 PacketConn (Fake-TCP or UDP) with
// safe MTU clamping, automatic per-pair ChaCha20 key derivation, and dynamic port learning.
type AsymmetricQUICCarrier struct {
	quic      *QUICCarrier
	id        *identity.Identity
	peerStore *peer.Store
	l3Opts    asymmetric.Config
}

var _ Carrier = (*AsymmetricQUICCarrier)(nil)

// NewAsymmetricQUICCarrier constructs an emergency asymmetric-quic carrier.
func NewAsymmetricQUICCarrier(
	id *identity.Identity,
	peerStore *peer.Store,
	dialTimeout, handshakeTimeout time.Duration,
	stealthCfg stealth.Config,
	quicOpts QUICOptions,
	l3Opts asymmetric.Config,
) (*AsymmetricQUICCarrier, error) {
	quicOpts.InitialPacketSize = safeObfsQUICPacketBytes
	quicOpts.DisablePathMTUDiscovery = true
	qc, err := NewQUICCarrierWithOptions(id, peerStore, dialTimeout, handshakeTimeout, stealthCfg, quicOpts)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(l3Opts.ObfsKey) == "" {
		l3Opts.ObfsKey = derivePairObfsKey(id, peerStore, "asymmetric-quic-v1", defaultUDPObfsKey)
	}
	return &AsymmetricQUICCarrier{
		quic:      qc,
		id:        id,
		peerStore: peerStore,
		l3Opts:    l3Opts,
	}, nil
}

// Name returns "asymmetric-quic".
func (c *AsymmetricQUICCarrier) Name() string {
	return CarrierAsymmetricQUIC
}

func (c *AsymmetricQUICCarrier) resolveDefaultPeerAddr() string {
	if c.peerStore == nil {
		return ""
	}
	for _, p := range c.peerStore.ListPeers() {
		if p == nil || strings.TrimSpace(p.LastAddress) == "" {
			continue
		}
		host := strings.TrimSpace(p.LastAddress)
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if ip := net.ParseIP(strings.Trim(host, "[]")).To4(); ip != nil && !ip.IsUnspecified() {
			return net.JoinHostPort(ip.String(), "0")
		}
	}
	return ""
}

// Listen binds a peer-bound asymmetric L3 PacketConn on addr (host:port) and serves
// pinned Ed25519 mTLS 1.3 QUIC sessions on top of it.
func (c *AsymmetricQUICCarrier) Listen(addr string) (net.Listener, error) {
	cfg := c.l3Opts
	if addr != "" {
		cfg.LocalAddr = addr
	}
	if strings.TrimSpace(cfg.PeerAddr) == "" {
		cfg.PeerAddr = c.resolveDefaultPeerAddr()
	}
	if strings.TrimSpace(cfg.PeerAddr) == "" {
		return nil, fmt.Errorf("asymmetric-quic listen %s requires --asymmetric-peer <PEER_IPV4[:PORT]> (or a paired peer with a recorded IPv4 address)", cfg.LocalAddr)
	}
	if _, _, err := net.SplitHostPort(cfg.PeerAddr); err != nil {
		// Allow bare IPv4 in --asymmetric-peer; port 0 enables dynamic peer port learning.
		cfg.PeerAddr = net.JoinHostPort(strings.TrimSpace(cfg.PeerAddr), "0")
	}
	pc, err := asymmetric.NewPacketConn(cfg)
	if err != nil {
		return nil, fmt.Errorf("asymmetric-quic listen %s: %w", cfg.LocalAddr, err)
	}
	var wirePC net.PacketConn = pc
	if cfg.FECGroup >= fecMinGroupN {
		wirePC = NewFECPacketConn(pc, cfg.FECGroup)
	}
	ln, err := c.quic.ListenPacketConn(wirePC)
	if err != nil {
		_ = pc.Close()
		return nil, err
	}
	return ln, nil
}

// Dial connects to peer addr (host:port) over the asymmetric L3 PacketConn using
// pinned Ed25519 mTLS 1.3 QUIC and returns a net.Conn implementing session.StreamMux.
func (c *AsymmetricQUICCarrier) Dial(ctx context.Context, addr string) (net.Conn, error) {
	cfg := c.l3Opts
	if addr != "" {
		cfg.PeerAddr = addr
	}
	remoteAddr, err := net.ResolveUDPAddr("udp4", cfg.PeerAddr)
	if err != nil {
		return nil, fmt.Errorf("asymmetric-quic invalid peer address %q: %w", cfg.PeerAddr, err)
	}
	if strings.TrimSpace(cfg.LocalAddr) == "" {
		localIP := detectLocalIPv4Route(remoteAddr)
		var rnd [2]byte
		_, _ = rand.Read(rnd[:])
		ephemeralPort := 42000 + int(binary.BigEndian.Uint16(rnd[:])%18000)
		cfg.LocalAddr = net.JoinHostPort(localIP.String(), strconv.Itoa(ephemeralPort))
	}
	pc, err := asymmetric.NewPacketConn(cfg)
	if err != nil {
		return nil, fmt.Errorf("asymmetric-quic dial %s: %w", cfg.PeerAddr, err)
	}
	var wirePC net.PacketConn = pc
	if cfg.FECGroup >= fecMinGroupN {
		wirePC = NewFECPacketConn(pc, cfg.FECGroup)
	}
	conn, err := c.quic.DialPacketConn(ctx, wirePC, remoteAddr)
	if err != nil {
		_ = pc.Close()
		return nil, err
	}
	return conn, nil
}

func detectLocalIPv4Route(remote *net.UDPAddr) net.IP {
	probe, err := net.DialUDP("udp4", nil, remote)
	if err == nil {
		defer probe.Close()
		if ua, ok := probe.LocalAddr().(*net.UDPAddr); ok && ua.IP.To4() != nil && !ua.IP.IsUnspecified() {
			return ua.IP.To4()
		}
	}
	return net.IPv4zero.To4()
}

package transport

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"raah-daro/internal/identity"
	"raah-daro/internal/peer"
	"raah-daro/internal/perf"
	"raah-daro/internal/stealth"
	"raah-daro/internal/transport/asymmetric"
)

const (
	defaultUDPObfsKey       = "raah-daro-udp-obfs-v1"
	defaultUDPObfsPadMax    = 32
	defaultUDPHopInterval   = 20 * time.Second
	maxUDPHopRangePorts     = 64
	obfsMaxDatagramBytes    = 8192
	safeObfsQUICPacketBytes = 1200
)

// UDPObfsOptions configures ChaCha20 + padding obfuscation, port-hopping, and QUIC tuning for UDPObfsCarrier.
const (
	UDPMasqueradeNone = "none"
	UDPMasqueradeSTUN = "stun"
	UDPMasqueradeDTLS = "dtls"
)

type UDPObfsOptions struct {
	ObfsKey     string
	PadMax      int
	HopInterval time.Duration
	Masquerade  string
	JunkCount   int
	FECGroup    int
	BrutalMbps  uint64
	PerfProfile perf.Profile
}

// UDPObfsCarrier implements stateless ChaCha20-obfuscated UDP carrying native QUIC mTLS 1.3 streams,
// with automatic per-pair key derivation, MTU clamping, protocol masquerading (STUN/DTLS),
// junk handshake burst, optional XOR FEC, and UDP port-hopping (host:start-end).
type UDPObfsCarrier struct {
	quic        *QUICCarrier
	obfs        *asymmetric.Obfuscator
	hopInterval time.Duration
	masquerade  string
	junkCount   int
	fecGroup    int
}

var _ Carrier = (*UDPObfsCarrier)(nil)

// derivePairObfsKey computes a symmetric per-pair obfuscation key from two sorted Ed25519
// node fingerprints when exactly one peer is paired, falling back to fallbackKey otherwise.
func derivePairObfsKey(id *identity.Identity, peerStore *peer.Store, purpose, fallbackKey string) string {
	if id == nil || peerStore == nil || id.Fingerprint == "" {
		return fallbackKey
	}
	peers := peerStore.ListPeers()
	if len(peers) != 1 || peers[0] == nil || peers[0].Fingerprint == "" {
		return fallbackKey
	}
	a, b := id.Fingerprint, peers[0].Fingerprint
	if a > b {
		a, b = b, a
	}
	sum := sha256.Sum256([]byte("raah-daro|" + purpose + "|" + a + "|" + b))
	return hex.EncodeToString(sum[:])
}

// NewUDPObfsCarrierWithOptions constructs a udp-obfs carrier bound to identity and pinned peer store.
func NewUDPObfsCarrierWithOptions(id *identity.Identity, peerStore *peer.Store, dialTimeout, handshakeTimeout time.Duration, stealthCfg stealth.Config, opts UDPObfsOptions) (*UDPObfsCarrier, error) {
	qc, err := NewQUICCarrierWithOptions(id, peerStore, dialTimeout, handshakeTimeout, stealthCfg, QUICOptions{
		PerfProfile:             opts.PerfProfile,
		InitialPacketSize:       safeObfsQUICPacketBytes,
		DisablePathMTUDiscovery: true,
		BrutalMbps:              opts.BrutalMbps,
	})
	if err != nil {
		return nil, err
	}
	key := strings.TrimSpace(opts.ObfsKey)
	if key == "" {
		key = derivePairObfsKey(id, peerStore, "udp-obfs-v1", defaultUDPObfsKey)
	}
	padMax := opts.PadMax
	if padMax <= 0 {
		padMax = defaultUDPObfsPadMax
	}
	hopInterval := opts.HopInterval
	if hopInterval <= 0 {
		hopInterval = defaultUDPHopInterval
	}
	obfs, err := asymmetric.NewObfuscator(key, padMax)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize udp-obfs obfuscator: %w", err)
	}
	masq := strings.ToLower(strings.TrimSpace(opts.Masquerade))
	switch masq {
	case "", UDPMasqueradeNone:
		masq = UDPMasqueradeNone
	case UDPMasqueradeSTUN, UDPMasqueradeDTLS:
	default:
		return nil, fmt.Errorf("unsupported udp-obfs masquerade profile %q (expected none, stun, or dtls)", opts.Masquerade)
	}
	junk := opts.JunkCount
	if junk < 0 {
		junk = 0
	}
	if junk > 8 {
		junk = 8
	}
	fec := opts.FECGroup
	if fec < 0 {
		fec = 0
	}
	if fec == 1 {
		fec = fecMinGroupN
	}
	if fec > fecMaxGroupN {
		fec = fecMaxGroupN
	}
	return &UDPObfsCarrier{
		quic:        qc,
		obfs:        obfs,
		hopInterval: hopInterval,
		masquerade:  masq,
		junkCount:   junk,
		fecGroup:    fec,
	}, nil
}

// Name returns "udp-obfs".
func (c *UDPObfsCarrier) Name() string {
	return CarrierUDPObfs
}

// parseHostPortRange parses "host:port" or "host:start-end" (max 64 ports).
func parseHostPortRange(addr string) (host string, startPort, endPort int, err error) {
	host, portSpec, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return "", 0, 0, err
	}
	if !strings.Contains(portSpec, "-") {
		p, convErr := strconv.Atoi(portSpec)
		if convErr != nil || p < 0 || p > 65535 {
			return "", 0, 0, fmt.Errorf("invalid port %q", portSpec)
		}
		return host, p, p, nil
	}
	parts := strings.Split(portSpec, "-")
	if len(parts) != 2 {
		return "", 0, 0, fmt.Errorf("invalid port range %q", portSpec)
	}
	lo, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	hi, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil || lo <= 0 || hi > 65535 || hi < lo {
		return "", 0, 0, fmt.Errorf("invalid port range %q", portSpec)
	}
	if hi-lo+1 > maxUDPHopRangePorts {
		return "", 0, 0, fmt.Errorf("port range %q exceeds max %d ports", portSpec, maxUDPHopRangePorts)
	}
	return host, lo, hi, nil
}

// Listen binds a userspace UDP socket (or multi-port range for port-hopping) wrapped with
// ChaCha20 + random padding and serves QUIC mTLS 1.3.
func (c *UDPObfsCarrier) Listen(addr string) (net.Listener, error) {
	host, lo, hi, err := parseHostPortRange(addr)
	if err != nil {
		return nil, fmt.Errorf("failed to parse udp-obfs listen address %q: %w", addr, err)
	}
	var basePC net.PacketConn
	if lo == hi {
		basePC, err = net.ListenPacket("udp", addr)
		if err != nil {
			return nil, fmt.Errorf("failed to bind udp-obfs %s: %w", addr, err)
		}
	} else {
		basePC, err = newMultiPortPacketConn(host, lo, hi)
		if err != nil {
			return nil, fmt.Errorf("failed to bind udp-obfs range %s: %w", addr, err)
		}
	}
	var wirePC net.PacketConn = newObfsPacketConnWithMasquerade(basePC, c.obfs, c.masquerade)
	if c.fecGroup >= fecMinGroupN {
		wirePC = NewFECPacketConn(wirePC, c.fecGroup)
	}
	ln, err := c.quic.ListenPacketConn(wirePC)
	if err != nil {
		_ = basePC.Close()
		return nil, err
	}
	return ln, nil
}

// Dial connects to addr ("host:port" or "host:start-end" for port-hopping) over
// ChaCha20-obfuscated userspace UDP and returns a multiplexed QUIC mTLS 1.3 conn.
func (c *UDPObfsCarrier) Dial(ctx context.Context, addr string) (net.Conn, error) {
	host, lo, hi, err := parseHostPortRange(addr)
	if err != nil {
		return nil, fmt.Errorf("invalid udp-obfs target %q: %w", addr, err)
	}
	firstAddr, err := net.ResolveUDPAddr("udp", net.JoinHostPort(host, strconv.Itoa(lo)))
	if err != nil {
		return nil, fmt.Errorf("invalid udp-obfs target %q: %w", addr, err)
	}
	network := "udp4"
	if firstAddr.IP != nil && firstAddr.IP.To4() == nil {
		network = "udp6"
	}
	pc, err := net.ListenPacket(network, "")
	if err != nil {
		return nil, fmt.Errorf("failed to open ephemeral udp-obfs socket: %w", err)
	}
	var basePC net.PacketConn = pc
	if hi > lo {
		basePC = newHoppingPacketConn(pc, firstAddr.IP, lo, hi, c.hopInterval)
	}
	if c.junkCount > 0 {
		sendUDPJunkBurst(basePC, firstAddr, c.masquerade, c.junkCount)
	}
	var wirePC net.PacketConn = newObfsPacketConnWithMasquerade(basePC, c.obfs, c.masquerade)
	if c.fecGroup >= fecMinGroupN {
		wirePC = NewFECPacketConn(wirePC, c.fecGroup)
	}
	conn, err := c.quic.DialPacketConn(ctx, wirePC, firstAddr)
	if err != nil {
		_ = wirePC.Close()
		return nil, err
	}
	return conn, nil
}

type obfsPacketConn struct {
	inner      net.PacketConn
	obfs       *asymmetric.Obfuscator
	masquerade string
	dtlsSeq    atomic.Uint64
	rxPool     sync.Pool
	txPool     sync.Pool
}

func newObfsPacketConn(inner net.PacketConn, obfs *asymmetric.Obfuscator) *obfsPacketConn {
	return newObfsPacketConnWithMasquerade(inner, obfs, UDPMasqueradeNone)
}

func newObfsPacketConnWithMasquerade(inner net.PacketConn, obfs *asymmetric.Obfuscator, masquerade string) *obfsPacketConn {
	return &obfsPacketConn{
		inner:      inner,
		obfs:       obfs,
		masquerade: masquerade,
		rxPool: sync.Pool{
			New: func() any {
				b := make([]byte, obfsMaxDatagramBytes)
				return &b
			},
		},
		txPool: sync.Pool{
			New: func() any {
				b := make([]byte, obfsMaxDatagramBytes)
				return &b
			},
		},
	}
}

func masqueradePrefixLen(profile string) int {
	switch profile {
	case UDPMasqueradeSTUN:
		return 8
	case UDPMasqueradeDTLS:
		return 13
	default:
		return 0
	}
}

func writeMasqueradeHeader(dst []byte, profile string, payloadLen int, seq uint64) {
	switch profile {
	case UDPMasqueradeSTUN:
		// STUN Binding Indication (0x0011) + payload length + RFC 5389 magic cookie 0x2112A442.
		dst[0] = 0x00
		dst[1] = 0x11
		binary.BigEndian.PutUint16(dst[2:4], uint16(payloadLen))
		dst[4] = 0x21
		dst[5] = 0x12
		dst[6] = 0xA4
		dst[7] = 0x42
	case UDPMasqueradeDTLS:
		// DTLS 1.2 ApplicationData (0x17) + version (0xFEFD) + epoch (1) + 6-byte seq + 2-byte len.
		dst[0] = 0x17
		dst[1] = 0xFE
		dst[2] = 0xFD
		dst[3] = 0x00
		dst[4] = 0x01
		dst[5] = byte(seq >> 40)
		dst[6] = byte(seq >> 32)
		dst[7] = byte(seq >> 24)
		dst[8] = byte(seq >> 16)
		dst[9] = byte(seq >> 8)
		dst[10] = byte(seq)
		binary.BigEndian.PutUint16(dst[11:13], uint16(payloadLen))
	}
}

func stripMasqueradeHeader(pkt []byte, profile string) ([]byte, bool) {
	switch profile {
	case UDPMasqueradeSTUN:
		if len(pkt) <= 8 || pkt[0] != 0x00 || pkt[1] != 0x11 || pkt[4] != 0x21 || pkt[5] != 0x12 || pkt[6] != 0xA4 || pkt[7] != 0x42 {
			return nil, false
		}
		return pkt[8:], true
	case UDPMasqueradeDTLS:
		if len(pkt) <= 13 || pkt[0] != 0x17 || pkt[1] != 0xFE || pkt[2] != 0xFD {
			return nil, false
		}
		return pkt[13:], true
	default:
		return pkt, true
	}
}

// sendUDPJunkBurst emits N random-sized decoy datagrams prior to QUIC Initial packets so
// first-packet UDP DPI heuristics see randomized entropy/lengths before handshake traffic.
func sendUDPJunkBurst(pc net.PacketConn, dst net.Addr, profile string, count int) {
	if pc == nil || dst == nil || count <= 0 {
		return
	}
	prefixLen := masqueradePrefixLen(profile)
	var sizeByte [1]byte
	for i := 0; i < count; i++ {
		_, _ = rand.Read(sizeByte[:])
		payloadLen := 48 + int(sizeByte[0]%145)
		buf := make([]byte, prefixLen+payloadLen)
		_, _ = rand.Read(buf[prefixLen:])
		if prefixLen > 0 {
			writeMasqueradeHeader(buf[:prefixLen], profile, payloadLen, uint64(i+1))
		}
		_, _ = pc.WriteTo(buf, dst)
	}
}

func (o *obfsPacketConn) ReadFrom(p []byte) (int, net.Addr, error) {
	bufPtr := o.rxPool.Get().(*[]byte)
	defer o.rxPool.Put(bufPtr)
	scratch := *bufPtr

	for {
		n, addr, err := o.inner.ReadFrom(scratch)
		if err != nil {
			return 0, addr, err
		}
		raw, ok := stripMasqueradeHeader(scratch[:n], o.masquerade)
		if !ok {
			continue
		}
		if o.obfs == nil {
			copied := copy(p, raw)
			return copied, addr, nil
		}
		plain, openErr := o.obfs.Open(raw)
		if openErr != nil || len(plain) == 0 {
			// Silently drop unauthenticated / malformed / junk datagrams.
			continue
		}
		if len(plain) > len(p) {
			return copy(p, plain), addr, errors.New("udp-obfs datagram exceeds receive buffer")
		}
		copied := copy(p, plain)
		return copied, addr, nil
	}
}

func (o *obfsPacketConn) WriteTo(p []byte, addr net.Addr) (int, error) {
	if o.obfs == nil {
		return o.inner.WriteTo(p, addr)
	}
	txPtr := o.txPool.Get().(*[]byte)
	defer o.txPool.Put(txPtr)
	buf := *txPtr
	prefixLen := masqueradePrefixLen(o.masquerade)
	wire, err := o.obfs.SealInto(buf[prefixLen:], p)
	if err != nil {
		return 0, err
	}
	if prefixLen > 0 {
		writeMasqueradeHeader(buf[:prefixLen], o.masquerade, len(wire), o.dtlsSeq.Add(1))
		wire = buf[:prefixLen+len(wire)]
	}
	if _, err := o.inner.WriteTo(wire, addr); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (o *obfsPacketConn) Close() error                       { return o.inner.Close() }
func (o *obfsPacketConn) LocalAddr() net.Addr                { return o.inner.LocalAddr() }
func (o *obfsPacketConn) SetDeadline(t time.Time) error      { return o.inner.SetDeadline(t) }
func (o *obfsPacketConn) SetReadDeadline(t time.Time) error  { return o.inner.SetReadDeadline(t) }
func (o *obfsPacketConn) SetWriteDeadline(t time.Time) error { return o.inner.SetWriteDeadline(t) }

// hoppingPacketConn transparently rotates outbound destination UDP ports across [lo..hi]
// every hopInterval while normalizing inbound remote addresses back to canonicalAddr so
// QUIC sees a continuous peer path without dropping the connection.
type hoppingPacketConn struct {
	net.PacketConn
	canonicalAddr *net.UDPAddr
	targetIP      net.IP
	lo, hi        int
	hopInterval   time.Duration

	mu          sync.Mutex
	currentPort int
	nextHopAt   time.Time
}

func newHoppingPacketConn(inner net.PacketConn, ip net.IP, lo, hi int, interval time.Duration) *hoppingPacketConn {
	if interval <= 0 {
		interval = defaultUDPHopInterval
	}
	cp := make(net.IP, len(ip))
	copy(cp, ip)
	return &hoppingPacketConn{
		PacketConn:    inner,
		canonicalAddr: &net.UDPAddr{IP: cp, Port: lo},
		targetIP:      cp,
		lo:            lo,
		hi:            hi,
		hopInterval:   interval,
		currentPort:   lo,
		nextHopAt:     time.Now().Add(interval),
	}
}

func (h *hoppingPacketConn) activePort() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now()
	if now.After(h.nextHopAt) && h.hi > h.lo {
		span := uint16(h.hi - h.lo + 1)
		var b [2]byte
		_, _ = rand.Read(b[:])
		next := h.lo + int(binary.BigEndian.Uint16(b[:])%span)
		if next == h.currentPort {
			next = h.lo + (next-h.lo+1)%int(span)
		}
		h.currentPort = next
		h.nextHopAt = now.Add(h.hopInterval)
	}
	return h.currentPort
}

func (h *hoppingPacketConn) WriteTo(p []byte, _ net.Addr) (int, error) {
	dst := &net.UDPAddr{IP: h.targetIP, Port: h.activePort()}
	return h.PacketConn.WriteTo(p, dst)
}

func (h *hoppingPacketConn) ReadFrom(p []byte) (int, net.Addr, error) {
	n, _, err := h.PacketConn.ReadFrom(p)
	if err != nil {
		return n, nil, err
	}
	return n, h.canonicalAddr, nil
}

// multiPortPacketConn aggregates UDP sockets across [lo..hi] into a single net.PacketConn
// for server-side port-hopping, replying through whichever local socket last heard from each peer.
type multiPortPacketConn struct {
	conns     []net.PacketConn
	recvCh    chan multiPortPacket
	closed    atomic.Bool
	closeOnce sync.Once
	done      chan struct{}

	peerMu       sync.RWMutex
	peerSocket   map[string]net.PacketConn
	deadlineMu   sync.Mutex
	readDeadline time.Time
	deadlineCh   chan struct{}
}

type multiPortPacket struct {
	data []byte
	addr net.Addr
}

func newMultiPortPacketConn(host string, lo, hi int) (*multiPortPacketConn, error) {
	count := hi - lo + 1
	conns := make([]net.PacketConn, 0, count)
	for port := lo; port <= hi; port++ {
		pc, err := net.ListenPacket("udp", net.JoinHostPort(host, strconv.Itoa(port)))
		if err != nil {
			for _, prev := range conns {
				_ = prev.Close()
			}
			return nil, err
		}
		conns = append(conns, pc)
	}
	m := &multiPortPacketConn{
		conns:      conns,
		recvCh:     make(chan multiPortPacket, 256),
		done:       make(chan struct{}),
		peerSocket: make(map[string]net.PacketConn),
		deadlineCh: make(chan struct{}, 1),
	}
	for _, pc := range conns {
		go m.readLoop(pc)
	}
	return m, nil
}

func (m *multiPortPacketConn) readLoop(pc net.PacketConn) {
	buf := make([]byte, obfsMaxDatagramBytes)
	for {
		n, addr, err := pc.ReadFrom(buf)
		if err != nil {
			if m.closed.Load() {
				return
			}
			continue
		}
		m.peerMu.Lock()
		m.peerSocket[addr.String()] = pc
		m.peerMu.Unlock()

		cp := make([]byte, n)
		copy(cp, buf[:n])
		select {
		case m.recvCh <- multiPortPacket{data: cp, addr: addr}:
		case <-m.done:
			return
		default:
			// Drop oldest backpressure packet rather than stalling socket readers.
		}
	}
}

func (m *multiPortPacketConn) ReadFrom(p []byte) (int, net.Addr, error) {
	for {
		if m.closed.Load() {
			return 0, nil, net.ErrClosed
		}
		var timer *time.Timer
		var timerCh <-chan time.Time
		m.deadlineMu.Lock()
		dl := m.readDeadline
		m.deadlineMu.Unlock()
		if !dl.IsZero() {
			rem := time.Until(dl)
			if rem <= 0 {
				return 0, nil, context.DeadlineExceeded
			}
			timer = time.NewTimer(rem)
			timerCh = timer.C
		}

		select {
		case pkt := <-m.recvCh:
			if timer != nil {
				timer.Stop()
			}
			return copy(p, pkt.data), pkt.addr, nil
		case <-timerCh:
			return 0, nil, context.DeadlineExceeded
		case <-m.deadlineCh:
			if timer != nil {
				timer.Stop()
			}
			continue
		case <-m.done:
			if timer != nil {
				timer.Stop()
			}
			return 0, nil, net.ErrClosed
		}
	}
}

func (m *multiPortPacketConn) WriteTo(p []byte, addr net.Addr) (int, error) {
	if m.closed.Load() {
		return 0, net.ErrClosed
	}
	m.peerMu.RLock()
	pc := m.peerSocket[addr.String()]
	m.peerMu.RUnlock()
	if pc == nil {
		pc = m.conns[0]
	}
	return pc.WriteTo(p, addr)
}

func (m *multiPortPacketConn) Close() error {
	m.closeOnce.Do(func() {
		m.closed.Store(true)
		close(m.done)
		for _, pc := range m.conns {
			_ = pc.Close()
		}
	})
	return nil
}

func (m *multiPortPacketConn) LocalAddr() net.Addr {
	return m.conns[0].LocalAddr()
}

func (m *multiPortPacketConn) SetDeadline(t time.Time) error {
	return m.SetReadDeadline(t)
}

func (m *multiPortPacketConn) SetReadDeadline(t time.Time) error {
	m.deadlineMu.Lock()
	m.readDeadline = t
	m.deadlineMu.Unlock()
	select {
	case m.deadlineCh <- struct{}{}:
	default:
	}
	return nil
}

func (m *multiPortPacketConn) SetWriteDeadline(time.Time) error {
	return nil
}

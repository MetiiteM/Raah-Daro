package transport

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"raah-daro/internal/identity"
	"raah-daro/internal/peer"
	"raah-daro/internal/session"
	"raah-daro/internal/stealth"
)

const (
	icmpTypeEchoReply   = byte(0)
	icmpTypeEchoRequest = byte(8)
	icmpMagic           = uint16(0x5244) // "RD"
	icmpHeaderSize      = 8
	icmpFrameHeaderSize = 18
	icmpMaxPayloadChunk = 1150
	icmpFlagData        = byte(0x01)
	icmpFlagFin         = byte(0x02)
	icmpDefaultID       = uint16(0x5244)
	icmpSessionIdleTTL  = 60 * time.Second
)

// ErrICMPUnsupportedPlatform is returned when raw ICMP echo transport is invoked on non-Linux hosts.
var ErrICMPUnsupportedPlatform = errors.New("icmp carrier requires Linux with CAP_NET_RAW")

// ICMPCarrier implements an authenticated ICMP Echo Request/Reply tunnel carrier
// wrapped in pinned Ed25519 mTLS 1.3.
type ICMPCarrier struct {
	id          *identity.Identity
	peerStore   *peer.Store
	dialTimeout time.Duration
	stealthCfg  stealth.Config
}

var _ Carrier = (*ICMPCarrier)(nil)

// NewICMPCarrierWithStealth constructs an emergency ICMP carrier bound to identity and peerStore.
func NewICMPCarrierWithStealth(id *identity.Identity, peerStore *peer.Store, dialTimeout time.Duration, stealthCfg stealth.Config) (*ICMPCarrier, error) {
	if id == nil {
		return nil, errors.New("identity cannot be nil")
	}
	if peerStore == nil {
		return nil, errors.New("peer store cannot be nil")
	}
	if dialTimeout <= 0 {
		dialTimeout = 12 * time.Second
	}
	normStealth, err := stealthCfg.Normalized()
	if err != nil {
		return nil, fmt.Errorf("invalid stealth config for icmp: %w", err)
	}
	return &ICMPCarrier{
		id:          id,
		peerStore:   peerStore,
		dialTimeout: dialTimeout,
		stealthCfg:  normStealth,
	}, nil
}

// Name returns "icmp".
func (c *ICMPCarrier) Name() string {
	return CarrierICMP
}

func parseICMPAddr(raw string) (ipStr string, echoID uint16, err error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "icmp://")
	host, portStr, err := net.SplitHostPort(s)
	if err != nil {
		return "", 0, fmt.Errorf("invalid icmp address %q (expected ipv4:channel_id): %w", raw, err)
	}
	portNum, err := strconv.Atoi(portStr)
	if err != nil || portNum < 0 || portNum > 65535 {
		return "", 0, fmt.Errorf("invalid icmp channel id %q", portStr)
	}
	id := uint16(portNum)
	if id == 0 {
		id = icmpDefaultID
	}
	if host == "" {
		host = "0.0.0.0"
	}
	ip := net.ParseIP(host)
	if ip == nil || ip.To4() == nil {
		return "", 0, fmt.Errorf("icmp carrier requires an IPv4 address, got %q", host)
	}
	return ip.To4().String(), id, nil
}

// Listen binds a Linux raw ICMP listener on addr ("ipv4:channel_id") and serves pinned mTLS 1.3 sessions.
func (c *ICMPCarrier) Listen(addr string) (net.Listener, error) {
	bindIP, echoID, err := parseICMPAddr(addr)
	if err != nil {
		return nil, err
	}
	tlsCfg, err := session.ServerTLSConfigWithALPN(c.id, c.peerStore, []string{session.SessionALPN})
	if err != nil {
		return nil, fmt.Errorf("failed to build icmp server TLS config: %w", err)
	}
	pc, err := listenICMPPacketConn(bindIP)
	if err != nil {
		return nil, err
	}
	return newICMPListener(pc, echoID, tlsCfg), nil
}

// Dial opens an ICMP Echo tunnel session to addr ("ipv4:channel_id") and completes pinned mTLS 1.3 handshake.
func (c *ICMPCarrier) Dial(ctx context.Context, addr string) (net.Conn, error) {
	targetIP, echoID, err := parseICMPAddr(addr)
	if err != nil {
		return nil, err
	}
	pc, err := dialICMPPacketConn()
	if err != nil {
		return nil, err
	}
	remoteAddr := &net.IPAddr{IP: net.ParseIP(targetIP).To4()}
	rawConn := newICMPClientConn(pc, remoteAddr, echoID)
	tlsConn, err := newClientTLSConn(rawConn, c.id, c.peerStore, "", []string{session.SessionALPN}, c.stealthCfg)
	if err != nil {
		_ = rawConn.Close()
		return nil, err
	}
	hsCtx, cancel := withBoundedTimeout(ctx, c.dialTimeout)
	defer cancel()
	if err := tlsConn.HandshakeContext(hsCtx); err != nil {
		_ = tlsConn.Close()
		return nil, err
	}
	return tlsConn, nil
}

// --- Pure-Go ICMP Echo & Frame Codec (RFC 792 / RFC 1071) ---

func icmpChecksum(b []byte) uint16 {
	var sum uint32
	for i := 0; i+1 < len(b); i += 2 {
		sum += uint32(binary.BigEndian.Uint16(b[i : i+2]))
	}
	if len(b)%2 == 1 {
		sum += uint32(b[len(b)-1]) << 8
	}
	for (sum >> 16) != 0 {
		sum = (sum & 0xffff) + (sum >> 16)
	}
	return ^uint16(sum)
}

func encodeICMPPacket(icmpType byte, id, seq uint16, body []byte) []byte {
	pkt := make([]byte, icmpHeaderSize+len(body))
	pkt[0] = icmpType
	pkt[1] = 0
	binary.BigEndian.PutUint16(pkt[4:6], id)
	binary.BigEndian.PutUint16(pkt[6:8], seq)
	copy(pkt[icmpHeaderSize:], body)
	binary.BigEndian.PutUint16(pkt[2:4], icmpChecksum(pkt))
	return pkt
}

func decodeICMPPacket(raw []byte) (icmpType byte, id, seq uint16, body []byte, ok bool) {
	b := raw
	if len(b) >= 20 && (b[0]>>4) == 4 {
		ihl := int(b[0]&0x0f) * 4
		if ihl >= 20 && len(b) >= ihl+icmpHeaderSize && b[9] == 1 {
			b = b[ihl:]
		}
	}
	if len(b) < icmpHeaderSize {
		return 0, 0, 0, nil, false
	}
	if icmpChecksum(b) != 0 {
		return 0, 0, 0, nil, false
	}
	return b[0], binary.BigEndian.Uint16(b[4:6]), binary.BigEndian.Uint16(b[6:8]), b[icmpHeaderSize:], true
}

type icmpFrame struct {
	sessionID uint64
	seq       uint32
	flags     byte
	payload   []byte
}

func encodeICMPFrame(f icmpFrame) []byte {
	out := make([]byte, icmpFrameHeaderSize+len(f.payload))
	binary.BigEndian.PutUint16(out[0:2], icmpMagic)
	binary.BigEndian.PutUint64(out[2:10], f.sessionID)
	binary.BigEndian.PutUint32(out[10:14], f.seq)
	out[14] = f.flags
	out[15] = 0
	binary.BigEndian.PutUint16(out[16:18], uint16(len(f.payload)))
	copy(out[icmpFrameHeaderSize:], f.payload)
	return out
}

func decodeICMPFrame(b []byte) (icmpFrame, bool) {
	if len(b) < icmpFrameHeaderSize {
		return icmpFrame{}, false
	}
	if binary.BigEndian.Uint16(b[0:2]) != icmpMagic {
		return icmpFrame{}, false
	}
	n := int(binary.BigEndian.Uint16(b[16:18]))
	if icmpFrameHeaderSize+n > len(b) {
		return icmpFrame{}, false
	}
	payload := make([]byte, n)
	copy(payload, b[icmpFrameHeaderSize:icmpFrameHeaderSize+n])
	return icmpFrame{
		sessionID: binary.BigEndian.Uint64(b[2:10]),
		seq:       binary.BigEndian.Uint32(b[10:14]),
		flags:     b[14],
		payload:   payload,
	}, true
}

func randomICMPSessionID() uint64 {
	var b [8]byte
	_, _ = rand.Read(b[:])
	id := binary.BigEndian.Uint64(b[:])
	if id == 0 {
		id = 1
	}
	return id
}

// --- Ordered Byte-Stream ICMP Session (Client & Server) ---

type icmpStreamConn struct {
	appConn   net.Conn
	pipeWrite net.Conn
	inCh      chan []byte
	closeOnce sync.Once
	closed    chan struct{}

	pc         net.PacketConn
	ownPC      bool
	remoteAddr net.Addr
	echoID     uint16
	txType     byte
	sessionID  uint64
	txSeq      atomic.Uint32
	onClose    func()
	lastSeen   atomic.Int64
}

func newICMPStreamConn(pc net.PacketConn, ownPC bool, remoteAddr net.Addr, echoID uint16, txType byte, sid uint64, onClose func()) *icmpStreamConn {
	appSide, wireSide := net.Pipe()
	c := &icmpStreamConn{
		appConn:    appSide,
		pipeWrite:  wireSide,
		inCh:       make(chan []byte, 256),
		closed:     make(chan struct{}),
		pc:         pc,
		ownPC:      ownPC,
		remoteAddr: remoteAddr,
		echoID:     echoID,
		txType:     txType,
		sessionID:  sid,
		onClose:    onClose,
	}
	c.lastSeen.Store(time.Now().UnixNano())
	go c.rxPump()
	go c.txPump()
	return c
}

func (c *icmpStreamConn) deliver(payload []byte, fin bool) {
	c.lastSeen.Store(time.Now().UnixNano())
	if fin {
		_ = c.Close()
		return
	}
	if len(payload) == 0 {
		return
	}
	select {
	case c.inCh <- payload:
	case <-c.closed:
	}
}

func (c *icmpStreamConn) rxPump() {
	defer func() { _ = c.pipeWrite.Close() }()
	for {
		select {
		case <-c.closed:
			return
		case data := <-c.inCh:
			if _, err := c.pipeWrite.Write(data); err != nil {
				return
			}
		}
	}
}

func (c *icmpStreamConn) txPump() {
	buf := make([]byte, icmpMaxPayloadChunk)
	for {
		n, err := c.pipeWrite.Read(buf)
		if n > 0 {
			seq := c.txSeq.Add(1)
			frame := encodeICMPFrame(icmpFrame{
				sessionID: c.sessionID,
				seq:       seq,
				flags:     icmpFlagData,
				payload:   buf[:n],
			})
			pkt := encodeICMPPacket(c.txType, c.echoID, uint16(seq), frame)
			_, _ = c.pc.WriteTo(pkt, c.remoteAddr)
		}
		if err != nil {
			seq := c.txSeq.Add(1)
			frame := encodeICMPFrame(icmpFrame{
				sessionID: c.sessionID,
				seq:       seq,
				flags:     icmpFlagFin,
			})
			pkt := encodeICMPPacket(c.txType, c.echoID, uint16(seq), frame)
			_, _ = c.pc.WriteTo(pkt, c.remoteAddr)
			return
		}
	}
}

func (c *icmpStreamConn) Read(b []byte) (int, error)         { return c.appConn.Read(b) }
func (c *icmpStreamConn) Write(b []byte) (int, error)        { return c.appConn.Write(b) }
func (c *icmpStreamConn) LocalAddr() net.Addr                { return c.pc.LocalAddr() }
func (c *icmpStreamConn) RemoteAddr() net.Addr               { return c.remoteAddr }
func (c *icmpStreamConn) SetDeadline(t time.Time) error      { return c.appConn.SetDeadline(t) }
func (c *icmpStreamConn) SetReadDeadline(t time.Time) error  { return c.appConn.SetReadDeadline(t) }
func (c *icmpStreamConn) SetWriteDeadline(t time.Time) error { return c.appConn.SetWriteDeadline(t) }

func (c *icmpStreamConn) Close() error {
	c.closeOnce.Do(func() {
		close(c.closed)
		_ = c.appConn.Close()
		_ = c.pipeWrite.Close()
		if c.ownPC {
			_ = c.pc.Close()
		}
		if c.onClose != nil {
			c.onClose()
		}
	})
	return nil
}

func newICMPClientConn(pc net.PacketConn, remoteAddr net.Addr, echoID uint16) net.Conn {
	sid := randomICMPSessionID()
	sc := newICMPStreamConn(pc, true, remoteAddr, echoID, icmpTypeEchoRequest, sid, nil)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, _, err := pc.ReadFrom(buf)
			if err != nil {
				_ = sc.Close()
				return
			}
			icmpType, id, _, body, ok := decodeICMPPacket(buf[:n])
			if !ok || icmpType != icmpTypeEchoReply || id != echoID {
				continue
			}
			frame, ok := decodeICMPFrame(body)
			if !ok || frame.sessionID != sid {
				continue
			}
			sc.deliver(frame.payload, (frame.flags&icmpFlagFin) != 0)
		}
	}()
	return sc
}

type icmpListener struct {
	pc       net.PacketConn
	echoID   uint16
	tlsCfg   *tls.Config
	acceptCh chan net.Conn
	closed   chan struct{}
	once     sync.Once

	mu       sync.Mutex
	sessions map[uint64]*icmpStreamConn
}

func newICMPListener(pc net.PacketConn, echoID uint16, tlsCfg *tls.Config) *icmpListener {
	l := &icmpListener{
		pc:       pc,
		echoID:   echoID,
		tlsCfg:   tlsCfg,
		acceptCh: make(chan net.Conn, 32),
		closed:   make(chan struct{}),
		sessions: make(map[uint64]*icmpStreamConn),
	}
	go l.readLoop()
	go l.reapLoop()
	return l
}

func (l *icmpListener) readLoop() {
	buf := make([]byte, 4096)
	for {
		n, raddr, err := l.pc.ReadFrom(buf)
		if err != nil {
			_ = l.Close()
			return
		}
		icmpType, id, _, body, ok := decodeICMPPacket(buf[:n])
		if !ok || icmpType != icmpTypeEchoRequest || id != l.echoID {
			continue
		}
		frame, ok := decodeICMPFrame(body)
		if !ok {
			continue
		}
		l.mu.Lock()
		sc, exists := l.sessions[frame.sessionID]
		if !exists {
			if (frame.flags & icmpFlagFin) != 0 {
				l.mu.Unlock()
				continue
			}
			sid := frame.sessionID
			sc = newICMPStreamConn(l.pc, false, raddr, l.echoID, icmpTypeEchoReply, sid, func() {
				l.mu.Lock()
				delete(l.sessions, sid)
				l.mu.Unlock()
			})
			l.sessions[sid] = sc
			l.mu.Unlock()
			go l.handshakeAndEnqueue(sc)
		} else {
			l.mu.Unlock()
		}
		sc.deliver(frame.payload, (frame.flags&icmpFlagFin) != 0)
	}
}

func (l *icmpListener) handshakeAndEnqueue(sc *icmpStreamConn) {
	tlsConn := tls.Server(sc, l.tlsCfg)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		_ = tlsConn.Close()
		return
	}
	select {
	case l.acceptCh <- tlsConn:
	case <-l.closed:
		_ = tlsConn.Close()
	}
}

func (l *icmpListener) reapLoop() {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-l.closed:
			return
		case <-ticker.C:
			cutoff := time.Now().Add(-icmpSessionIdleTTL).UnixNano()
			var stale []*icmpStreamConn
			l.mu.Lock()
			for _, sc := range l.sessions {
				if sc.lastSeen.Load() < cutoff {
					stale = append(stale, sc)
				}
			}
			l.mu.Unlock()
			for _, sc := range stale {
				_ = sc.Close()
			}
		}
	}
}

func (l *icmpListener) Accept() (net.Conn, error) {
	select {
	case conn := <-l.acceptCh:
		return conn, nil
	case <-l.closed:
		return nil, io.EOF
	}
}

func (l *icmpListener) Close() error {
	l.once.Do(func() {
		close(l.closed)
		_ = l.pc.Close()
		l.mu.Lock()
		all := make([]*icmpStreamConn, 0, len(l.sessions))
		for _, sc := range l.sessions {
			all = append(all, sc)
		}
		l.sessions = make(map[uint64]*icmpStreamConn)
		l.mu.Unlock()
		for _, sc := range all {
			_ = sc.Close()
		}
	})
	return nil
}

func (l *icmpListener) Addr() net.Addr { return l.pc.LocalAddr() }

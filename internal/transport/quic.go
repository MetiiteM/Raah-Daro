package transport

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	quic "github.com/quic-go/quic-go"

	"raah-daro/internal/identity"
	"raah-daro/internal/peer"
	"raah-daro/internal/perf"
	"raah-daro/internal/session"
	"raah-daro/internal/stealth"
)

var quicDefaultALPNs = []string{session.SessionALPN, "h3"}

// QUICOptions configures performance-profile tuning for QUICCarrier.
type QUICOptions struct {
	PerfProfile             perf.Profile
	InitialPacketSize       uint16
	DisablePathMTUDiscovery bool
	BrutalMbps              uint64
}

// QUICCarrier implements native QUIC over UDP with pinned Ed25519 mTLS 1.3 and
// native multiplexed bidirectional streams (bypassing smux double-congestion control).
type QUICCarrier struct {
	id               *identity.Identity
	peerStore        *peer.Store
	dialTimeout      time.Duration
	handshakeTimeout time.Duration
	stealthCfg       stealth.Config
	perfProfile      perf.Profile
	initialPktSize   uint16
	disablePMTUD     bool
	brutalMbps       uint64
}

// Compile-time assertions guaranteeing compatibility with Carrier, StreamMux, net.Conn, and half-close.
var (
	_ Carrier                         = (*QUICCarrier)(nil)
	_ net.Listener                    = (*quicListener)(nil)
	_ net.Conn                        = (*quicMuxConn)(nil)
	_ session.StreamMux               = (*quicMuxConn)(nil)
	_ net.Conn                        = (*quicStreamConn)(nil)
	_ interface{ CloseWrite() error } = (*quicStreamConn)(nil)
)

// NewQUICCarrier constructs a native QUIC mTLS 1.3 carrier bound to node identity and peer store.
func NewQUICCarrier(id *identity.Identity, peerStore *peer.Store, dialTimeout, handshakeTimeout time.Duration) (*QUICCarrier, error) {
	return NewQUICCarrierWithStealth(id, peerStore, dialTimeout, handshakeTimeout, stealth.Config{})
}

// NewQUICCarrierWithStealth constructs a QUIC carrier with optional SNI and covert ALPN stealth settings.
func NewQUICCarrierWithStealth(id *identity.Identity, peerStore *peer.Store, dialTimeout, handshakeTimeout time.Duration, stealthCfg stealth.Config) (*QUICCarrier, error) {
	return NewQUICCarrierWithOptions(id, peerStore, dialTimeout, handshakeTimeout, stealthCfg, QUICOptions{})
}

// NewQUICCarrierWithOptions constructs a QUIC carrier with explicit stealth and performance profile tuning.
func NewQUICCarrierWithOptions(id *identity.Identity, peerStore *peer.Store, dialTimeout, handshakeTimeout time.Duration, stealthCfg stealth.Config, opts QUICOptions) (*QUICCarrier, error) {
	if id == nil {
		return nil, errors.New("identity cannot be nil")
	}
	if peerStore == nil {
		return nil, errors.New("peer store cannot be nil")
	}
	if dialTimeout <= 0 {
		dialTimeout = 10 * time.Second
	}
	if handshakeTimeout <= 0 {
		handshakeTimeout = 10 * time.Second
	}
	normStealth, err := stealthCfg.Normalized()
	if err != nil {
		return nil, fmt.Errorf("invalid stealth config for quic: %w", err)
	}
	normProf, err := perf.NormalizeProfile(string(opts.PerfProfile))
	if err != nil {
		normProf = perf.ProfileBalanced
	}
	return &QUICCarrier{
		id:               id,
		peerStore:        peerStore,
		dialTimeout:      dialTimeout,
		handshakeTimeout: handshakeTimeout,
		stealthCfg:       normStealth,
		perfProfile:      normProf,
		initialPktSize:   opts.InitialPacketSize,
		disablePMTUD:     opts.DisablePathMTUDiscovery,
		brutalMbps:       opts.BrutalMbps,
	}, nil
}

// Name returns "quic".
func (c *QUICCarrier) Name() string {
	return CarrierQUIC
}

func (c *QUICCarrier) buildQUICConfig() *quic.Config {
	cfg := &quic.Config{
		HandshakeIdleTimeout:    c.handshakeTimeout,
		MaxIdleTimeout:          30 * time.Second,
		KeepAlivePeriod:         10 * time.Second,
		MaxIncomingStreams:      1024,
		MaxIncomingUniStreams:   -1,
		EnableDatagrams:         false,
		InitialPacketSize:       c.initialPktSize,
		DisablePathMTUDiscovery: c.disablePMTUD,
		BrutalTargetMbps:        c.brutalMbps,
	}
	switch c.perfProfile {
	case perf.ProfileLowLatency:
		cfg.InitialStreamReceiveWindow = 256 * 1024
		cfg.MaxStreamReceiveWindow = 1024 * 1024
		cfg.InitialConnectionReceiveWindow = 512 * 1024
		cfg.MaxConnectionReceiveWindow = 4 * 1024 * 1024
	case perf.ProfileHighThroughput:
		cfg.MaxIncomingStreams = 4096
		cfg.InitialStreamReceiveWindow = 1024 * 1024
		cfg.MaxStreamReceiveWindow = 8 * 1024 * 1024
		cfg.InitialConnectionReceiveWindow = 2 * 1024 * 1024
		cfg.MaxConnectionReceiveWindow = 16 * 1024 * 1024
	default:
		cfg.InitialStreamReceiveWindow = 512 * 1024
		cfg.MaxStreamReceiveWindow = 4 * 1024 * 1024
		cfg.InitialConnectionReceiveWindow = 1024 * 1024
		cfg.MaxConnectionReceiveWindow = 8 * 1024 * 1024
	}
	return cfg
}

func (c *QUICCarrier) serverALPNs() []string {
	if len(c.stealthCfg.ALPN) > 0 {
		out := append([]string(nil), c.stealthCfg.ALPN...)
		out = append(out, "h3", session.SessionALPN)
		return dedupeStrings(out)
	}
	if c.stealthCfg.Enabled() {
		return []string{"h3", session.SessionALPN}
	}
	return append([]string(nil), quicDefaultALPNs...)
}

func (c *QUICCarrier) clientALPNs() []string {
	if len(c.stealthCfg.ALPN) > 0 {
		return append([]string(nil), c.stealthCfg.ALPN...)
	}
	if c.stealthCfg.Enabled() {
		return []string{"h3"}
	}
	return []string{session.SessionALPN}
}

func dedupeStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

// ListenPacketConn binds a native QUIC mTLS 1.3 listener over a caller-supplied net.PacketConn
// (such as an isolated asymmetric L3 PacketConn) and closes it when the listener closes.
func (c *QUICCarrier) ListenPacketConn(pc net.PacketConn) (net.Listener, error) {
	if pc == nil {
		return nil, errors.New("packet conn cannot be nil")
	}
	tlsCfg, err := session.ServerTLSConfigWithALPN(c.id, c.peerStore, c.serverALPNs())
	if err != nil {
		return nil, fmt.Errorf("failed to build quic server TLS config: %w", err)
	}
	ql, err := quic.Listen(pc, tlsCfg, c.buildQUICConfig())
	if err != nil {
		return nil, fmt.Errorf("failed to listen on quic packet conn %s: %w", pc.LocalAddr(), err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &quicListener{
		ql:          ql,
		ownedPC:     pc,
		ctx:         ctx,
		cancel:      cancel,
		openTimeout: c.dialTimeout,
	}, nil
}

// DialPacketConn dials remoteAddr over a caller-supplied net.PacketConn with pinned Ed25519
// mTLS 1.3 verification and closes pc when the resulting mux connection closes.
func (c *QUICCarrier) DialPacketConn(ctx context.Context, pc net.PacketConn, remoteAddr net.Addr) (net.Conn, error) {
	if pc == nil {
		return nil, errors.New("packet conn cannot be nil")
	}
	if remoteAddr == nil {
		return nil, errors.New("remote addr cannot be nil")
	}
	tlsCfg, err := session.ClientTLSConfigWithOptions(c.id, c.peerStore, "", c.clientALPNs(), c.stealthCfg.SNI)
	if err != nil {
		return nil, fmt.Errorf("failed to build quic client TLS config: %w", err)
	}
	dialCtx, cancel := withBoundedTimeout(ctx, c.dialTimeout)
	defer cancel()

	qConn, err := quic.Dial(dialCtx, pc, remoteAddr, tlsCfg, c.buildQUICConfig())
	if err != nil {
		return nil, err
	}
	mc := newQUICMuxConn(qConn, c.dialTimeout)
	mc.ownedPC = pc
	return mc, nil
}

// Listen binds a native QUIC mTLS 1.3 UDP listener on addr (host:port).
func (c *QUICCarrier) Listen(addr string) (net.Listener, error) {
	tlsCfg, err := session.ServerTLSConfigWithALPN(c.id, c.peerStore, c.serverALPNs())
	if err != nil {
		return nil, fmt.Errorf("failed to build quic server TLS config: %w", err)
	}
	ql, err := quic.ListenAddr(addr, tlsCfg, c.buildQUICConfig())
	if err != nil {
		return nil, fmt.Errorf("failed to listen on quic %s: %w", addr, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &quicListener{
		ql:          ql,
		ctx:         ctx,
		cancel:      cancel,
		openTimeout: c.dialTimeout,
	}, nil
}

// Dial connects to addr (host:port) over UDP/QUIC with pinned Ed25519 mTLS 1.3 verification
// and returns a net.Conn implementing session.StreamMux.
func (c *QUICCarrier) Dial(ctx context.Context, addr string) (net.Conn, error) {
	tlsCfg, err := session.ClientTLSConfigWithOptions(c.id, c.peerStore, "", c.clientALPNs(), c.stealthCfg.SNI)
	if err != nil {
		return nil, fmt.Errorf("failed to build quic client TLS config: %w", err)
	}
	// Preserve standard QUIC ALPN semantics regardless of stealth host overrides.
	_ = tls.VersionTLS13

	dialCtx, cancel := withBoundedTimeout(ctx, c.dialTimeout)
	defer cancel()

	qConn, err := quic.DialAddr(dialCtx, addr, tlsCfg, c.buildQUICConfig())
	if err != nil {
		return nil, err
	}
	return newQUICMuxConn(qConn, c.dialTimeout), nil
}

type quicListener struct {
	ql          *quic.Listener
	ownedPC     net.PacketConn
	ctx         context.Context
	cancel      context.CancelFunc
	openTimeout time.Duration
	closeOnce   sync.Once
	closeErr    error
}

func (l *quicListener) Accept() (net.Conn, error) {
	qConn, err := l.ql.Accept(l.ctx)
	if err != nil {
		if l.ctx.Err() != nil {
			return nil, net.ErrClosed
		}
		return nil, err
	}
	return newQUICMuxConn(qConn, l.openTimeout), nil
}

func (l *quicListener) Close() error {
	l.closeOnce.Do(func() {
		l.cancel()
		l.closeErr = l.ql.Close()
		if l.ownedPC != nil {
			_ = l.ownedPC.Close()
		}
	})
	return l.closeErr
}

func (l *quicListener) Addr() net.Addr {
	return l.ql.Addr()
}

// quicMuxConn adapts a multiplexed *quic.Conn into both net.Conn (for Carrier.Dial/Listen)
// and session.StreamMux (so session.Session opens/accepts native QUIC streams directly).
type quicMuxConn struct {
	conn        *quic.Conn
	ownedPC     net.PacketConn
	openTimeout time.Duration

	mu       sync.Mutex
	deadline time.Time

	closeOnce sync.Once
	closeErr  error
}

func newQUICMuxConn(conn *quic.Conn, openTimeout time.Duration) *quicMuxConn {
	if openTimeout <= 0 {
		openTimeout = 10 * time.Second
	}
	return &quicMuxConn{
		conn:        conn,
		openTimeout: openTimeout,
	}
}

func (c *quicMuxConn) getDeadline() time.Time {
	c.mu.Lock()
	d := c.deadline
	c.mu.Unlock()
	return d
}

func (c *quicMuxConn) OpenStream() (net.Conn, error) {
	var (
		ctx    context.Context
		cancel context.CancelFunc
	)
	if d := c.getDeadline(); !d.IsZero() {
		ctx, cancel = context.WithDeadline(c.conn.Context(), d)
	} else {
		ctx, cancel = withBoundedTimeout(c.conn.Context(), c.openTimeout)
	}
	defer cancel()

	st, err := c.conn.OpenStreamSync(ctx)
	if err != nil {
		return nil, err
	}
	return &quicStreamConn{
		stream:     st,
		localAddr:  c.conn.LocalAddr(),
		remoteAddr: c.conn.RemoteAddr(),
	}, nil
}

func (c *quicMuxConn) AcceptStream() (net.Conn, error) {
	ctx := c.conn.Context()
	var cancel context.CancelFunc
	if d := c.getDeadline(); !d.IsZero() {
		ctx, cancel = context.WithDeadline(ctx, d)
		defer cancel()
	}

	st, err := c.conn.AcceptStream(ctx)
	if err != nil {
		return nil, err
	}
	return &quicStreamConn{
		stream:     st,
		localAddr:  c.conn.LocalAddr(),
		remoteAddr: c.conn.RemoteAddr(),
	}, nil
}

func (c *quicMuxConn) SetResetEnabled(bool) {
	// Native QUIC isolates stream resets per stream without stalling sibling streams.
}

func (c *quicMuxConn) Close() error {
	c.closeOnce.Do(func() {
		c.closeErr = c.conn.CloseWithError(0, "session closed")
		if c.ownedPC != nil {
			_ = c.ownedPC.Close()
		}
	})
	return c.closeErr
}

func (c *quicMuxConn) Read([]byte) (int, error) {
	return 0, errors.New("quic mux conn requires AcceptStream/OpenStream instead of raw Read")
}

func (c *quicMuxConn) Write([]byte) (int, error) {
	return 0, errors.New("quic mux conn requires AcceptStream/OpenStream instead of raw Write")
}

func (c *quicMuxConn) LocalAddr() net.Addr {
	return c.conn.LocalAddr()
}

func (c *quicMuxConn) RemoteAddr() net.Addr {
	return c.conn.RemoteAddr()
}

func (c *quicMuxConn) SetDeadline(t time.Time) error {
	c.mu.Lock()
	c.deadline = t
	c.mu.Unlock()
	return nil
}

func (c *quicMuxConn) SetReadDeadline(t time.Time) error {
	return c.SetDeadline(t)
}

func (c *quicMuxConn) SetWriteDeadline(time.Time) error {
	return nil
}

// quicStreamConn wraps a single native bidirectional *quic.Stream as a net.Conn with true half-close.
type quicStreamConn struct {
	stream     *quic.Stream
	localAddr  net.Addr
	remoteAddr net.Addr

	cwOnce    sync.Once
	cwErr     error
	closeOnce sync.Once
	closeErr  error
}

func (s *quicStreamConn) Read(p []byte) (int, error) {
	return s.stream.Read(p)
}

func (s *quicStreamConn) Write(p []byte) (int, error) {
	return s.stream.Write(p)
}

// CloseWrite sends a QUIC stream FIN on the send direction only, leaving reads open for half-close.
func (s *quicStreamConn) CloseWrite() error {
	s.cwOnce.Do(func() {
		s.cwErr = s.stream.Close()
	})
	return s.cwErr
}

// Close closes both directions of the QUIC stream (FIN write + STOP_SENDING read cancellation).
func (s *quicStreamConn) Close() error {
	s.closeOnce.Do(func() {
		cwErr := s.CloseWrite()
		s.stream.CancelRead(0)
		s.closeErr = cwErr
	})
	return s.closeErr
}

func (s *quicStreamConn) LocalAddr() net.Addr {
	return s.localAddr
}

func (s *quicStreamConn) RemoteAddr() net.Addr {
	return s.remoteAddr
}

func (s *quicStreamConn) SetDeadline(t time.Time) error {
	return s.stream.SetDeadline(t)
}

func (s *quicStreamConn) SetReadDeadline(t time.Time) error {
	return s.stream.SetReadDeadline(t)
}

func (s *quicStreamConn) SetWriteDeadline(t time.Time) error {
	return s.stream.SetWriteDeadline(t)
}

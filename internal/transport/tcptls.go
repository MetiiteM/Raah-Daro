package transport

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"raah-daro/internal/identity"
	"raah-daro/internal/peer"
	"raah-daro/internal/session"
	"raah-daro/internal/stealth"
)

// TCPTLSCarrier implements the primary pinned mTLS 1.3 over TCP Carrier.
type TCPTLSCarrier struct {
	id          *identity.Identity
	peerStore   *peer.Store
	dialTimeout time.Duration
	stealthCfg  stealth.Config
}

// NewTCPTLSCarrier constructs a TCP+mTLS carrier bound to node identity and pinned peer store.
func NewTCPTLSCarrier(id *identity.Identity, peerStore *peer.Store, dialTimeout time.Duration) (*TCPTLSCarrier, error) {
	return NewTCPTLSCarrierWithStealth(id, peerStore, dialTimeout, stealth.Config{})
}

// NewTCPTLSCarrierWithStealth constructs a TCP+mTLS carrier with optional anti-censorship stealth config.
func NewTCPTLSCarrierWithStealth(id *identity.Identity, peerStore *peer.Store, dialTimeout time.Duration, stealthCfg stealth.Config) (*TCPTLSCarrier, error) {
	if id == nil {
		return nil, errors.New("identity cannot be nil")
	}
	if peerStore == nil {
		return nil, errors.New("peer store cannot be nil")
	}
	if dialTimeout <= 0 {
		dialTimeout = 10 * time.Second
	}
	normStealth, err := stealthCfg.Normalized()
	if err != nil {
		return nil, fmt.Errorf("invalid stealth config for tcp-tls: %w", err)
	}
	return &TCPTLSCarrier{
		id:          id,
		peerStore:   peerStore,
		dialTimeout: dialTimeout,
		stealthCfg:  normStealth,
	}, nil
}

// Name returns "tcp-tls".
func (c *TCPTLSCarrier) Name() string {
	return CarrierTCPTLS
}

// Listen starts a pinned mTLS 1.3 listener on addr (host:port).
// When decoy stealth mode is active, unauthenticated plaintext HTTP or non-mTLS HTTPS probes
// are transparently handed off to DecoyServer while legitimate peers enter Accept().
func (c *TCPTLSCarrier) Listen(addr string) (net.Listener, error) {
	// Accept both baseline and covert ALPNs so stealth clients can omit "raah-daro/1" on the wire.
	alpns := []string{session.SessionALPN, "h2", "http/1.1"}
	if c.stealthCfg.Enabled() {
		alpns = []string{"h2", "http/1.1", session.SessionALPN}
	}
	if len(c.stealthCfg.ALPN) > 0 {
		alpns = append([]string(nil), c.stealthCfg.ALPN...)
		alpns = append(alpns, session.SessionALPN)
	}

	if c.stealthCfg.DecoyEnabled {
		decoySrv, err := stealth.NewDecoyServer(c.stealthCfg)
		if err != nil {
			return nil, fmt.Errorf("failed to initialize decoy server for tcp-tls: %w", err)
		}
		tlsCfg, err := session.ServerTLSConfigForDecoyWithALPN(c.id, c.peerStore, alpns)
		if err != nil {
			return nil, fmt.Errorf("failed to build decoy tcp-tls server config: %w", err)
		}
		rawLn, err := net.Listen("tcp", addr)
		if err != nil {
			return nil, fmt.Errorf("failed to listen on tcp-tls %s: %w", addr, err)
		}
		return newTCPTLSDecoyListener(rawLn, tlsCfg, c.peerStore, decoySrv, c.dialTimeout), nil
	}

	tlsCfg, err := session.ServerTLSConfigWithALPN(c.id, c.peerStore, alpns)
	if err != nil {
		return nil, fmt.Errorf("failed to build tcp-tls server config: %w", err)
	}
	ln, err := tls.Listen("tcp", addr, tlsCfg)
	if err != nil {
		return nil, fmt.Errorf("failed to listen on tcp-tls %s: %w", addr, err)
	}
	return ln, nil
}

// Dial connects to addr (host:port) with pinned mTLS 1.3 verification (and optional ClientHello fragmentation / SNI / covert ALPN).
func (c *TCPTLSCarrier) Dial(ctx context.Context, addr string) (net.Conn, error) {
	alpns := []string{session.SessionALPN}
	if c.stealthCfg.Enabled() {
		if len(c.stealthCfg.ALPN) > 0 {
			alpns = c.stealthCfg.ALPN
		} else {
			alpns = stealth.CovertTCPALPNs
		}
	}

	rawDialer := &net.Dialer{Timeout: c.dialTimeout}
	rawConn, err := rawDialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	if c.stealthCfg.FragmentMax > 0 {
		rawConn = stealth.WrapClientHelloFragmenter(
			rawConn,
			c.stealthCfg.FragmentMin,
			c.stealthCfg.FragmentMax,
			c.stealthCfg.FragmentDelayMin,
			c.stealthCfg.FragmentDelayMax,
		)
	}

	tlsConn, err := newClientTLSConn(rawConn, c.id, c.peerStore, "", alpns, c.stealthCfg)
	if err != nil {
		_ = rawConn.Close()
		return nil, fmt.Errorf("failed to build tcp-tls client config: %w", err)
	}
	hsCtx, cancel := withBoundedTimeout(ctx, c.dialTimeout)
	defer cancel()
	if err := tlsConn.HandshakeContext(hsCtx); err != nil {
		_ = tlsConn.Close()
		return nil, err
	}
	return tlsConn, nil
}

type peekPrefixConn struct {
	net.Conn
	first    byte
	hasFirst bool
}

func (c *peekPrefixConn) NetConn() net.Conn {
	return c.Conn
}

func (c *peekPrefixConn) Read(p []byte) (int, error) {
	if c.hasFirst {
		if len(p) == 0 {
			return 0, nil
		}
		p[0] = c.first
		c.hasFirst = false
		return 1, nil
	}
	return c.Conn.Read(p)
}

type tcpTLSDecoyListener struct {
	tcpLn     net.Listener
	tlsCfg    *tls.Config
	peerStore *peer.Store
	decoySrv  *stealth.DecoyServer
	hsTimeout time.Duration

	ctx       context.Context
	cancel    context.CancelFunc
	acceptCh  chan net.Conn
	doneCh    chan struct{}
	sem       chan struct{}
	closeOnce sync.Once
	errMu     sync.Mutex
	err       error
}

func newTCPTLSDecoyListener(
	tcpLn net.Listener,
	tlsCfg *tls.Config,
	peerStore *peer.Store,
	decoySrv *stealth.DecoyServer,
	hsTimeout time.Duration,
) *tcpTLSDecoyListener {
	if hsTimeout <= 0 {
		hsTimeout = 10 * time.Second
	}
	ctx, cancel := context.WithCancel(context.Background())
	l := &tcpTLSDecoyListener{
		tcpLn:     tcpLn,
		tlsCfg:    tlsCfg,
		peerStore: peerStore,
		decoySrv:  decoySrv,
		hsTimeout: hsTimeout,
		ctx:       ctx,
		cancel:    cancel,
		acceptCh:  make(chan net.Conn),
		doneCh:    make(chan struct{}),
		sem:       make(chan struct{}, 64),
	}
	go l.acceptLoop()
	return l
}

func (l *tcpTLSDecoyListener) setErr(err error) {
	l.errMu.Lock()
	if l.err == nil {
		l.err = err
	}
	l.errMu.Unlock()
}

func (l *tcpTLSDecoyListener) acceptLoop() {
	defer close(l.doneCh)
	for {
		raw, err := l.tcpLn.Accept()
		if err != nil {
			l.setErr(err)
			return
		}
		select {
		case l.sem <- struct{}{}:
			go func(c net.Conn) {
				defer func() { <-l.sem }()
				l.handleConn(c)
			}(raw)
		case <-l.ctx.Done():
			_ = raw.Close()
			l.setErr(net.ErrClosed)
			return
		}
	}
}

func (l *tcpTLSDecoyListener) handleConn(raw net.Conn) {
	_ = raw.SetReadDeadline(time.Now().Add(l.hsTimeout))
	var first [1]byte
	n, err := raw.Read(first[:])
	if err != nil || n != 1 {
		_ = raw.Close()
		return
	}
	_ = raw.SetReadDeadline(time.Time{})

	// Plaintext scanner / browser HTTP probe on TLS port: hand directly to HTTP decoy server.
	if first[0] != 0x16 {
		l.decoySrv.ServeConn(raw, first[:1])
		return
	}

	prefixed := &peekPrefixConn{Conn: raw, first: first[0], hasFirst: true}
	tlsConn := tls.Server(prefixed, l.tlsCfg)

	hsCtx, cancel := context.WithTimeout(l.ctx, l.hsTimeout)
	_ = tlsConn.SetDeadline(time.Now().Add(l.hsTimeout))
	hsErr := tlsConn.HandshakeContext(hsCtx)
	cancel()
	if hsErr != nil {
		_ = tlsConn.Close()
		return
	}
	_ = tlsConn.SetDeadline(time.Time{})

	// Unauthenticated or rogue TLS clients receive believable HTTPS decoy pages instead of tunnel access.
	if err := session.VerifyAuthorizedPeer(tlsConn, l.peerStore); err != nil {
		l.decoySrv.ServeConn(tlsConn, nil)
		return
	}

	select {
	case l.acceptCh <- tlsConn:
	case <-l.ctx.Done():
		_ = tlsConn.Close()
	}
}

func (l *tcpTLSDecoyListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.acceptCh:
		return c, nil
	case <-l.doneCh:
		l.errMu.Lock()
		err := l.err
		l.errMu.Unlock()
		if err == nil {
			err = net.ErrClosed
		}
		return nil, err
	}
}

func (l *tcpTLSDecoyListener) Close() error {
	var closeErr error
	l.closeOnce.Do(func() {
		l.cancel()
		l.setErr(net.ErrClosed)
		closeErr = l.tcpLn.Close()
	})
	return closeErr
}

func (l *tcpTLSDecoyListener) Addr() net.Addr {
	return l.tcpLn.Addr()
}

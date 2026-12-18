package transport

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"raah-daro/internal/identity"
	"raah-daro/internal/peer"
	"raah-daro/internal/perf"
	"raah-daro/internal/session"
	"raah-daro/internal/stealth"
)

const (
	wsMagicGUID           = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
	wsDefaultPath         = "/ws"
	wsMaxUpgradeHeaderLen = 16 * 1024
	wsMaxFramePayload     = 4 * 1024 * 1024
	wsWriteChunkSize      = 32 * 1024

	wsOpCont   = 0x0
	wsOpText   = 0x1
	wsOpBinary = 0x2
	wsOpClose  = 0x8
	wsOpPing   = 0x9
	wsOpPong   = 0xA
)

var wssALPNs = []string{"http/1.1", session.SessionALPN}

// WSSOptions configures performance-tuned framing options for WSSCarrier.
type WSSOptions struct {
	PerfProfile    perf.Profile
	WriteChunkSize int
}

// WSSCarrier implements WebSocket (RFC 6455) inside pinned mTLS 1.3 connections.
type WSSCarrier struct {
	id               *identity.Identity
	peerStore        *peer.Store
	dialTimeout      time.Duration
	handshakeTimeout time.Duration
	stealthCfg       stealth.Config
	writeChunkSize   int
}

// NewWSSCarrier constructs a WebSocket-over-mTLS carrier bound to node identity and peer store.
func NewWSSCarrier(id *identity.Identity, peerStore *peer.Store, dialTimeout, handshakeTimeout time.Duration) (*WSSCarrier, error) {
	return NewWSSCarrierWithStealth(id, peerStore, dialTimeout, handshakeTimeout, stealth.Config{})
}

// NewWSSCarrierWithStealth constructs a WebSocket-over-mTLS carrier with optional stealth and decoy HTTP support.
func NewWSSCarrierWithStealth(id *identity.Identity, peerStore *peer.Store, dialTimeout, handshakeTimeout time.Duration, stealthCfg stealth.Config) (*WSSCarrier, error) {
	return NewWSSCarrierWithOptions(id, peerStore, dialTimeout, handshakeTimeout, stealthCfg, WSSOptions{})
}

// NewWSSCarrierWithOptions constructs a WebSocket-over-mTLS carrier with explicit stealth and performance profile tuning.
func NewWSSCarrierWithOptions(id *identity.Identity, peerStore *peer.Store, dialTimeout, handshakeTimeout time.Duration, stealthCfg stealth.Config, opts WSSOptions) (*WSSCarrier, error) {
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
		return nil, fmt.Errorf("invalid stealth config for wss-tls: %w", err)
	}
	chunkSize := opts.WriteChunkSize
	if chunkSize <= 0 {
		chunkSize = perf.ParamsFor(opts.PerfProfile).WSSChunkSize
	}
	if chunkSize <= 0 {
		chunkSize = wsWriteChunkSize
	}
	return &WSSCarrier{
		id:               id,
		peerStore:        peerStore,
		dialTimeout:      dialTimeout,
		handshakeTimeout: handshakeTimeout,
		stealthCfg:       normStealth,
		writeChunkSize:   chunkSize,
	}, nil
}

// Name returns "wss-tls".
func (c *WSSCarrier) Name() string {
	return CarrierWSS
}

func splitAddrPath(raw string) (hostPort, wsPath string, err error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", "", errors.New("address cannot be empty")
	}
	if strings.Contains(s, "://") {
		ep, perr := ParseEndpoint(s)
		if perr != nil {
			return "", "", perr
		}
		if ep.Path == "" {
			ep.Path = wsDefaultPath
		}
		return ep.Addr, ep.Path, nil
	}

	// Support host:port or host:port/path (brackets protect IPv6 literals)
	slashIdx := -1
	if strings.HasPrefix(s, "[") {
		if closeBr := strings.Index(s, "]"); closeBr != -1 {
			if idx := strings.Index(s[closeBr:], "/"); idx != -1 {
				slashIdx = closeBr + idx
			}
		}
	} else {
		slashIdx = strings.Index(s, "/")
	}

	if slashIdx >= 0 {
		hostPort = s[:slashIdx]
		wsPath = s[slashIdx:]
	} else {
		hostPort = s
		wsPath = wsDefaultPath
	}

	if _, _, splitErr := net.SplitHostPort(hostPort); splitErr != nil {
		return "", "", fmt.Errorf("invalid host:port %q: %w", hostPort, splitErr)
	}
	if wsPath == "" {
		wsPath = wsDefaultPath
	}
	return hostPort, wsPath, nil
}

// Listen starts a pinned mTLS 1.3 WebSocket listener on addr (host:port[/path]).
func (c *WSSCarrier) Listen(addr string) (net.Listener, error) {
	hostPort, wsPath, err := splitAddrPath(addr)
	if err != nil {
		return nil, err
	}

	alpns := append([]string(nil), wssALPNs...)
	if c.stealthCfg.Enabled() && len(c.stealthCfg.ALPN) > 0 {
		alpns = append(append([]string(nil), c.stealthCfg.ALPN...), wssALPNs...)
	}

	if c.stealthCfg.DecoyEnabled {
		decoySrv, err := stealth.NewDecoyServer(c.stealthCfg)
		if err != nil {
			return nil, fmt.Errorf("failed to initialize decoy server: %w", err)
		}
		tlsCfg, err := session.ServerTLSConfigForDecoyWithALPN(c.id, c.peerStore, alpns)
		if err != nil {
			return nil, fmt.Errorf("failed to build decoy wss-tls server config: %w", err)
		}
		rawLn, err := net.Listen("tcp", hostPort)
		if err != nil {
			return nil, fmt.Errorf("failed to listen on wss-tls %s: %w", hostPort, err)
		}
		return newWSSDecoyListener(rawLn, tlsCfg, c.peerStore, decoySrv, wsPath, c.handshakeTimeout, c.writeChunkSize), nil
	}

	tlsCfg, err := session.ServerTLSConfigWithALPN(c.id, c.peerStore, alpns)
	if err != nil {
		return nil, fmt.Errorf("failed to build wss-tls server config: %w", err)
	}

	rawLn, err := net.Listen("tcp", hostPort)
	if err != nil {
		return nil, fmt.Errorf("failed to listen on wss-tls %s: %w", hostPort, err)
	}

	return &wssListener{
		tcpLn:            rawLn,
		tlsCfg:           tlsCfg,
		wsPath:           wsPath,
		handshakeTimeout: c.handshakeTimeout,
		writeChunkSize:   c.writeChunkSize,
	}, nil
}

// Dial connects to addr (host:port[/path]) using pinned mTLS 1.3 + RFC 6455 HTTP Upgrade
// (with optional covert ALPN, SNI, Host/UA camouflage, and TLS ClientHello fragmentation).
func (c *WSSCarrier) Dial(ctx context.Context, addr string) (net.Conn, error) {
	hostPort, wsPath, err := splitAddrPath(addr)
	if err != nil {
		return nil, err
	}

	alpns := wssALPNs
	if c.stealthCfg.Enabled() {
		if len(c.stealthCfg.ALPN) > 0 {
			alpns = c.stealthCfg.ALPN
		} else {
			alpns = stealth.CovertWSSALPNs
		}
	}

	rawDialer := &net.Dialer{Timeout: c.dialTimeout}
	rawConn, err := rawDialer.DialContext(ctx, "tcp", hostPort)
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
		return nil, fmt.Errorf("failed to build wss-tls client config: %w", err)
	}
	hostHeader := hostPort
	if c.stealthCfg.WSSHost != "" {
		hostHeader = c.stealthCfg.WSSHost
	}

	wc := newWSConnWithOptions(tlsConn, true, hostHeader, wsPath, c.handshakeTimeout, c.stealthCfg.WSSUserAgent, c.writeChunkSize)
	hsCtx, cancel := withBoundedTimeout(ctx, c.handshakeTimeout)
	defer cancel()

	if err := wc.HandshakeContext(hsCtx); err != nil {
		_ = wc.Close()
		return nil, err
	}
	return wc, nil
}

func withBoundedTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if deadline, ok := ctx.Deadline(); ok {
		if time.Until(deadline) <= d {
			return ctx, func() {}
		}
	}
	return context.WithTimeout(ctx, d)
}

type wssListener struct {
	tcpLn            net.Listener
	tlsCfg           *tls.Config
	wsPath           string
	handshakeTimeout time.Duration
	writeChunkSize   int
}

func (l *wssListener) Accept() (net.Conn, error) {
	raw, err := l.tcpLn.Accept()
	if err != nil {
		return nil, err
	}
	tlsConn := tls.Server(raw, l.tlsCfg)
	// Return immediately so slowloris peers cannot block Accept(); HandshakeContext
	// or first Read/Write runs the pinned mTLS + RFC 6455 Upgrade per connection.
	return newWSConnWithOptions(tlsConn, false, "", l.wsPath, l.handshakeTimeout, "", l.writeChunkSize), nil
}

func (l *wssListener) Close() error {
	return l.tcpLn.Close()
}

func (l *wssListener) Addr() net.Addr {
	return l.tcpLn.Addr()
}

type wssDecoyListener struct {
	tcpLn          net.Listener
	tlsCfg         *tls.Config
	peerStore      *peer.Store
	decoySrv       *stealth.DecoyServer
	wsPath         string
	hsTimeout      time.Duration
	writeChunkSize int

	ctx       context.Context
	cancel    context.CancelFunc
	acceptCh  chan net.Conn
	doneCh    chan struct{}
	sem       chan struct{}
	closeOnce sync.Once
	errMu     sync.Mutex
	err       error
}

func newWSSDecoyListener(
	tcpLn net.Listener,
	tlsCfg *tls.Config,
	peerStore *peer.Store,
	decoySrv *stealth.DecoyServer,
	wsPath string,
	hsTimeout time.Duration,
	writeChunkSize int,
) *wssDecoyListener {
	ctx, cancel := context.WithCancel(context.Background())
	l := &wssDecoyListener{
		tcpLn:          tcpLn,
		tlsCfg:         tlsCfg,
		peerStore:      peerStore,
		decoySrv:       decoySrv,
		wsPath:         wsPath,
		hsTimeout:      hsTimeout,
		writeChunkSize: writeChunkSize,
		ctx:            ctx,
		cancel:         cancel,
		acceptCh:       make(chan net.Conn),
		doneCh:         make(chan struct{}),
		sem:            make(chan struct{}, 64),
	}
	go l.acceptLoop()
	return l
}

func (l *wssDecoyListener) setErr(err error) {
	l.errMu.Lock()
	if l.err == nil {
		l.err = err
	}
	l.errMu.Unlock()
}

func (l *wssDecoyListener) acceptLoop() {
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

func (l *wssDecoyListener) handleConn(raw net.Conn) {
	tlsConn := tls.Server(raw, l.tlsCfg)
	hsCtx, cancel := context.WithTimeout(l.ctx, l.hsTimeout)
	_ = tlsConn.SetDeadline(time.Now().Add(l.hsTimeout))
	hsErr := tlsConn.HandshakeContext(hsCtx)
	cancel()
	if hsErr != nil {
		_ = tlsConn.Close()
		return
	}
	_ = tlsConn.SetDeadline(time.Time{})

	// Gate 1: Require valid pinned Ed25519 mTLS client cert (already CertificateVerify-validated by TLS 1.3).
	// Unauthenticated scanners or browsers receive normal HTTPS decoy pages without TLS alerts.
	if err := session.VerifyAuthorizedPeer(tlsConn, l.peerStore); err != nil {
		l.decoySrv.ServeConn(tlsConn, nil)
		return
	}

	// Gate 2: Parse HTTP Upgrade request via TeeReader so any wrong-path or non-WS probe
	// replays seamlessly into the HTTP decoy server without exposing 404/426 WebSocket hints.
	_ = tlsConn.SetReadDeadline(time.Now().Add(l.hsTimeout))
	var rawPeek bytes.Buffer
	lr := &io.LimitedReader{R: io.TeeReader(tlsConn, &rawPeek), N: wsMaxUpgradeHeaderLen}
	br := bufio.NewReader(lr)
	req, reqErr := http.ReadRequest(br)
	_ = tlsConn.SetReadDeadline(time.Time{})

	if reqErr != nil || !isValidWSRequest(req, l.wsPath) {
		l.decoySrv.ServeConn(tlsConn, rawPeek.Bytes())
		return
	}
	_ = req.Body.Close()

	wsKey := strings.TrimSpace(req.Header.Get("Sec-WebSocket-Key"))
	accept := computeWebSocketAccept(wsKey)
	reply := fmt.Sprintf(
		"HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n",
		accept,
	)
	_ = tlsConn.SetWriteDeadline(time.Now().Add(l.hsTimeout))
	if _, err := io.WriteString(tlsConn, reply); err != nil {
		_ = tlsConn.Close()
		return
	}
	_ = tlsConn.SetWriteDeadline(time.Time{})

	wc := newWSConnWithOptions(tlsConn, false, "", l.wsPath, l.hsTimeout, "", l.writeChunkSize)
	wc.preserveBufferedBytes(br)
	wc.hsMu.Lock()
	wc.hsDone = true
	wc.hsErr = nil
	wc.hsMu.Unlock()

	select {
	case l.acceptCh <- wc:
	case <-l.ctx.Done():
		_ = wc.Close()
	}
}

func isValidWSRequest(req *http.Request, expectedPath string) bool {
	if req == nil || req.Method != http.MethodGet || req.URL == nil {
		return false
	}
	if !stealth.IsWebSocketPathMatch(req.URL.Path, expectedPath) {
		return false
	}
	if !strings.EqualFold(req.Header.Get("Upgrade"), "websocket") ||
		!headerContainsToken(req.Header.Get("Connection"), "upgrade") ||
		strings.TrimSpace(req.Header.Get("Sec-WebSocket-Version")) != "13" {
		return false
	}
	wsKey := strings.TrimSpace(req.Header.Get("Sec-WebSocket-Key"))
	decodedKey, decErr := base64.StdEncoding.DecodeString(wsKey)
	return decErr == nil && len(decodedKey) == 16
}

func (l *wssDecoyListener) Accept() (net.Conn, error) {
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

func (l *wssDecoyListener) Close() error {
	var closeErr error
	l.closeOnce.Do(func() {
		l.cancel()
		l.setErr(net.ErrClosed)
		closeErr = l.tcpLn.Close()
	})
	return closeErr
}

func (l *wssDecoyListener) Addr() net.Addr {
	return l.tcpLn.Addr()
}

// wsConn wraps a pinned TLS connection with RFC 6455 WebSocket binary stream framing.
type wsConn struct {
	tlsConn          tlsHandshakeConn
	isClient         bool
	hostHeader       string
	userAgent        string
	wsPath           string
	handshakeTimeout time.Duration
	writeChunkSize   int

	hsMu   sync.Mutex
	hsDone bool
	hsErr  error

	reader io.Reader

	readMu     sync.Mutex
	frameBuf   []byte
	readOffset int
	inFragment bool

	writeMu  sync.Mutex
	writeBuf []byte
	closed   atomic.Bool
}

func newWSConn(tlsConn tlsHandshakeConn, isClient bool, hostHeader, wsPath string, hsTimeout time.Duration) *wsConn {
	return newWSConnWithOptions(tlsConn, isClient, hostHeader, wsPath, hsTimeout, "", wsWriteChunkSize)
}

func newWSConnWithStealth(tlsConn tlsHandshakeConn, isClient bool, hostHeader, wsPath string, hsTimeout time.Duration, userAgent string) *wsConn {
	return newWSConnWithOptions(tlsConn, isClient, hostHeader, wsPath, hsTimeout, userAgent, wsWriteChunkSize)
}

func newWSConnWithOptions(tlsConn tlsHandshakeConn, isClient bool, hostHeader, wsPath string, hsTimeout time.Duration, userAgent string, writeChunkSize int) *wsConn {
	if wsPath == "" {
		wsPath = wsDefaultPath
	}
	if writeChunkSize <= 0 {
		writeChunkSize = wsWriteChunkSize
	}
	return &wsConn{
		tlsConn:          tlsConn,
		isClient:         isClient,
		hostHeader:       hostHeader,
		userAgent:        userAgent,
		wsPath:           wsPath,
		handshakeTimeout: hsTimeout,
		writeChunkSize:   writeChunkSize,
		reader:           tlsConn,
	}
}

// NetConn exposes the underlying *tls.Conn so health.ReadTCPInfo unwraps
// *wsConn -> *tls.Conn -> *net.TCPConn for Linux TCP_INFO telemetry.
func (c *wsConn) NetConn() net.Conn {
	return c.tlsConn
}

// HandshakeContext completes the pinned mTLS handshake and RFC 6455 HTTP Upgrade.
func (c *wsConn) HandshakeContext(ctx context.Context) error {
	c.hsMu.Lock()
	defer c.hsMu.Unlock()

	if c.hsDone {
		return c.hsErr
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	if deadline, ok := ctx.Deadline(); ok {
		_ = c.tlsConn.SetDeadline(deadline)
	} else {
		_ = c.tlsConn.SetDeadline(time.Now().Add(c.handshakeTimeout))
	}
	defer func() {
		_ = c.tlsConn.SetDeadline(time.Time{})
	}()

	if err := c.tlsConn.HandshakeContext(ctx); err != nil {
		c.hsErr = err
		c.hsDone = true
		return err
	}

	var err error
	if c.isClient {
		err = c.clientUpgrade()
	} else {
		err = c.serverUpgrade()
	}
	c.hsErr = err
	c.hsDone = true
	return err
}

func (c *wsConn) ensureHandshake() error {
	c.hsMu.Lock()
	done := c.hsDone
	err := c.hsErr
	c.hsMu.Unlock()
	if done {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), c.handshakeTimeout)
	defer cancel()
	return c.HandshakeContext(ctx)
}

func computeWebSocketAccept(key string) string {
	h := sha1.Sum([]byte(key + wsMagicGUID))
	return base64.StdEncoding.EncodeToString(h[:])
}

func headerContainsToken(hdr string, token string) bool {
	for _, part := range strings.Split(hdr, ",") {
		if strings.EqualFold(strings.TrimSpace(part), token) {
			return true
		}
	}
	return false
}

func (c *wsConn) clientUpgrade() error {
	var rawKey [16]byte
	if _, err := rand.Read(rawKey[:]); err != nil {
		return fmt.Errorf("failed to generate websocket key: %w", err)
	}
	wsKey := base64.StdEncoding.EncodeToString(rawKey[:])

	host := c.hostHeader
	if host == "" && c.tlsConn.RemoteAddr() != nil {
		host = c.tlsConn.RemoteAddr().String()
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "GET %s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n", c.wsPath, host)
	if c.userAgent != "" {
		fmt.Fprintf(&sb, "User-Agent: %s\r\nAccept-Language: en-US,en;q=0.9\r\n", c.userAgent)
	}
	fmt.Fprintf(&sb, "Sec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n", wsKey)
	if _, err := io.WriteString(c.tlsConn, sb.String()); err != nil {
		return fmt.Errorf("wss upgrade write failed: %w", err)
	}

	lr := &io.LimitedReader{R: c.tlsConn, N: wsMaxUpgradeHeaderLen}
	br := bufio.NewReader(lr)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodGet})
	if err != nil {
		return fmt.Errorf("wss upgrade response invalid: %w", err)
	}
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusSwitchingProtocols {
		return fmt.Errorf("wss upgrade rejected with HTTP status %d", resp.StatusCode)
	}
	if !strings.EqualFold(resp.Header.Get("Upgrade"), "websocket") {
		return errors.New("wss upgrade response missing Upgrade: websocket")
	}
	if !headerContainsToken(resp.Header.Get("Connection"), "upgrade") {
		return errors.New("wss upgrade response missing Connection: Upgrade")
	}
	expectedAccept := computeWebSocketAccept(wsKey)
	if resp.Header.Get("Sec-WebSocket-Accept") != expectedAccept {
		return errors.New("wss upgrade Sec-WebSocket-Accept mismatch")
	}

	c.preserveBufferedBytes(br)
	return nil
}

func (c *wsConn) serverUpgrade() error {
	lr := &io.LimitedReader{R: c.tlsConn, N: wsMaxUpgradeHeaderLen}
	br := bufio.NewReader(lr)
	req, err := http.ReadRequest(br)
	if err != nil {
		_, _ = io.WriteString(c.tlsConn, "HTTP/1.1 400 Bad Request\r\nConnection: close\r\n\r\n")
		return fmt.Errorf("wss upgrade request invalid: %w", err)
	}
	_ = req.Body.Close()

	if req.Method != http.MethodGet {
		_, _ = io.WriteString(c.tlsConn, "HTTP/1.1 405 Method Not Allowed\r\nConnection: close\r\n\r\n")
		return fmt.Errorf("wss upgrade unexpected HTTP method %q", req.Method)
	}
	if req.URL.Path != c.wsPath {
		_, _ = io.WriteString(c.tlsConn, "HTTP/1.1 404 Not Found\r\nConnection: close\r\n\r\n")
		return fmt.Errorf("wss upgrade path mismatch: got %q expected %q", req.URL.Path, c.wsPath)
	}
	if !strings.EqualFold(req.Header.Get("Upgrade"), "websocket") ||
		!headerContainsToken(req.Header.Get("Connection"), "upgrade") ||
		strings.TrimSpace(req.Header.Get("Sec-WebSocket-Version")) != "13" {
		_, _ = io.WriteString(c.tlsConn, "HTTP/1.1 426 Upgrade Required\r\nSec-WebSocket-Version: 13\r\nConnection: close\r\n\r\n")
		return errors.New("wss upgrade missing required WebSocket headers")
	}

	wsKey := strings.TrimSpace(req.Header.Get("Sec-WebSocket-Key"))
	decodedKey, decErr := base64.StdEncoding.DecodeString(wsKey)
	if decErr != nil || len(decodedKey) != 16 {
		_, _ = io.WriteString(c.tlsConn, "HTTP/1.1 400 Bad Request\r\nConnection: close\r\n\r\n")
		return errors.New("wss upgrade invalid Sec-WebSocket-Key")
	}

	accept := computeWebSocketAccept(wsKey)
	reply := fmt.Sprintf(
		"HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n",
		accept,
	)
	if _, err := io.WriteString(c.tlsConn, reply); err != nil {
		return fmt.Errorf("wss upgrade 101 reply failed: %w", err)
	}

	c.preserveBufferedBytes(br)
	return nil
}

func (c *wsConn) preserveBufferedBytes(br *bufio.Reader) {
	if n := br.Buffered(); n > 0 {
		leftover := make([]byte, n)
		_, _ = io.ReadFull(br, leftover)
		c.reader = io.MultiReader(bytes.NewReader(leftover), c.tlsConn)
	} else {
		c.reader = c.tlsConn
	}
}

func (c *wsConn) Read(p []byte) (int, error) {
	if err := c.ensureHandshake(); err != nil {
		return 0, err
	}

	c.readMu.Lock()
	defer c.readMu.Unlock()

	for {
		if c.readOffset < len(c.frameBuf) {
			n := copy(p, c.frameBuf[c.readOffset:])
			c.readOffset += n
			if c.readOffset >= len(c.frameBuf) {
				c.readOffset = 0
				c.frameBuf = c.frameBuf[:0]
			}
			return n, nil
		}

		var hdr [2]byte
		if _, err := io.ReadFull(c.reader, hdr[:]); err != nil {
			return 0, err
		}

		fin := (hdr[0] & 0x80) != 0
		rsv := hdr[0] & 0x70
		opcode := hdr[0] & 0x0F
		masked := (hdr[1] & 0x80) != 0
		shortLen := hdr[1] & 0x7F

		if rsv != 0 {
			return 0, errors.New("wss frame error: unexpected RSV bits set")
		}
		if !c.isClient && !masked {
			return 0, errors.New("wss protocol error: client frame must be masked")
		}
		if c.isClient && masked {
			return 0, errors.New("wss protocol error: server frame must not be masked")
		}

		var payloadLen uint64
		switch {
		case shortLen < 126:
			payloadLen = uint64(shortLen)
		case shortLen == 126:
			var ext [2]byte
			if _, err := io.ReadFull(c.reader, ext[:]); err != nil {
				return 0, err
			}
			payloadLen = uint64(binary.BigEndian.Uint16(ext[:]))
		default:
			var ext [8]byte
			if _, err := io.ReadFull(c.reader, ext[:]); err != nil {
				return 0, err
			}
			payloadLen = binary.BigEndian.Uint64(ext[:])
		}

		if payloadLen > wsMaxFramePayload {
			return 0, fmt.Errorf("wss frame payload exceeds cap (%d > %d)", payloadLen, wsMaxFramePayload)
		}

		var maskKey [4]byte
		if masked {
			if _, err := io.ReadFull(c.reader, maskKey[:]); err != nil {
				return 0, err
			}
		}

		isControl := (opcode & 0x08) != 0
		if isControl {
			if !fin || payloadLen > 125 {
				return 0, errors.New("wss protocol error: invalid control frame")
			}
			var ctrl [125]byte
			if payloadLen > 0 {
				if _, err := io.ReadFull(c.reader, ctrl[:payloadLen]); err != nil {
					return 0, err
				}
				if masked {
					xorMask(ctrl[:payloadLen], maskKey)
				}
			}
			switch opcode {
			case wsOpClose:
				return 0, io.EOF
			case wsOpPing:
				if c.writeMu.TryLock() {
					_ = c.writeFrameLocked(wsOpPong, ctrl[:payloadLen])
					c.writeMu.Unlock()
				}
			case wsOpPong:
				// discard pong payload
			default:
				return 0, fmt.Errorf("wss protocol error: unknown control opcode 0x%x", opcode)
			}
			continue
		}

		switch opcode {
		case wsOpBinary, wsOpText:
			if c.inFragment {
				return 0, errors.New("wss protocol error: new data frame received while fragmented message incomplete")
			}
			c.inFragment = !fin
		case wsOpCont:
			if !c.inFragment {
				return 0, errors.New("wss protocol error: unexpected continuation frame")
			}
			c.inFragment = !fin
		default:
			return 0, fmt.Errorf("wss protocol error: unsupported data opcode 0x%x", opcode)
		}

		if payloadLen == 0 {
			continue
		}

		nLen := int(payloadLen)
		if cap(c.frameBuf) < nLen {
			c.frameBuf = make([]byte, nLen)
		} else {
			c.frameBuf = c.frameBuf[:nLen]
		}
		if _, err := io.ReadFull(c.reader, c.frameBuf); err != nil {
			c.frameBuf = c.frameBuf[:0]
			return 0, err
		}
		if masked {
			xorMask(c.frameBuf, maskKey)
		}
		c.readOffset = 0
	}
}

func (c *wsConn) Write(p []byte) (int, error) {
	if c.closed.Load() {
		return 0, net.ErrClosed
	}
	if err := c.ensureHandshake(); err != nil {
		return 0, err
	}
	if len(p) == 0 {
		return 0, nil
	}

	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	if c.closed.Load() {
		return 0, net.ErrClosed
	}

	chunkSize := c.writeChunkSize
	if chunkSize <= 0 {
		chunkSize = wsWriteChunkSize
	}
	total := 0
	for total < len(p) {
		end := total + chunkSize
		if end > len(p) {
			end = len(p)
		}
		if err := c.writeFrameLocked(wsOpBinary, p[total:end]); err != nil {
			return total, err
		}
		total = end
	}
	return total, nil
}

func (c *wsConn) writeFrameLocked(opcode byte, payload []byte) error {
	pLen := len(payload)
	hdrLen := 2
	switch {
	case pLen < 126:
	case pLen <= 65535:
		hdrLen += 2
	default:
		hdrLen += 8
	}
	if c.isClient {
		hdrLen += 4
	}

	totalLen := hdrLen + pLen
	if cap(c.writeBuf) < totalLen {
		c.writeBuf = make([]byte, totalLen)
	} else {
		c.writeBuf = c.writeBuf[:totalLen]
	}

	c.writeBuf[0] = 0x80 | (opcode & 0x0F)
	maskBit := byte(0)
	if c.isClient {
		maskBit = 0x80
	}

	off := 2
	switch {
	case pLen < 126:
		c.writeBuf[1] = maskBit | byte(pLen)
	case pLen <= 65535:
		c.writeBuf[1] = maskBit | 126
		binary.BigEndian.PutUint16(c.writeBuf[2:4], uint16(pLen))
		off = 4
	default:
		c.writeBuf[1] = maskBit | 127
		binary.BigEndian.PutUint64(c.writeBuf[2:10], uint64(pLen))
		off = 10
	}

	if c.isClient {
		var maskKey [4]byte
		if _, err := rand.Read(maskKey[:]); err != nil {
			return err
		}
		copy(c.writeBuf[off:off+4], maskKey[:])
		off += 4
		copy(c.writeBuf[off:], payload)
		xorMask(c.writeBuf[off:], maskKey)
	} else {
		copy(c.writeBuf[off:], payload)
	}

	return writeAll(c.tlsConn, c.writeBuf)
}

func writeAll(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}

func xorMask(data []byte, key [4]byte) {
	for i := range data {
		data[i] ^= key[i&3]
	}
}

func (c *wsConn) Close() error {
	if !c.closed.CompareAndSwap(false, true) {
		return nil
	}
	// Do not block on writeMu during Close() because a STALLED stream Write may be
	// holding writeMu waiting on a full kernel send buffer. Closing tlsConn immediately
	// unblocks both Read and Write goroutines cleanly.
	return c.tlsConn.Close()
}

func (c *wsConn) LocalAddr() net.Addr {
	return c.tlsConn.LocalAddr()
}

func (c *wsConn) RemoteAddr() net.Addr {
	return c.tlsConn.RemoteAddr()
}

func (c *wsConn) SetDeadline(t time.Time) error {
	return c.tlsConn.SetDeadline(t)
}

func (c *wsConn) SetReadDeadline(t time.Time) error {
	return c.tlsConn.SetReadDeadline(t)
}

func (c *wsConn) SetWriteDeadline(t time.Time) error {
	return c.tlsConn.SetWriteDeadline(t)
}

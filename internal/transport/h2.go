package transport

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"raah-daro/internal/identity"
	"raah-daro/internal/peer"
	"raah-daro/internal/session"
	"raah-daro/internal/stealth"
)

const h2DefaultPath = "/rd-h2"

// H2Carrier implements bidirectional streaming tunnels over HTTP/2 inside pinned mTLS 1.3 (+ optional uTLS).
type H2Carrier struct {
	id               *identity.Identity
	peerStore        *peer.Store
	dialTimeout      time.Duration
	handshakeTimeout time.Duration
	stealthCfg       stealth.Config
}

var _ Carrier = (*H2Carrier)(nil)

// NewH2CarrierWithStealth constructs an h2-tls carrier bound to node identity, peer store, and stealth config.
func NewH2CarrierWithStealth(id *identity.Identity, peerStore *peer.Store, dialTimeout, handshakeTimeout time.Duration, stealthCfg stealth.Config) (*H2Carrier, error) {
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
		return nil, fmt.Errorf("invalid stealth config for h2-tls: %w", err)
	}
	return &H2Carrier{
		id:               id,
		peerStore:        peerStore,
		dialTimeout:      dialTimeout,
		handshakeTimeout: handshakeTimeout,
		stealthCfg:       normStealth,
	}, nil
}

// Name returns "h2-tls".
func (c *H2Carrier) Name() string {
	return CarrierH2
}

func splitHostPortAndPath(addr, defaultPath string) (hostPort, path string) {
	if idx := strings.IndexByte(addr, '/'); idx >= 0 {
		p := addr[idx:]
		if p == "" {
			p = defaultPath
		}
		return addr[:idx], p
	}
	return addr, defaultPath
}

// Listen binds an HTTP/2 over pinned mTLS 1.3 listener on addr (host:port or host:port/path).
func (c *H2Carrier) Listen(addr string) (net.Listener, error) {
	hostPort, h2Path := splitHostPortAndPath(addr, h2DefaultPath)
	tlsCfg, err := session.ServerTLSConfigWithALPN(c.id, c.peerStore, []string{"h2"})
	if err != nil {
		return nil, fmt.Errorf("failed to build h2-tls server config: %w", err)
	}
	rawLn, err := net.Listen("tcp", hostPort)
	if err != nil {
		return nil, fmt.Errorf("failed to listen on h2-tls %s: %w", hostPort, err)
	}
	var decoySrv *stealth.DecoyServer
	if c.stealthCfg.DecoyEnabled {
		decoySrv, err = stealth.NewDecoyServer(c.stealthCfg)
		if err != nil {
			_ = rawLn.Close()
			return nil, fmt.Errorf("failed to initialize decoy server for h2-tls: %w", err)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	ln := &h2Listener{
		rawLn:     rawLn,
		tlsCfg:    tlsCfg,
		expectedP: h2Path,
		decoySrv:  decoySrv,
		hsTimeout: c.handshakeTimeout,
		ctx:       ctx,
		cancel:    cancel,
		acceptCh:  make(chan net.Conn, 64),
		doneCh:    make(chan struct{}),
	}

	protos := new(http.Protocols)
	protos.SetUnencryptedHTTP2(true)
	ln.httpSrv = &http.Server{
		Protocols:         protos,
		ReadHeaderTimeout: c.handshakeTimeout,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || r.URL.Path != ln.expectedP {
				http.NotFound(w, r)
				return
			}
			fl, ok := w.(http.Flusher)
			if !ok {
				http.Error(w, "streaming unsupported", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusOK)
			fl.Flush()

			streamDone := make(chan struct{})
			var closeOnce sync.Once
			laddr := rawLn.Addr()
			raddr := &net.TCPAddr{}
			if host, port, splitErr := net.SplitHostPort(r.RemoteAddr); splitErr == nil {
				if ip := net.ParseIP(host); ip != nil {
					raddr = &net.TCPAddr{IP: ip}
					_, _ = fmt.Sscanf(port, "%d", &raddr.Port)
				}
			}
			conn := &h2Conn{
				r:          r.Body,
				w:          w,
				fl:         fl,
				localAddr:  laddr,
				remoteAddr: raddr,
				onClose: func() error {
					closeOnce.Do(func() { close(streamDone) })
					return r.Body.Close()
				},
			}
			// The ResponseWriter is valid only until this handler returns.
			// Close serializes with in-flight writes and rejects future writes.
			defer conn.Close()
			select {
			case <-r.Context().Done():
				return
			case ln.acceptCh <- conn:
			case <-ln.ctx.Done():
				closeOnce.Do(func() { close(streamDone) })
				return
			}
			select {
			case <-streamDone:
			case <-r.Context().Done():
			case <-ln.ctx.Done():
			}
		}),
	}

	tlsWrapLn := &h2TLSListener{
		rawLn:     rawLn,
		tlsCfg:    tlsCfg,
		decoySrv:  decoySrv,
		hsTimeout: c.handshakeTimeout,
	}
	go func() {
		defer close(ln.doneCh)
		if err := ln.httpSrv.Serve(tlsWrapLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			ln.setErr(err)
		}
	}()
	return ln, nil
}

// Dial connects to addr (host:port or host:port/path) over HTTP/2 inside mTLS 1.3 / uTLS.
func (c *H2Carrier) Dial(ctx context.Context, addr string) (net.Conn, error) {
	hostPort, h2Path := splitHostPortAndPath(addr, h2DefaultPath)
	dialCtx, cancel := withBoundedTimeout(ctx, c.dialTimeout)
	defer cancel()

	rawDialer := &net.Dialer{Timeout: c.dialTimeout}
	rawConn, err := rawDialer.DialContext(dialCtx, "tcp", hostPort)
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

	tlsConn, err := newClientTLSConn(rawConn, c.id, c.peerStore, "", []string{"h2"}, c.stealthCfg)
	if err != nil {
		_ = rawConn.Close()
		return nil, err
	}
	hsCtx, hsCancel := withBoundedTimeout(dialCtx, c.handshakeTimeout)
	defer hsCancel()
	if err := tlsConn.HandshakeContext(hsCtx); err != nil {
		_ = tlsConn.Close()
		return nil, err
	}

	protos := new(http.Protocols)
	protos.SetUnencryptedHTTP2(true)
	var dialUsed sync.Mutex
	used := false
	tr := &http.Transport{
		Protocols: protos,
		DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
			dialUsed.Lock()
			defer dialUsed.Unlock()
			if used {
				return nil, errors.New("h2 transport connection closed")
			}
			used = true
			return tlsConn, nil
		},
	}

	pr, pw := io.Pipe()
	hostHeader := c.stealthCfg.SNI
	if hostHeader == "" {
		hostHeader = hostPort
	}
	reqURL := &url.URL{
		Scheme: "http",
		Host:   hostHeader,
		Path:   h2Path,
	}
	streamCtx, streamCancel := context.WithCancel(context.Background())
	dialDone := make(chan struct{})
	go func() {
		select {
		case <-dialCtx.Done():
			streamCancel()
		case <-dialDone:
		}
	}()

	req := &http.Request{
		Method:     http.MethodPost,
		URL:        reqURL,
		Host:       hostHeader,
		ProtoMajor: 2,
		ProtoMinor: 0,
		Header: http.Header{
			"Content-Type":  []string{"application/octet-stream"},
			"Cache-Control": []string{"no-store"},
			"User-Agent":    []string{"Mozilla/5.0"},
		},
		Body: pr,
	}

	resp, err := tr.RoundTrip(req.WithContext(streamCtx))
	close(dialDone)
	if err != nil {
		streamCancel()
		_ = pw.Close()
		_ = pr.Close()
		tr.CloseIdleConnections()
		_ = tlsConn.Close()
		return nil, fmt.Errorf("h2 stream open failed: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		streamCancel()
		_ = resp.Body.Close()
		_ = pw.Close()
		tr.CloseIdleConnections()
		_ = tlsConn.Close()
		return nil, fmt.Errorf("h2 tunnel rejected: HTTP %d", resp.StatusCode)
	}

	return &h2Conn{
		r:          resp.Body,
		w:          pw,
		localAddr:  tlsConn.LocalAddr(),
		remoteAddr: tlsConn.RemoteAddr(),
		onClose: func() error {
			streamCancel()
			_ = pw.Close()
			_ = resp.Body.Close()
			tr.CloseIdleConnections()
			return tlsConn.Close()
		},
	}, nil
}

type h2TLSListener struct {
	rawLn     net.Listener
	tlsCfg    *tls.Config
	decoySrv  *stealth.DecoyServer
	hsTimeout time.Duration
}

func (l *h2TLSListener) Accept() (net.Conn, error) {
	for {
		raw, err := l.rawLn.Accept()
		if err != nil {
			return nil, err
		}
		if l.decoySrv != nil {
			_ = raw.SetReadDeadline(time.Now().Add(l.hsTimeout))
			var first [1]byte
			n, rerr := raw.Read(first[:])
			if rerr != nil || n != 1 {
				_ = raw.Close()
				continue
			}
			_ = raw.SetReadDeadline(time.Time{})
			if first[0] != 0x16 {
				go l.decoySrv.ServeConn(raw, first[:1])
				continue
			}
			raw = &peekPrefixConn{Conn: raw, first: first[0], hasFirst: true}
		}
		return &h2PlainConn{Conn: tls.Server(raw, l.tlsCfg)}, nil
	}
}

// h2PlainConn masks concrete *tls.Conn type so http.Server speaks h2 directly over the handshaked TLS stream.
type h2PlainConn struct {
	net.Conn
}

func (l *h2TLSListener) Close() error   { return l.rawLn.Close() }
func (l *h2TLSListener) Addr() net.Addr { return l.rawLn.Addr() }

type h2Listener struct {
	rawLn     net.Listener
	tlsCfg    *tls.Config
	httpSrv   *http.Server
	expectedP string
	decoySrv  *stealth.DecoyServer
	hsTimeout time.Duration

	ctx       context.Context
	cancel    context.CancelFunc
	acceptCh  chan net.Conn
	doneCh    chan struct{}
	closeOnce sync.Once
	errMu     sync.Mutex
	err       error
}

func (l *h2Listener) setErr(err error) {
	l.errMu.Lock()
	if l.err == nil {
		l.err = err
	}
	l.errMu.Unlock()
}

func (l *h2Listener) Accept() (net.Conn, error) {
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
	case <-l.ctx.Done():
		return nil, net.ErrClosed
	}
}

func (l *h2Listener) Close() error {
	var err error
	l.closeOnce.Do(func() {
		l.cancel()
		if l.httpSrv != nil {
			_ = l.httpSrv.Close()
		}
		err = l.rawLn.Close()
	})
	return err
}

func (l *h2Listener) Addr() net.Addr { return l.rawLn.Addr() }

type h2Conn struct {
	r          io.ReadCloser
	w          io.Writer
	fl         http.Flusher
	localAddr  net.Addr
	remoteAddr net.Addr
	onClose    func() error

	writeMu   sync.Mutex
	closeOnce sync.Once
	closed    bool
}

func (h *h2Conn) Read(p []byte) (int, error) {
	return h.r.Read(p)
}

func (h *h2Conn) Write(p []byte) (int, error) {
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	if h.closed {
		return 0, net.ErrClosed
	}
	n, err := h.w.Write(p)
	if h.fl != nil && n > 0 {
		h.fl.Flush()
	}
	return n, err
}

func (h *h2Conn) CloseWrite() error {
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	if c, ok := h.w.(io.Closer); ok {
		return c.Close()
	}
	return nil
}

func (h *h2Conn) Close() error {
	var err error
	h.closeOnce.Do(func() {
		h.writeMu.Lock()
		h.closed = true
		h.writeMu.Unlock()
		if h.onClose != nil {
			err = h.onClose()
		}
	})
	return err
}

func (h *h2Conn) LocalAddr() net.Addr                { return h.localAddr }
func (h *h2Conn) RemoteAddr() net.Addr               { return h.remoteAddr }
func (h *h2Conn) SetDeadline(t time.Time) error      { return nil }
func (h *h2Conn) SetReadDeadline(t time.Time) error  { return nil }
func (h *h2Conn) SetWriteDeadline(t time.Time) error { return nil }

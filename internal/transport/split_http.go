package transport

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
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
	defaultSplitHTTPPath        = "/api/v1/stream"
	splitHTTPMaxPostChunkBytes  = 32 * 1024
	splitHTTPMaxConcurrentPosts = 4
	splitHTTPMaxReorderChunks   = 16
	splitHTTPSessionTTL         = 30 * time.Second
)

// SplitHTTPCarrier implements a decoupled Up/Down HTTP-over-mTLS 1.3 carrier (split-http / xhttp).
// Downlink flows over a streaming GET response while uplink flows over independent sequenced POST
// requests, breaking bidirectional single-flow DPI heuristics and traversing CDNs cleanly.
type SplitHTTPCarrier struct {
	id          *identity.Identity
	peerStore   *peer.Store
	dialTimeout time.Duration
	stealthCfg  stealth.Config
}

var _ Carrier = (*SplitHTTPCarrier)(nil)

// NewSplitHTTPCarrierWithStealth constructs a split-http carrier bound to identity and peerStore.
func NewSplitHTTPCarrierWithStealth(id *identity.Identity, peerStore *peer.Store, dialTimeout time.Duration, stealthCfg stealth.Config) (*SplitHTTPCarrier, error) {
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
		return nil, fmt.Errorf("invalid stealth config for split-http: %w", err)
	}
	return &SplitHTTPCarrier{
		id:          id,
		peerStore:   peerStore,
		dialTimeout: dialTimeout,
		stealthCfg:  normStealth,
	}, nil
}

// Name returns "split-http".
func (c *SplitHTTPCarrier) Name() string {
	return CarrierSplitHTTP
}

func splitAddrAndPath(addr string, defaultPath string) (hostPort, path string, err error) {
	s := strings.TrimSpace(addr)
	if s == "" {
		return "", "", errors.New("split-http address cannot be empty")
	}
	if qIdx := strings.IndexByte(s, '?'); qIdx >= 0 {
		s = s[:qIdx]
	}
	path = defaultPath
	if idx := strings.IndexByte(s, '/'); idx >= 0 {
		path = s[idx:]
		s = s[:idx]
	}
	if _, _, err := net.SplitHostPort(s); err != nil {
		return "", "", fmt.Errorf("invalid split-http host:port %q: %w", s, err)
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return s, path, nil
}

func (c *SplitHTTPCarrier) makeHTTPTransport(hostPort string, alpns []string) *http.Transport {
	return &http.Transport{
		DialTLSContext: func(dialCtx context.Context, _ string, _ string) (net.Conn, error) {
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
			tlsConn, err := newClientTLSConn(rawConn, c.id, c.peerStore, "", alpns, c.stealthCfg)
			if err != nil {
				_ = rawConn.Close()
				return nil, err
			}
			hsCtx, cancel := withBoundedTimeout(dialCtx, c.dialTimeout)
			defer cancel()
			if err := tlsConn.HandshakeContext(hsCtx); err != nil {
				_ = tlsConn.Close()
				return nil, err
			}
			return tlsConn, nil
		},
		MaxIdleConns:        8,
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     60 * time.Second,
	}
}

// Listen starts a pinned mTLS 1.3 HTTP server pairing GET downlink and POST uplink requests by session ID.
func (c *SplitHTTPCarrier) Listen(addr string) (net.Listener, error) {
	hostPort, path, err := splitAddrAndPath(addr, defaultSplitHTTPPath)
	if err != nil {
		return nil, err
	}
	alpns := []string{"http/1.1", session.SessionALPN}
	if len(c.stealthCfg.ALPN) > 0 {
		alpns = append([]string(nil), c.stealthCfg.ALPN...)
	}
	tlsCfg, err := session.ServerTLSConfigWithALPN(c.id, c.peerStore, alpns)
	if err != nil {
		return nil, fmt.Errorf("failed to build split-http server TLS config: %w", err)
	}
	tlsLn, err := tls.Listen("tcp", hostPort, tlsCfg)
	if err != nil {
		return nil, fmt.Errorf("failed to listen on split-http %s: %w", hostPort, err)
	}
	return newSplitHTTPListener(tlsLn, path), nil
}

// Dial opens a decoupled GET (downlink) + sequenced POST (uplink) session over pinned mTLS 1.3 (+ uTLS/frag).
// Supports optional triangular split uplink via query parameter "?tx=<upHost:port[/upPath]>".
func (c *SplitHTTPCarrier) Dial(ctx context.Context, addr string) (net.Conn, error) {
	txSpec := ""
	if qIdx := strings.IndexByte(addr, '?'); qIdx >= 0 {
		if qVals, qErr := url.ParseQuery(addr[qIdx+1:]); qErr == nil {
			txSpec = strings.TrimSpace(qVals.Get("tx"))
		}
	}

	hostPort, path, err := splitAddrAndPath(addr, defaultSplitHTTPPath)
	if err != nil {
		return nil, err
	}
	var sidRaw [16]byte
	if _, err := rand.Read(sidRaw[:]); err != nil {
		return nil, err
	}
	sid := hex.EncodeToString(sidRaw[:])

	alpns := []string{"http/1.1"}
	if len(c.stealthCfg.ALPN) > 0 {
		alpns = c.stealthCfg.ALPN
	}
	tr := c.makeHTTPTransport(hostPort, alpns)

	hostHeader := hostPort
	if c.stealthCfg.SNI != "" {
		hostHeader = c.stealthCfg.SNI
	}
	baseURL := fmt.Sprintf("https://%s%s", hostHeader, path)
	client := &http.Client{Transport: tr}

	upClient := client
	upTr := (*http.Transport)(nil)
	upBaseURL := baseURL
	if txSpec != "" {
		txHostPort, txPath, txErr := splitAddrAndPath(txSpec, path)
		if txErr != nil {
			tr.CloseIdleConnections()
			return nil, fmt.Errorf("invalid split-http tx target %q: %w", txSpec, txErr)
		}
		upTr = c.makeHTTPTransport(txHostPort, alpns)
		upClient = &http.Client{Transport: upTr}
		txHeader := txHostPort
		if c.stealthCfg.SNI != "" {
			txHeader = c.stealthCfg.SNI
		}
		upBaseURL = fmt.Sprintf("https://%s%s", txHeader, txPath)
	}

	downCtx, downCancel := context.WithCancel(context.Background())
	downURL := fmt.Sprintf("%s?sid=%s", baseURL, url.QueryEscape(sid))
	req, err := http.NewRequestWithContext(downCtx, http.MethodGet, downURL, nil)
	if err != nil {
		downCancel()
		tr.CloseIdleConnections()
		if upTr != nil {
			upTr.CloseIdleConnections()
		}
		return nil, err
	}
	req.Header.Set("Cache-Control", "no-store")
	req.Header.Set("Accept", "application/octet-stream")

	dialCtx, dialCancel := withBoundedTimeout(ctx, c.dialTimeout)
	defer dialCancel()
	type respResult struct {
		resp *http.Response
		err  error
	}
	resCh := make(chan respResult, 1)
	go func() {
		r, e := client.Do(req)
		resCh <- respResult{resp: r, err: e}
	}()

	var resp *http.Response
	select {
	case res := <-resCh:
		if res.err != nil {
			downCancel()
			tr.CloseIdleConnections()
			if upTr != nil {
				upTr.CloseIdleConnections()
			}
			return nil, res.err
		}
		resp = res.resp
	case <-dialCtx.Done():
		downCancel()
		tr.CloseIdleConnections()
		if upTr != nil {
			upTr.CloseIdleConnections()
		}
		return nil, dialCtx.Err()
	}

	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		downCancel()
		tr.CloseIdleConnections()
		if upTr != nil {
			upTr.CloseIdleConnections()
		}
		return nil, fmt.Errorf("split-http downlink rejected with status %d", resp.StatusCode)
	}

	remoteAddr, _ := net.ResolveTCPAddr("tcp", hostPort)
	if remoteAddr == nil {
		remoteAddr = &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 443}
	}
	return &splitHTTPClientConn{
		client:    upClient,
		transport: tr,
		upTr:      upTr,
		baseURL:   upBaseURL,
		sid:       sid,
		downBody:  resp.Body,
		downCtx:   downCtx, downCancel: downCancel,
		remoteAddr: remoteAddr,
		localAddr:  &net.TCPAddr{IP: net.IPv4zero, Port: 0},
	}, nil
}

type splitHTTPClientConn struct {
	client     *http.Client
	transport  *http.Transport
	upTr       *http.Transport
	baseURL    string
	sid        string
	downBody   io.ReadCloser
	downCtx    context.Context
	downCancel context.CancelFunc
	localAddr  net.Addr
	remoteAddr net.Addr

	writeMu   sync.Mutex
	seq       atomic.Uint64
	closed    atomic.Bool
	closeOnce sync.Once
}

func (c *splitHTTPClientConn) Read(p []byte) (int, error) {
	if c.closed.Load() {
		return 0, net.ErrClosed
	}
	return c.downBody.Read(p)
}

func (c *splitHTTPClientConn) Write(p []byte) (int, error) {
	if c.closed.Load() {
		return 0, net.ErrClosed
	}
	if len(p) == 0 {
		return 0, nil
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	// Bound outstanding sequence numbers as well as the number of workers.
	// A slow first POST must not allow later successes to outrun the receiver.
	written := 0
	for written < len(p) {
		ctx, cancel := context.WithTimeout(c.downCtx, 60*time.Second)
		var wg sync.WaitGroup
		var once sync.Once
		var first error
		end := written
		for n := 0; n < splitHTTPMaxConcurrentPosts && end < len(p); n++ {
			off := end
			end = min(end+splitHTTPMaxPostChunkBytes, len(p))
			chunk := p[off:end]
			seq := c.seq.Add(1)
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := c.sendPostChunk(ctx, seq, chunk); err != nil {
					once.Do(func() { first = err; cancel() })
				}
			}()
		}
		wg.Wait()
		cancel()
		if first != nil {
			_ = c.Close()
			return written, first
		}
		written = end
	}
	return written, nil
}

func (c *splitHTTPClientConn) sendPostChunk(ctx context.Context, seq uint64, chunk []byte) error {
	if c.closed.Load() {
		return net.ErrClosed
	}
	postURL := fmt.Sprintf("%s?sid=%s&seq=%d", c.baseURL, url.QueryEscape(c.sid), seq)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, postURL, bytes.NewReader(chunk))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Cache-Control", "no-store")
	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("split-http uplink rejected with status %d", resp.StatusCode)
	}
	return nil
}

func (c *splitHTTPClientConn) Close() error {
	c.closeOnce.Do(func() {
		c.closed.Store(true)
		c.downCancel()
		_ = c.downBody.Close()
		// Best-effort FIN notification so server tears down immediately.
		finURL := fmt.Sprintf("%s?sid=%s&fin=1", c.baseURL, url.QueryEscape(c.sid))
		if req, err := http.NewRequest(http.MethodDelete, finURL, nil); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if resp, err := c.client.Do(req.WithContext(ctx)); err == nil {
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
			}
		}

		c.transport.CloseIdleConnections()
		if c.upTr != nil {
			c.upTr.CloseIdleConnections()
		}
	})
	return nil
}

func (c *splitHTTPClientConn) LocalAddr() net.Addr              { return c.localAddr }
func (c *splitHTTPClientConn) RemoteAddr() net.Addr             { return c.remoteAddr }
func (c *splitHTTPClientConn) SetDeadline(time.Time) error      { return nil }
func (c *splitHTTPClientConn) SetReadDeadline(time.Time) error  { return nil }
func (c *splitHTTPClientConn) SetWriteDeadline(time.Time) error { return nil }

type splitHTTPServerConn struct {
	sid        string
	localAddr  net.Addr
	remoteAddr net.Addr

	upR       *io.PipeReader
	upW       *io.PipeWriter
	upOrderMu sync.Mutex
	upNextSeq uint64
	upPending map[uint64][]byte

	downMu    sync.Mutex
	downW     http.ResponseWriter
	downFlush http.Flusher
	downDone  chan struct{}
	closed    atomic.Bool
	closeOnce sync.Once
	onClose   func()
	lastSeq   atomic.Uint64
}

func (s *splitHTTPServerConn) Read(p []byte) (int, error) {
	return s.upR.Read(p)
}

func (s *splitHTTPServerConn) Write(p []byte) (int, error) {
	if s.closed.Load() {
		return 0, net.ErrClosed
	}
	s.downMu.Lock()
	defer s.downMu.Unlock()
	if s.closed.Load() {
		return 0, net.ErrClosed
	}
	n, err := s.downW.Write(p)
	if err == nil && s.downFlush != nil {
		s.downFlush.Flush()
	}
	return n, err
}

func (s *splitHTTPServerConn) Close() error {
	s.closeOnce.Do(func() {
		s.closed.Store(true)
		_ = s.upW.Close()
		_ = s.upR.Close()
		close(s.downDone)
		if s.onClose != nil {
			s.onClose()
		}
	})
	return nil
}

func (s *splitHTTPServerConn) LocalAddr() net.Addr              { return s.localAddr }
func (s *splitHTTPServerConn) RemoteAddr() net.Addr             { return s.remoteAddr }
func (s *splitHTTPServerConn) SetDeadline(time.Time) error      { return nil }
func (s *splitHTTPServerConn) SetReadDeadline(time.Time) error  { return nil }
func (s *splitHTTPServerConn) SetWriteDeadline(time.Time) error { return nil }

type splitHTTPListener struct {
	ln        net.Listener
	path      string
	srv       *http.Server
	acceptCh  chan net.Conn
	doneCh    chan struct{}
	closeOnce sync.Once

	mu       sync.Mutex
	sessions map[string]*splitHTTPServerConn
}

func newSplitHTTPListener(ln net.Listener, path string) *splitHTTPListener {
	l := &splitHTTPListener{
		ln:       ln,
		path:     path,
		acceptCh: make(chan net.Conn, 64),
		doneCh:   make(chan struct{}),
		sessions: make(map[string]*splitHTTPServerConn),
	}
	l.srv = &http.Server{
		Handler:           http.HandlerFunc(l.serveHTTP),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		_ = l.srv.Serve(ln)
		l.closeOnce.Do(func() {
			close(l.doneCh)
		})
	}()
	return l
}

func (l *splitHTTPListener) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != l.path {
		http.NotFound(w, r)
		return
	}
	sid := strings.TrimSpace(r.URL.Query().Get("sid"))
	if len(sid) < 8 || len(sid) > 64 {
		http.Error(w, "invalid session", http.StatusBadRequest)
		return
	}

	switch r.Method {
	case http.MethodGet:
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Accel-Buffering", "no")
		upR, upW := io.Pipe()
		remoteAddr, _ := net.ResolveTCPAddr("tcp", r.RemoteAddr)
		if remoteAddr == nil {
			remoteAddr = &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0}
		}
		sc := &splitHTTPServerConn{
			sid:        sid,
			localAddr:  l.ln.Addr(),
			remoteAddr: remoteAddr,
			upR:        upR,
			upW:        upW,
			downW:      w,
			downFlush:  flusher,
			downDone:   make(chan struct{}),
		}
		sc.onClose = func() {
			l.mu.Lock()
			if l.sessions[sid] == sc {
				delete(l.sessions, sid)
			}
			l.mu.Unlock()
		}
		// The handler must outlive any Write or Flush using w.
		defer func() {
			_ = sc.Close()
			sc.downMu.Lock()
			sc.downMu.Unlock()
		}()

		l.mu.Lock()
		prev := l.sessions[sid]
		l.sessions[sid] = sc
		l.mu.Unlock()
		w.WriteHeader(http.StatusOK)
		flusher.Flush()
		if prev != nil {
			_ = prev.Close()
		}
		select {
		case l.acceptCh <- sc:
		case <-sc.downDone:
			return
		case <-r.Context().Done():
			return
		case <-l.doneCh:
			return
		}
		select {
		case <-sc.downDone:
		case <-r.Context().Done():
		case <-l.doneCh:
		}

	case http.MethodPost:
		l.mu.Lock()
		sc := l.sessions[sid]
		l.mu.Unlock()
		if sc == nil || sc.closed.Load() {
			http.Error(w, "session not found", http.StatusNotFound)
			return
		}
		seq, err := strconv.ParseUint(r.URL.Query().Get("seq"), 10, 64)
		if err != nil || seq == 0 {
			http.Error(w, "invalid sequence", 400)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, splitHTTPMaxPostChunkBytes+1))
		if err != nil || len(body) == 0 || len(body) > splitHTTPMaxPostChunkBytes {
			http.Error(w, "invalid chunk", 400)
			return
		}
		if len(body) > 0 {
			if err := sc.deliverOrderedUplink(seq, body); err != nil {
				http.Error(w, "session closed", http.StatusGone)
				return
			}
		}
		w.WriteHeader(http.StatusNoContent)

	case http.MethodDelete:
		l.mu.Lock()
		sc := l.sessions[sid]
		l.mu.Unlock()
		if sc != nil {
			_ = sc.Close()
		}
		w.WriteHeader(http.StatusNoContent)

	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (l *splitHTTPListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.acceptCh:
		return c, nil
	case <-l.doneCh:
		return nil, net.ErrClosed
	}
}

func (l *splitHTTPListener) Close() error {
	var err error
	l.closeOnce.Do(func() {
		close(l.doneCh)
		l.mu.Lock()
		sessions := l.sessions
		l.sessions = make(map[string]*splitHTTPServerConn)
		l.mu.Unlock()
		// Each session's onClose callback takes l.mu.
		for _, sc := range sessions {
			_ = sc.Close()
		}
		err = l.srv.Close()
	})
	return err
}

func (l *splitHTTPListener) Addr() net.Addr {
	return l.ln.Addr()
}

func (s *splitHTTPServerConn) deliverOrderedUplink(seq uint64, data []byte) error {
	s.upOrderMu.Lock()
	defer s.upOrderMu.Unlock()
	if seq == 0 {
		_, err := s.upW.Write(data)
		return err
	}

	if s.upNextSeq == 0 {
		s.upNextSeq = 1
	}
	if s.upPending == nil {
		s.upPending = make(map[uint64][]byte)
	}
	if seq < s.upNextSeq {

		return nil // Duplicate/stale chunk
	}
	if seq > s.upNextSeq {
		if _, exists := s.upPending[seq]; exists {
			return nil
		}
		if seq-s.upNextSeq > splitHTTPMaxReorderChunks || len(s.upPending) >= splitHTTPMaxReorderChunks {

			return errors.New("split-http reorder window exceeded")
		}
		cp := make([]byte, len(data))
		copy(cp, data)
		s.upPending[seq] = cp

		return nil
	}
	// Keep delivery serialized until all contiguous pipe writes finish.
	ready := make([][]byte, 0, 4)
	ready = append(ready, data)
	s.upNextSeq++
	for {
		next, ok := s.upPending[s.upNextSeq]
		if !ok {
			break
		}
		delete(s.upPending, s.upNextSeq)
		ready = append(ready, next)
		s.upNextSeq++
	}

	for _, chunk := range ready {
		if _, err := s.upW.Write(chunk); err != nil {
			return err
		}
	}
	return nil
}

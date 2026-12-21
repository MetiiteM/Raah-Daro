package linktest

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	quic "github.com/quic-go/quic-go"
	"raah-daro/internal/transport"
)

const (
	linktestALPN    = "raah-daro-lt/1"
	linktestH2Path  = "/rd-lt-h2"
	wsGUID          = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
	maxProbePayload = 100_000_000
)

// Server runs temporary ephemeral dedicated-port probe listeners (TCP-TLS, TCP-TLS-Stealth,
// TCP-TLS-Chrome, H2-TLS, WSS-TLS, Split-HTTP, WS-Plain, QUIC, UDP-Obfs, Asymmetric-QUIC)
// on the Kharej side so the Iran side can benchmark every transport bidirectionally.
type Server struct {
	mtuPC         net.PacketConn
	wgPC          net.PacketConn
	life          context.Context
	reverseSlot   chan struct{}
	cfg           ServerConfig
	tlsCfg        *tls.Config
	protoPorts    map[string]int
	tcpLns        []net.Listener
	wssLns        []net.Listener
	quicLns       []*quic.Listener
	quicPC        net.PacketConn
	obfsLn        *quic.Listener
	obfsPC        net.PacketConn
	asymLn        *quic.Listener
	asymCloser    io.Closer
	h2Srv         *http.Server
	asymReady     bool
	asymNote      string
	spoofMu       sync.Mutex
	spoofHits     map[string]int
	splitMu       sync.Mutex
	splitSessions map[string]*ltSplitConn
	h2Ch          chan net.Conn
	cancel        context.CancelFunc
	wg            sync.WaitGroup
	stopOnce      sync.Once
}

// StartServer binds dedicated ephemeral listeners per transport protocol across BasePort..BasePort+11
// plus optional Asymmetric-QUIC (AsymPort UDP).
func StartServer(rawCfg ServerConfig) (*Server, error) {
	cfg := rawCfg.withDefaults()
	if cfg.Managed {
		for _, p := range []string{"tcp-tls-stealth", "tcp-tls-chrome", "ws-plain"} {
			delete(cfg.ProtocolPorts, p)
		}
	}
	if cfg.only != "" {
		cfg.ProtocolPorts = map[string]int{cfg.only: cfg.BasePort}
		cfg.ObfsPort = cfg.BasePort
		cfg.AsymPort = cfg.BasePort
	}
	if !cfg.EnableDNS {
		delete(cfg.ProtocolPorts, "dnstt")
	}
	// Emergency ICMP Echo linktest requires Linux CAP_NET_RAW; skip cleanly unless wired.
	delete(cfg.ProtocolPorts, "icmp")
	cert, err := generateEphemeralCert()
	if err != nil {
		return nil, fmt.Errorf("linktest cert: %w", err)
	}

	tlsCfg := &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS13,
		NextProtos:   []string{linktestALPN, "h2", "http/1.1", "h3"},
	}

	var cleanups []func()
	cleanupAll := func() {
		for i := len(cleanups) - 1; i >= 0; i-- {
			cleanups[i]()
		}
	}

	protoPorts := make(map[string]int, len(cfg.ProtocolPorts))
	for k, v := range cfg.ProtocolPorts {
		protoPorts[k] = v
	}

	// Dedicated TLS/TCP listeners (tcp-tls, tcp-tls-stealth, tcp-tls-chrome, h2-tls).
	tcpBound := make(map[int]bool)
	var tcpLns []net.Listener
	var primaryTCPAddr net.Addr
	for _, proto := range []string{"tcp-tls", "tcp-tls-stealth", "tcp-tls-chrome", "h2-tls"} {
		port := protoPorts[proto]
		if port <= 0 || tcpBound[port] {
			continue
		}
		addr := net.JoinHostPort(cfg.BindAddr, strconv.Itoa(port))
		raw, lErr := net.Listen("tcp", addr)
		if lErr != nil {
			cleanupAll()
			return nil, fmt.Errorf("linktest %s listen %s: %w", proto, addr, lErr)
		}
		ln := tls.NewListener(raw, tlsCfg)
		tcpBound[port] = true
		tcpLns = append(tcpLns, ln)
		if primaryTCPAddr == nil {
			primaryTCPAddr = ln.Addr()
		}
		cleanups = append(cleanups, func() { _ = ln.Close() })
	}

	// Dedicated WSS / Split-HTTP / WS-Plain listeners (wss-tls, split-http, ws-plain).
	wssBound := make(map[int]bool)
	var wssLns []net.Listener
	for _, proto := range []string{"wss-tls", "split-http", "ws-plain"} {
		port := protoPorts[proto]
		if port <= 0 || wssBound[port] || tcpBound[port] {
			continue
		}
		addr := net.JoinHostPort(cfg.BindAddr, strconv.Itoa(port))
		raw, lErr := net.Listen("tcp", addr)
		if lErr != nil {
			cleanupAll()
			return nil, fmt.Errorf("linktest %s listen %s: %w", proto, addr, lErr)
		}
		wssBound[port] = true
		wssLns = append(wssLns, raw)
		cleanups = append(cleanups, func() { _ = raw.Close() })
	}

	// Dedicated native QUIC listener (quic).
	var quicLns []*quic.Listener
	var quicPC net.PacketConn
	if quicPort := protoPorts["quic"]; quicPort > 0 {
		quicAddr := net.JoinHostPort(cfg.BindAddr, strconv.Itoa(quicPort))
		// Own the packet socket so Close releases the test port even while
		// QUIC still retains draining connections.
		pc, err := net.ListenPacket("udp", quicAddr)
		if err != nil {
			cleanupAll()
			return nil, fmt.Errorf("linktest quic listen %s: %w", quicAddr, err)
		}
		quicPC = pc
		cleanups = append(cleanups, func() { _ = pc.Close() })
		qLn, qErr := quic.Listen(pc, tlsCfg, &quic.Config{
			HandshakeIdleTimeout: 12 * time.Second,
			MaxIdleTimeout:       90 * time.Second,
		})
		if qErr != nil {
			cleanupAll()
			return nil, fmt.Errorf("linktest quic listen %s: %w", quicAddr, qErr)
		}
		quicLns = append(quicLns, qLn)
		cleanups = append(cleanups, func() { _ = qLn.Close() })
	}

	// Dedicated UDP-Obfs QUIC listener (udp-obfs).
	var obfsLn *quic.Listener
	var obfsWrappedPC net.PacketConn
	if protoPorts["udp-obfs"] > 0 {
		obfsAddr := net.JoinHostPort(cfg.BindAddr, strconv.Itoa(cfg.ObfsPort))
		obfsRawPC, err := net.ListenPacket("udp", obfsAddr)
		if err != nil {
			cleanupAll()
			return nil, fmt.Errorf("linktest udp-obfs listen %s: %w", obfsAddr, err)
		}
		cleanups = append(cleanups, func() { _ = obfsRawPC.Close() })
		obfsWrappedPC, err = newLTObfsPacketConn(obfsRawPC, "")
		if err != nil {
			cleanupAll()
			return nil, err
		}
		cleanups = append(cleanups, func() { _ = obfsWrappedPC.Close() })
		obfsLn, err = quic.Listen(obfsWrappedPC, tlsCfg, &quic.Config{
			HandshakeIdleTimeout: 12 * time.Second,
			MaxIdleTimeout:       90 * time.Second,
		})
		if err != nil {
			cleanupAll()
			return nil, fmt.Errorf("linktest quic-obfs listen %s: %w", obfsAddr, err)
		}
		cleanups = append(cleanups, func() { _ = obfsLn.Close() })
	}

	var wgPC net.PacketConn
	if port := protoPorts["wg-udp"]; port > 0 {
		pc, e := net.ListenPacket("udp", net.JoinHostPort(cfg.BindAddr, strconv.Itoa(port)))
		if e != nil {
			cleanupAll()
			return nil, e
		}
		wgPC = transport.WGProbePacketConn(pc)
		cleanups = append(cleanups, func() { _ = wgPC.Close() })
		ln, e := quic.Listen(wgPC, tlsCfg, &quic.Config{InitialPacketSize: 1200, DisablePathMTUDiscovery: true})
		if e != nil {
			cleanupAll()
			return nil, e
		}
		quicLns = append(quicLns, ln)
		cleanups = append(cleanups, func() { _ = ln.Close() })
	}
	if port := protoPorts["dnstt"]; port > 0 {
		pc, e := net.ListenPacket("udp", net.JoinHostPort(cfg.BindAddr, strconv.Itoa(port)))
		if e != nil {
			cleanupAll()
			return nil, e
		}
		tcpLns = append(tcpLns, transport.DNSProbeListener(pc, tlsCfg))
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{
		cfg: cfg, life: ctx, wgPC: wgPC, reverseSlot: make(chan struct{}, 1),
		tlsCfg:        tlsCfg,
		protoPorts:    protoPorts,
		tcpLns:        tcpLns,
		wssLns:        wssLns,
		quicLns:       quicLns,
		quicPC:        quicPC,
		obfsLn:        obfsLn,
		obfsPC:        obfsWrappedPC,
		spoofHits:     make(map[string]int),
		splitSessions: make(map[string]*ltSplitConn),
		h2Ch:          make(chan net.Conn, 64),
		cancel:        cancel,
	}
	h2Protos := new(http.Protocols)
	h2Protos.SetUnencryptedHTTP2(true)
	s.h2Srv = &http.Server{
		Protocols:         h2Protos,
		ReadHeaderTimeout: 10 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || r.URL.Path != linktestH2Path {
				http.NotFound(w, r)
				return
			}
			fl, ok := w.(http.Flusher)
			if !ok {
				http.Error(w, "streaming unsupported", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			w.WriteHeader(http.StatusOK)
			fl.Flush()
			s.handleProbeStream(&h2ProbeRW{r: r.Body, w: w, fl: fl})
		}),
	}
	go func() {
		_ = s.h2Srv.Serve(&chanListener{ch: s.h2Ch, addr: primaryTCPAddr, done: ctx.Done()})
	}()

	if (!cfg.Managed && cfg.only == "") || cfg.only == "asymmetric-quic" || (cfg.Managed && cfg.EnableAsymmetric) {
		if cfg.only != "" || cfg.Managed {
			cfg.AsymReturnIP = ""
			cfg.SpoofSourceIPs = nil
		}

		asymLn, asymCloser, asymBindErr := listenAsymmetricQUIC(cfg, tlsCfg, func(tok, observedSrc, claimedSrc, tag string) {
			if !s.isAuthorizedToken(tok) {
				return
			}
			if claimedSrc != "" {
				s.recordSpoofHit(claimedSrc, observedSrc)
			}
			if tag != "" {
				s.recordSpoofMatrixHit(tag)
			}
		})
		s.asymLn = asymLn
		s.asymCloser = asymCloser
		s.asymReady = asymBindErr == nil
		if asymBindErr != nil {
			s.asymNote = asymBindErr.Error()
		}
	}

	for _, ln := range s.tcpLns {
		s.wg.Add(1)
		go s.serveTCPListener(ctx, ln)
	}
	for _, ln := range s.wssLns {
		s.wg.Add(1)
		go s.serveWSSListener(ctx, ln)
	}
	for _, qLn := range s.quicLns {
		s.wg.Add(1)
		go s.serveQUIC(ctx, qLn)
	}
	if s.obfsLn != nil {
		s.wg.Add(1)
		go s.serveQUIC(ctx, s.obfsLn)
	}
	if s.asymLn != nil {
		s.wg.Add(1)
		go s.serveQUIC(ctx, s.asymLn)
	}

	s.startMTU()
	return s, nil
}

func (s *Server) recordSpoofHit(claimedIP, observedSrc string) {
	s.spoofMu.Lock()
	defer s.spoofMu.Unlock()
	// Prefer counting exact source preservation when observed matches claimed, or fallback to claimed key with SNAT tracking.
	key := claimedIP
	if observedSrc != "" && observedSrc != claimedIP {
		key = claimedIP + "|snat:" + observedSrc
	}
	if len(s.spoofHits) < 512 {
		s.spoofHits[key]++
	}
}

func (s *Server) recordSpoofMatrixHit(tag string) {
	s.spoofMu.Lock()
	defer s.spoofMu.Unlock()
	if len(s.spoofHits) < 512 {
		s.spoofHits["matrix:"+tag]++
	}
}

// Token returns the active one-time authorization token required by clients.
func (s *Server) Token() string {
	return s.cfg.Token
}

// BasePort returns the bound TCP-TLS base port.
func (s *Server) BasePort() int {
	if len(s.tcpLns) > 0 && s.tcpLns[0] != nil {
		if addr, ok := s.tcpLns[0].Addr().(*net.TCPAddr); ok {
			return addr.Port
		}
	}
	return s.cfg.BasePort
}

// WSSPort returns the bound WSS-TLS port.
func (s *Server) WSSPort() int {
	if len(s.wssLns) > 0 && s.wssLns[0] != nil {
		if addr, ok := s.wssLns[0].Addr().(*net.TCPAddr); ok {
			return addr.Port
		}
	}
	return s.cfg.WSSPort
}

// ProtocolPorts returns a copy of the dedicated port assignments per protocol.
func (s *Server) ProtocolPorts() map[string]int {
	out := make(map[string]int, len(s.protoPorts))
	for k, v := range s.protoPorts {
		out[k] = v
	}
	return out
}

// PortFor returns the bound port assigned to proto.
func (s *Server) PortFor(proto string) int {
	if p := s.protoPorts[strings.ToLower(strings.TrimSpace(proto))]; p > 0 {
		return p
	}
	return s.BasePort()
}

// AsymPort returns the bound Asymmetric-QUIC probe port.
func (s *Server) AsymPort() int {
	if s.asymLn != nil {
		if addr, ok := s.asymLn.Addr().(*net.UDPAddr); ok {
			return addr.Port
		}
	}
	return s.cfg.AsymPort
}

// ObfsPort returns the bound UDP-Obfs probe port.
func (s *Server) ObfsPort() int {
	if s.obfsPC != nil {
		if addr, ok := s.obfsPC.LocalAddr().(*net.UDPAddr); ok {
			return addr.Port
		}
	}
	return s.cfg.ObfsPort
}

// AsymReady reports whether CAP_NET_RAW raw L3 capability and listener are active on this host.
func (s *Server) AsymReady() bool {
	return s.asymReady
}

// AsymNote returns an informational reason if Asymmetric raw capability is unavailable.
func (s *Server) AsymNote() string {
	return s.asymNote
}

// Close shuts down all temporary linktest listeners and waits for active handlers to exit.
func (s *Server) Close() error {
	s.stopOnce.Do(func() {
		s.cancel()
		if s.mtuPC != nil {
			s.mtuPC.Close()
		}
		for _, ln := range s.tcpLns {
			if ln != nil {
				_ = ln.Close()
			}
		}
		for _, ln := range s.wssLns {
			if ln != nil {
				_ = ln.Close()
			}
		}
		for _, qLn := range s.quicLns {
			if qLn != nil {
				_ = qLn.Close()
			}
		}
		if s.quicPC != nil {
			_ = s.quicPC.Close()
		}
		if s.wgPC != nil {
			_ = s.wgPC.Close()
		}
		if s.h2Srv != nil {
			_ = s.h2Srv.Close()
		}
		if s.obfsLn != nil {
			_ = s.obfsLn.Close()
		}
		if s.obfsPC != nil {
			_ = s.obfsPC.Close()
		}
		if s.asymLn != nil {
			_ = s.asymLn.Close()
		}
		if s.asymCloser != nil {
			_ = s.asymCloser.Close()
		}
		s.splitMu.Lock()
		splitSnap := make([]*ltSplitConn, 0, len(s.splitSessions))
		for _, sc := range s.splitSessions {
			splitSnap = append(splitSnap, sc)
		}
		s.splitSessions = make(map[string]*ltSplitConn)
		s.splitMu.Unlock()
		for _, sc := range splitSnap {
			_ = sc.Close()
		}
		s.wg.Wait()
	})
	return nil
}

func (s *Server) serveTCPListener(ctx context.Context, ln net.Listener) {
	defer s.wg.Done()
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			continue
		}
		go func(c net.Conn) {
			if tc, ok := c.(*tls.Conn); ok {
				hsCtx, hsCancel := context.WithTimeout(ctx, 10*time.Second)
				err := tc.HandshakeContext(hsCtx)
				hsCancel()
				if err != nil {
					_ = c.Close()
					return
				}
				if tc.ConnectionState().NegotiatedProtocol == "h2" {
					select {
					case s.h2Ch <- h2StreamConn{Conn: tc}:
					case <-ctx.Done():
						_ = tc.Close()
					}
					return
				}
			}
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(60 * time.Second))
			s.handleProbeStream(c)
		}(conn)
	}
}

func (s *Server) serveWSSListener(ctx context.Context, ln net.Listener) {
	defer s.wg.Done()
	for {
		rawConn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			continue
		}
		go func(raw net.Conn) {
			defer raw.Close()
			_ = raw.SetReadDeadline(time.Now().Add(10 * time.Second))
			var first [1]byte
			n, err := raw.Read(first[:])
			if err != nil || n != 1 {
				return
			}
			_ = raw.SetReadDeadline(time.Time{})

			prefixed := net.Conn(&ltPeekConn{Conn: raw, first: first[0], unread: true})
			var c net.Conn
			if first[0] == 0x16 {
				tc := tls.Server(prefixed, s.tlsCfg)
				hsCtx, hsCancel := context.WithTimeout(ctx, 10*time.Second)
				err := tc.HandshakeContext(hsCtx)
				hsCancel()
				if err != nil {
					return
				}
				c = tc
			} else {
				// Support plaintext HTTP WebSocket (ws-plain) over dedicated listener.
				c = prefixed
			}

			_ = c.SetDeadline(time.Now().Add(60 * time.Second))
			br := bufio.NewReader(c)
			req, err := http.ReadRequest(br)
			if err != nil {
				return
			}
			if first[0] == 0x16 && req.URL.Path == "/rd-lt-split" {
				s.serveSplitHTTPProbe(c, br, req)
				return
			}
			key := strings.TrimSpace(req.Header.Get("Sec-WebSocket-Key"))
			if key == "" || !strings.EqualFold(req.Header.Get("Upgrade"), "websocket") {
				_, _ = io.WriteString(c, "HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\n\r\n")
				return
			}
			accept := computeWSAccept(key)
			resp := "HTTP/1.1 101 Switching Protocols\r\n" +
				"Upgrade: websocket\r\n" +
				"Connection: Upgrade\r\n" +
				"Sec-WebSocket-Accept: " + accept + "\r\n\r\n"
			if _, err := io.WriteString(c, resp); err != nil {
				return
			}
			ws := &wsFrameConn{rw: c, br: br}
			s.handleProbeStream(ws)
		}(rawConn)
	}
}

type ltPeekConn struct {
	net.Conn
	first  byte
	unread bool
}

func (p *ltPeekConn) Read(b []byte) (int, error) {
	if p.unread && len(b) > 0 {
		b[0] = p.first
		p.unread = false
		if len(b) == 1 {
			return 1, nil
		}
		n, err := p.Conn.Read(b[1:])
		return 1 + n, err
	}
	return p.Conn.Read(b)
}

type h2ProbeRW struct {
	r  io.Reader
	w  io.Writer
	fl http.Flusher
	mu sync.Mutex
}

func (h *h2ProbeRW) Read(p []byte) (int, error) { return h.r.Read(p) }
func (h *h2ProbeRW) Write(p []byte) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	n, err := h.w.Write(p)
	if h.fl != nil && n > 0 {
		h.fl.Flush()
	}
	return n, err
}

type h2StreamConn struct {
	net.Conn
}

type chanListener struct {
	ch   <-chan net.Conn
	addr net.Addr
	done <-chan struct{}
}

func (l *chanListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.ch:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *chanListener) Close() error   { return nil }
func (l *chanListener) Addr() net.Addr { return l.addr }

func (s *Server) serveQUIC(ctx context.Context, ln *quic.Listener) {
	defer s.wg.Done()
	for {
		qConn, err := ln.Accept(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			continue
		}
		go func(qc *quic.Conn) {
			defer qc.CloseWithError(0, "done")
			st, err := qc.AcceptStream(ctx)
			if err != nil {
				return
			}
			_ = st.SetDeadline(time.Now().Add(30 * time.Second))
			s.handleProbeStream(st)
			_ = st.Close()
			// Let the peer read queued response bytes/FIN before CONNECTION_CLOSE aborts the stream.
			select {
			case <-qc.Context().Done():
			case <-ctx.Done():
			case <-time.After(2 * time.Second):
			}
		}(qConn)
	}
}

func (s *Server) isAuthorizedToken(tok string) bool {
	if subtle.ConstantTimeCompare([]byte(tok), []byte(s.cfg.Token)) == 1 {
		return true
	}
	for _, extra := range s.cfg.ExtraTokens {
		if extra != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(extra)) == 1 {
			return true
		}
	}
	return false
}

func (s *Server) handleProbeStream(rw io.ReadWriter) {
	br := bufio.NewReader(rw)
	var dlBuf []byte
	for {
		hdr, err := br.ReadSlice('\n')
		if err != nil {
			return
		}
		parts := strings.Fields(strings.TrimSpace(string(hdr)))
		if len(parts) != 4 || parts[0] != "LT1" {
			return
		}
		if !s.isAuthorizedToken(parts[1]) {
			_, _ = io.WriteString(rw, "ERR unauthorized\n")
			return
		}
		// Extend authenticated probe deadline so patient multi-minute stability & capacity sweeps never time out prematurely.
		if ds, ok := rw.(interface{ SetDeadline(time.Time) error }); ok {
			_ = ds.SetDeadline(time.Now().Add(6 * time.Minute))
		}
		mode := parts[2]
		nBytes, err := strconv.Atoi(parts[3])
		if err != nil || nBytes < 0 || nBytes > maxProbePayload {
			_, _ = io.WriteString(rw, "ERR invalid_size\n")
			return
		}

		switch mode {
		case "reverse":
			if c, ok := rw.(*tls.Conn); ok && s.cfg.only == "" && !s.cfg.Managed && c.ConnectionState().NegotiatedProtocol == linktestALPN && nBytes <= 2048 {
				_ = c.SetDeadline(time.Now().Add(5 * time.Second))
				s.reverseRequest(c, br, nBytes)
			}
			return
		case "ping":
			for i := 0; i < nBytes; i++ {
				line, err := br.ReadString('\n')
				if err != nil {
					return
				}
				if _, err := io.WriteString(rw, "PONG "+strings.TrimSpace(line)+"\n"); err != nil {
					return
				}
			}
			return
		case "upload":
			if _, err := io.CopyN(io.Discard, br, int64(nBytes)); err != nil {
				return
			}
			if _, err := fmt.Fprintf(rw, "OK %d\n", nBytes); err != nil {
				return
			}
		case "download":
			if len(dlBuf) == 0 {
				dlBuf = make([]byte, 32*1024)
				for i := range dlBuf {
					dlBuf[i] = byte(i)
				}
			}
			rem := nBytes
			for rem > 0 {
				chunk := len(dlBuf)
				if rem < chunk {
					chunk = rem
				}
				if _, err := rw.Write(dlBuf[:chunk]); err != nil {
					return
				}
				rem -= chunk
			}
		case "spoof-reset":
			s.spoofMu.Lock()
			s.spoofHits = make(map[string]int)
			s.spoofMu.Unlock()
			_, _ = io.WriteString(rw, "OK\n")
			return
		case "spoof-hits":
			s.spoofMu.Lock()
			snap := make(map[string]int, len(s.spoofHits))
			for k, v := range s.spoofHits {
				snap[k] = v
			}
			s.spoofMu.Unlock()
			payload, _ := json.Marshal(struct {
				Hits map[string]int `json:"hits"`
			}{Hits: snap})
			_, _ = io.WriteString(rw, string(payload)+"\n")
			return
		case "spoof-rev":
			if nBytes <= 0 || nBytes > 65535 {
				_, _ = io.WriteString(rw, "ERR invalid_port\n")
				return
			}
			var peerIP string
			if rc, ok := rw.(interface{ RemoteAddr() net.Addr }); ok && rc.RemoteAddr() != nil {
				if h, _, splitErr := net.SplitHostPort(rc.RemoteAddr().String()); splitErr == nil {
					peerIP = strings.Trim(h, "[]")
				}
			}
			if peerIP == "" {
				_, _ = io.WriteString(rw, "ERR no_peer_ip\n")
				return
			}
			if err := sendReverseSpoofProbes(peerIP, nBytes, parts[1], s.AsymPort(), s.cfg.AsymReturnIP); err != nil {
				_, _ = io.WriteString(rw, "ERR "+err.Error()+"\n")
				return
			}
			_, _ = io.WriteString(rw, "OK\n")
			return
		default:
			return
		}
	}
}

type ltSplitConn struct {
	sid       string
	downConn  net.Conn
	upR       *io.PipeReader
	upW       *io.PipeWriter
	doneCh    chan struct{}
	closed    atomic.Bool
	closeOnce sync.Once
	onClose   func()
}

func (c *ltSplitConn) Read(p []byte) (int, error) { return c.upR.Read(p) }
func (c *ltSplitConn) Write(p []byte) (int, error) {
	if c.closed.Load() {
		return 0, net.ErrClosed
	}
	return c.downConn.Write(p)
}
func (c *ltSplitConn) Close() error {
	c.closeOnce.Do(func() {
		c.closed.Store(true)
		_ = c.upW.Close()
		_ = c.upR.Close()
		_ = c.downConn.Close()
		close(c.doneCh)
		if c.onClose != nil {
			c.onClose()
		}
	})
	return nil
}

func (s *Server) serveSplitHTTPProbe(c net.Conn, br *bufio.Reader, req *http.Request) {
	for {
		sid := strings.TrimSpace(req.URL.Query().Get("sid"))
		if len(sid) < 8 || len(sid) > 64 {
			_, _ = io.WriteString(c, "HTTP/1.1 400 Bad Request\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
			return
		}
		switch req.Method {
		case http.MethodGet:
			upR, upW := io.Pipe()
			sc := &ltSplitConn{
				sid:      sid,
				downConn: c,
				upR:      upR,
				upW:      upW,
				doneCh:   make(chan struct{}),
			}
			sc.onClose = func() {
				s.splitMu.Lock()
				if s.splitSessions[sid] == sc {
					delete(s.splitSessions, sid)
				}
				s.splitMu.Unlock()
			}
			// Register session BEFORE writing 200 OK so the client's first POST never races ahead and hits 404.
			s.splitMu.Lock()
			prev := s.splitSessions[sid]
			s.splitSessions[sid] = sc
			s.splitMu.Unlock()
			if prev != nil {
				_ = prev.Close()
			}
			hdr := "HTTP/1.1 200 OK\r\nContent-Type: application/octet-stream\r\nCache-Control: no-store\r\nConnection: close\r\n\r\n"
			if _, err := io.WriteString(c, hdr); err != nil {
				_ = sc.Close()
				return
			}

			go func() {
				defer sc.Close()
				s.handleProbeStream(sc)
			}()
			<-sc.doneCh
			return

		case http.MethodPost:
			s.splitMu.Lock()
			sc := s.splitSessions[sid]
			s.splitMu.Unlock()
			if sc == nil || sc.closed.Load() {
				_, _ = io.WriteString(c, "HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
				return
			}
			if req.ContentLength > 0 && req.ContentLength <= 256*1024 {
				buf := make([]byte, req.ContentLength)
				if _, err := io.ReadFull(br, buf); err != nil {
					_, _ = io.WriteString(c, "HTTP/1.1 400 Bad Request\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
					return
				}
				if _, err := sc.upW.Write(buf); err != nil {
					_, _ = io.WriteString(c, "HTTP/1.1 410 Gone\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
					return
				}
			} else if req.ContentLength > 256*1024 {
				_, _ = io.WriteString(c, "HTTP/1.1 413 Payload Too Large\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
				return
			}
			if _, err := io.WriteString(c, "HTTP/1.1 204 No Content\r\nContent-Length: 0\r\n\r\n"); err != nil {
				return
			}

		case http.MethodDelete:
			s.splitMu.Lock()
			sc := s.splitSessions[sid]
			s.splitMu.Unlock()
			if sc != nil {
				_ = sc.Close()
			}
			_, _ = io.WriteString(c, "HTTP/1.1 204 No Content\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
			return

		default:
			_, _ = io.WriteString(c, "HTTP/1.1 405 Method Not Allowed\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
			return
		}

		if strings.EqualFold(req.Header.Get("Connection"), "close") {
			return
		}
		_ = c.SetReadDeadline(time.Now().Add(30 * time.Second))
		nextReq, err := http.ReadRequest(br)
		if err != nil {
			return
		}
		req = nextReq
	}
}

func generateEphemeralCert() (tls.Certificate, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "raah-daro-linktest"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, priv)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  priv,
	}, nil
}

func computeWSAccept(key string) string {
	h := sha1.Sum([]byte(key + wsGUID))
	return base64.StdEncoding.EncodeToString(h[:])
}

// wsFrameConn implements minimal RFC 6455 binary framing for linktest WSS probes.
type wsFrameConn struct {
	rw  io.ReadWriter
	br  *bufio.Reader
	rem []byte
}

func (w *wsFrameConn) Read(p []byte) (int, error) {
	if len(w.rem) > 0 {
		n := copy(p, w.rem)
		w.rem = w.rem[n:]
		return n, nil
	}
	var hdr [2]byte
	if _, err := io.ReadFull(w.br, hdr[:]); err != nil {
		return 0, err
	}
	masked := hdr[1]&0x80 != 0
	length := uint64(hdr[1] & 0x7f)
	if length == 126 {
		var ext [2]byte
		if _, err := io.ReadFull(w.br, ext[:]); err != nil {
			return 0, err
		}
		length = uint64(binary.BigEndian.Uint16(ext[:]))
	} else if length == 127 {
		var ext [8]byte
		if _, err := io.ReadFull(w.br, ext[:]); err != nil {
			return 0, err
		}
		length = binary.BigEndian.Uint64(ext[:])
	}
	if length > maxProbePayload {
		return 0, errors.New("ws frame too large")
	}
	var maskKey [4]byte
	if masked {
		if _, err := io.ReadFull(w.br, maskKey[:]); err != nil {
			return 0, err
		}
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(w.br, payload); err != nil {
		return 0, err
	}
	if masked {
		for i := range payload {
			payload[i] ^= maskKey[i%4]
		}
	}
	n := copy(p, payload)
	if n < len(payload) {
		w.rem = payload[n:]
	}
	return n, nil
}

func (w *wsFrameConn) Write(p []byte) (int, error) {
	return writeWSFrame(w.rw, p, false)
}

func (w *wsFrameConn) SetDeadline(t time.Time) error {
	if ds, ok := w.rw.(interface{ SetDeadline(time.Time) error }); ok {
		return ds.SetDeadline(t)
	}
	return nil
}

func writeWSFrame(w io.Writer, p []byte, mask bool) (int, error) {
	hdr := make([]byte, 0, 14)
	hdr = append(hdr, 0x82) // FIN + binary frame
	maskBit := byte(0)
	if mask {
		maskBit = 0x80
	}
	switch {
	case len(p) < 126:
		hdr = append(hdr, maskBit|byte(len(p)))
	case len(p) <= 65535:
		hdr = append(hdr, maskBit|126, byte(len(p)>>8), byte(len(p)))
	default:
		hdr = append(hdr, maskBit|127, 0, 0, 0, 0, byte(len(p)>>24), byte(len(p)>>16), byte(len(p)>>8), byte(len(p)))
	}
	if !mask {
		if _, err := w.Write(hdr); err != nil {
			return 0, err
		}
		if _, err := w.Write(p); err != nil {
			return 0, err
		}
		return len(p), nil
	}
	var key [4]byte
	_, _ = rand.Read(key[:])
	hdr = append(hdr, key[:]...)
	masked := make([]byte, len(p))
	for i := range p {
		masked[i] = p[i] ^ key[i%4]
	}
	if _, err := w.Write(hdr); err != nil {
		return 0, err
	}
	if _, err := w.Write(masked); err != nil {
		return 0, err
	}
	return len(p), nil
}

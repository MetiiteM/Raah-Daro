package linktest

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	quic "github.com/quic-go/quic-go"
	utls "github.com/refraction-networking/utls"

	"raah-daro/internal/stealth"
	"raah-daro/internal/transport"
)

// Run executes a bidirectional multi-protocol link test against a running linktest Server
// and scores each protocol to identify the best carrier for the current path.
func Run(ctx context.Context, rawCfg RunConfig) (Report, error) {
	return RunWithProgress(ctx, rawCfg, nil)
}

type asymSkipError struct {
	reason string
}

func (e *asymSkipError) Error() string {
	return e.reason
}

func dialProtocol(ctx context.Context, cfg RunConfig, proto string, port int) (io.ReadWriteCloser, error) {
	addr := net.JoinHostPort(cfg.TargetHost, strconv.Itoa(port))
	sni := cfg.SNI
	if sni == "" {
		sni = "localhost"
	}
	tlsCfg := &tls.Config{
		InsecureSkipVerify: true, // Ephemeral linktest cert; auth is enforced via one-time Token.
		ServerName:         sni,
		MinVersion:         tls.VersionTLS13,
		NextProtos:         []string{linktestALPN, "h2", "http/1.1", "h3"},
	}

	switch proto {
	case "tcp-tls":
		d := &net.Dialer{Timeout: cfg.Timeout}
		raw, err := d.DialContext(ctx, "tcp", addr)
		if err != nil {
			return nil, err
		}
		tc := tls.Client(raw, tlsCfg)
		if err := tc.HandshakeContext(ctx); err != nil {
			_ = raw.Close()
			return nil, err
		}
		_ = tc.SetDeadline(time.Now().Add(cfg.Timeout * 2))
		return tc, nil

	case "tcp-tls-stealth":
		d := &net.Dialer{Timeout: cfg.Timeout}
		raw, err := d.DialContext(ctx, "tcp", addr)
		if err != nil {
			return nil, err
		}
		// Apply ClientHello fragmentation (24-64 bytes with micro-delay) to test DPI evasion.
		frag := stealth.WrapClientHelloFragmenter(raw, 24, 64, 500*time.Microsecond, 2*time.Millisecond)
		tc := tls.Client(frag, tlsCfg)
		if err := tc.HandshakeContext(ctx); err != nil {
			_ = raw.Close()
			return nil, err
		}
		_ = tc.SetDeadline(time.Now().Add(cfg.Timeout * 2))
		return tc, nil

	case "tcp-tls-chrome":
		d := &net.Dialer{Timeout: cfg.Timeout}
		raw, err := d.DialContext(ctx, "tcp", addr)
		if err != nil {
			return nil, err
		}
		spec, err := utls.UTLSIdToSpec(utls.HelloChrome_Auto)
		if err != nil {
			_ = raw.Close()
			return nil, err
		}
		for _, ext := range spec.Extensions {
			switch e := ext.(type) {
			case *utls.SignatureAlgorithmsExtension:
				hasEd := false
				for _, sa := range e.SupportedSignatureAlgorithms {
					if sa == utls.Ed25519 {
						hasEd = true
						break
					}
				}
				if !hasEd {
					e.SupportedSignatureAlgorithms = append(e.SupportedSignatureAlgorithms, utls.Ed25519)
				}
			case *utls.ALPNExtension:
				e.AlpnProtocols = []string{linktestALPN, "http/1.1"}
			}
		}
		uCfg := &utls.Config{
			ServerName:         sni,
			MinVersion:         tls.VersionTLS13,
			NextProtos:         []string{linktestALPN, "http/1.1"},
			InsecureSkipVerify: true,
		}
		uc := utls.UClient(raw, uCfg, utls.HelloCustom)
		if err := uc.ApplyPreset(&spec); err != nil {
			_ = raw.Close()
			return nil, err
		}
		if err := uc.HandshakeContext(ctx); err != nil {
			_ = raw.Close()
			return nil, err
		}
		_ = uc.SetDeadline(time.Now().Add(cfg.Timeout * 2))
		return uc, nil

	case "h2-tls":
		d := &net.Dialer{Timeout: cfg.Timeout}
		raw, err := d.DialContext(ctx, "tcp", addr)
		if err != nil {
			return nil, err
		}
		h2TLS := tlsCfg.Clone()
		h2TLS.NextProtos = []string{"h2"}
		tc := tls.Client(raw, h2TLS)
		if err := tc.HandshakeContext(ctx); err != nil {
			_ = raw.Close()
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
					return nil, fmt.Errorf("h2 probe closed")
				}
				used = true
				return tc, nil
			},
		}
		pr, pw := io.Pipe()
		req := &http.Request{
			Method: http.MethodPost,
			URL:    &url.URL{Scheme: "http", Host: sni, Path: linktestH2Path},
			Host:   sni,
			Header: http.Header{"Content-Type": []string{"application/octet-stream"}},
			Body:   pr,
		}
		resp, err := tr.RoundTrip(req.WithContext(context.Background()))
		if err != nil {
			_ = pw.Close()
			_ = pr.Close()
			tr.CloseIdleConnections()
			_ = tc.Close()
			return nil, err
		}
		if resp.StatusCode != http.StatusOK {
			_ = resp.Body.Close()
			_ = pw.Close()
			tr.CloseIdleConnections()
			_ = tc.Close()
			return nil, fmt.Errorf("h2-tls rejected: HTTP %d", resp.StatusCode)
		}
		return &h2ProbeClientConn{r: resp.Body, w: pw, tr: tr, tc: tc}, nil

	case "wss-tls":
		d := &net.Dialer{Timeout: cfg.Timeout}
		raw, err := d.DialContext(ctx, "tcp", addr)
		if err != nil {
			return nil, err
		}
		wsTLS := tlsCfg.Clone()
		wsTLS.NextProtos = []string{"http/1.1"}
		tc := tls.Client(raw, wsTLS)
		if err := tc.HandshakeContext(ctx); err != nil {
			_ = raw.Close()
			return nil, err
		}
		_ = tc.SetDeadline(time.Now().Add(max(cfg.Timeout*2, 90*time.Second)))
		return dialWSHandshake(tc, sni)

	case "split-http":
		return dialSplitHTTPProbe(ctx, cfg, addr, sni, tlsCfg)

	case "ws-plain":
		d := &net.Dialer{Timeout: cfg.Timeout}
		raw, err := d.DialContext(ctx, "tcp", addr)
		if err != nil {
			return nil, err
		}
		_ = raw.SetDeadline(time.Now().Add(max(cfg.Timeout*2, 90*time.Second)))
		return dialWSHandshake(raw, sni)

	case "quic":
		qTLS := tlsCfg.Clone()
		qTLS.NextProtos = []string{linktestALPN, "h3"}
		qc, err := quic.DialAddr(ctx, addr, qTLS, &quic.Config{
			HandshakeIdleTimeout: cfg.Timeout,
			MaxIdleTimeout:       max(cfg.Timeout*4, 90*time.Second),
		})
		if err != nil {
			return nil, err
		}
		st, err := qc.OpenStreamSync(ctx)
		if err != nil {
			_ = qc.CloseWithError(0, "open failed")
			return nil, err
		}
		_ = st.SetDeadline(time.Now().Add(max(cfg.Timeout*2, 90*time.Second)))
		return &quicProbeConn{qc: qc, st: st}, nil

	case "dnstt":
		tlsCfg.NextProtos = []string{linktestALPN}
		return transport.DialDNSProbe(ctx, addr, tlsCfg)
	case "icmp":
		return nil, fmt.Errorf("SKIPPED: icmp linktest requires Linux CAP_NET_RAW and opt-in icmp listener")
	case "udp-obfs", "wg-udp":
		udpAddr, err := net.ResolveUDPAddr("udp", addr)
		if err != nil {
			return nil, err
		}
		network := "udp4"
		if udpAddr.IP != nil && udpAddr.IP.To4() == nil {
			network = "udp6"
		}
		rawPC, err := net.ListenPacket(network, "")
		if err != nil {
			return nil, err
		}
		var obfsPC net.PacketConn
		if proto == "wg-udp" {
			obfsPC = transport.WGProbePacketConn(rawPC)
		} else {
			obfsPC, err = newLTObfsPacketConn(rawPC, "")
		}
		if err != nil {
			_ = rawPC.Close()
			return nil, err
		}
		qTLS := tlsCfg.Clone()
		qTLS.NextProtos = []string{linktestALPN, "h3"}
		qc, err := quic.Dial(ctx, obfsPC, udpAddr, qTLS, &quic.Config{InitialPacketSize: 1200, DisablePathMTUDiscovery: true,
			HandshakeIdleTimeout: cfg.Timeout,
			MaxIdleTimeout:       max(cfg.Timeout*4, 90*time.Second),
		})
		if err != nil {
			_ = obfsPC.Close()
			return nil, err
		}
		st, err := qc.OpenStreamSync(ctx)
		if err != nil {
			_ = qc.CloseWithError(0, "open failed")
			_ = obfsPC.Close()
			return nil, err
		}
		_ = st.SetDeadline(time.Now().Add(max(cfg.Timeout*2, 90*time.Second)))
		return &quicProbeConn{qc: qc, st: st, extraClosers: []io.Closer{obfsPC}}, nil

	case "asymmetric-quic":
		return dialAsymmetricQUIC(ctx, cfg, port, tlsCfg, false)
	case "asymmetric-spoof":
		return dialAsymmetricQUIC(ctx, cfg, port, tlsCfg, true)

	default:
		return nil, fmt.Errorf("unsupported linktest protocol %q", proto)
	}
}

func dialWSHandshake(rw io.ReadWriteCloser, sni string) (io.ReadWriteCloser, error) {
	var keyRaw [16]byte
	_, _ = rand.Read(keyRaw[:])
	wsKey := base64.StdEncoding.EncodeToString(keyRaw[:])
	reqStr := fmt.Sprintf("GET /ws HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n", sni, wsKey)
	if _, err := io.WriteString(rw, reqStr); err != nil {
		_ = rw.Close()
		return nil, err
	}
	br := bufio.NewReader(rw)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		_ = rw.Close()
		return nil, err
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		_ = rw.Close()
		return nil, fmt.Errorf("ws upgrade rejected: HTTP %d", resp.StatusCode)
	}
	return &wsClientConn{tc: rw, wsFrameConn: wsFrameConn{rw: rw, br: br}}, nil
}

type wsClientConn struct {
	tc io.ReadWriteCloser
	wsFrameConn
}

func (w *wsClientConn) Write(p []byte) (int, error) {
	return writeWSFrame(w.tc, p, true)
}

func (w *wsClientConn) Close() error {
	return w.tc.Close()
}

func (w *wsClientConn) SetDeadline(t time.Time) error {
	if ds, ok := w.tc.(interface{ SetDeadline(time.Time) error }); ok {
		return ds.SetDeadline(t)
	}
	return nil
}

type h2ProbeClientConn struct {
	r  io.ReadCloser
	w  io.WriteCloser
	tr *http.Transport
	tc net.Conn
}

func (h *h2ProbeClientConn) Read(p []byte) (int, error)  { return h.r.Read(p) }
func (h *h2ProbeClientConn) Write(p []byte) (int, error) { return h.w.Write(p) }
func (h *h2ProbeClientConn) SetDeadline(t time.Time) error {
	return h.tc.SetDeadline(t)
}
func (h *h2ProbeClientConn) Close() error {
	_ = h.w.Close()
	_ = h.r.Close()
	if h.tr != nil {
		h.tr.CloseIdleConnections()
	}
	return h.tc.Close()
}

type quicProbeConn struct {
	qc           *quic.Conn
	st           *quic.Stream
	extraClosers []io.Closer
}

func (q *quicProbeConn) Read(p []byte) (int, error)  { return q.st.Read(p) }
func (q *quicProbeConn) Write(p []byte) (int, error) { return q.st.Write(p) }
func (q *quicProbeConn) SetDeadline(t time.Time) error {
	return q.st.SetDeadline(t)
}
func (q *quicProbeConn) Close() error {
	_ = q.st.Close()
	err := q.qc.CloseWithError(0, "done")
	for _, c := range q.extraClosers {
		if c != nil {
			_ = c.Close()
		}
	}
	return err
}

func effectiveBidirectionalMbps(r ProtocolResult) (eff, minDir float64) {
	lo := math.Min(r.UploadMbps, r.DownloadMbps)
	hi := math.Max(r.UploadMbps, r.DownloadMbps)
	if lo < 0 {
		lo = 0
	}
	if hi < 0 {
		hi = 0
	}
	return 0.65*lo + 0.35*hi, lo
}

func computeScore(r ProtocolResult) float64 {
	return scoreProtocolWithRef(r, 100.0, 100.0)
}

func scoreProtocolWithRef(r ProtocolResult, refEffMbps, refMinMbps float64) float64 {
	if r.Status == StatusBlocked || r.Status == StatusSkipped || r.Status == StatusCancelled {
		return 0
	}
	if r.UploadMbps <= 0 && r.DownloadMbps <= 0 {
		return 0
	}
	if refEffMbps < 50.0 {
		refEffMbps = 50.0
	}
	if refMinMbps < 50.0 {
		refMinMbps = 50.0
	}

	effMbps, minDir := effectiveBidirectionalMbps(r)
	// Bidirectional throughput & bottleneck score (0..55):
	// 35 pts relative to fastest clean carrier in sweep + 20 pts log-scale minimum-direction floor.
	relBW := 35.0 * math.Min(1.0, effMbps/refEffMbps)
	floorBW := 20.0 * math.Min(1.0, math.Log10(1.0+minDir)/math.Log10(1.0+refMinMbps))

	// Reliability & loss score (0..25): steep penalty for packet loss or incomplete speed passes.
	relScore := math.Max(0, 25.0*(1.0-r.LossPct/10.0))
	if r.Status == StatusUnstable || r.Upload.Status != DirectionPass || r.Download.Status != DirectionPass {
		relScore = math.Max(0, relScore-15.0)
	}

	// Latency & jitter tie-breaker (0..20): cannot override huge throughput or stability differences.
	latScore := math.Max(0, 15.0*(1.0-r.AvgRTTMs/350.0))
	jitScore := math.Max(0, 5.0*(1.0-r.JitterMs/40.0))

	total := relBW + floorBW + relScore + latScore + jitScore
	if total < 0 {
		return 0
	}
	return math.Min(100.0, total)
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

func dialSplitHTTPProbe(ctx context.Context, cfg RunConfig, addr, sni string, tlsCfg *tls.Config) (io.ReadWriteCloser, error) {
	var sidRaw [12]byte
	_, _ = rand.Read(sidRaw[:])
	sid := hex.EncodeToString(sidRaw[:])

	shTLS := tlsCfg.Clone()
	shTLS.NextProtos = []string{"http/1.1"}
	tr := &http.Transport{
		DialTLSContext: func(dialCtx context.Context, _ string, _ string) (net.Conn, error) {
			rawDialer := &net.Dialer{Timeout: cfg.Timeout}
			rawConn, err := rawDialer.DialContext(dialCtx, "tcp", addr)
			if err != nil {
				return nil, err
			}
			tc := tls.Client(rawConn, shTLS)
			if err := tc.HandshakeContext(dialCtx); err != nil {
				_ = rawConn.Close()
				return nil, err
			}
			return tc, nil
		},
		MaxIdleConns:        8,
		MaxIdleConnsPerHost: 4,
	}
	client := &http.Client{Transport: tr}
	baseURL := fmt.Sprintf("https://%s/rd-lt-split", sni)
	downCtx, downCancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(downCtx, http.MethodGet, baseURL+"?sid="+sid, nil)
	if err != nil {
		downCancel()
		tr.CloseIdleConnections()
		return nil, err
	}
	dialCtx, dialCancel := context.WithTimeout(ctx, cfg.Timeout)
	defer dialCancel()
	type respRes struct {
		r *http.Response
		e error
	}
	ch := make(chan respRes, 1)
	go func() {
		r, e := client.Do(req)
		ch <- respRes{r: r, e: e}
	}()
	var resp *http.Response
	select {
	case res := <-ch:
		if res.e != nil {
			downCancel()
			tr.CloseIdleConnections()
			return nil, res.e
		}
		resp = res.r
	case <-dialCtx.Done():
		downCancel()
		tr.CloseIdleConnections()
		return nil, dialCtx.Err()
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		downCancel()
		tr.CloseIdleConnections()
		return nil, fmt.Errorf("split-http probe rejected: HTTP %d", resp.StatusCode)
	}
	return &splitHTTPProbeClientConn{
		client:     client,
		tr:         tr,
		baseURL:    baseURL,
		sid:        sid,
		downCtx:    downCtx,
		downBody:   resp.Body,
		downCancel: downCancel,
	}, nil
}

type splitHTTPProbeClientConn struct {
	client     *http.Client
	tr         *http.Transport
	baseURL    string
	sid        string
	downCtx    context.Context
	downBody   io.ReadCloser
	downCancel context.CancelFunc
	writeMu    sync.Mutex
	seq        atomic.Uint64
	closed     atomic.Bool
	closeOnce  sync.Once
}

func (c *splitHTTPProbeClientConn) Read(p []byte) (int, error) {
	if c.closed.Load() {
		return 0, io.EOF
	}
	return c.downBody.Read(p)
}

func (c *splitHTTPProbeClientConn) Write(p []byte) (int, error) {
	if c.closed.Load() {
		return 0, io.ErrClosedPipe
	}
	if len(p) == 0 {
		return 0, nil
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	total := 0
	for total < len(p) {
		if c.closed.Load() {
			return total, io.ErrClosedPipe
		}
		end := total + 32*1024
		if end > len(p) {
			end = len(p)
		}
		chunk := p[total:end]
		seq := c.seq.Add(1)
		u := fmt.Sprintf("%s?sid=%s&seq=%d", c.baseURL, c.sid, seq)
		req, err := http.NewRequestWithContext(c.downCtx, http.MethodPost, u, bytes.NewReader(chunk))
		if err != nil {
			return total, err
		}
		req.ContentLength = int64(len(chunk))
		ctx, cancel := context.WithTimeout(c.downCtx, 15*time.Second)
		resp, err := c.client.Do(req.WithContext(ctx))
		cancel()
		if err != nil {
			return total, err
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
			return total, fmt.Errorf("split-http post HTTP %d", resp.StatusCode)
		}
		total = end
	}
	return total, nil
}

func (c *splitHTTPProbeClientConn) Close() error {
	c.closeOnce.Do(func() {
		c.closed.Store(true)
		c.downCancel()
		_ = c.downBody.Close()
		c.tr.CloseIdleConnections()
		go func() {
			if req, err := http.NewRequest(http.MethodDelete, fmt.Sprintf("%s?sid=%s&fin=1", c.baseURL, c.sid), nil); err == nil {
				ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
				if resp, rerr := c.client.Do(req.WithContext(ctx)); rerr == nil {
					_, _ = io.Copy(io.Discard, resp.Body)
					_ = resp.Body.Close()
				}
				cancel()
			}
			c.tr.CloseIdleConnections()
		}()
	})
	return nil
}

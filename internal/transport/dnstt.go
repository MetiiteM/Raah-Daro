package transport

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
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
	defaultDNSTTDomain    = "t.raah.local"
	dnsttMaxUplinkChunk   = 80  // Fits cleanly inside base32 DNS QNAME labels (< 253 bytes total)
	dnsttMaxDownlinkChunk = 220 // Fits inside a single UDP DNS TXT RDATA chunk (< 255 bytes)
	dnsttPollInterval     = 25 * time.Millisecond
	dnsttSessionIdleTTL   = 60 * time.Second
	dnsttTypeTXT          = uint16(16)
	dnsttClassIN          = uint16(1)
)

var dnsttB32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// DNSTTCarrier implements an emergency low-bandwidth DNS TXT tunnel carrier over UDP
// wrapped in pinned Ed25519 mTLS 1.3. Designed for control-plane, SSH, and fallback connectivity
// when standard TCP/UDP ports are unavailable.
type DNSTTCarrier struct {
	id          *identity.Identity
	peerStore   *peer.Store
	dialTimeout time.Duration
	stealthCfg  stealth.Config
}

var _ Carrier = (*DNSTTCarrier)(nil)

// NewDNSTTCarrierWithStealth constructs an emergency dnstt carrier bound to identity and peerStore.
func NewDNSTTCarrierWithStealth(id *identity.Identity, peerStore *peer.Store, dialTimeout time.Duration, stealthCfg stealth.Config) (*DNSTTCarrier, error) {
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
		return nil, fmt.Errorf("invalid stealth config for dnstt: %w", err)
	}
	return &DNSTTCarrier{
		id:          id,
		peerStore:   peerStore,
		dialTimeout: dialTimeout,
		stealthCfg:  normStealth,
	}, nil
}

// Name returns "dnstt".
func (c *DNSTTCarrier) Name() string {
	return CarrierDNSTT
}

// ValidateDNSDomain reserves room for the full encoded uplink and DNS labels.
func ValidateDNSDomain(domain string) error {
	if len(domain) > 100 {
		return errors.New("DNS suffix too long")
	}
	for _, label := range strings.Split(domain, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return errors.New("invalid DNS label")
		}
		for _, ch := range strings.ToLower(label) {
			if !(ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' || ch == '-') {
				return errors.New("invalid DNS character")
			}
		}
	}
	return nil
}
func parseDNSTTAddr(addr string) (hostPort, domain string, err error) {
	s := strings.TrimSpace(addr)
	if s == "" {
		return "", "", errors.New("dnstt address cannot be empty")
	}
	domain = defaultDNSTTDomain
	if idx := strings.IndexByte(s, '/'); idx >= 0 {
		d := strings.Trim(strings.TrimSpace(s[idx+1:]), ".")
		if d != "" {
			domain = strings.ToLower(d)
		}
		s = s[:idx]
	}
	if _, _, err := net.SplitHostPort(s); err != nil {
		return "", "", fmt.Errorf("invalid dnstt host:port %q: %w", s, err)
	}
	return s, domain, ValidateDNSDomain(domain)
}

// Listen binds a UDP DNS listener on addr ("host:port[/domain]") and serves pinned mTLS 1.3 sessions.
func (c *DNSTTCarrier) Listen(addr string) (net.Listener, error) {
	hostPort, domain, err := parseDNSTTAddr(addr)
	if err != nil {
		return nil, err
	}
	tlsCfg, err := session.ServerTLSConfigWithALPN(c.id, c.peerStore, []string{session.SessionALPN})
	if err != nil {
		return nil, fmt.Errorf("failed to build dnstt server TLS config: %w", err)
	}
	pc, err := net.ListenPacket("udp", hostPort)
	if err != nil {
		return nil, fmt.Errorf("failed to bind dnstt UDP %s: %w", hostPort, err)
	}
	return newDNSTTListener(pc, domain, tlsCfg), nil
}

// Dial opens a DNS TXT tunnel session to addr ("host:port[/domain]") and completes pinned mTLS 1.3 handshake.
func (c *DNSTTCarrier) Dial(ctx context.Context, addr string) (net.Conn, error) {
	hostPort, domain, err := parseDNSTTAddr(addr)
	if err != nil {
		return nil, err
	}
	remoteAddr, err := net.ResolveUDPAddr("udp", hostPort)
	if err != nil {
		return nil, fmt.Errorf("invalid dnstt target %q: %w", hostPort, err)
	}
	udpConn, err := net.DialUDP("udp", nil, remoteAddr)
	if err != nil {
		return nil, fmt.Errorf("failed to dial dnstt UDP %s: %w", hostPort, err)
	}

	rawConn := newDNSTTClientConn(udpConn, domain)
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

// --- Minimal DNS TXT wire codec (zero external dependencies) ---

func encodeDNSTTQuery(txID uint16, sid uint32, seq uint32, payload []byte, domain string) ([]byte, error) {
	frame := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint32(frame[0:4], sid)
	binary.BigEndian.PutUint32(frame[4:8], seq)
	copy(frame[8:], payload)

	enc := strings.ToLower(dnsttB32.EncodeToString(frame))
	var labels []string
	for len(enc) > 0 {
		n := 60
		if n > len(enc) {
			n = len(enc)
		}
		labels = append(labels, enc[:n])
		enc = enc[n:]
	}
	labels = append(labels, strings.Split(strings.Trim(domain, "."), ".")...)

	var buf bytes.Buffer
	var hdr [12]byte
	binary.BigEndian.PutUint16(hdr[0:2], txID)
	binary.BigEndian.PutUint16(hdr[2:4], 0x0100) // Standard query, RD=1
	binary.BigEndian.PutUint16(hdr[4:6], 1)      // QDCOUNT=1
	buf.Write(hdr[:])
	for _, lbl := range labels {
		if len(lbl) == 0 || len(lbl) > 63 {
			return nil, fmt.Errorf("invalid dns label length %d", len(lbl))
		}
		buf.WriteByte(byte(len(lbl)))
		buf.WriteString(lbl)
	}
	buf.WriteByte(0)
	var tail [4]byte
	binary.BigEndian.PutUint16(tail[0:2], dnsttTypeTXT)
	binary.BigEndian.PutUint16(tail[2:4], dnsttClassIN)
	buf.Write(tail[:])
	return buf.Bytes(), nil
}

func decodeDNSTTQuery(pkt []byte, domain string) (txID uint16, qnameRaw []byte, sid uint32, seq uint32, payload []byte, err error) {
	if len(pkt) < 17 {
		return 0, nil, 0, 0, nil, errors.New("short dns query")
	}
	txID = binary.BigEndian.Uint16(pkt[0:2])
	off := 12
	var labels []string
	for off < len(pkt) {
		l := int(pkt[off])
		off++
		if l == 0 {
			break
		}
		if l > 63 || off+l > len(pkt) {
			return 0, nil, 0, 0, nil, errors.New("truncated qname")
		}
		labels = append(labels, strings.ToLower(string(pkt[off:off+l])))
		off += l
	}
	if off > 267 || off+4 != len(pkt) || pkt[off-1] != 0 || binary.BigEndian.Uint16(pkt[4:6]) != 1 || pkt[2]&0x80 != 0 || binary.BigEndian.Uint16(pkt[off:]) != dnsttTypeTXT || binary.BigEndian.Uint16(pkt[off+2:]) != dnsttClassIN {
		return 0, nil, 0, 0, nil, errors.New("invalid DNS question")
	}
	qnameRaw = pkt[12:off]

	domParts := strings.Split(strings.Trim(strings.ToLower(domain), "."), ".")
	if len(labels) <= len(domParts) {
		return 0, nil, 0, 0, nil, errors.New("query missing payload labels")
	}
	for i := 0; i < len(domParts); i++ {
		if labels[len(labels)-len(domParts)+i] != domParts[i] {
			return 0, nil, 0, 0, nil, errors.New("domain suffix mismatch")
		}
	}
	b32Str := strings.ToUpper(strings.Join(labels[:len(labels)-len(domParts)], ""))
	raw, err := dnsttB32.DecodeString(b32Str)
	if err != nil || len(raw) < 8 || len(raw) > 8+dnsttMaxUplinkChunk {
		return 0, nil, 0, 0, nil, errors.New("invalid base32 frame")
	}
	sid = binary.BigEndian.Uint32(raw[0:4])
	seq = binary.BigEndian.Uint32(raw[4:8])
	payload = raw[8:]
	return txID, qnameRaw, sid, seq, payload, nil
}

func encodeDNSTTResponse(txID uint16, qnameRaw []byte, data []byte) []byte {
	var buf bytes.Buffer
	var hdr [12]byte
	binary.BigEndian.PutUint16(hdr[0:2], txID)
	binary.BigEndian.PutUint16(hdr[2:4], 0x8180) // Response, RD=1, RA=1
	binary.BigEndian.PutUint16(hdr[4:6], 1)      // QDCOUNT=1
	binary.BigEndian.PutUint16(hdr[6:8], 1)      // ANCOUNT=1
	buf.Write(hdr[:])
	buf.Write(qnameRaw)
	var qtail [4]byte
	binary.BigEndian.PutUint16(qtail[0:2], dnsttTypeTXT)
	binary.BigEndian.PutUint16(qtail[2:4], dnsttClassIN)
	buf.Write(qtail[:])

	// Answer RR: pointer to offset 12 (0xC00C) + TXT + IN + TTL=0 + RDLENGTH + 1-byte len + data
	var rr [12]byte
	rr[0] = 0xC0
	rr[1] = 0x0C
	binary.BigEndian.PutUint16(rr[2:4], dnsttTypeTXT)
	binary.BigEndian.PutUint16(rr[4:6], dnsttClassIN)
	binary.BigEndian.PutUint32(rr[6:10], 0)
	if len(data) > 250 {
		data = data[:250]
	}
	binary.BigEndian.PutUint16(rr[10:12], uint16(1+len(data)))
	buf.Write(rr[:])
	buf.WriteByte(byte(len(data)))
	buf.Write(data)
	return buf.Bytes()
}

func decodeDNSTTResponse(pkt []byte) (txID uint16, data []byte, err error) {
	if len(pkt) < 12 {
		return 0, nil, errors.New("short dns response")
	}
	txID = binary.BigEndian.Uint16(pkt[0:2])
	if pkt[2]&0x82 != 0x80 || pkt[3]&15 != 0 || binary.BigEndian.Uint16(pkt[4:6]) != 1 || binary.BigEndian.Uint16(pkt[6:8]) != 1 {
		return txID, nil, errors.New("unexpected DNS response")
	}
	off := 12
	for off < len(pkt) {
		l := int(pkt[off])
		off++
		if l == 0 {
			break
		}
		off += l
	}
	off += 4 // QTYPE + QCLASS
	if off+12 > len(pkt) {
		return txID, nil, errors.New("truncated answer header")
	}
	if pkt[off]&0xC0 == 0xC0 {
		off += 2
	} else {
		for off < len(pkt) && pkt[off] != 0 {
			off += 1 + int(pkt[off])
		}
		off++
	}
	if off+10 > len(pkt) {
		return txID, nil, errors.New("truncated rr")
	}
	if binary.BigEndian.Uint16(pkt[off:]) != dnsttTypeTXT || binary.BigEndian.Uint16(pkt[off+2:]) != dnsttClassIN {
		return txID, nil, errors.New("unexpected DNS record")
	}
	rdLen := int(binary.BigEndian.Uint16(pkt[off+8 : off+10]))
	off += 10
	if off+rdLen > len(pkt) || rdLen < 1 {
		return txID, nil, errors.New("truncated txt rdata")
	}
	txtLen := int(pkt[off])
	if txtLen > dnsttMaxDownlinkChunk || 1+txtLen != rdLen {
		return txID, nil, errors.New("invalid txt chunk len")
	}
	out := make([]byte, txtLen)
	copy(out, pkt[off+1:off+1+txtLen])
	return txID, out, nil
}

// --- Client-side net.Conn over DNS TXT polling ---

type dnsttClientConn struct {
	udp       *net.UDPConn
	domain    string
	sid       uint32
	seq       atomic.Uint32
	txID      atomic.Uint32
	inR       *io.PipeReader
	inW       *io.PipeWriter
	outCh     chan []byte
	done      chan struct{}
	closed    atomic.Bool
	closeOnce sync.Once
}

func newDNSTTClientConn(udp *net.UDPConn, domain string) *dnsttClientConn {
	var sidBytes [4]byte
	_, _ = rand.Read(sidBytes[:])
	sid := binary.BigEndian.Uint32(sidBytes[:])
	if sid == 0 {
		sid = 1
	}
	r, w := io.Pipe()
	c := &dnsttClientConn{
		udp:    udp,
		domain: domain,
		sid:    sid,
		inR:    r,
		inW:    w,
		outCh:  make(chan []byte, 64),
		done:   make(chan struct{}),
	}
	go c.loop()
	return c
}

func (c *dnsttClientConn) loop() {
	defer c.Close()
	rxBuf := make([]byte, 2048)
	ticker := time.NewTicker(dnsttPollInterval)
	defer ticker.Stop()

	for {
		var chunk []byte
		select {
		case <-c.done:
			return
		case chunk = <-c.outCh:
		case <-ticker.C:
			chunk = nil // Poll server for pending downlink bytes.
		}

		seq := c.seq.Add(1)
		tx := uint16(c.txID.Add(1))
		q, err := encodeDNSTTQuery(tx, c.sid, seq, chunk, c.domain)
		if err != nil {
			return
		}
		// Stop-and-wait. Retries reuse the sequence and transaction ID.
		var data []byte
		matched := false
		for tries := 0; tries < 4 && !matched; tries++ {
			_ = c.udp.SetDeadline(time.Now().Add(500 * time.Millisecond))
			if _, err := c.udp.Write(q); err != nil {
				return
			}
			for {
				n, err := c.udp.Read(rxBuf)
				if err != nil {
					break
				}
				id, reply, err := decodeDNSTTResponse(rxBuf[:n])
				if err == nil && id == tx && n >= len(q) && bytes.Equal(rxBuf[12:len(q)], q[12:]) {
					data = reply
					matched = true
					break
				}
			}
		}
		if !matched {
			return
		}
		if len(data) > 0 {
			if _, werr := c.inW.Write(data); werr != nil {
				return
			}
		}
	}
}

func (c *dnsttClientConn) Read(p []byte) (int, error) {
	return c.inR.Read(p)
}

func (c *dnsttClientConn) Write(p []byte) (int, error) {
	if c.closed.Load() {
		return 0, net.ErrClosed
	}
	written := 0
	for written < len(p) {
		end := written + dnsttMaxUplinkChunk
		if end > len(p) {
			end = len(p)
		}
		cp := make([]byte, end-written)
		copy(cp, p[written:end])
		select {
		case c.outCh <- cp:
			written = end
		case <-c.done:
			return written, net.ErrClosed
		}
	}
	return written, nil
}

func (c *dnsttClientConn) Close() error {
	c.closeOnce.Do(func() {
		c.closed.Store(true)
		close(c.done)
		_ = c.inR.Close()
		_ = c.inW.Close()
		_ = c.udp.Close()
	})
	return nil
}

func (c *dnsttClientConn) LocalAddr() net.Addr              { return c.udp.LocalAddr() }
func (c *dnsttClientConn) RemoteAddr() net.Addr             { return c.udp.RemoteAddr() }
func (c *dnsttClientConn) SetDeadline(time.Time) error      { return nil }
func (c *dnsttClientConn) SetReadDeadline(time.Time) error  { return nil }
func (c *dnsttClientConn) SetWriteDeadline(time.Time) error { return nil }

// --- Server-side net.Listener over DNS TXT ---

type dnsttServerSession struct {
	sid        uint32
	localAddr  net.Addr
	remoteAddr net.Addr
	inR        *io.PipeReader
	inW        *io.PipeWriter
	inCh       chan []byte
	done       chan struct{}
	outMu      sync.Mutex
	outBuf     bytes.Buffer
	lastSeq    uint32
	lastReply  []byte
	idle       *time.Timer
	release    func()
	closed     atomic.Bool
	closeOnce  sync.Once
}

func (s *dnsttServerSession) Read(p []byte) (int, error) {
	return s.inR.Read(p)
}

func (s *dnsttServerSession) Write(p []byte) (int, error) {
	if s.closed.Load() {
		return 0, net.ErrClosed
	}
	s.outMu.Lock()
	defer s.outMu.Unlock()
	if len(p) > 1<<20-s.outBuf.Len() {
		return 0, errors.New("dnstt send queue full")
	}
	return s.outBuf.Write(p)
}

func (s *dnsttServerSession) nextDownlinkChunk() []byte {
	s.outMu.Lock()
	defer s.outMu.Unlock()
	if s.outBuf.Len() == 0 {
		return nil
	}
	n := dnsttMaxDownlinkChunk
	if n > s.outBuf.Len() {
		n = s.outBuf.Len()
	}
	out := make([]byte, n)
	_, _ = s.outBuf.Read(out)
	return out
}

func (s *dnsttServerSession) runInPump() {
	defer s.inW.Close()
	for {
		select {
		case data := <-s.inCh:
			if _, err := s.inW.Write(data); err != nil {
				return
			}
		case <-s.done:
			return
		}
	}
}

func (s *dnsttServerSession) Close() error {
	s.closeOnce.Do(func() {
		s.closed.Store(true)
		close(s.done)
		if s.release != nil {
			s.release()
		}
		_ = s.inR.Close()
		_ = s.inW.Close()
	})
	return nil
}

func (s *dnsttServerSession) LocalAddr() net.Addr              { return s.localAddr }
func (s *dnsttServerSession) RemoteAddr() net.Addr             { return s.remoteAddr }
func (s *dnsttServerSession) SetDeadline(time.Time) error      { return nil }
func (s *dnsttServerSession) SetReadDeadline(time.Time) error  { return nil }
func (s *dnsttServerSession) SetWriteDeadline(time.Time) error { return nil }

type dnsttListener struct {
	pc        net.PacketConn
	domain    string
	tlsCfg    *tls.Config
	acceptCh  chan net.Conn
	done      chan struct{}
	closeOnce sync.Once

	mu       sync.Mutex
	sessions map[uint32]*dnsttServerSession
}

func newDNSTTListener(pc net.PacketConn, domain string, tlsCfg *tls.Config) *dnsttListener {
	l := &dnsttListener{
		pc:       pc,
		domain:   domain,
		tlsCfg:   tlsCfg,
		acceptCh: make(chan net.Conn, 32),
		done:     make(chan struct{}),
		sessions: make(map[uint32]*dnsttServerSession),
	}
	go l.serveLoop()
	return l
}

func (l *dnsttListener) serveLoop() {
	buf := make([]byte, 2048)
	for {
		n, addr, err := l.pc.ReadFrom(buf)
		if err != nil {
			select {
			case <-l.done:
				return
			default:
				continue
			}
		}
		txID, qnameRaw, sid, seq, payload, err := decodeDNSTTQuery(buf[:n], l.domain)
		if err != nil || sid == 0 {
			continue
		}

		l.mu.Lock()
		sess, exists := l.sessions[sid]
		select {
		case <-l.done:
			l.mu.Unlock()
			return
		default:
		}
		if !exists {
			if seq != 1 || len(l.sessions) >= 128 {
				l.mu.Unlock()
				continue
			}
			r, w := io.Pipe()
			sess = &dnsttServerSession{
				sid:        sid,
				localAddr:  l.pc.LocalAddr(),
				remoteAddr: addr,
				inR:        r,
				inW:        w,
				inCh:       make(chan []byte, 128),
				done:       make(chan struct{}),
			}
			sess.release = func() {
				l.mu.Lock()
				// A TLS Close can leave the last response queued. Keep a bounded
				// drain period so a retry can still retrieve it.
				if sess.idle.Stop() && l.sessions[sid] == sess {
					sess.idle.Reset(3 * time.Second)
				}
				l.mu.Unlock()
			}
			l.sessions[sid] = sess
			sess.idle = time.AfterFunc(dnsttSessionIdleTTL, func() {
				l.mu.Lock()
				if l.sessions[sid] == sess {
					delete(l.sessions, sid)
				}
				l.mu.Unlock()
				_ = sess.Close()
			})
			go sess.runInPump()
			go l.handshakeAndAccept(sess)
		}
		l.mu.Unlock()

		if addr.String() != sess.remoteAddr.String() {
			continue
		}
		if seq == sess.lastSeq && seq != 0 {
			_, _ = l.pc.WriteTo(sess.lastReply, addr)
			continue
		}
		if seq == 0 || seq != sess.lastSeq+1 {
			continue
		}
		if !sess.closed.Load() && len(payload) > 0 {
			select {
			case sess.inCh <- bytes.Clone(payload):
			default:
				continue
			}
		}
		l.mu.Lock()
		if !sess.closed.Load() && l.sessions[sid] == sess {
			sess.idle.Reset(dnsttSessionIdleTTL)
		}
		l.mu.Unlock()
		sess.lastSeq = seq
		resp := encodeDNSTTResponse(txID, qnameRaw, sess.nextDownlinkChunk())
		sess.lastReply = bytes.Clone(resp)
		_, _ = l.pc.WriteTo(resp, addr)
	}
}

func (l *dnsttListener) handshakeAndAccept(sess *dnsttServerSession) {
	tlsConn := tls.Server(sess, l.tlsCfg)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		_ = tlsConn.Close()
		_ = sess.Close()
		return
	}
	select {
	case l.acceptCh <- tlsConn:
	case <-sess.done:
		_ = tlsConn.Close()
	case <-l.done:
		_ = tlsConn.Close()
	}
}

func (l *dnsttListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.acceptCh:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *dnsttListener) Close() error {
	var err error
	l.closeOnce.Do(func() {
		close(l.done)
		err = l.pc.Close()
		l.mu.Lock()
		sessions := l.sessions
		l.sessions = make(map[uint32]*dnsttServerSession)
		l.mu.Unlock()
		for _, s := range sessions {
			s.idle.Stop()
			_ = s.Close()
		}
	})
	return err
}

func (l *dnsttListener) Addr() net.Addr {
	return l.pc.LocalAddr()
}

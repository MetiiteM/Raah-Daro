package transport

import (
	"bytes"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

func TestICMPParseEndpoint(t *testing.T) {
	ep, err := ParseEndpoint("icmp://198.51.100.10:5244")
	if err != nil {
		t.Fatalf("ParseEndpoint failed: %v", err)
	}
	if ep.Carrier != CarrierICMP || ep.Addr != "198.51.100.10:5244" {
		t.Fatalf("unexpected endpoint: %+v", ep)
	}
	if got := ep.String(); got != "icmp://198.51.100.10:5244" {
		t.Fatalf("unexpected String(): %q", got)
	}
	ip, id, err := parseICMPAddr(ep.TargetAddr())
	if err != nil || ip != "198.51.100.10" || id != 5244 {
		t.Fatalf("parseICMPAddr unexpected: ip=%q id=%d err=%v", ip, id, err)
	}
}

func TestICMPPacketAndFrameCodec(t *testing.T) {
	orig := icmpFrame{
		sessionID: 0x0102030405060708,
		seq:       42,
		flags:     icmpFlagData,
		payload:   []byte("raah-daro-icmp-payload"),
	}
	rawFrame := encodeICMPFrame(orig)
	pkt := encodeICMPPacket(icmpTypeEchoRequest, 5244, 7, rawFrame)

	icmpType, id, seq, body, ok := decodeICMPPacket(pkt)
	if !ok || icmpType != icmpTypeEchoRequest || id != 5244 || seq != 7 {
		t.Fatalf("decodeICMPPacket failed: ok=%v type=%d id=%d seq=%d", ok, icmpType, id, seq)
	}
	got, ok := decodeICMPFrame(body)
	if !ok || got.sessionID != orig.sessionID || got.seq != orig.seq || got.flags != orig.flags || !bytes.Equal(got.payload, orig.payload) {
		t.Fatalf("decodeICMPFrame mismatch: %+v", got)
	}

	// Corrupt checksum must fail cleanly.
	corrupt := append([]byte(nil), pkt...)
	corrupt[len(corrupt)-1] ^= 0xff
	if _, _, _, _, ok := decodeICMPPacket(corrupt); ok {
		t.Fatal("expected corrupted ICMP checksum to be rejected")
	}
}

type memPacketConn struct {
	addr   net.Addr
	peer   *memPacketConn
	ch     chan []byte
	closed chan struct{}
	once   sync.Once
}

func newMemPacketPair() (*memPacketConn, *memPacketConn) {
	a := &memPacketConn{addr: &net.IPAddr{IP: net.IPv4(127, 0, 0, 1)}, ch: make(chan []byte, 128), closed: make(chan struct{})}
	b := &memPacketConn{addr: &net.IPAddr{IP: net.IPv4(127, 0, 0, 2)}, ch: make(chan []byte, 128), closed: make(chan struct{})}
	a.peer, b.peer = b, a
	return a, b
}

func (m *memPacketConn) ReadFrom(p []byte) (int, net.Addr, error) {
	select {
	case data := <-m.ch:
		return copy(p, data), m.peer.addr, nil
	case <-m.closed:
		return 0, nil, io.EOF
	}
}

func (m *memPacketConn) WriteTo(p []byte, _ net.Addr) (int, error) {
	cp := append([]byte(nil), p...)
	select {
	case m.peer.ch <- cp:
		return len(p), nil
	case <-m.peer.closed:
		return 0, io.ErrClosedPipe
	case <-m.closed:
		return 0, io.ErrClosedPipe
	}
}

func (m *memPacketConn) Close() error {
	m.once.Do(func() { close(m.closed) })
	return nil
}

func (m *memPacketConn) LocalAddr() net.Addr                { return m.addr }
func (m *memPacketConn) SetDeadline(_ time.Time) error      { return nil }
func (m *memPacketConn) SetReadDeadline(_ time.Time) error  { return nil }
func (m *memPacketConn) SetWriteDeadline(_ time.Time) error { return nil }

func TestICMPStreamOrderedRoundTrip(t *testing.T) {
	clientPC, serverPC := newMemPacketPair()
	defer clientPC.Close()
	defer serverPC.Close()

	const echoID = uint16(5244)
	const sid = uint64(999111)
	client := newICMPStreamConn(clientPC, false, serverPC.addr, echoID, icmpTypeEchoRequest, sid, nil)
	server := newICMPStreamConn(serverPC, false, clientPC.addr, echoID, icmpTypeEchoReply, sid, nil)
	defer client.Close()
	defer server.Close()

	go func() {
		buf := make([]byte, 4096)
		for {
			n, _, err := serverPC.ReadFrom(buf)
			if err != nil {
				return
			}
			_, id, _, body, ok := decodeICMPPacket(buf[:n])
			if !ok || id != echoID {
				continue
			}
			if f, ok := decodeICMPFrame(body); ok && f.sessionID == sid {
				server.deliver(f.payload, (f.flags&icmpFlagFin) != 0)
			}
		}
	}()
	go func() {
		buf := make([]byte, 4096)
		for {
			n, _, err := clientPC.ReadFrom(buf)
			if err != nil {
				return
			}
			_, id, _, body, ok := decodeICMPPacket(buf[:n])
			if !ok || id != echoID {
				continue
			}
			if f, ok := decodeICMPFrame(body); ok && f.sessionID == sid {
				client.deliver(f.payload, (f.flags&icmpFlagFin) != 0)
			}
		}
	}()

	payload := bytes.Repeat([]byte("RAAH-DARO-ICMP-"), 200)
	go func() {
		_, _ = client.Write(payload)
	}()

	got := make([]byte, len(payload))
	if _, err := io.ReadFull(server, got); err != nil {
		t.Fatalf("server read failed: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatal("ICMP ordered stream payload mismatch")
	}
}

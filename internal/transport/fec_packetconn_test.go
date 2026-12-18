package transport

import (
	"bytes"
	"net"
	"sync"
	"testing"
	"time"
)

type lossyMemPacketConn struct {
	mu      sync.Mutex
	rx      chan memPkt
	peer    *lossyMemPacketConn
	addr    net.Addr
	dropIdx map[int]bool
	txCount int
	closed  bool
}

type memPkt struct {
	data []byte
	addr net.Addr
}

func newLossyPair(dropOnA map[int]bool) (*lossyMemPacketConn, *lossyMemPacketConn) {
	a := &lossyMemPacketConn{
		rx:      make(chan memPkt, 64),
		addr:    &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 10001},
		dropIdx: dropOnA,
	}
	b := &lossyMemPacketConn{
		rx:   make(chan memPkt, 64),
		addr: &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 10002},
	}
	a.peer = b
	b.peer = a
	return a, b
}

func (m *lossyMemPacketConn) WriteTo(p []byte, _ net.Addr) (int, error) {
	m.mu.Lock()
	idx := m.txCount
	m.txCount++
	drop := m.dropIdx != nil && m.dropIdx[idx]
	m.mu.Unlock()
	if drop {
		return len(p), nil
	}
	cp := make([]byte, len(p))
	copy(cp, p)
	m.peer.rx <- memPkt{data: cp, addr: m.addr}
	return len(p), nil
}

func (m *lossyMemPacketConn) ReadFrom(p []byte) (int, net.Addr, error) {
	select {
	case pkt := <-m.rx:
		return copy(p, pkt.data), pkt.addr, nil
	case <-time.After(2 * time.Second):
		return 0, nil, net.ErrClosed
	}
}

func (m *lossyMemPacketConn) Close() error                     { return nil }
func (m *lossyMemPacketConn) LocalAddr() net.Addr              { return m.addr }
func (m *lossyMemPacketConn) SetDeadline(time.Time) error      { return nil }
func (m *lossyMemPacketConn) SetReadDeadline(time.Time) error  { return nil }
func (m *lossyMemPacketConn) SetWriteDeadline(time.Time) error { return nil }

func TestFECPacketConnRecoversSingleLossPerGroup(t *testing.T) {
	// Drop packet #2 (index 2) out of a 5-packet group -> 20% packet loss.
	rawA, rawB := newLossyPair(map[int]bool{2: true})
	fecA := NewFECPacketConn(rawA, 5)
	fecB := NewFECPacketConn(rawB, 5)

	sent := [][]byte{
		[]byte("pkt-0-short"),
		[]byte("pkt-1-medium-payload-data"),
		[]byte("pkt-2-THIS-PACKET-WAS-DROPPED-AND-MUST-RECOVER"),
		[]byte("pkt-3-alpha"),
		[]byte("pkt-4-final-in-group"),
	}
	for _, msg := range sent {
		if _, err := fecA.WriteTo(msg, rawB.LocalAddr()); err != nil {
			t.Fatalf("WriteTo failed: %v", err)
		}
	}

	got := make(map[string]bool)
	buf := make([]byte, 2048)
	for i := 0; i < len(sent); i++ {
		n, _, err := fecB.ReadFrom(buf)
		if err != nil {
			t.Fatalf("ReadFrom %d failed: %v", i, err)
		}
		got[string(buf[:n])] = true
	}

	for i, msg := range sent {
		if !got[string(msg)] {
			t.Fatalf("missing payload %d (%q); got=%v", i, string(msg), got)
		}
	}
}

func TestFECPacketConnPassthroughNonFEC(t *testing.T) {
	rawA, rawB := newLossyPair(nil)
	fecB := NewFECPacketConn(rawB, 4)

	plain := []byte("legacy-unwrapped-datagram")
	if _, err := rawA.WriteTo(plain, rawB.LocalAddr()); err != nil {
		t.Fatalf("raw WriteTo failed: %v", err)
	}
	buf := make([]byte, 256)
	n, _, err := fecB.ReadFrom(buf)
	if err != nil {
		t.Fatalf("ReadFrom failed: %v", err)
	}
	if !bytes.Equal(buf[:n], plain) {
		t.Fatalf("expected %q, got %q", plain, buf[:n])
	}
}

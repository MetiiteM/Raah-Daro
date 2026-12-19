package l3tun

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"golang.org/x/crypto/chacha20poly1305"
	"io"
	"net"
	"raah-daro/internal/identity"
	"raah-daro/internal/peer"
	"runtime"
	"testing"
	"time"
)

func TestConfig(t *testing.T) {
	for _, x := range []struct {
		name, local, peer string
		mtu               int
	}{
		{"lo", "10.0.0.1/30", "10.0.0.2/30", 1400}, {"../../x", "10.0.0.1/30", "10.0.0.2/30", 1400},
		{"tun1", "10.0.0.1", "10.0.0.2/30", 1400}, {"tun1", "10.0.0.1/30", "10.0.0.1/30", 1400},
		{"tun1", "10.0.0.1/30", "10.0.0.3/30", 1400}, {"tun1", "10.0.0.1/30", "10.0.0.2/30", 100},
		{"tun1", "10.0.0.1/30", "192.0.2.1/32", 1400}, {"tun1", "10.0.0.1/30", "10.0.0.2/30", 9001},
	} {
		if _, err := Parse(x.name, x.local, x.peer, x.mtu); err == nil {
			t.Fatalf("accepted %+v", x)
		}
	}
	c, e := Parse("rd0", "10.0.0.1/30", "10.0.0.2/30", 0)
	if e != nil || c.MTU != 1400 {
		t.Fatal(c, e)
	}
	if runtime.GOOS != "linux" {
		if _, err := openDevice(c); err == nil {
			t.Fatal("expected unsupported")
		}
	}
}
func TestPacketRecords(t *testing.T) {
	key := make([]byte, 32)
	rand.Read(key)
	a, _ := chacha20poly1305.New(key)
	tx, rx := sequence{aead: a}, sequence{aead: a}
	p := bytes.Repeat([]byte{42}, 1300)
	first, e := tx.seal(p)
	if e != nil {
		t.Fatal(e)
	}
	second, e := tx.seal(p)
	if e != nil || bytes.Equal(first, second) {
		t.Fatal("repeated nonce")
	}
	check := func(b []byte, mtu int) {
		t.Helper()
		s := sequence{aead: a}
		if _, e := s.read(bytes.NewReader(b), mtu); e == nil {
			t.Fatal("accepted invalid record")
		}
	}
	check(second, 1400)
	check(first[:len(first)-1], 1400)
	check(first, 1200)
	modified := bytes.Clone(first)
	modified[10] ^= 1
	check(modified, 1400)
	for _, b := range [][]byte{first, second} {
		got, e := rx.read(bytes.NewReader(b), 1400)
		if e != nil || !bytes.Equal(p, got) {
			t.Fatal(e)
		}
	}
	if _, e := rx.read(bytes.NewReader(first), 1400); e == nil {
		t.Fatal("accepted replay")
	}
	tx.next = ^uint64(0)
	if _, e := tx.seal(p); e == nil {
		t.Fatal("nonce wrap")
	}
}
func testEndpoints(t *testing.T) (*Engine, *Engine) {
	t.Helper()
	a, e := identity.GenerateIdentity("primary")
	if e != nil {
		t.Fatal(e)
	}
	b, e := identity.GenerateIdentity("secondary")
	if e != nil {
		t.Fatal(e)
	}
	makeEndpoint := func(me, other *identity.Identity, dial bool, local, remote string) *Engine {
		ps, e := peer.NewStore(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		if e = ps.AddOrUpdatePeer(&peer.Peer{NodeID: other.NodeID, Fingerprint: other.Fingerprint, Role: other.Role, Status: "paired"}); e != nil {
			t.Fatal(e)
		}
		c, e := Parse("rd0", local, remote, 1400)
		if e != nil {
			t.Fatal(e)
		}
		engine, e := New(c, "127.0.0.1:0", dial, me, ps, other.NodeID, nil, nil)
		if e != nil {
			t.Fatal(e)
		}
		return engine
	}
	return makeEndpoint(a, b, true, "10.0.0.1/30", "10.0.0.2/30"), makeEndpoint(b, a, false, "10.0.0.2/30", "10.0.0.1/30")
}
func packet(e *Engine) []byte {
	b := make([]byte, 60)
	b[0] = 0x45
	binary.BigEndian.PutUint16(b[2:4], 60)
	copy(b[12:16], e.cfg.Local.AsSlice())
	copy(b[16:20], e.cfg.Peer.AsSlice())
	return b
}
func TestPinnedDuplexAndShutdown(t *testing.T) {
	a, b := testEndpoints(t)
	sock, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	a.addr = sock.Addr().String()
	b.addr = a.addr
	sock.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	da, ha := net.Pipe()
	db, hb := net.Pipe()
	defer ha.Close()
	defer hb.Close()
	if e = b.start(ctx, db); e != nil {
		t.Fatal(e)
	}
	defer b.Close()
	if e = a.start(ctx, da); e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	for !a.online.Load() || !b.online.Load() {
		select {
		case <-ctx.Done():
			t.Fatal("handshake timed out")
		case <-time.After(5 * time.Millisecond):
		}
	}
	ha.SetDeadline(time.Now().Add(2 * time.Second))
	hb.SetDeadline(time.Now().Add(2 * time.Second))
	for _, v := range []struct {
		from, to net.Conn
		engine   *Engine
	}{{ha, hb, a}, {hb, ha, b}} {
		want := packet(v.engine)
		bad := bytes.Clone(want)
		bad[12] ^= 1
		if _, e = v.from.Write(bad); e != nil {
			t.Fatal(e)
		}
		if _, e = v.from.Write(want); e != nil {
			t.Fatal(e)
		}
		got := make([]byte, len(want))
		if _, e = io.ReadFull(v.to, got); e != nil || !bytes.Equal(got, want) {
			t.Fatal(e, got)
		}
	}
	cancel()
	done := make(chan struct{})
	go func() { a.Close(); b.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("device shutdown stalled")
	}
	if up, tx, rx := a.Stats(); up || tx != 60 || rx != 60 {
		t.Fatal(up, tx, rx)
	}
}
func TestUnpairedCertificate(t *testing.T) {
	a, b := testEndpoints(t)
	other, _ := testEndpoints(t)
	a.tls.Certificates = other.tls.Certificates
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	x, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	y, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 2)
	go func() { result <- a.exchange(ctx, x, nil) }()
	go func() { result <- b.exchange(ctx, y, nil) }()
	for i := 0; i < 2; i++ {
		if <-result == nil {
			t.Fatal("accepted a different client identity")
		}
	}
	if ctx.Err() != nil {
		t.Fatal("invalid certificate did not fail promptly")
	}
	if a.online.Load() || b.online.Load() {
		t.Fatal("unpaired connection became active")
	}
}

package transport

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

func TestReorderedPOST(t *testing.T) {
	r, w := io.Pipe()
	defer r.Close()
	defer w.Close()
	s := &splitHTTPServerConn{upR: r, upW: w}
	if s.deliverOrderedUplink(19, []byte{9}) == nil {
		t.Fatal("window")
	}
	if e := s.deliverOrderedUplink(2, []byte{2}); e != nil {
		t.Fatal(e)
	}
	if e := s.deliverOrderedUplink(2, []byte{8}); e != nil {
		t.Fatal(e)
	}
	var wg sync.WaitGroup
	for i := 1; i <= 16; i++ {
		if i == 2 {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if e := s.deliverOrderedUplink(uint64(i), []byte{byte(i)}); e != nil {
				t.Error(e)
			}
		}()
	}
	go func() { wg.Wait(); w.Close() }()
	b, e := io.ReadAll(r)
	if e != nil || len(b) != 16 {
		t.Fatal(e, b)
	}
	for j, v := range b {
		if int(v) != j+1 {
			t.Fatal(b)
		}
	}
}
func TestDNSResponseReplay(t *testing.T) {
	pc, e := net.ListenPacket("udp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer pc.Close()
	peer, e := net.DialUDP("udp", nil, pc.LocalAddr().(*net.UDPAddr))
	if e != nil {
		t.Fatal(e)
	}
	c := newDNSTTClientConn(peer, defaultDNSTTDomain)
	defer c.Close()
	pc.SetDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 1024)
	n, a, e := pc.ReadFrom(buf)
	if e != nil {
		t.Fatal(e)
	}
	q := bytes.Clone(buf[:n])
	tx, name, _, _, _, e := decodeDNSTTQuery(q, defaultDNSTTDomain)
	if e != nil {
		t.Fatal(e)
	}
	pc.WriteTo(encodeDNSTTResponse(tx+1, name, []byte("bad")), a)
	n, _, e = pc.ReadFrom(buf)
	if e != nil || !bytes.Equal(q, buf[:n]) {
		t.Fatal("missing identical retry", e)
	}
	pc.WriteTo(encodeDNSTTResponse(binary.BigEndian.Uint16(q), name, []byte("yes")), a)
	b := make([]byte, 3)
	if _, e = io.ReadFull(c, b); e != nil || string(b) != "yes" {
		t.Fatal(e, string(b))
	}
}

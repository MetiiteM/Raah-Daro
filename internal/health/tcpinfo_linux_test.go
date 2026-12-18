//go:build linux

package health

import (
	"net"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func TestLinuxTCPInfoOffsetsAndLoopbackRead(t *testing.T) {
	// Verify Linux ABI offsets match syscall.TCPInfo on this kernel/arch
	var info syscall.TCPInfo
	if off := unsafe.Offsetof(info.Unacked); off != 24 {
		t.Fatalf("unexpected Unacked offset: %d", off)
	}
	if off := unsafe.Offsetof(info.Lost); off != 32 {
		t.Fatalf("unexpected Lost offset: %d", off)
	}
	if off := unsafe.Offsetof(info.Retrans); off != 36 {
		t.Fatalf("unexpected Retrans offset: %d", off)
	}
	if off := unsafe.Offsetof(info.Rtt); off != 68 {
		t.Fatalf("unexpected Rtt offset: %d", off)
	}
	if off := unsafe.Offsetof(info.Rttvar); off != 72 {
		t.Fatalf("unexpected Rttvar offset: %d", off)
	}
	if off := unsafe.Offsetof(info.Total_retrans); off != 100 {
		t.Fatalf("unexpected Total_retrans offset: %d", off)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		buf := make([]byte, 4096)
		_, _ = c.Read(buf)
		_, _ = c.Write([]byte("ack-ok"))
	}()

	conn, err := net.DialTimeout("tcp", ln.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	_, _ = conn.Write(make([]byte, 1024))
	var ack [6]byte
	_, _ = conn.Read(ack[:])

	snap, err := ReadTCPInfo(conn)
	if err != nil {
		t.Fatalf("ReadTCPInfo failed: %v", err)
	}
	if !snap.Available {
		t.Fatal("expected TCPInfo Available=true on Linux TCP socket")
	}
	if snap.RTT <= 0 || snap.SegsOut == 0 || snap.BytesAcked == 0 {
		t.Fatalf("expected populated Linux TCP_INFO counters, got %+v", snap)
	}

	// Verify wrapped connections implementing NetConn() (like tls.Conn or wss wsConn) also unwrap cleanly
	wrapped := &testNetConnWrapper{Conn: conn}
	wsnap, err := ReadTCPInfo(wrapped)
	if err != nil {
		t.Fatalf("ReadTCPInfo(wrapped) failed: %v", err)
	}
	if !wsnap.Available || wsnap.SegsOut == 0 {
		t.Fatalf("expected wrapped NetConn() to expose Linux TCP_INFO, got %+v", wsnap)
	}
	<-done
}

type testNetConnWrapper struct {
	net.Conn
}

func (w *testNetConnWrapper) NetConn() net.Conn {
	return w.Conn
}

package perf

import (
	"crypto/tls"
	"net"
	"testing"
)

type nestedWrapper struct {
	net.Conn
}

func (n nestedWrapper) NetConn() net.Conn {
	return n.Conn
}

func TestNormalizeAndParamsFor(t *testing.T) {
	if p, err := NormalizeProfile(""); err != nil || p != ProfileBalanced {
		t.Fatalf("empty profile = (%v, %v), want balanced", p, err)
	}
	if p, err := NormalizeProfile("  HIGH-THROUGHPUT "); err != nil || p != ProfileHighThroughput {
		t.Fatalf("high-throughput normalize = (%v, %v)", p, err)
	}
	if p, err := NormalizeProfile("low-latency"); err != nil || p != ProfileLowLatency {
		t.Fatalf("low-latency normalize = (%v, %v)", p, err)
	}
	if _, err := NormalizeProfile("turbo-unknown"); err == nil {
		t.Fatal("expected error for invalid profile")
	}

	low := ParamsFor(ProfileLowLatency)
	bal := ParamsFor(ProfileBalanced)
	high := ParamsFor(ProfileHighThroughput)

	if !(low.MuxMaxFrameSize < bal.MuxMaxFrameSize && bal.MuxMaxFrameSize < high.MuxMaxFrameSize) {
		t.Fatalf("unexpected frame size ordering: low=%d bal=%d high=%d",
			low.MuxMaxFrameSize, bal.MuxMaxFrameSize, high.MuxMaxFrameSize)
	}
	if !(low.MuxMaxStreamBuffer < bal.MuxMaxStreamBuffer && bal.MuxMaxStreamBuffer < high.MuxMaxStreamBuffer) {
		t.Fatalf("unexpected stream buffer ordering: low=%d bal=%d high=%d",
			low.MuxMaxStreamBuffer, bal.MuxMaxStreamBuffer, high.MuxMaxStreamBuffer)
	}
	if ClampPoolSize(0) != 1 || ClampPoolSize(-3) != 1 || ClampPoolSize(5) != 5 || ClampPoolSize(99) != MaxPoolSize {
		t.Fatal("ClampPoolSize bounds check failed")
	}
}

func TestTuneTCPConnUnwrapsNestedTLS(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		c, aerr := ln.Accept()
		if aerr == nil {
			_ = c.Close()
		}
	}()

	tcpConn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer tcpConn.Close()
	<-done

	tlsConn := tls.Client(tcpConn, &tls.Config{InsecureSkipVerify: true})
	wrapped := nestedWrapper{Conn: tlsConn}

	if got := UnwrapTCPConn(wrapped); got == nil {
		t.Fatal("expected UnwrapTCPConn to unwrap nestedWrapper -> tls.Conn -> *net.TCPConn")
	}
	if !TuneTCPConn(wrapped, ProfileHighThroughput) {
		t.Fatal("expected TuneTCPConn to return true for nested TCP conn")
	}

	p1, p2 := net.Pipe()
	defer p1.Close()
	defer p2.Close()
	if TuneTCPConn(p1, ProfileBalanced) {
		t.Fatal("expected TuneTCPConn on net.Pipe() to return false safely")
	}
}

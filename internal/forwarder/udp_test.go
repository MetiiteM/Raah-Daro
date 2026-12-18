package forwarder

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"testing"
	"time"
)

func startUDPEchoBackend(t *testing.T, network, addr string) (net.PacketConn, string) {
	t.Helper()
	pc, err := net.ListenPacket(network, addr)
	if err != nil {
		return nil, ""
	}
	go func() {
		buf := make([]byte, MaxUDPDatagramSize)
		for {
			n, raddr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			_, _ = pc.WriteTo(buf[:n], raddr)
		}
	}()
	return pc, pc.LocalAddr().String()
}

func TestDatagramFramingRoundtrip(t *testing.T) {
	var buf bytes.Buffer
	samples := [][]byte{
		[]byte{},
		[]byte("dns-query"),
		bytes.Repeat([]byte{0xAB}, 1400),
		bytes.Repeat([]byte{0xCD}, 8192),
	}
	for _, p := range samples {
		if err := WriteDatagram(&buf, p); err != nil {
			t.Fatalf("WriteDatagram(%d bytes) failed: %v", len(p), err)
		}
	}

	readBuf := make([]byte, MaxUDPDatagramSize)
	for i, want := range samples {
		n, err := ReadDatagram(&buf, readBuf)
		if err != nil {
			t.Fatalf("ReadDatagram #%d failed: %v", i, err)
		}
		if !bytes.Equal(readBuf[:n], want) {
			t.Fatalf("sample #%d mismatch: got %d bytes, want %d bytes", i, n, len(want))
		}
	}

	tooBig := make([]byte, MaxUDPDatagramSize+1)
	if err := WriteDatagram(&buf, tooBig); err == nil {
		t.Fatal("expected WriteDatagram to reject oversized packet")
	}
}

func TestEndToEndUDPForwardingMultiClient(t *testing.T) {
	backend, backendAddr := startUDPEchoBackend(t, "udp4", "127.0.0.1:0")
	if backend == nil {
		t.Fatal("failed to start udp4 echo backend")
	}
	defer backend.Close()

	srvSess, cliSess, cleanup := setupPairedSessions(t)
	defer cleanup()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go ServeEgress(ctx, cliSess, nil)

	rule := MappingRule{
		ID:         "udp-echo-v4",
		Protocol:   ProtoUDP,
		ListenAddr: "127.0.0.1:0",
		TargetAddr: backendAddr,
		Enabled:    true,
	}
	ingress, err := StartIngress(ctx, srvSess, rule)
	if err != nil {
		t.Fatalf("StartIngress udp failed: %v", err)
	}
	defer ingress.Close()

	// Multiple concurrent UDP clients maintain isolated NAT sessions without cross-talk
	const clients = 5
	const perClient = 10
	var wg sync.WaitGroup
	wg.Add(clients)

	for c := 0; c < clients; c++ {
		go func(cid int) {
			defer wg.Done()
			conn, err := net.DialTimeout("udp", ingress.Addr().String(), 3*time.Second)
			if err != nil {
				t.Errorf("client %d dial udp failed: %v", cid, err)
				return
			}
			defer conn.Close()

			buf := make([]byte, 2048)
			for m := 0; m < perClient; m++ {
				want := []byte(fmt.Sprintf("client-%d-msg-%d", cid, m))
				if _, err := conn.Write(want); err != nil {
					t.Errorf("client %d write #%d failed: %v", cid, m, err)
					return
				}
				_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
				n, err := conn.Read(buf)
				if err != nil {
					t.Errorf("client %d read #%d failed: %v", cid, m, err)
					return
				}
				if !bytes.Equal(buf[:n], want) {
					t.Errorf("client %d echo mismatch: got %q want %q", cid, string(buf[:n]), string(want))
					return
				}
			}
		}(c)
	}
	wg.Wait()

	// The last echo can reach the client before the forwarding goroutine
	// publishes its post-write counters. Keep exact totals after a bounded wait.
	st := ingress.Stats()
	for deadline := time.Now().Add(time.Second); (st.PacketsSent < clients*perClient || st.PacketsReceived < clients*perClient) && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
		st = ingress.Stats()
	}
	if st.TotalStreams != clients {
		t.Errorf("expected %d total UDP sessions, got %d", clients, st.TotalStreams)
	}
	if st.PacketsSent != clients*perClient || st.PacketsReceived != clients*perClient {
		t.Errorf("unexpected UDP packet stats: sent=%d recv=%d", st.PacketsSent, st.PacketsReceived)
	}
}

func TestEndToEndUDPForwardingIPv6(t *testing.T) {
	backend, backendAddr := startUDPEchoBackend(t, "udp6", "[::1]:0")
	if backend == nil {
		t.Skip("IPv6 loopback [::1] unavailable on this host")
	}
	defer backend.Close()

	srvSess, cliSess, cleanup := setupPairedSessions(t)
	defer cleanup()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go ServeEgress(ctx, cliSess, nil)

	rule := MappingRule{
		ID:         "udp-echo-v6",
		Protocol:   ProtoUDP,
		ListenAddr: "[::1]:0",
		TargetAddr: backendAddr,
		Enabled:    true,
	}
	ingress, err := StartIngress(ctx, srvSess, rule)
	if err != nil {
		t.Fatalf("StartIngress udp6 failed: %v", err)
	}
	defer ingress.Close()

	conn, err := net.DialTimeout("udp6", ingress.Addr().String(), 3*time.Second)
	if err != nil {
		t.Fatalf("dial udp6 failed: %v", err)
	}
	defer conn.Close()

	want := []byte("ipv6-datagram-roundtrip-ok")
	if _, err := conn.Write(want); err != nil {
		t.Fatalf("write udp6 failed: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	got := make([]byte, 512)
	n, err := conn.Read(got)
	if err != nil {
		t.Fatalf("read udp6 failed: %v", err)
	}
	if !bytes.Equal(got[:n], want) {
		t.Fatalf("udp6 echo mismatch: got %q want %q", string(got[:n]), string(want))
	}
}

func TestUDPIdleReapingAndMaxSessions(t *testing.T) {
	backend, backendAddr := startUDPEchoBackend(t, "udp4", "127.0.0.1:0")
	if backend == nil {
		t.Fatal("failed to start udp4 echo backend")
	}
	defer backend.Close()

	srvSess, cliSess, cleanup := setupPairedSessions(t)
	defer cleanup()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go ServeEgress(ctx, cliSess, nil)

	rule := MappingRule{
		ID:         "udp-idle-cap",
		Protocol:   ProtoUDP,
		ListenAddr: "127.0.0.1:0",
		TargetAddr: backendAddr,
		Enabled:    true,
	}
	ingress, err := StartIngressWithOptions(ctx, srvSess, rule, IngressOptions{
		UDPIdleTimeout: 180 * time.Millisecond,
		MaxUDPSessions: 2,
	})
	if err != nil {
		t.Fatalf("StartIngressWithOptions failed: %v", err)
	}
	defer ingress.Close()

	// Occupy both slots (MaxUDPSessions=2)
	c1, _ := net.Dial("udp", ingress.Addr().String())
	defer c1.Close()
	c2, _ := net.Dial("udp", ingress.Addr().String())
	defer c2.Close()

	buf := make([]byte, 256)
	for i, c := range []net.Conn{c1, c2} {
		_, _ = c.Write([]byte(fmt.Sprintf("slot-%d", i)))
		_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
		if _, err := c.Read(buf); err != nil {
			t.Fatalf("slot %d read failed: %v", i, err)
		}
	}

	// 3rd concurrent client while slots active -> bounded cap must drop safely without panic/starvation
	c3, _ := net.Dial("udp", ingress.Addr().String())
	defer c3.Close()
	_, _ = c3.Write([]byte("over-cap"))

	time.Sleep(80 * time.Millisecond)
	if st := ingress.Stats(); st.PacketsDropped < 1 {
		t.Fatalf("expected PacketsDropped >= 1 over cap, got %d", st.PacketsDropped)
	}

	// Wait for idle reaping (> 180ms + ticker check)
	reaped := false
	for i := 0; i < 30; i++ {
		if ingress.Stats().ActiveStreams == 0 {
			reaped = true
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !reaped {
		t.Fatalf("expected idle UDP sessions to reap to 0, got ActiveStreams=%d", ingress.Stats().ActiveStreams)
	}

	// After idle reaping, c3 can now establish a fresh session cleanly
	_, _ = c3.Write([]byte("reclaimed-slot"))
	_ = c3.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, err := c3.Read(buf)
	if err != nil || string(buf[:n]) != "reclaimed-slot" {
		t.Fatalf("expected c3 to reclaim slot after reap, got n=%d err=%v", n, err)
	}
}

func TestSimultaneousTCPAndUDPOnSamePort(t *testing.T) {
	// TCP echo server
	tcpLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("tcp listen failed: %v", err)
	}
	defer tcpLn.Close()
	go func() {
		for {
			c, aerr := tcpLn.Accept()
			if aerr != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()

	// UDP echo server
	udpSrv, udpTarget := startUDPEchoBackend(t, "udp4", "127.0.0.1:0")
	if udpSrv == nil {
		t.Fatal("udp backend failed")
	}
	defer udpSrv.Close()

	// Find a free port on 127.0.0.1 that both TCP & UDP can bind simultaneously
	probeLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("probe port failed: %v", err)
	}
	sharedListenAddr := probeLn.Addr().String()
	_ = probeLn.Close()

	dir, _ := os.MkdirTemp("", "fwd-dualproto-*")
	defer os.RemoveAll(dir)
	ms, err := NewMapStore(dir)
	if err != nil {
		t.Fatalf("NewMapStore failed: %v", err)
	}

	tcpRule, err := ms.AddRuleWithOptions(AddRuleOptions{
		Protocol:   ProtoTCP,
		ListenAddr: sharedListenAddr,
		TargetAddr: tcpLn.Addr().String(),
	})
	if err != nil {
		t.Fatalf("AddRuleWithOptions tcp failed: %v", err)
	}
	udpRule, err := ms.AddRuleWithOptions(AddRuleOptions{
		Protocol:   ProtoUDP,
		ListenAddr: sharedListenAddr,
		TargetAddr: udpTarget,
	})
	if err != nil {
		t.Fatalf("AddRuleWithOptions udp on same port failed: %v", err)
	}

	srvSess, cliSess, cleanup := setupPairedSessions(t)
	defer cleanup()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go ServeEgress(ctx, cliSess, nil)

	tcpIn, err := StartIngress(ctx, srvSess, *tcpRule)
	if err != nil {
		t.Fatalf("StartIngress tcp failed: %v", err)
	}
	defer tcpIn.Close()

	udpIn, err := StartIngress(ctx, srvSess, *udpRule)
	if err != nil {
		t.Fatalf("StartIngress udp on same port failed: %v", err)
	}
	defer udpIn.Close()

	// Drive concurrent TCP and UDP bursts through shared tunnel concurrently
	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		for i := 0; i < 10; i++ {
			c, cerr := net.DialTimeout("tcp", sharedListenAddr, 3*time.Second)
			if cerr != nil {
				t.Errorf("tcp dial #%d failed: %v", i, cerr)
				return
			}
			msg := []byte(fmt.Sprintf("tcp-concurrent-%d", i))
			_, _ = c.Write(msg)
			got := make([]byte, len(msg))
			_, rerr := io.ReadFull(c, got)
			_ = c.Close()
			if rerr != nil || !bytes.Equal(got, msg) {
				t.Errorf("tcp echo #%d failed: got=%q err=%v", i, string(got), rerr)
				return
			}
		}
	}()

	go func() {
		defer wg.Done()
		c, uerr := net.DialTimeout("udp", sharedListenAddr, 3*time.Second)
		if uerr != nil {
			t.Errorf("udp dial failed: %v", uerr)
			return
		}
		defer c.Close()
		buf := make([]byte, 512)
		for i := 0; i < 10; i++ {
			msg := []byte(fmt.Sprintf("udp-concurrent-%d", i))
			_, _ = c.Write(msg)
			_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
			n, rerr := c.Read(buf)
			if rerr != nil || !bytes.Equal(buf[:n], msg) {
				t.Errorf("udp echo #%d failed: got=%q err=%v", i, string(buf[:n]), rerr)
				return
			}
		}
	}()

	wg.Wait()
}

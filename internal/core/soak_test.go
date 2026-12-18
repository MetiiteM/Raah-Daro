package core

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"net"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"raah-daro/internal/forwarder"
	"raah-daro/internal/session"
)

// testCarrierRelay is an in-process fault-injecting TCP relay used to test
// abrupt link drops and silent blackhole outages without affecting host OS networking.
type testCarrierRelay struct {
	ln         net.Listener
	targetAddr string
	blackhole  atomic.Bool
	closed     atomic.Bool

	mu    sync.Mutex
	conns map[net.Conn]struct{}
	wg    sync.WaitGroup
}

func startTestCarrierRelay(t *testing.T, targetAddr string) *testCarrierRelay {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("relay listen: %v", err)
	}
	r := &testCarrierRelay{
		ln:         ln,
		targetAddr: targetAddr,
		conns:      make(map[net.Conn]struct{}),
	}
	r.wg.Add(1)
	go r.acceptLoop()
	return r
}

func (r *testCarrierRelay) Addr() string {
	return r.ln.Addr().String()
}

func (r *testCarrierRelay) track(c net.Conn) {
	r.mu.Lock()
	r.conns[c] = struct{}{}
	r.mu.Unlock()
}

func (r *testCarrierRelay) untrack(c net.Conn) {
	r.mu.Lock()
	delete(r.conns, c)
	r.mu.Unlock()
}

func (r *testCarrierRelay) SeverAll() {
	r.mu.Lock()
	snapshot := make([]net.Conn, 0, len(r.conns))
	for c := range r.conns {
		snapshot = append(snapshot, c)
	}
	r.mu.Unlock()

	for _, c := range snapshot {
		_ = c.Close()
	}
}

func (r *testCarrierRelay) SetBlackhole(v bool) {
	r.blackhole.Store(v)
}

func (r *testCarrierRelay) Close() {
	r.closed.Store(true)
	_ = r.ln.Close()
	r.SeverAll()
	r.wg.Wait()
}

func (r *testCarrierRelay) acceptLoop() {
	defer r.wg.Done()
	for {
		clientConn, err := r.ln.Accept()
		if err != nil {
			return
		}
		if r.closed.Load() {
			_ = clientConn.Close()
			return
		}
		r.wg.Add(1)
		go r.handleConn(clientConn)
	}
}

func (r *testCarrierRelay) handleConn(clientConn net.Conn) {
	defer r.wg.Done()
	r.track(clientConn)
	defer func() {
		r.untrack(clientConn)
		_ = clientConn.Close()
	}()

	// During blackhole, drop handshake/bytes silently rather than resetting immediately
	for r.blackhole.Load() && !r.closed.Load() {
		_ = clientConn.SetReadDeadline(time.Now().Add(40 * time.Millisecond))
		var scratch [512]byte
		_, _ = clientConn.Read(scratch[:])
		time.Sleep(15 * time.Millisecond)
	}
	if r.closed.Load() {
		return
	}
	_ = clientConn.SetReadDeadline(time.Time{})

	serverConn, err := net.DialTimeout("tcp", r.targetAddr, 2*time.Second)
	if err != nil {
		return
	}
	r.track(serverConn)
	defer func() {
		r.untrack(serverConn)
		_ = serverConn.Close()
	}()

	var copyWG sync.WaitGroup
	pipeFunc := func(dst, src net.Conn) {
		defer copyWG.Done()
		buf := make([]byte, 16*1024)
		for {
			n, err := src.Read(buf)
			if n > 0 {
				if !r.blackhole.Load() {
					if _, wErr := dst.Write(buf[:n]); wErr != nil {
						return
					}
				}
			}
			if err != nil {
				return
			}
		}
	}

	copyWG.Add(2)
	go pipeFunc(serverConn, clientConn)
	go pipeFunc(clientConn, serverConn)
	copyWG.Wait()
}

func runConcurrentEchoWave(addr string, concurrency int, payloadSize int) error {
	var wg sync.WaitGroup
	errCh := make(chan error, concurrency)

	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			payload := make([]byte, payloadSize)
			_, _ = rand.Read(payload)

			conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
			if err != nil {
				errCh <- err
				return
			}
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(15 * time.Second))

			if _, err := conn.Write(payload); err != nil {
				errCh <- err
				return
			}
			if tcpConn, ok := conn.(*net.TCPConn); ok {
				_ = tcpConn.CloseWrite()
			}

			got, err := io.ReadAll(conn)
			if err != nil {
				errCh <- err
				return
			}
			if !bytes.Equal(got, payload) {
				errCh <- fmt.Errorf("echo mismatch: got %d bytes, want %d bytes", len(got), len(payload))
			}
		}()
	}

	wg.Wait()
	close(errCh)

	for err := range errCh {
		if err != nil {
			return err
		}
	}
	return nil
}

func TestPathManagerReconnectChurnAndStreamStability(t *testing.T) {
	runtime.GC()
	baselineGoroutines := runtime.NumGoroutine()

	backendIranAddr, closeBackendIran := startEchoBackend(t)
	defer closeBackendIran()
	backendKharejAddr, closeBackendKharej := startEchoBackend(t)
	defer closeBackendKharej()

	// Sized to remain reliable even under full-repo parallel `go test -race` on 1-vCPU runners.
	cfg := ManagerConfig{
		MaxWarmPaths:      4,
		DialTimeout:       1 * time.Second,
		HealthyResetAfter: 400 * time.Millisecond,
		SessionConfig: session.Config{
			HandshakeTimeout:    4 * time.Second,
			HeartbeatInterval:   80 * time.Millisecond,
			DegradedAfter:       400 * time.Millisecond,
			DeadTimeout:         1200 * time.Millisecond,
			ControlWriteTimeout: 600 * time.Millisecond,
		},
		BackoffConfig: BackoffConfig{
			MinDelay:    50 * time.Millisecond,
			MaxDelay:    250 * time.Millisecond,
			Factor:      2.0,
			JitterRatio: 0.1,
		},
	}

	pmIran, pmKharej, cleanupManagers := setupPairedManagers(t, cfg, cfg)

	ctx, cancel := context.WithCancel(context.Background())

	khLn, err := pmKharej.StartListener(ctx, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("StartListener: %v", err)
	}

	relay := startTestCarrierRelay(t, khLn.Addr().String())

	ingIran, err := forwarder.StartIngress(ctx, pmIran, forwarder.MappingRule{
		ID:         "ir-to-kh",
		Protocol:   "tcp",
		ListenAddr: "127.0.0.1:0",
		TargetAddr: backendKharejAddr,
		Enabled:    true,
	})
	if err != nil {
		t.Fatalf("StartIngress Iran: %v", err)
	}

	ingKharej, err := forwarder.StartIngress(ctx, pmKharej, forwarder.MappingRule{
		ID:         "kh-to-ir",
		Protocol:   "tcp",
		ListenAddr: "127.0.0.1:0",
		TargetAddr: backendIranAddr,
		Enabled:    true,
	})
	if err != nil {
		t.Fatalf("StartIngress Kharej: %v", err)
	}

	if err := pmIran.StartConnector(ctx, relay.Addr()); err != nil {
		t.Fatalf("StartConnector: %v", err)
	}

	waitReady := func(label, excludePathID string) string {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			if _, infoIr, e1 := pmIran.SelectBestPath(); e1 == nil && infoIr.PathID != excludePathID {
				if _, infoKh, e2 := pmKharej.SelectBestPath(); e2 == nil && infoKh.PathID == infoIr.PathID {
					return infoIr.PathID
				}
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for bidirectional paths (%s)", label)
		return ""
	}

	waitBothDropped := func(label string) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			_, _, e1 := pmIran.SelectBestPath()
			_, _, e2 := pmKharej.SelectBestPath()
			if e1 == ErrNoActivePath && e2 == ErrNoActivePath {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for both peers to drop dead path (%s)", label)
	}

	// Wave 1: Bidirectional concurrent streams before any outage
	pathID1 := waitReady("initial", "")
	if err := runConcurrentEchoWave(ingIran.Addr().String(), 20, 8192); err != nil {
		t.Fatalf("wave 1 iran->kharej failed: %v", err)
	}
	if err := runConcurrentEchoWave(ingKharej.Addr().String(), 20, 8192); err != nil {
		t.Fatalf("wave 1 kharej->iran failed: %v", err)
	}

	// Fault 1: Abrupt carrier drop -> wait for fresh replacement path ID
	relay.SeverAll()
	pathID2 := waitReady("post-sever-recovery", pathID1)
	if err := runConcurrentEchoWave(ingIran.Addr().String(), 20, 8192); err != nil {
		t.Fatalf("wave 2 post-sever failed: %v", err)
	}

	// Fault 2: Silent blackhole -> wait for DeadTimeout on both peers -> unblackhole -> recovery
	relay.SetBlackhole(true)
	waitBothDropped("silent-blackhole")
	relay.SetBlackhole(false)
	_ = waitReady("post-blackhole-recovery", pathID2)

	// Wave 3: Simultaneous bidirectional concurrent streams after blackhole recovery
	var biWG sync.WaitGroup
	var errIrKh, errKhIr error
	biWG.Add(2)
	go func() {
		defer biWG.Done()
		errIrKh = runConcurrentEchoWave(ingIran.Addr().String(), 20, 8192)
	}()
	go func() {
		defer biWG.Done()
		errKhIr = runConcurrentEchoWave(ingKharej.Addr().String(), 20, 8192)
	}()
	biWG.Wait()
	if errIrKh != nil {
		t.Fatalf("wave 3 iran->kharej failed: %v", errIrKh)
	}
	if errKhIr != nil {
		t.Fatalf("wave 3 kharej->iran failed: %v", errKhIr)
	}

	// Clean teardown & goroutine leak check
	_ = ingIran.Close()
	_ = ingKharej.Close()
	cancel()
	relay.Close()
	pmIran.Wait()
	pmKharej.Wait()
	cleanupManagers()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		runtime.GC()
		if runtime.NumGoroutine() <= baselineGoroutines+3 {
			return
		}
		time.Sleep(40 * time.Millisecond)
	}
	afterGoroutines := runtime.NumGoroutine()
	t.Fatalf("goroutine leak detected after churn soak test: baseline=%d after=%d", baselineGoroutines, afterGoroutines)
}

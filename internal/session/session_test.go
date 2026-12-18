package session

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"raah-daro/internal/identity"
	"raah-daro/internal/mux"
	"raah-daro/internal/peer"
)

func TestSessionLifecycleAndStream(t *testing.T) {
	serverDir, _ := os.MkdirTemp("", "raah-sess-srv-*")
	defer os.RemoveAll(serverDir)
	clientDir, _ := os.MkdirTemp("", "raah-sess-cli-*")
	defer os.RemoveAll(clientDir)

	serverID, _ := identity.GenerateIdentity("primary")
	clientID, _ := identity.GenerateIdentity("secondary")

	serverPeerStore, _ := peer.NewStore(serverDir)
	clientPeerStore, _ := peer.NewStore(clientDir)

	// Register peers in each other's stores
	_ = serverPeerStore.AddOrUpdatePeer(&peer.Peer{
		NodeID:      clientID.NodeID,
		Fingerprint: clientID.Fingerprint,
		Role:        clientID.Role,
		Status:      "paired",
	})
	_ = clientPeerStore.AddOrUpdatePeer(&peer.Peer{
		NodeID:      serverID.NodeID,
		Fingerprint: serverID.Fingerprint,
		Role:        serverID.Role,
		Status:      "paired",
	})

	serverTLS, err := ServerTLSConfig(serverID, serverPeerStore)
	if err != nil {
		t.Fatalf("ServerTLSConfig failed: %v", err)
	}

	ln, err := tls.Listen("tcp", "127.0.0.1:0", serverTLS)
	if err != nil {
		t.Fatalf("tls.Listen failed: %v", err)
	}
	defer ln.Close()

	serverAddr := ln.Addr().String()

	var serverSess *Session
	serverDone := make(chan struct{})

	go func() {
		defer close(serverDone)
		conn, err := ln.Accept()
		if err != nil {
			t.Errorf("ln.Accept failed: %v", err)
			return
		}

		serverSess, err = NewServerSession(serverID, conn)
		if err != nil {
			t.Errorf("NewServerSession failed: %v", err)
			return
		}
		defer serverSess.Close()

		// Accept a data stream
		dataStream, err := serverSess.AcceptDataStream()
		if err != nil {
			t.Errorf("AcceptDataStream failed: %v", err)
			return
		}
		defer dataStream.Close()

		buf := make([]byte, 1024)
		n, err := dataStream.Read(buf)
		if err != nil {
			t.Errorf("Read failed: %v", err)
			return
		}

		// Echo back
		_, _ = dataStream.Write(buf[:n])
	}()

	clientTLS, err := ClientTLSConfig(clientID, clientPeerStore, serverID.Fingerprint)
	if err != nil {
		t.Fatalf("ClientTLSConfig failed: %v", err)
	}

	rawConn, err := tls.Dial("tcp", serverAddr, clientTLS)
	if err != nil {
		t.Fatalf("tls.Dial failed: %v", err)
	}

	clientSess, err := NewClientSession(clientID, rawConn)
	if err != nil {
		t.Fatalf("NewClientSession failed: %v", err)
	}
	defer clientSess.Close()

	// Verify Path info
	info := clientSess.PathInfo()
	if info.RemoteNodeID != serverID.NodeID {
		t.Errorf("remote node id mismatch: %s vs %s", info.RemoteNodeID, serverID.NodeID)
	}
	if info.State != PathStateUp {
		t.Errorf("expected state UP, got %s", info.State)
	}

	// Open data stream and verify echo
	stream, err := clientSess.OpenDataStream()
	if err != nil {
		t.Fatalf("OpenDataStream failed: %v", err)
	}
	defer stream.Close()

	msg := []byte("tunnel packet test 12345")
	if _, err := stream.Write(msg); err != nil {
		t.Fatalf("stream.Write failed: %v", err)
	}

	reply := make([]byte, len(msg))
	if _, err := io.ReadFull(stream, reply); err != nil {
		t.Fatalf("io.ReadFull failed: %v", err)
	}

	if string(reply) != string(msg) {
		t.Errorf("echo mismatch: got %s, expected %s", string(reply), string(msg))
	}

	select {
	case <-serverDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for server")
	}
}

func TestUnauthorizedPeerRejected(t *testing.T) {
	serverDir, _ := os.MkdirTemp("", "raah-srv-*")
	defer os.RemoveAll(serverDir)
	clientDir, _ := os.MkdirTemp("", "raah-cli-*")
	defer os.RemoveAll(clientDir)

	serverID, _ := identity.GenerateIdentity("primary")
	unauthorizedClient, _ := identity.GenerateIdentity("secondary")

	// Server does NOT have this client in its peer store
	serverPeerStore, _ := peer.NewStore(serverDir)
	clientPeerStore, _ := peer.NewStore(clientDir)

	serverTLS, _ := ServerTLSConfig(serverID, serverPeerStore)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", serverTLS)
	if err != nil {
		t.Fatalf("tls.Listen failed: %v", err)
	}
	defer ln.Close()

	go func() {
		conn, err := ln.Accept()
		if err == nil {
			defer conn.Close()
			_ = conn.(*tls.Conn).Handshake()
		}
	}()

	clientTLS, _ := ClientTLSConfig(unauthorizedClient, clientPeerStore, "")

	dialer := &net.Dialer{Timeout: 2 * time.Second}
	conn, err := tls.DialWithDialer(dialer, "tcp", ln.Addr().String(), clientTLS)
	if err == nil {
		_ = conn.Close()
		t.Fatal("expected unauthorized client TLS handshake to fail, but succeeded")
	}
}

func TestSymmetricHeartbeatAndEWMA(t *testing.T) {
	serverDir, _ := os.MkdirTemp("", "raah-hb-srv-*")
	defer os.RemoveAll(serverDir)
	clientDir, _ := os.MkdirTemp("", "raah-hb-cli-*")
	defer os.RemoveAll(clientDir)

	serverID, _ := identity.GenerateIdentity("primary")
	clientID, _ := identity.GenerateIdentity("secondary")

	serverPeers, _ := peer.NewStore(serverDir)
	clientPeers, _ := peer.NewStore(clientDir)
	_ = serverPeers.AddOrUpdatePeer(&peer.Peer{
		NodeID: clientID.NodeID, Fingerprint: clientID.Fingerprint, Role: clientID.Role, Status: "paired",
	})
	_ = clientPeers.AddOrUpdatePeer(&peer.Peer{
		NodeID: serverID.NodeID, Fingerprint: serverID.Fingerprint, Role: serverID.Role, Status: "paired",
	})

	serverTLS, _ := ServerTLSConfig(serverID, serverPeers)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", serverTLS)
	if err != nil {
		t.Fatalf("tls.Listen failed: %v", err)
	}
	defer ln.Close()

	cfg := Config{
		HandshakeTimeout:  5 * time.Second,
		HeartbeatInterval: 30 * time.Millisecond,
		DegradedAfter:     150 * time.Millisecond,
		DeadTimeout:       400 * time.Millisecond,
	}

	srvSessCh := make(chan *Session, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		s, err := NewServerSessionWithConfig(serverID, conn, cfg)
		if err == nil {
			srvSessCh <- s
		}
	}()

	clientTLS, _ := ClientTLSConfig(clientID, clientPeers, serverID.Fingerprint)
	rawConn, err := tls.Dial("tcp", ln.Addr().String(), clientTLS)
	if err != nil {
		t.Fatalf("tls.Dial failed: %v", err)
	}
	clientSess, err := NewClientSessionWithConfig(clientID, rawConn, cfg)
	if err != nil {
		t.Fatalf("NewClientSessionWithConfig failed: %v", err)
	}
	defer clientSess.Close()

	var serverSess *Session
	select {
	case serverSess = <-srvSessCh:
		defer serverSess.Close()
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for server session")
	}

	// Wait for at least 2 heartbeat round-trips on both sides
	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		ci := clientSess.PathInfo()
		si := serverSess.PathInfo()
		if ci.EWMARTT > 0 && si.EWMARTT > 0 {
			if ci.DialerNodeID != clientID.NodeID || si.DialerNodeID != clientID.NodeID {
				t.Fatalf("dialer node id mismatch: client=%s server=%s expected=%s",
					ci.DialerNodeID, si.DialerNodeID, clientID.NodeID)
			}
			if ci.CreatedAt.IsZero() || si.CreatedAt.IsZero() {
				t.Fatalf("expected non-zero session CreatedAt")
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}

	t.Fatalf("expected symmetric heartbeat EWMA RTT > 0 on both sides; got client=%v server=%v",
		clientSess.PathInfo().EWMARTT, serverSess.PathInfo().EWMARTT)
}

// blackholeConn simulates a silent "connected-but-dead" TCP link once blackholed is true.
type blackholeConn struct {
	net.Conn
	blackholed atomic.Bool
	closeOnce  sync.Once
	closedCh   chan struct{}
}

func newBlackholeConn(c net.Conn) *blackholeConn {
	return &blackholeConn{
		Conn:     c,
		closedCh: make(chan struct{}),
	}
}

func (b *blackholeConn) Read(p []byte) (int, error) {
	if b.blackholed.Load() {
		<-b.closedCh
		return 0, net.ErrClosed
	}
	// Poll softly around read calls so flipping blackholed doesn't require raw close immediately
	n, err := b.Conn.Read(p)
	if b.blackholed.Load() {
		<-b.closedCh
		return 0, net.ErrClosed
	}
	return n, err
}

func (b *blackholeConn) Write(p []byte) (int, error) {
	if b.blackholed.Load() {
		// Packet silently dropped in blackhole network (TCP send doesn't immediately error)
		return len(p), nil
	}
	return b.Conn.Write(p)
}

func (b *blackholeConn) Close() error {
	b.closeOnce.Do(func() {
		close(b.closedCh)
	})
	return b.Conn.Close()
}

func TestDeadPeerTimeoutDetection(t *testing.T) {
	serverDir, _ := os.MkdirTemp("", "raah-dead-srv-*")
	defer os.RemoveAll(serverDir)
	clientDir, _ := os.MkdirTemp("", "raah-dead-cli-*")
	defer os.RemoveAll(clientDir)

	serverID, _ := identity.GenerateIdentity("primary")
	clientID, _ := identity.GenerateIdentity("secondary")

	serverPeers, _ := peer.NewStore(serverDir)
	clientPeers, _ := peer.NewStore(clientDir)
	_ = serverPeers.AddOrUpdatePeer(&peer.Peer{
		NodeID: clientID.NodeID, Fingerprint: clientID.Fingerprint, Role: clientID.Role, Status: "paired",
	})
	_ = clientPeers.AddOrUpdatePeer(&peer.Peer{
		NodeID: serverID.NodeID, Fingerprint: serverID.Fingerprint, Role: serverID.Role, Status: "paired",
	})

	serverTLS, _ := ServerTLSConfig(serverID, serverPeers)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen failed: %v", err)
	}
	defer ln.Close()

	cfg := Config{
		HandshakeTimeout:    5 * time.Second,
		HeartbeatInterval:   25 * time.Millisecond,
		DegradedAfter:       70 * time.Millisecond,
		DeadTimeout:         180 * time.Millisecond,
		ControlWriteTimeout: 80 * time.Millisecond,
	}

	srvSessCh := make(chan *Session, 1)
	go func() {
		raw, err := ln.Accept()
		if err != nil {
			return
		}
		tconn := tls.Server(raw, serverTLS)
		if err := tconn.Handshake(); err != nil {
			_ = raw.Close()
			return
		}
		s, err := NewServerSessionWithConfig(serverID, tconn, cfg)
		if err == nil {
			srvSessCh <- s
		}
	}()

	tcpConn, err := net.DialTimeout("tcp", ln.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatalf("net.DialTimeout failed: %v", err)
	}
	bh := newBlackholeConn(tcpConn)
	clientTLS, _ := ClientTLSConfig(clientID, clientPeers, serverID.Fingerprint)
	tcli := tls.Client(bh, clientTLS)
	if err := tcli.Handshake(); err != nil {
		t.Fatalf("tls handshake failed: %v", err)
	}

	clientSess, err := NewClientSessionWithConfig(clientID, tcli, cfg)
	if err != nil {
		t.Fatalf("NewClientSessionWithConfig failed: %v", err)
	}
	defer clientSess.Close()

	var serverSess *Session
	select {
	case serverSess = <-srvSessCh:
		defer serverSess.Close()
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for server session")
	}

	// Ensure initial heartbeat succeeds first
	time.Sleep(40 * time.Millisecond)

	// Trigger silent blackhole on the TCP carrier without closing sockets
	bh.blackholed.Store(true)

	// Should observe DEGRADED state before dying, then close via DeadTimeout
	sawDegraded := false
	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		select {
		case <-clientSess.Done():
			info := clientSess.PathInfo()
			if info.State != PathStateDown {
				t.Fatalf("expected closed session state DOWN, got %s", info.State)
			}
			if !strings.Contains(info.CloseReason, "dead peer timeout") {
				t.Fatalf("expected CloseReason to mention dead peer timeout, got %q", info.CloseReason)
			}
			if !sawDegraded {
				t.Logf("Note: transitioned straight through check window before polling observed DEGRADED")
			}
			return
		default:
			if clientSess.PathInfo().State == PathStateDegraded {
				sawDegraded = true
			}
			time.Sleep(15 * time.Millisecond)
		}
	}

	t.Fatal("timed out waiting for dead-peer timeout to close blackholed session")
}

func TestSessionHealthStalledWhileKeepaliveResponsive(t *testing.T) {
	serverDir, _ := os.MkdirTemp("", "raah-stall-srv-*")
	defer os.RemoveAll(serverDir)
	clientDir, _ := os.MkdirTemp("", "raah-stall-cli-*")
	defer os.RemoveAll(clientDir)

	serverID, _ := identity.GenerateIdentity("primary")
	clientID, _ := identity.GenerateIdentity("secondary")

	serverPeers, _ := peer.NewStore(serverDir)
	clientPeers, _ := peer.NewStore(clientDir)
	_ = serverPeers.AddOrUpdatePeer(&peer.Peer{
		NodeID: clientID.NodeID, Fingerprint: clientID.Fingerprint, Role: clientID.Role, Status: "paired",
	})
	_ = clientPeers.AddOrUpdatePeer(&peer.Peer{
		NodeID: serverID.NodeID, Fingerprint: serverID.Fingerprint, Role: serverID.Role, Status: "paired",
	})

	serverTLS, _ := ServerTLSConfig(serverID, serverPeers)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", serverTLS)
	if err != nil {
		t.Fatalf("tls.Listen failed: %v", err)
	}
	defer ln.Close()

	cfg := Config{
		HandshakeTimeout:    3 * time.Second,
		HeartbeatInterval:   30 * time.Millisecond,
		DegradedAfter:       600 * time.Millisecond,
		DeadTimeout:         2000 * time.Millisecond,
		ControlWriteTimeout: 300 * time.Millisecond,
		StallTimeout:        160 * time.Millisecond,
		AdaptiveTimers:      false,
	}

	srvSessCh := make(chan *Session, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		if s, err := NewServerSessionWithConfig(serverID, conn, cfg); err == nil {
			srvSessCh <- s
		}
	}()

	clientTLS, _ := ClientTLSConfig(clientID, clientPeers, serverID.Fingerprint)
	rawConn, err := tls.Dial("tcp", ln.Addr().String(), clientTLS)
	if err != nil {
		t.Fatalf("tls.Dial: %v", err)
	}
	clientSess, err := NewClientSessionWithConfig(clientID, rawConn, cfg)
	if err != nil {
		t.Fatalf("NewClientSessionWithConfig: %v", err)
	}
	defer clientSess.Close()

	var serverSess *Session
	select {
	case serverSess = <-srvSessCh:
		defer serverSess.Close()
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for server session")
	}

	// Wait for healthy RTT warm-up first
	warmDeadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(warmDeadline) {
		if info := clientSess.PathInfo(); info.EWMARTT > 0 && info.Score > 50 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Simulate queued outbound payload with zero confirmed forward progress while keepalive runs
	clientSess.RecordDataProgress(65536, 0)
	var stalledInfo PathInfo
	stallDeadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(stallDeadline) {
		stalledInfo = clientSess.PathInfo()
		if stalledInfo.State == PathStateStalled {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if stalledInfo.State != PathStateStalled {
		t.Fatalf("expected session state STALLED despite live keepalive, got %s (reason=%q)",
			stalledInfo.State, stalledInfo.Reason)
	}
	if stalledInfo.Score > 5.0 {
		t.Fatalf("expected STALLED path score <= 5.0, got %.2f", stalledInfo.Score)
	}

	// Confirm forward progress -> STALLED clears immediately back to UP
	clientSess.RecordDataProgress(0, 65536)
	recDeadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(recDeadline) {
		if info := clientSess.PathInfo(); info.State == PathStateUp && info.Score > 50 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("expected session to recover to UP after progress resumed, got %+v", clientSess.PathInfo())
}

type oneWayDropConn struct {
	net.Conn
	dropWrites atomic.Bool
}

func (c *oneWayDropConn) Write(p []byte) (int, error) {
	if c.dropWrites.Load() {
		return len(p), nil
	}
	return c.Conn.Write(p)
}

func TestSessionOneWayOutboundAndAdaptiveTimers(t *testing.T) {
	serverDir, _ := os.MkdirTemp("", "raah-ow-srv-*")
	defer os.RemoveAll(serverDir)
	clientDir, _ := os.MkdirTemp("", "raah-ow-cli-*")
	defer os.RemoveAll(clientDir)

	serverID, _ := identity.GenerateIdentity("primary")
	clientID, _ := identity.GenerateIdentity("secondary")

	serverPeers, _ := peer.NewStore(serverDir)
	clientPeers, _ := peer.NewStore(clientDir)
	_ = serverPeers.AddOrUpdatePeer(&peer.Peer{
		NodeID: clientID.NodeID, Fingerprint: clientID.Fingerprint, Role: clientID.Role, Status: "paired",
	})
	_ = clientPeers.AddOrUpdatePeer(&peer.Peer{
		NodeID: serverID.NodeID, Fingerprint: serverID.Fingerprint, Role: serverID.Role, Status: "paired",
	})

	serverTLS, _ := ServerTLSConfig(serverID, serverPeers)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	defer ln.Close()

	cfg := Config{
		HandshakeTimeout:    3 * time.Second,
		HeartbeatInterval:   35 * time.Millisecond,
		DegradedAfter:       800 * time.Millisecond,
		DeadTimeout:         1800 * time.Millisecond,
		ControlWriteTimeout: 300 * time.Millisecond,
		AdaptiveTimers:      true,
		OneWayMisses:        3,
	}

	srvSessCh := make(chan *Session, 1)
	go func() {
		raw, err := ln.Accept()
		if err != nil {
			return
		}
		tc := tls.Server(raw, serverTLS)
		if err := tc.Handshake(); err != nil {
			_ = raw.Close()
			return
		}
		if s, err := NewServerSessionWithConfig(serverID, tc, cfg); err == nil {
			srvSessCh <- s
		}
	}()

	tcpConn, err := net.DialTimeout("tcp", ln.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatalf("net.DialTimeout: %v", err)
	}
	owConn := &oneWayDropConn{Conn: tcpConn}
	clientTLS, _ := ClientTLSConfig(clientID, clientPeers, serverID.Fingerprint)
	tcli := tls.Client(owConn, clientTLS)
	if err := tcli.Handshake(); err != nil {
		t.Fatalf("tls handshake: %v", err)
	}

	clientSess, err := NewClientSessionWithConfig(clientID, tcli, cfg)
	if err != nil {
		t.Fatalf("NewClientSessionWithConfig: %v", err)
	}
	defer clientSess.Close()

	var serverSess *Session
	select {
	case serverSess = <-srvSessCh:
		defer serverSess.Close()
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for server session")
	}

	// Ensure at least 2 bidirectional probe round trips succeed and adaptive timers populate
	warmDeadline := time.Now().Add(1500 * time.Millisecond)
	warmed := false
	for time.Now().Before(warmDeadline) {
		ci := clientSess.PathInfo()
		if ci.EWMARTT > 0 && ci.AdaptiveHeartbeat > 0 && ci.AdaptiveDeadAfter > 0 {
			warmed = true
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !warmed {
		t.Fatalf("expected adaptive timers and EWMA RTT after warm-up, got %+v", clientSess.PathInfo())
	}

	// Block only client -> server direction while server -> client keepalive probes continue arriving
	owConn.dropWrites.Store(true)

	owDeadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(owDeadline) {
		info := clientSess.PathInfo()
		if info.State == PathStateOneWay && info.OneWayDirection == "outbound" {
			if info.Score > 5.0 {
				t.Fatalf("expected ONE_WAY score <= 5.0, got %.2f", info.Score)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}

	t.Fatalf("expected Session to detect PathStateOneWay(outbound) while inbound probes kept arriving; got %+v", clientSess.PathInfo())
}

func TestAppBackpressureDoesNotKillHealthyTransportSession(t *testing.T) {
	serverDir, _ := os.MkdirTemp("", "raah-bp-srv-*")
	defer os.RemoveAll(serverDir)
	clientDir, _ := os.MkdirTemp("", "raah-bp-cli-*")
	defer os.RemoveAll(clientDir)

	serverID, _ := identity.GenerateIdentity("primary")
	clientID, _ := identity.GenerateIdentity("secondary")

	serverPeers, _ := peer.NewStore(serverDir)
	clientPeers, _ := peer.NewStore(clientDir)
	_ = serverPeers.AddOrUpdatePeer(&peer.Peer{
		NodeID: clientID.NodeID, Fingerprint: clientID.Fingerprint, Role: clientID.Role, Status: "paired",
	})
	_ = clientPeers.AddOrUpdatePeer(&peer.Peer{
		NodeID: serverID.NodeID, Fingerprint: serverID.Fingerprint, Role: serverID.Role, Status: "paired",
	})

	serverTLS, _ := ServerTLSConfig(serverID, serverPeers)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", serverTLS)
	if err != nil {
		t.Fatalf("tls.Listen failed: %v", err)
	}
	defer ln.Close()

	cfg := Config{
		HandshakeTimeout:    3 * time.Second,
		HeartbeatInterval:   30 * time.Millisecond,
		DegradedAfter:       400 * time.Millisecond,
		DeadTimeout:         220 * time.Millisecond,
		ControlWriteTimeout: 150 * time.Millisecond,
		StallTimeout:        80 * time.Millisecond,
		AdaptiveTimers:      false,
	}

	srvSessCh := make(chan *Session, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		if s, err := NewServerSessionWithConfig(serverID, conn, cfg); err == nil {
			srvSessCh <- s
		}
	}()

	clientTLS, _ := ClientTLSConfig(clientID, clientPeers, serverID.Fingerprint)
	rawConn, err := tls.Dial("tcp", ln.Addr().String(), clientTLS)
	if err != nil {
		t.Fatalf("tls.Dial: %v", err)
	}
	clientSess, err := NewClientSessionWithConfig(clientID, rawConn, cfg)
	if err != nil {
		t.Fatalf("NewClientSessionWithConfig: %v", err)
	}
	defer clientSess.Close()

	var serverSess *Session
	select {
	case serverSess = <-srvSessCh:
		defer serverSess.Close()
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for server session")
	}

	// Simulate pure app-layer backpressure while carrier keepalives + TCP socket remain healthy
	clientSess.RecordDataProgress(65536, 0)
	stallDeadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(stallDeadline) {
		if clientSess.PathInfo().State == PathStateStalled {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if clientSess.PathInfo().State != PathStateStalled {
		t.Fatalf("expected STALLED state, got %+v", clientSess.PathInfo())
	}

	// Sustain app-only STALLED well past DeadTimeout (220ms -> wait 650ms) and verify session stays alive!
	time.Sleep(650 * time.Millisecond)
	select {
	case <-clientSess.Done():
		t.Fatalf("healthy session killed prematurely on app-only backpressure: closeReason=%q", clientSess.PathInfo().CloseReason)
	default:
	}

	// Verify session recovers immediately back to UP once progress resumes
	clientSess.RecordDataProgress(0, 65536)
	recDeadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(recDeadline) {
		if clientSess.PathInfo().State == PathStateUp {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("expected recovery to UP, got %+v", clientSess.PathInfo())
}

func TestBoundedControlDecoderLimitAndStreaming(t *testing.T) {
	// 1. Multiple normal messages totaling > 2*MaxControlMessageBytes must all decode cleanly (per-message cap).
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	const count = 400
	for i := 1; i <= count; i++ {
		if err := enc.Encode(ControlMessage{
			Type: MsgTypePing,
			Ping: &PingPayload{
				Seq:       uint64(i),
				Timestamp: time.Now().UTC(),
			},
		}); err != nil {
			t.Fatalf("encode ping %d: %v", i, err)
		}
	}
	if buf.Len() <= MaxControlMessageBytes {
		// Pad with a larger valid payload if needed so total stream strictly exceeds MaxControlMessageBytes.
		buf.Reset()
		pad := strings.Repeat("p", 512)
		for i := 1; i <= count; i++ {
			_ = enc.Encode(ControlMessage{Type: MsgTypeError, ErrorMsg: pad})
		}
	}
	dec := newBoundedControlDecoder(&buf, MaxControlMessageBytes)
	for i := 1; i <= count; i++ {
		var msg ControlMessage
		if err := dec.Decode(&msg); err != nil {
			t.Fatalf("message %d failed unexpectedly: %v", i, err)
		}
	}

	// 2. Single oversized JSON message must fail closed with ErrControlMessageTooLarge.
	oversized := `{"type":"hello","error_msg":"` + strings.Repeat("A", MaxControlMessageBytes+1024) + `"}` + "\n"
	decBig := newBoundedControlDecoder(strings.NewReader(oversized), MaxControlMessageBytes)
	var bigMsg ControlMessage
	if err := decBig.Decode(&bigMsg); !errors.Is(err, ErrControlMessageTooLarge) {
		t.Fatalf("expected ErrControlMessageTooLarge for oversized JSON payload, got %v", err)
	}

	// 3. Whitespace flood must also fail closed with ErrControlMessageTooLarge.
	wsFlood := strings.Repeat(" ", MaxControlMessageBytes+1024) + `{"type":"ping"}`
	decWS := newBoundedControlDecoder(strings.NewReader(wsFlood), MaxControlMessageBytes)
	var wsMsg ControlMessage
	if err := decWS.Decode(&wsMsg); !errors.Is(err, ErrControlMessageTooLarge) {
		t.Fatalf("expected ErrControlMessageTooLarge for whitespace flood, got %v", err)
	}
}

func TestServerSessionRejectsOversizedControlHandshake(t *testing.T) {
	serverDir := t.TempDir()
	clientDir := t.TempDir()

	serverID, _ := identity.GenerateIdentity("primary")
	clientID, _ := identity.GenerateIdentity("secondary")
	serverPeers, _ := peer.NewStore(serverDir)
	clientPeers, _ := peer.NewStore(clientDir)
	_ = serverPeers.AddOrUpdatePeer(&peer.Peer{NodeID: clientID.NodeID, Fingerprint: clientID.Fingerprint, Role: clientID.Role, Status: "paired"})
	_ = clientPeers.AddOrUpdatePeer(&peer.Peer{NodeID: serverID.NodeID, Fingerprint: serverID.Fingerprint, Role: serverID.Role, Status: "paired"})

	srvTLS, err := ServerTLSConfig(serverID, serverPeers)
	if err != nil {
		t.Fatalf("ServerTLSConfig: %v", err)
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", srvTLS)
	if err != nil {
		t.Fatalf("tls.Listen: %v", err)
	}
	defer ln.Close()

	srvErrCh := make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			srvErrCh <- err
			return
		}
		cfg := DefaultConfig()
		cfg.HandshakeTimeout = 2 * time.Second
		_, err = NewServerSessionWithConfig(serverID, conn, cfg)
		srvErrCh <- err
	}()

	cliTLS, err := ClientTLSConfig(clientID, clientPeers, serverID.Fingerprint)
	if err != nil {
		t.Fatalf("ClientTLSConfig: %v", err)
	}
	rawConn, err := tls.Dial("tcp", ln.Addr().String(), cliTLS)
	if err != nil {
		t.Fatalf("tls.Dial: %v", err)
	}
	defer rawConn.Close()

	muxCfg := mux.DefaultConfig()
	muxCfg.Version = 2
	muxCfg.KeepAliveDisabled = true
	cliMux, err := mux.Client(rawConn, muxCfg)
	if err != nil {
		t.Fatalf("mux.Client: %v", err)
	}
	defer cliMux.Close()

	ctrl, err := cliMux.OpenStream()
	if err != nil {
		t.Fatalf("OpenStream: %v", err)
	}
	defer ctrl.Close()

	// Send an oversized hello payload exceeding MaxControlMessageBytes.
	oversized := `{"type":"hello","hello":{"version":1,"node_id":"` + strings.Repeat("X", MaxControlMessageBytes+4096) + `"}}` + "\n"
	_, _ = io.WriteString(ctrl, oversized)

	select {
	case err := <-srvErrCh:
		if !errors.Is(err, ErrControlMessageTooLarge) {
			t.Fatalf("expected server handshake to fail with ErrControlMessageTooLarge, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for server to reject oversized control handshake")
	}
}

package forwarder

import (
	"bytes"
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"raah-daro/internal/identity"
	"raah-daro/internal/peer"
	"raah-daro/internal/perf"
	"raah-daro/internal/session"
)

func setupPairedSessions(t *testing.T) (*session.Session, *session.Session, func()) {
	t.Helper()

	srvDir, _ := os.MkdirTemp("", "fwd-srv-*")
	cliDir, _ := os.MkdirTemp("", "fwd-cli-*")

	srvID, _ := identity.GenerateIdentity("primary")
	cliID, _ := identity.GenerateIdentity("secondary")

	srvPeers, _ := peer.NewStore(srvDir)
	cliPeers, _ := peer.NewStore(cliDir)

	_ = srvPeers.AddOrUpdatePeer(&peer.Peer{
		NodeID:      cliID.NodeID,
		Fingerprint: cliID.Fingerprint,
		Role:        cliID.Role,
		Status:      "paired",
	})
	_ = cliPeers.AddOrUpdatePeer(&peer.Peer{
		NodeID:      srvID.NodeID,
		Fingerprint: srvID.Fingerprint,
		Role:        srvID.Role,
		Status:      "paired",
	})

	srvTLS, err := session.ServerTLSConfig(srvID, srvPeers)
	if err != nil {
		t.Fatalf("ServerTLSConfig failed: %v", err)
	}

	ln, err := tls.Listen("tcp", "127.0.0.1:0", srvTLS)
	if err != nil {
		t.Fatalf("tls.Listen failed: %v", err)
	}

	srvSessCh := make(chan *session.Session, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		s, err := session.NewServerSession(srvID, conn)
		if err != nil {
			return
		}
		srvSessCh <- s
	}()

	cliTLS, err := session.ClientTLSConfig(cliID, cliPeers, srvID.Fingerprint)
	if err != nil {
		t.Fatalf("ClientTLSConfig failed: %v", err)
	}

	rawConn, err := tls.Dial("tcp", ln.Addr().String(), cliTLS)
	if err != nil {
		t.Fatalf("tls.Dial failed: %v", err)
	}

	cliSess, err := session.NewClientSession(cliID, rawConn)
	if err != nil {
		t.Fatalf("NewClientSession failed: %v", err)
	}

	srvSess := <-srvSessCh

	cleanup := func() {
		cliSess.Close()
		srvSess.Close()
		ln.Close()
		os.RemoveAll(srvDir)
		os.RemoveAll(cliDir)
	}

	return srvSess, cliSess, cleanup
}

func TestMapStorePersistence(t *testing.T) {
	dir, _ := os.MkdirTemp("", "fwd-mapstore-*")
	defer os.RemoveAll(dir)

	ms, err := NewMapStore(dir)
	if err != nil {
		t.Fatalf("NewMapStore failed: %v", err)
	}

	r1, err := ms.AddRule("0.0.0.0:8080", "127.0.0.1:80")
	if err != nil {
		t.Fatalf("AddRule failed: %v", err)
	}

	// Duplicate listen address must be rejected
	if _, err := ms.AddRule("0.0.0.0:8080", "127.0.0.1:81"); err == nil {
		t.Fatal("expected error for duplicate listen address")
	}

	// Reload from disk
	ms2, err := NewMapStore(dir)
	if err != nil {
		t.Fatalf("reload NewMapStore failed: %v", err)
	}

	rules := ms2.ListRules()
	if len(rules) != 1 || rules[0].ID != r1.ID {
		t.Fatalf("expected 1 persisted rule, got %d", len(rules))
	}

	if err := ms2.RemoveRule(r1.ID); err != nil {
		t.Fatalf("RemoveRule failed: %v", err)
	}
	if len(ms2.ListRules()) != 0 {
		t.Fatalf("expected 0 rules after removal")
	}
}

func TestEndToEndTCPForwarding(t *testing.T) {
	// 1. Start dummy backend echo server
	backendLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("backend listen failed: %v", err)
	}
	defer backendLn.Close()

	go func() {
		for {
			c, err := backendLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()

	// 2. Establish tunnel session
	srvSess, cliSess, cleanup := setupPairedSessions(t)
	defer cleanup()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// 3. Start egress handler on cliSess (Foreign node)
	go ServeEgress(ctx, cliSess, nil)

	// 4. Start ingress listener on srvSess (Iran node)
	rule := MappingRule{
		ID:         "test-echo",
		Protocol:   "tcp",
		ListenAddr: "127.0.0.1:0",
		TargetAddr: backendLn.Addr().String(),
		Enabled:    true,
	}

	ingress, err := StartIngress(ctx, srvSess, rule)
	if err != nil {
		t.Fatalf("StartIngress failed: %v", err)
	}
	defer ingress.Close()

	// 5. Connect user client to ingress port
	userConn, err := net.DialTimeout("tcp", ingress.Addr().String(), 3*time.Second)
	if err != nil {
		t.Fatalf("client dial failed: %v", err)
	}
	defer userConn.Close()

	payload := []byte("Real User Traffic Over Raah-Daro Tunnel!")
	if _, err := userConn.Write(payload); err != nil {
		t.Fatalf("client write failed: %v", err)
	}

	reply := make([]byte, len(payload))
	if _, err := io.ReadFull(userConn, reply); err != nil {
		t.Fatalf("client read failed: %v", err)
	}

	if string(reply) != string(payload) {
		t.Errorf("forwarded echo mismatch: got %q, want %q", string(reply), string(payload))
	}
}

func TestForwarderHalfClose(t *testing.T) {
	// Backend waits for client EOF (ReadAll), THEN writes response back and closes!
	// If Half-Close fails anywhere along the tunnel, this test will fail or hang.
	backendLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("backend listen failed: %v", err)
	}
	defer backendLn.Close()

	go func() {
		for {
			c, err := backendLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				req, err := io.ReadAll(conn)
				if err != nil {
					return
				}
				resp := append([]byte("ACK:"), req...)
				_, _ = conn.Write(resp)
				if tc, ok := conn.(*net.TCPConn); ok {
					_ = tc.CloseWrite()
				}
			}(c)
		}
	}()

	srvSess, cliSess, cleanup := setupPairedSessions(t)
	defer cleanup()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Test symmetric direction: Egress on Server, Ingress on Client
	go ServeEgress(ctx, srvSess, nil)

	rule := MappingRule{
		ID:         "test-halfclose",
		Protocol:   "tcp",
		ListenAddr: "127.0.0.1:0",
		TargetAddr: backendLn.Addr().String(),
		Enabled:    true,
	}

	ingress, err := StartIngress(ctx, cliSess, rule)
	if err != nil {
		t.Fatalf("StartIngress failed: %v", err)
	}
	defer ingress.Close()

	rawConn, err := net.DialTimeout("tcp", ingress.Addr().String(), 3*time.Second)
	if err != nil {
		t.Fatalf("client dial failed: %v", err)
	}
	tcpConn := rawConn.(*net.TCPConn)
	defer tcpConn.Close()

	// Client sends request and performs TCP Half-Close (sends FIN!)
	if _, err := tcpConn.Write([]byte("HALF_CLOSE_PAYLOAD")); err != nil {
		t.Fatalf("client write failed: %v", err)
	}
	if err := tcpConn.CloseWrite(); err != nil {
		t.Fatalf("client CloseWrite failed: %v", err)
	}

	// Client MUST still receive full response from backend despite having closed write side
	_ = tcpConn.SetReadDeadline(time.Now().Add(5 * time.Second))
	resp, err := io.ReadAll(tcpConn)
	if err != nil {
		t.Fatalf("client ReadAll failed: %v", err)
	}

	expected := "ACK:HALF_CLOSE_PAYLOAD"
	if string(resp) != expected {
		t.Errorf("half-close response mismatch: got %q, want %q", string(resp), expected)
	}
}

func TestForwarderTargetUnreachable(t *testing.T) {
	// Find a guaranteed closed port by listening and closing immediately
	tempLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to bind temp port: %v", err)
	}
	deadAddr := tempLn.Addr().String()
	tempLn.Close()

	srvSess, cliSess, cleanup := setupPairedSessions(t)
	defer cleanup()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go ServeEgress(ctx, cliSess, nil)

	rule := MappingRule{
		ID:         "test-dead",
		Protocol:   "tcp",
		ListenAddr: "127.0.0.1:0",
		TargetAddr: deadAddr,
		Enabled:    true,
	}

	ingress, err := StartIngress(ctx, srvSess, rule)
	if err != nil {
		t.Fatalf("StartIngress failed: %v", err)
	}
	defer ingress.Close()

	conn, err := net.DialTimeout("tcp", ingress.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatalf("client dial failed: %v", err)
	}
	defer conn.Close()

	// Should cleanly receive EOF when egress reports dead target
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 16)
	_, err = conn.Read(buf)
	if err == nil {
		t.Fatal("expected error/EOF when forwarding to dead target, got nil")
	}
}

func TestMapStoreBackupAndProtocolValidation(t *testing.T) {
	dir, err := os.MkdirTemp("", "fwd-bak-*")
	if err != nil {
		t.Fatalf("MkdirTemp failed: %v", err)
	}
	defer os.RemoveAll(dir)

	ms, err := NewMapStore(dir)
	if err != nil {
		t.Fatalf("NewMapStore failed: %v", err)
	}

	// Reject udp + proxy_protocol v2 and invalid IPv6 brackets
	if _, err := ms.AddRuleWithOptions(AddRuleOptions{
		Protocol:      ProtoUDP,
		ListenAddr:    "127.0.0.1:5353",
		TargetAddr:    "127.0.0.1:53",
		ProxyProtocol: ProxyProtocolV2,
	}); err == nil {
		t.Fatal("expected UDP + proxy_protocol v2 to be rejected")
	}
	if _, err := ms.AddRuleWithOptions(AddRuleOptions{
		Protocol:   ProtoTCP,
		ListenAddr: "2001:db8::1:8080",
		TargetAddr: "127.0.0.1:80",
	}); err == nil {
		t.Fatal("expected unbracketed IPv6 listen address to be rejected")
	}

	// Allow TCP + UDP on identical [::1]:8443 listen address, and TCP with PROXY v2
	rTCP, err := ms.AddRuleWithOptions(AddRuleOptions{
		Protocol:      ProtoTCP,
		ListenAddr:    "[::1]:8443",
		TargetAddr:    "[::1]:9443",
		ProxyProtocol: ProxyProtocolV2,
	})
	if err != nil {
		t.Fatalf("AddRuleWithOptions tcp failed: %v", err)
	}

	// Second rule triggers backup of previous mappings.json -> mappings.json.bak
	rUDP, err := ms.AddRuleWithOptions(AddRuleOptions{
		Protocol:   ProtoUDP,
		ListenAddr: "[::1]:8443",
		TargetAddr: "[::1]:9443",
	})
	if err != nil {
		t.Fatalf("AddRuleWithOptions udp on same IPv6 port failed: %v", err)
	}
	if rTCP.ID == rUDP.ID {
		t.Fatal("expected distinct rule IDs")
	}

	bakPath := filepath.Join(dir, MappingsBackupFileName)
	st, err := os.Stat(bakPath)
	if err != nil {
		t.Fatalf("expected backup file %s to exist: %v", bakPath, err)
	}
	if runtime.GOOS != "windows" && st.Mode().Perm() != 0600 {
		t.Fatalf("expected 0600 mode on %s, got %o", bakPath, st.Mode().Perm())
	}

	// Duplicate (udp, [::1]:8443) must be rejected
	if _, err := ms.AddRuleWithOptions(AddRuleOptions{
		Protocol:   ProtoUDP,
		ListenAddr: "[::1]:8443",
		TargetAddr: "127.0.0.1:53",
	}); err == nil {
		t.Fatal("expected duplicate udp listen_addr to be rejected")
	}
}

func TestEndToEndTCPProxyProtocolV2(t *testing.T) {
	runCase := func(t *testing.T, network, listenAddr, targetAddr string) {
		t.Helper()
		backendLn, err := net.Listen(network, targetAddr)
		if err != nil {
			if network == "tcp6" {
				t.Skip("IPv6 loopback [::1] unavailable on this host")
			}
			t.Fatalf("backend listen %s failed: %v", targetAddr, err)
		}
		defer backendLn.Close()

		parsedCh := make(chan ParsedProxyV2, 1)
		errCh := make(chan error, 1)
		go func() {
			c, aerr := backendLn.Accept()
			if aerr != nil {
				return
			}
			defer c.Close()
			parsed, perr := ReadProxyV2Header(c)
			if perr != nil {
				errCh <- perr
				return
			}
			parsedCh <- parsed
			_, _ = io.Copy(c, c)
		}()

		srvSess, cliSess, cleanup := setupPairedSessions(t)
		defer cleanup()

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go ServeEgress(ctx, cliSess, nil)

		rule := MappingRule{
			ID:            "test-ppv2-" + network,
			Protocol:      ProtoTCP,
			ListenAddr:    listenAddr,
			TargetAddr:    backendLn.Addr().String(),
			ProxyProtocol: ProxyProtocolV2,
			Enabled:       true,
		}
		ingress, err := StartIngress(ctx, srvSess, rule)
		if err != nil {
			t.Fatalf("StartIngress failed: %v", err)
		}
		defer ingress.Close()

		conn, err := net.DialTimeout(network, ingress.Addr().String(), 3*time.Second)
		if err != nil {
			t.Fatalf("client dial failed: %v", err)
		}
		defer conn.Close()

		payload := []byte("PROXY_V2_STREAM_PAYLOAD")
		if _, err := conn.Write(payload); err != nil {
			t.Fatalf("client write failed: %v", err)
		}
		echoed := make([]byte, len(payload))
		if _, err := io.ReadFull(conn, echoed); err != nil {
			t.Fatalf("client read failed: %v", err)
		}
		if !bytes.Equal(echoed, payload) {
			t.Fatalf("echo mismatch: got %q want %q", string(echoed), string(payload))
		}

		select {
		case herr := <-errCh:
			t.Fatalf("backend ReadProxyV2Header failed: %v", herr)
		case parsed := <-parsedCh:
			wantSrc := netip.MustParseAddrPort(conn.LocalAddr().String())
			wantSrc = netip.AddrPortFrom(wantSrc.Addr().WithZone("").Unmap(), wantSrc.Port())
			if parsed.IsLocal || parsed.Src != wantSrc {
				t.Fatalf("PROXY v2 client identity mismatch: got %+v, want src=%v", parsed, wantSrc)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for PROXY v2 parsed header")
		}
	}

	t.Run("IPv4", func(t *testing.T) {
		runCase(t, "tcp4", "127.0.0.1:0", "127.0.0.1:0")
	})
	t.Run("IPv6", func(t *testing.T) {
		runCase(t, "tcp6", "[::1]:0", "[::1]:0")
	})
}

func TestMapStoreAddRulesBatchBackupAndRollback(t *testing.T) {
	dir, _ := os.MkdirTemp("", "fwd-batch-*")
	defer os.RemoveAll(dir)

	ms, err := NewMapStore(dir)
	if err != nil {
		t.Fatalf("NewMapStore: %v", err)
	}

	orig, err := ms.AddRuleWithOptions(AddRuleOptions{
		Protocol:      ProtoTCP,
		ListenAddr:    "0.0.0.0:1001",
		TargetAddr:    "127.0.0.1:1001",
		ProxyProtocol: ProxyProtocolV2,
	})
	if err != nil {
		t.Fatalf("seed AddRuleWithOptions: %v", err)
	}
	origBytes, err := os.ReadFile(filepath.Join(dir, MappingsFileName))
	if err != nil {
		t.Fatalf("read seed mappings.json: %v", err)
	}

	// Batch containing a conflict on item #2 must leave state and file untouched
	if _, err := ms.AddRulesBatch([]AddRuleOptions{
		{Protocol: ProtoTCP, ListenAddr: "0.0.0.0:1002", TargetAddr: "127.0.0.1:1002"},
		{Protocol: ProtoTCP, ListenAddr: "0.0.0.0:1001", TargetAddr: "127.0.0.1:9999"},
	}); err == nil {
		t.Fatal("expected collision error for conflicting batch")
	}
	if len(ms.ListRules()) != 1 {
		t.Fatalf("expected rollback to 1 rule, got %d", len(ms.ListRules()))
	}

	// Valid multi-rule batch must save once, preserving exact pre-batch contents in mappings.json.bak
	added, err := ms.AddRulesBatch([]AddRuleOptions{
		{Protocol: ProtoTCP, ListenAddr: "0.0.0.0:2001", TargetAddr: "127.0.0.1:2001", ProxyProtocol: ProxyProtocolV2},
		{Protocol: ProtoUDP, ListenAddr: "0.0.0.0:2001", TargetAddr: "127.0.0.1:2001"},
		{Protocol: ProtoTCP, ListenAddr: "[::]:2002", TargetAddr: "[::1]:2002"},
	})
	if err != nil {
		t.Fatalf("valid AddRulesBatch: %v", err)
	}
	if len(added) != 3 || len(ms.ListRules()) != 4 {
		t.Fatalf("expected 3 added / 4 total rules, got %d / %d", len(added), len(ms.ListRules()))
	}

	bakBytes, err := os.ReadFile(filepath.Join(dir, MappingsBackupFileName))
	if err != nil {
		t.Fatalf("read mappings.json.bak: %v", err)
	}
	if !bytes.Equal(origBytes, bakBytes) || !bytes.Contains(bakBytes, []byte(orig.ID)) {
		t.Fatalf("mappings.json.bak did not preserve exact pre-batch state")
	}
	if runtime.GOOS != "windows" {
		if st, err := os.Stat(filepath.Join(dir, MappingsBackupFileName)); err != nil || st.Mode().Perm() != 0600 {
			t.Fatalf("expected 0600 mappings.json.bak, got perm=%v err=%v", st.Mode().Perm(), err)
		}
	}
}

func TestRelayPeerAbortUnblocksBlockedEgressAndClearsInFlight(t *testing.T) {
	backendLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("backend listen: %v", err)
	}
	defer backendLn.Close()

	egressConnClosed := make(chan struct{}, 1)
	go func() {
		for {
			c, err := backendLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				defer func() {
					select {
					case egressConnClosed <- struct{}{}:
					default:
					}
				}()
				// Continuously stream data (> MaxStreamBuffer) until peer closes/aborts
				chunk := bytes.Repeat([]byte("D"), 64*1024)
				for i := 0; i < 64; i++ {
					if _, werr := conn.Write(chunk); werr != nil {
						return
					}
				}
			}(c)
		}
	}()

	srvDir, _ := os.MkdirTemp("", "fwd-abort-srv-*")
	defer os.RemoveAll(srvDir)
	cliDir, _ := os.MkdirTemp("", "fwd-abort-cli-*")
	defer os.RemoveAll(cliDir)

	srvID, _ := identity.GenerateIdentity("primary")
	cliID, _ := identity.GenerateIdentity("secondary")
	srvPeers, _ := peer.NewStore(srvDir)
	cliPeers, _ := peer.NewStore(cliDir)
	_ = srvPeers.AddOrUpdatePeer(&peer.Peer{NodeID: cliID.NodeID, Fingerprint: cliID.Fingerprint, Role: cliID.Role, Status: "paired"})
	_ = cliPeers.AddOrUpdatePeer(&peer.Peer{NodeID: srvID.NodeID, Fingerprint: srvID.Fingerprint, Role: srvID.Role, Status: "paired"})

	srvTLS, _ := session.ServerTLSConfig(srvID, srvPeers)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", srvTLS)
	if err != nil {
		t.Fatalf("tls.Listen: %v", err)
	}
	defer ln.Close()

	cfg := session.Config{
		HandshakeTimeout:  3 * time.Second,
		HeartbeatInterval: 40 * time.Millisecond,
		DegradedAfter:     400 * time.Millisecond,
		DeadTimeout:       1200 * time.Millisecond,
		StallTimeout:      180 * time.Millisecond,
		AdaptiveTimers:    false,
	}

	srvSessCh := make(chan *session.Session, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		if s, err := session.NewServerSessionWithConfig(srvID, c, cfg); err == nil {
			srvSessCh <- s
		}
	}()

	cliTLS, _ := session.ClientTLSConfig(cliID, cliPeers, srvID.Fingerprint)
	rawConn, err := tls.Dial("tcp", ln.Addr().String(), cliTLS)
	if err != nil {
		t.Fatalf("tls.Dial: %v", err)
	}
	cliSess, err := session.NewClientSessionWithConfig(cliID, rawConn, cfg)
	if err != nil {
		t.Fatalf("NewClientSessionWithConfig: %v", err)
	}
	defer cliSess.Close()
	srvSess := <-srvSessCh
	defer srvSess.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go ServeEgress(ctx, cliSess, nil)

	ingress, err := StartIngress(ctx, srvSess, MappingRule{
		ID:         "test-abort-download",
		Protocol:   ProtoTCP,
		ListenAddr: "127.0.0.1:0",
		TargetAddr: backendLn.Addr().String(),
		Enabled:    true,
	})
	if err != nil {
		t.Fatalf("StartIngress: %v", err)
	}
	defer ingress.Close()

	for _, tc := range []struct {
		name   string
		linger bool
	}{
		{name: "RST_Linger0", linger: true},
		{name: "CleanClose_NoLinger", linger: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clientConn, err := net.DialTimeout("tcp", ingress.Addr().String(), 2*time.Second)
			if err != nil {
				t.Fatalf("client dial: %v", err)
			}
			// Read only 16 KiB of the multi-MB download, then close client socket mid-stream
			buf := make([]byte, 16*1024)
			if _, err := io.ReadFull(clientConn, buf); err != nil {
				_ = clientConn.Close()
				t.Fatalf("ReadFull: %v", err)
			}
			if tc.linger {
				if tcpC, ok := clientConn.(*net.TCPConn); ok {
					_ = tcpC.SetLinger(0)
				}
			}
			_ = clientConn.Close()

			// Egress backend writer MUST terminate rapidly (via cmdRFIN) rather than blocking in stream.Write
			select {
			case <-egressConnClosed:
			case <-time.After(1500 * time.Millisecond):
				t.Fatal("egress writer stayed blocked after client closed mid-download")
			}

			// Keepalive continues well past StallTimeout+DeadTimeout; egress session MUST stay UP (not STALLED or DOWN)
			time.Sleep(600 * time.Millisecond)
			if st := cliSess.PathInfo().State; st != session.PathStateUp {
				t.Fatalf("expected egress session to remain UP after %s, got %s (reason=%q close=%q)",
					tc.name, st, cliSess.PathInfo().Reason, cliSess.PathInfo().CloseReason)
			}
		})
	}
}

func BenchmarkRelayProfiles(b *testing.B) {
	profiles := []perf.Profile{
		perf.ProfileLowLatency,
		perf.ProfileBalanced,
		perf.ProfileHighThroughput,
	}
	payload := bytes.Repeat([]byte("R"), 64*1024)

	for _, prof := range profiles {
		b.Run(string(prof), func(b *testing.B) {
			b.SetBytes(int64(len(payload)))
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				a1, a2 := net.Pipe()
				b1, b2 := net.Pipe()
				done := make(chan struct{})
				go func() {
					RelayWithProfile(a2, b1, prof)
					close(done)
				}()
				go func() {
					_, _ = a1.Write(payload)
					_ = a1.Close()
				}()
				_, _ = io.Copy(io.Discard, b2)
				_ = b2.Close()
				<-done
			}
		})
	}
}

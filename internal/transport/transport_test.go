package transport

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"raah-daro/internal/health"
	"raah-daro/internal/identity"
	"raah-daro/internal/peer"
	"raah-daro/internal/session"
	"raah-daro/internal/stealth"
)

func setupPairedNodes(t *testing.T) (idA, idB *identity.Identity, psA, psB *peer.Store) {
	t.Helper()
	var err error
	idA, err = identity.GenerateIdentity("primary")
	if err != nil {
		t.Fatalf("GenerateIdentity A: %v", err)
	}
	idB, err = identity.GenerateIdentity("secondary")
	if err != nil {
		t.Fatalf("GenerateIdentity B: %v", err)
	}

	psA, err = peer.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore A: %v", err)
	}
	psB, err = peer.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore B: %v", err)
	}

	if err := psA.AddOrUpdatePeer(&peer.Peer{
		NodeID:      idB.NodeID,
		Fingerprint: idB.Fingerprint,
		Role:        idB.Role,
		Status:      "paired",
	}); err != nil {
		t.Fatalf("AddOrUpdatePeer B on A: %v", err)
	}
	if err := psB.AddOrUpdatePeer(&peer.Peer{
		NodeID:      idA.NodeID,
		Fingerprint: idA.Fingerprint,
		Role:        idA.Role,
		Status:      "paired",
	}); err != nil {
		t.Fatalf("AddOrUpdatePeer A on B: %v", err)
	}
	return idA, idB, psA, psB
}

func TestParseEndpoint(t *testing.T) {
	cases := []struct {
		in      string
		carrier string
		addr    string
		path    string
		wantErr bool
	}{
		{"10.200.1.1:9091", CarrierTCPTLS, "10.200.1.1:9091", "", false},
		{"tcp-tls://10.200.1.1:9091", CarrierTCPTLS, "10.200.1.1:9091", "", false},
		{"tls://127.0.0.1:443", CarrierTCPTLS, "127.0.0.1:443", "", false},
		{"wss://10.200.2.1:9443", CarrierWSS, "10.200.2.1:9443", "/ws", false},
		{"wss-tls://[::1]:8443/tunnel", CarrierWSS, "[::1]:8443", "/tunnel", false},
		{"", "", "", "", true},
		{"10.200.1.1", "", "", "", true},
		{"quic://10.200.1.1:9443", CarrierQUIC, "10.200.1.1:9443", "", false},
		{"h2://10.200.1.1:443", CarrierH2, "10.200.1.1:443", "/rd-h2", false},
		{"h2-tls://[::1]:8443/api/v2", CarrierH2, "[::1]:8443", "/api/v2", false},
		{"udp-obfs://10.200.1.1:9555", CarrierUDPObfs, "10.200.1.1:9555", "", false},
		{"kcp://10.200.1.1:9443", "", "", "", true},
		{"wss://missingport/ws", "", "", "", true},
	}

	for _, tc := range cases {
		ep, err := ParseEndpoint(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("ParseEndpoint(%q) expected error, got %+v", tc.in, ep)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseEndpoint(%q) unexpected error: %v", tc.in, err)
			continue
		}
		if ep.Carrier != tc.carrier || ep.Addr != tc.addr || ep.Path != tc.path {
			t.Errorf("ParseEndpoint(%q) = %+v, want carrier=%s addr=%s path=%s",
				tc.in, ep, tc.carrier, tc.addr, tc.path)
		}
	}
}

func TestRegistryOwnerEligibilityIsolation(t *testing.T) {
	reg := NewRegistry()

	if !reg.IsEligibleForTraffic(CarrierTCPTLS) {
		t.Fatal("expected core tcp-tls carrier to default eligible for real traffic")
	}
	if reg.IsEligibleForTraffic(CarrierWSS) {
		t.Fatal("expected non-core wss-tls carrier to default INELIGIBLE for real traffic")
	}
	if reg.IsEligibleForTraffic(CarrierQUIC) {
		t.Fatal("expected non-core quic carrier to default INELIGIBLE for real traffic")
	}

	// Simulate runtime telemetry reporting wss-tls is reachable / active:
	// MUST NEVER auto-enable or mutate owner Eligibility!
	now := time.Now().UTC()
	reg.RecordDialSuccess(CarrierWSS, now)
	reg.RecordActivePaths(CarrierWSS, 2)

	entry, ok := reg.Get(CarrierWSS)
	if !ok {
		t.Fatal("missing wss-tls in registry")
	}
	if !entry.Availability.Available || entry.Availability.ActivePaths != 2 {
		t.Fatalf("expected runtime availability recorded cleanly, got %+v", entry.Availability)
	}
	if reg.IsEligibleForTraffic(CarrierWSS) {
		t.Fatal("runtime availability update violated owner Eligibility isolation by enabling wss-tls!")
	}

	// Only explicit owner mutation grants eligibility
	if err := reg.SetOwnerEnabled(CarrierWSS, true); err != nil {
		t.Fatalf("SetOwnerEnabled: %v", err)
	}
	if err := reg.SetOwnerEligibility(CarrierWSS, EligibleScopes{
		HealthCheck: true,
		RealTraffic: true,
	}); err != nil {
		t.Fatalf("SetOwnerEligibility: %v", err)
	}
	if !reg.IsEligibleForTraffic(CarrierWSS) {
		t.Fatal("expected wss-tls eligible for traffic after explicit owner action")
	}
	if reg.IsEligibleForLoadBalancing(CarrierWSS) {
		t.Fatal("expected wss-tls LoadBalancing=false until explicitly enabled by owner")
	}

	reg.RecordDialFailure(CarrierWSS, context.DeadlineExceeded, now.Add(time.Second))
	entry, _ = reg.Get(CarrierWSS)
	if entry.Availability.ConsecutiveFailures != 1 {
		t.Fatalf("expected failure counter increment, got %+v", entry.Availability)
	}
	if !reg.IsEligibleForTraffic(CarrierWSS) {
		t.Fatal("dial failure should update Availability only, not mutate owner Eligibility")
	}
}

func TestTCPTLSCarrierSessionRoundtrip(t *testing.T) {
	idA, idB, psA, psB := setupPairedNodes(t)
	srvCarrier, err := NewTCPTLSCarrier(idA, psA, 3*time.Second)
	if err != nil {
		t.Fatalf("NewTCPTLSCarrier A: %v", err)
	}
	cliCarrier, err := NewTCPTLSCarrier(idB, psB, 3*time.Second)
	if err != nil {
		t.Fatalf("NewTCPTLSCarrier B: %v", err)
	}

	ln, err := srvCarrier.Listen("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer ln.Close()

	srvCh := make(chan *session.Session, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		cfg := session.DefaultConfig()
		cfg.Carrier = CarrierTCPTLS
		s, err := session.NewServerSessionWithConfig(idA, conn, cfg)
		if err != nil {
			_ = conn.Close()
			return
		}
		srvCh <- s
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cConn, err := cliCarrier.Dial(ctx, ln.Addr().String())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	cliSess, err := session.NewClientSessionWithConfig(idB, cConn, session.DefaultConfig())
	if err != nil {
		t.Fatalf("NewClientSessionWithConfig: %v", err)
	}
	defer cliSess.Close()

	srvSess := <-srvCh
	defer srvSess.Close()

	if !strings.HasPrefix(cliSess.PathInfo().PathID, "tcp-tls:") {
		t.Fatalf("unexpected tcp-tls PathID: %s", cliSess.PathInfo().PathID)
	}
	if srvSess.PathInfo().Carrier != CarrierTCPTLS {
		t.Fatalf("unexpected carrier: %s", srvSess.PathInfo().Carrier)
	}
}

func TestWSSCarrierSessionSmuxAndHalfClose(t *testing.T) {
	idA, idB, psA, psB := setupPairedNodes(t)
	srvCarrier, err := NewWSSCarrier(idA, psA, 3*time.Second, 3*time.Second)
	if err != nil {
		t.Fatalf("NewWSSCarrier A: %v", err)
	}
	cliCarrier, err := NewWSSCarrier(idB, psB, 3*time.Second, 3*time.Second)
	if err != nil {
		t.Fatalf("NewWSSCarrier B: %v", err)
	}

	ln, err := srvCarrier.Listen("127.0.0.1:0/customws")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer ln.Close()

	srvSessCh := make(chan *session.Session, 1)
	srvErrCh := make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			srvErrCh <- err
			return
		}
		if hs, ok := conn.(interface{ HandshakeContext(context.Context) error }); ok {
			hsCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			err := hs.HandshakeContext(hsCtx)
			cancel()
			if err != nil {
				_ = conn.Close()
				srvErrCh <- err
				return
			}
		}
		cfg := session.DefaultConfig()
		cfg.Carrier = CarrierWSS
		s, err := session.NewServerSessionWithConfig(idA, conn, cfg)
		if err != nil {
			_ = conn.Close()
			srvErrCh <- err
			return
		}
		srvSessCh <- s
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	dialTarget := ln.Addr().String() + "/customws"
	cConn, err := cliCarrier.Dial(ctx, dialTarget)
	if err != nil {
		t.Fatalf("Dial wss-tls: %v", err)
	}

	// On Linux, ReadTCPInfo MUST unwrap *wsConn -> *tls.Conn -> *net.TCPConn
	if runtime.GOOS == "linux" {
		tcpSnap, terr := health.ReadTCPInfo(cConn)
		if terr != nil {
			t.Fatalf("ReadTCPInfo(wsConn) error: %v", terr)
		}
		if !tcpSnap.Available || tcpSnap.RTT <= 0 {
			t.Fatalf("expected valid kernel TCP_INFO through wsConn, got %+v", tcpSnap)
		}
	}

	cliCfg := session.DefaultConfig()
	cliCfg.Carrier = CarrierWSS
	cliSess, err := session.NewClientSessionWithConfig(idB, cConn, cliCfg)
	if err != nil {
		t.Fatalf("NewClientSessionWithConfig(wss-tls): %v", err)
	}
	defer cliSess.Close()

	var srvSess *session.Session
	select {
	case srvSess = <-srvSessCh:
	case serr := <-srvErrCh:
		t.Fatalf("server wss session error: %v", serr)
	case <-time.After(4 * time.Second):
		t.Fatal("timed out waiting for server wss session")
	}
	defer srvSess.Close()

	if cliSess.PathInfo().Carrier != CarrierWSS || srvSess.PathInfo().Carrier != CarrierWSS {
		t.Fatalf("expected wss-tls carrier on both sides, got cli=%s srv=%s",
			cliSess.PathInfo().Carrier, srvSess.PathInfo().Carrier)
	}
	if !strings.HasPrefix(cliSess.PathInfo().PathID, "wss-tls:") || !strings.HasPrefix(srvSess.PathInfo().PathID, "wss-tls:") {
		t.Fatalf("expected wss-tls: prefix in PathID, got cli=%s srv=%s",
			cliSess.PathInfo().PathID, srvSess.PathInfo().PathID)
	}

	// Verify multiplexed bidirectional data streams + TCP half-close over WSS + >64 KiB payload
	payload := bytes.Repeat([]byte("RAAH-DARO-WSS-STREAM-CHECK-"), 4000) // ~108 KiB (>64 KiB chunking boundary)
	const streams = 4
	var wg sync.WaitGroup
	wg.Add(streams)
	go func() {
		for i := 0; i < streams; i++ {
			st, aerr := srvSess.AcceptDataStream()
			if aerr != nil {
				return
			}
			go func(s net.Conn) {
				defer s.Close()
				req, _ := io.ReadAll(s)
				_, _ = s.Write(req)
				if cw, ok := s.(interface{ CloseWrite() error }); ok {
					_ = cw.CloseWrite()
				}
			}(st)
		}
	}()

	for i := 0; i < streams; i++ {
		go func(idx int) {
			defer wg.Done()
			st, oerr := cliSess.OpenDataStream()
			if oerr != nil {
				t.Errorf("stream %d OpenDataStream: %v", idx, oerr)
				return
			}
			defer st.Close()
			if _, werr := st.Write(payload); werr != nil {
				t.Errorf("stream %d Write: %v", idx, werr)
				return
			}
			if cw, ok := st.(interface{ CloseWrite() error }); ok {
				_ = cw.CloseWrite()
			}
			got, rerr := io.ReadAll(st)
			if rerr != nil {
				t.Errorf("stream %d ReadAll: %v", idx, rerr)
				return
			}
			if !bytes.Equal(got, payload) {
				t.Errorf("stream %d payload mismatch: got %d bytes want %d", idx, len(got), len(payload))
			}
		}(i)
	}
	wg.Wait()
}

func TestWSSCarrierSecurityRejections(t *testing.T) {
	idA, idB, psA, psB := setupPairedNodes(t)
	idRogue, err := identity.GenerateIdentity("secondary")
	if err != nil {
		t.Fatalf("GenerateIdentity rogue: %v", err)
	}

	srvCarrier, _ := NewWSSCarrier(idA, psA, 2*time.Second, 2*time.Second)
	cliCarrier, _ := NewWSSCarrier(idB, psB, 2*time.Second, 2*time.Second)
	rogueCarrier, _ := NewWSSCarrier(idRogue, psB, 2*time.Second, 2*time.Second)

	ln, err := srvCarrier.Listen("127.0.0.1:0/secretws")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer ln.Close()

	go func() {
		for {
			c, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				buf := make([]byte, 64)
				_, _ = conn.Read(buf)
			}(c)
		}
	}()

	// 1. Rogue/unpaired identity must be rejected cleanly by pinned mTLS
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, derr := rogueCarrier.Dial(ctx, ln.Addr().String()+"/secretws"); derr == nil {
		t.Fatal("expected rogue identity to be rejected on wss-tls dial")
	}

	// 2. Paired identity dialing wrong WebSocket HTTP path must be rejected (HTTP 404)
	if _, derr := cliCarrier.Dial(ctx, ln.Addr().String()+"/wrongpath"); derr == nil {
		t.Fatal("expected mismatched HTTP WebSocket path to fail upgrade")
	}
}

func TestWSSFramingFragmentationControlAndInvalidFrames(t *testing.T) {
	// Direct RFC 6455 test over net.Pipe + raw TLS-free pair via custom conn wrapper?
	// Use real loopback TLS pair so *wsConn tests real network I/O + leftover preservation.
	idA, idB, psA, psB := setupPairedNodes(t)
	srvTLS, err := session.ServerTLSConfigWithALPN(idA, psA, wssALPNs)
	if err != nil {
		t.Fatalf("ServerTLSConfigWithALPN: %v", err)
	}
	cliTLS, err := session.ClientTLSConfigWithALPN(idB, psB, "", wssALPNs)
	if err != nil {
		t.Fatalf("ClientTLSConfigWithALPN: %v", err)
	}

	ln, err := tls.Listen("tcp", "127.0.0.1:0", srvTLS)
	if err != nil {
		t.Fatalf("tls.Listen: %v", err)
	}
	defer ln.Close()

	srvConnCh := make(chan *wsConn, 1)
	go func() {
		c, aerr := ln.Accept()
		if aerr != nil {
			return
		}
		wc := newWSConn(c.(*tls.Conn), false, "", "/ws", 2*time.Second)
		if herr := wc.HandshakeContext(context.Background()); herr != nil {
			_ = wc.Close()
			return
		}
		srvConnCh <- wc
	}()

	rawCli, err := tls.Dial("tcp", ln.Addr().String(), cliTLS)
	if err != nil {
		t.Fatalf("tls.Dial: %v", err)
	}
	cliWC := newWSConn(rawCli, true, ln.Addr().String(), "/ws", 2*time.Second)
	if err := cliWC.HandshakeContext(context.Background()); err != nil {
		t.Fatalf("cli HandshakeContext: %v", err)
	}
	defer cliWC.Close()
	srvWC := <-srvConnCh
	defer srvWC.Close()

	// Send fragmented client binary message + interleaved Ping frame directly over cliWC.tlsConn
	go func() {
		// Fragment 1: FIN=0, opBinary ("PART1-") masked
		_ = writeManualMaskedFrame(cliWC.tlsConn, 0x02, []byte("PART1-"))
		// Interleaved Control Ping: FIN=1, opPing ("ping1") masked
		_ = writeManualMaskedFrame(cliWC.tlsConn, 0x89, []byte("ping1"))
		// Fragment 2: FIN=1, opCont ("PART2") masked
		_ = writeManualMaskedFrame(cliWC.tlsConn, 0x80, []byte("PART2"))
		// Close frame: FIN=1, opClose masked
		_ = writeManualMaskedFrame(cliWC.tlsConn, 0x88, nil)
	}()

	got, err := io.ReadAll(srvWC)
	if err != nil {
		t.Fatalf("srvWC.ReadAll failed: %v", err)
	}
	if string(got) != "PART1-PART2" {
		t.Fatalf("fragmented + interleaved Ping assembly mismatch: got %q", string(got))
	}

	// Verify server auto-replied with an unmasked Pong frame containing "ping1"
	var pongHdr [2]byte
	if _, err := io.ReadFull(cliWC.tlsConn, pongHdr[:]); err != nil {
		t.Fatalf("reading server Pong: %v", err)
	}
	if pongHdr[0] != 0x8A || (pongHdr[1]&0x80) != 0 || pongHdr[1] != 5 {
		t.Fatalf("unexpected auto-Pong header: %#v", pongHdr)
	}
	var pongBody [5]byte
	if _, err := io.ReadFull(cliWC.tlsConn, pongBody[:]); err != nil {
		t.Fatalf("reading Pong payload: %v", err)
	}
	if string(pongBody[:]) != "ping1" {
		t.Fatalf("unexpected auto-Pong body: %q", string(pongBody[:]))
	}
}

func TestWSSRejectsUnmaskedClientAndOversizedFrame(t *testing.T) {
	idA, idB, psA, psB := setupPairedNodes(t)
	srvCarrier, _ := NewWSSCarrier(idA, psA, 2*time.Second, 2*time.Second)
	cliTLS, _ := session.ClientTLSConfigWithALPN(idB, psB, "", wssALPNs)

	ln, err := srvCarrier.Listen("127.0.0.1:0/ws")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer ln.Close()

	errCh := make(chan error, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			errCh <- err
			return
		}
		defer c.Close()
		buf := make([]byte, 32)
		_, rerr := c.Read(buf)
		errCh <- rerr
	}()

	rawCli, err := tls.Dial("tcp", ln.Addr().String(), cliTLS)
	if err != nil {
		t.Fatalf("tls.Dial: %v", err)
	}
	wc := newWSConn(rawCli, true, ln.Addr().String(), "/ws", 2*time.Second)
	if err := wc.HandshakeContext(context.Background()); err != nil {
		t.Fatalf("HandshakeContext: %v", err)
	}
	defer wc.Close()

	// Send an illegal UNMASKED frame from client to server
	_, _ = wc.tlsConn.Write([]byte{0x82, 0x03, 'a', 'b', 'c'})
	if rerr := <-errCh; rerr == nil || !strings.Contains(rerr.Error(), "masked") {
		t.Fatalf("expected server to reject unmasked client frame, got %v", rerr)
	}

	// Test oversized length rejection on a second connection
	go func() {
		c, err := ln.Accept()
		if err != nil {
			errCh <- err
			return
		}
		defer c.Close()
		buf := make([]byte, 32)
		_, rerr := c.Read(buf)
		errCh <- rerr
	}()

	rawCli2, err := tls.Dial("tcp", ln.Addr().String(), cliTLS)
	if err != nil {
		t.Fatalf("tls.Dial 2: %v", err)
	}
	wc2 := newWSConn(rawCli2, true, ln.Addr().String(), "/ws", 2*time.Second)
	if err := wc2.HandshakeContext(context.Background()); err != nil {
		t.Fatalf("HandshakeContext 2: %v", err)
	}
	defer wc2.Close()

	// 64-bit length header declaring 16 MiB (> 4 MiB cap)
	var badHdr [14]byte
	badHdr[0] = 0x82
	badHdr[1] = 0x80 | 127
	binary.BigEndian.PutUint64(badHdr[2:10], 16*1024*1024)
	_, _ = wc2.tlsConn.Write(badHdr[:])
	if rerr := <-errCh; rerr == nil || !strings.Contains(rerr.Error(), "exceeds cap") {
		t.Fatalf("expected server to reject oversized frame, got %v", rerr)
	}
}

func writeManualMaskedFrame(w io.Writer, firstByte byte, payload []byte) error {
	hdr := []byte{firstByte, 0x80 | byte(len(payload)), 0x12, 0x34, 0x56, 0x78}
	buf := append(hdr, payload...)
	for i := range payload {
		buf[6+i] ^= hdr[2+(i&3)]
	}
	return writeAll(w, buf)
}

func TestIPv6EndpointsAndCarriers(t *testing.T) {
	ep1, err := ParseEndpoint("[2001:db8::1]:9091")
	if err != nil || ep1.Carrier != CarrierTCPTLS || ep1.TargetAddr() != "[2001:db8::1]:9091" {
		t.Fatalf("ParseEndpoint plain IPv6 failed: ep=%+v err=%v", ep1, err)
	}
	ep2, err := ParseEndpoint("wss://[fd00:200::1]:9443/customws")
	if err != nil || ep2.Carrier != CarrierWSS || ep2.TargetAddr() != "[fd00:200::1]:9443/customws" {
		t.Fatalf("ParseEndpoint wss IPv6 failed: ep=%+v err=%v", ep2, err)
	}
	if _, err := ParseEndpoint("2001:db8::1:9091"); err == nil {
		t.Fatal("expected unbracketed IPv6 literal to fail ParseEndpoint")
	}

	probe, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skip("IPv6 loopback [::1] unavailable on this host")
	}
	_ = probe.Close()

	idA, idB, psA, psB := setupPairedNodes(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. TCP-TLS IPv6 roundtrip
	tcpSrv, _ := NewTCPTLSCarrier(idA, psA, 3*time.Second)
	tcpCli, _ := NewTCPTLSCarrier(idB, psB, 3*time.Second)
	lnTCP, err := tcpSrv.Listen("[::1]:0")
	if err != nil {
		t.Fatalf("TCPTLSCarrier IPv6 Listen: %v", err)
	}
	defer lnTCP.Close()

	go func() {
		c, aerr := lnTCP.Accept()
		if aerr != nil {
			return
		}
		defer c.Close()
		_, _ = io.Copy(c, c)
	}()
	tcConn, err := tcpCli.Dial(ctx, lnTCP.Addr().String())
	if err != nil {
		t.Fatalf("TCPTLSCarrier IPv6 Dial: %v", err)
	}
	_, _ = tcConn.Write([]byte("v6-tcp-tls"))
	got := make([]byte, 10)
	if _, err := io.ReadFull(tcConn, got); err != nil || string(got) != "v6-tcp-tls" {
		t.Fatalf("TCPTLSCarrier IPv6 echo mismatch: got=%q err=%v", string(got), err)
	}
	_ = tcConn.Close()

	// 2. WSS-TLS IPv6 upgrade + binary framing roundtrip
	wssSrv, _ := NewWSSCarrier(idA, psA, 3*time.Second, 3*time.Second)
	wssCli, _ := NewWSSCarrier(idB, psB, 3*time.Second, 3*time.Second)
	lnWSS, err := wssSrv.Listen("[::1]:0/v6ws")
	if err != nil {
		t.Fatalf("WSSCarrier IPv6 Listen: %v", err)
	}
	defer lnWSS.Close()

	go func() {
		c, aerr := lnWSS.Accept()
		if aerr != nil {
			return
		}
		defer c.Close()
		_, _ = io.Copy(c, c)
	}()
	wcConn, err := wssCli.Dial(ctx, lnWSS.Addr().String()+"/v6ws")
	if err != nil {
		t.Fatalf("WSSCarrier IPv6 Dial: %v", err)
	}
	_, _ = wcConn.Write([]byte("v6-wss-tls"))
	gotWSS := make([]byte, 10)
	if _, err := io.ReadFull(wcConn, gotWSS); err != nil || string(gotWSS) != "v6-wss-tls" {
		t.Fatalf("WSSCarrier IPv6 echo mismatch: got=%q err=%v", string(gotWSS), err)
	}
	_ = wcConn.Close()
}

func startWireCaptureProxy(t *testing.T, upstreamAddr string) (proxyAddr string, getCaptured func() ([]byte, int), stop func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("sniffer listen: %v", err)
	}
	var mu sync.Mutex
	var captured []byte
	var readChunks int

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(cli net.Conn) {
				defer cli.Close()
				up, err := net.Dial("tcp", upstreamAddr)
				if err != nil {
					return
				}
				defer up.Close()
				go func() { _, _ = io.Copy(cli, up) }()
				buf := make([]byte, 4096)
				for {
					n, rerr := cli.Read(buf)
					if n > 0 {
						mu.Lock()
						if len(captured) < 4096 {
							rem := 4096 - len(captured)
							if n < rem {
								rem = n
							}
							captured = append(captured, buf[:rem]...)
							readChunks++
						}
						mu.Unlock()
						if _, werr := up.Write(buf[:n]); werr != nil {
							return
						}
					}
					if rerr != nil {
						return
					}
				}
			}(c)
		}
	}()

	return ln.Addr().String(), func() ([]byte, int) {
		mu.Lock()
		defer mu.Unlock()
		out := make([]byte, len(captured))
		copy(out, captured)
		return out, readChunks
	}, func() { _ = ln.Close() }
}

func TestStealthCovertALPNAndClientHelloFragmentation(t *testing.T) {
	idA, idB, psA, psB := setupPairedNodes(t)
	stCfg := stealth.Config{
		Profile:          stealth.ProfileCovert,
		SNI:              "cdn.test.example",
		FragmentMin:      24,
		FragmentMax:      40,
		FragmentDelayMin: 100 * time.Microsecond,
		FragmentDelayMax: 300 * time.Microsecond,
		WSSHost:          "ws.test.example",
	}

	// 1. TCP-TLS stealth + ClientHello wire inspection + TCP_INFO unwrap
	tcpSrv, err := NewTCPTLSCarrierWithStealth(idA, psA, 3*time.Second, stCfg)
	if err != nil {
		t.Fatalf("NewTCPTLSCarrierWithStealth server: %v", err)
	}
	tcpCli, err := NewTCPTLSCarrierWithStealth(idB, psB, 3*time.Second, stCfg)
	if err != nil {
		t.Fatalf("NewTCPTLSCarrierWithStealth client: %v", err)
	}
	lnTCP, err := tcpSrv.Listen("127.0.0.1:0")
	if err != nil {
		t.Fatalf("tcpSrv.Listen: %v", err)
	}
	defer lnTCP.Close()

	proxyTCP, capTCP, stopProxyTCP := startWireCaptureProxy(t, lnTCP.Addr().String())
	defer stopProxyTCP()

	srvDone := make(chan string, 1)
	go func() {
		c, aerr := lnTCP.Accept()
		if aerr != nil {
			return
		}
		defer c.Close()
		tc := c.(*tls.Conn)
		_ = tc.Handshake()
		srvDone <- tc.ConnectionState().NegotiatedProtocol
		_, _ = io.Copy(c, c)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cConn, err := tcpCli.Dial(ctx, proxyTCP)
	if err != nil {
		t.Fatalf("tcpCli.Dial: %v", err)
	}
	if runtime.GOOS == "linux" {
		if snap, terr := health.ReadTCPInfo(cConn); terr != nil || !snap.Available {
			t.Fatalf("ReadTCPInfo through ClientHelloFragmenter failed: snap=%+v err=%v", snap, terr)
		}
	}
	_, _ = cConn.Write([]byte("COVERT_TCP"))
	echo := make([]byte, 10)
	if _, err := io.ReadFull(cConn, echo); err != nil || string(echo) != "COVERT_TCP" {
		t.Fatalf("covert TCP echo failed: %q err=%v", string(echo), err)
	}
	_ = cConn.Close()

	negProto := <-srvDone
	if negProto == session.SessionALPN || negProto != "h2" {
		t.Fatalf("expected covert ALPN 'h2', got %q", negProto)
	}
	wireBytes, _ := capTCP()
	if bytes.Contains(wireBytes, []byte("raah-daro")) {
		t.Fatalf("wire ClientHello leaked custom identifier 'raah-daro'!")
	}
	if !bytes.Contains(wireBytes, []byte("cdn.test.example")) {
		t.Fatalf("expected camouflage SNI 'cdn.test.example' in wire ClientHello")
	}

	// 2. WSS-TLS stealth Dial + covert ALPN + fragmented ClientHello + TCP_INFO unwrap
	wssSrv, err := NewWSSCarrierWithStealth(idA, psA, 3*time.Second, 3*time.Second, stCfg)
	if err != nil {
		t.Fatalf("NewWSSCarrierWithStealth server: %v", err)
	}
	wssCli, err := NewWSSCarrierWithStealth(idB, psB, 3*time.Second, 3*time.Second, stCfg)
	if err != nil {
		t.Fatalf("NewWSSCarrierWithStealth client: %v", err)
	}
	lnWSS, err := wssSrv.Listen("127.0.0.1:0/covertws")
	if err != nil {
		t.Fatalf("wssSrv.Listen: %v", err)
	}
	defer lnWSS.Close()

	proxyWSS, capWSS, stopProxyWSS := startWireCaptureProxy(t, lnWSS.Addr().String())
	defer stopProxyWSS()

	go func() {
		c, aerr := lnWSS.Accept()
		if aerr != nil {
			return
		}
		defer c.Close()
		_, _ = io.Copy(c, c)
	}()

	wConn, err := wssCli.Dial(ctx, proxyWSS+"/covertws")
	if err != nil {
		t.Fatalf("wssCli.Dial: %v", err)
	}
	if runtime.GOOS == "linux" {
		if snap, terr := health.ReadTCPInfo(wConn); terr != nil || !snap.Available {
			t.Fatalf("ReadTCPInfo through wss+ClientHelloFragmenter failed: snap=%+v err=%v", snap, terr)
		}
	}
	_, _ = wConn.Write([]byte("COVERT_WSS"))
	echoW := make([]byte, 10)
	if _, err := io.ReadFull(wConn, echoW); err != nil || string(echoW) != "COVERT_WSS" {
		t.Fatalf("covert WSS echo failed: %q err=%v", string(echoW), err)
	}
	_ = wConn.Close()

	wireWSS, _ := capWSS()
	if bytes.Contains(wireWSS, []byte("raah-daro")) {
		t.Fatalf("WSS wire ClientHello leaked custom identifier 'raah-daro'!")
	}
}

func TestWSSDecoyActiveProbeDefense(t *testing.T) {
	idA, idB, psA, psB := setupPairedNodes(t)
	idRogue, err := identity.GenerateIdentity("secondary")
	if err != nil {
		t.Fatalf("GenerateIdentity rogue: %v", err)
	}
	decoyTitle := "Nordic CDN Static Portal"
	stCfg := stealth.Config{
		Profile:    stealth.ProfileDecoy,
		SNI:        "portal.cdn.test",
		DecoyTitle: decoyTitle,
	}

	wssSrv, err := NewWSSCarrierWithStealth(idA, psA, 3*time.Second, 3*time.Second, stCfg)
	if err != nil {
		t.Fatalf("NewWSSCarrierWithStealth server: %v", err)
	}
	wssCli, err := NewWSSCarrierWithStealth(idB, psB, 3*time.Second, 3*time.Second, stCfg)
	if err != nil {
		t.Fatalf("NewWSSCarrierWithStealth client: %v", err)
	}
	wssRogue, err := NewWSSCarrierWithStealth(idRogue, psB, 3*time.Second, 3*time.Second, stCfg)
	if err != nil {
		t.Fatalf("NewWSSCarrierWithStealth rogue: %v", err)
	}

	ln, err := wssSrv.Listen("127.0.0.1:0/secret-v8-path")
	if err != nil {
		t.Fatalf("Listen decoy wss: %v", err)
	}
	defer ln.Close()

	acceptedCh := make(chan net.Conn, 4)
	go func() {
		for {
			c, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			acceptedCh <- c
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()

	// Probe 1: Active HTTPS prober WITHOUT client certificate -> must receive HTTP 200 decoy HTML, NOT TLS alert!
	httpCli := &http.Client{
		Timeout: 3 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				InsecureSkipVerify: true,
				MinVersion:         tls.VersionTLS13,
				NextProtos:         []string{"http/1.1"},
			},
		},
	}
	resp, err := httpCli.Get("https://" + ln.Addr().String() + "/")
	if err != nil {
		t.Fatalf("active HTTPS probe failed instead of serving decoy HTTP: %v", err)
	}
	bodyBytes, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Server") != "nginx" || !strings.Contains(string(bodyBytes), decoyTitle) {
		t.Fatalf("unexpected decoy response for unauthenticated probe: status=%d server=%q body=%q",
			resp.StatusCode, resp.Header.Get("Server"), string(bodyBytes))
	}

	// Probe 2: Active prober presenting an untrusted certificate even on the secret path -> HTTP 200 decoy (no tunnel access!)
	rogueTLS, _ := session.ClientTLSConfigWithOptions(idRogue, psB, "", []string{"http/1.1"}, "")
	rogueHTTP := &http.Client{
		Timeout:   3 * time.Second,
		Transport: &http.Transport{TLSClientConfig: rogueTLS},
	}
	resp2, err := rogueHTTP.Get("https://" + ln.Addr().String() + "/secret-v8-path")
	if err != nil {
		t.Fatalf("untrusted mTLS probe failed instead of decoy HTTP: %v", err)
	}
	body2, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK || !strings.Contains(string(body2), decoyTitle) {
		t.Fatalf("expected 200 decoy page for rogue cert probe, got %d %q", resp2.StatusCode, string(body2))
	}

	// Probe 3: Rogue WSS upgrade attempt must fail and NEVER reach Accept()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if _, rerr := wssRogue.Dial(ctx, ln.Addr().String()+"/secret-v8-path"); rerr == nil {
		t.Fatal("expected rogue WSS dial in decoy mode to be rejected")
	}

	// Probe 4: Even an authorized peer hitting wrong WS path fails upgrade (receives decoy 200 instead of 101)
	if _, werr := wssCli.Dial(ctx, ln.Addr().String()+"/wrong-path"); werr == nil {
		t.Fatal("expected wrong WS path to fail upgrade")
	}

	select {
	case c := <-acceptedCh:
		_ = c.Close()
		t.Fatal("unauthorized probe or wrong path unexpectedly reached Accept()")
	case <-time.After(100 * time.Millisecond):
	}

	// Finally verify legitimate paired client dialing the secret path succeeds cleanly!
	validConn, err := wssCli.Dial(ctx, ln.Addr().String()+"/secret-v8-path")
	if err != nil {
		t.Fatalf("legitimate decoy wss Dial failed: %v", err)
	}
	defer validConn.Close()
	if _, werr := validConn.Write([]byte("DECOY_TUNNEL_OK")); werr != nil {
		t.Fatalf("validConn Write: %v", werr)
	}
	reply := make([]byte, 15)
	if _, rerr := io.ReadFull(validConn, reply); rerr != nil || string(reply) != "DECOY_TUNNEL_OK" {
		t.Fatalf("validConn echo mismatch: got=%q err=%v", string(reply), rerr)
	}
}

func TestTCPTLSDecoyActiveProbeDefense(t *testing.T) {
	idA, idB, psA, psB := setupPairedNodes(t)
	idRogue, err := identity.GenerateIdentity("secondary")
	if err != nil {
		t.Fatalf("GenerateIdentity rogue: %v", err)
	}
	decoyTitle := "TCP Edge Gateway Status"
	stCfg := stealth.Config{
		Profile:    stealth.ProfileDecoy,
		SNI:        "edge.tcp.test",
		DecoyTitle: decoyTitle,
	}

	tcpSrv, err := NewTCPTLSCarrierWithStealth(idA, psA, 3*time.Second, stCfg)
	if err != nil {
		t.Fatalf("NewTCPTLSCarrierWithStealth server: %v", err)
	}
	tcpCli, err := NewTCPTLSCarrierWithStealth(idB, psB, 3*time.Second, stCfg)
	if err != nil {
		t.Fatalf("NewTCPTLSCarrierWithStealth client: %v", err)
	}

	ln, err := tcpSrv.Listen("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen decoy tcp-tls: %v", err)
	}
	defer ln.Close()

	acceptedCh := make(chan net.Conn, 4)
	go func() {
		for {
			c, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			acceptedCh <- c
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()

	// Probe 1: Plaintext HTTP scanner probing the tcp-tls port (first byte != 0x16) -> HTTP 200 decoy page!
	rawConn, err := net.DialTimeout("tcp", ln.Addr().String(), 3*time.Second)
	if err != nil {
		t.Fatalf("raw Dial: %v", err)
	}
	_, _ = io.WriteString(rawConn, "GET / HTTP/1.1\r\nHost: edge.tcp.test\r\nConnection: close\r\n\r\n")
	plainResp, err := http.ReadResponse(bufio.NewReader(rawConn), &http.Request{Method: http.MethodGet})
	if err != nil {
		_ = rawConn.Close()
		t.Fatalf("expected plaintext probe to receive decoy HTTP response: %v", err)
	}
	plainBody, _ := io.ReadAll(plainResp.Body)
	_ = plainResp.Body.Close()
	_ = rawConn.Close()
	if plainResp.StatusCode != http.StatusOK || plainResp.Header.Get("Server") != "nginx" || !strings.Contains(string(plainBody), decoyTitle) {
		t.Fatalf("unexpected plaintext decoy response: status=%d server=%q body=%q",
			plainResp.StatusCode, plainResp.Header.Get("Server"), string(plainBody))
	}

	// Probe 2: Active HTTPS scanner WITHOUT client cert -> HTTP 200 decoy HTML, NOT TLS alert!
	noCertHTTP := &http.Client{
		Timeout: 3 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				InsecureSkipVerify: true,
				MinVersion:         tls.VersionTLS13,
				NextProtos:         []string{"http/1.1"},
			},
		},
	}
	resp2, err := noCertHTTP.Get("https://" + ln.Addr().String() + "/")
	if err != nil {
		t.Fatalf("unauthenticated HTTPS probe on decoy tcp-tls failed: %v", err)
	}
	b2, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK || !strings.Contains(string(b2), decoyTitle) {
		t.Fatalf("expected decoy HTML for unauthenticated HTTPS probe, got status=%d body=%q", resp2.StatusCode, string(b2))
	}

	// Probe 3: Rogue/unpaired mTLS certificate -> HTTP 200 decoy page, never reaches Accept()!
	rogueTLS, _ := session.ClientTLSConfigWithOptions(idRogue, psB, "", []string{"http/1.1"}, "")
	rogueHTTP := &http.Client{
		Timeout:   3 * time.Second,
		Transport: &http.Transport{TLSClientConfig: rogueTLS},
	}
	resp3, err := rogueHTTP.Get("https://" + ln.Addr().String() + "/")
	if err != nil {
		t.Fatalf("rogue mTLS HTTPS probe failed instead of decoy: %v", err)
	}
	b3, _ := io.ReadAll(resp3.Body)
	_ = resp3.Body.Close()
	if resp3.StatusCode != http.StatusOK || !strings.Contains(string(b3), decoyTitle) {
		t.Fatalf("expected decoy HTML for rogue mTLS client, got status=%d body=%q", resp3.StatusCode, string(b3))
	}

	select {
	case c := <-acceptedCh:
		_ = c.Close()
		t.Fatal("unauthorized probe unexpectedly reached tcp-tls decoy Accept()")
	case <-time.After(100 * time.Millisecond):
	}

	// Legitimate paired client completes mTLS, supports TCP_INFO unwrap through peekPrefixConn, and echoes cleanly!
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	validConn, err := tcpCli.Dial(ctx, ln.Addr().String())
	if err != nil {
		t.Fatalf("legitimate decoy tcp-tls Dial failed: %v", err)
	}
	defer validConn.Close()
	if _, werr := validConn.Write([]byte("TCP_DECOY_OK")); werr != nil {
		t.Fatalf("validConn Write: %v", werr)
	}
	reply := make([]byte, 12)
	if _, rerr := io.ReadFull(validConn, reply); rerr != nil || string(reply) != "TCP_DECOY_OK" {
		t.Fatalf("validConn echo mismatch: got=%q err=%v", string(reply), rerr)
	}

	srvAccepted := <-acceptedCh
	if runtime.GOOS == "linux" {
		snap, terr := health.ReadTCPInfo(srvAccepted)
		if terr != nil || !snap.Available {
			t.Fatalf("ReadTCPInfo on server accepted peekPrefixConn failed: snap=%+v err=%v", snap, terr)
		}
	}
}

func TestUTLSClientHelloFingerprintsAndPinning(t *testing.T) {
	idA, idB, psA, psB := setupPairedNodes(t)
	profiles := []stealth.TLSFingerprint{
		stealth.TLSFingerprintChrome,
		stealth.TLSFingerprintFirefox,
		stealth.TLSFingerprintIOS,
		stealth.TLSFingerprintRandom,
	}

	for _, fp := range profiles {
		fp := fp
		t.Run("tcp-tls-"+string(fp), func(t *testing.T) {
			srvCfg := stealth.Config{
				Profile: stealth.ProfileDecoy,
				SNI:     "cdn.utls.test",
			}
			cliCfg := stealth.Config{
				TLSFingerprint:   fp,
				SNI:              "cdn.utls.test",
				FragmentMin:      24,
				FragmentMax:      48,
				FragmentDelayMin: 50 * time.Microsecond,
				FragmentDelayMax: 150 * time.Microsecond,
			}

			srvCarrier, err := NewTCPTLSCarrierWithStealth(idA, psA, 3*time.Second, srvCfg)
			if err != nil {
				t.Fatalf("NewTCPTLSCarrierWithStealth srv: %v", err)
			}
			cliCarrier, err := NewTCPTLSCarrierWithStealth(idB, psB, 3*time.Second, cliCfg)
			if err != nil {
				t.Fatalf("NewTCPTLSCarrierWithStealth cli: %v", err)
			}

			ln, err := srvCarrier.Listen("127.0.0.1:0")
			if err != nil {
				t.Fatalf("Listen: %v", err)
			}
			defer ln.Close()

			proxyAddr, capWire, stopProxy := startWireCaptureProxy(t, ln.Addr().String())
			defer stopProxy()

			go func() {
				c, aerr := ln.Accept()
				if aerr != nil {
					return
				}
				defer c.Close()
				_, _ = io.Copy(c, c)
			}()

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			conn, err := cliCarrier.Dial(ctx, proxyAddr)
			if err != nil {
				t.Fatalf("uTLS tcp-tls (%s) Dial failed: %v", fp, err)
			}
			defer conn.Close()

			if runtime.GOOS == "linux" {
				snap, terr := health.ReadTCPInfo(conn)
				if terr != nil || !snap.Available {
					t.Fatalf("ReadTCPInfo through uTLS+fragmenter failed: snap=%+v err=%v", snap, terr)
				}
			}

			msg := []byte("UTLS_TCP_" + string(fp))
			if _, werr := conn.Write(msg); werr != nil {
				t.Fatalf("Write: %v", werr)
			}
			got := make([]byte, len(msg))
			if _, rerr := io.ReadFull(conn, got); rerr != nil || !bytes.Equal(got, msg) {
				t.Fatalf("echo mismatch: got=%q err=%v", string(got), rerr)
			}

			wire, _ := capWire()
			if bytes.Contains(wire, []byte("raah-daro")) {
				t.Fatalf("uTLS tcp-tls (%s) leaked 'raah-daro' on wire", fp)
			}
			if !bytes.Contains(wire, []byte("cdn.utls.test")) {
				t.Fatalf("uTLS tcp-tls (%s) missing camouflage SNI on wire", fp)
			}
		})

		t.Run("wss-tls-"+string(fp), func(t *testing.T) {
			srvCarrier, err := NewWSSCarrierWithStealth(idA, psA, 3*time.Second, 3*time.Second, stealth.Config{
				Profile: stealth.ProfileCovert,
			})
			if err != nil {
				t.Fatalf("NewWSSCarrierWithStealth srv: %v", err)
			}
			// Exercise both empty SNI (for ios) and explicit SNI + fragmentation + uTLS on wss-tls.
			sni := "ws.utls.test"
			if fp == stealth.TLSFingerprintIOS {
				sni = ""
			}
			cliCarrier, err := NewWSSCarrierWithStealth(idB, psB, 3*time.Second, 3*time.Second, stealth.Config{
				TLSFingerprint: fp,
				SNI:            sni,
				FragmentMin:    32,
				FragmentMax:    64,
			})
			if err != nil {
				t.Fatalf("NewWSSCarrierWithStealth cli: %v", err)
			}

			ln, err := srvCarrier.Listen("127.0.0.1:0/utlsws")
			if err != nil {
				t.Fatalf("Listen: %v", err)
			}
			defer ln.Close()

			proxyAddr, capWire, stopProxy := startWireCaptureProxy(t, ln.Addr().String())
			defer stopProxy()

			go func() {
				c, aerr := ln.Accept()
				if aerr != nil {
					return
				}
				defer c.Close()
				_, _ = io.Copy(c, c)
			}()

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			conn, err := cliCarrier.Dial(ctx, proxyAddr+"/utlsws")
			if err != nil {
				t.Fatalf("uTLS wss-tls (%s) Dial failed: %v", fp, err)
			}
			defer conn.Close()

			if runtime.GOOS == "linux" {
				snap, terr := health.ReadTCPInfo(conn)
				if terr != nil || !snap.Available {
					t.Fatalf("ReadTCPInfo through wss+uTLS+fragmenter failed: snap=%+v err=%v", snap, terr)
				}
			}

			msg := []byte("UTLS_WSS_" + string(fp))
			if _, werr := conn.Write(msg); werr != nil {
				t.Fatalf("Write: %v", werr)
			}
			got := make([]byte, len(msg))
			if _, rerr := io.ReadFull(conn, got); rerr != nil || !bytes.Equal(got, msg) {
				t.Fatalf("echo mismatch: got=%q err=%v", string(got), rerr)
			}

			wire, _ := capWire()
			if bytes.Contains(wire, []byte("raah-daro")) {
				t.Fatalf("uTLS wss-tls (%s) leaked 'raah-daro' on wire", fp)
			}
		})
	}

	// Verify uTLS strictly enforces Ed25519 SPKI server pinning (rogue server cert MUST fail!).
	idRogueSrv, err := identity.GenerateIdentity("primary")
	if err != nil {
		t.Fatalf("GenerateIdentity rogue server: %v", err)
	}
	psRogueSrv, err := peer.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore rogue server: %v", err)
	}
	_ = psRogueSrv.AddOrUpdatePeer(&peer.Peer{
		NodeID:      idB.NodeID,
		Fingerprint: idB.Fingerprint,
		Role:        idB.Role,
		Status:      "paired",
	})

	rogueSrv, err := NewTCPTLSCarrier(idRogueSrv, psRogueSrv, 3*time.Second)
	if err != nil {
		t.Fatalf("NewTCPTLSCarrier rogue server: %v", err)
	}
	lnRogue, err := rogueSrv.Listen("127.0.0.1:0")
	if err != nil {
		t.Fatalf("rogue Listen: %v", err)
	}
	defer lnRogue.Close()

	go func() {
		c, aerr := lnRogue.Accept()
		if aerr == nil && c != nil {
			_ = c.Close()
		}
	}()

	cliPinned, err := NewTCPTLSCarrierWithStealth(idB, psB, 3*time.Second, stealth.Config{
		TLSFingerprint: stealth.TLSFingerprintChrome,
		SNI:            "pinned.test",
	})
	if err != nil {
		t.Fatalf("NewTCPTLSCarrierWithStealth pinned cli: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if c, derr := cliPinned.Dial(ctx, lnRogue.Addr().String()); derr == nil {
		_ = c.Close()
		t.Fatal("expected uTLS Chrome dial to reject unpinned rogue server certificate")
	}
}

func TestConcurrentOwnerRoleInheritance(t *testing.T) {
	reg := NewRegistry()
	var wg sync.WaitGroup
	for _, role := range []string{"", RolePrimary} {
		wg.Add(1)
		go func(role string) {
			defer wg.Done()
			spec := DefaultTCPTLSSpec()
			spec.Role = role
			for i := 0; i < 500; i++ {
				if err := reg.SetOwnerSpec(spec); err != nil {
					t.Error(err)
					return
				}
			}
		}(role)
	}
	wg.Wait()
}

func TestH2CarrierSessionRoundtripAndDecoy(t *testing.T) {
	idA, idB, psA, psB := setupPairedNodes(t)
	srvCarrier, err := NewH2CarrierWithStealth(idA, psA, 3*time.Second, 3*time.Second, stealth.Config{
		DecoyEnabled: true,
	})
	if err != nil {
		t.Fatalf("NewH2CarrierWithStealth A: %v", err)
	}
	cliCarrier, err := NewH2CarrierWithStealth(idB, psB, 3*time.Second, 3*time.Second, stealth.Config{
		TLSFingerprint: stealth.TLSFingerprintChrome,
		SNI:            "cdn.example.com",
	})
	if err != nil {
		t.Fatalf("NewH2CarrierWithStealth B: %v", err)
	}

	ln, err := srvCarrier.Listen("127.0.0.1:0/customh2")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer ln.Close()

	srvCh := make(chan *session.Session, 1)
	go func() {
		conn, aerr := ln.Accept()
		if aerr != nil {
			return
		}
		cfg := session.DefaultConfig()
		cfg.Carrier = CarrierH2
		s, serr := session.NewServerSessionWithConfig(idA, conn, cfg)
		if serr != nil {
			_ = conn.Close()
			return
		}
		srvCh <- s
	}()

	// Verify active plaintext HTTP probe hits Decoy without entering tunnel Accept.
	probeRaw, err := net.DialTimeout("tcp", ln.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatalf("probeRaw dial: %v", err)
	}
	_, _ = io.WriteString(probeRaw, "GET / HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n")
	probeResp, _ := io.ReadAll(probeRaw)
	_ = probeRaw.Close()
	if !strings.Contains(string(probeResp), "HTTP/1.1 200 OK") {
		t.Fatalf("expected HTTP decoy response, got %q", string(probeResp))
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cConn, err := cliCarrier.Dial(ctx, ln.Addr().String()+"/customh2")
	if err != nil {
		t.Fatalf("H2 Dial: %v", err)
	}
	cliCfg := session.DefaultConfig()
	cliCfg.Carrier = CarrierH2
	cliSess, err := session.NewClientSessionWithConfig(idB, cConn, cliCfg)
	if err != nil {
		t.Fatalf("H2 client session: %v", err)
	}
	defer cliSess.Close()

	srvSess := <-srvCh
	defer srvSess.Close()

	acceptDone := make(chan error, 1)
	go func() {
		st, aerr := srvSess.AcceptDataStream()
		if aerr != nil {
			acceptDone <- aerr
			return
		}
		defer st.Close()
		buf := make([]byte, 32)
		n, rerr := st.Read(buf)
		if rerr != nil {
			acceptDone <- rerr
			return
		}
		_, werr := st.Write(buf[:n])
		acceptDone <- werr
	}()

	st, err := cliSess.OpenDataStream()
	if err != nil {
		t.Fatalf("OpenStream: %v", err)
	}
	defer st.Close()
	msg := []byte("h2-mtls-payload")
	if _, err := st.Write(msg); err != nil {
		t.Fatalf("st.Write: %v", err)
	}
	got := make([]byte, len(msg))
	if _, err := io.ReadFull(st, got); err != nil {
		t.Fatalf("io.ReadFull: %v", err)
	}
	if !bytes.Equal(got, msg) {
		t.Fatalf("echo mismatch: got %q want %q", got, msg)
	}
	if err := <-acceptDone; err != nil {
		t.Fatalf("server stream error: %v", err)
	}
}

func TestUDPObfsCarrierSessionRoundtrip(t *testing.T) {
	idA, idB, psA, psB := setupPairedNodes(t)
	srvCarrier, err := NewUDPObfsCarrierWithOptions(idA, psA, 3*time.Second, 3*time.Second, stealth.Config{}, UDPObfsOptions{
		ObfsKey: "unit-test-obfs-key",
		PadMax:  24,
	})
	if err != nil {
		t.Fatalf("NewUDPObfsCarrierWithOptions A: %v", err)
	}
	cliCarrier, err := NewUDPObfsCarrierWithOptions(idB, psB, 3*time.Second, 3*time.Second, stealth.Config{}, UDPObfsOptions{
		ObfsKey: "unit-test-obfs-key",
		PadMax:  24,
	})
	if err != nil {
		t.Fatalf("NewUDPObfsCarrierWithOptions B: %v", err)
	}

	ln, err := srvCarrier.Listen("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer ln.Close()

	// Unauthenticated raw UDP junk packet should be silently dropped by obfsPacketConn.
	junkConn, err := net.Dial("udp", ln.Addr().String())
	if err == nil {
		_, _ = junkConn.Write([]byte("plaintext-scanner-probe"))
		_ = junkConn.Close()
	}

	srvCh := make(chan *session.Session, 1)
	go func() {
		conn, aerr := ln.Accept()
		if aerr != nil {
			return
		}
		mx, ok := conn.(session.StreamMux)
		if !ok {
			_ = conn.Close()
			return
		}
		cfg := session.DefaultConfig()
		cfg.Carrier = CarrierUDPObfs
		s, serr := session.NewServerSessionWithMux(idA, conn, mx, cfg)
		if serr != nil {
			_ = conn.Close()
			return
		}
		srvCh <- s
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cConn, err := cliCarrier.Dial(ctx, ln.Addr().String())
	if err != nil {
		t.Fatalf("UDPObfs Dial: %v", err)
	}
	cMx, ok := cConn.(session.StreamMux)
	if !ok {
		t.Fatalf("expected StreamMux from udp-obfs dial")
	}
	cliCfg := session.DefaultConfig()
	cliCfg.Carrier = CarrierUDPObfs
	cliSess, err := session.NewClientSessionWithMux(idB, cConn, cMx, cliCfg)
	if err != nil {
		t.Fatalf("UDPObfs client session: %v", err)
	}
	defer cliSess.Close()

	srvSess := <-srvCh
	defer srvSess.Close()

	acceptDone := make(chan error, 1)
	go func() {
		st, aerr := srvSess.AcceptDataStream()
		if aerr != nil {
			acceptDone <- aerr
			return
		}
		defer st.Close()
		buf := make([]byte, 32)
		n, rerr := st.Read(buf)
		if rerr != nil {
			acceptDone <- rerr
			return
		}
		_, werr := st.Write(buf[:n])
		acceptDone <- werr
	}()

	st, err := cliSess.OpenDataStream()
	if err != nil {
		t.Fatalf("OpenStream: %v", err)
	}
	defer st.Close()
	msg := []byte("udp-obfs-payload")
	if _, err := st.Write(msg); err != nil {
		t.Fatalf("st.Write: %v", err)
	}
	got := make([]byte, len(msg))
	if _, err := io.ReadFull(st, got); err != nil {
		t.Fatalf("io.ReadFull: %v", err)
	}
	if !bytes.Equal(got, msg) {
		t.Fatalf("echo mismatch: got %q want %q", got, msg)
	}
	if err := <-acceptDone; err != nil {
		t.Fatalf("server stream error: %v", err)
	}
}

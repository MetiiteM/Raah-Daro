package core

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"raah-daro/internal/discovery"
	"raah-daro/internal/forwarder"
	"raah-daro/internal/identity"
	"raah-daro/internal/peer"
	"raah-daro/internal/perf"
	"raah-daro/internal/policy"
	"raah-daro/internal/router"
	"raah-daro/internal/session"
	"raah-daro/internal/transport"
)

func setupPairedManagers(t *testing.T, cfgA, cfgB ManagerConfig) (*PathManager, *PathManager, func()) {
	t.Helper()

	dirA, _ := os.MkdirTemp("", "rd-core-a-*")
	dirB, _ := os.MkdirTemp("", "rd-core-b-*")

	idA, err := identity.GenerateIdentity("primary")
	if err != nil {
		t.Fatalf("GenerateIdentity A: %v", err)
	}
	idB, err := identity.GenerateIdentity("secondary")
	if err != nil {
		t.Fatalf("GenerateIdentity B: %v", err)
	}

	peersA, _ := peer.NewStore(dirA)
	peersB, _ := peer.NewStore(dirB)

	_ = peersA.AddOrUpdatePeer(&peer.Peer{
		NodeID: idB.NodeID, Fingerprint: idB.Fingerprint, Role: idB.Role, Status: "paired",
	})
	_ = peersB.AddOrUpdatePeer(&peer.Peer{
		NodeID: idA.NodeID, Fingerprint: idA.Fingerprint, Role: idA.Role, Status: "paired",
	})

	pmA, err := NewPathManager(idA, peersA, cfgA)
	if err != nil {
		t.Fatalf("NewPathManager A: %v", err)
	}
	pmB, err := NewPathManager(idB, peersB, cfgB)
	if err != nil {
		t.Fatalf("NewPathManager B: %v", err)
	}

	cleanup := func() {
		_ = os.RemoveAll(dirA)
		_ = os.RemoveAll(dirB)
	}
	return pmA, pmB, cleanup
}

func startEchoBackend(t *testing.T) (string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("backend listen: %v", err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()
	return ln.Addr().String(), func() { _ = ln.Close() }
}

func verifyEchoRoundTrip(t *testing.T, addr string, payload string) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial ingress %s failed: %v", addr, err)
	}
	defer conn.Close()

	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := conn.Write([]byte(payload)); err != nil {
		t.Fatalf("write failed: %v", err)
	}

	buf := make([]byte, len(payload))
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatalf("read failed: %v", err)
	}
	if string(buf) != payload {
		t.Fatalf("echo mismatch: got %q, want %q", string(buf), payload)
	}
}

func TestPathManagerAutoReconnectAndForwarding(t *testing.T) {
	backendAddr, closeBackend := startEchoBackend(t)
	defer closeBackend()

	fastCfg := ManagerConfig{
		MaxWarmPaths:      4,
		DialTimeout:       2 * time.Second,
		HealthyResetAfter: 200 * time.Millisecond,
		SessionConfig: session.Config{
			HandshakeTimeout:  3 * time.Second,
			HeartbeatInterval: 40 * time.Millisecond,
			DegradedAfter:     120 * time.Millisecond,
			DeadTimeout:       300 * time.Millisecond,
		},
		BackoffConfig: BackoffConfig{
			MinDelay:    50 * time.Millisecond,
			MaxDelay:    250 * time.Millisecond,
			Factor:      2.0,
			JitterRatio: 0.1,
		},
	}

	pmIran, pmKharej1, cleanup := setupPairedManagers(t, fastCfg, fastCfg)
	defer cleanup()

	// 1. Start listener #1 on Kharej
	ctxK1, cancelK1 := context.WithCancel(context.Background())
	ln1, err := pmKharej1.StartListener(ctxK1, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("StartListener 1: %v", err)
	}
	tunnelAddr := ln1.Addr().String()

	// 2. Start persistent Ingress & Outbound Connector on Iran
	ctxIran, cancelIran := context.WithCancel(context.Background())
	defer func() {
		cancelIran()
		pmIran.Wait()
	}()

	ingress, err := forwarder.StartIngress(ctxIran, pmIran, forwarder.MappingRule{
		ID:         "rule-test",
		Protocol:   "tcp",
		ListenAddr: "127.0.0.1:0",
		TargetAddr: backendAddr,
		Enabled:    true,
	})
	if err != nil {
		t.Fatalf("StartIngress failed: %v", err)
	}
	defer ingress.Close()
	ingressAddr := ingress.Addr().String()

	if err := pmIran.StartConnector(ctxIran, tunnelAddr); err != nil {
		t.Fatalf("StartConnector failed: %v", err)
	}

	waitCtx1, cancelW1 := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancelW1()
	if err := pmIran.WaitForPath(waitCtx1); err != nil {
		t.Fatalf("WaitForPath 1 failed: %v", err)
	}

	// Verify initial forwarding works
	verifyEchoRoundTrip(t, ingressAddr, "phase-before-disconnect")

	// 3. Drop Kharej listener abruptly
	cancelK1()
	pmKharej1.Wait()

	// Wait until Iran detects drop & unregisters active path
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, _, err := pmIran.SelectBestPath(); err == ErrNoActivePath {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if _, _, err := pmIran.SelectBestPath(); err != ErrNoActivePath {
		t.Fatalf("expected ErrNoActivePath after server drop, got %v", err)
	}

	// Verify connector reports BACKOFF/CONNECTING cleanly in snapshot
	snap := pmIran.Snapshot()
	if len(snap.Connectors) != 1 || (snap.Connectors[0].State != ConnectorBackoff && snap.Connectors[0].State != ConnectorConnecting) {
		t.Fatalf("expected connector in BACKOFF/CONNECTING state, got %+v", snap.Connectors)
	}

	// 4. Restart Kharej listener on the same address using its same paired identity/peer store
	pmKharej2, err := NewPathManager(pmKharej1.myID, pmKharej1.peerStore, fastCfg)
	if err != nil {
		t.Fatalf("NewPathManager 2: %v", err)
	}
	ctxK2, cancelK2 := context.WithCancel(context.Background())
	defer func() {
		cancelK2()
		pmKharej2.Wait()
	}()

	if _, err := pmKharej2.StartListener(ctxK2, tunnelAddr); err != nil {
		t.Fatalf("StartListener 2 failed on %s: %v", tunnelAddr, err)
	}

	// 5. Wait for automatic exponential-backoff reconnect
	waitCtx2, cancelW2 := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancelW2()
	if err := pmIran.WaitForPath(waitCtx2); err != nil {
		t.Fatalf("WaitForPath after reconnect failed: %v", err)
	}

	// 6. Verify existing unchanged ingress socket routes traffic seamlessly over reconnected session!
	firstRequest := time.Now()
	verifyEchoRoundTrip(t, ingressAddr, "phase-after-auto-reconnect")
	t.Logf("first echo after path ready: %s", time.Since(firstRequest))

	// Wait past HealthyResetAfter to confirm backoff attempts reset to 0
	resetDeadline := time.Now().Add(2 * time.Second)
	snapAfter := pmIran.Snapshot()
	for time.Now().Before(resetDeadline) && len(snapAfter.Connectors) == 1 && snapAfter.Connectors[0].Attempts != 0 {
		time.Sleep(10 * time.Millisecond)
		snapAfter = pmIran.Snapshot()
	}
	if len(snapAfter.ActivePaths) != 1 {
		t.Fatalf("expected 1 active path, got %d", len(snapAfter.ActivePaths))
	}
	if snapAfter.Connectors[0].State != ConnectorConnected || snapAfter.Connectors[0].Attempts != 0 {
		t.Fatalf("expected healthy connected state with Attempts=0, got %+v", snapAfter.Connectors[0])
	}
}

func TestPathScoreSelection(t *testing.T) {
	now := time.Now().UTC()

	upFast := pathCandidate{
		rank: 0,
		info: session.PathInfo{PathID: "p1", State: session.PathStateUp, EWMARTT: 15 * time.Millisecond, LastSeen: now},
	}
	upSlow := pathCandidate{
		rank: 0,
		info: session.PathInfo{PathID: "p2", State: session.PathStateUp, EWMARTT: 75 * time.Millisecond, LastSeen: now},
	}
	degradedFast := pathCandidate{
		rank: 1,
		info: session.PathInfo{PathID: "p3", State: session.PathStateDegraded, EWMARTT: 5 * time.Millisecond, LastSeen: now},
	}

	upCleanHigherRTT := pathCandidate{
		rank: 0,
		info: session.PathInfo{PathID: "p-clean", State: session.PathStateUp, Score: 88.5, EWMARTT: 65 * time.Millisecond, LastSeen: now},
	}
	upLossyLowerRTT := pathCandidate{
		rank: 0,
		info: session.PathInfo{PathID: "p-lossy", State: session.PathStateUp, Score: 45.0, EWMARTT: 40 * time.Millisecond, LastSeen: now},
	}
	if !pathScoreLess(upCleanHigherRTT, upLossyLowerRTT) {
		t.Fatal("expected higher health Score path (65ms clean) to strictly outrank lower-RTT lower-Score path (40ms lossy)")
	}
	if !pathScoreLess(upFast, upSlow) {
		t.Fatal("expected tie-breaker lower EWMA RTT UP path to rank ahead when Scores match")
	}
	if !pathScoreLess(upSlow, degradedFast) {
		t.Fatal("expected UP path to strictly rank ahead of DEGRADED path regardless of RTT")
	}
}

func TestPathManagerFailoverOnStalledPath(t *testing.T) {
	backendAddr, closeBackend := startEchoBackend(t)
	defer closeBackend()

	cfg := ManagerConfig{
		MaxWarmPaths:      4,
		DialTimeout:       2 * time.Second,
		HealthyResetAfter: 250 * time.Millisecond,
		SessionConfig: session.Config{
			HandshakeTimeout:  3 * time.Second,
			HeartbeatInterval: 30 * time.Millisecond,
			DegradedAfter:     1500 * time.Millisecond,
			DeadTimeout:       2500 * time.Millisecond,
			StallTimeout:      150 * time.Millisecond,
			AdaptiveTimers:    false,
		},
		BackoffConfig: BackoffConfig{
			MinDelay:    50 * time.Millisecond,
			MaxDelay:    250 * time.Millisecond,
			Factor:      2.0,
			JitterRatio: 0.0,
		},
	}

	pmIran, pmKharej, cleanup := setupPairedManagers(t, cfg, cfg)
	defer cleanup()

	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		pmIran.Wait()
		pmKharej.Wait()
	}()

	ln1, err := pmKharej.StartListener(ctx, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("StartListener 1: %v", err)
	}
	ln2, err := pmKharej.StartListener(ctx, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("StartListener 2: %v", err)
	}

	ingress, err := forwarder.StartIngress(ctx, pmIran, forwarder.MappingRule{
		ID:         "rule-failover",
		Protocol:   "tcp",
		ListenAddr: "127.0.0.1:0",
		TargetAddr: backendAddr,
		Enabled:    true,
	})
	if err != nil {
		t.Fatalf("StartIngress: %v", err)
	}
	defer ingress.Close()
	ingressAddr := ingress.Addr().String()

	if err := pmIran.StartConnector(ctx, ln1.Addr().String()); err != nil {
		t.Fatalf("StartConnector 1: %v", err)
	}
	if err := pmIran.StartConnector(ctx, ln2.Addr().String()); err != nil {
		t.Fatalf("StartConnector 2: %v", err)
	}

	// Wait until both warm paths are UP and measured
	waitDead := time.Now().Add(4 * time.Second)
	for time.Now().Before(waitDead) {
		snap := pmIran.Snapshot()
		if len(snap.ActivePaths) == 2 && snap.ActivePaths[0].Info.EWMARTT > 0 && snap.ActivePaths[1].Info.EWMARTT > 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if len(pmIran.Snapshot().ActivePaths) != 2 {
		t.Fatalf("expected 2 active warm paths, got %d", len(pmIran.Snapshot().ActivePaths))
	}

	bestSess, bestInfo, err := pmIran.SelectBestPath()
	if err != nil {
		t.Fatalf("SelectBestPath: %v", err)
	}
	verifyEchoRoundTrip(t, ingressAddr, "before-stall-failover")

	// Inject STALLED condition onto the primary selected session only
	bestSess.RecordDataProgress(65536, 0)

	stallDead := time.Now().Add(1500 * time.Millisecond)
	var failoverSess *session.Session
	var failoverInfo session.PathInfo
	switched := false
	for time.Now().Before(stallDead) {
		if bestSess.PathInfo().State == session.PathStateStalled {
			failoverSess, failoverInfo, err = pmIran.SelectBestPath()
			if err == nil && failoverInfo.PathID != bestInfo.PathID && failoverSess != bestSess {
				switched = true
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !switched {
		t.Fatalf("expected immediate failover away from STALLED path %s; bestState=%s newErr=%v newInfo=%+v",
			bestInfo.PathID, bestSess.PathInfo().State, err, failoverInfo)
	}
	if failoverInfo.State != session.PathStateUp {
		t.Fatalf("expected backup failover path to be UP, got %s (reason=%q)", failoverInfo.State, failoverInfo.Reason)
	}

	verifyEchoRoundTrip(t, ingressAddr, "immediate-backup-failover-ok")
}

func TestPathManagerMaxWarmPathsAndNoLeak(t *testing.T) {
	cfg := ManagerConfig{
		MaxWarmPaths:      2,
		DialTimeout:       2 * time.Second,
		HealthyResetAfter: 200 * time.Millisecond,
		SessionConfig: session.Config{
			HandshakeTimeout:  2 * time.Second,
			HeartbeatInterval: 40 * time.Millisecond,
			DeadTimeout:       250 * time.Millisecond,
		},
		BackoffConfig: BackoffConfig{
			MinDelay:    30 * time.Millisecond,
			MaxDelay:    100 * time.Millisecond,
			Factor:      2.0,
			JitterRatio: 0.0,
		},
	}

	pmServer, pmClient, cleanup := setupPairedManagers(t, cfg, cfg)
	defer cleanup()

	runtime.GC()
	baselineGoroutines := runtime.NumGoroutine()

	ctxSrv, cancelSrv := context.WithCancel(context.Background())
	ln, err := pmServer.StartListener(ctxSrv, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("StartListener: %v", err)
	}
	addr := ln.Addr().String()

	// Manually dial 3 concurrent sessions against MaxWarmPaths=2
	ctxDial := context.Background()
	s1, err := pmClient.dialSession(ctxDial, addr)
	if err != nil {
		t.Fatalf("dial 1: %v", err)
	}
	s2, err := pmClient.dialSession(ctxDial, addr)
	if err != nil {
		t.Fatalf("dial 2: %v", err)
	}

	// Wait until server registers 2 active paths
	waitDead := time.Now().Add(2 * time.Second)
	for time.Now().Before(waitDead) {
		if len(pmServer.Snapshot().ActivePaths) == 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(pmServer.Snapshot().ActivePaths) != 2 {
		t.Fatalf("expected 2 server active paths, got %d", len(pmServer.Snapshot().ActivePaths))
	}

	// 3rd session should be rejected cleanly by server MaxWarmPaths check (so its Done() closes rapidly)
	s3, err := pmClient.dialSession(ctxDial, addr)
	if err == nil {
		select {
		case <-s3.Done():
			// expected immediate rejection close
		case <-time.After(1 * time.Second):
			_ = s3.Close()
			t.Fatal("expected 3rd session exceeding MaxWarmPaths=2 to be closed immediately")
		}
		_ = s3.Close()
	}

	_ = s1.Close()
	_ = s2.Close()

	cancelSrv()
	pmServer.Wait()

	// Give runtime a moment to unwind closed TCP descriptors
	time.Sleep(100 * time.Millisecond)
	runtime.GC()
	afterGoroutines := runtime.NumGoroutine()

	if afterGoroutines > baselineGoroutines+3 {
		t.Fatalf("potential goroutine leak: baseline=%d after=%d", baselineGoroutines, afterGoroutines)
	}
}

func TestPathManagerDualCarrierEligibilityAndWSSFailover(t *testing.T) {
	backendAddr, closeBackend := startEchoBackend(t)
	defer closeBackend()

	// Conservative Phase 3 policy: wss-tls allowed for health checks ONLY (RealTraffic=false).
	pol := policy.DefaultPolicyConfig()
	wssSpec := pol.Transports[transport.CarrierWSS]
	wssSpec.Enabled = true
	wssSpec.EligibleFor = transport.EligibleScopes{HealthCheck: true, RealTraffic: false, LoadBalancing: false}
	pol.Transports[transport.CarrierWSS] = wssSpec

	cfgIran := ManagerConfig{
		MaxWarmPaths:      4,
		DialTimeout:       2 * time.Second,
		HealthyResetAfter: 250 * time.Millisecond,
		Policy:            &pol,
		SessionConfig: session.Config{
			HandshakeTimeout:  3 * time.Second,
			HeartbeatInterval: 35 * time.Millisecond,
			DegradedAfter:     700 * time.Millisecond,
			DeadTimeout:       2500 * time.Millisecond,
			StallTimeout:      150 * time.Millisecond,
			AdaptiveTimers:    false,
		},
		BackoffConfig: BackoffConfig{
			MinDelay:    50 * time.Millisecond,
			MaxDelay:    200 * time.Millisecond,
			Factor:      2.0,
			JitterRatio: 0.0,
		},
	}
	cfgKh := cfgIran
	cfgKh.Policy = nil // listener serves both carriers cleanly

	pmIran, pmKh, cleanup := setupPairedManagers(t, cfgIran, cfgKh)
	defer cleanup()

	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		pmIran.Wait()
		pmKh.Wait()
	}()

	lnTCP, err := pmKh.StartListener(ctx, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("StartListener tcp-tls: %v", err)
	}
	lnWSS, err := pmKh.StartListener(ctx, "wss://127.0.0.1:0/ws")
	if err != nil {
		t.Fatalf("StartListener wss-tls: %v", err)
	}

	ingress, err := forwarder.StartIngress(ctx, pmIran, forwarder.MappingRule{
		ID:         "rule-dual-carrier",
		Protocol:   "tcp",
		ListenAddr: "127.0.0.1:0",
		TargetAddr: backendAddr,
		Enabled:    true,
	})
	if err != nil {
		t.Fatalf("StartIngress: %v", err)
	}
	defer ingress.Close()

	if err := pmIran.StartConnector(ctx, lnTCP.Addr().String()); err != nil {
		t.Fatalf("StartConnector tcp-tls: %v", err)
	}
	wssTarget := fmt.Sprintf("wss://%s/ws", lnWSS.Addr().String())
	if err := pmIran.StartConnector(ctx, wssTarget); err != nil {
		t.Fatalf("StartConnector wss-tls: %v", err)
	}

	// Wait until BOTH tcp-tls and wss-tls paths are UP simultaneously
	waitDead := time.Now().Add(5 * time.Second)
	var tcpSess *session.Session
	var wssPathID string
	for time.Now().Before(waitDead) {
		snap := pmIran.Snapshot()
		if len(snap.ActivePaths) == 2 {
			for _, p := range snap.ActivePaths {
				if p.Info.Carrier == transport.CarrierTCPTLS && p.Info.State == session.PathStateUp {
					if s, ok := pmIran.paths[p.Info.PathID]; ok {
						tcpSess = s.sess
					}
				}
				if p.Info.Carrier == transport.CarrierWSS && p.Info.State == session.PathStateUp {
					wssPathID = p.Info.PathID
				}
			}
			if tcpSess != nil && wssPathID != "" {
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	if tcpSess == nil || wssPathID == "" {
		t.Fatalf("expected both tcp-tls and wss-tls sessions UP; snapshot=%+v", pmIran.Snapshot())
	}

	// Initial traffic runs on tcp-tls (since wss-tls RealTraffic=false)
	_, bestInfo, err := pmIran.SelectBestPath()
	if err != nil || bestInfo.Carrier != transport.CarrierTCPTLS {
		t.Fatalf("expected tcp-tls selected initially, got info=%+v err=%v", bestInfo, err)
	}
	verifyEchoRoundTrip(t, ingress.Addr().String(), "dual-carrier-initial-tcp")

	// Stall tcp-tls: router MUST NOT bypass RealTraffic=false on wss-tls -> fails closed with ErrNoActivePath!
	tcpSess.RecordDataProgress(65536, 0)
	stallDead := time.Now().Add(1500 * time.Millisecond)
	failedClosed := false
	for time.Now().Before(stallDead) {
		if tcpSess.PathInfo().State == session.PathStateStalled {
			_, _, selErr := pmIran.SelectBestPath()
			if selErr == ErrNoActivePath {
				failedClosed = true
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !failedClosed {
		t.Fatalf("expected ErrNoActivePath when tcp-tls stalled and wss-tls RealTraffic=false (wss RealTraffic must NEVER be bypassed)")
	}

	// Owner explicitly authorizes wss-tls for real traffic -> immediate failover over WebSocket-over-mTLS!
	if _, err := pmIran.SetTransport(transport.CarrierWSS, nil, &transport.EligibleScopes{
		HealthCheck: true,
		RealTraffic: true,
	}, nil, "owner-test"); err != nil {
		t.Fatalf("SetTransport wss real_traffic: %v", err)
	}

	selSess, selInfo, err := pmIran.SelectBestPath()
	if err != nil || selSess == nil || selInfo.Carrier != transport.CarrierWSS {
		t.Fatalf("expected immediate failover to wss-tls once authorized, got info=%+v err=%v", selInfo, err)
	}
	verifyEchoRoundTrip(t, ingress.Addr().String(), "wss-carrier-failover-roundtrip-ok")
}

func TestPathManagerPinDrainAndDisableByPolicy(t *testing.T) {
	backendAddr, closeBackend := startEchoBackend(t)
	defer closeBackend()

	pol := policy.DefaultPolicyConfig()
	wssSpec := pol.Transports[transport.CarrierWSS]
	wssSpec.Enabled = true
	wssSpec.EligibleFor = transport.EligibleScopes{HealthCheck: true, RealTraffic: true, LoadBalancing: true}
	pol.Transports[transport.CarrierWSS] = wssSpec

	cfg := ManagerConfig{
		MaxWarmPaths:      4,
		DialTimeout:       2 * time.Second,
		HealthyResetAfter: 250 * time.Millisecond,
		Policy:            &pol,
		SessionConfig: session.Config{
			HandshakeTimeout:  3 * time.Second,
			HeartbeatInterval: 35 * time.Millisecond,
			DegradedAfter:     700 * time.Millisecond,
			DeadTimeout:       2500 * time.Millisecond,
			StallTimeout:      150 * time.Millisecond,
			AdaptiveTimers:    false,
		},
		BackoffConfig: BackoffConfig{
			MinDelay:    50 * time.Millisecond,
			MaxDelay:    200 * time.Millisecond,
			Factor:      2.0,
			JitterRatio: 0.0,
		},
	}

	pmIran, pmKh, cleanup := setupPairedManagers(t, cfg, cfg)
	defer cleanup()

	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		pmIran.Wait()
		pmKh.Wait()
	}()

	lnTCP, err := pmKh.StartListener(ctx, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("StartListener tcp-tls: %v", err)
	}
	lnWSS, err := pmKh.StartListener(ctx, "wss://127.0.0.1:0/ws")
	if err != nil {
		t.Fatalf("StartListener wss-tls: %v", err)
	}

	ingress, err := forwarder.StartIngress(ctx, pmIran, forwarder.MappingRule{
		ID:         "rule-pin-drain",
		Protocol:   "tcp",
		ListenAddr: "127.0.0.1:0",
		TargetAddr: backendAddr,
		Enabled:    true,
	})
	if err != nil {
		t.Fatalf("StartIngress: %v", err)
	}
	defer ingress.Close()

	_ = pmIran.StartConnector(ctx, lnTCP.Addr().String())
	wssTarget := fmt.Sprintf("wss://%s/ws", lnWSS.Addr().String())
	_ = pmIran.StartConnector(ctx, wssTarget)

	waitDead := time.Now().Add(5 * time.Second)
	var tcpID, wssID string
	var wssSess *session.Session
	for time.Now().Before(waitDead) {
		snap := pmIran.Snapshot()
		if len(snap.ActivePaths) == 2 {
			for _, p := range snap.ActivePaths {
				if p.Info.Carrier == transport.CarrierTCPTLS && p.Info.State == session.PathStateUp {
					tcpID = p.Info.PathID
				}
				if p.Info.Carrier == transport.CarrierWSS && p.Info.State == session.PathStateUp {
					wssID = p.Info.PathID
					if s, ok := pmIran.paths[wssID]; ok {
						wssSess = s.sess
					}
				}
			}
			if tcpID != "" && wssID != "" && wssSess != nil {
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	if tcpID == "" || wssID == "" {
		t.Fatalf("expected both paths UP; snap=%+v", pmIran.Snapshot())
	}

	// 1. Strict pin to wss-tls -> selects wss-tls, and stalling wss-tls returns ErrPinnedUnavailable
	if _, err := pmIran.SetPin("", transport.CarrierWSS, true, false, "test"); err != nil {
		t.Fatalf("SetPin: %v", err)
	}
	_, pInfo, err := pmIran.SelectBestPath()
	if err != nil || pInfo.PathID != wssID {
		t.Fatalf("expected pinned wss path %s, got info=%+v err=%v", wssID, pInfo, err)
	}
	wssSess.RecordDataProgress(65536, 0)
	pinDead := time.Now().Add(1200 * time.Millisecond)
	gotPinErr := false
	for time.Now().Before(pinDead) {
		if wssSess.PathInfo().State == session.PathStateStalled {
			if _, _, err := pmIran.SelectBestPath(); errors.Is(err, router.ErrPinnedUnavailable) {
				gotPinErr = true
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !gotPinErr {
		t.Fatalf("expected ErrPinnedUnavailable when strictly pinned wss-tls stalled")
	}

	// Clear stall on wssSess & unpin
	wssSess.RecordDataProgress(0, 65536)
	_, _ = pmIran.SetPin("", "", false, true, "test")
	waitUpDead := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(waitUpDead) {
		if wssSess.PathInfo().State == session.PathStateUp {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	// 2. Pin softly/unpin & test graceful Drain: pin tcpID -> open active echo stream -> unpin + drain tcpID!
	_, _ = pmIran.SetPin(tcpID, "", false, false, "test")
	streamConn, err := net.DialTimeout("tcp", ingress.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatalf("dial active stream on tcp path: %v", err)
	}
	defer streamConn.Close()
	_, _ = streamConn.Write([]byte("before-drain-"))

	buf1 := make([]byte, len("before-drain-"))
	if _, err := io.ReadFull(streamConn, buf1); err != nil || string(buf1) != "before-drain-" {
		t.Fatalf("first half echo failed: %q err=%v", string(buf1), err)
	}

	_, _ = pmIran.SetPin("", "", false, true, "test")
	if _, err := pmIran.SetDrain(tcpID, true, "test"); err != nil {
		t.Fatalf("SetDrain: %v", err)
	}

	// Existing stream on drained tcpID MUST stay alive and continue transferring!
	_, _ = streamConn.Write([]byte("after-drain"))
	buf2 := make([]byte, len("after-drain"))
	if _, err := io.ReadFull(streamConn, buf2); err != nil || string(buf2) != "after-drain" {
		t.Fatalf("existing stream interrupted during drain! got=%q err=%v", string(buf2), err)
	}

	// New flow selection MUST avoid drained tcpID and pick wssID!
	_, nextBest, err := pmIran.SelectBestPath()
	if err != nil || nextBest.PathID != wssID {
		t.Fatalf("expected new flow after drain to avoid %s and use %s, got %+v err=%v", tcpID, wssID, nextBest, err)
	}

	// 3. Disable wss-tls completely -> connector must close active session and enter DISABLED_BY_POLICY
	_, _ = pmIran.SetDrain(tcpID, false, "test")
	disabledBool := false
	if _, err := pmIran.SetTransport(transport.CarrierWSS, &disabledBool, &transport.EligibleScopes{}, nil, "test"); err != nil {
		t.Fatalf("disable wss-tls: %v", err)
	}

	disDead := time.Now().Add(2500 * time.Millisecond)
	sawDisabled := false
	for time.Now().Before(disDead) {
		snap := pmIran.Snapshot()
		for _, c := range snap.Connectors {
			if strings.HasPrefix(c.TargetAddr, "wss://") && c.State == ConnectorDisabled {
				sawDisabled = true
				break
			}
		}
		if sawDisabled {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !sawDisabled {
		t.Fatalf("expected wss connector to enter DISABLED_BY_POLICY; snap=%+v", pmIran.Snapshot())
	}
}

func TestPathManagerIPv6DualCarrierAndConcurrentTCPUDP(t *testing.T) {
	probeV6, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skip("IPv6 loopback [::1] unavailable on this host")
	}
	_ = probeV6.Close()

	// 1. TCP PROXY v2 backend on IPv4 loopback + UDP echo backend on IPv6 loopback
	ppBackend, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen ppBackend: %v", err)
	}
	defer ppBackend.Close()

	srcSeenCh := make(chan netip.AddrPort, 8)
	go func() {
		for {
			c, aerr := ppBackend.Accept()
			if aerr != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				parsed, perr := forwarder.ReadProxyV2Header(conn)
				if perr != nil {
					return
				}
				srcSeenCh <- parsed.Src
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()

	udpBackend, err := net.ListenPacket("udp6", "[::1]:0")
	if err != nil {
		t.Fatalf("listenPacket udp6 backend: %v", err)
	}
	defer udpBackend.Close()
	go func() {
		buf := make([]byte, forwarder.MaxUDPDatagramSize)
		for {
			n, addr, rerr := udpBackend.ReadFrom(buf)
			if rerr != nil {
				return
			}
			_, _ = udpBackend.WriteTo(buf[:n], addr)
		}
	}()

	pol := policy.DefaultPolicyConfig()
	wssSpec := pol.Transports[transport.CarrierWSS]
	wssSpec.Enabled = true
	wssSpec.EligibleFor = transport.EligibleScopes{HealthCheck: true, RealTraffic: true}
	pol.Transports[transport.CarrierWSS] = wssSpec

	cfg := ManagerConfig{
		MaxWarmPaths:      4,
		DialTimeout:       3 * time.Second,
		HealthyResetAfter: 250 * time.Millisecond,
		Policy:            &pol,
		SessionConfig: session.Config{
			HandshakeTimeout:  3 * time.Second,
			HeartbeatInterval: 40 * time.Millisecond,
			DegradedAfter:     700 * time.Millisecond,
			DeadTimeout:       2500 * time.Millisecond,
			AdaptiveTimers:    false,
		},
		BackoffConfig: DefaultBackoffConfig(),
	}
	pmIran, pmKh, cleanup := setupPairedManagers(t, cfg, cfg)
	defer cleanup()

	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		pmIran.Wait()
		pmKh.Wait()
	}()

	lnTCPv6, err := pmKh.StartListener(ctx, "[::1]:0")
	if err != nil {
		t.Fatalf("StartListener IPv6 tcp-tls: %v", err)
	}
	lnWSSv6, err := pmKh.StartListener(ctx, "wss://[::1]:0/ws")
	if err != nil {
		t.Fatalf("StartListener IPv6 wss-tls: %v", err)
	}

	_ = pmIran.StartConnector(ctx, lnTCPv6.Addr().String())
	_ = pmIran.StartConnector(ctx, fmt.Sprintf("wss://%s/ws", lnWSSv6.Addr().String()))

	if err := pmIran.WaitForPath(ctx); err != nil {
		t.Fatalf("WaitForPath IPv6 failed: %v", err)
	}

	tcpIn, err := forwarder.StartIngress(ctx, pmIran, forwarder.MappingRule{
		ID:            "v6-ppv2-tcp",
		Protocol:      forwarder.ProtoTCP,
		ListenAddr:    "[::1]:0",
		TargetAddr:    ppBackend.Addr().String(),
		ProxyProtocol: forwarder.ProxyProtocolV2,
		Enabled:       true,
	})
	if err != nil {
		t.Fatalf("StartIngress tcp6+ppv2: %v", err)
	}
	defer tcpIn.Close()

	udpIn, err := forwarder.StartIngress(ctx, pmIran, forwarder.MappingRule{
		ID:         "v6-udp",
		Protocol:   forwarder.ProtoUDP,
		ListenAddr: "[::1]:0",
		TargetAddr: udpBackend.LocalAddr().String(),
		Enabled:    true,
	})
	if err != nil {
		t.Fatalf("StartIngress udp6: %v", err)
	}
	defer udpIn.Close()

	var wg sync.WaitGroup
	wg.Add(2)

	// Concurrent IPv6 TCP -> IPv4 PROXY v2 backend
	go func() {
		defer wg.Done()
		c, cerr := net.DialTimeout("tcp6", tcpIn.Addr().String(), 3*time.Second)
		if cerr != nil {
			t.Errorf("dial tcp6 ingress: %v", cerr)
			return
		}
		defer c.Close()

		want := []byte("ipv6-ppv2-echo")
		if _, werr := c.Write(want); werr != nil {
			t.Errorf("write tcp6: %v", werr)
			return
		}
		got := make([]byte, len(want))
		if _, rerr := io.ReadFull(c, got); rerr != nil || !bytes.Equal(got, want) {
			t.Errorf("tcp6 ppv2 echo failed: got=%q err=%v", string(got), rerr)
			return
		}
		select {
		case src := <-srcSeenCh:
			wantSrc := netip.MustParseAddrPort(c.LocalAddr().String())
			if src != netip.AddrPortFrom(wantSrc.Addr().WithZone("").Unmap(), wantSrc.Port()) {
				t.Errorf("PROXY v2 IPv6 client mismatch: got %v want %v", src, wantSrc)
			}
		case <-time.After(3 * time.Second):
			t.Errorf("timed out waiting for PROXY v2 client identity")
		}
	}()

	// Concurrent IPv6 UDP -> IPv6 UDP backend
	go func() {
		defer wg.Done()
		uc, uerr := net.DialTimeout("udp6", udpIn.Addr().String(), 3*time.Second)
		if uerr != nil {
			t.Errorf("dial udp6 ingress: %v", uerr)
			return
		}
		defer uc.Close()
		buf := make([]byte, 256)
		for i := 0; i < 6; i++ {
			msg := []byte(fmt.Sprintf("ipv6-udp-pkt-%d", i))
			if _, werr := uc.Write(msg); werr != nil {
				t.Errorf("udp6 write #%d: %v", i, werr)
				return
			}
			_ = uc.SetReadDeadline(time.Now().Add(3 * time.Second))
			n, rerr := uc.Read(buf)
			if rerr != nil || !bytes.Equal(buf[:n], msg) {
				t.Errorf("udp6 echo #%d failed: got=%q err=%v", i, string(buf[:n]), rerr)
				return
			}
		}
	}()

	wg.Wait()
}

func TestPathManagerConnectionPoolAndPerfProfile(t *testing.T) {
	backendLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen backend: %v", err)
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

	srvCfg := ManagerConfig{
		MaxWarmPaths:      10,
		DialTimeout:       3 * time.Second,
		HealthyResetAfter: 300 * time.Millisecond,
		PerfProfile:       perf.ProfileHighThroughput,
		SessionConfig: session.Config{
			PerfProfile:       perf.ProfileHighThroughput,
			HandshakeTimeout:  3 * time.Second,
			HeartbeatInterval: 40 * time.Millisecond,
			DegradedAfter:     700 * time.Millisecond,
			DeadTimeout:       2500 * time.Millisecond,
			AdaptiveTimers:    false,
		},
		BackoffConfig: DefaultBackoffConfig(),
	}
	cliCfg := srvCfg
	cliCfg.MaxWarmPaths = 0 // Verify withDefaults auto-sizes for PoolSize=3
	cliCfg.PoolSize = 3

	pmIran, pmKh, cleanup := setupPairedManagers(t, cliCfg, srvCfg)
	defer cleanup()

	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		pmIran.Wait()
		pmKh.Wait()
	}()

	ln, err := pmKh.StartListener(ctx, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("StartListener: %v", err)
	}
	if err := pmIran.StartConnector(ctx, ln.Addr().String()); err != nil {
		t.Fatalf("StartConnector pooled: %v", err)
	}

	deadline := time.Now().Add(5 * time.Second)
	var snap ManagerSnapshot
	for time.Now().Before(deadline) {
		snap = pmIran.Snapshot()
		connected := 0
		for _, c := range snap.Connectors {
			if c.State == ConnectorConnected {
				connected++
			}
		}
		if len(snap.ActivePaths) == 3 && connected == 3 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if snap.MaxWarmPaths < 6 {
		t.Fatalf("expected auto-adjusted MaxWarmPaths >= 6 for pool=3, got %d", snap.MaxWarmPaths)
	}
	if len(snap.ActivePaths) != 3 || len(snap.Connectors) != 3 {
		t.Fatalf("expected 3 pooled active paths and 3 connectors, got paths=%d connectors=%d",
			len(snap.ActivePaths), len(snap.Connectors))
	}

	// Verify Router distributes flows across all 3 pooled slots cleanly
	seenIDs := make(map[string]int)
	for i := 0; i < 9; i++ {
		_, pInfo, err := pmIran.SelectBestPath()
		if err != nil {
			t.Fatalf("SelectBestPath #%d: %v", i, err)
		}
		seenIDs[pInfo.PathID]++
	}
	if len(seenIDs) != 3 {
		t.Fatalf("expected flows distributed across all 3 pooled paths, got %+v", seenIDs)
	}

	// Verify bulk echo forwarding works under ProfileHighThroughput
	ingress, err := forwarder.StartIngressWithOptions(ctx, pmIran, forwarder.MappingRule{
		ID:         "pool-echo",
		Protocol:   forwarder.ProtoTCP,
		ListenAddr: "127.0.0.1:0",
		TargetAddr: backendLn.Addr().String(),
		Enabled:    true,
	}, forwarder.IngressOptions{PerfProfile: perf.ProfileHighThroughput})
	if err != nil {
		t.Fatalf("StartIngressWithOptions: %v", err)
	}
	defer ingress.Close()

	payload := bytes.Repeat([]byte("POOL_HT_DATA_"), 8192)
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			conn, derr := net.DialTimeout("tcp", ingress.Addr().String(), 3*time.Second)
			if derr != nil {
				t.Errorf("dial ingress: %v", derr)
				return
			}
			defer conn.Close()
			if _, werr := conn.Write(payload); werr != nil {
				t.Errorf("write payload: %v", werr)
				return
			}
			got := make([]byte, len(payload))
			if _, rerr := io.ReadFull(conn, got); rerr != nil || !bytes.Equal(got, payload) {
				t.Errorf("echo mismatch len=%d err=%v", len(got), rerr)
			}
		}()
	}
	wg.Wait()
}

func TestPathManagerTripleCarrierFailoverWithQUIC(t *testing.T) {
	backendAddr, closeBackend := startEchoBackend(t)
	defer closeBackend()

	// Policy: tcp-tls + wss-tls eligible; quic enabled for health checks only initially (RealTraffic=false).
	pol := policy.DefaultPolicyConfig()
	wssSpec := pol.Transports[transport.CarrierWSS]
	wssSpec.Enabled = true
	wssSpec.EligibleFor = transport.EligibleScopes{HealthCheck: true, RealTraffic: true}
	pol.Transports[transport.CarrierWSS] = wssSpec

	quicSpec := pol.Transports[transport.CarrierQUIC]
	quicSpec.Enabled = true
	quicSpec.EligibleFor = transport.EligibleScopes{HealthCheck: true, RealTraffic: false}
	pol.Transports[transport.CarrierQUIC] = quicSpec

	cfgIran := ManagerConfig{
		MaxWarmPaths:      6,
		DialTimeout:       3 * time.Second,
		HealthyResetAfter: 250 * time.Millisecond,
		Policy:            &pol,
		SessionConfig: session.Config{
			HandshakeTimeout:  4 * time.Second,
			HeartbeatInterval: 40 * time.Millisecond,
			DegradedAfter:     700 * time.Millisecond,
			DeadTimeout:       2500 * time.Millisecond,
			StallTimeout:      160 * time.Millisecond,
			AdaptiveTimers:    false,
		},
		BackoffConfig: BackoffConfig{
			MinDelay:    50 * time.Millisecond,
			MaxDelay:    200 * time.Millisecond,
			Factor:      2.0,
			JitterRatio: 0.0,
		},
	}
	cfgKh := cfgIran
	cfgKh.Policy = nil

	pmIran, pmKh, cleanup := setupPairedManagers(t, cfgIran, cfgKh)
	defer cleanup()

	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		pmIran.Wait()
		pmKh.Wait()
	}()

	lnTCP, err := pmKh.StartListener(ctx, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("StartListener tcp-tls: %v", err)
	}
	lnWSS, err := pmKh.StartListener(ctx, "wss://127.0.0.1:0/ws")
	if err != nil {
		t.Fatalf("StartListener wss-tls: %v", err)
	}
	lnQUIC, err := pmKh.StartListener(ctx, "quic://127.0.0.1:0")
	if err != nil {
		t.Fatalf("StartListener quic: %v", err)
	}

	ingress, err := forwarder.StartIngress(ctx, pmIran, forwarder.MappingRule{
		ID:         "rule-triple-carrier",
		Protocol:   "tcp",
		ListenAddr: "127.0.0.1:0",
		TargetAddr: backendAddr,
		Enabled:    true,
	})
	if err != nil {
		t.Fatalf("StartIngress: %v", err)
	}
	defer ingress.Close()

	if err := pmIran.StartConnector(ctx, lnTCP.Addr().String()); err != nil {
		t.Fatalf("StartConnector tcp-tls: %v", err)
	}
	if err := pmIran.StartConnector(ctx, fmt.Sprintf("wss://%s/ws", lnWSS.Addr().String())); err != nil {
		t.Fatalf("StartConnector wss-tls: %v", err)
	}
	if err := pmIran.StartConnector(ctx, fmt.Sprintf("quic://%s", lnQUIC.Addr().String())); err != nil {
		t.Fatalf("StartConnector quic: %v", err)
	}

	waitDead := time.Now().Add(6 * time.Second)
	var tcpSess, wssSess *session.Session
	var quicPathID string
	for time.Now().Before(waitDead) {
		snap := pmIran.Snapshot()
		if len(snap.ActivePaths) == 3 {
			for _, p := range snap.ActivePaths {
				if p.Info.State != session.PathStateUp {
					continue
				}
				switch p.Info.Carrier {
				case transport.CarrierTCPTLS:
					if s, ok := pmIran.paths[p.Info.PathID]; ok {
						tcpSess = s.sess
					}
				case transport.CarrierWSS:
					if s, ok := pmIran.paths[p.Info.PathID]; ok {
						wssSess = s.sess
					}
				case transport.CarrierQUIC:
					quicPathID = p.Info.PathID
				}
			}
			if tcpSess != nil && wssSess != nil && quicPathID != "" {
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	if tcpSess == nil || wssSess == nil || quicPathID == "" {
		t.Fatalf("expected all 3 carriers (tcp-tls, wss-tls, quic) UP; snap=%+v", pmIran.Snapshot())
	}

	// 1. Stall tcp-tls & wss-tls -> quic RealTraffic=false MUST fail closed!
	tcpSess.RecordDataProgress(65536, 0)
	wssSess.RecordDataProgress(65536, 0)
	stallDead := time.Now().Add(1500 * time.Millisecond)
	failedClosed := false
	for time.Now().Before(stallDead) {
		if tcpSess.PathInfo().State == session.PathStateStalled && wssSess.PathInfo().State == session.PathStateStalled {
			if _, _, selErr := pmIran.SelectBestPath(); selErr == ErrNoActivePath {
				failedClosed = true
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !failedClosed {
		t.Fatalf("expected ErrNoActivePath when tcp-tls & wss-tls stalled and quic RealTraffic=false")
	}

	// 2. Owner enables quic for real traffic -> immediate failover to native QUIC carrier!
	if _, err := pmIran.SetTransport(transport.CarrierQUIC, nil, &transport.EligibleScopes{
		HealthCheck: true,
		RealTraffic: true,
	}, nil, "owner-test"); err != nil {
		t.Fatalf("SetTransport quic real_traffic: %v", err)
	}

	selSess, selInfo, err := pmIran.SelectBestPath()
	if err != nil || selSess == nil || selInfo.Carrier != transport.CarrierQUIC {
		t.Fatalf("expected immediate failover to quic carrier, got info=%+v err=%v", selInfo, err)
	}
	verifyEchoRoundTrip(t, ingress.Addr().String(), "quic-carrier-failover-roundtrip-ok")
}

func TestPathManagerDiscoveryLoopNonDisruptive(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}

	var curSeq uint64 = 10
	var mu sync.Mutex
	var tok string
	setToken := func(seq uint64, eps []string) {
		mu.Lock()
		defer mu.Unlock()
		var signErr error
		tok, signErr = discovery.SignAnnouncement(priv, discovery.Announcement{
			Seq:       seq,
			ExpiresAt: time.Now().Add(1 * time.Hour).Unix(),
			Endpoints: eps,
		})
		if signErr != nil {
			t.Fatalf("SignAnnouncement: %v", signErr)
		}
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		out := tok
		mu.Unlock()
		_, _ = w.Write([]byte(out + "\n"))
	}))
	defer srv.Close()

	cfgA := DefaultManagerConfig()
	cfgB := DefaultManagerConfig()
	cfgB.DiscoveryURL = srv.URL
	cfgB.DiscoveryPubKey = pub
	cfgB.DiscoveryInterval = 25 * time.Millisecond
	cfgB.DiscoveryHTTPClient = srv.Client()

	pmA, pmB, cleanup := setupPairedManagers(t, cfgA, cfgB)
	defer cleanup()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	lnPrimary, err := pmA.StartListener(ctx, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("StartListener primary: %v", err)
	}
	lnBackup, err := pmA.StartListener(ctx, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("StartListener backup: %v", err)
	}

	if err := pmB.StartConnector(ctx, lnPrimary.Addr().String()); err != nil {
		t.Fatalf("StartConnector primary: %v", err)
	}
	waitCtx, waitCancel := context.WithTimeout(ctx, 4*time.Second)
	defer waitCancel()
	if err := pmB.WaitForPath(waitCtx); err != nil {
		t.Fatalf("WaitForPath primary: %v", err)
	}

	initialSnap := pmB.Snapshot()
	if len(initialSnap.ActivePaths) == 0 {
		t.Fatalf("expected active primary path")
	}
	origPathID := initialSnap.ActivePaths[0].Info.PathID

	// Publish valid signed announcement pointing to backup endpoint.
	setToken(curSeq, []string{"tcp-tls://" + lnBackup.Addr().String()})
	pmB.StartDiscoveryLoop(ctx)

	deadline := time.Now().Add(4 * time.Second)
	sawBackup := false
	for time.Now().Before(deadline) {
		snap := pmB.Snapshot()
		foundOrig := false
		for _, p := range snap.ActivePaths {
			if p.Info.PathID == origPathID {
				foundOrig = true
			}
			if p.TargetAddr == "tcp-tls://"+lnBackup.Addr().String() {
				sawBackup = true
			}
		}
		if !foundOrig {
			t.Fatalf("discovery update disrupted existing active session %s", origPathID)
		}
		if sawBackup && len(pmB.DiscoveredTargets()) == 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !sawBackup {
		t.Fatalf("expected discovery loop to hot-connect backup path, got %+v", pmB.Snapshot())
	}

	// Verify stale lower-seq token is rejected cleanly.
	setToken(5, []string{"tcp-tls://127.0.0.1:1"})
	if err := pmB.RunDiscoveryOnce(ctx); err == nil {
		t.Fatalf("expected stale seq rollback error")
	}
}

func TestPathManagerStartRaceConnectorSelectsReachable(t *testing.T) {
	cfgA := DefaultManagerConfig()
	cfgB := DefaultManagerConfig()
	cfgB.DialRaceStagger = 40 * time.Millisecond
	cfgB.DialTimeout = 800 * time.Millisecond

	pmA, pmB, cleanup := setupPairedManagers(t, cfgA, cfgB)
	defer cleanup()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	lnLive, err := pmA.StartListener(ctx, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("StartListener: %v", err)
	}

	// Allocate an immediately closed port as a guaranteed dead first candidate.
	deadLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("dead listen: %v", err)
	}
	deadAddr := deadLn.Addr().String()
	_ = deadLn.Close()

	raceTarget := "tcp-tls://" + deadAddr + "|tcp-tls://" + lnLive.Addr().String()
	if err := pmB.StartConnector(ctx, raceTarget); err != nil {
		t.Fatalf("StartConnector race: %v", err)
	}

	waitCtx, waitCancel := context.WithTimeout(ctx, 4*time.Second)
	defer waitCancel()
	if err := pmB.WaitForPath(waitCtx); err != nil {
		t.Fatalf("WaitForPath race: %v", err)
	}

	snap := pmB.Snapshot()
	if len(snap.ActivePaths) != 1 || snap.ActivePaths[0].TargetAddr != "tcp-tls://"+lnLive.Addr().String() {
		t.Fatalf("expected winning raced target %q, got %+v", lnLive.Addr().String(), snap.ActivePaths)
	}
}

package api

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"raah-daro/internal/core"
	"raah-daro/internal/forwarder"
	"raah-daro/internal/identity"
	"raah-daro/internal/logs"
	"raah-daro/internal/peer"
	"raah-daro/internal/policy"
	"raah-daro/internal/session"
	"raah-daro/internal/transport"
)

func TestAPIServerAndClientLifecycle(t *testing.T) {
	dirA, _ := os.MkdirTemp("", "rd-api-a-*")
	defer os.RemoveAll(dirA)
	dirB, _ := os.MkdirTemp("", "rd-api-b-*")
	defer os.RemoveAll(dirB)

	idA, _ := identity.GenerateIdentity("primary")
	idB, _ := identity.GenerateIdentity("secondary")

	peersA, _ := peer.NewStore(dirA)
	peersB, _ := peer.NewStore(dirB)
	_ = peersA.AddOrUpdatePeer(&peer.Peer{
		NodeID: idB.NodeID, Fingerprint: idB.Fingerprint, Role: idB.Role, Status: "paired",
	})
	_ = peersB.AddOrUpdatePeer(&peer.Peer{
		NodeID: idA.NodeID, Fingerprint: idA.Fingerprint, Role: idA.Role, Status: "paired",
	})

	mapsA, _ := forwarder.NewMapStore(dirA)

	// Start backend TCP echo server
	echoLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("echo listen: %v", err)
	}
	defer echoLn.Close()
	go func() {
		for {
			c, err := echoLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()

	cfg := core.ManagerConfig{
		MaxWarmPaths:      4,
		DialTimeout:       2 * time.Second,
		HealthyResetAfter: 200 * time.Millisecond,
		SessionConfig: session.Config{
			HandshakeTimeout:  2 * time.Second,
			HeartbeatInterval: 40 * time.Millisecond,
			DeadTimeout:       300 * time.Millisecond,
		},
		BackoffConfig: core.BackoffConfig{
			MinDelay:    50 * time.Millisecond,
			MaxDelay:    200 * time.Millisecond,
			Factor:      2.0,
			JitterRatio: 0.0,
		},
	}

	pmA, _ := core.NewPathManager(idA, peersA, cfg)
	pmB, _ := core.NewPathManager(idB, peersB, cfg)

	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		pmA.Wait()
		pmB.Wait()
	}()

	lnB, err := pmB.StartListener(ctx, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("StartListener B: %v", err)
	}
	if err := pmA.StartConnector(ctx, lnB.Addr().String()); err != nil {
		t.Fatalf("StartConnector A: %v", err)
	}

	waitCtx, waitCancel := context.WithTimeout(ctx, 3*time.Second)
	defer waitCancel()
	if err := pmA.WaitForPath(waitCtx); err != nil {
		t.Fatalf("WaitForPath A: %v", err)
	}

	rule, err := mapsA.AddRule("127.0.0.1:0", echoLn.Addr().String())
	if err != nil {
		t.Fatalf("AddRule: %v", err)
	}
	il, err := forwarder.StartIngress(ctx, pmA, *rule)
	if err != nil {
		t.Fatalf("StartIngress: %v", err)
	}
	defer il.Close()

	// Send traffic to populate live stats
	tc, err := net.DialTimeout("tcp", il.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatalf("dial ingress: %v", err)
	}
	_, _ = tc.Write([]byte("api-stats-check"))
	reply := make([]byte, len("api-stats-check"))
	if _, err := io.ReadFull(tc, reply); err != nil {
		t.Fatalf("read reply: %v", err)
	}
	_ = tc.Close()

	logger, err := logs.NewLogger(logs.Config{Dir: filepath.Join(dirA, "logs")})
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	logger.Infof("api-test", "session started bot_token=123456:SuperSecretValueForTest012345")
	_ = logger.Close()

	sockPath := SocketPath(dirA)
	srv, err := NewServer(ServerConfig{
		SocketPath:  sockPath,
		DataDir:     dirA,
		LogFilePath: logs.LogFilePath(dirA),
		Version:     "test-slice7",
		Identity:    idA,
		PeerStore:   peersA,
		MapStore:    mapsA,
		PathManager: pmA,
		IngressProvider: func() []*forwarder.IngressListener {
			return []*forwarder.IngressListener{il}
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	if err := srv.Start(); err != nil {
		t.Fatalf("Server.Start: %v", err)
	}
	defer func() {
		shCtx, shCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer shCancel()
		_ = srv.Shutdown(shCtx)
	}()

	if runtime.GOOS != "windows" {
		info, err := os.Stat(sockPath)
		if err != nil {
			t.Fatalf("stat socket: %v", err)
		}
		if perm := info.Mode().Perm(); perm != 0600 {
			t.Fatalf("expected 0600 permissions on unix socket, got %o", perm)
		}
	}

	cli := NewClient(sockPath)

	// 1. Verify GetStatus (poll briefly until async Relay completes EOF cleanup and updates byte totals)
	var st *StatusResponse
	statDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(statDeadline) {
		st, err = cli.GetStatus(ctx)
		if err != nil {
			t.Fatalf("GetStatus: %v", err)
		}
		if st.Totals.BytesSent > 0 && st.Totals.BytesReceived > 0 && st.Totals.ActiveStreams == 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !st.DaemonRunning || st.NodeID != idA.NodeID || st.ActivePathsCount != 1 {
		t.Fatalf("unexpected status: %+v", st)
	}
	if st.BestPathID == "" || st.BestPathScore <= 0 || st.PathStates["UP"]+st.PathStates["DEGRADED"] != 1 {
		t.Fatalf("expected live BestPathID, BestPathScore > 0, and healthy PathStates in status, got %+v", st)
	}
	if st.Totals.TotalStreams < 1 || st.Totals.BytesSent == 0 || st.Totals.BytesReceived == 0 {
		t.Fatalf("expected non-zero forwarder stats, got %+v", st.Totals)
	}

	// 2. Verify GetPaths
	pathsResp, err := cli.GetPaths(ctx)
	if err != nil {
		t.Fatalf("GetPaths: %v", err)
	}
	if len(pathsResp.ActivePaths) != 1 || pathsResp.ActivePaths[0].Stale || pathsResp.ActivePaths[0].Info.Score <= 0 {
		t.Fatalf("unexpected paths response: %+v", pathsResp)
	}

	// 3. Verify GetMappings
	mapsResp, err := cli.GetMappings(ctx)
	if err != nil {
		t.Fatalf("GetMappings: %v", err)
	}
	if len(mapsResp.Mappings) != 1 || !mapsResp.Mappings[0].Bound {
		t.Fatalf("unexpected mappings response: %+v", mapsResp)
	}

	// 3b. Verify Policy, Mode, Pin, Drain & Transport APIs
	polResp, err := cli.GetPolicy(ctx)
	if err != nil {
		t.Fatalf("GetPolicy: %v", err)
	}
	if polResp.Policy.Mode != policy.ModeQuality {
		t.Fatalf("expected default quality mode, got %s", polResp.Policy.Mode)
	}

	trResp, err := cli.GetTransports(ctx)
	if err != nil {
		t.Fatalf("GetTransports: %v", err)
	}
	if len(trResp.Transports) < 2 {
		t.Fatalf("expected >= 2 transports (tcp-tls, wss-tls), got %d", len(trResp.Transports))
	}

	wssEnabled := true
	trUpd, err := cli.UpdateTransport(ctx, TransportUpdateRequest{
		Name:    transport.CarrierWSS,
		Enabled: &wssEnabled,
		EligibleFor: &transport.EligibleScopes{
			HealthCheck: true,
			RealTraffic: true,
		},
	})
	if err != nil {
		t.Fatalf("UpdateTransport: %v", err)
	}
	foundEnabledWSS := false
	for _, entry := range trUpd.Transports {
		if entry.Spec.Name == transport.CarrierWSS && entry.Spec.Enabled && entry.Spec.EligibleFor.RealTraffic {
			foundEnabledWSS = true
		}
	}
	if !foundEnabledWSS {
		t.Fatalf("expected wss-tls updated via API, got %+v", trUpd.Transports)
	}

	for _, on := range []bool{false, true} {
		updated, err := cli.UpdateTransport(ctx, TransportUpdateRequest{Name: transport.CarrierWSS, Enabled: &on})
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, entry := range updated.Transports {
			if entry.Spec.Name == transport.CarrierWSS {
				found = true
				if entry.DisplayName != "WebSocket TLS (CDN)" || entry.Spec.Enabled != on || entry.Spec.EligibleFor.RealTraffic != on || !entry.Spec.EligibleFor.HealthCheck {
					t.Fatalf("unexpected toggle %+v", entry)
				}
			}
		}
		if !found {
			t.Fatal("missing WSS")
		}
	}
	pinResp, err := cli.SetPolicyPin(ctx, PolicyPinRequest{Carrier: transport.CarrierTCPTLS, Strict: true})
	if err != nil || pinResp.Policy.Mode != policy.ModePinned || !pinResp.Policy.PinnedStrict {
		t.Fatalf("SetPolicyPin failed: resp=%+v err=%v", pinResp, err)
	}
	unpinResp, err := cli.SetPolicyPin(ctx, PolicyPinRequest{Unpin: true})
	if err != nil || unpinResp.Policy.Mode != policy.ModeQuality {
		t.Fatalf("SetPolicyPin(unpin) failed: resp=%+v err=%v", unpinResp, err)
	}

	modeResp, err := cli.SetPolicyMode(ctx, policy.ModeFailoverOnly)
	if err != nil || modeResp.Policy.Mode != policy.ModeFailoverOnly {
		t.Fatalf("SetPolicyMode failed: resp=%+v err=%v", modeResp, err)
	}
	_, _ = cli.SetPolicyMode(ctx, policy.ModeQuality)

	pathID := pathsResp.ActivePaths[0].Info.PathID
	drainResp, err := cli.SetPathDrain(ctx, pathID, true)
	if err != nil || !drainResp.Policy.IsDrained(pathID) {
		t.Fatalf("SetPathDrain(true) failed: resp=%+v err=%v", drainResp, err)
	}
	undrainResp, err := cli.SetPathDrain(ctx, pathID, false)
	if err != nil || undrainResp.Policy.IsDrained(pathID) {
		t.Fatalf("SetPathDrain(false) failed: resp=%+v err=%v", undrainResp, err)
	}

	// 3c. Verify Phase 5 endpoints: GetEvents, GetLogs (secret redacted), GetDoctor, GetMetrics
	evResp, err := cli.GetEvents(ctx, 0, 50)
	if err != nil {
		t.Fatalf("GetEvents: %v", err)
	}
	if !evResp.PeerReachable || evResp.LastPeerSeenAt == nil || len(evResp.Events) == 0 {
		t.Fatalf("expected reachable peer and initial path_up event, got %+v", evResp)
	}

	logsResp, err := cli.GetLogs(ctx, 20)
	if err != nil {
		t.Fatalf("GetLogs: %v", err)
	}
	if logsResp.Count == 0 || strings.Contains(logsResp.Entries[0].Message, "SuperSecretValueForTest012345") {
		t.Fatalf("unexpected or unredacted log response: %+v", logsResp)
	}

	docResp, err := cli.GetDoctor(ctx)
	if err != nil {
		t.Fatalf("GetDoctor: %v", err)
	}
	if docResp.OverallStatus != "PASS" || docResp.FailCount != 0 {
		t.Fatalf("unexpected doctor response: %+v", docResp)
	}

	promBody, err := cli.GetMetrics(ctx)
	if err != nil {
		t.Fatalf("GetMetrics: %v", err)
	}
	if !strings.Contains(promBody, "raah_daro_up{") || !strings.Contains(promBody, "raah_daro_path_score{") {
		t.Fatalf("unexpected prometheus metrics payload:\n%s", promBody)
	}

	// 4. Verify immediate revocation via RemovePeer and transition to PeerReachable=false
	rmResp, err := cli.RemovePeer(ctx, idB.NodeID)
	if err != nil {
		t.Fatalf("RemovePeer: %v", err)
	}
	if !rmResp.Removed || rmResp.DisconnectedSessions != 1 {
		t.Fatalf("expected Removed=true and DisconnectedSessions=1, got %+v", rmResp)
	}
	if len(peersA.ListPeers()) != 0 {
		t.Fatalf("expected peer removed from store")
	}
	if len(pmA.Snapshot().ActivePaths) != 0 {
		t.Fatalf("expected active sessions for removed peer to terminate immediately")
	}

	evAfter, err := cli.GetEvents(ctx, evResp.LatestSeq, 20)
	if err != nil {
		t.Fatalf("GetEvents after RemovePeer: %v", err)
	}
	if evAfter.PeerReachable || evAfter.LastPeerSeenAt == nil || evAfter.UnreachableSince == nil {
		t.Fatalf("expected unreachable peer with LastPeerSeenAt & UnreachableSince after RemovePeer, got %+v", evAfter)
	}
	foundAllLost := false
	for _, ev := range evAfter.Events {
		if ev.Type == core.EventAllPathsLost {
			foundAllLost = true
		}
	}
	if !foundAllLost {
		t.Fatalf("expected EventAllPathsLost in events after last path removed, got %+v", evAfter.Events)
	}

	// 5. Verify Shutdown removes socket and client detects ErrDaemonNotRunning
	shCtx, shCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer shCancel()
	if err := srv.Shutdown(shCtx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if _, err := os.Stat(sockPath); !os.IsNotExist(err) {
		t.Fatalf("expected socket file removed after shutdown, stat err=%v", err)
	}
	if _, err := cli.GetStatus(context.Background()); !errors.Is(err, ErrDaemonNotRunning) {
		t.Fatalf("expected ErrDaemonNotRunning after shutdown, got %v", err)
	}
}

func TestAPIStaleSocketAndRegularFileSafety(t *testing.T) {
	dir, _ := os.MkdirTemp("", "rd-api-safe-*")
	defer os.RemoveAll(dir)

	id, _ := identity.GenerateIdentity("primary")
	peers, _ := peer.NewStore(dir)
	pm, _ := core.NewPathManager(id, peers, core.DefaultManagerConfig())

	// Create a regular file where socket would go -> Server.Start MUST refuse to delete it
	regFile := filepath.Join(dir, "not-a-socket")
	if err := os.WriteFile(regFile, []byte("precious"), 0600); err != nil {
		t.Fatalf("write regular file: %v", err)
	}

	srvBad, err := NewServer(ServerConfig{
		SocketPath:  regFile,
		Version:     "test",
		Identity:    id,
		PeerStore:   peers,
		PathManager: pm,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	if err := srvBad.Start(); err == nil {
		_ = srvBad.Shutdown(context.Background())
		t.Fatal("expected Start to refuse overwriting a regular non-socket file")
	}

	// Start a valid live socket, then check a second server refuses to hijack it
	sockPath := SocketPath(dir)
	srv1, _ := NewServer(ServerConfig{
		SocketPath:  sockPath,
		Version:     "test",
		Identity:    id,
		PeerStore:   peers,
		PathManager: pm,
	})
	if err := srv1.Start(); err != nil {
		t.Fatalf("srv1.Start: %v", err)
	}
	defer srv1.Shutdown(context.Background())

	srv2, _ := NewServer(ServerConfig{
		SocketPath:  sockPath,
		Version:     "test",
		Identity:    id,
		PeerStore:   peers,
		PathManager: pm,
	})
	if err := srv2.Start(); err == nil {
		_ = srv2.Shutdown(context.Background())
		t.Fatal("expected srv2.Start to fail when srv1 is actively listening")
	}
}

func TestAPIMappingAddRemoveHotHooks(t *testing.T) {
	dir, _ := os.MkdirTemp("", "rd-api-map-*")
	defer os.RemoveAll(dir)

	id, _ := identity.GenerateIdentity("primary")
	peers, _ := peer.NewStore(dir)
	maps, _ := forwarder.NewMapStore(dir)
	pm, _ := core.NewPathManager(id, peers, core.DefaultManagerConfig())

	var addedIDs []string
	var removedIDs []string
	sockPath := SocketPath(dir)
	srv, err := NewServer(ServerConfig{
		SocketPath:  sockPath,
		Version:     "test",
		Identity:    id,
		PeerStore:   peers,
		MapStore:    maps,
		PathManager: pm,
		OnMappingAdded: func(rule forwarder.MappingRule) error {
			addedIDs = append(addedIDs, rule.ID)
			return nil
		},
		OnMappingRemoved: func(ruleID string) error {
			removedIDs = append(removedIDs, ruleID)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	if err := srv.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer srv.Shutdown(context.Background())

	cli := NewClient(sockPath)
	ctx := context.Background()

	addRes, err := cli.AddMapping(ctx, MappingAddRequest{
		Protocol:      "tcp",
		ListenAddr:    "127.0.0.1:19450",
		TargetAddr:    "127.0.0.1:443",
		ProxyProtocol: "v2",
	})
	if err != nil {
		t.Fatalf("AddMapping: %v", err)
	}
	if !addRes.HotApplied || addRes.Rule == nil || len(addedIDs) != 1 || addedIDs[0] != addRes.Rule.ID {
		t.Fatalf("unexpected AddMapping response: %+v added=%v", addRes, addedIDs)
	}

	remRes, err := cli.RemoveMapping(ctx, addRes.Rule.ID)
	if err != nil {
		t.Fatalf("RemoveMapping: %v", err)
	}
	if !remRes.HotApplied || len(removedIDs) != 1 || removedIDs[0] != addRes.Rule.ID || remRes.MappingsCount != 0 {
		t.Fatalf("unexpected RemoveMapping response: %+v removed=%v", remRes, removedIDs)
	}
}

func TestAPIMappingBatchAddAndRollback(t *testing.T) {
	dir, _ := os.MkdirTemp("", "rd-api-batch-*")
	defer os.RemoveAll(dir)

	id, _ := identity.GenerateIdentity("primary")
	peers, _ := peer.NewStore(dir)
	maps, _ := forwarder.NewMapStore(dir)
	pm, _ := core.NewPathManager(id, peers, core.DefaultManagerConfig())

	var addedAddrs []string
	var removedIDs []string
	sockPath := SocketPath(dir)
	srv, err := NewServer(ServerConfig{
		SocketPath:  sockPath,
		Version:     "test",
		Identity:    id,
		PeerStore:   peers,
		MapStore:    maps,
		PathManager: pm,
		OnMappingAdded: func(rule forwarder.MappingRule) error {
			if rule.ListenAddr == "127.0.0.1:19454" {
				return errors.New("simulated bind failure on 19454")
			}
			addedAddrs = append(addedAddrs, rule.ListenAddr)
			return nil
		},
		OnMappingRemoved: func(ruleID string) error {
			removedIDs = append(removedIDs, ruleID)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	if err := srv.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer srv.Shutdown(context.Background())

	cli := NewClient(sockPath)
	ctx := context.Background()

	// 1. Atomic success batch of 2 rules
	batchRes, err := cli.AddMappingsBatch(ctx, MappingBatchAddRequest{
		Rules: []MappingAddRequest{
			{Protocol: "tcp", ListenAddr: "127.0.0.1:19451", TargetAddr: "127.0.0.1:443", ProxyProtocol: "v2"},
			{Protocol: "udp", ListenAddr: "127.0.0.1:19452", TargetAddr: "127.0.0.1:51820"},
		},
	})
	if err != nil {
		t.Fatalf("AddMappingsBatch success case failed: %v", err)
	}
	if !batchRes.HotApplied || batchRes.AddedCount != 2 || len(batchRes.Added) != 2 || batchRes.MappingsCount != 2 || len(addedAddrs) != 2 {
		t.Fatalf("unexpected AddMappingsBatch response: %+v added=%v", batchRes, addedAddrs)
	}

	// 2. Partial live bind failure MUST roll back earlier listener in batch AND store persistence
	_, err = cli.AddMappingsBatch(ctx, MappingBatchAddRequest{
		Rules: []MappingAddRequest{
			{Protocol: "tcp", ListenAddr: "127.0.0.1:19453", TargetAddr: "127.0.0.1:2053"},
			{Protocol: "tcp", ListenAddr: "127.0.0.1:19454", TargetAddr: "127.0.0.1:2083"},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "simulated bind failure") {
		t.Fatalf("expected bind failure error on partial batch failure, got %v", err)
	}
	if len(removedIDs) != 1 {
		t.Fatalf("expected rollback of first listener in failing batch, got removedIDs=%v", removedIDs)
	}
	if got := len(maps.ListRules()); got != 2 {
		t.Fatalf("expected MapStore count to remain 2 after atomic rollback, got %d", got)
	}

	// 3. Empty batch rejected cleanly
	if _, err := cli.AddMappingsBatch(ctx, MappingBatchAddRequest{}); err == nil {
		t.Fatal("expected error for empty rules batch")
	}
}

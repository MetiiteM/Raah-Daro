package main

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/http/pprof"
	"os"
	"os/signal"
	"path/filepath"
	"raah-daro/internal/managed"
	"strings"
	"sync"
	"syscall"
	"time"

	"raah-daro/internal/api"
	"raah-daro/internal/core"
	"raah-daro/internal/discovery"
	"raah-daro/internal/doctor"
	"raah-daro/internal/forwarder"
	"raah-daro/internal/logs"
	"raah-daro/internal/menu"
	"raah-daro/internal/panel"
	"raah-daro/internal/peer"
	"raah-daro/internal/perf"
	"raah-daro/internal/policy"
	"raah-daro/internal/session"
	"raah-daro/internal/setuplink"
	"raah-daro/internal/stealth"
	"raah-daro/internal/store"
	"raah-daro/internal/transport"
	"raah-daro/internal/transport/asymmetric"
	"raah-daro/internal/tunnels"
)

func runStatus(args []string) {
	if len(args) > 0 && (args[0] == "show" || args[0] == "list") {
		args = args[1:]
	}
	fs := flag.NewFlagSet("status", flag.ExitOnError)
	dataDir := fs.String("dir", defaultDataDir(), "Directory where identity and configuration are stored")
	sockPath := fs.String("socket", "", "Custom path to daemon Unix domain socket (optional)")
	asJSON := fs.Bool("json", false, "Output results in JSON format")

	_ = fs.Parse(args)

	sock := *sockPath
	if sock == "" {
		sock = api.SocketPath(*dataDir)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	client := api.NewClient(sock)
	liveStatus, err := client.GetStatus(ctx)
	if err == nil {
		if *asJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(liveStatus)
			return
		}

		fmt.Println("Raah-Daro Node Status (Live Daemon):")
		fmt.Printf("  Daemon:         RUNNING (uptime: %s)\n", (time.Duration(liveStatus.UptimeSeconds) * time.Second).String())
		fmt.Printf("  Version:        %s\n", liveStatus.Version)
		fmt.Printf("  Directory:      %s\n", *dataDir)
		fmt.Printf("  Local Socket:   %s\n", sock)
		fmt.Printf("  Node ID:        %s (%s)\n", liveStatus.NodeID, liveStatus.Role)
		fmt.Printf("  Fingerprint:    %s\n", liveStatus.Fingerprint)
		fmt.Printf("  Paired Peers:   %d\n", liveStatus.PeersCount)
		if len(liveStatus.Profiles) > 0 {
			fmt.Println("  Profiles:       " + doctor.ProfileSummary(liveStatus.Profiles))
		} else {
			fmt.Printf("  Port Mappings:  %d\n", liveStatus.MappingsCount)
			fmt.Printf("  Active Paths:   %d / %d (Connectors: %d)\n",
				liveStatus.ActivePathsCount, liveStatus.MaxWarmPaths, liveStatus.ConnectorsCount)
		}
		for _, p := range liveStatus.Profiles {
			fmt.Println(p.Text())
		}
		if len(liveStatus.Profiles) == 0 {
			if liveStatus.PeerReachable {
				if liveStatus.LastPeerSeenAt != nil {
					fmt.Printf("  Peer Status:    REACHABLE (last contact: %s)\n", liveStatus.LastPeerSeenAt.Format("2006-01-02 15:04:05 UTC"))
				} else {
					fmt.Println("  Peer Status:    REACHABLE")
				}
			} else if liveStatus.UnreachableSince != nil || liveStatus.LastPeerSeenAt != nil {
				sinceStr := "-"
				if liveStatus.UnreachableSince != nil {
					sinceStr = liveStatus.UnreachableSince.Format("2006-01-02 15:04:05 UTC")
				}
				lastStr := "-"
				if liveStatus.LastPeerSeenAt != nil {
					lastStr = liveStatus.LastPeerSeenAt.Format("2006-01-02 15:04:05 UTC")
				}
				fmt.Printf("  Peer Status:    UNREACHABLE since %s (last seen: %s — stale)\n", sinceStr, lastStr)
			} else {
				fmt.Println("  Peer Status:    WAITING (no peer connected yet)")
			}
		}
		if len(liveStatus.Profiles) == 0 {
			if liveStatus.RoutingMode != "" {
				fmt.Printf("  Routing Mode:   %s\n", liveStatus.RoutingMode)
			}
			if liveStatus.BestPathID != "" {
				fmt.Printf("  Best Path:      %s (score=%.1f/100)\n", liveStatus.BestPathID, liveStatus.BestPathScore)
			}
			if liveStatus.LastSwitchReason != "" {
				fmt.Printf("  Last Decision:  %s\n", liveStatus.LastSwitchReason)
			}
			if len(liveStatus.PathStates) > 0 {
				fmt.Printf("  Health States:  %v\n", liveStatus.PathStates)
			}
			fmt.Printf("  Streams:        active=%d total=%d\n",
				liveStatus.Totals.ActiveStreams, liveStatus.Totals.TotalStreams)
			fmt.Printf("  Traffic:        sent=%d bytes recv=%d bytes\n",
				liveStatus.Totals.BytesSent, liveStatus.Totals.BytesReceived)
			if liveStatus.Totals.PacketsSent > 0 || liveStatus.Totals.PacketsReceived > 0 || liveStatus.Totals.PacketsDropped > 0 {
				fmt.Printf("  UDP Datagrams:  sent=%d recv=%d dropped=%d\n",
					liveStatus.Totals.PacketsSent, liveStatus.Totals.PacketsReceived, liveStatus.Totals.PacketsDropped)
			}
		}
		fmt.Printf("  Observed At:    %s\n", liveStatus.ObservedAt.Format("2006-01-02 15:04:05 UTC"))
		return
	}

	if !errors.Is(err, api.ErrDaemonNotRunning) {
		exitWithError(*asJSON, 1, fmt.Sprintf("failed to query daemon status: %v", err))
	}

	if !store.Exists(*dataDir) {
		exitWithError(*asJSON, 1, fmt.Sprintf("no node identity found in %s. Run 'raah-daro init' first.", *dataDir))
	}

	id, err := store.LoadIdentity(*dataDir)
	if err != nil {
		exitWithError(*asJSON, 1, fmt.Sprintf("failed to load identity: %v", err))
	}

	peerStore, _ := peer.NewStore(*dataDir)
	peersCount := 0
	if peerStore != nil {
		peersCount = len(peerStore.ListPeers())
	}

	mapStore, _ := forwarder.NewMapStore(*dataDir)
	mapsCount := 0
	if mapStore != nil {
		mapsCount = len(mapStore.ListRules())
	}

	var offlineMode policy.Mode
	if polStore, pErr := policy.NewStore(*dataDir, ""); pErr == nil {
		offlineMode = polStore.Current().Mode
	}

	offlineResp := api.StatusResponse{
		DaemonRunning: false,
		Version:       Version,
		NodeID:        id.NodeID,
		Role:          id.Role,
		Fingerprint:   id.Fingerprint,
		PeersCount:    peersCount,
		MappingsCount: mapsCount,
		RoutingMode:   offlineMode,
		ObservedAt:    time.Now().UTC(),
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(offlineResp)
		return
	}

	fmt.Println("Raah-Daro Node Status (Offline):")
	fmt.Println("  Daemon:        STOPPED")
	fmt.Printf("  Version:       %s\n", Version)
	fmt.Printf("  Directory:     %s\n", *dataDir)
	fmt.Printf("  Node ID:       %s (%s)\n", id.NodeID, id.Role)
	fmt.Printf("  Fingerprint:   %s\n", id.Fingerprint)
	fmt.Printf("  Created:       %s\n", id.CreatedAt.Format("2006-01-02 15:04:05 UTC"))
	fmt.Printf("  Paired Peers:  %d\n", peersCount)
	fmt.Printf("  Port Mappings: %d\n", mapsCount)
	fmt.Printf("  Observed At:   %s\n", offlineResp.ObservedAt.Format("2006-01-02 15:04:05 UTC"))
}

func runPaths(args []string) {
	if len(args) > 0 && (args[0] == "list" || args[0] == "show") {
		args = args[1:]
	}
	fs := flag.NewFlagSet("paths", flag.ExitOnError)
	dataDir := fs.String("dir", defaultDataDir(), "Directory where node configuration is stored")
	sockPath := fs.String("socket", "", "Custom path to daemon Unix domain socket (optional)")
	asJSON := fs.Bool("json", false, "Output results in JSON format")

	_ = fs.Parse(args)

	sock := *sockPath
	if sock == "" {
		sock = api.SocketPath(*dataDir)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	resp, err := api.NewClient(sock).GetPaths(ctx)
	if err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(resp)
		return
	}

	fmt.Printf("Tunnel Paths for Node %s (%s) — Observed: %s\n",
		resp.NodeID, resp.Role, resp.ObservedAt.Format("2006-01-02 15:04:05 UTC"))
	fmt.Printf("  Active Paths: %d / %d (stale threshold: %.0fs)\n\n",
		len(resp.ActivePaths), resp.MaxWarmPaths, resp.StaleThresholdSec)

	if len(resp.ActivePaths) == 0 {
		fmt.Println("  No active paths connected.")
	} else {
		for i, p := range resp.ActivePaths {
			staleTag := ""
			if p.Stale {
				staleTag = " [STALE]"
			}
			carrier := p.Info.Carrier
			if carrier == "" {
				carrier = transport.CarrierTCPTLS
			}
			fmt.Printf("  [%d] %s (%s | carrier=%s)\n", i+1, p.Info.PathID, p.Direction, carrier)
			fmt.Printf("      State:   %s%s | Score: %.1f/100 | Remote: %s (%s)\n",
				p.Info.State, staleTag, p.Info.Score, p.Info.RemoteNodeID, p.Info.RemoteAddr)
			fmt.Printf("      Latency: rtt=%v ewma=%v jitter=%v | LastSeen: %.1fs ago\n",
				p.Info.LastRTT.Round(time.Microsecond),
				p.Info.EWMARTT.Round(time.Microsecond),
				p.Info.Jitter.Round(time.Microsecond),
				p.AgeSeconds)
			fmt.Printf("      Quality: loss=%.2f%% (tx=%.2f%% rx=%.2f%% retrans=%.2f%% burst=%.2f%%) | goodput=%.2f Mbps\n",
				p.Info.LossRate*100, p.Info.TxLossRate*100, p.Info.RxLossRate*100,
				p.Info.RetransRate*100, p.Info.BurstLoss*100, p.Info.GoodputBps/1e6)
			if p.Info.AdaptiveHeartbeat > 0 || p.Info.AdaptiveDeadAfter > 0 {
				fmt.Printf("      Timers:  adaptive_hb=%v adaptive_dead=%v\n",
					p.Info.AdaptiveHeartbeat.Round(time.Millisecond),
					p.Info.AdaptiveDeadAfter.Round(time.Millisecond))
			}
			if p.Info.OneWayDirection != "" || p.Info.Reason != "" {
				fmt.Printf("      Detail:  dir=%s reason=%q\n", p.Info.OneWayDirection, p.Info.Reason)
			}
		}
	}

	if len(resp.Connectors) > 0 {
		fmt.Printf("\nOutbound Connectors (%d):\n", len(resp.Connectors))
		for _, c := range resp.Connectors {
			extra := ""
			if c.NextRetryAt != nil {
				rem := time.Until(*c.NextRetryAt).Round(time.Millisecond)
				if rem < 0 {
					rem = 0
				}
				extra = fmt.Sprintf(" next_retry=%v", rem)
			}
			if c.LastError != "" {
				extra += fmt.Sprintf(" err=%q", c.LastError)
			}
			fmt.Printf("  -> %s | state=%s | attempts=%d%s\n",
				c.TargetAddr, c.State, c.Attempts, extra)
		}
	}
}

func runSpeedtest(args []string) {
	fs := flag.NewFlagSet("speedtest", flag.ExitOnError)
	dataDir := fs.String("dir", defaultDataDir(), "Node directory containing daemon socket")
	sockPath := fs.String("socket", "", "Custom path to daemon Unix domain socket (optional)")
	asJSON := fs.Bool("json", false, "Output results in JSON format")

	_ = fs.Parse(args)

	sock := *sockPath
	if sock == "" {
		sock = api.SocketPath(*dataDir)
	}

	client := api.NewClient(sock)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	statusResp, statusErr := client.GetStatus(ctx)
	pathsResp, pathsErr := client.GetPaths(ctx)

	if pathsErr != nil {
		exitWithError(*asJSON, 1, "failed to query daemon paths: "+pathsErr.Error())
	}

	type pathSpeedResult struct {
		PathID       string  `json:"path_id"`
		Carrier      string  `json:"carrier"`
		Direction    string  `json:"direction"`
		State        string  `json:"state"`
		RTTMs        float64 `json:"rtt_ms"`
		JitterMs     float64 `json:"jitter_ms"`
		LossPercent  float64 `json:"loss_percent"`
		GoodputMbps  float64 `json:"goodput_mbps"`
		EstBandwidth float64 `json:"est_bandwidth_mbps"`
	}

	results := make([]pathSpeedResult, 0, len(pathsResp.ActivePaths))
	var bestRTT float64 = -1
	var bestCarrier string
	var totalJitter float64
	var maxGoodput float64
	var totalLoss float64

	for _, p := range pathsResp.ActivePaths {
		rttMs := float64(p.Info.LastRTT.Microseconds()) / 1000.0
		if rttMs <= 0 && p.Info.EWMARTT > 0 {
			rttMs = float64(p.Info.EWMARTT.Microseconds()) / 1000.0
		}
		jitterMs := float64(p.Info.Jitter.Microseconds()) / 1000.0
		lossPct := p.Info.LossRate * 100.0
		goodputMbps := p.Info.GoodputBps / 1e6

		estBw := 0.0
		if rttMs > 0 {
			estBw = 16.77 / (rttMs / 1000.0)
			if lossPct > 0 {
				mathisMbps := (1460.0 * 8.0) / ((rttMs / 1000.0) * math.Sqrt(p.Info.LossRate)) / 1e6
				if mathisMbps < estBw {
					estBw = mathisMbps
				}
			}
			if estBw > 1000 {
				estBw = 1000
			}
		}

		carrier := p.Info.Carrier
		if carrier == "" {
			carrier = "tcp-tls"
		}

		res := pathSpeedResult{
			PathID:       p.Info.PathID,
			Carrier:      carrier,
			Direction:    string(p.Direction),
			State:        string(p.Info.State),
			RTTMs:        rttMs,
			JitterMs:     jitterMs,
			LossPercent:  lossPct,
			GoodputMbps:  goodputMbps,
			EstBandwidth: estBw,
		}
		results = append(results, res)

		if strings.EqualFold(string(p.Info.State), "UP") {
			totalJitter += jitterMs
			totalLoss += lossPct
			if goodputMbps > maxGoodput {
				maxGoodput = goodputMbps
			}
			if bestRTT < 0 || (rttMs > 0 && rttMs < bestRTT) {
				bestRTT = rttMs
				bestCarrier = carrier
			}
		}
	}

	role := "unknown"
	nodeID := "unknown"
	if statusErr == nil && statusResp != nil {
		role = statusResp.Role
		nodeID = statusResp.NodeID
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{
			"node_id":      nodeID,
			"role":         role,
			"active_paths": len(pathsResp.ActivePaths),
			"best_rtt_ms":  bestRTT,
			"best_carrier": bestCarrier,
			"max_goodput":  maxGoodput,
			"paths":        results,
			"observed_at":  time.Now().UTC(),
		})
		return
	}

	fmt.Println("╔════════════════════════════════════════════════════════════════════════════╗")
	fmt.Println("║                   Raah-Daro Tunnel Speed & Telemetry Test                  ║")
	fmt.Println("╚════════════════════════════════════════════════════════════════════════════╝")
	fmt.Printf("  Node Role:      %s (%s)\n", role, nodeID)
	fmt.Printf("  Active Paths:   %d paths connected\n", len(pathsResp.ActivePaths))
	fmt.Println("  ----------------------------------------------------------------------------")

	if len(results) == 0 {
		fmt.Println("  No active paths found. Ensure raah-daro daemon is running and peered.")
		return
	}

	for i, r := range results {
		fmt.Printf("  Path [%d]: %s (%s, carrier=%s)\n", i+1, r.PathID, r.Direction, r.Carrier)
		fmt.Printf("    • State:       %s\n", r.State)
		fmt.Printf("    • Latency:     %.2f ms  |  Jitter: %.2f ms  |  Loss: %.2f%%\n", r.RTTMs, r.JitterMs, r.LossPercent)
		if r.GoodputMbps > 0 {
			fmt.Printf("    • Goodput:     %.2f Mbps\n", r.GoodputMbps)
		}
		if r.EstBandwidth > 0 {
			fmt.Printf("    • Est Capacity:~%.1f Mbps\n", r.EstBandwidth)
		}
		fmt.Println("  ----------------------------------------------------------------------------")
	}

	fmt.Println("  Summary:")
	if bestRTT >= 0 {
		fmt.Printf("    • Lowest Latency:    %.2f ms (via %s)\n", bestRTT, bestCarrier)
	}
	if len(results) > 0 {
		avgJitter := totalJitter / float64(len(results))
		avgLoss := totalLoss / float64(len(results))
		fmt.Printf("    • Average Jitter:    %.2f ms\n", avgJitter)
		fmt.Printf("    • Average Loss Rate: %.2f%%\n", avgLoss)
	}
	if maxGoodput > 0 {
		fmt.Printf("    • Active Goodput:    %.2f Mbps\n", maxGoodput)
	}
	fmt.Println()
}

func runSession(args []string) {
	if len(args) < 1 {
		fmt.Println("Usage: raah-daro session <subcommand> [flags]")
		fmt.Println()
		fmt.Println("Subcommands:")
		fmt.Println("  listen     Start tunnel session listener (mTLS 1.3 + smux + forwarding)")
		fmt.Println("  connect    Connect to a paired peer and establish tunnel session + forwarding")
		os.Exit(2)
	}

	switch args[0] {
	case "listen":
		runSessionListen(args[1:])
	case "connect":
		runSessionConnect(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "Error: unknown session subcommand %q\n", args[0])
		os.Exit(2)
	}
}

func startForwardingForSession(ctx context.Context, sess *session.Session, dataDir string, prof perf.Profile) {
	// 1. Egress: accept streams coming from the peer and forward to local targets
	go forwarder.ServeEgress(ctx, sess, func(err error) {
		fmt.Printf("[Path Egress Closed] %v\n", err)
	})

	// 2. Ingress: open local listeners for all configured port mappings
	mapStore, err := forwarder.NewMapStore(dataDir)
	if err != nil {
		fmt.Printf("[Warning] Failed to load port mappings: %v\n", err)
		return
	}

	for _, rule := range mapStore.ListRules() {
		if !rule.Enabled {
			continue
		}
		il, err := forwarder.StartIngressWithOptions(ctx, sess, *rule, forwarder.IngressOptions{PerfProfile: prof})
		if err != nil {
			fmt.Printf("[Ingress Error] Failed to bind %s: %v\n", rule.ListenAddr, err)
			continue
		}
		fmt.Printf("  [Forwarding Active] %s ---> %s (Rule: %s)\n",
			il.Addr().String(), rule.TargetAddr, rule.ID)
	}
}

func runSessionListen(args []string) {
	fs := flag.NewFlagSet("session listen", flag.ExitOnError)
	dataDir := fs.String("dir", defaultDataDir(), "Directory where node identity is stored")
	bind := fs.String("bind", "0.0.0.0:9091", "Bind address for tunnel session listener")
	perfProfile := fs.String("perf-profile", string(perf.ProfileBalanced), "Performance profile: balanced, low-latency, or high-throughput")

	_ = fs.Parse(args)
	normProf, err := perf.NormalizeProfile(*perfProfile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(2)
	}

	if !store.Exists(*dataDir) {
		fmt.Fprintf(os.Stderr, "Error: no node identity found in %s\n", *dataDir)
		os.Exit(1)
	}

	id, err := store.LoadIdentity(*dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to load identity: %v\n", err)
		os.Exit(1)
	}

	peerStore, err := peer.NewStore(*dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to load peer store: %v\n", err)
		os.Exit(1)
	}

	tlsConfig, err := session.ServerTLSConfig(id, peerStore)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to configure TLS: %v\n", err)
		os.Exit(1)
	}

	ln, err := tls.Listen("tcp", *bind, tlsConfig)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to listen on %s: %v\n", *bind, err)
		os.Exit(1)
	}
	defer ln.Close()

	fmt.Println("=== Raah-Daro Tunnel Session Listener Active ===")
	fmt.Printf("  Node ID:      %s\n", id.NodeID)
	fmt.Printf("  Listening on: %s (mTLS 1.3 / smux / forwarding)\n", *bind)
	fmt.Printf("  Paired Peers: %d\n\n", len(peerStore.ListPeers()))
	fmt.Println("Waiting for authenticated peers to connect... (Press Ctrl+C to stop)")

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)

	go func() {
		<-sigChan
		fmt.Println("\nStopping session listener...")
		ln.Close()
		os.Exit(0)
	}()

	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}

		go func(rawConn net.Conn) {
			defer rawConn.Close()
			sessCfg := session.DefaultConfig()
			sessCfg.PerfProfile = normProf
			sess, err := session.NewServerSessionWithConfig(id, rawConn, sessCfg)
			if err != nil {
				fmt.Printf("[Session Error] %s: %v\n", rawConn.RemoteAddr(), err)
				return
			}
			defer sess.Close()

			info := sess.PathInfo()
			fmt.Println()
			fmt.Printf(">>> Tunnel Path Established with Peer!\n")
			fmt.Printf("    Path ID:     %s\n", info.PathID)
			fmt.Printf("    Remote Node: %s\n", info.RemoteNodeID)
			fmt.Printf("    Remote Addr: %s\n", info.RemoteAddr)
			fmt.Printf("    State:       %s\n\n", info.State)

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			startForwardingForSession(ctx, sess, *dataDir, normProf)

			// Wait until session terminates
			<-sess.Done()
			fmt.Printf("[Path Closed] Peer %s disconnected\n", info.RemoteNodeID)
		}(conn)
	}
}

func runSessionConnect(args []string) {
	fs := flag.NewFlagSet("session connect", flag.ExitOnError)
	dataDir := fs.String("dir", defaultDataDir(), "Directory where node identity is stored")
	perfProfile := fs.String("perf-profile", string(perf.ProfileBalanced), "Performance profile: balanced, low-latency, or high-throughput")

	_ = fs.Parse(args)
	normProf, err := perf.NormalizeProfile(*perfProfile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(2)
	}
	remaining := fs.Args()

	if len(remaining) < 1 {
		fmt.Fprintln(os.Stderr, "Error: server address argument required (e.g. raah-daro session connect 127.0.0.1:9091)")
		os.Exit(2)
	}

	targetAddr := remaining[0]

	if !store.Exists(*dataDir) {
		fmt.Fprintf(os.Stderr, "Error: no node identity found in %s\n", *dataDir)
		os.Exit(1)
	}

	id, err := store.LoadIdentity(*dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to load identity: %v\n", err)
		os.Exit(1)
	}

	peerStore, err := peer.NewStore(*dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to load peer store: %v\n", err)
		os.Exit(1)
	}

	tlsConfig, err := session.ClientTLSConfig(id, peerStore, "")
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to configure TLS: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("Connecting to tunnel server %s with mTLS 1.3...\n", targetAddr)
	rawConn, err := tls.Dial("tcp", targetAddr, tlsConfig)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: TLS connection failed: %v\n", err)
		os.Exit(1)
	}

	sessCfg := session.DefaultConfig()
	sessCfg.PerfProfile = normProf
	sess, err := session.NewClientSessionWithConfig(id, rawConn, sessCfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: session handshake failed: %v\n", err)
		os.Exit(1)
	}
	defer sess.Close()

	info := sess.PathInfo()
	fmt.Println()
	fmt.Println("SUCCESS: Tunnel Session & smux Multiplexer Established!")
	fmt.Printf("  Path ID:     %s\n", info.PathID)
	fmt.Printf("  Remote Node: %s\n", info.RemoteNodeID)
	fmt.Printf("  State:       %s\n\n", info.State)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	startForwardingForSession(ctx, sess, *dataDir, normProf)

	fmt.Println("Tunnel & Forwarding active. Monitoring Path RTT (Press Ctrl+C to disconnect):")

	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)

	for {
		select {
		case <-sigChan:
			fmt.Println("\nDisconnecting session...")
			return
		case <-sess.Done():
			finalInfo := sess.PathInfo()
			fmt.Printf("\nSession closed (%s).\n", finalInfo.CloseReason)
			return
		case <-ticker.C:
			current := sess.PathInfo()
			fmt.Printf("  [Path: %s] State: %s | RTT: %v (EWMA: %v) | LastSeen: %s\n",
				current.PathID, current.State, current.LastRTT.Round(time.Microsecond), current.EWMARTT.Round(time.Microsecond), current.LastSeen.Format("15:04:05"))
		}
	}
}

type stringListFlag []string

func (s *stringListFlag) String() string {
	return strings.Join(*s, ",")
}

func (s *stringListFlag) Set(val string) error {
	for _, part := range strings.Split(val, ",") {
		trimmed := strings.TrimSpace(part)
		if trimmed != "" {
			*s = append(*s, trimmed)
		}
	}
	return nil
}

func runDaemon(args []string) {
	fs := flag.NewFlagSet("daemon", flag.ExitOnError)
	profiles := fs.String("tunnels", "", "Profile file (defaults to <dir>/tunnels.yaml when present)")
	dataDir := fs.String("dir", defaultDataDir(), "Directory where node identity and config are stored")
	sockPath := fs.String("socket", "", "Custom path to local Unix domain socket (default: <dir>/raah-daro.sock)")
	policyPath := fs.String("policy", "", "Custom path to YAML routing policy file (default: <dir>/policy.yaml)")
	listenAddr := fs.String("listen", "", "Bind address for incoming tunnel sessions (e.g. 0.0.0.0:9091, wss://0.0.0.0:9443/ws, or quic://0.0.0.0:19445)")
	listenWSS := fs.String("listen-wss", "", "Bind address for incoming WebSocket-over-mTLS (wss-tls) listener (e.g. 0.0.0.0:9443)")
	listenH2 := fs.String("listen-h2", "", "Bind address for incoming HTTP/2-over-mTLS (h2-tls) listener (e.g. 0.0.0.0:19443)")
	listenQUIC := fs.String("listen-quic", "", "Bind address for incoming native QUIC mTLS (quic) listener (e.g. 0.0.0.0:19445)")
	listenUDPObfs := fs.String("listen-udp-obfs", "", "Bind address for incoming ChaCha20-obfuscated UDP (udp-obfs) listener (e.g. 0.0.0.0:19447)")
	listenAsym := fs.String("listen-asymmetric", "", "Bind address for emergency asymmetric-quic L3 listener (e.g. 0.0.0.0:19446, requires CAP_NET_RAW)")
	asymSourceIPs := fs.String("asymmetric-source-ips", "", "Comma-separated IPv4s/ranges/CIDRs for outbound asymmetric-quic spoofing (empty = real local IP)")
	asymProfile := fs.String("asymmetric-profile", string(asymmetric.WireProfileFakeTCP), "Asymmetric L3 outer wire profile: fake-tcp or udp")
	asymObfsKey := fs.String("asymmetric-obfs-key", "", "Shared ChaCha20 obfuscation key for asymmetric-quic framing")
	asymIface := fs.String("asymmetric-interface", "", "Optional network interface to bind asymmetric-quic raw sockets")
	asymPeer := fs.String("asymmetric-peer", "", "Paired remote peer IPv4[:port] for asymmetric-quic listener (port 0 = learn dynamically)")
	asymReturnPeer := fs.String("asymmetric-return-peer", "", "Optional triangular return-path peer IPv4[:port] accepted by asymmetric-quic")
	asymLocal := fs.String("asymmetric-local", "", "Optional local IPv4:port for outbound asymmetric-quic dials (auto-detected if empty)")
	udpObfsHop := fs.Duration("udp-obfs-hop-interval", 20*time.Second, "Destination port-hopping interval for udp-obfs range endpoints (e.g. 20s)")
	udpObfsMasq := fs.String("udp-obfs-masquerade", "none", "UDP protocol masquerade header for udp-obfs: none, stun, or dtls")
	udpObfsJunk := fs.Int("udp-obfs-junk", 0, "Number of decoy junk UDP datagrams sent before udp-obfs handshake (0-8)")
	udpFECGroup := fs.Int("udp-fec-group", 0, "Systematic XOR FEC group size for udp-obfs/asymmetric-quic (0=off, 2-16 e.g. 5 for 20% parity)")
	quicBrutalMbps := fs.Uint64("quic-brutal-mbps", 0, "Opt-in fixed-rate Brutal pacing target rate in Mbps for QUIC carriers (0=disabled / standard Cubic)")
	dialRaceStagger := fs.Duration("dial-race-stagger", 150*time.Millisecond, "Happy-Eyeballs stagger delay when racing multiple candidate endpoints")
	discoveryDNS := fs.String("discovery-dns", "", "Optional DNS TXT domain publishing signed rd1: endpoint announcements")
	discoveryURL := fs.String("discovery-url", "", "Optional HTTPS URL publishing signed rd1: endpoint announcements")
	discoveryDoH := fs.String("discovery-doh", "", "Optional RFC 8484 DNS-over-HTTPS resolver URL for --discovery-dns lookups")
	discoveryPubKeyRaw := fs.String("discovery-pubkey", "", "Hex or base64 Ed25519 public key used to verify signed discovery announcements")
	discoveryInterval := fs.Duration("discovery-interval", 5*time.Minute, "Polling interval for signed endpoint auto-discovery")
	pprofAddr := fs.String("pprof-addr", "", "Optional HTTP bind address for live Go pprof profiling (default disabled, e.g. 127.0.0.1:6060)")
	listenSplitHTTP := fs.String("listen-split-http", "", "Bind address for incoming decoupled Split-HTTP (split-http) listener (e.g. 0.0.0.0:19448/api/v1/stream)")
	listenWGUDP := fs.String("listen-wg-udp", "", "Bind address for incoming WireGuard-style AEAD UDP (wg-udp) listener (e.g. 0.0.0.0:51820)")
	listenDNSTT := fs.String("listen-dnstt", "", "Bind address for emergency DNSTT DNS TXT listener (e.g. 0.0.0.0:5353/t.raah.local)")
	listenICMP := fs.String("listen-icmp", "", "Bind address for emergency ICMP Echo listener (e.g. 0.0.0.0:5244)")
	var connectAddrs stringListFlag
	fs.Var(&connectAddrs, "connect", "Remote peer address to connect and maintain (e.g. 198.51.100.10:9091, wss://198.51.100.10:9443/ws, or quic://198.51.100.10:19445)")
	maxWarmPaths := fs.Int("max-warm-paths", 4, "Maximum number of concurrent warm tunnel paths")
	perfProfile := fs.String("perf-profile", string(perf.ProfileBalanced), "Data-plane performance profile: balanced, low-latency, or high-throughput")
	poolSize := fs.Int("pool-size", perf.DefaultPoolSize, "Parallel outbound tunnel sessions per --connect target (1..16)")
	resumeTCP := fs.Bool("resume-tcp", false, "Experimental TCP forwarding resume across negotiated TCP/TLS and WSS paths")
	heartbeat := fs.Duration("heartbeat", 3*time.Second, "Keepalive ping interval")
	deadTimeout := fs.Duration("dead-timeout", 12*time.Second, "Silent peer timeout before closing path")
	stallTimeout := fs.Duration("stall-timeout", 0, "Data-plane stall timeout before marking STALLED (0 = auto)")
	adaptiveTimers := fs.Bool("adaptive-timers", true, "Dynamically adapt heartbeat & dead timeouts from measured RTT (auto-disabled if --heartbeat/--dead-timeout are customized without setting this flag)")
	reconnectMin := fs.Duration("reconnect-min", 1*time.Second, "Minimum exponential backoff reconnect delay")
	reconnectMax := fs.Duration("reconnect-max", 60*time.Second, "Maximum exponential backoff reconnect delay")
	healthyReset := fs.Duration("healthy-reset", 15*time.Second, "Healthy uptime duration required to reset reconnect backoff")
	drainTimeout := fs.Duration("drain-timeout", 2*time.Second, "Maximum time to finish active forwarded streams at shutdown (0..8s)")
	statusEvery := fs.Duration("status-interval", 15*time.Second, "Interval for printing path manager summary (0 disables)")
	panelListen := fs.String("panel-listen", "", "Optional web panel HTTP/HTTPS listen address (e.g. 127.0.0.1:8088 or 0.0.0.0:24567)")
	panelBasePath := fs.String("panel-base-path", "", "Optional secret URL path prefix for embedded web panel (e.g. /rd-panel/)")
	panelTLSMode := fs.String("panel-tls-mode", "", "TLS mode for embedded web panel: off, auto, or custom")
	panelTLSCert := fs.String("panel-tls-cert", "", "Path to custom TLS certificate PEM for embedded web panel")
	panelTLSKey := fs.String("panel-tls-key", "", "Path to custom TLS private key PEM for embedded web panel")
	panelToken := fs.String("panel-token", "", "Optional Bearer token protecting the web panel (or set RAAH_DARO_PANEL_TOKEN)")
	panelTOTPSecret := fs.String("panel-totp-secret", "", "Optional Base32 RFC 6238 TOTP 2FA secret for panel endpoints (or set RAAH_DARO_PANEL_TOTP_SECRET)")
	panelControls := fs.Bool("panel-controls", false, "Enable authenticated interactive management controls on the embedded web panel (or set RAAH_DARO_PANEL_CONTROLS=true)")
	panelAllowRemote := fs.Bool("panel-allow-remote", false, "Explicitly permit binding read-only panel on a non-loopback address without authentication")

	stealthProfile := fs.String("stealth", "off", "Anti-censorship stealth profile: off, covert, or decoy")
	tlsFingerprint := fs.String("tls-fingerprint", string(stealth.TLSFingerprintOff), "TLS ClientHello browser fingerprint mimicry (tcp-tls/wss-tls): off, chrome, firefox, ios, or random")
	sniHost := fs.String("sni", "", "Optional TLS ClientHello SNI camouflage hostname (e.g. cdn.example.com)")
	tlsFragSpec := fs.String("tls-fragment", "", "Optional TLS ClientHello byte chunk range (e.g. 24-64 or off)")
	tlsFragDelaySpec := fs.String("tls-fragment-delay", "", "Optional delay range between ClientHello fragments (e.g. 500us-2ms)")
	wssHost := fs.String("wss-host", "", "Optional HTTP Host header camouflage for wss-tls upgrades")
	wssUA := fs.String("wss-user-agent", "", "Optional HTTP User-Agent override for wss-tls upgrades")
	wssDecoyTitle := fs.String("wss-decoy-title", "", "HTML title served to active probes when --stealth=decoy")
	wssDecoyDir := fs.String("wss-decoy-dir", "", "Optional static directory served to active probes when --stealth=decoy")
	wssDecoyUpstream := fs.String("wss-decoy-upstream", "", "Optional local HTTP URL proxied for active probes when --stealth=decoy")

	_ = fs.Parse(args)

	fragMin, fragMax, err := stealth.ParseFragmentRange(*tlsFragSpec)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(2)
	}
	delayMin, delayMax, err := stealth.ParseDelayRange(*tlsFragDelaySpec)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(2)
	}
	stealthCfg, err := (stealth.Config{
		Profile:          stealth.Profile(*stealthProfile),
		TLSFingerprint:   stealth.TLSFingerprint(*tlsFingerprint),
		SNI:              *sniHost,
		FragmentMin:      fragMin,
		FragmentMax:      fragMax,
		FragmentDelayMin: delayMin,
		FragmentDelayMax: delayMax,
		WSSHost:          *wssHost,
		WSSUserAgent:     *wssUA,
		DecoyTitle:       *wssDecoyTitle,
		DecoyDir:         *wssDecoyDir,
		DecoyUpstream:    *wssDecoyUpstream,
	}).Normalized()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: invalid stealth options: %v\n", err)
		os.Exit(2)
	}

	panelBind := strings.TrimSpace(*panelListen)
	panelTok := strings.TrimSpace(*panelToken)
	if panelTok == "" {
		panelTok = strings.TrimSpace(os.Getenv("RAAH_DARO_PANEL_TOKEN"))
	}
	panelTOTP := strings.TrimSpace(*panelTOTPSecret)
	if panelTOTP == "" {
		panelTOTP = strings.TrimSpace(os.Getenv("RAAH_DARO_PANEL_TOTP_SECRET"))
	}
	if panelTOTP != "" {
		if _, err := panel.DecodeTOTPSecret(panelTOTP); err != nil {
			fmt.Fprintf(os.Stderr, "Error: invalid --panel-totp-secret: %v\n", err)
			os.Exit(2)
		}
	}
	var panelTLS panel.TLSMode
	if rawTLS := strings.TrimSpace(*panelTLSMode); rawTLS != "" {
		m, tErr := panel.NormalizeTLSMode(rawTLS)
		if tErr != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", tErr)
			os.Exit(2)
		}
		panelTLS = m
	}

	normProf, err := perf.NormalizeProfile(*perfProfile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(2)
	}
	if *poolSize < 1 {
		fmt.Fprintln(os.Stderr, "Error: --pool-size must be >= 1")
		os.Exit(2)
	}
	effPoolSize := perf.ClampPoolSize(*poolSize)
	if *poolSize > perf.MaxPoolSize {
		fmt.Fprintf(os.Stderr, "Notice: clamping --pool-size %d -> %d\n", *poolSize, effPoolSize)
	}

	var setHB, setDead, setAdaptive, setMaxWarmPaths, setPanelListen, setPanelBasePath, setPanelTLS, setPanelControls bool
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "heartbeat":
			setHB = true
		case "dead-timeout":
			setDead = true
		case "adaptive-timers":
			setAdaptive = true
		case "max-warm-paths":
			setMaxWarmPaths = true
		case "panel-listen":
			setPanelListen = true
		case "panel-base-path":
			setPanelBasePath = true
		case "panel-tls-mode":
			setPanelTLS = true
		case "panel-controls":
			setPanelControls = true
		}
	})
	effectiveMaxWarmPaths := *maxWarmPaths
	if !setMaxWarmPaths && effPoolSize > 1 {
		needed := len(connectAddrs)*effPoolSize + 4
		if minForPool := effPoolSize * 2; needed < minForPool {
			needed = minForPool
		}
		if effectiveMaxWarmPaths < needed {
			effectiveMaxWarmPaths = needed
		}
	}
	useAdaptive := *adaptiveTimers
	if (setHB || setDead) && !setAdaptive {
		useAdaptive = false
	}
	usePanelControls := parseBoolEnv("RAAH_DARO_PANEL_CONTROLS")
	if setPanelControls {
		usePanelControls = *panelControls
	}

	if *profiles == "" {
		path := filepath.Join(*dataDir, "tunnels.yaml")
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			*profiles = path
		}
	}
	legacy := *listenAddr != "" || *listenWSS != "" || *listenH2 != "" || *listenSplitHTTP != "" || *listenQUIC != "" || *listenAsym != "" || *listenUDPObfs != "" || len(connectAddrs) > 0
	// In v2.0, tunnels.yaml is the sole source of truth: ignore stale legacy daemon.env flags when tunnels.yaml exists.
	if legacy && *profiles != "" {
		fmt.Fprintf(os.Stderr, "Notice: ignoring legacy listener/connect flags because %s is present (tunnels.yaml is the sole source of truth).\n", *profiles)
		*listenAddr, *listenWSS, *listenH2, *listenSplitHTTP = "", "", "", ""
		*listenQUIC, *listenUDPObfs, *listenAsym = "", "", ""
		connectAddrs = nil
		legacy = false
	}
	if !legacy && *profiles != "" {
		if _, err := tunnels.Load(*profiles); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(2)
		}
	}
	// A newly initialized node needs its local API before the panel can
	// create or import the first profile. Watch tolerates an absent default
	// file until it appears. Explicit files are still validated above.
	if !legacy && *profiles == "" {
		if os.Getenv("RAAH_DARO_ROLLOUT_WORKER") == "1" {
			fmt.Fprintln(os.Stderr, "Error: supervised worker requires tunnels.yaml.")
			os.Exit(2)
		}
		*profiles = filepath.Join(*dataDir, "tunnels.yaml")
		fmt.Fprintln(os.Stderr, "Waiting for the first tunnel. Use the panel or sudo rd to set up this node.")
	}
	if err := validateDaemonDuplicatePorts(*listenAddr, *listenWSS, *listenH2, *listenSplitHTTP, *listenQUIC, *listenUDPObfs, *listenAsym); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		fmt.Fprintln(os.Stderr, "Fix it by running 'sudo rd' -> [3] Manage -> [7] System -> Migrate Legacy daemon.env, then clear /etc/raah-daro/daemon.env.")
		os.Exit(2)
	}

	if !store.Exists(*dataDir) {
		fmt.Fprintf(os.Stderr, "Error: no node identity found in %s. Run 'raah-daro init' first.\n", *dataDir)
		os.Exit(1)
	}

	id, err := store.LoadIdentity(*dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to load identity: %v\n", err)
		os.Exit(1)
	}

	peerStore, err := peer.NewStore(*dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to load peer store: %v\n", err)
		os.Exit(1)
	}

	mapStore, err := forwarder.NewMapStore(*dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to load port mapping store: %v\n", err)
		os.Exit(1)
	}

	polStore, err := policy.NewStore(*dataDir, *policyPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to load routing policy: %v\n", err)
		os.Exit(1)
	}

	logger, err := logs.NewLogger(logs.Config{
		Dir:          filepath.Join(*dataDir, "logs"),
		DedupeWindow: 5 * time.Second,
		MirrorWriter: os.Stdout,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to initialize local logger: %v\n", err)
		os.Exit(1)
	}
	defer logger.Close()

	mgrCfg := core.ManagerConfig{
		MaxWarmPaths:       effectiveMaxWarmPaths,
		PoolSize:           effPoolSize,
		PerfProfile:        normProf,
		DialTimeout:        10 * time.Second,
		HealthyResetAfter:  *healthyReset,
		PolicyStore:        polStore,
		Stealth:            stealthCfg,
		UDPObfsHopInterval: *udpObfsHop,
		UDPObfsMasquerade:  strings.TrimSpace(*udpObfsMasq),
		UDPObfsJunk:        *udpObfsJunk,
		UDPFECGroup:        *udpFECGroup,
		QUICBrutalMbps:     *quicBrutalMbps,
		DialRaceStagger:    *dialRaceStagger,
		DiscoveryDNS:       strings.TrimSpace(*discoveryDNS),
		DiscoveryURL:       strings.TrimSpace(*discoveryURL),
		DiscoveryDoHURL:    strings.TrimSpace(*discoveryDoH),
		DiscoveryInterval:  *discoveryInterval,
		Asymmetric: asymmetric.Config{
			LocalAddr:   strings.TrimSpace(*asymLocal),
			PeerAddr:    strings.TrimSpace(*asymPeer),
			ReturnAddr:  strings.TrimSpace(*asymReturnPeer),
			SourceIPs:   splitCSV(*asymSourceIPs),
			WireProfile: asymmetric.WireProfile(strings.TrimSpace(*asymProfile)),
			ObfsKey:     strings.TrimSpace(*asymObfsKey),
			Interface:   strings.TrimSpace(*asymIface),
		},
		SessionConfig: session.Config{
			EnableTCPResume:   *resumeTCP,
			PerfProfile:       normProf,
			HandshakeTimeout:  10 * time.Second,
			HeartbeatInterval: *heartbeat,
			DeadTimeout:       *deadTimeout,
			AdaptiveTimers:    useAdaptive,
			StallTimeout:      *stallTimeout,
		},
		BackoffConfig: core.BackoffConfig{
			MinDelay:    *reconnectMin,
			MaxDelay:    *reconnectMax,
			Factor:      2.0,
			JitterRatio: 0.2,
		},
		Logf: func(format string, a ...any) {
			logger.Infof("path-manager", format, a...)
		},
	}

	var discPub ed25519.PublicKey
	if rawPK := strings.TrimSpace(*discoveryPubKeyRaw); rawPK != "" {
		parsedPK, pkErr := discovery.ParsePublicKey(rawPK)
		if pkErr != nil {
			_ = logger.Close()
			fmt.Fprintf(os.Stderr, "Error: invalid --discovery-pubkey: %v\n", pkErr)
			os.Exit(2)
		}
		discPub = parsedPK
	}
	mgrCfg.DiscoveryPubKey = discPub

	pm, err := core.NewPathManager(id, peerStore, mgrCfg)
	if err != nil {
		logger.Errorf("daemon", "failed to initialize Path Manager: %v", err)
		_ = logger.Close()
		fmt.Fprintf(os.Stderr, "Error: failed to initialize Path Manager: %v\n", err)
		os.Exit(1)
	}

	// If no policy.yaml exists on disk yet and operator explicitly supplied secondary carrier flags,
	// enable those carriers in memory (respecting policy.yaml strictly whenever policy.yaml exists).
	if *listenWSS != "" {
		pm.EnsureCarrierFromFlag(transport.CarrierWSS)
	}
	if *listenH2 != "" {
		pm.EnsureCarrierFromFlag(transport.CarrierH2)
	}
	if *listenSplitHTTP != "" {
		pm.EnsureCarrierFromFlag(transport.CarrierSplitHTTP)
	}
	if *listenWGUDP != "" {
		pm.EnsureCarrierFromFlag(transport.CarrierWGUDP)
	}
	if *listenDNSTT != "" {
		pm.EnsureCarrierFromFlag(transport.CarrierDNSTT)
	}
	if *listenICMP != "" {
		pm.EnsureCarrierFromFlag(transport.CarrierICMP)
	}
	if *listenQUIC != "" {
		pm.EnsureCarrierFromFlag(transport.CarrierQUIC)
	}
	if *listenUDPObfs != "" {
		pm.EnsureCarrierFromFlag(transport.CarrierUDPObfs)
	}
	if *listenAsym != "" {
		pm.EnsureCarrierFromFlag(transport.CarrierAsymmetricQUIC)
	}
	if *listenAddr != "" {
		if ep, e := transport.ParseEndpoint(*listenAddr); e == nil && ep.Carrier != transport.CarrierTCPTLS {
			pm.EnsureCarrierFromFlag(ep.Carrier)
		}
	}
	for _, target := range connectAddrs {
		for _, part := range strings.Split(target, "|") {
			if ep, e := transport.ParseEndpoint(strings.TrimSpace(part)); e == nil && ep.Carrier != transport.CarrierTCPTLS {
				pm.EnsureCarrierFromFlag(ep.Carrier)
			}
		}
	}

	if *drainTimeout < 0 || *drainTimeout > 8*time.Second {
		fmt.Fprintln(os.Stderr, "--drain-timeout must be in 0..8s")
		os.Exit(2)
	}
	signals, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	root, drain := forwarder.WithDrain(context.Background())
	ctx, cancelDaemon := context.WithCancel(root)
	defer cancelDaemon()
	pm.StartHealthMonitor(ctx)
	pm.StartDiscoveryLoop(ctx)

	var pprofSrv *http.Server
	if addr := strings.TrimSpace(*pprofAddr); addr != "" {
		mux := http.NewServeMux()
		mux.HandleFunc("/debug/pprof/", pprof.Index)
		mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
		mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
		mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
		mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
		pprofLn, pErr := net.Listen("tcp", addr)
		if pErr != nil {
			logger.Warnf("pprof", "failed to bind --pprof-addr %s: %v", addr, pErr)
		} else {
			pprofSrv = &http.Server{
				Handler:           mux,
				ReadHeaderTimeout: 5 * time.Second,
			}
			go func() {
				if err := pprofSrv.Serve(pprofLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
					logger.Warnf("pprof", "pprof server exited: %v", err)
				}
			}()
			logger.Infof("pprof", "live profiling enabled on http://%s/debug/pprof/", pprofLn.Addr().String())
			fmt.Printf("  Profiling:      http://%s/debug/pprof/\n", pprofLn.Addr().String())
		}
	}

	var ingressMu sync.RWMutex
	activeIngressMap := make(map[string]*forwarder.IngressListener)

	apiSock := *sockPath
	if apiSock == "" {
		apiSock = api.SocketPath(*dataDir)
	}
	profileMonitor := &tunnels.Monitor{}
	managedLog := func(format string, args ...any) { logger.Infof("management", format, args...) }
	if err := profileMonitor.OpenHistory(*dataDir, managedLog); err != nil {
		managedLog("history: %v", err)
	}
	if *profiles == "" {
		*profiles = filepath.Join(*dataDir, "tunnels.yaml")
	}
	admin, adminErr := managed.New(ctx, *dataDir, *profiles, id, peerStore, profileMonitor, managedLog)
	if adminErr != nil {
		managedLog("remote management disabled: %v", adminErr)
	} else {
		admin.EnsureBootstrapFunc = func() (int, error) {
			return setuplink.EnsureHostedBootstrap(*dataDir, "0.0.0.0:0", setuplink.DefaultBootstrapTTL)
		}
	}
	setuplink.SetOnBootstrapComplete(func(dir, remoteNodeID, tunnelName string) {
		norm := func(p string) string {
			p = filepath.Clean(strings.TrimSpace(p))
			if abs, err := filepath.Abs(p); err == nil {
				return filepath.Clean(abs)
			}
			return p
		}
		if norm(dir) != norm(*dataDir) {
			return
		}
		if err := peerStore.Reload(); err != nil {
			managedLog("bootstrap peer reload warning: %v", err)
			return
		}
		managedLog("bootstrap complete: pinned peer=%s tunnel=%s (hot-reloaded)", remoteNodeID, tunnelName)
	})
	defer setuplink.StopHostedBootstrap(*dataDir)
	go admin.Prune()

	apiSrv, err := api.NewServer(api.ServerConfig{
		Profiles:    profileMonitor,
		Managed:     admin,
		SocketPath:  apiSock,
		DataDir:     *dataDir,
		LogFilePath: logs.LogFilePath(*dataDir),
		Version:     Version,
		Identity:    id,
		PeerStore:   peerStore,
		MapStore:    mapStore,
		PathManager: pm,
		IngressProvider: func() []*forwarder.IngressListener {
			ingressMu.RLock()
			defer ingressMu.RUnlock()
			out := make([]*forwarder.IngressListener, 0, len(activeIngressMap))
			for _, il := range activeIngressMap {
				out = append(out, il)
			}
			return out
		},
		DoctorProvider: func() *api.DoctorResponse {
			return doctor.ToAPIResponse(doctor.Run(doctor.Options{
				Profiles: profileMonitor.Snapshot(), ProfilePath: *profiles,
				DataDir:          *dataDir,
				SocketPath:       apiSock,
				SkipDaemonSocket: true,
			}))
		},
		OnMappingAdded: func(rule forwarder.MappingRule) error {
			il, lErr := forwarder.StartIngressWithOptions(ctx, pm, rule, forwarder.IngressOptions{PerfProfile: normProf})
			if lErr != nil {
				return lErr
			}
			ingressMu.Lock()
			activeIngressMap[rule.ID] = il
			ingressMu.Unlock()
			ppNote := ""
			if rule.ProxyProtocol != "" {
				ppNote = " proxy=" + rule.ProxyProtocol
			}
			logger.Infof("ingress", "mapping (%s%s) %s -> %s hot-bound (rule=%s)",
				rule.Protocol, ppNote, il.Addr().String(), rule.TargetAddr, rule.ID)
			return nil
		},
		OnMappingRemoved: func(ruleID string) error {
			ingressMu.Lock()
			il, ok := activeIngressMap[ruleID]
			if ok {
				delete(activeIngressMap, ruleID)
			}
			ingressMu.Unlock()
			if il != nil {
				_ = il.Close()
				logger.Infof("ingress", "mapping %s closed live", ruleID)
			}
			return nil
		},
	})
	if err != nil {
		logger.Errorf("api", "failed to configure local API server: %v", err)
		_ = logger.Close()
		fmt.Fprintf(os.Stderr, "Error: failed to configure local API server: %v\n", err)
		os.Exit(1)
	}
	if err := apiSrv.Start(); err != nil {
		logger.Errorf("api", "failed to start local API on %s: %v", apiSock, err)
		_ = logger.Close()
		fmt.Fprintf(os.Stderr, "Error: failed to start local API on %s: %v\n", apiSock, err)
		os.Exit(1)
	}

	var panelSrv *panel.Server
	if panelBind != "" {
		apiCli := api.NewClient(apiSock)
		pCfg := panel.Config{
			ListenAddr:         panelBind,
			BasePath:           strings.TrimSpace(*panelBasePath),
			TLSMode:            panelTLS,
			TLSCertPath:        strings.TrimSpace(*panelTLSCert),
			TLSKeyPath:         strings.TrimSpace(*panelTLSKey),
			DataDir:            *dataDir,
			AllowLocalXrayScan: true,
			Backend:            apiCli,
			ControlBackend:     apiCli,
			EnableControls:     usePanelControls,
			AuthToken:          panelTok,
			TOTPSecret:         panelTOTP,
			AllowRemoteNoAuth:  *panelAllowRemote,
			ExplicitListenAddr: setPanelListen,
			ExplicitBasePath:   setPanelBasePath,
			ExplicitTLSMode:    setPanelTLS,
			ExplicitControls:   setPanelControls,
		}
		ps, pErr := panel.NewServer(pCfg)
		if pErr != nil {
			logger.Warnf("panel", "web panel disabled (tunnel unaffected): %v", pErr)
		} else if startErr := ps.Start(); startErr != nil {
			logger.Warnf("panel", "failed to start web panel (tunnel unaffected): %v", startErr)
		} else {
			panelSrv = ps
		}
	}

	polNow := pm.PolicyConfig()
	fmt.Println("=== Raah-Daro Resilient Tunnel Daemon ===")
	fmt.Printf("  Node ID:        %s (%s)\n", id.NodeID, id.Role)
	fmt.Printf("  Local API:      %s (0600 unix socket)\n", apiSock)
	if panelSrv != nil {
		modeLabel := "read-only"
		if usePanelControls {
			modeLabel = "interactive"
		}
		scheme := "http"
		if panelSrv.EffectiveTLSMode() != panel.TLSModeOff {
			scheme = "https"
		}
		pURL := fmt.Sprintf("%s://%s%s", scheme, panelSrv.Addr().String(), panelSrv.EffectiveBasePath())
		fmt.Printf("  Web Panel:      %s (%s, tls=%s)\n", pURL, modeLabel, panelSrv.EffectiveTLSMode())
		logger.Infof("panel", "%s web panel listening on %s (tls=%s)", modeLabel, pURL, panelSrv.EffectiveTLSMode())
	}
	fmt.Printf("  Stealth Mode:   profile=%s (decoy=%v, fragment=%d-%dB, fingerprint=%s)\n",
		stealthCfg.Profile, stealthCfg.DecoyEnabled, stealthCfg.FragmentMin, stealthCfg.FragmentMax, stealthCfg.TLSFingerprint)
	logger.Infof("stealth", "transport stealth configured (profile=%s decoy=%v fragment=%d-%d fingerprint=%s)",
		stealthCfg.Profile, stealthCfg.DecoyEnabled, stealthCfg.FragmentMin, stealthCfg.FragmentMax, stealthCfg.TLSFingerprint)
	fmt.Printf("  Log File:       %s (0600 redacted JSONL)\n", logs.LogFilePath(*dataDir))
	fmt.Printf("  Routing Mode:   %s (policy file present=%v)\n", polNow.Mode, polStore.FileExists())
	fmt.Printf("  Perf Profile:   %s (pool_size=%d)\n", normProf, effPoolSize)
	fmt.Printf("  Paired Peers:   %d\n", len(peerStore.ListPeers()))
	fmt.Printf("  Max Warm Paths: %d\n", effectiveMaxWarmPaths)
	fmt.Printf("  Keepalive:      heartbeat=%v dead_timeout=%v adaptive=%v\n", *heartbeat, *deadTimeout, useAdaptive)
	fmt.Printf("  Backoff:        min=%v max=%v healthy_reset=%v\n", *reconnectMin, *reconnectMax, *healthyReset)

	if *listenAddr != "" {
		ln, err := pm.StartListener(ctx, *listenAddr)
		if err != nil {
			_ = apiSrv.Shutdown(context.Background())
			logger.Errorf("listener", "failed to start session listener on %s: %v", *listenAddr, err)
			_ = logger.Close()
			fmt.Fprintf(os.Stderr, "Error: failed to start session listener on %s: %v\n", *listenAddr, err)
			os.Exit(1)
		}
		fmt.Printf("  Listener:       %s (mTLS 1.3)\n", ln.Addr().String())
		logger.Infof("listener", "listening for tunnel sessions on %s", ln.Addr().String())
	}

	for _, extra := range []struct {
		raw, scheme, label, desc string
	}{
		{*listenWSS, "wss://", "WSS", "wss-tls over mTLS 1.3"},
		{*listenH2, "h2://", "H2", "h2-tls over mTLS 1.3"},
		{*listenSplitHTTP, "split-http://", "SplitHTTP", "decoupled GET/POST over mTLS 1.3"},
		{*listenWGUDP, "wg-udp://", "WG-UDP", "WireGuard-style AEAD UDP mTLS 1.3"},
		{*listenDNSTT, "dnstt://", "DNSTT", "emergency DNS TXT over mTLS 1.3"},
		{*listenICMP, "icmp://", "ICMP", "emergency ICMP Echo over mTLS 1.3"},
		{*listenQUIC, "quic://", "QUIC", "native QUIC mTLS 1.3"},
		{*listenUDPObfs, "udp-obfs://", "UDP-Obfs", "ChaCha20-obfuscated UDP mTLS 1.3"},
		{*listenAsym, "asymmetric-quic://", "Asym", "emergency L3 mTLS 1.3"},
	} {
		if strings.TrimSpace(extra.raw) == "" {
			continue
		}
		bind := strings.TrimSpace(extra.raw)
		if !strings.Contains(bind, "://") {
			bind = extra.scheme + bind
		}
		lnExtra, err := pm.StartListener(ctx, bind)
		if err != nil {
			stop()
			_ = apiSrv.Shutdown(context.Background())
			logger.Errorf("listener", "failed to start %s listener on %s: %v", extra.label, bind, err)
			_ = logger.Close()
			fmt.Fprintf(os.Stderr, "Error: failed to start %s listener on %s: %v\n", extra.label, bind, err)
			os.Exit(1)
		}
		fmt.Printf("  Listener (%s): %s%s (%s)\n", extra.label, extra.scheme, lnExtra.Addr().String(), extra.desc)
		logger.Infof("listener", "listening for %s tunnel sessions on %s", extra.label, lnExtra.Addr().String())
	}

	for _, target := range connectAddrs {
		if err := pm.StartConnector(ctx, target); err != nil {
			logger.Warnf("connector", "connector %s skipped: %v", target, err)
			continue
		}
		fmt.Printf("  Connector:      %s (auto-reconnect enabled)\n", target)
		logger.Infof("connector", "outbound auto-reconnect started for %s", target)
	}

	for _, rule := range mapStore.ListRules() {
		if !rule.Enabled {
			continue
		}
		il, err := forwarder.StartIngressWithOptions(ctx, pm, *rule, forwarder.IngressOptions{PerfProfile: normProf})
		if err != nil {
			logger.Errorf("ingress", "failed to bind %s: %v", rule.ListenAddr, err)
			continue
		}
		ingressMu.Lock()
		activeIngressMap[rule.ID] = il
		ingressMu.Unlock()
		ppNote := ""
		if rule.ProxyProtocol != "" {
			ppNote = " proxy=" + rule.ProxyProtocol
		}
		fmt.Printf("  Port Mapping:   [%s%s] %s ---> %s (Rule: %s)\n",
			rule.Protocol, ppNote, il.Addr().String(), rule.TargetAddr, rule.ID)
		logger.Infof("ingress", "mapping (%s%s) %s -> %s active (rule=%s)",
			rule.Protocol, ppNote, il.Addr().String(), rule.TargetAddr, rule.ID)
	}

	if setMaxWarmPaths && len(connectAddrs) > 0 && effectiveMaxWarmPaths < len(connectAddrs)*effPoolSize {
		logger.Warnf("daemon", "configured --max-warm-paths (%d) is below total pooled targets (%d); some pool slots may fail admission",
			effectiveMaxWarmPaths, len(connectAddrs)*effPoolSize)
	}
	logger.Infof("daemon", "daemon started (node=%s role=%s perf_profile=%s pool_size=%d max_warm_paths=%d peers=%d)",
		id.NodeID, id.Role, normProf, effPoolSize, effectiveMaxWarmPaths, len(peerStore.ListPeers()))
	fmt.Println()
	if err := admin.Listen(); err != nil {
		managedLog("management listener unavailable: %v", err)
	}
	var profilesWG sync.WaitGroup
	if *profiles != "" {
		profilesWG.Add(1)
		go func() {
			defer profilesWG.Done()
			profileCtx := ctx
			if *resumeTCP {
				profileCtx = tunnels.WithTCPResume(ctx)
			}
			tunnels.Watch(profileCtx, profileMonitor, *profiles, id, peerStore, func(format string, a ...any) { logger.Infof("tunnels", format, a...) })
		}()
	}
	fmt.Println("Daemon running. Press Ctrl+C to shut down gracefully...")

	var statusCh <-chan time.Time
	var ticker *time.Ticker
	if *statusEvery > 0 {
		ticker = time.NewTicker(*statusEvery)
		defer ticker.Stop()
		statusCh = ticker.C
	}

	for {
		select {
		case <-signals.Done():
			stop()
			deadline, finish := context.WithTimeout(context.Background(), *drainTimeout)
			logger.Infof("daemon", "closing stream admission; grace period %s", *drainTimeout)
			remaining := drain.Wait(deadline)
			finish()
			logger.Infof("daemon", "drain complete; unfinished streams=%d", remaining)
			cancelDaemon()
			fmt.Println("\nShutting down daemon gracefully...")
			logger.Infof("daemon", "shutting down gracefully")
			shCtx, shCancel := context.WithTimeout(context.Background(), 3*time.Second)
			if panelSrv != nil {
				_ = panelSrv.Shutdown(shCtx)
			}
			if pprofSrv != nil {
				_ = pprofSrv.Shutdown(shCtx)
			}
			_ = apiSrv.Shutdown(shCtx)
			shCancel()

			ingressMu.RLock()
			for _, il := range activeIngressMap {
				_ = il.Close()
			}
			ingressMu.RUnlock()
			pm.Wait()
			profilesWG.Wait()
			logger.Infof("daemon", "daemon stopped cleanly")
			fmt.Println("Daemon stopped cleanly.")
			return
		case <-statusCh:
			snap := pm.Snapshot()
			if rows := profileMonitor.Snapshot(); len(rows) > 0 {
				fmt.Printf("[%s] [Summary] Profiles: %s\n", time.Now().Format("15:04:05"), doctor.ProfileSummary(rows))
			} else {
				fmt.Printf("[%s] [Summary] Active Paths: %d/%d | Connectors: %d\n",
					time.Now().Format("15:04:05"), len(snap.ActivePaths), snap.MaxWarmPaths, len(snap.Connectors))
			}
			for _, p := range snap.ActivePaths {
				fmt.Printf("  -> %s (%s) state=%s score=%.1f loss=%.1f%% rtt=%v ewma=%v last_seen=%s\n",
					p.Info.PathID, p.Direction, p.Info.State, p.Info.Score, p.Info.LossRate*100,
					p.Info.LastRTT.Round(time.Microsecond),
					p.Info.EWMARTT.Round(time.Microsecond),
					p.Info.LastSeen.Format("15:04:05"))
			}
			for _, c := range snap.Connectors {
				fmt.Printf("  -> target=%s state=%s attempts=%d\n", c.TargetAddr, c.State, c.Attempts)
			}
		}
	}
}

func runLogs(args []string) {
	fs := flag.NewFlagSet("logs", flag.ExitOnError)
	dataDir := fs.String("dir", defaultDataDir(), "Directory where node logs are stored")
	tail := fs.Int("tail", 50, "Number of most recent log entries to display")
	asJSON := fs.Bool("json", false, "Output log entries in JSON format")

	_ = fs.Parse(args)

	if *tail <= 0 {
		exitWithError(*asJSON, 2, "--tail must be greater than 0")
	}

	logPath := logs.LogFilePath(*dataDir)
	entries, err := logs.ReadTail(logPath, *tail)
	if err != nil {
		exitWithError(*asJSON, 1, fmt.Sprintf("failed to read logs from %s: %v", logPath, err))
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{
			"log_file": logPath,
			"count":    len(entries),
			"entries":  entries,
		})
		return
	}

	if len(entries) == 0 {
		fmt.Printf("No log entries found in %s.\n", logPath)
		return
	}

	for _, e := range entries {
		fmt.Printf("%s [%s] [%s] %s\n",
			e.Timestamp.Local().Format("2006-01-02 15:04:05"),
			e.Level,
			e.Component,
			e.Message,
		)
	}
}

func runDoctor(args []string) {
	fs := flag.NewFlagSet("doctor", flag.ExitOnError)
	dataDir := fs.String("dir", defaultDataDir(), "Directory where node identity and configuration are stored")
	sockPath := fs.String("socket", "", "Custom path to daemon Unix domain socket (optional)")
	strict := fs.Bool("strict", false, "Return non-zero exit code when warnings are detected")
	asJSON := fs.Bool("json", false, "Output diagnostic report in JSON format")
	mask := fs.Bool("mask", false, "Mask IP addresses for safe sharing in support reports")

	_ = fs.Parse(args)

	rep := doctor.Run(doctor.Options{
		ClientVersion: Version,
		DataDir:       *dataDir,
		SocketPath:    *sockPath,
	})
	if *mask {
		rep = doctor.MaskReport(rep)
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rep)
	} else {
		fmt.Printf("Raah-Daro Diagnostics (%s/%s) — Observed: %s\n",
			rep.OS, rep.Arch, rep.ObservedAt.Format("2006-01-02 15:04:05 UTC"))
		fmt.Printf("  Directory: %s\n\n", rep.DataDir)

		for _, c := range rep.Checks {
			fmt.Printf("  [%-4s] %-22s %s\n", c.Status, c.Name, c.Summary)
			if c.Suggestion != "" {
				fmt.Printf("         Hint: %s\n", c.Suggestion)
				if c.SuggestionFA != "" {
					fmt.Println("         " + c.SuggestionFA)
				}
			}
		}

		fmt.Printf("\nOverall Status: %s (pass=%d warn=%d fail=%d)\n",
			rep.OverallStatus, rep.PassCount, rep.WarnCount, rep.FailCount)
	}

	if rep.FailCount > 0 || (*strict && rep.WarnCount > 0) {
		os.Exit(1)
	}
}

func splitCSV(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if s := strings.TrimSpace(part); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func validateDaemonDuplicatePorts(listenTCP, listenWSS, listenH2, listenSplitHTTP, listenQUIC, listenUDPObfs, listenAsym string) error {
	args := menu.DaemonArgs{
		Listen:     strings.TrimSpace(listenTCP),
		ListenWSS:  strings.TrimSpace(listenWSS),
		ListenQUIC: strings.TrimSpace(listenQUIC),
	}
	if v := strings.TrimSpace(listenH2); v != "" {
		args.ExtraArgs = append(args.ExtraArgs, "--listen-h2", v)
	}
	if v := strings.TrimSpace(listenSplitHTTP); v != "" {
		args.ExtraArgs = append(args.ExtraArgs, "--listen-split-http", v)
	}
	if v := strings.TrimSpace(listenUDPObfs); v != "" {
		args.ExtraArgs = append(args.ExtraArgs, "--listen-udp-obfs", v)
	}
	if v := strings.TrimSpace(listenAsym); v != "" {
		args.ExtraArgs = append(args.ExtraArgs, "--listen-asymmetric", v)
	}
	if args.Listen == "" && args.ListenWSS == "" && args.ListenQUIC == "" && len(args.ExtraArgs) == 0 {
		return nil
	}
	return menu.ValidateDaemonArgsPorts(args)
}

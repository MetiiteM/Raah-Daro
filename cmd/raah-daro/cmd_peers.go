package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"raah-daro/internal/api"
	"raah-daro/internal/forwarder"
	"raah-daro/internal/menu"
	"raah-daro/internal/pairing"
	"raah-daro/internal/peer"
	"raah-daro/internal/store"
)

func runPair(args []string) {
	if len(args) < 1 {
		fmt.Println("Usage: raah-daro pair <subcommand> [flags]")
		fmt.Println()
		fmt.Println("Subcommands:")
		fmt.Println("  listen    Listen for incoming pairing requests and generate code")
		fmt.Println("  join      Join a listening peer using a pairing code")
		fmt.Println("  create    Generate a new one-time pairing code without listening")
		fmt.Println("  decode    Decode and inspect a pairing code")
		os.Exit(2)
	}

	subcommand := args[0]
	switch subcommand {
	case "listen":
		runPairListen(args[1:])
	case "join":
		runPairJoin(args[1:])
	case "create":
		runPairCreate(args[1:])
	case "decode":
		runPairDecode(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "Error: unknown pair subcommand %q\n", subcommand)
		os.Exit(2)
	}
}

func runPairListen(args []string) {
	fs := flag.NewFlagSet("pair listen", flag.ExitOnError)
	dataDir := fs.String("dir", defaultDataDir(), "Directory where node identity is stored")
	bind := fs.String("bind", "0.0.0.0:8443", "Local address to bind pairing listener")
	publicAddr := fs.String("public", "", "Public address accessible by peer (e.g. 203.0.113.10:8443)")
	ttl := fs.Duration("ttl", 10*time.Minute, "Pairing code expiration duration")

	_ = fs.Parse(args)

	if !store.Exists(*dataDir) {
		fmt.Fprintf(os.Stderr, "Error: no node identity found in %s. Run 'raah-daro init' first.\n", *dataDir)
		os.Exit(1)
	}

	id, err := store.LoadIdentity(*dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to load node identity: %v\n", err)
		os.Exit(1)
	}

	peerStore, err := peer.NewStore(*dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to initialize peer store: %v\n", err)
		os.Exit(1)
	}

	targetAddr := *publicAddr
	if targetAddr == "" {
		targetAddr = *bind
	}

	mgr := pairing.NewManager()

	code, encoded, err := pairing.GeneratePairingCode(id.Fingerprint, targetAddr, *ttl)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to generate pairing code: %v\n", err)
		os.Exit(1)
	}
	mgr.Register(code, encoded)

	srv, err := pairing.NewServer(id, mgr, peerStore, *bind)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to create pairing listener: %v\n", err)
		os.Exit(1)
	}

	if err := srv.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to start listener on %s: %v\n", *bind, err)
		os.Exit(1)
	}
	defer srv.Close()

	fmt.Println("=== Raah-Daro Pairing Listener Active ===")
	fmt.Println()
	fmt.Printf("  Listening on: %s\n", srv.Addr().String())
	fmt.Printf("  Public Addr:  %s\n", targetAddr)
	fmt.Printf("  Expires In:   %v\n", *ttl)
	fmt.Println()
	fmt.Println(">>> Copy this pairing code to the other server:")
	fmt.Println()
	fmt.Printf("    %s\n", encoded)
	fmt.Println()
	fmt.Println("On the peer node, run:")
	fmt.Printf("    raah-daro pair join %s\n", pairing.JoinLink(encoded))
	fmt.Println()
	fmt.Println("Waiting for peer to connect... (Press Ctrl+C to cancel)")

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)

	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-sigChan:
			fmt.Println("\nPairing listener stopped by user.")
			return
		case <-ticker.C:
			if mgr.Count() == 0 {
				fmt.Println()
				fmt.Println("SUCCESS: Peer paired and authenticated successfully!")
				menu.SyncDataDirOwner(*dataDir)
				peers := peerStore.ListPeers()
				if len(peers) > 0 {
					latest := peers[len(peers)-1]
					fmt.Printf("  Peer Node ID:     %s\n", latest.NodeID)
					fmt.Printf("  Peer Fingerprint: %s\n", latest.Fingerprint)
					fmt.Printf("  Peer Role:        %s\n", latest.Role)
				}
				return
			}
			if code.IsExpired(time.Now().UTC()) {
				fmt.Println("\nPairing code has expired. Listener stopped.")
				return
			}
		}
	}
}

func runPairJoin(args []string) {
	fs := flag.NewFlagSet("pair join", flag.ExitOnError)
	dataDir := fs.String("dir", defaultDataDir(), "Directory where node identity is stored")
	timeout := fs.Duration("timeout", 15*time.Second, "Connection timeout")
	asJSON := fs.Bool("json", false, "Output result in JSON format")

	_ = fs.Parse(args)
	remaining := fs.Args()

	if len(remaining) < 1 {
		exitWithError(*asJSON, 2, "pairing code argument required (e.g. raah-daro pair join RD1-...)")
	}

	rawCode := remaining[0]

	if !store.Exists(*dataDir) {
		exitWithError(*asJSON, 1, fmt.Sprintf("no node identity found in %s. Run 'raah-daro init' first.", *dataDir))
	}

	id, err := store.LoadIdentity(*dataDir)
	if err != nil {
		exitWithError(*asJSON, 1, fmt.Sprintf("failed to load local identity: %v", err))
	}

	peerStore, err := peer.NewStore(*dataDir)
	if err != nil {
		exitWithError(*asJSON, 1, fmt.Sprintf("failed to initialize peer store: %v", err))
	}

	if !*asJSON {
		fmt.Println("Connecting to peer node and authenticating...")
	}
	pairedPeer, err := pairing.JoinPairing(id, rawCode, peerStore, *timeout)
	if err != nil {
		exitWithError(*asJSON, 1, fmt.Sprintf("pairing failed: %v", err))
	}
	menu.SyncDataDirOwner(*dataDir)

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(pairedPeer)
		return
	}

	fmt.Println()
	fmt.Println("SUCCESS: Successfully paired with peer node!")
	fmt.Printf("  Peer Node ID:     %s\n", pairedPeer.NodeID)
	fmt.Printf("  Peer Fingerprint: %s\n", pairedPeer.Fingerprint)
	fmt.Printf("  Peer Role:        %s\n", pairedPeer.Role)
	fmt.Printf("  Peer Address:     %s\n", pairedPeer.LastAddress)
	fmt.Printf("  Paired At:        %s\n", pairedPeer.PairedAt.Format("2006-01-02 15:04:05 UTC"))
}

func runPairCreate(args []string) {
	fs := flag.NewFlagSet("pair create", flag.ExitOnError)
	dataDir := fs.String("dir", defaultDataDir(), "Directory where node identity is stored")
	addr := fs.String("addr", "", "Public address of this node (e.g. 203.0.113.10:8443) [Required]")
	ttl := fs.Duration("ttl", 10*time.Minute, "Expiration duration (e.g. 10m, 30m, 1h)")
	asJSON := fs.Bool("json", false, "Output result in JSON format")

	_ = fs.Parse(args)

	if *addr == "" {
		fmt.Fprintln(os.Stderr, "Error: --addr flag is required (e.g. --addr 203.0.113.10:8443)")
		os.Exit(2)
	}

	if !store.Exists(*dataDir) {
		fmt.Fprintf(os.Stderr, "Error: no node identity found in %s. Run 'raah-daro init' first.\n", *dataDir)
		os.Exit(1)
	}

	id, err := store.LoadIdentity(*dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to load node identity: %v\n", err)
		os.Exit(1)
	}

	code, encoded, err := pairing.GeneratePairingCode(id.Fingerprint, *addr, *ttl)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to generate pairing code: %v\n", err)
		os.Exit(1)
	}

	if *asJSON {
		output := map[string]interface{}{
			"pairing_code": encoded, "join_link": pairing.JoinLink(encoded),
			"address":     code.Address,
			"fingerprint": code.IssuerFingerprint,
			"expires_at":  code.ExpiresAt,
			"ttl_seconds": int(ttl.Seconds()),
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(output)
		return
	}

	fmt.Println("One-Time Pairing Code Generated:")
	fmt.Println()
	fmt.Printf("  Code:        %s\n", encoded)
	fmt.Println("  Join:", pairing.JoinLink(encoded))
	fmt.Println()
	fmt.Printf("  Address:     %s\n", code.Address)
	fmt.Printf("  Fingerprint: %s\n", code.IssuerFingerprint)
	fmt.Printf("  Expires:     %s (%v)\n", code.ExpiresAt.Format("2006-01-02 15:04:05 UTC"), *ttl)
	fmt.Println()
	fmt.Println("Share this code securely with the secondary peer node.")
}

func runPairDecode(args []string) {
	fs := flag.NewFlagSet("pair decode", flag.ExitOnError)
	asJSON := fs.Bool("json", false, "Output result in JSON format")

	_ = fs.Parse(args)
	remaining := fs.Args()

	if len(remaining) < 1 {
		fmt.Fprintln(os.Stderr, "Error: pairing code argument required (e.g. raah-daro pair decode RD1-...)")
		os.Exit(2)
	}

	rawCode := remaining[0]
	code, err := pairing.Decode(rawCode)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to decode pairing code: %v\n", err)
		os.Exit(1)
	}

	now := time.Now().UTC()
	isExpired := code.IsExpired(now)

	if *asJSON {
		output := map[string]interface{}{
			"version":     code.Version,
			"address":     code.Address,
			"fingerprint": code.IssuerFingerprint,
			"expires_at":  code.ExpiresAt,
			"is_expired":  isExpired,
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(output)
		return
	}

	fmt.Println("Decoded Pairing Code:")
	fmt.Printf("  Version:     %d\n", code.Version)
	fmt.Printf("  Address:     %s\n", code.Address)
	fmt.Printf("  Fingerprint: %s\n", code.IssuerFingerprint)
	fmt.Printf("  Expires:     %s (%v)\n", code.ExpiresAt.Format("2006-01-02 15:04:05 UTC"), code.ExpiresAt.Sub(now).Round(time.Second))
	if isExpired {
		fmt.Println("  Status:      EXPIRED")
	} else {
		fmt.Println("  Status:      VALID (Active)")
	}
}

func runPeers(args []string) {
	if len(args) < 1 || strings.HasPrefix(args[0], "-") {
		runPeersList(args)
		return
	}

	switch args[0] {
	case "list":
		runPeersList(args[1:])
	case "remove":
		runPeersRemove(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "Error: unknown peers subcommand %q\n", args[0])
		os.Exit(2)
	}
}

func runPeersList(args []string) {
	fs := flag.NewFlagSet("peers list", flag.ExitOnError)
	dataDir := fs.String("dir", defaultDataDir(), "Directory where node identity is stored")
	asJSON := fs.Bool("json", false, "Output result in JSON format")

	_ = fs.Parse(args)

	peerStore, err := peer.NewStore(*dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to load peer store: %v\n", err)
		os.Exit(1)
	}

	peers := peerStore.ListPeers()

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(peers)
		return
	}

	if len(peers) == 0 {
		fmt.Println("No paired peers found.")
		return
	}

	fmt.Printf("Paired Peers (%d):\n\n", len(peers))
	for i, p := range peers {
		fmt.Printf("[%d] Node ID:     %s\n", i+1, p.NodeID)
		fmt.Printf("    Role:        %s\n", p.Role)
		fmt.Printf("    Address:     %s\n", p.LastAddress)
		fmt.Printf("    Fingerprint: %s\n", p.Fingerprint)
		fmt.Printf("    Paired At:   %s\n", p.PairedAt.Format("2006-01-02 15:04:05 UTC"))
		fmt.Printf("    Status:      %s\n\n", p.Status)
	}
}

func runPeersRemove(args []string) {
	fs := flag.NewFlagSet("peers remove", flag.ExitOnError)
	dataDir := fs.String("dir", defaultDataDir(), "Directory where node identity is stored")
	sockPath := fs.String("socket", "", "Custom path to daemon Unix domain socket (optional)")
	asJSON := fs.Bool("json", false, "Output result in JSON format")
	var skipConfirm bool
	fs.BoolVar(&skipConfirm, "yes", false, "Skip interactive confirmation prompt")
	fs.BoolVar(&skipConfirm, "y", false, "Skip interactive confirmation prompt")

	_ = fs.Parse(args)
	remaining := fs.Args()

	if len(remaining) < 1 {
		exitWithError(*asJSON, 2, "Node ID argument required")
	}

	targetNodeID := remaining[0]

	if !confirmDestructive(
		fmt.Sprintf("Are you sure you want to remove and revoke peer %s? Active tunnel sessions for this peer will be closed immediately.", targetNodeID),
		skipConfirm,
		*asJSON,
	) {
		fmt.Println("Aborted.")
		os.Exit(1)
	}

	sock := *sockPath
	if sock == "" {
		sock = api.SocketPath(*dataDir)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	// Try live daemon Unix Socket first so active sessions are immediately terminated
	rmResp, err := api.NewClient(sock).RemovePeer(ctx, targetNodeID)
	if err == nil {
		if *asJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(rmResp)
			return
		}
		fmt.Printf("Peer %s removed and revoked successfully (%d active session(s) closed).\n",
			targetNodeID, rmResp.DisconnectedSessions)
		return
	}

	if !errors.Is(err, api.ErrDaemonNotRunning) {
		exitWithError(*asJSON, 1, err.Error())
	}

	// Fallback cleanly to offline store removal if daemon is not running
	peerStore, err := peer.NewStore(*dataDir)
	if err != nil {
		exitWithError(*asJSON, 1, fmt.Sprintf("failed to load peer store: %v", err))
	}

	if err := peerStore.RemovePeer(targetNodeID); err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(api.PeerRemoveResponse{
			Removed:              true,
			NodeID:               targetNodeID,
			DisconnectedSessions: 0,
			ObservedAt:           time.Now().UTC(),
		})
		return
	}

	fmt.Printf("Peer %s removed successfully (daemon not running).\n", targetNodeID)
}

func runMap(args []string) {
	if len(args) < 1 || strings.HasPrefix(args[0], "-") {
		runMapList(args)
		return
	}

	switch args[0] {
	case "add":
		runMapAdd(args[1:])
	case "list":
		runMapList(args[1:])
	case "remove":
		runMapRemove(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "Error: unknown map subcommand %q\n", args[0])
		os.Exit(2)
	}
}

func runMapAdd(args []string) {
	fs := flag.NewFlagSet("map add", flag.ExitOnError)
	dataDir := fs.String("dir", defaultDataDir(), "Directory where node configuration is stored")
	proto := fs.String("proto", forwarder.ProtoTCP, "Transport protocol: tcp or udp")
	proxyProto := fs.String("proxy-protocol", "none", "Upstream PROXY protocol header: none or v2 (TCP only)")
	listenAddr := fs.String("listen", "", "Local listen address (e.g. 0.0.0.0:8080 or [::]:8080) [Required]")
	targetAddr := fs.String("target", "", "Remote target address on peer side (e.g. 127.0.0.1:80 or [::1]:80) [Required]")
	asJSON := fs.Bool("json", false, "Output result in JSON format")

	_ = fs.Parse(args)

	if *listenAddr == "" || *targetAddr == "" {
		exitWithError(*asJSON, 2, "both --listen and --target flags are required")
	}

	mapStore, err := forwarder.NewMapStore(*dataDir)
	if err != nil {
		exitWithError(*asJSON, 1, fmt.Sprintf("failed to open mapping store: %v", err))
	}

	rule, err := mapStore.AddRuleWithOptions(forwarder.AddRuleOptions{
		Protocol:      *proto,
		ListenAddr:    *listenAddr,
		TargetAddr:    *targetAddr,
		ProxyProtocol: *proxyProto,
	})
	if err != nil {
		exitWithError(*asJSON, 1, fmt.Sprintf("failed to add mapping: %v", err))
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rule)
		return
	}

	fmt.Println("Port mapping rule added successfully:")
	fmt.Printf("  ID:     %s\n", rule.ID)
	fmt.Printf("  Proto:  %s\n", rule.Protocol)
	if rule.ProxyProtocol != "" {
		fmt.Printf("  Proxy:  PROXY protocol %s\n", rule.ProxyProtocol)
	}
	fmt.Printf("  Listen: %s  --->  Target (via tunnel): %s\n", rule.ListenAddr, rule.TargetAddr)
}

func runMapList(args []string) {
	fs := flag.NewFlagSet("map list", flag.ExitOnError)
	dataDir := fs.String("dir", defaultDataDir(), "Directory where node configuration is stored")
	sockPath := fs.String("socket", "", "Custom path to daemon Unix domain socket (optional)")
	asJSON := fs.Bool("json", false, "Output results in JSON format")

	_ = fs.Parse(args)

	sock := *sockPath
	if sock == "" {
		sock = api.SocketPath(*dataDir)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	liveMaps, err := api.NewClient(sock).GetMappings(ctx)
	if err == nil {
		if *asJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(liveMaps)
			return
		}
		if len(liveMaps.Mappings) == 0 {
			fmt.Println("No port mappings configured.")
			return
		}
		fmt.Printf("Configured Port Mappings (%d) — Live Daemon Stats:\n\n", len(liveMaps.Mappings))
		for _, m := range liveMaps.Mappings {
			status := "unbound"
			if m.Bound {
				status = fmt.Sprintf("active (%s)", m.BoundAddr)
			}
			ppTag := ""
			if m.Rule.ProxyProtocol != "" {
				ppTag = fmt.Sprintf(" proxy=%s", m.Rule.ProxyProtocol)
			}
			pktTag := ""
			if m.Rule.Protocol == forwarder.ProtoUDP || m.PacketsSent > 0 || m.PacketsReceived > 0 || m.PacketsDropped > 0 {
				pktTag = fmt.Sprintf(" pkts=%d/%d(drop=%d)", m.PacketsSent, m.PacketsReceived, m.PacketsDropped)
			}
			fmt.Printf("  [%s] (%s%s) %s  --->  %s | %s | streams=%d/%d bytes=%d/%d%s\n",
				m.Rule.ID, m.Rule.Protocol, ppTag, m.Rule.ListenAddr, m.Rule.TargetAddr,
				status, m.ActiveStreams, m.TotalStreams, m.BytesSent, m.BytesReceived, pktTag)
		}
		return
	}

	if !errors.Is(err, api.ErrDaemonNotRunning) {
		exitWithError(*asJSON, 1, err.Error())
	}

	mapStore, err := forwarder.NewMapStore(*dataDir)
	if err != nil {
		exitWithError(*asJSON, 1, fmt.Sprintf("failed to open mapping store: %v", err))
	}

	rules := mapStore.ListRules()

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rules)
		return
	}

	if len(rules) == 0 {
		fmt.Println("No port mappings configured.")
		return
	}

	fmt.Printf("Configured Port Mappings (%d):\n\n", len(rules))
	for _, r := range rules {
		ppTag := ""
		if r.ProxyProtocol != "" {
			ppTag = fmt.Sprintf(" proxy=%s", r.ProxyProtocol)
		}
		fmt.Printf("  [%s] (%s%s) %s  --->  %s  (enabled: %v)\n",
			r.ID, r.Protocol, ppTag, r.ListenAddr, r.TargetAddr, r.Enabled)
	}
}

func runMapRemove(args []string) {
	fs := flag.NewFlagSet("map remove", flag.ExitOnError)
	dataDir := fs.String("dir", defaultDataDir(), "Directory where node configuration is stored")
	asJSON := fs.Bool("json", false, "Output result in JSON format")
	var skipConfirm bool
	fs.BoolVar(&skipConfirm, "yes", false, "Skip interactive confirmation prompt")
	fs.BoolVar(&skipConfirm, "y", false, "Skip interactive confirmation prompt")

	_ = fs.Parse(args)
	remaining := fs.Args()

	if len(remaining) < 1 {
		exitWithError(*asJSON, 2, "mapping ID argument required")
	}

	ruleID := remaining[0]
	if !confirmDestructive(
		fmt.Sprintf("Are you sure you want to delete port mapping rule %s?", ruleID),
		skipConfirm,
		*asJSON,
	) {
		fmt.Println("Aborted.")
		os.Exit(1)
	}

	mapStore, err := forwarder.NewMapStore(*dataDir)
	if err != nil {
		exitWithError(*asJSON, 1, fmt.Sprintf("failed to open mapping store: %v", err))
	}

	if err := mapStore.RemoveRule(ruleID); err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{
			"removed": true,
			"id":      ruleID,
		})
		return
	}

	fmt.Printf("Mapping %s removed successfully.\n", ruleID)
}

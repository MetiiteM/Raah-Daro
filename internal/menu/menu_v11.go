package menu

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"raah-daro/internal/api"
	"raah-daro/internal/linktest"
	"raah-daro/internal/managed"
	"raah-daro/internal/panel"
	"raah-daro/internal/setuplink"
	"raah-daro/internal/tunnels"
)

var v11Transports = []MenuChoice{
	{Key: "tcp-tls", Label: "tcp-tls          — mTLS 1.3 over TCP (fast, reliable)", IsDefault: true},
	{Key: "wss-tls", Label: "wss-tls          — WebSocket over TLS (CDN-ready)"},
	{Key: "h2-tls", Label: "h2-tls           — Multiplexed HTTP/2 over TLS 1.3"},
	{Key: "split-http", Label: "split-http       — Decoupled GET/POST xHTTP"},
	{Key: "quic", Label: "quic             — Native QUIC over UDP"},
	{Key: "udp-obfs", Label: "udp-obfs         — ChaCha20 obfuscated UDP + FEC"},
	{Key: "wg-udp", Label: "wg-udp           — WireGuard-style AEAD UDP"},
	{Key: "asymmetric-quic", Label: "asymmetric-quic  — Raw-socket Fake-TCP/UDP (CAP_NET_RAW)"},
	{Key: "dnstt", Label: "dnstt            — Emergency DNS TXT carrier (opt-in)"},
	{Key: "icmp", Label: "icmp             — Emergency ICMP Echo carrier (opt-in)"},
	{Key: "l3", Label: "L3 TUN (tcp-tls) — Point-to-point IPv4 TUN interface"},
}

func defaultPortForTransport(proto string) int {
	switch proto {
	case "wss-tls":
		return 19444
	case "h2-tls":
		return 19446
	case "split-http":
		return 19448
	case "quic":
		return 19445
	case "udp-obfs":
		return 19447
	case "wg-udp":
		return 19449
	case "asymmetric-quic":
		return 19450
	case "dnstt":
		return 5353
	case "icmp":
		return 19451
	default:
		return 19443
	}
}

func formatTunnelEndpoint(proto, host string, port int) string {
	switch proto {
	case "tcp-tls", "l3":
		return net.JoinHostPort(host, strconv.Itoa(port))
	case "wss-tls":
		return fmt.Sprintf("wss://%s/rd-ws", net.JoinHostPort(host, strconv.Itoa(port)))
	case "h2-tls":
		return fmt.Sprintf("h2://%s", net.JoinHostPort(host, strconv.Itoa(port)))
	case "split-http":
		return fmt.Sprintf("split-http://%s/api/v1/stream", net.JoinHostPort(host, strconv.Itoa(port)))
	case "quic":
		return fmt.Sprintf("quic://%s", net.JoinHostPort(host, strconv.Itoa(port)))
	case "udp-obfs":
		return fmt.Sprintf("udp-obfs://%s", net.JoinHostPort(host, strconv.Itoa(port)))
	case "wg-udp":
		return fmt.Sprintf("wg-udp://%s", net.JoinHostPort(host, strconv.Itoa(port)))
	case "asymmetric-quic":
		return fmt.Sprintf("asymmetric-quic://%s", net.JoinHostPort(host, strconv.Itoa(port)))
	case "dnstt":
		return fmt.Sprintf("dnstt://%s/t.example.com", net.JoinHostPort(host, strconv.Itoa(port)))
	case "icmp":
		return fmt.Sprintf("icmp://%s", net.JoinHostPort(host, strconv.Itoa(port)))
	default:
		return net.JoinHostPort(host, strconv.Itoa(port))
	}
}

// runSetupIran executes the streamlined Iran setup flow writing directly to tunnels.yaml
// and displaying one unified checksummed rd:// setup link + UTF-8 QR code for Kharej.
func (m *Menu) runSetupIran(ctx context.Context, prefillProto, prefillDir string, prefillMSS int) bool {
	th := m.t()
	m.clearScreen()
	m.renderSubmenuHeader("1", "Setup Iran (Primary Node)", m.formatRolePill(), []string{
		"Writes directly to tunnels.yaml · Auto-initializes Ed25519 · Outputs ONE rd:// link for Kharej",
	})

	// Step 1/4: Direction
	m.printf("\n  %s %s\n", th.title("[Step 1/4]"), th.accent("Tunnel Direction"))
	defDir := prefillDir
	if defDir != "direct" {
		defDir = "reverse"
	}
	dir, err := m.promptChoice("Choose direction", []MenuChoice{
		{Key: "reverse", Label: "Reverse (Kharej dials Iran — Recommended, no inbound port on Kharej)", IsDefault: defDir == "reverse"},
		{Key: "direct", Label: "Direct (Iran dials Kharej)", IsDefault: defDir == "direct"},
	}, defDir)
	if err != nil {
		return m.handleErr(err)
	}

	// Step 2/4: Quick vs Custom
	m.printf("\n  %s %s\n", th.title("[Step 2/4]"), th.accent("Setup Mode"))
	mode, err := m.promptChoice("Choose mode", []MenuChoice{
		{Key: "quick", Label: "Quick Setup (Smart Defaults — 30 seconds)", IsDefault: true},
		{Key: "custom", Label: "Custom / Manual Tunnel (ports, wire profile, pool, MTU/MSS, quota, L3 TUN)"},
	}, "quick")
	if err != nil {
		return m.handleErr(err)
	}

	// Step 3/4: Transport
	m.printf("\n  %s %s\n", th.title("[Step 3/4]"), th.accent("Select Transport"))
	defProto := prefillProto
	if defProto == "" {
		defProto = "tcp-tls"
	}
	proto, err := m.promptChoice("Transport protocol", v11Transports, defProto)
	if err != nil {
		return m.handleErr(err)
	}

	// Step 4/4: Minimal smart-default prompts
	m.printf("\n  %s %s\n", th.title("[Step 4/4]"), th.accent("Endpoint & Settings"))
	name, err := m.promptLine("Tunnel name", "iran-main")
	if err != nil {
		return m.handleErr(err)
	}
	if strings.TrimSpace(name) == "" {
		name = "iran-main"
	}
	pubIP := detectPublicHintIP()
	hostPrompt := "Iran public IP (embedded in rd:// link for Kharej)"
	if dir == "direct" {
		hostPrompt = "Kharej public IP (target Iran will dial)"
		pubIP = ""
	}
	host, err := m.promptLine(hostPrompt, pubIP)
	if err != nil {
		return m.handleErr(err)
	}
	if dir == "direct" && strings.TrimSpace(host) == "" {
		m.errMsg("Kharej public IP is required in Direct mode.")
		m.pause()
		return false
	}
	portDef := defaultPortForTransport(proto)
	portStr, err := m.promptLine("Tunnel port", strconv.Itoa(portDef))
	if err != nil {
		return m.handleErr(err)
	}
	port, perr := strconv.Atoi(strings.TrimSpace(portStr))
	if perr != nil || port < 1 || port > 65535 {
		m.errMsg("Invalid port (must be 1-65535).")
		m.pause()
		return false
	}

	// Check local port availability when Iran listens (reverse mode)
	if dir == "reverse" && proto != "icmp" {
		probeProto := "tcp"
		if proto == "quic" || proto == "udp-obfs" || proto == "wg-udp" || proto == "dnstt" {
			probeProto = "udp"
		}
		if probeProto == "tcp" {
			if ln, lerr := net.Listen("tcp", fmt.Sprintf("0.0.0.0:%d", port)); lerr != nil {
				m.warn(fmt.Sprintf("Port TCP/%d appears occupied: %v", port, lerr))
			} else {
				_ = ln.Close()
			}
		} else {
			if pc, lerr := net.ListenPacket("udp", fmt.Sprintf("0.0.0.0:%d", port)); lerr != nil {
				m.warn(fmt.Sprintf("Port UDP/%d appears occupied: %v", port, lerr))
			} else {
				_ = pc.Close()
			}
		}
	}

	epHost := "0.0.0.0"
	if dir == "direct" && strings.TrimSpace(host) != "" {
		epHost = strings.TrimSpace(host)
	}
	endpoint := formatTunnelEndpoint(proto, epHost, port)

	on := true
	p := tunnels.Profile{
		Name:      strings.TrimSpace(name),
		Enabled:   &on,
		Direction: dir,
		Endpoint:  endpoint,
		CarryUDP:  true,
		Preset:    "balance",
		MSS:       prefillMSS,
	}
	if proto == "l3" {
		p.Mode = "l3"
		p.TunName = "rdtun0"
		p.TunCIDR = "10.200.0.1/30"
		p.PeerCIDR = "10.200.0.2/30"
		p.MTU = 1380
	}

	if mode == "custom" {
		if proto == "asymmetric-quic" {
			wp, wErr := m.promptChoice("Wire profile", []MenuChoice{
				{Key: "fake-tcp", Label: "fake-tcp (Recommended)", IsDefault: true},
				{Key: "udp", Label: "udp"},
			}, "fake-tcp")
			if wErr != nil {
				return m.handleErr(wErr)
			}
			p.WireProfile = wp
		}
		preset, pErr := m.promptChoice("Performance preset", []MenuChoice{
			{Key: "balance", Label: "balance (Recommended)", IsDefault: true},
			{Key: "turbo", Label: "turbo (pool=2, low-latency)"},
			{Key: "aggressive", Label: "aggressive (pool=4, low-latency)"},
			{Key: "throughput", Label: "throughput (pool=4, high-throughput)"},
		}, "balance")
		if pErr != nil {
			return m.handleErr(pErr)
		}
		p.Preset = preset
		if qStr, qErr := m.promptLine("Traffic quota in GB (0 = unlimited)", "0"); qErr == nil {
			if qv, e := strconv.ParseFloat(strings.TrimSpace(qStr), 64); e == nil && qv >= 0 {
				p.QuotaGB = qv
			}
		}
		if mssStr, mErr := m.promptLine("TCP MSS clamp (0 = auto)", strconv.Itoa(p.MSS)); mErr == nil {
			if mv, e := strconv.Atoi(strings.TrimSpace(mssStr)); e == nil && (mv == 0 || (mv >= 536 && mv <= 65495)) {
				p.MSS = mv
			}
		}
		if proto == "l3" {
			if v, e := m.promptLine("TUN interface name", p.TunName); e == nil && v != "" {
				p.TunName = v
			}
			if v, e := m.promptLine("Local TUN CIDR", p.TunCIDR); e == nil && v != "" {
				p.TunCIDR = v
			}
			if v, e := m.promptLine("Peer TUN CIDR", p.PeerCIDR); e == nil && v != "" {
				p.PeerCIDR = v
			}
			if v, e := m.promptLine("TUN MTU", strconv.Itoa(p.MTU)); e == nil {
				if mv, pe := strconv.Atoi(strings.TrimSpace(v)); pe == nil && mv >= 576 && mv <= 9000 {
					p.MTU = mv
				}
			}
		} else {
			if mapStr, e := m.promptLine("Optional port forward (e.g. 0.0.0.0:443=127.0.0.1:443, blank to skip)", ""); e == nil && strings.TrimSpace(mapStr) != "" {
				parts := strings.SplitN(strings.TrimSpace(mapStr), "=", 2)
				if len(parts) == 2 {
					p.Mappings = append(p.Mappings, tunnels.Mapping{
						Listen: strings.TrimSpace(parts[0]),
						Target: strings.TrimSpace(parts[1]),
					})
				}
			}
		}
	}

	// Silently initialize Ed25519 identity on Iran (zero manual pairing step!).
	// Never set p.Peer to Iran's own NodeID; use pending-peer until Kharej proves its identity.
	if _, err := setuplink.EnsureIdentity(m.opts.DataDir, "primary"); err != nil {
		m.errMsg("Failed to initialize node identity: " + err.Error())
		m.pause()
		return false
	}
	if p.Peer == "" {
		p.Peer = setuplink.PendingPeerSentinel
	}

	if err := m.saveProfileToYAML(ctx, p); err != nil {
		m.errMsg("Failed to save tunnel to tunnels.yaml: " + err.Error())
		m.pause()
		return false
	}

	if m.svc != nil && m.svc.Available() {
		_ = m.svc.Control("enable", m.opts.ServiceName)
		_ = m.svc.Control("restart", m.opts.ServiceName)
	}

	linkHost := strings.TrimSpace(host)
	if dir == "direct" {
		linkHost = detectPublicHintIP()
	}
	env, err := setuplink.BuildEnvelopeFromProfile(m.opts.DataDir, linkHost, p, 3)
	if err != nil {
		m.errMsg("Saved tunnel, but failed to build rd:// link: " + err.Error())
		m.pause()
		return false
	}
	var stopBoot func()
	if dir == "reverse" {
		if bPort, stopFn, bErr := setuplink.StartBootstrapListener(ctx, m.opts.DataDir, "0.0.0.0:0"); bErr == nil {
			env.BootstrapPort = bPort
			stopBoot = stopFn
		}
	}
	link, err := setuplink.EncodeBundle(env)
	if err != nil {
		if stopBoot != nil {
			stopBoot()
		}
		m.errMsg("Saved tunnel, but failed to encode rd:// link: " + err.Error())
		m.pause()
		return false
	}

	m.println()
	m.ok(fmt.Sprintf("Tunnel %q saved to tunnels.yaml (%s · %s)", p.Name, p.Direction, proto))
	m.println()
	m.println("  " + th.title("Paste this ONE setup link on Kharej ([2] Setup Kharej):"))
	m.println("  " + th.accent(link))
	m.println()
	m.println("  " + th.muted("Or run headless on Kharej:"))
	m.printf("  %s\n\n", th.brand(fmt.Sprintf("sudo rd addtunnel '%s'", link)))
	if qr, qerr := panel.RenderQRTerminalUTF8(link, !m.opts.NoColor); qerr == nil && qr != "" {
		m.println(qr)
	}
	if stopBoot != nil {
		m.info(fmt.Sprintf("Bootstrap TLS 1.3 listener active on port %d — press Enter ONLY after Kharej connects (or to close).", env.BootstrapPort))
		m.pause()
		stopBoot()
	} else {
		m.pause()
	}
	return false
}

// runSetupKharej executes the streamlined 1-step Kharej setup flow.
func (m *Menu) runSetupKharej(ctx context.Context) bool {
	m.clearScreen()
	m.renderSubmenuHeader("2", "Setup Kharej (Secondary Node)", m.formatRolePill(), []string{
		"1-step instant sync via rd:// setup link (zero manual pairing needed)",
	})
	choice, err := m.promptChoice("Choose setup method", []MenuChoice{
		{Key: "link", Label: "Paste rd:// Setup Link (1-Step Instant Sync — Recommended)", IsDefault: true},
		{Key: "manual", Label: "Manual / Custom Setup"},
	}, "link")
	if err != nil {
		return m.handleErr(err)
	}
	if choice == "manual" {
		return m.runSetupKharejManual(ctx)
	}
	link, err := m.promptLine("Paste rd:// setup link from Iran", "")
	if err != nil {
		return m.handleErr(err)
	}
	if strings.TrimSpace(link) == "" {
		m.warn("No link provided.")
		m.pause()
		return false
	}
	p, env, err := setuplink.ApplyBundle(ctx, m.opts.DataDir, m.opts.SocketPath, link, "secondary")
	if err != nil {
		m.errMsg("Failed to apply rd:// link: " + err.Error())
		m.pause()
		return false
	}
	m.ok(fmt.Sprintf("Synced tunnel %q (%s -> %s)", p.Name, p.Direction, p.Endpoint))
	if env.PeerNodeID != "" {
		m.ok("Trusted Iran Ed25519 identity: " + shortHex(env.PeerNodeID, 12))
	}
	if m.svc != nil && m.svc.Available() {
		_ = m.svc.Control("enable", m.opts.ServiceName)
		_ = m.svc.Control("restart", m.opts.ServiceName)
		time.Sleep(1200 * time.Millisecond)
		st := m.svc.IsActive(m.opts.ServiceName)
		if st == "active" {
			m.ok("CONNECTED / Service active! Verify live peer status in [3] Manage -> [1] Tunnels.")
		} else {
			m.errMsg(fmt.Sprintf("Service state: %s. Inspect: journalctl -u %s -n 30 --no-pager", st, m.opts.ServiceName))
		}
	}
	m.pause()
	return false
}

// runSetupKharejManual provides a dedicated Kharej (secondary) manual setup flow
// with proper direction semantics (Reverse: Kharej dials Iran; Direct: Kharej listens on 0.0.0.0).
func (m *Menu) runSetupKharejManual(ctx context.Context) bool {
	th := m.t()
	m.clearScreen()
	m.renderSubmenuHeader("2", "Setup Kharej (Manual / Custom)", m.formatRolePill(), []string{
		"Secondary node · Saves cleanly to tunnels.yaml · Initializes Ed25519 identity automatically",
	})

	m.printf("\n  %s %s\n", th.title("[Step 1/4]"), th.accent("Tunnel Direction (from Kharej perspective)"))
	modeChoice, err := m.promptChoice("Choose topology", []MenuChoice{
		{Key: "reverse", Label: "Reverse (Kharej dials Iran IP — Recommended, no inbound port on Kharej)", IsDefault: true},
		{Key: "direct", Label: "Direct (Kharej listens on 0.0.0.0:<port>; Iran dials Kharej)"},
	}, "reverse")
	if err != nil {
		return m.handleErr(err)
	}

	m.printf("\n  %s %s\n", th.title("[Step 2/4]"), th.accent("Setup Mode"))
	setupMode, err := m.promptChoice("Choose mode", []MenuChoice{
		{Key: "quick", Label: "Quick Setup (Smart Defaults)", IsDefault: true},
		{Key: "custom", Label: "Custom / Fine-Tune (preset, quota, MSS, wire profile)"},
	}, "quick")
	if err != nil {
		return m.handleErr(err)
	}

	m.printf("\n  %s %s\n", th.title("[Step 3/4]"), th.accent("Select Transport"))
	proto, err := m.promptChoice("Transport protocol", v11Transports, "tcp-tls")
	if err != nil {
		return m.handleErr(err)
	}

	m.printf("\n  %s %s\n", th.title("[Step 4/4]"), th.accent("Endpoint & Settings"))
	name, err := m.promptLine("Tunnel name", "kharej-main")
	if err != nil {
		return m.handleErr(err)
	}
	if strings.TrimSpace(name) == "" {
		name = "kharej-main"
	}
	portDef := defaultPortForTransport(proto)
	portStr, err := m.promptLine("Tunnel port", strconv.Itoa(portDef))
	if err != nil {
		return m.handleErr(err)
	}
	port, perr := strconv.Atoi(strings.TrimSpace(portStr))
	if perr != nil || port < 1 || port > 65535 {
		m.errMsg("Invalid port (must be 1-65535).")
		m.pause()
		return false
	}

	// In tunnels.yaml semantics on each node:
	// - "direct" = THIS node dials remote (used by Kharej in Reverse topology)
	// - "reverse" = THIS node listens on 0.0.0.0 (used by Kharej in Direct topology)
	var nodeDir, endpoint string
	if modeChoice == "reverse" {
		iranIP, iErr := m.promptLine("Iran public IP (target Kharej will dial)", "")
		if iErr != nil {
			return m.handleErr(iErr)
		}
		iranIP = strings.TrimSpace(iranIP)
		if iranIP == "" {
			m.errMsg("Iran public IP is required when Kharej dials out.")
			m.pause()
			return false
		}
		nodeDir = "direct"
		endpoint = formatTunnelEndpoint(proto, iranIP, port)
	} else {
		nodeDir = "reverse"
		endpoint = formatTunnelEndpoint(proto, "0.0.0.0", port)
	}

	on := true
	p := tunnels.Profile{
		Name:      strings.TrimSpace(name),
		Peer:      setuplink.PendingPeerSentinel,
		Enabled:   &on,
		Direction: nodeDir,
		Endpoint:  endpoint,
		CarryUDP:  true,
		Preset:    "balance",
	}
	if proto == "l3" {
		p.Mode = "l3"
		p.TunName = "rdtun0"
		p.TunCIDR = "10.200.0.2/30"
		p.PeerCIDR = "10.200.0.1/30"
		p.MTU = 1380
	}
	if setupMode == "custom" {
		if proto == "asymmetric-quic" {
			if wp, wErr := m.promptChoice("Wire profile", []MenuChoice{
				{Key: "fake-tcp", Label: "fake-tcp (Recommended)", IsDefault: true},
				{Key: "udp", Label: "udp"},
			}, "fake-tcp"); wErr == nil {
				p.WireProfile = wp
			}
		}
		if preset, pErr := m.promptChoice("Performance preset", []MenuChoice{
			{Key: "balance", Label: "balance (Recommended)", IsDefault: true},
			{Key: "turbo", Label: "turbo (pool=2, low-latency)"},
			{Key: "aggressive", Label: "aggressive (pool=4, low-latency)"},
			{Key: "throughput", Label: "throughput (pool=4, high-throughput)"},
		}, "balance"); pErr == nil {
			p.Preset = preset
		}
		if qStr, qErr := m.promptLine("Traffic quota in GB (0 = unlimited)", "0"); qErr == nil {
			if qv, e := strconv.ParseFloat(strings.TrimSpace(qStr), 64); e == nil && qv >= 0 {
				p.QuotaGB = qv
			}
		}
		if mssStr, mErr := m.promptLine("TCP MSS clamp (0 = auto)", "0"); mErr == nil {
			if mv, e := strconv.Atoi(strings.TrimSpace(mssStr)); e == nil && (mv == 0 || (mv >= 536 && mv <= 65495)) {
				p.MSS = mv
			}
		}
	}

	if _, err := setuplink.EnsureIdentity(m.opts.DataDir, "secondary"); err != nil {
		m.errMsg("Failed to initialize secondary identity: " + err.Error())
		m.pause()
		return false
	}
	if err := m.saveProfileToYAML(ctx, p); err != nil {
		m.errMsg("Failed to save tunnel to tunnels.yaml: " + err.Error())
		m.pause()
		return false
	}
	m.ok(fmt.Sprintf("Saved Kharej tunnel %q (%s -> %s) to tunnels.yaml.", p.Name, modeChoice, p.Endpoint))
	m.info("Remember to trust Iran's Ed25519 identity (or use the 1-step rd:// link) before starting.")
	if m.svc != nil && m.svc.Available() {
		_ = m.svc.Control("enable", m.opts.ServiceName)
		_ = m.svc.Control("restart", m.opts.ServiceName)
	}
	m.pause()
	return false
}

// menuManageV11 renders the clean, flat Manage submenu.
func (m *Menu) menuManageV11(ctx context.Context) bool {
	for {
		if ctx.Err() != nil {
			return false
		}
		m.clearScreen()
		m.renderSubmenuHeader("3", "Manage", m.formatRolePill(), []string{
			"Tunnels · Connection Test · Web Panel · Local Proxy · Backup · Advanced",
		})
		m.println()
		m.renderMenuItem("1", "Tunnels", "list · status · edit · restart · delete · rd:// link")
		m.renderMenuItem("2", "Connection Test", "Iran-hosted coordinator (Reverse & Direct + live sync)")
		m.renderMenuItem("3", "Web Panel", "URL · port · password · enable/disable")
		m.renderMenuItem("4", "Local Proxy", "SOCKS5 / HTTP CONNECT")
		m.renderMenuItem("5", "Backup & Restore", ".rdbak encrypted archive")
		m.renderMenuItem("6", "Advanced", "kernel · xray · diagnostics · daemon.env migrate · update")
		m.renderMenuItem("0", "Back", "")
		m.println()

		c, err := m.promptLine("Select [0-6]", "0")
		if err != nil {
			return m.handleErr(err)
		}
		switch strings.TrimSpace(c) {
		case "0", "b", "q", "":
			return false
		case "1":
			if m.profiles(ctx) {
				return true
			}
			m.pause()
		case "2":
			if m.runCoordTestMenu(ctx) {
				return true
			}
		case "3":
			if m.menuWebPanel() {
				return true
			}
		case "4":
			if e := m.operator(ctx, "y"); e != nil {
				m.errMsg(e.Error())
			}
			m.pause()
		case "5":
			if m.menuBackupRestore() {
				return true
			}
		case "6":
			if m.menuAdvancedV11(ctx) {
				return true
			}
		}
	}
}

func (m *Menu) menuAdvancedV11(ctx context.Context) bool {
	for {
		m.clearScreen()
		m.renderSubmenuHeader("A", "Advanced", m.formatRolePill(), nil)
		m.println()
		m.renderMenuItem("1", "Live Status & Doctor", "paths · health · events")
		m.renderMenuItem("2", "Carriers & Routing Policy", "10-carrier toggles · pin · drain")
		m.renderMenuItem("3", "Ports & Xray / 3x-ui Sync", "mappings · discovery")
		m.renderMenuItem("4", "Kernel, BBR & Firewall", "sysctl · MTU · ufw")
		m.renderMenuItem("5", "Migrate Legacy daemon.env -> tunnels.yaml", "non-destructive one-time import")
		m.renderMenuItem("6", "Identity & Manual Pairing", "node.json · peers.json")
		m.renderMenuItem("7", "Telegram Bot", "alerts & status")
		m.renderMenuItem("8", "Service & Legacy Endpoints", "systemd · raw daemon.env")
		m.renderMenuItem("0", "Back", "")
		m.println()
		c, err := m.promptLine("Select [0-8]", "0")
		if err != nil {
			return m.handleErr(err)
		}
		switch strings.TrimSpace(c) {
		case "0", "b", "q", "":
			return false
		case "1":
			if m.menuStatusAndHealth(ctx) {
				return true
			}
		case "2":
			if m.menuPolicyAndTransports(ctx) {
				return true
			}
		case "3":
			if m.menuMappingsAndIntegrate(ctx) {
				return true
			}
		case "4":
			if m.menuOpsOptimizer(ctx) {
				return true
			}
		case "5":
			p, migrated, err := MigrateLegacyDaemonEnv(m.opts.DataDir, m.opts.EnvFile)
			if err != nil {
				m.errMsg("Migration failed: " + err.Error())
			} else if !migrated {
				m.info("No migration needed (tunnels.yaml already exists or daemon.env is empty).")
			} else {
				m.ok(fmt.Sprintf("Migrated legacy daemon.env to tunnels.yaml profile %q (%s -> %s).", p.Name, p.Direction, p.Endpoint))
			}
			m.pause()
		case "6":
			if m.menuIdentityAndPairing(ctx) {
				return true
			}
		case "7":
			if m.menuTelegramBot(ctx) {
				return true
			}
		case "8":
			if m.menuServiceAndEndpoints() {
				return true
			}
		}
	}
}

func (m *Menu) runCoordTestMenu(ctx context.Context) bool {
	th := m.t()
	m.clearScreen()
	m.renderSubmenuHeader("T", "Connection Test (Dual-Side Sync)", m.formatRolePill(), []string{
		"Iran ALWAYS hosts the coordinator · Runs Reverse & Direct separately · Live sync to both sides",
	})
	m.println()
	m.renderMenuItem("1", "Start Coordinator on Iran", "generates 1 copyable command/code for Kharej")
	m.renderMenuItem("2", "Join from Kharej", "paste RD-TEST1|... code and watch live dual-synced results")
	m.renderMenuItem("3", "Legacy Manual Link Test", "single-direction token test / spoof scan")
	m.renderMenuItem("0", "Back", "")
	m.println()
	c, err := m.promptLine("Select [0-3]", "1")
	if err != nil {
		return m.handleErr(err)
	}
	renderCoord := func(s linktest.CoordSnapshot) {
		m.printf("\n  %s Phase=%s · Progress=%d%% · Peer=%v\n", th.title("CONNECTION TEST"), s.Phase, s.Percent, s.PeerConnected)
		m.println("  " + th.accent("Reverse (Kharej → Iran):"))
		for _, r := range s.ReverseRows {
			m.printf("    %-16s %-9s RTT=%6.1fms Loss=%5.1f%% Score=%d\n", r.Protocol, r.Status, r.RTTMs, r.LossPct, r.Score)
		}
		m.println("  " + th.accent("Direct (Iran → Kharej):"))
		for _, r := range s.DirectRows {
			m.printf("    %-16s %-9s RTT=%6.1fms Loss=%5.1f%% Score=%d\n", r.Protocol, r.Status, r.RTTMs, r.LossPct, r.Score)
		}
		if s.Done {
			m.println("\n  " + th.ok("=== BEST SETTINGS ==="))
			if s.Best.BestReverse != nil {
				m.printf("    Best Reverse : %s (RTT %.1fms, Score %d)\n", s.Best.BestReverse.Protocol, s.Best.BestReverse.RTTMs, s.Best.BestReverse.Score)
			}
			if s.Best.BestDirect != nil {
				m.printf("    Best Direct  : %s (RTT %.1fms, Score %d)\n", s.Best.BestDirect.Protocol, s.Best.BestDirect.RTTMs, s.Best.BestDirect.Score)
			}
			m.printf("    Preset=%s · PathMTU=%d · TCPMSSClamp=%d · Heartbeat=%ds\n",
				s.Best.RecommendedPreset, s.Best.PathMTU, s.Best.TCPMSSClamp, s.Best.HeartbeatSec)
		}
	}

	switch strings.TrimSpace(c) {
	case "1":
		pubHost := detectPublicHintIP()
		h, err := m.promptLine("Iran public IP for join code", pubHost)
		if err != nil {
			return m.handleErr(err)
		}
		coord, err := linktest.StartCoordinator(ctx, linktest.CoordinatorConfig{
			BindAddr:   "0.0.0.0",
			PublicHost: h,
		})
		if err != nil {
			m.errMsg(err.Error())
			m.pause()
			return false
		}
		defer coord.Stop()
		snap := coord.Snapshot()
		m.ok("Coordinator ready! Run this on Kharej:")
		m.println("  " + th.brand(snap.JoinCommand))
		m.println("  " + th.muted("Or paste code in Kharej Web Panel: "+snap.Code))
		ch, unsub := coord.Subscribe()
		defer unsub()
		var final linktest.CoordSnapshot
		for s := range ch {
			final = s
			if s.Done || s.Percent%25 == 0 || s.Phase != "waiting_peer" {
				renderCoord(s)
			}
			if s.Done {
				break
			}
		}
		if final.Done && final.Best.BestReverse != nil {
			if ok, e := m.promptConfirm("Create tunnel now with winner ("+final.Best.BestReverse.Protocol+" reverse)?", true); e == nil && ok {
				return m.runSetupIran(ctx, final.Best.BestReverse.Protocol, "reverse", final.Best.TCPMSSClamp)
			}
		}
		m.pause()
	case "2":
		code, err := m.promptLine("Paste RD-TEST1|... code from Iran", "")
		if err != nil {
			return m.handleErr(err)
		}
		final, err := linktest.JoinCoordinator(ctx, code, "0.0.0.0", func(s linktest.CoordSnapshot) {
			if s.Done || s.Percent%25 == 0 {
				renderCoord(s)
			}
		})
		if err != nil {
			m.errMsg(err.Error())
		} else {
			renderCoord(final)
		}
		m.pause()
	case "3":
		if err := m.handleLinkTestMenu(ctx); err != nil {
			m.errMsg(err.Error())
		}
	}
	return false
}

func (m *Menu) saveProfileToYAML(ctx context.Context, p tunnels.Profile) error {
	path := filepath.Join(m.opts.DataDir, "tunnels.yaml")
	_, err := os.Stat(m.opts.SocketPath)
	if !errors.Is(err, os.ErrNotExist) {
		c := api.NewClient(m.opts.SocketPath)
		v, lerr := c.Manage(ctx, managed.Request{Action: "list"})
		if lerr == nil {
			_, serr := c.Manage(ctx, managed.Request{Action: "save", Revision: v.Revision, Profile: p})
			return serr
		}
	}
	if err := os.MkdirAll(m.opts.DataDir, 0700); err != nil {
		return err
	}
	_, rev, _, err := tunnels.ReadProfiles(path)
	if err != nil {
		return err
	}
	return tunnels.EditProfile(path, rev, "", p, func(tunnels.Profile) error { return nil })
}

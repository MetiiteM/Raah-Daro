package menu

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"raah-daro/internal/api"
	"raah-daro/internal/panel"
	"raah-daro/internal/setuplink"
	"raah-daro/internal/tunnels"
)

var transportChoices = []MenuChoice{
	{Key: "tcp-tls", Label: "tcp-tls          — mTLS 1.3 over TCP (fast, reliable)", IsDefault: true},
	{Key: "wss-tls", Label: "wss-tls          — WebSocket over TLS (CDN-ready)"},
	{Key: "h2-tls", Label: "h2-tls           — Multiplexed HTTP/2 over TLS 1.3"},
	{Key: "split-http", Label: "split-http       — Decoupled GET/POST xHTTP"},
	{Key: "quic", Label: "quic             — Native QUIC over UDP"},
	{Key: "udp-obfs", Label: "udp-obfs         — ChaCha20 obfuscated UDP + FEC"},
	{Key: "wg-udp", Label: "wg-udp           — WireGuard-style AEAD UDP"},
	{Key: "asymmetric-quic", Label: "asymmetric-quic (Fake-TCP / Asymmetric Spoof) — requires CAP_NET_RAW"},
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

func isUDPTransport(proto string) bool {
	return proto == "quic" || proto == "udp-obfs" || proto == "wg-udp" || proto == "dnstt"
}

func formatTunnelEndpoint(proto, host string, port int) string {
	hp := net.JoinHostPort(host, strconv.Itoa(port))
	switch proto {
	case "tcp-tls", "l3":
		return hp
	case "wss-tls":
		return "wss://" + hp + "/rd-ws"
	case "h2-tls":
		return "h2://" + hp
	case "split-http":
		return "split-http://" + hp + "/api/v1/stream"
	case "quic":
		return "quic://" + hp
	case "udp-obfs":
		return "udp-obfs://" + hp
	case "wg-udp":
		return "wg-udp://" + hp
	case "asymmetric-quic":
		return "asymmetric-quic://" + hp
	case "dnstt":
		return "dnstt://" + hp + "/t.example.com"
	case "icmp":
		return "icmp://" + hp
	default:
		return hp
	}
}

func (m *Menu) saveProfileAtomic(p tunnels.Profile) error {
	if err := os.MkdirAll(m.opts.DataDir, 0700); err != nil {
		return err
	}
	tPath := filepath.Join(m.opts.DataDir, "tunnels.yaml")
	f, _, _, err := tunnels.ReadProfiles(tPath)
	if err != nil {
		return err
	}
	f.Tunnels = append(f.Tunnels, p)
	if err := tunnels.SaveAtomic(tPath, f); err != nil {
		return err
	}
	syncDataDirOwner(m.opts.DataDir)
	return nil
}

func (m *Menu) daemonOnline(ctx context.Context) bool {
	if m.svc != nil && m.svc.Available() {
		return m.svc.IsActive(m.opts.ServiceName) == "active"
	}
	cctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	_, err := api.NewClient(m.opts.SocketPath).GetStatus(cctx)
	return err == nil
}

func (m *Menu) promptCustomTune(p *tunnels.Profile, proto, role string) error {
	if proto == "asymmetric-quic" {
		wp, err := m.promptChoice("Wire profile", []MenuChoice{
			{Key: "fake-tcp", Label: "fake-tcp (Recommended)", IsDefault: true},
			{Key: "udp", Label: "udp"},
		}, "fake-tcp")
		if err != nil {
			return err
		}
		p.WireProfile = wp
	}
	preset, err := m.promptChoice("Performance preset", []MenuChoice{
		{Key: "balance", Label: "balance (Recommended)", IsDefault: true},
		{Key: "turbo", Label: "turbo (pool=2, low-latency)"},
		{Key: "aggressive", Label: "aggressive (pool=4, low-latency)"},
		{Key: "throughput", Label: "throughput (pool=4, high-throughput)"},
	}, "balance")
	if err != nil {
		return err
	}
	p.Preset = preset
	if qStr, e := m.promptLine("Traffic quota in GB (0 = unlimited)", "0"); e == nil {
		if qv, pe := strconv.ParseFloat(strings.TrimSpace(qStr), 64); pe == nil && qv >= 0 {
			p.QuotaGB = qv
		}
	}
	if mssStr, e := m.promptLine("TCP MSS clamp (0 = auto)", strconv.Itoa(p.MSS)); e == nil {
		if mv, pe := strconv.Atoi(strings.TrimSpace(mssStr)); pe == nil && (mv == 0 || (mv >= 536 && mv <= 65495)) {
			p.MSS = mv
		}
	}
	if proto == "l3" {
		p.TunName = "rdtun0"
		if role == "secondary" {
			p.TunCIDR, p.PeerCIDR = "10.200.0.2/30", "10.200.0.1/30"
		} else {
			p.TunCIDR, p.PeerCIDR = "10.200.0.1/30", "10.200.0.2/30"
		}
		p.MTU = 1380
		if v, e := m.promptLine("TUN name", p.TunName); e == nil && v != "" {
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
		if raw, e := m.promptLine("Optional forward (0.0.0.0:443=127.0.0.1:443|127.0.0.1:444, blank skip)", ""); e == nil && strings.TrimSpace(raw) != "" {
			parts := strings.SplitN(strings.TrimSpace(raw), "=", 2)
			if len(parts) == 2 {
				p.Mappings = append(p.Mappings, tunnels.Mapping{
					Listen: strings.TrimSpace(parts[0]),
					Target: strings.TrimSpace(parts[1]),
				})
			}
		}
	}
	return nil
}

// runSetupIran executes the 4-step Iran (primary) tunnel setup writing atomically to
// tunnels.yaml, starting daemon-hosted bootstrap, and printing ONE rd:// link & QR.
func (m *Menu) runSetupIran(ctx context.Context, prefillProto, prefillDir string, prefillMSS int) bool {
	m.clearScreen()
	m.renderSectionTitle("1", "Setup Iran (Primary Node)", "Single source: tunnels.yaml · Auto Ed25519 · Outputs ONE rd:// link & QR")
	p := m.p()

	// Step 1/4: Direction
	m.printf("\n  %s %s\n", p.amber("[Step 1/4]"), p.bold("Direction"))
	defDir := prefillDir
	if defDir != "direct" {
		defDir = "reverse"
	}
	dir, err := m.promptChoice("Choose direction", []MenuChoice{
		{Key: "reverse", Label: "Reverse (Kharej dials Iran — Recommended)", IsDefault: defDir == "reverse"},
		{Key: "direct", Label: "Direct (Iran dials Kharej)", IsDefault: defDir == "direct"},
	}, defDir)
	if err != nil {
		return m.handleErr(err)
	}

	// Step 2/4: Mode
	m.printf("\n  %s %s\n", p.amber("[Step 2/4]"), p.bold("Setup Mode"))
	mode, err := m.promptChoice("Choose mode", []MenuChoice{
		{Key: "quick", Label: "Quick Setup (Smart Defaults)", IsDefault: true},
		{Key: "custom", Label: "Custom / Manual Fine-Tune (preset, quota, MSS, mappings, L3 TUN)"},
	}, "quick")
	if err != nil {
		return m.handleErr(err)
	}

	// Step 3/4: Transport
	m.printf("\n  %s %s\n", p.amber("[Step 3/4]"), p.bold("Transport"))
	defProto := prefillProto
	if defProto == "" {
		defProto = "tcp-tls"
	}
	proto, err := m.promptChoice("Select transport", transportChoices, defProto)
	if err != nil {
		return m.handleErr(err)
	}

	// Step 4/4: Endpoint & live port validation
	m.printf("\n  %s %s\n", p.amber("[Step 4/4]"), p.bold("Endpoint & Validation"))
	name, err := m.promptLine("Tunnel name", "iran-main")
	if err != nil {
		return m.handleErr(err)
	}
	if strings.TrimSpace(name) == "" {
		name = "iran-main"
	}
	hostPrompt := "Iran public IP (embedded in rd:// link for Kharej)"
	hostDef := detectPublicHintIP()
	if dir == "direct" {
		hostPrompt = "Kharej public IP (target Iran will dial)"
		hostDef = ""
	}
	host, err := m.promptLine(hostPrompt, hostDef)
	if err != nil {
		return m.handleErr(err)
	}
	host = strings.TrimSpace(host)
	if dir == "direct" && host == "" {
		m.errMsg("Kharej public IP is required in Direct mode.")
		m.pause()
		return false
	}
	portStr, err := m.promptLine("Tunnel port", strconv.Itoa(defaultPortForTransport(proto)))
	if err != nil {
		return m.handleErr(err)
	}
	port, perr := strconv.Atoi(strings.TrimSpace(portStr))
	if perr != nil || port < 1 || port > 65535 {
		m.errMsg("Invalid port (must be 1-65535).")
		m.pause()
		return false
	}

	linkHost := host
	if dir == "direct" {
		linkHost, err = m.promptLine("Iran address reachable from Kharej for pairing", detectPublicHintIP())
		if err != nil {
			return m.handleErr(err)
		}
	}
	linkHost = strings.TrimSpace(linkHost)
	if linkHost == "" || strings.ContainsAny(linkHost, " /\\\t") || net.ParseIP(linkHost).IsUnspecified() {
		m.errMsg("Enter an Iran address reachable from Kharej.")
		m.pause()
		return false
	}

	// Live bind check before saving when Iran listens (reverse mode).
	if dir == "reverse" && proto != "icmp" {
		netProto := "tcp"
		if isUDPTransport(proto) {
			netProto = "udp"
		}
		if berr := ProbeEndpointPortFree(netProto, fmt.Sprintf("0.0.0.0:%d", port)); berr != nil {
			m.warn(fmt.Sprintf("Port %s/%d appears in use: %v", strings.ToUpper(netProto), port, berr))
		}
	}

	epHost := "0.0.0.0"
	if dir == "direct" {
		epHost = host
	}
	on := true
	prof := tunnels.Profile{
		Name:      strings.TrimSpace(name),
		Peer:      setuplink.PendingPeerSentinel,
		Enabled:   &on,
		Direction: dir,
		Endpoint:  formatTunnelEndpoint(proto, epHost, port),
		CarryUDP:  true,
		Preset:    "balance",
		MSS:       prefillMSS,
	}
	if proto == "l3" {
		prof.Mode = "l3"
		prof.TunName, prof.TunCIDR, prof.PeerCIDR, prof.MTU = "rdtun0", "10.200.0.1/30", "10.200.0.2/30", 1380
	}
	if mode == "custom" {
		if err := m.promptCustomTune(&prof, proto, "primary"); err != nil {
			return m.handleErr(err)
		}
	}

	if _, err := setuplink.EnsureIdentity(m.opts.DataDir, "primary"); err != nil {
		m.errMsg("Initialize primary identity failed: " + err.Error())
		m.pause()
		return false
	}
	syncDataDirOwner(m.opts.DataDir)
	if err := m.saveProfileAtomic(prof); err != nil {
		m.errMsg("Save tunnels.yaml failed: " + err.Error())
		m.pause()
		return false
	}
	if m.svc != nil && m.svc.Available() {
		_ = m.svc.Control("enable", m.opts.ServiceName)
		_ = m.svc.Control("restart", m.opts.ServiceName)
	}

	env, err := setuplink.BuildPairingEnvelope(ctx, m.opts.DataDir, m.opts.SocketPath, linkHost, prof)
	if err != nil {
		m.errMsg("Saved tunnel, failed to build rd:// bundle: " + err.Error())
		m.pause()
		return false
	}
	link, err := setuplink.EncodeBundle(env)
	if err != nil {
		m.errMsg("Saved tunnel, failed to encode rd:// link: " + err.Error())
		m.pause()
		return false
	}
	syncDataDirOwner(m.opts.DataDir)

	m.println()
	m.ok(fmt.Sprintf("Saved %q to tunnels.yaml (%s · %s)", prof.Name, prof.Direction, proto))
	m.println()
	m.println("  " + p.bold("Paste this ONE setup link on Kharej ([2] Setup Kharej):"))
	m.println("  " + p.amber(link))
	m.println()
	m.println("  " + p.muted("Or headless on Kharej:"))
	m.println("  " + p.cyan(fmt.Sprintf("sudo rd addtunnel '%s'", link)))
	if qr, qerr := panel.RenderQRTerminalUTF8(link, !m.opts.NoColor); qerr == nil && qr != "" {
		m.println()
		m.println(qr)
	}
	if env.BootstrapPort > 0 {
		m.info(fmt.Sprintf("Pairing pending on port %d. Keep this menu open until paired. Link expires in 15 minutes.", env.BootstrapPort))
	}
	m.pause()
	return false
}

// runSetupKharej offers 1-step rd:// sync (with live VerifyTunnelHandshake) or dedicated manual setup.
func (m *Menu) runSetupKharej(ctx context.Context) bool {
	m.clearScreen()
	m.renderSectionTitle("2", "Setup Kharej (Secondary Node)", "1-step rd:// sync with reciprocal Ed25519 trust & live handshake verify")
	choice, err := m.promptChoice("Choose setup method", []MenuChoice{
		{Key: "link", Label: "Paste rd:// Setup Link (1-Step Instant Sync)", IsDefault: true},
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
	link = strings.TrimSpace(link)
	if link == "" {
		m.warn("No link provided.")
		m.pause()
		return false
	}
	prof, env, err := setuplink.ApplyBundle(ctx, m.opts.DataDir, m.opts.SocketPath, link, "secondary")
	if err != nil {
		m.errMsg("Failed to apply rd:// link: " + err.Error())
		m.pause()
		return false
	}
	syncDataDirOwner(m.opts.DataDir)
	m.ok(fmt.Sprintf("Saved local tunnel %q (%s -> %s)", prof.Name, prof.Direction, prof.Endpoint))
	if env.BootstrapPort == 0 {
		m.warn("Offline import only. Verify pairing on the other node before use.")
	}
	if env.PeerNodeID != "" {
		m.ok("Trusted Iran Ed25519 peer: " + shortHex(env.PeerNodeID, 12))
	}
	if m.svc != nil && m.svc.Available() {
		_ = m.svc.Control("enable", m.opts.ServiceName)
		_ = m.svc.Control("restart", m.opts.ServiceName)
		time.Sleep(800 * time.Millisecond)
	}
	verify := tunnels.VerifyTunnelHandshake(ctx, m.opts.DataDir, prof, m.daemonOnline(ctx))
	if verify.OK {
		m.ok(verify.String())
	} else {
		m.warn("Handshake check: " + verify.String())
	}
	m.pause()
	return false
}

func (m *Menu) runSetupKharejManual(ctx context.Context) bool {
	m.clearScreen()
	m.renderSectionTitle("2", "Setup Kharej (Manual / Custom)", "Secondary node · Atomic tunnels.yaml save · Live handshake verify")
	p := m.p()

	m.printf("\n  %s %s\n", p.amber("[Step 1/4]"), p.bold("Topology (from Kharej perspective)"))
	topo, err := m.promptChoice("Choose direction", []MenuChoice{
		{Key: "reverse", Label: "Reverse (Kharej dials Iran IP — Recommended)", IsDefault: true},
		{Key: "direct", Label: "Direct (Kharej listens on 0.0.0.0:<port>; Iran dials Kharej)"},
	}, "reverse")
	if err != nil {
		return m.handleErr(err)
	}

	m.printf("\n  %s %s\n", p.amber("[Step 2/4]"), p.bold("Setup Mode"))
	mode, err := m.promptChoice("Choose mode", []MenuChoice{
		{Key: "quick", Label: "Quick Setup (Smart Defaults)", IsDefault: true},
		{Key: "custom", Label: "Custom / Fine-Tune (preset, quota, MSS, wire profile)"},
	}, "quick")
	if err != nil {
		return m.handleErr(err)
	}

	m.printf("\n  %s %s\n", p.amber("[Step 3/4]"), p.bold("Transport"))
	proto, err := m.promptChoice("Select transport", transportChoices, "tcp-tls")
	if err != nil {
		return m.handleErr(err)
	}

	m.printf("\n  %s %s\n", p.amber("[Step 4/4]"), p.bold("Endpoint"))
	name, err := m.promptLine("Tunnel name", "kharej-main")
	if err != nil {
		return m.handleErr(err)
	}
	if strings.TrimSpace(name) == "" {
		name = "kharej-main"
	}
	portStr, err := m.promptLine("Tunnel port", strconv.Itoa(defaultPortForTransport(proto)))
	if err != nil {
		return m.handleErr(err)
	}
	port, perr := strconv.Atoi(strings.TrimSpace(portStr))
	if perr != nil || port < 1 || port > 65535 {
		m.errMsg("Invalid port (must be 1-65535).")
		m.pause()
		return false
	}

	// On a node's own tunnels.yaml: "direct" = dials remote, "reverse" = listens locally.
	var nodeDir, endpoint string
	if topo == "reverse" {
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
	prof := tunnels.Profile{
		Name:      strings.TrimSpace(name),
		Peer:      setuplink.PendingPeerSentinel,
		Enabled:   &on,
		Direction: nodeDir,
		Endpoint:  endpoint,
		CarryUDP:  true,
		Preset:    "balance",
	}
	if proto == "l3" {
		prof.Mode = "l3"
		prof.TunName, prof.TunCIDR, prof.PeerCIDR, prof.MTU = "rdtun0", "10.200.0.2/30", "10.200.0.1/30", 1380
	}
	if mode == "custom" {
		if err := m.promptCustomTune(&prof, proto, "secondary"); err != nil {
			return m.handleErr(err)
		}
	}

	if _, err := setuplink.EnsureIdentity(m.opts.DataDir, "secondary"); err != nil {
		m.errMsg("Initialize secondary identity failed: " + err.Error())
		m.pause()
		return false
	}
	if err := m.saveProfileAtomic(prof); err != nil {
		m.errMsg("Save tunnels.yaml failed: " + err.Error())
		m.pause()
		return false
	}
	if m.svc != nil && m.svc.Available() {
		_ = m.svc.Control("enable", m.opts.ServiceName)
		_ = m.svc.Control("restart", m.opts.ServiceName)
	}
	m.ok(fmt.Sprintf("Saved Kharej tunnel %q (%s -> %s)", prof.Name, topo, prof.Endpoint))
	verify := tunnels.VerifyTunnelHandshake(ctx, m.opts.DataDir, prof, m.daemonOnline(ctx))
	m.info("Handshake check: " + verify.String())
	m.pause()
	return false
}

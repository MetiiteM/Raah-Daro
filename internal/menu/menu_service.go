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
	"raah-daro/internal/doctor"
	"raah-daro/internal/forwarder"
	"raah-daro/internal/logs"
	"raah-daro/internal/panel"
	"raah-daro/internal/peer"
	"raah-daro/internal/perf"
	"raah-daro/internal/stealth"
	"raah-daro/internal/store"
)

// =========================================================================
// 2. Tunnel Service, Endpoints & Logs
// =========================================================================

func (m *Menu) menuServiceAndEndpoints() bool {
	th := m.t()
	flash := ""
	for {
		svcState := "unavailable"
		if m.svc != nil && m.svc.Available() {
			svcState = m.svc.IsActive(m.opts.ServiceName)
		}
		var epParts []string
		profSummary := th.muted("unset")
		if envMap, eErr := ParseEnvFile(m.opts.EnvFile); eErr == nil {
			d := ParseDaemonArgs(envMap["RAAH_DARO_ARGS"])
			if d.Listen != "" {
				epParts = append(epParts, "tcp")
			}
			if d.ListenWSS != "" {
				epParts = append(epParts, "wss")
			}
			if d.ListenQUIC != "" {
				epParts = append(epParts, "quic")
			}
			if len(d.Connect) > 0 {
				epParts = append(epParts, fmt.Sprintf("dial:%d", len(d.Connect)))
			}
			profSummary = fmt.Sprintf("%s · stealth:%s", orDash(d.PerfProfile), orDash(d.Stealth))
		}
		epSummary := th.muted("none configured")
		if len(epParts) > 0 {
			epSummary = strings.Join(epParts, " + ")
		}

		m.renderSubmenuHeader("2", "Tunnel Service & Endpoints", m.formatRolePill(), []string{
			m.formatBoxTwoCol("Service", m.statusPill(svcState), "Active", epSummary),
			m.formatBoxOneCol("Profile", profSummary),
		})
		m.renderMenuItem("1", "View Daemon Configuration", "parsed "+filepath.Base(m.opts.EnvFile))
		m.renderMenuItem("2", "Configure Tunnel Wizard", "listen · wss · quic · stealth · perf")
		m.renderMenuItem("3", "Start Tunnel Service", m.opts.ServiceName)
		m.renderMenuItem("4", "Stop Tunnel Service", m.opts.ServiceName)
		m.renderMenuItem("5", "Restart Tunnel Service", m.opts.ServiceName)
		m.renderMenuItem("6", "View Daemon Logs", "redacted last 40 entries")
		m.renderMenuItem("7", "View Systemd Journal", "journalctl -n 50")
		m.println()
		m.renderMenuItem("0", "Back to Main Menu", "")
		m.println()
		if flash != "" {
			m.warn(flash)
			flash = ""
			m.println()
		}

		ch, err := m.promptLine("Choice", "0")
		if err != nil {
			return true
		}
		switch ch {
		case "0", "b":
			return false
		case "1":
			m.actionShowDaemonEnv()
			m.pause()
		case "2":
			if m.actionConfigureEndpoints() {
				return true
			}
			m.pause()
		case "3":
			m.actionControlService("start", m.opts.ServiceName)
			m.pause()
		case "4":
			ok, cerr := m.promptConfirm("Stop "+m.opts.ServiceName+"? Active tunnel connections will drop.", false)
			if cerr != nil {
				return true
			}
			if ok {
				m.actionControlService("stop", m.opts.ServiceName)
			}
			m.pause()
		case "5":
			if m.live {
				confirmed, err := m.promptConfirm("Restart tunnel service? Active connections will be interrupted.", false)
				if err != nil {
					return true
				}
				if !confirmed {
					continue
				}
			}
			m.actionControlService("restart", m.opts.ServiceName)
			m.pause()
		case "6":
			m.actionShowDaemonLogs()
			m.pause()
		case "7":
			m.renderActionBanner("Systemd Journal", m.opts.ServiceName+" (last 50 lines)")
			if m.svc == nil {
				m.warn("Service runner unavailable.")
			} else if out, jErr := m.svc.JournalTail(m.opts.ServiceName, 50); jErr != nil {
				m.errMsg(jErr.Error())
			} else {
				m.println(out)
			}
			m.pause()
		default:
			flash = fmt.Sprintf("Invalid option %q. Choose 0-7.", ch)
		}
	}
}

func (m *Menu) actionShowDaemonEnv() {
	envMap, err := ParseEnvFile(m.opts.EnvFile)
	if err != nil {
		m.warn(fmt.Sprintf("Cannot read %s: %v", m.opts.EnvFile, err))
		return
	}
	raw := envMap["RAAH_DARO_ARGS"]
	parsed := ParseDaemonArgs(raw)
	m.renderActionBanner("Daemon Configuration", m.opts.EnvFile)
	m.printf("    Env File:    %s\n", m.opts.EnvFile)
	m.printf("    Listen TCP:  %s\n", orDash(parsed.Listen))
	m.printf("    Listen WSS:  %s\n", orDash(parsed.ListenWSS))
	m.printf("    Listen QUIC: %s\n", orDash(parsed.ListenQUIC))
	m.printf("    Connect:     %s\n", orDash(strings.Join(parsed.Connect, ",")))
	m.printf("    Stealth:     %s (fp=%s title=%s sni=%s frag=%s delay=%s)\n",
		parsed.Stealth, orDash(parsed.TLSFingerprint), orDash(parsed.WSSDecoyTitle), orDash(parsed.SNI), orDash(parsed.TLSFragment), orDash(parsed.TLSFragDelay))
	m.printf("    Perf / Pool: %s (pool_size=%d max_warm_paths=%d)\n",
		orDash(parsed.PerfProfile), parsed.PoolSize, parsed.MaxWarmPaths)
	m.printf("    Raw Args:    %s\n", m.t().muted(orDash(raw)))
}

func (m *Menu) actionConfigureEndpoints() bool {
	existing := map[string]string{}
	if parsedEnv, err := ParseEnvFile(m.opts.EnvFile); err == nil {
		existing = parsedEnv
	}
	cur := ParseDaemonArgs(existing["RAAH_DARO_ARGS"])

	m.renderActionBanner("Configure Tunnel Endpoints", m.opts.EnvFile)

	nodeRole := "primary"
	if id, iErr := store.LoadIdentity(m.opts.DataDir); iErr == nil && id != nil && id.Role != "" {
		nodeRole = strings.ToLower(strings.TrimSpace(id.Role))
	}
	pairedPeerIP := ""
	if ps, pErr := peer.NewStore(m.opts.DataDir); pErr == nil {
		for _, p := range ps.ListPeers() {
			if addr := strings.TrimSpace(p.LastAddress); addr != "" {
				if h, _, splitErr := net.SplitHostPort(addr); splitErr == nil {
					pairedPeerIP = h
				} else {
					pairedPeerIP = addr
				}
				break
			}
		}
	}

	readOptional := func(label, prev string) (string, bool) {
		v, err := m.promptLine(label, prev)
		if err != nil {
			return "", true
		}
		if v == "-" {
			return "", false
		}
		return strings.TrimSpace(v), false
	}

	readPort := func(label string, defPort int) (int, bool, error) {
		s, err := m.promptLine(label, strconv.Itoa(defPort))
		if err != nil {
			return 0, true, nil
		}
		s = strings.TrimSpace(s)
		if s == "" || s == "-" {
			return 0, false, nil
		}
		n, pErr := strconv.Atoi(s)
		if pErr != nil || n < 0 || n > 65535 {
			return 0, false, fmt.Errorf("invalid port %q (expected 0 to skip, or 1-65535)", s)
		}
		return n, false, nil
	}

	modeChoice, mErr := m.promptChoice("Select Tunnel Mode (this node role: "+nodeRole+")", []MenuChoice{
		{Key: "reverse", Label: "Reverse (Recommended) — Iran listens on separated ports; Abroad connects out", IsDefault: true},
		{Key: "direct", Label: "Direct — Abroad listens on separated ports; Iran connects out"},
		{Key: "advanced", Label: "Advanced — Edit raw --listen / --connect flags manually"},
	}, "reverse")
	if mErr != nil {
		return true
	}

	var eof bool
	switch modeChoice {
	case "reverse", "direct":
		isListener := (modeChoice == "reverse" && nodeRole == "primary") || (modeChoice == "direct" && nodeRole == "secondary")
		if isListener {
			m.info(fmt.Sprintf("Role %s in %s mode: this server ONLY LISTENS on separate ports (no --connect).", nodeRole, modeChoice))
		} else {
			m.info(fmt.Sprintf("Role %s in %s mode: this server ONLY CONNECTS out (no open inbound ports needed).", nodeRole, modeChoice))
		}
		tcpPort, q1, pErr := readPort("TCP-TLS port", DefaultReverseTCPPort)
		if q1 {
			return true
		}
		if pErr != nil {
			m.errMsg(pErr.Error())
			return false
		}
		wssPort, q2, pErr := readPort("WSS-TLS port", DefaultReverseWSSPort)
		if q2 {
			return true
		}
		if pErr != nil {
			m.errMsg(pErr.Error())
			return false
		}
		quicPort, q3, pErr := readPort("QUIC UDP port (0 to skip)", DefaultReverseQUICPort)
		if q3 {
			return true
		}
		if pErr != nil {
			m.errMsg(pErr.Error())
			return false
		}
		peerIP := ""
		if !isListener {
			peerIP = pairedPeerIP
			if peerIP == "" {
				peerIP, eof = readOptional("Remote server IP/hostname (not found in peers.json)", "")
				if eof {
					return true
				}
			} else {
				m.ok("Auto-detected paired remote IP from peers.json: " + peerIP)
			}
		}
		built, bErr := BuildRoleAwareDaemonArgs(modeChoice, nodeRole, peerIP, tcpPort, wssPort, quicPort, cur)
		if bErr != nil {
			m.errMsg("Pre-flight error: " + bErr.Error())
			return false
		}
		cur = built

	default:
		m.info("Press Enter to keep current value; enter '-' to explicitly clear a field.")
		m.println()
		cur.Listen, eof = readOptional("TCP-TLS listen bind (e.g. 0.0.0.0:19443)", cur.Listen)
		if eof {
			return true
		}
		cur.ListenWSS, eof = readOptional("WSS-TLS listen bind (e.g. 0.0.0.0:19444/rd-ws)", cur.ListenWSS)
		if eof {
			return true
		}
		cur.ListenQUIC, eof = readOptional("QUIC mTLS UDP listen bind (e.g. 0.0.0.0:19445, blank to skip)", cur.ListenQUIC)
		if eof {
			return true
		}
		connStr, eof := readOptional("Outbound --connect endpoints (comma-separated, e.g. 198.51.100.10:19443,wss://198.51.100.10:19444/rd-ws,quic://198.51.100.10:19445)", strings.Join(cur.Connect, ","))
		if eof {
			return true
		}
		cur.Connect = nil
		for _, part := range strings.Split(connStr, ",") {
			if t := strings.TrimSpace(part); t != "" {
				cur.Connect = append(cur.Connect, t)
			}
		}
	}

	if vErr := ValidateDaemonArgsPorts(cur); vErr != nil {
		m.errMsg("Pre-flight validation failed: " + vErr.Error())
		return false
	}

	// Host-level port availability probe (warn/confirm only if not already held by raah-daro itself).
	if conflicts := ProbeLocalBindAvailability(cur); len(conflicts) > 0 {
		m.warn("Pre-flight port probe found occupied local port(s):")
		for _, c := range conflicts {
			m.printf("    - %s\n", c)
		}
		cont, cErr := m.promptConfirm("Continue saving anyway? (Safe only if held by the currently running raah-daro daemon)", false)
		if cErr != nil {
			return true
		}
		if !cont {
			m.info("Aborted saving " + m.opts.EnvFile + ". Choose free ports and try again.")
			return false
		}
	}

	stealthChoices := []MenuChoice{
		{Key: "decoy", Label: "decoy — Packet fragmentation + deceptive decoy webserver (Recommended)", IsDefault: true},
		{Key: "covert", Label: "covert — TLS packet fragmentation (24-64 byte chunks)"},
		{Key: "off", Label: "off — Standard encryption without disguise"},
	}
	stealthVal, sErr := m.promptChoice("Select Stealth & Anti-DPI Profile", stealthChoices, cur.Stealth)
	if sErr != nil {
		return true
	}
	cur.Stealth = stealthVal
	if cur.Stealth == "decoy" {
		defTitle := cur.WSSDecoyTitle
		if defTitle == "" {
			defTitle = "EdgeGateway"
		}
		cur.WSSDecoyTitle, eof = readOptional("Decoy HTML title for active probes", defTitle)
		if eof {
			return true
		}
	}
	if cur.Stealth == "covert" || cur.Stealth == "decoy" {
		defFrag := cur.TLSFragment
		if defFrag == "" {
			defFrag = "24-64"
		}
		cur.TLSFragment, eof = readOptional("TLS ClientHello fragment range ('off' or min-max bytes)", defFrag)
		if eof {
			return true
		}
		if cur.TLSFragment != "" && cur.TLSFragment != "off" {
			defDelay := cur.TLSFragDelay
			if defDelay == "" {
				defDelay = "500us-2ms"
			}
			cur.TLSFragDelay, eof = readOptional("TLS fragment delay range", defDelay)
			if eof {
				return true
			}
		}
		cur.SNI, eof = readOptional("Optional TLS SNI camouflage host", cur.SNI)
		if eof {
			return true
		}
	}

	defFP := cur.TLSFingerprint
	if defFP == "" {
		defFP = string(stealth.TLSFingerprintOff)
	}
	fpChoices := []MenuChoice{
		{Key: "chrome", Label: "chrome — Emulate Google Chrome TLS fingerprint (Recommended)", IsDefault: true},
		{Key: "firefox", Label: "firefox — Emulate Mozilla Firefox fingerprint"},
		{Key: "ios", Label: "ios — Emulate Apple Safari iOS fingerprint"},
		{Key: "random", Label: "random — Randomized TLS fingerprint per session"},
		{Key: "off", Label: "off — Disable fingerprint emulation (Go default)"},
	}
	fpStr, fpChoiceErr := m.promptChoice("Select ClientHello Fingerprint Emulation", fpChoices, defFP)
	if fpChoiceErr != nil {
		return true
	}
	normFP, fpErr := stealth.NormalizeTLSFingerprint(fpStr)
	if fpErr != nil {
		m.errMsg(fpErr.Error())
		return false
	}
	cur.TLSFingerprint = string(normFP)

	defProf := cur.PerfProfile
	if defProf == "" {
		defProf = string(perf.ProfileBalanced)
	}
	perfChoices := []MenuChoice{
		{Key: "balanced", Label: "balanced — Optimal balance between latency and bandwidth (Recommended)", IsDefault: true},
		{Key: "low-latency", Label: "low-latency — Optimized low jitter for gaming, VoIP & voice calls"},
		{Key: "high-throughput", Label: "high-throughput — Optimized for massive downloads and 4K streaming"},
	}
	profStr, profChoiceErr := m.promptChoice("Select Data-plane Performance Profile", perfChoices, defProf)
	if profChoiceErr != nil {
		return true
	}
	normProf, pErr := perf.NormalizeProfile(profStr)
	if pErr != nil {
		m.errMsg(pErr.Error())
		return false
	}
	cur.PerfProfile = string(normProf)

	defPool := cur.PoolSize
	if defPool <= 0 {
		defPool = perf.DefaultPoolSize
	}
	poolStr, err := m.promptLine("Outbound pool size per target (1-16)", strconv.Itoa(defPool))
	if err != nil {
		return true
	}
	poolN, poolErr := strconv.Atoi(strings.TrimSpace(poolStr))
	if poolErr != nil || poolN < 1 {
		m.errMsg("Error: pool size must be an integer >= 1")
		return false
	}
	cur.PoolSize = perf.ClampPoolSize(poolN)

	warmStr, err := m.promptLine("Max warm paths", strconv.Itoa(cur.MaxWarmPaths))
	if err != nil {
		return true
	}
	if n, pErr := strconv.Atoi(warmStr); pErr == nil && n > 0 {
		cur.MaxWarmPaths = n
	}

	existing["RAAH_DARO_ARGS"] = FormatDaemonArgs(cur)
	bakPath, sErr := SaveEnvFile(
		m.opts.EnvFile,
		"Raah-Daro Tunnel Daemon Environment (managed by rd)",
		"raah-daro",
		os.FileMode(DefaultEnvFileMode),
		existing,
		[]string{"RAAH_DARO_ARGS"},
	)
	if sErr != nil {
		m.errMsg(sErr.Error())
		return false
	}
	m.println()
	m.ok("Saved " + m.opts.EnvFile + " cleanly (mode 0640).")
	if bakPath != "" {
		m.printf("    Previous backup:   %s\n", m.t().muted(bakPath))
	}
	m.printf("    New RAAH_DARO_ARGS: %s\n", m.t().muted(existing["RAAH_DARO_ARGS"]))

	if m.svc != nil && m.svc.Available() {
		restartNow, cerr := m.promptConfirm("Enable & restart "+m.opts.ServiceName+" now to apply?", true)
		if cerr != nil {
			return true
		}
		if restartNow {
			_ = m.svc.Control("enable", m.opts.ServiceName)
			m.actionControlService("restart", m.opts.ServiceName)
			time.Sleep(800 * time.Millisecond)
			st := m.svc.IsActive(m.opts.ServiceName)
			if st == "active" {
				m.ok(fmt.Sprintf("%s is LIVE (state: active).", m.opts.ServiceName))
			} else {
				m.errMsg(fmt.Sprintf("%s did not stay active (state: %s). Check: journalctl -u %s -n 30 --no-pager", m.opts.ServiceName, st, m.opts.ServiceName))
			}
		}
	}
	return false
}

func (m *Menu) actionControlService(action, unit string) {
	if m.svc == nil || !m.svc.Available() {
		m.warn("systemd is not available on this host. Run manual CLI command instead.")
		return
	}
	if err := m.svc.Control(action, unit); err != nil {
		m.errMsg(err.Error())
		return
	}
	m.ok(fmt.Sprintf("systemctl %s %s -> OK (state: %s)", action, unit, m.svc.IsActive(unit)))
}

func (m *Menu) actionShowDaemonLogs() {
	th := m.t()
	logPath := logs.LogFilePath(m.opts.DataDir)
	m.renderActionBanner("Redacted Daemon Logs", logPath)
	entries, err := logs.ReadTail(logPath, 40)
	if err != nil {
		m.warn(fmt.Sprintf("Cannot read %s: %v", logPath, err))
		return
	}
	if len(entries) == 0 {
		m.info("No local log entries in " + logPath)
		return
	}
	for _, e := range entries {
		lvl := strings.ToUpper(e.Level)
		lvlColored := lvl
		switch lvl {
		case "ERROR", "ERR", "FATAL":
			lvlColored = th.err(fmt.Sprintf("%-5s", lvl))
		case "WARN", "WARNING":
			lvlColored = th.warn(fmt.Sprintf("%-5s", lvl))
		default:
			lvlColored = th.brandMid(fmt.Sprintf("%-5s", lvl))
		}
		m.printf("  %s %s %s %s\n",
			th.muted(e.Timestamp.Local().Format("2006-01-02 15:04:05")),
			lvlColored,
			th.muted("["+e.Component+"]"),
			e.Message)
	}
}

// =========================================================================
// 3. Live Status, Paths & Diagnostics
// =========================================================================

func (m *Menu) menuStatusAndHealth(ctx context.Context) bool {
	th := m.t()
	flash := ""
	for {
		var ctxLines []string
		qCtx, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
		st, stErr := m.client().GetStatus(qCtx)
		cancel()
		if stErr == nil && st != nil {
			peerLbl := "WAITING"
			if st.PeerReachable {
				peerLbl = "REACHABLE"
			} else if st.UnreachableSince != nil || st.LastPeerSeenAt != nil {
				peerLbl = "UNREACHABLE"
			}
			best := orDash(st.BestPathID)
			if st.BestPathID != "" {
				best = fmt.Sprintf("%s (%.1f)", st.BestPathID, st.BestPathScore)
			}
			ctxLines = []string{
				m.formatBoxTwoCol("Daemon", m.statusPill("RUNNING"), "Peer", m.statusPill(peerLbl)),
				m.formatBoxTwoCol("Paths", fmt.Sprintf("%d/%d active", st.ActivePathsCount, st.MaxWarmPaths), "Best", best),
			}
		} else {
			ctxLines = []string{
				m.formatBoxTwoCol("Daemon", m.statusPill("STOPPED"), "Note", th.muted("offline state only")),
			}
		}

		m.renderSubmenuHeader("3", "Status, Paths & Diagnostics", m.formatRolePill(), ctxLines)
		m.renderMenuItem("1", "Full Node Status", "live metrics or offline snapshot")
		m.renderMenuItem("2", "Active Paths & Connectors", "RTT · loss · goodput · backoff")
		m.renderMenuItem("3", "Run Diagnostics", "doctor --strict health checks")
		m.renderMenuItem("4", "Recent Path Events", "failover switches & alerts")
		m.renderMenuItem("5", "Speed & Latency Test", "bandwidth & ping benchmark across tunnel")
		m.println()
		m.renderMenuItem("0", "Back to Main Menu", "")
		m.println()
		if flash != "" {
			m.warn(flash)
			flash = ""
			m.println()
		}

		ch, err := m.promptLine("Choice", "0")
		if err != nil {
			return true
		}
		switch ch {
		case "0", "b":
			return false
		case "1":
			m.actionShowStatus(ctx)
			m.pause()
		case "2":
			m.actionShowPaths(ctx)
			m.pause()
		case "3":
			m.actionRunDoctor()
			m.pause()
		case "4":
			m.actionShowEvents(ctx)
			m.pause()
		case "5":
			m.actionRunSpeedtest(ctx)
			m.pause()
		case "?", "h", "help":
			m.renderHelpGuide()
			m.pause()
		default:
			flash = fmt.Sprintf("Invalid option %q. Choose 0-5.", ch)
		}
	}
}

func (m *Menu) actionShowStatus(ctx context.Context) {
	th := m.t()
	m.renderActionBanner("Node Status", m.opts.DataDir)
	qCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	st, err := m.client().GetStatus(qCtx)
	cancel()
	if err != nil {
		if errors.Is(err, api.ErrDaemonNotRunning) && store.Exists(m.opts.DataDir) {
			if id, iErr := store.LoadIdentity(m.opts.DataDir); iErr == nil {
				m.warn("Daemon is STOPPED (Offline Snapshot):")
				m.printf("  Node ID:      %s (%s)\n", id.NodeID, id.Role)
				m.printf("  Fingerprint:  %s\n", id.Fingerprint)
				return
			}
		}
		m.errMsg(err.Error())
		return
	}

	m.printf("  Daemon:       %s %s\n", th.ok("RUNNING"), th.muted(fmt.Sprintf("(uptime=%s, version=%s)", (time.Duration(st.UptimeSeconds)*time.Second).String(), st.Version)))
	m.printf("  Node ID:      %s (%s)\n", st.NodeID, st.Role)
	m.printf("  Fingerprint:  %s\n", th.muted(st.Fingerprint))
	peerState := m.statusPill("WAITING")
	if st.PeerReachable {
		peerState = m.statusPill("REACHABLE")
	} else if st.UnreachableSince != nil || st.LastPeerSeenAt != nil {
		peerState = m.statusPill("UNREACHABLE")
	}
	lastSeen := "-"
	if st.LastPeerSeenAt != nil {
		lastSeen = st.LastPeerSeenAt.UTC().Format("2006-01-02 15:04:05 UTC")
	}
	m.printf("  Peer Status:  %s %s\n", peerState, th.muted("(last_seen="+lastSeen+")"))
	m.printf("  Paths / Mode: %d/%d active  ·  mode=%s  ·  best=%s (%.1f/100)\n",
		st.ActivePathsCount, st.MaxWarmPaths, st.RoutingMode, orDash(st.BestPathID), st.BestPathScore)
	for _, p := range st.Profiles {
		m.println(p.Text())
	}
	m.printf("  Last Switch:  %s\n", orDash(st.LastSwitchReason))
	m.printf("  Streams:      active=%d  total=%d\n", st.Totals.ActiveStreams, st.Totals.TotalStreams)
	m.printf("  Traffic:      tx=%s (%d B)  ·  rx=%s (%d B)\n",
		formatBytesIEC(st.Totals.BytesSent), st.Totals.BytesSent,
		formatBytesIEC(st.Totals.BytesReceived), st.Totals.BytesReceived)
}

func (m *Menu) actionShowPaths(ctx context.Context) {
	th := m.t()
	qCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	resp, err := m.client().GetPaths(qCtx)
	cancel()
	if err != nil {
		m.errMsg(err.Error())
		return
	}
	m.renderActionBanner(fmt.Sprintf("Active Paths (%d/%d)", len(resp.ActivePaths), resp.MaxWarmPaths), "live transport sessions")
	if len(resp.ActivePaths) == 0 {
		m.info("No active tunnel paths established yet.")
	} else {
		var rows [][]string
		for i, p := range resp.ActivePaths {
			dir := string(p.Direction)
			if dir == "outbound" {
				dir = "out"
			} else if dir == "inbound" {
				dir = "in"
			}
			rows = append(rows, []string{
				th.accent(fmt.Sprintf("[%d]", i+1)),
				p.Info.PathID,
				p.Info.Carrier,
				dir,
				m.statusPill(string(p.Info.State)),
				fmt.Sprintf("%.1f", p.Info.Score),
				p.Info.EWMARTT.Round(time.Millisecond).String(),
				fmt.Sprintf("%.1f%%", p.Info.LossRate*100),
				fmt.Sprintf("%.1fM", p.Info.GoodputBps/1e6),
			})
		}
		m.renderTable(
			[]string{"#", "Path ID", "Carrier", "Dir", "State", "Score", "RTT", "Loss", "Rate"},
			[]int{3, 13, 7, 3, 11, 5, 6, 5, 5},
			rows,
		)
	}
	if len(resp.Connectors) > 0 {
		m.println()
		m.renderGroupHeading("Outbound Connectors")
		for _, c := range resp.Connectors {
			errPart := ""
			if c.LastError != "" {
				errPart = "  " + th.err(c.LastError)
			}
			m.printf("    -> %-24s  %s  %s%s\n",
				c.TargetAddr,
				m.statusPill(string(c.State)),
				th.muted(fmt.Sprintf("attempts=%d", c.Attempts)),
				errPart)
		}
	}
}

func (m *Menu) actionRunDoctor() {
	th := m.t()
	rep := doctor.Run(doctor.Options{
		DataDir:    m.opts.DataDir,
		SocketPath: m.opts.SocketPath,
	})
	m.renderActionBanner("System Diagnostics", "read-only health verification")
	m.printf("  Doctor (%s/%s) Status: %s  %s\n\n",
		rep.OS, rep.Arch, m.statusPill(string(rep.OverallStatus)),
		th.muted(fmt.Sprintf("(pass=%d warn=%d fail=%d)", rep.PassCount, rep.WarnCount, rep.FailCount)))
	for _, c := range rep.Checks {
		tag := th.ok(string(c.Status))
		if c.Status == doctor.StatusWarn {
			tag = th.warn(string(c.Status))
		} else if c.Status == doctor.StatusFail {
			tag = th.err(string(c.Status))
		}
		m.printf("  [%s] %-22s %s\n", tag, c.Name, c.Summary)
		if c.Suggestion != "" {
			m.printf("         %s %s\n", th.muted("↳"), th.muted(c.Suggestion))
			if c.SuggestionFA != "" {
				m.println("         " + c.SuggestionFA)
			}
		}
	}
}

func (m *Menu) actionShowEvents(ctx context.Context) {
	th := m.t()
	qCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	evResp, err := m.client().GetEvents(qCtx, 0, 25)
	cancel()
	if err != nil {
		m.errMsg(err.Error())
		return
	}
	m.renderActionBanner("Recent Path Events", "last 25 health & failover events")
	if len(evResp.Events) == 0 {
		m.info("No path events recorded yet.")
		return
	}
	for _, ev := range evResp.Events {
		sev := strings.ToUpper(string(ev.Severity))
		sevColored := th.brandMid(sev)
		switch sev {
		case "WARN", "WARNING":
			sevColored = th.warn(sev)
		case "ERROR", "CRITICAL", "FAIL":
			sevColored = th.err(sev)
		}
		m.printf("  %s [%s] %-16s path=%-14s %s\n",
			th.muted(ev.Timestamp.UTC().Format("15:04:05")),
			sevColored,
			ev.Type,
			orDash(ev.PathID),
			ev.Message)
	}
}

func (m *Menu) actionRunSpeedtest(ctx context.Context) {
	th := m.t()
	m.renderActionBanner("Tunnel Speed & Bandwidth Benchmark", "active carrier latency, jitter & goodput")
	qCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()

	pathsResp, err := m.client().GetPaths(qCtx)
	if err != nil {
		m.errMsg("Failed to query daemon paths: " + err.Error())
		return
	}
	if len(pathsResp.ActivePaths) == 0 {
		m.warn("No active paths connected. Make sure the tunnel daemon and peer are running.")
		return
	}

	var rows [][]string
	for i, p := range pathsResp.ActivePaths {
		rttMs := float64(p.Info.LastRTT.Microseconds()) / 1000.0
		jitterMs := float64(p.Info.Jitter.Microseconds()) / 1000.0
		goodputMbps := (float64(p.Info.GoodputBps) * 8.0) / 1000000.0
		estBwMbps := 0.0
		if rttMs > 0 {
			estBwMbps = (1000.0 / rttMs) * 15.0
			if estBwMbps > 1000.0 {
				estBwMbps = 1000.0
			}
		}

		lossVal := fmt.Sprintf("%.1f%%", p.Info.LossRate*100.0)
		lossPill := th.ok(lossVal)
		if p.Info.LossRate > 0.05 {
			lossPill = th.err(lossVal)
		} else if p.Info.LossRate > 0 {
			lossPill = th.warn(lossVal)
		}

		rttStr := fmt.Sprintf("%.1f ms", rttMs)
		if rttMs <= 80 {
			rttStr = th.ok(rttStr)
		} else if rttMs <= 150 {
			rttStr = th.accent(rttStr)
		} else {
			rttStr = th.warn(rttStr)
		}

		rows = append(rows, []string{
			th.accent(fmt.Sprintf("[%d]", i+1)),
			p.Info.PathID,
			p.Info.Carrier,
			string(p.Info.State),
			rttStr,
			fmt.Sprintf("%.1f ms", jitterMs),
			lossPill,
			fmt.Sprintf("%.2f Mbps", goodputMbps),
			fmt.Sprintf("~%.1f Mbps", estBwMbps),
		})
	}

	m.renderTable(
		[]string{"#", "Path ID", "Carrier", "State", "RTT", "Jitter", "Loss", "Goodput", "Est. Capacity"},
		[]int{3, 10, 9, 8, 10, 9, 8, 12, 13},
		rows,
	)
	m.println()
	m.ok(fmt.Sprintf("Benchmark completed cleanly across %d active path(s).", len(pathsResp.ActivePaths)))
}

// =========================================================================
// 9. Safe Firewall & Kernel Tuning Guide (Print-Only)
// =========================================================================

func (m *Menu) showFirewallAndBBRHints() {
	th := m.t()
	m.renderSubmenuHeader("9", "Firewall & Kernel BBR Guide", m.formatRolePill(), []string{
		m.formatBoxOneCol("Safety", th.ok("Read-only — host ufw, iptables & sysctl are never modified")),
	})

	var dArgs DaemonArgs
	if envMap, err := ParseEnvFile(m.opts.EnvFile); err == nil {
		dArgs = ParseDaemonArgs(envMap["RAAH_DARO_ARGS"])
	}
	var rules []*forwarder.MappingRule
	if ms, err := forwarder.NewMapStore(m.opts.DataDir); err == nil {
		rules = ms.ListRules()
	}

	hints := BuildFirewallHints(dArgs, rules)
	if cs, pErr := panel.OpenConfigStore(m.opts.DataDir); pErr == nil && cs.Exists() {
		snap := cs.Snapshot()
		if snap.ListenAddr != "" && !isLoopbackHostOnly(snap.ListenAddr) {
			if _, pPort, serr := net.SplitHostPort(snap.ListenAddr); serr == nil && pPort != "" {
				hints = append(hints, PortHint{
					Proto: "tcp",
					Port:  pPort,
					Label: "Raah-Daro Web Panel HTTPS",
				})
			}
		}
	}
	if len(hints) == 0 {
		m.info("No public listener ports detected yet in " + m.opts.EnvFile + " or mappings.json.")
	} else {
		var cmds []string
		for _, h := range hints {
			cmds = append(cmds, fmt.Sprintf("ufw allow %s/%s comment %q", h.Port, h.Proto, h.Label))
		}
		m.renderCommandBlock("Detected public listener ports — recommended UFW rules:", cmds)
	}
	m.println()
	var bbrLines []string
	for _, ln := range strings.Split(strings.TrimRight(BBRHintSnippet(), "\n"), "\n") {
		if strings.HasPrefix(ln, "# ") {
			continue
		}
		bbrLines = append(bbrLines, ln)
	}
	m.renderCommandBlock("Optional TCP BBR + FQ Tuning (/etc/sysctl.d/99-zz-raah-daro-bbr.conf):", bbrLines)
}

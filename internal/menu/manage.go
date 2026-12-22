package menu

import (
	"context"
	"fmt"
	"net"
	"path/filepath"
	"strconv"
	"strings"

	"raah-daro/internal/api"
	"raah-daro/internal/backup"
	"raah-daro/internal/doctor"
	"raah-daro/internal/linktest"
	"raah-daro/internal/localproxy"
	"raah-daro/internal/ops"
	"raah-daro/internal/panel"
	"raah-daro/internal/setuplink"
	"raah-daro/internal/store"
	"raah-daro/internal/transport"
	"raah-daro/internal/tunnels"
)

func (m *Menu) runManage(ctx context.Context) bool {
	for {
		if ctx.Err() != nil {
			return false
		}
		m.clearScreen()
		m.renderSectionTitle("3", "Manage", "Select an operation or press Enter to go back.")
		m.println()
		m.renderItem("1", "Tunnels", "Table · Add · Import rd:// · Edit w/ diff · Verify · Logs")
		m.renderItem("2", "Connection Test", "Iran coordinator · Live in-place dual-sync · Winner pre-fill")
		m.renderItem("3", "Web Panel", "Status · URL/Port/Path · Enable/Disable · Reset password")
		m.renderItem("4", "Local Proxy", "SOCKS5 / HTTP status · Enable/Disable · Bind/Auth")
		m.renderItem("5", "Doctor & Diagnostics", "Health checks · [m] Export IP-masked support report")
		m.renderItem("6", "Backup & Restore", "Create or restore encrypted .rdbak archive")
		m.renderItem("7", "System", "BBR/sysctl · Xray sync · rd migrate · Logs · Service")
		m.renderItem("8", "Usage history", "Read-only · Traffic totals, state changes and gaps")
		m.renderItem("9", "Telegram alerts", "Mute events · Cooldown · Pending alerts")
		m.renderItem("0", "Back", "")
		m.println()

		c, err := m.promptLine("Select [0-9]", "0")
		if err != nil {
			return m.handleErr(err)
		}
		switch strings.TrimSpace(c) {
		case "0", "b", "q":
			return false
		case "1":
			if m.manageTunnels(ctx) {
				return true
			}
		case "2":
			if m.manageConnectionTest(ctx) {
				return true
			}
		case "3":
			if m.manageWebPanel() {
				return true
			}
		case "4":
			if m.manageLocalProxy(ctx) {
				return true
			}
		case "5":
			if m.manageDoctor() {
				return true
			}
		case "6":
			if m.manageBackup() {
				return true
			}
		case "7":
			if m.manageSystem(ctx) {
				return true
			}
		case "8":
			if m.manageHistory() {
				return true
			}
		case "9":
			if m.manageAlerts() {
				return true
			}
		}
	}
}

func (m *Menu) manageTunnels(ctx context.Context) bool {
	tPath := filepath.Join(m.opts.DataDir, "tunnels.yaml")
	for {
		m.clearScreen()
		m.renderSectionTitle("T", "Tunnels Manager", "Source of truth: tunnels.yaml")
		f, rev, _, err := tunnels.ReadProfiles(tPath)
		if err != nil {
			m.errMsg("Read tunnels.yaml: " + err.Error())
		}
		m.println()
		m.printf("  %s\n", m.p().muted(fmt.Sprintf("%-3s %-14s %-8s %-15s %-6s %-14s %-7s %-8s",
			"#", "NAME", "DIR", "TRANSPORT", "STATE", "PEER", "RTT", "QUOTA")))
		m.println(m.p().cyan("  " + strings.Repeat("─", 78)))
		if len(f.Tunnels) == 0 {
			m.println("  " + m.p().muted("(no tunnels configured — press [a] to add or [i] to import rd://)"))
		}
		for i, prof := range f.Tunnels {
			ep, _ := transport.ParseEndpoint(prof.Endpoint)
			carrier := ep.Carrier
			if carrier == "" {
				carrier = "tcp-tls"
			}
			state := "ON"
			if prof.Enabled != nil && !*prof.Enabled {
				state = "OFF"
			} else if prof.Peer == setuplink.PendingPeerSentinel {
				state = "PAIR"
			}
			quota := "∞"
			if prof.QuotaGB > 0 {
				quota = fmt.Sprintf("%.1fG", prof.QuotaGB)
			}
			m.printf("  %-3d %-14s %-8s %-15s %-6s %-14s %-7s %-8s\n",
				i+1, shortHex(prof.Name, 12), prof.Direction, shortHex(carrier, 14), state, shortHex(prof.Peer, 12), "—", quota)
		}
		m.println()
		m.println("  " + m.p().muted("[1..N] Manage   [a] Add New   [i] Import rd://   [0] Back"))
		c, err := m.promptLine("Choice", "0")
		if err != nil {
			return m.handleErr(err)
		}
		low := strings.ToLower(strings.TrimSpace(c))
		switch low {
		case "0", "b", "q":
			return false
		case "a":
			id, idErr := store.LoadIdentity(m.opts.DataDir)
			if idErr == nil && id != nil && strings.EqualFold(id.Role, "secondary") {
				if m.runSetupKharej(ctx) {
					return true
				}
			} else if idErr == nil && id != nil && strings.EqualFold(id.Role, "primary") {
				if m.runSetupIran(ctx, "", "", 0) {
					return true
				}
			} else {
				role, rErr := m.promptChoice("Node role for new tunnel", []MenuChoice{
					{Key: "iran", Label: "Iran (primary)", IsDefault: true},
					{Key: "kharej", Label: "Kharej (secondary)"},
				}, "iran")
				if rErr != nil {
					return m.handleErr(rErr)
				}
				if role == "kharej" {
					if m.runSetupKharej(ctx) {
						return true
					}
				} else if m.runSetupIran(ctx, "", "", 0) {
					return true
				}
			}
		case "i":
			link, lErr := m.promptLine("Paste rd:// link", "")
			if lErr != nil {
				return m.handleErr(lErr)
			}
			if prof, _, aErr := setuplink.ApplyBundle(ctx, m.opts.DataDir, m.opts.SocketPath, link, "secondary"); aErr != nil {
				m.errMsg(aErr.Error())
			} else {
				syncDataDirOwner(m.opts.DataDir)
				m.ok(fmt.Sprintf("Imported %q (%s -> %s)", prof.Name, prof.Direction, prof.Endpoint))
				m.info("Handshake: " + tunnels.VerifyTunnelHandshake(ctx, m.opts.DataDir, prof, m.daemonOnline(ctx)).String())
			}
			m.pause()
		default:
			if idx, nErr := strconv.Atoi(low); nErr == nil && idx >= 1 && idx <= len(f.Tunnels) {
				if m.manageSingleTunnel(ctx, tPath, rev, f.Tunnels[idx-1]) {
					return true
				}
			}
		}
	}
}

func (m *Menu) manageSingleTunnel(ctx context.Context, tPath, rev string, prof tunnels.Profile) bool {
	m.clearScreen()
	m.renderSectionTitle("T", "Tunnel: "+prof.Name, fmt.Sprintf("%s · %s · peer=%s", prof.Direction, prof.Endpoint, shortHex(prof.Peer, 12)))
	m.println()
	m.renderItem("1", "Show rd:// Link & QR", "")
	m.renderItem("2", "Start / Stop / Restart", "toggle enabled & restart daemon")
	m.renderItem("3", "Edit with Diff Preview", "endpoint, preset, quota, MSS")
	m.renderItem("4", "Verify Handshake", "real mTLS check & root cause")
	m.renderItem("5", "Recent Daemon Logs", "last 30 journal lines across all tunnels")
	m.renderItem("6", "Delete with Confirm", "atomic removal with .bak copy")
	if prof.Peer == setuplink.PendingPeerSentinel {
		m.renderItem("r", "Repair pairing", "bind this profile to an existing trusted peer")
	}
	m.renderItem("0", "Back", "")
	m.println()

	c, err := m.promptLine("Select action", "0")
	if err != nil {
		return m.handleErr(err)
	}
	switch strings.TrimSpace(c) {
	case "0", "b":
		return false
	case "r":
		if prof.Peer != setuplink.PendingPeerSentinel {
			return false
		}
		m.info("Check the remote identity against rd peers list. Only the local peer reference will change.")
		id, e := m.promptLine("Remote node ID", "")
		if e != nil {
			return m.handleErr(e)
		}
		fp, e := m.promptLine("Full fingerprint from the remote node", "")
		if e != nil {
			return m.handleErr(e)
		}
		ok, e := m.promptConfirm(fmt.Sprintf("Bind %q to %q?", prof.Name, id), false)
		if e != nil {
			return m.handleErr(e)
		}
		if !ok {
			return false
		}
		if e := setuplink.RepairPending(m.opts.DataDir, prof.Name, rev, id, fp); e != nil {
			m.errMsg(e.Error())
		} else {
			m.ok("Local binding saved. Check rd status on both nodes.")
		}
		m.pause()
	case "1":
		host := detectPublicHintIP()
		if link, err := setuplink.ExportBundle(ctx, m.opts.DataDir, m.opts.SocketPath, prof.Name, host); err != nil {
			m.errMsg(err.Error())
		} else {
			m.println("\n  " + m.p().amber(link))
			if qr, qerr := panel.RenderQRTerminalUTF8(link, !m.opts.NoColor); qerr == nil && qr != "" {
				m.println("\n" + qr)
			}
		}
		m.pause()
	case "2":
		next := prof
		en := !(prof.Enabled == nil || *prof.Enabled)
		next.Enabled = &en
		if err := tunnels.EditProfile(tPath, rev, prof.Name, next, func(tunnels.Profile) error { return nil }); err != nil {
			m.errMsg(err.Error())
		} else {
			label := "enabled"
			if !en {
				label = "disabled"
			}
			m.ok(fmt.Sprintf("Tunnel %q %s.", prof.Name, label))
			if m.svc != nil && m.svc.Available() {
				_ = m.svc.Control("restart", m.opts.ServiceName)
			}
		}
		m.pause()
	case "3":
		next := prof
		if v, e := m.promptLine("Endpoint", prof.Endpoint); e == nil && v != "" {
			next.Endpoint = v
		}
		if v, e := m.promptLine("Preset (balance|turbo|aggressive|throughput)", orDash(prof.Preset)); e == nil && v != "" && v != "—" {
			next.Preset = v
		}
		if v, e := m.promptLine("Quota GB (0 = unlimited)", fmt.Sprintf("%.1f", prof.QuotaGB)); e == nil {
			if qv, pe := strconv.ParseFloat(strings.TrimSpace(v), 64); pe == nil && qv >= 0 {
				next.QuotaGB = qv
			}
		}
		if v, e := m.promptLine("TCP MSS clamp (0 = auto)", strconv.Itoa(prof.MSS)); e == nil {
			if mv, pe := strconv.Atoi(strings.TrimSpace(v)); pe == nil && (mv == 0 || (mv >= 536 && mv <= 65495)) {
				next.MSS = mv
			}
		}
		diffs := tunnels.DiffProfile(&prof, &next)
		if len(diffs) == 0 {
			m.info("No changes.")
			m.pause()
			return false
		}
		m.println("\n  " + m.p().bold("Review Changes:"))
		for _, d := range diffs {
			m.printf("    %-14s %s  ->  %s\n", d.Field, orDash(d.Old), m.p().amber(orDash(d.New)))
		}
		if ok, _ := m.promptConfirm("Apply these changes?", true); ok {
			if err := tunnels.EditProfile(tPath, rev, prof.Name, next, func(tunnels.Profile) error { return nil }); err != nil {
				m.errMsg(err.Error())
			} else {
				m.ok("Saved atomically to tunnels.yaml.")
			}
		}
		m.pause()
	case "4":
		res := tunnels.VerifyTunnelHandshake(ctx, m.opts.DataDir, prof, m.daemonOnline(ctx))
		if res.OK {
			m.ok(res.String())
		} else {
			m.warn(res.String())
		}
		m.pause()
	case "5":
		if m.svc != nil && m.svc.Available() {
			out, jerr := m.svc.JournalTail(m.opts.ServiceName, 30)
			if jerr != nil {
				m.warn(jerr.Error())
			}
			m.println(out)
		} else {
			m.info("systemctl unavailable on this host.")
		}
		m.pause()
	case "6":
		if ok, _ := m.promptConfirm(fmt.Sprintf("Delete tunnel %q?", prof.Name), false); ok {
			if err := tunnels.DeleteProfile(tPath, prof.Name); err != nil {
				m.errMsg(err.Error())
			} else {
				m.ok("Deleted tunnel " + prof.Name + " (.bak saved).")
			}
		}
		m.pause()
	}
	return false
}

func (m *Menu) manageConnectionTest(ctx context.Context) bool {
	m.clearScreen()
	m.renderSectionTitle("C", "Connection Test (Dual-Side Sync)", "Iran hosts TLS 1.3 coordinator · Single-screen in-place ANSI renderer")
	m.println()
	m.renderItem("1", "Start Coordinator on Iran", "generates 1-line rd test join command")
	m.renderItem("2", "Join from Kharej", "paste RD-TEST1|... code for live dual-sync")
	m.renderItem("0", "Back", "")
	m.println()
	c, err := m.promptLine("Select [0-2]", "1")
	if err != nil {
		return m.handleErr(err)
	}
	renderer := linktest.NewCoordinatorRenderer(m.out, m.opts.ClearScreen)
	switch strings.TrimSpace(c) {
	case "1":
		rawOK, _ := ops.CheckRawCapabilities()
		if !rawOK {
			if ok, _ := m.promptConfirm("CAP_NET_RAW is off (asymmetric-quic & icmp will be skipped). Enable now?", true); ok {
				if err := ops.EnableRawCapabilities(ops.ResolveRaahDaroBinary(), []string{
					"/etc/systemd/system/" + m.opts.ServiceName + ".service",
					"/etc/systemd/system/" + m.opts.PanelServiceName + ".service",
				}); err != nil {
					m.warn("CAP_NET_RAW setup failed: " + err.Error())
				} else {
					m.ok("CAP_NET_RAW / CAP_NET_ADMIN enabled.")
				}
			}
		}
		depth, _ := m.promptChoice("Test depth", []MenuChoice{
			{Key: "quick", Label: "Quick (~15s: 3 pings, no speed burst)"},
			{Key: "standard", Label: "Standard (~45s: 6 pings + 3s speed)", IsDefault: true},
			{Key: "deep", Label: "Deep (~2m: 10 pings + 6s sustained speed)"},
		}, "standard")
		scope, _ := m.promptChoice("Direction scope", []MenuChoice{
			{Key: "both", Label: "Both (Reverse + Direct)", IsDefault: true},
			{Key: "reverse", Label: "Reverse only (Kharej -> Iran)"},
			{Key: "direct", Label: "Direct only (Iran -> Kharej)"},
		}, "both")
		pubHost, err := m.promptLine("Iran public IP for join code", detectPublicHintIP())
		if err != nil {
			return m.handleErr(err)
		}
		coord, err := linktest.StartCoordinator(ctx, linktest.CoordinatorConfig{
			BindAddr:       "0.0.0.0",
			PublicHost:     strings.TrimSpace(pubHost),
			Depth:          depth,
			DirectionScope: scope,
		})
		if err != nil {
			m.errMsg(err.Error())
			m.pause()
			return false
		}
		defer coord.Stop()
		snap := coord.Snapshot()
		m.ok("Coordinator ready! Run on Kharej:")
		m.println("  " + m.p().amber(snap.JoinCommand))
		m.println("  " + m.p().muted("Code: "+snap.Code))
		ch, unsub := coord.Subscribe()
		defer unsub()
		var final linktest.CoordSnapshot
		for s := range ch {
			final = s
			renderer.Render(s)
			if s.Done {
				break
			}
		}
		if winner := final.Best.Winner(); final.Done && winner != nil && final.Phase == "done" {
			if ok, _ := m.promptConfirm("Create Tunnel with Winner ("+winner.Protocol+" "+winner.Direction+")?", true); ok {
				return m.runSetupIran(ctx, winner.Protocol, winner.Direction, final.Best.TCPMSSClamp)
			}
		}
		m.pause()
	case "2":
		code, err := m.promptLine("Paste RD-TEST1|... code from Iran", "")
		if err != nil {
			return m.handleErr(err)
		}
		final, err := linktest.JoinCoordinator(ctx, strings.TrimSpace(code), "0.0.0.0", func(s linktest.CoordSnapshot) {
			renderer.Render(s)
		})
		if err != nil {
			m.errMsg(err.Error())
		} else {
			renderer.Render(final)
		}
		m.pause()
	}
	return false
}

func (m *Menu) manageWebPanel() bool {
	m.clearScreen()
	m.renderSectionTitle("P", "Web Panel", "Standalone monitoring & management panel")
	cs, csErr := panel.OpenConfigStore(m.opts.DataDir)
	if csErr != nil || !cs.Exists() {
		m.info("Panel config not initialized yet (" + m.opts.DataDir + ").")
	} else {
		cfg := cs.Snapshot()
		m.printf("  Listen: %s   BasePath: %s   TLS: %s\n", orDash(cfg.ListenAddr), orDash(cfg.BasePath), orDash(string(cfg.TLSMode)))
	}
	if m.svc != nil && m.svc.Available() {
		m.printf("  Service (%s): %s\n", m.opts.PanelServiceName, m.svc.IsActive(m.opts.PanelServiceName))
	}
	m.println()
	m.renderItem("1", "Enable / Restart Panel Service", "")
	m.renderItem("2", "Disable / Stop Panel Service", "")
	m.renderItem("3", "Reset Panel Password", "")
	m.renderItem("0", "Back", "")
	m.println()
	c, err := m.promptLine("Select [0-3]", "0")
	if err != nil {
		return m.handleErr(err)
	}
	switch strings.TrimSpace(c) {
	case "1":
		portStr, _ := m.promptLine("Panel listen port", "55495")
		port, _ := strconv.Atoi(strings.TrimSpace(portStr))
		if port <= 0 || port > 65535 {
			port = 55495
		}
		user, _ := m.promptLine("Admin username", "admin")
		pass, _ := m.secretLine("Admin password (blank to auto-generate)")
		res, perr := panel.ProvisionPanelService(panel.ProvisionOptions{
			DataDir:    m.opts.DataDir,
			EnvPath:    m.opts.PanelEnvFile,
			UnitPath:   "/etc/systemd/system/" + m.opts.PanelServiceName + ".service",
			BinaryPath: ops.ResolveRaahDaroBinary(),
			Port:       port,
			Username:   user,
			Password:   pass,
		})
		if perr != nil {
			m.errMsg("Panel provisioning failed: " + perr.Error())
			m.pause()
			return false
		}
		syncDataDirOwner(m.opts.DataDir)
		if m.svc != nil && m.svc.Available() {
			_ = m.svc.Control("daemon-reload", m.opts.PanelServiceName)
			_ = m.svc.Control("enable", m.opts.PanelServiceName)
			if e := m.svc.Control("restart", m.opts.PanelServiceName); e != nil {
				m.errMsg(e.Error())
			} else {
				m.ok("Panel service active: " + m.svc.IsActive(m.opts.PanelServiceName))
			}
		} else {
			m.info("systemctl unavailable. Run: rd panel --dir " + m.opts.DataDir)
		}
		host := detectPublicHintIP()
		if host == "" {
			host = "YOUR_SERVER_IP"
		}
		_, pPort, _ := net.SplitHostPort(res.ListenAddr)
		if pPort == "" {
			pPort = strconv.Itoa(port)
		}
		m.ok(fmt.Sprintf("URL      : http://%s:%s%s/", host, pPort, strings.TrimSuffix(res.BasePath, "/")))
		m.ok("Username : " + res.Username)
		if res.Password != "" {
			m.ok("Password : " + res.Password)
		}
		m.pause()
	case "2":
		if m.svc != nil && m.svc.Available() {
			_ = m.svc.Control("stop", m.opts.PanelServiceName)
			_ = m.svc.Control("disable", m.opts.PanelServiceName)
			m.ok("Panel service stopped and disabled.")
		} else {
			m.info("systemctl unavailable on this host.")
		}
		m.pause()
	case "3":
		pass, err := m.secretLine("New panel password (min 8 chars)")
		if err != nil {
			return m.handleErr(err)
		}
		hash, herr := panel.HashPassword(pass)
		if herr != nil {
			m.errMsg(herr.Error())
			m.pause()
			return false
		}
		if csErr != nil {
			m.errMsg(csErr.Error())
			m.pause()
			return false
		}
		if _, uerr := cs.Update(func(c *panel.PanelConfigFile) error {
			c.PasswordHash = hash
			return nil
		}); uerr != nil {
			m.errMsg(uerr.Error())
		} else {
			syncDataDirOwner(m.opts.DataDir, cs.FilePath())
			m.ok("Panel password updated.")
		}
		m.pause()
	}
	return false
}

func (m *Menu) manageLocalProxy(ctx context.Context) bool {
	m.clearScreen()
	m.renderSectionTitle("X", "Local Proxy (SOCKS5 / HTTP)", "Built-in loopback egress proxy")
	cli := api.NewClient(m.opts.SocketPath)
	if st, err := cli.Proxy(ctx, localproxy.Config{Action: "status"}); err == nil {
		m.println("  " + st.String())
	} else {
		m.warn("Daemon unreachable: " + err.Error())
	}
	m.println()
	m.renderItem("1", "Enable SOCKS5 / HTTP Proxy", "")
	m.renderItem("2", "Disable Proxy", "")
	m.renderItem("0", "Back", "")
	m.println()
	c, err := m.promptLine("Select [0-2]", "0")
	if err != nil {
		return m.handleErr(err)
	}
	switch strings.TrimSpace(c) {
	case "1":
		kind, e := m.promptLine("Kind (socks5|http)", "socks5")
		if e != nil {
			return m.handleErr(e)
		}
		bind, e := m.promptLine("Bind address", "127.0.0.1:1080")
		if e != nil {
			return m.handleErr(e)
		}
		user, _ := m.promptLine("Username (blank for none)", "")
		pass := ""
		if user != "" {
			pass, _ = m.secretLine("Password")
		}
		st, perr := cli.Proxy(ctx, localproxy.Config{Action: "enable", Kind: kind, Bind: bind, User: user, Pass: pass})
		if perr != nil {
			m.errMsg(perr.Error())
		} else {
			m.ok(st.String())
		}
		m.pause()
	case "2":
		if st, perr := cli.Proxy(ctx, localproxy.Config{Action: "disable"}); perr != nil {
			m.errMsg(perr.Error())
		} else {
			m.ok(st.String())
		}
		m.pause()
	}
	return false
}

func (m *Menu) manageDoctor() bool {
	m.clearScreen()
	m.renderSectionTitle("D", "Doctor & Diagnostics", "Read-only checks across identity, tunnels.yaml, daemon, limits & clock")
	rep := doctor.Run(doctor.Options{ClientVersion: m.opts.Version, DataDir: m.opts.DataDir, SocketPath: m.opts.SocketPath})
	m.println()
	for _, c := range rep.Checks {
		tag := m.p().emerald("[PASS]")
		switch c.Status {
		case doctor.StatusWarn:
			tag = m.p().amber("[WARN]")
		case doctor.StatusFail:
			tag = m.p().danger("[FAIL]")
		case doctor.StatusInfo:
			tag = m.p().cyan("[INFO]")
		}
		m.printf("  %s %-20s %s\n", tag, c.Name, c.Summary)
		if c.Suggestion != "" {
			m.printf("         %s\n", c.Suggestion)
		}
	}
	m.printf("\n  Overall: %s (pass=%d warn=%d fail=%d)\n", rep.OverallStatus, rep.PassCount, rep.WarnCount, rep.FailCount)
	m.println()
	ans, err := m.promptLine("[m] Export IP-masked report · Enter to go back", "")
	if err != nil {
		return m.handleErr(err)
	}
	if strings.EqualFold(strings.TrimSpace(ans), "m") {
		masked := doctor.MaskReport(rep)
		m.println("\n  " + m.p().bold("IP-Masked Support Report:"))
		for _, c := range masked.Checks {
			m.printf("  [%s] %-20s %s\n", c.Status, c.Name, c.Summary)
		}
		m.pause()
	}
	return false
}

func (m *Menu) manageBackup() bool {
	m.clearScreen()
	m.renderSectionTitle("B", "Backup & Restore", "AES-256-GCM encrypted .rdbak archive")
	m.println()
	m.renderItem("1", "Create Backup (.rdbak)", "")
	m.renderItem("2", "Restore Backup (.rdbak)", "")
	m.renderItem("0", "Back", "")
	m.println()
	c, err := m.promptLine("Select [0-2]", "0")
	if err != nil {
		return m.handleErr(err)
	}
	switch strings.TrimSpace(c) {
	case "1":
		outPath, e := m.promptLine("Output file path", filepath.Join(m.opts.DataDir, "backup.rdbak"))
		if e != nil {
			return m.handleErr(e)
		}
		pass, _ := m.secretLine("Passphrase (blank for unencrypted)")
		sum, cerr := backup.Create(backup.CreateOptions{
			DataDir:    m.opts.DataDir,
			OutputPath: outPath,
			Passphrase: pass,
		})
		if cerr != nil {
			m.errMsg(cerr.Error())
		} else {
			m.ok(fmt.Sprintf("Backup written: %s (%d files)", sum.OutputPath, len(sum.Files)))
		}
		m.pause()
	case "2":
		inPath, e := m.promptLine("Backup file path", "")
		if e != nil {
			return m.handleErr(e)
		}
		pass, _ := m.secretLine("Passphrase (blank if unencrypted)")
		if _, rerr := backup.Restore(backup.RestoreOptions{
			DataDir:     m.opts.DataDir,
			ArchivePath: inPath,
			Passphrase:  pass,
			Force:       true,
		}); rerr != nil {
			m.errMsg(rerr.Error())
		} else {
			syncDataDirOwner(m.opts.DataDir)
			m.ok("Backup restored cleanly.")
		}
		m.pause()
	}
	return false
}

func (m *Menu) manageSystem(ctx context.Context) bool {
	m.clearScreen()
	m.renderSectionTitle("S", "System", "Kernel · Xray sync · Migration · Logs · Service")
	m.println()
	rawOK, rawDetail := ops.CheckRawCapabilities()
	capLabel := m.p().amber("MISSING")
	if rawOK {
		capLabel = m.p().emerald("ENABLED")
	}
	m.printf("  CAP_NET_RAW: %s  %s\n\n", capLabel, m.p().muted(rawDetail))
	m.renderItem("1", "Enable CAP_NET_RAW / CAP_NET_ADMIN (1-Click)", "unlock asymmetric-quic, icmp & l3tun")
	m.renderItem("2", "Migrate Legacy daemon.env -> tunnels.yaml", "non-destructive one-time import")
	m.renderItem("3", "Restart Tunnel Daemon", "")
	m.renderItem("4", "Stop Tunnel Daemon", "")
	m.renderItem("5", "View Daemon Logs", "")
	m.renderItem("6", "Kernel BBR & Xray Sync Hints", "")
	m.renderItem("0", "Back", "")
	m.println()
	c, err := m.promptLine("Select [0-6]", "0")
	if err != nil {
		return m.handleErr(err)
	}
	switch strings.TrimSpace(c) {
	case "1":
		if err := ops.EnableRawCapabilities(ops.ResolveRaahDaroBinary(), []string{
			"/etc/systemd/system/" + m.opts.ServiceName + ".service",
			"/etc/systemd/system/" + m.opts.PanelServiceName + ".service",
		}); err != nil {
			m.errMsg(err.Error())
		} else {
			if m.svc != nil && m.svc.Available() {
				_ = m.svc.Control("daemon-reload", m.opts.ServiceName)
				if m.svc.IsActive(m.opts.ServiceName) == "active" {
					_ = m.svc.Control("restart", m.opts.ServiceName)
				}
				if m.svc.IsActive(m.opts.PanelServiceName) == "active" {
					_ = m.svc.Control("restart", m.opts.PanelServiceName)
				}
			}
			m.ok("CAP_NET_RAW / CAP_NET_ADMIN enabled on binary & systemd units.")
		}
		m.pause()
	case "2":
		p, migrated, merr := MigrateLegacyDaemonEnv(m.opts.DataDir, m.opts.EnvFile)
		if merr != nil {
			m.errMsg(merr.Error())
		} else if !migrated {
			m.info("No migration needed (tunnels.yaml already exists or daemon.env is empty).")
		} else {
			m.ok(fmt.Sprintf("Migrated legacy daemon.env -> %q (%s -> %s)", p.Name, p.Direction, p.Endpoint))
		}
		m.pause()
	case "3":
		if m.svc != nil && m.svc.Available() {
			if e := m.svc.Control("restart", m.opts.ServiceName); e != nil {
				m.errMsg(e.Error())
			} else {
				m.ok("Daemon restarted.")
			}
		} else {
			m.info("systemctl unavailable.")
		}
		m.pause()
	case "4":
		if m.svc != nil && m.svc.Available() {
			_ = m.svc.Control("stop", m.opts.ServiceName)
			m.ok("Daemon stopped.")
		} else {
			m.info("systemctl unavailable.")
		}
		m.pause()
	case "5":
		if m.svc != nil && m.svc.Available() {
			out, jerr := m.svc.JournalTail(m.opts.ServiceName, 40)
			if jerr != nil {
				m.warn(jerr.Error())
			}
			m.println(out)
		} else {
			m.info("systemctl unavailable. Use: rd logs --dir " + m.opts.DataDir)
		}
		m.pause()
	case "6":
		m.info("Kernel BBR tuning : sudo bash scripts/tune-linux-tunnel.sh")
		m.info("Xray/3x-ui sync   : sudo rd integrate discover --xray-config /usr/local/etc/xray/config.json")
		m.info("Update / Uninstall: see install.sh (update | uninstall)")
		m.pause()
	}
	return false
}

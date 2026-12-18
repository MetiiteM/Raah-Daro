package menu

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"raah-daro/internal/backup"
	"raah-daro/internal/bot"
	"raah-daro/internal/ops"
	"raah-daro/internal/store"
)

// =========================================================================
// 7. Telegram Alert Bot (Kharej Server)
// =========================================================================

func (m *Menu) menuTelegramBot(ctx context.Context) bool {
	th := m.t()
	flash := ""
	for {
		svcState := "unavailable"
		if m.svc != nil && m.svc.Available() {
			svcState = m.svc.IsActive(m.opts.BotServiceName)
		}
		modBadge := th.warn("not configured")
		qSummary := th.muted("-")
		if cfg, _, err := bot.LoadConfig(m.opts.DataDir, ""); err == nil {
			if cfg.Enabled {
				modBadge = m.statusPill("enabled")
			} else {
				modBadge = m.statusPill("disabled")
			}
			pending := 0
			if q, qErr := bot.LoadAlertQueue(bot.QueuePath(m.opts.DataDir), cfg.QueueMaxItems); qErr == nil && q != nil {
				pending = q.Len()
			}
			qSummary = fmt.Sprintf("%d queued · %d chats", pending, len(cfg.AllowedChatIDs))
		}

		m.renderSubmenuHeader("7", "Telegram Alert Bot", m.formatRolePill(), []string{
			m.formatBoxTwoCol("Service", m.statusPill(svcState), "Module", modBadge),
			m.formatBoxOneCol("Queue", qSummary),
		})
		m.renderMenuItem("1", "Bot Config & Queue Status", "redacted token · chat IDs · queue")
		m.renderMenuItem("2", "Configure Token & Chat IDs", "save 0600 bot.yaml")
		m.renderMenuItem("3", "Verify Telegram API (getMe)", "test connectivity & sample ping")
		m.renderMenuItem("4", "Bot Service Control", m.opts.BotServiceName+" systemd")
		m.renderMenuItem("5", "Toggle Bot Module Enabled", "enable/disable without deleting keys")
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
			m.actionBotStatus()
			m.pause()
		case "2":
			if m.actionBotInit() {
				return true
			}
			m.pause()
		case "3":
			m.actionBotVerify(ctx)
			m.pause()
		case "4":
			if m.controlOptionalSidecarService(m.opts.BotServiceName) {
				return true
			}
			m.pause()
		case "5":
			if m.actionBotToggleEnabled() {
				return true
			}
			m.pause()
		default:
			flash = fmt.Sprintf("Invalid option %q. Choose 0-5.", ch)
		}
	}
}

func (m *Menu) actionBotStatus() {
	th := m.t()
	m.renderActionBanner("Telegram Bot Configuration", m.opts.BotServiceName)
	cfg, path, err := bot.LoadConfig(m.opts.DataDir, "")
	if err != nil {
		m.warn(fmt.Sprintf("Bot not configured yet (%v)", err))
		return
	}
	q, qErr := bot.LoadAlertQueue(bot.QueuePath(m.opts.DataDir), cfg.QueueMaxItems)
	pending := 0
	if qErr == nil && q != nil {
		pending = q.Len()
	}
	red := cfg.Redacted()
	m.printf("  Config File:   %s\n", th.muted(path))
	m.printf("  Enabled:       %v\n", red.Enabled)
	m.printf("  Token:         %s\n", th.muted(red.BotToken))
	m.printf("  Allowed Chats: %v\n", red.AllowedChatIDs)
	m.printf("  Queue Depth:   %d / %d %s\n", pending, red.QueueMaxItems, th.muted("(file="+bot.QueuePath(m.opts.DataDir)+")"))
}

func (m *Menu) actionBotInit() bool {
	m.renderActionBanner("Configure Telegram Bot", "0600 bot.yaml (Kharej outbound alerts)")
	tok, err := m.promptLine("Telegram Bot Token (from @BotFather)", "")
	if err != nil {
		return true
	}
	if strings.TrimSpace(tok) == "" {
		m.info("Cancelled.")
		return false
	}
	chatsRaw, err := m.promptLine("Allowed owner Telegram Chat IDs (comma-separated integers)", "")
	if err != nil {
		return true
	}
	var chatIDs []int64
	for _, part := range strings.Split(chatsRaw, ",") {
		p := strings.TrimSpace(part)
		if p == "" {
			continue
		}
		cid, perr := strconv.ParseInt(p, 10, 64)
		if perr != nil || cid == 0 {
			m.errMsg(fmt.Sprintf("Invalid chat ID %q", p))
			return false
		}
		chatIDs = append(chatIDs, cid)
	}
	if len(chatIDs) == 0 {
		m.errMsg("At least one valid numeric Telegram Chat ID is required.")
		return false
	}

	cfg := bot.DefaultConfig()
	cfg.BotToken = strings.TrimSpace(tok)
	cfg.AllowedChatIDs = chatIDs
	cfg.Source = "menu"
	if vErr := cfg.ValidateRuntime(); vErr != nil {
		m.errMsg(vErr.Error())
		return false
	}

	cfgPath := bot.ConfigPath(m.opts.DataDir)
	if _, statErr := os.Stat(cfgPath); statErr == nil {
		ok, cerr := m.promptConfirm("Overwrite existing "+cfgPath+" (saves .bak)?", false)
		if cerr != nil {
			return true
		}
		if !ok {
			m.info("Aborted.")
			return false
		}
	}
	if sErr := bot.SaveConfig(cfgPath, cfg); sErr != nil {
		m.errMsg(sErr.Error())
		return false
	}
	syncDataDirOwner(m.opts.DataDir, cfgPath)
	m.ok("Saved 0600 bot.yaml cleanly.")
	m.info("Optional next steps: run option [3] (getMe verify) and option [4] (enable/start " + m.opts.BotServiceName + ").")
	return false
}

func (m *Menu) actionBotToggleEnabled() bool {
	m.renderActionBanner("Toggle Telegram Bot Module", "preserve credentials & allowed chats")
	cfg, cfgPath, err := bot.LoadConfig(m.opts.DataDir, "")
	if err != nil {
		m.warn(fmt.Sprintf("Bot not configured yet (run option 2 first): %v", err))
		return false
	}
	m.printf("  Current Telegram Alert Bot module state (%s): enabled=%v\n", m.t().muted(cfgPath), cfg.Enabled)
	enable, cerr := m.promptConfirm("Enable Telegram Alert Bot module (tokens & chat IDs stay intact when disabled)?", !cfg.Enabled)
	if cerr != nil {
		return true
	}
	updated, path, changed, uErr := bot.UpdateEnabled(m.opts.DataDir, "", "menu-toggle", enable)
	if uErr != nil {
		m.errMsg(uErr.Error())
		return false
	}
	syncDataDirOwner(m.opts.DataDir, path)
	if changed {
		m.ok(fmt.Sprintf("Saved %s with enabled=%v (tokens & allowed chats preserved).", path, updated.Enabled))
	} else {
		m.info(fmt.Sprintf("No change: enabled is already %v in %s.", updated.Enabled, path))
	}
	if m.svc != nil && m.svc.Available() {
		if updated.Enabled {
			ok, scErr := m.promptConfirm("Enable and start "+m.opts.BotServiceName+" service now?", true)
			if scErr != nil {
				return true
			}
			if ok {
				m.actionControlService("enable", m.opts.BotServiceName)
				m.actionControlService("start", m.opts.BotServiceName)
			}
		} else {
			ok, scErr := m.promptConfirm("Stop and disable "+m.opts.BotServiceName+" service now?", true)
			if scErr != nil {
				return true
			}
			if ok {
				m.actionControlService("stop", m.opts.BotServiceName)
				m.actionControlService("disable", m.opts.BotServiceName)
			}
		}
	}
	return false
}

func (m *Menu) actionBotVerify(ctx context.Context) {
	m.renderActionBanner("Verify Telegram Bot API", "getMe & optional test notification")
	cfg, _, err := bot.LoadConfig(m.opts.DataDir, "")
	if err != nil {
		m.errMsg(err.Error())
		return
	}
	tg, err := bot.NewHTTPTelegramClient(cfg.APIBaseURL, cfg.BotToken, cfg.RequestTimeout, cfg.LongPollTimeout)
	if err != nil {
		m.errMsg(err.Error())
		return
	}
	qCtx, cancel := context.WithTimeout(ctx, cfg.RequestTimeout)
	me, meErr := tg.GetMe(qCtx)
	cancel()
	if meErr != nil {
		m.errMsg("Telegram API check failed: " + meErr.Error())
		return
	}
	m.ok(fmt.Sprintf("Connected cleanly to Telegram as @%s (id=%d)", me.Username, me.ID))
	sendPing, perr := m.promptConfirm(fmt.Sprintf("Send a test notification to Allowed Chats %v?", cfg.AllowedChatIDs), false)
	if perr != nil || !sendPing {
		return
	}
	sCtx, sCancel := context.WithTimeout(ctx, cfg.RequestTimeout)
	defer sCancel()
	msg := fmt.Sprintf("Raah-Daro Bot Test OK\nBot: @%s\nNode Dir: %s\nTime: %s",
		me.Username, m.opts.DataDir, time.Now().UTC().Format("2006-01-02 15:04:05 UTC"))
	for _, cid := range cfg.AllowedChatIDs {
		if sErr := tg.SendMessage(sCtx, cid, msg); sErr != nil {
			m.errMsg(fmt.Sprintf("Failed sending to chat %d: %v", cid, sErr))
		} else {
			m.ok(fmt.Sprintf("Sent test notification to chat %d cleanly.", cid))
		}
	}
}

// =========================================================================
// 8. Backup, Restore & Migration
// =========================================================================

func (m *Menu) menuBackupRestore() bool {
	th := m.t()
	flash := ""
	for {
		nodeState := th.warn("uninitialized")
		if store.Exists(m.opts.DataDir) {
			if id, iErr := store.LoadIdentity(m.opts.DataDir); iErr == nil {
				nodeState = id.NodeID + " (" + id.Role + ")"
			}
		}
		m.renderSubmenuHeader("8", "Backup, Restore & Migration", m.formatRolePill(), []string{
			m.formatBoxTwoCol("Cipher", th.ok("AES-256-GCM"), "Format", ".rdbak"),
			m.formatBoxOneCol("Node", nodeState),
		})
		m.renderMenuItem("1", "Create Encrypted Backup", "export signed & encrypted .rdbak")
		m.renderMenuItem("2", "Inspect & Verify Archive", "decrypt manifest & verify SHA-256")
		m.renderMenuItem("3", "Restore Node State", "dry-run verify + snapshot rollback")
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
			if m.actionBackupCreate() {
				return true
			}
			m.pause()
		case "2":
			if m.actionBackupInspect() {
				return true
			}
			m.pause()
		case "3":
			if m.actionBackupRestore() {
				return true
			}
			m.pause()
		default:
			flash = fmt.Sprintf("Invalid option %q. Choose 0-3.", ch)
		}
	}
}

func (m *Menu) actionBackupCreate() bool {
	m.renderActionBanner("Create Encrypted Backup", "AES-256-GCM .rdbak snapshot")
	defOut := filepath.Join(os.TempDir(), fmt.Sprintf("raah-daro-%s.rdbak", time.Now().UTC().Format("20060102-150405")))
	outPath, err := m.promptLine("Output .rdbak archive path", defOut)
	if err != nil {
		return true
	}
	pass, err := m.bundlePassword()
	if err != nil {
		return true
	}
	if pass == "" {
		m.errMsg("Encryption passphrase required")
		return false
	}
	force := false
	if _, serr := os.Stat(outPath); serr == nil {
		ok, cerr := m.promptConfirm("Output file exists. Overwrite?", false)
		if cerr != nil {
			return true
		}
		if !ok {
			m.info("Aborted.")
			return false
		}
		force = true
	}
	sum, cerr := backup.Create(backup.CreateOptions{
		DataDir:    m.opts.DataDir,
		OutputPath: outPath,
		Passphrase: pass,
		Force:      force,
	})
	if cerr != nil {
		m.errMsg(cerr.Error())
		return false
	}
	m.println()
	m.ok("Backup archive created (0600):")
	m.printf("    File:      %s (%d bytes)\n", sum.OutputPath, sum.ArchiveLen)
	m.printf("    SHA-256:   %s\n", m.t().muted(sum.ArchiveSHA))
	m.printf("    Encrypted: %v | Node: %s (%s) | Files: %d\n", sum.Encrypted, sum.NodeID, sum.Role, len(sum.Files))
	return false
}

func (m *Menu) actionBackupInspect() bool {
	th := m.t()
	m.renderActionBanner("Inspect & Verify Backup", "check integrity & file manifest")
	inPath, err := m.promptLine("Path to .rdbak backup file", "")
	if err != nil {
		return true
	}
	if inPath == "" {
		return false
	}
	pass, err := m.bundlePassword()
	if err != nil {
		return true
	}
	man, enc, iErr := backup.Inspect(inPath, pass)
	if iErr != nil {
		m.errMsg(iErr.Error())
		return false
	}
	m.println()
	m.ok("Backup verified cleanly:")
	m.printf("    Encrypted:  %v\n", enc)
	m.printf("    Node:       %s (%s)\n", man.NodeID, man.Role)
	m.printf("    Created At: %s\n\n", man.CreatedAt.Format(time.RFC3339))
	if len(man.Files) > 0 {
		var rows [][]string
		for _, f := range man.Files {
			rows = append(rows, []string{
				f.Name,
				fmt.Sprintf("%04o", f.Mode),
				formatBytesIEC(f.Size),
				th.muted(shortHex(f.SHA256, 16) + "…"),
			})
		}
		m.renderTable([]string{"File", "Mode", "Size", "SHA-256"}, []int{24, 6, 10, 20}, rows)
	}
	return false
}

func shortHex(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func (m *Menu) actionBackupRestore() bool {
	m.renderActionBanner("Restore Node State", "pre-flight dry-run + automatic snapshot")
	inPath, err := m.promptLine("Path to .rdbak archive to restore", "")
	if err != nil {
		return true
	}
	if inPath == "" {
		return false
	}
	pass, err := m.bundlePassword()
	if err != nil {
		return true
	}

	dryRes, dErr := backup.Restore(backup.RestoreOptions{
		DataDir:     m.opts.DataDir,
		ArchivePath: inPath,
		Passphrase:  pass,
		DryRun:      true,
	})
	if dErr != nil {
		m.errMsg("Pre-restore verification failed: " + dErr.Error())
		return false
	}
	m.ok(fmt.Sprintf("[Dry-Run OK] Verified %d file(s) from %s.", len(dryRes.RestoredFiles), inPath))

	ok, cerr := m.promptConfirm("Proceed to restore into "+m.opts.DataDir+" (creates 0600 pre-restore snapshot)?", false)
	if cerr != nil {
		return true
	}
	if !ok {
		m.info("Aborted.")
		return false
	}

	stoppedForRestore := false
	if m.svc != nil && m.svc.Available() && m.svc.IsActive(m.opts.ServiceName) == "active" {
		stopNow, serr := m.promptConfirm("Tunnel daemon is currently running. Stop "+m.opts.ServiceName+" cleanly before restoring?", true)
		if serr != nil {
			return true
		}
		if stopNow {
			if ctlErr := m.svc.Control("stop", m.opts.ServiceName); ctlErr != nil {
				m.errMsg(ctlErr.Error())
				return false
			}
			stoppedForRestore = true
		}
	}

	res, rErr := backup.Restore(backup.RestoreOptions{
		DataDir:     m.opts.DataDir,
		ArchivePath: inPath,
		Passphrase:  pass,
		DryRun:      false,
	})
	if rErr != nil {
		m.errMsg(rErr.Error())
		return false
	}
	syncDataDirOwner(m.opts.DataDir)
	m.ok(fmt.Sprintf("Restored %d file(s) into %s cleanly.", len(res.RestoredFiles), res.DataDir))
	if res.PreRestoreBackup != "" {
		m.printf("    Pre-restore snapshot: %s\n", m.t().muted(res.PreRestoreBackup))
	}
	if stoppedForRestore {
		startNow, serr := m.promptConfirm("Start "+m.opts.ServiceName+" now?", true)
		if serr == nil && startNow {
			m.actionControlService("start", m.opts.ServiceName)
		}
	}
	return false
}

// =========================================================================
// 9. Kernel BBR/MTU Optimizer, Open-Net Probe & Firewall Hints
// =========================================================================

func (m *Menu) menuOpsOptimizer(ctx context.Context) bool {
	th := m.t()
	for {
		audit := ops.AuditKernel()
		sysM := ops.SampleSystemMetrics()
		rawLbl := th.warn("CAP_NET_RAW: off")
		if sysM.RawCapAvailable {
			rawLbl = th.ok("CAP_NET_RAW: ready")
		}
		m.renderSubmenuHeader("9", "Kernel, BBR & Ops", m.formatRolePill(), []string{
			m.formatBoxTwoCol("Host", fmt.Sprintf("CPU %.1f%% · RAM %.1f%% (%d/%d MB) · %s", sysM.CPUPercent, sysM.RAMPercent, sysM.RAMUsedMB, sysM.RAMTotalMB, rawLbl), "Kernel", fmt.Sprintf("%d%% (%d/%d tuned)", audit.ScorePct, audit.AlignedCnt, audit.TotalCnt)),
		})
		m.renderMenuItem("1", "Audit Kernel Networking (BBR / FQ / Buffers / PMTUD)", "read-only sysctl table")
		m.renderMenuItem("2", "Apply Recommended Kernel Tuning", "/etc/sysctl.d/99-raah-daro.conf")
		m.renderMenuItem("3", "Probe Open Internet & Check Clock Skew", "Google · GitHub · Cloudflare + Date skew")
		m.renderMenuItem("4", "Show UFW / Port Firewall Hints", "")
		m.println()
		m.renderMenuItem("0", "Back to Main Menu", "")
		m.println()

		ch, err := m.promptLine("Choice", "0")
		if err != nil {
			return true
		}
		switch ch {
		case "0", "b", "q":
			return false
		case "1":
			m.renderActionBanner("Kernel Sysctl Audit", audit.OS)
			for _, p := range audit.Params {
				state := th.ok("OK")
				if !p.Aligned {
					state = th.warn("TUNE")
				}
				m.printf("  %-36s %-10s (cur=%s rec=%s)\n", p.Key, state, orDash(p.Current), p.Recommended)
			}
			m.pause()
		case "2":
			ok, cerr := m.promptConfirm("Write /etc/sysctl.d/99-raah-daro.conf and apply sysctl -w now?", true)
			if cerr != nil {
				return true
			}
			if !ok {
				continue
			}
			res, tErr := ops.ApplyKernelTuning(false, "")
			if tErr != nil {
				m.errMsg("Kernel tuning failed: " + tErr.Error())
			} else {
				m.ok(fmt.Sprintf("Applied %d kernel parameters (%s). Score: %d%%", res.Applied, res.ConfigPath, res.AuditAfter.ScorePct))
			}
			m.pause()
		case "3":
			m.info("Probing Google / GitHub / Cloudflare...")
			pCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			probes := ops.ProbeExternalTargets(pCtx, nil, 4*time.Second)
			cancel()
			var skewFound *int64
			for _, pr := range probes {
				if pr.Reachable {
					skewStr := ""
					if pr.ClockSkewS != nil {
						skewFound = pr.ClockSkewS
						skewStr = fmt.Sprintf(" skew=%ds", *pr.ClockSkewS)
					}
					m.printf("  %s %-12s %.1f ms (HTTP %d)%s\n", th.ok("●"), pr.Name, pr.RTTMs, pr.StatusCode, skewStr)
				} else {
					m.printf("  %s %-12s unreachable (%s)\n", th.err("○"), pr.Name, pr.Error)
				}
			}
			if skewFound != nil && (*skewFound > 60 || *skewFound < -60) {
				syncNow, serr := m.promptConfirm(fmt.Sprintf("Clock skew is %ds (>60s). Sync system UTC clock now?", *skewFound), true)
				if serr == nil && syncNow {
					if sErr := ops.SyncSystemClock(time.Now().UTC().Add(-time.Duration(*skewFound) * time.Second)); sErr != nil {
						m.errMsg("Clock sync failed: " + sErr.Error())
					} else {
						m.ok("System clock synchronized cleanly.")
					}
				}
			}
			m.pause()
		case "4":
			m.showFirewallAndBBRHints()
			m.pause()
		}
	}
}

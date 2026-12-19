package menu

import (
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"raah-daro/internal/panel"
)

// =========================================================================
// 6. Web Panel, External Access, TLS, 2FA & Passkeys
// =========================================================================

func (m *Menu) menuWebPanel() bool {
	th := m.t()
	flash := ""
	for {
		svcState := "unavailable"
		if m.svc != nil && m.svc.Available() {
			svcState = m.svc.IsActive(m.opts.PanelServiceName)
		}
		snap, envMap, listenAddr, basePath, tlsMode, controlsEnabled := m.loadEffectivePanelView()
		modeBadge := th.muted("read-only")
		if controlsEnabled {
			modeBadge = th.ok("interactive")
		}
		hasTok := strings.TrimSpace(envMap["RAAH_DARO_PANEL_TOKEN"]) != ""
		hasTOTP := snap.TOTPSecret != "" || strings.TrimSpace(envMap["RAAH_DARO_PANEL_TOTP_SECRET"]) != ""
		hasPass := snap.Username != "" && snap.PasswordHash != ""
		mark := func(b bool) string {
			if b {
				return th.ok("✓")
			}
			return th.muted("-")
		}
		authSummary := fmt.Sprintf("Pass:%s Tok:%s 2FA:%s PK:%d", mark(hasPass), mark(hasTok), mark(hasTOTP), len(snap.Passkeys))

		m.renderSubmenuHeader("6", "Web Panel, TLS & Passkeys", m.formatRolePill(), []string{
			m.formatBoxTwoCol("Service", m.statusPill(svcState), "Controls", modeBadge),
			m.formatBoxTwoCol("Listen", listenAddr, "TLS", string(tlsMode)),
			m.formatBoxTwoCol("Path", basePath, "Auth", authSummary),
		})

		m.renderGroupHeading("Access, Auth & Service")
		m.renderMenuItem("1", "Panel Status, URL & Hints", "effective config & access command")
		m.renderMenuItem("2", "Rotate Bearer Token", "generate RAAH_DARO_PANEL_TOKEN")
		m.renderMenuItem("3", "Setup Offline 2FA TOTP", "QR code + 8 recovery codes")
		m.renderMenuItem("4", "Panel Service Control", m.opts.PanelServiceName+" systemd")
		m.renderMenuItem("5", "Toggle Interactive Controls", "enable/disable POST mutations")
		m.println()

		m.renderGroupHeading("External HTTPS & Hardening")
		m.renderMenuItem("6", "Quick External HTTPS Setup", "port · secret path · TLS · admin")
		m.renderMenuItem("7", "Listen, Base Path & TLS Mode", "auto / custom cert / off")
		m.renderMenuItem("8", "Admin Username & Password", "update panel login credentials")
		m.renderMenuItem("9", "View / Clear 2FA TOTP", "display active QR or disable 2FA")
		m.renderMenuItem("10", "Manage WebAuthn Passkeys", "list or revoke registered keys")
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
			m.actionShowPanelInfo()
			m.pause()
		case "2":
			if m.actionRotatePanelToken() {
				return true
			}
			m.pause()
		case "3":
			if m.actionInitPanelTOTP() {
				return true
			}
			m.pause()
		case "4":
			if m.actionPanelServiceControl() {
				return true
			}
			m.pause()
		case "5":
			if m.actionTogglePanelControls() {
				return true
			}
			m.pause()
		case "6":
			if m.actionQuickPanelExternalSetup() {
				return true
			}
			m.pause()
		case "7":
			if m.actionEditPanelNetworkAndTLS() {
				return true
			}
			m.pause()
		case "8":
			if m.actionSetPanelCredentials() {
				return true
			}
			m.pause()
		case "9":
			if m.actionManagePanelTOTP() {
				return true
			}
			m.pause()
		case "10":
			if m.actionManagePanelPasskeys() {
				return true
			}
			m.pause()
		default:
			flash = fmt.Sprintf("Invalid option %q. Choose 0-10.", ch)
		}
	}
}

var orderedPanelEnvKeys = []string{
	"RAAH_DARO_PANEL_TOKEN",
	"RAAH_DARO_PANEL_TOTP_SECRET",
	"RAAH_DARO_PANEL_CONTROLS",
}

func isEnvTrue(envMap map[string]string, key string) bool {
	switch strings.ToLower(strings.TrimSpace(envMap[key])) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func (m *Menu) loadEffectivePanelView() (snap panel.PanelConfigFile, envMap map[string]string, listenAddr, basePath string, tlsMode panel.TLSMode, controlsEnabled bool) {
	if cs, err := panel.OpenConfigStore(m.opts.DataDir); err == nil {
		snap = cs.Snapshot()
	}
	if parsed, err := ParseEnvFile(m.opts.PanelEnvFile); err == nil {
		envMap = parsed
	} else {
		envMap = map[string]string{}
	}

	listenAddr = snap.ListenAddr
	if listenAddr == "" {
		listenAddr = panel.DefaultListenAddr
	}
	basePath = snap.BasePath
	if basePath == "" {
		basePath = "/"
	}
	tlsMode = snap.TLSMode
	if tlsMode == "" {
		tlsMode = panel.TLSModeOff
	}
	if snap.ControlsEnabled != nil {
		controlsEnabled = *snap.ControlsEnabled
	} else {
		controlsEnabled = isEnvTrue(envMap, "RAAH_DARO_PANEL_CONTROLS")
	}
	return snap, envMap, listenAddr, basePath, tlsMode, controlsEnabled
}

func (m *Menu) ensurePanelSystemdUnit() error {
	unitName := strings.TrimSpace(m.opts.PanelServiceName)
	if unitName == "" || strings.ContainsAny(unitName, `/\`) {
		return nil
	}
	if !strings.HasSuffix(unitName, ".service") {
		unitName += ".service"
	}
	unitPath := filepath.Join("/etc/systemd/system", unitName)
	if _, err := os.Stat(unitPath); err == nil {
		return nil
	}
	if os.Geteuid() != 0 {
		return nil
	}
	binPath, err := os.Executable()
	if err != nil || strings.TrimSpace(binPath) == "" {
		binPath = "/usr/local/bin/raah-daro"
	}
	dataDir := strings.TrimSpace(m.opts.DataDir)
	if dataDir == "" {
		dataDir = DefaultSystemDataDir
	}
	unit := fmt.Sprintf(`# Managed by Raah-Daro panel setup
[Unit]
Description=Raah-Daro Web Monitoring Panel
Documentation=https://github.com/MetiiteM/Raah-Daro
After=network-online.target raah-daro.service
Wants=network-online.target

[Service]
Type=simple
User=raah-daro
Group=raah-daro
WorkingDirectory=%s
StateDirectory=raah-daro
StateDirectoryMode=0700

Environment=GOMEMLIMIT=128MiB
ExecStart=%s panel --dir %s

Restart=on-failure
RestartSec=3s
TimeoutStopSec=15s

MemoryMax=192M
MemoryHigh=128M
TasksMax=128
LimitNOFILE=16384

NoNewPrivileges=true
ProtectSystem=strict
ReadWritePaths=%s
ProtectHome=true
PrivateTmp=true
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectControlGroups=true
RestrictSUIDSGID=true
LockPersonality=true
RestrictRealtime=true
CapabilityBoundingSet=
AmbientCapabilities=
UMask=0077

StandardOutput=journal
StandardError=journal
SyslogIdentifier=raah-daro-panel

[Install]
WantedBy=multi-user.target
`, dataDir, binPath, dataDir, dataDir)
	if err := os.WriteFile(unitPath, []byte(unit), 0o644); err != nil {
		return fmt.Errorf("failed to write %s: %w", unitPath, err)
	}
	_ = m.svc.Control("daemon-reload", "")
	m.ok("Created systemd unit " + unitPath)
	return nil
}

func (m *Menu) restartOrOfferPanelService() bool {
	if m.svc == nil || !m.svc.Available() {
		return false
	}
	if m.svc.IsActive(m.opts.PanelServiceName) == "active" {
		m.actionControlService("restart", m.opts.PanelServiceName)
		return false
	}
	ok, cerr := m.promptConfirm("Enable and start "+m.opts.PanelServiceName+" service now?", true)
	if cerr != nil {
		return true
	}
	if ok {
		if err := m.ensurePanelSystemdUnit(); err != nil {
			m.errMsg(err.Error())
			return false
		}
		m.actionControlService("enable", m.opts.PanelServiceName)
		m.actionControlService("start", m.opts.PanelServiceName)
	}
	return false
}

func copyCustomTLSFilesToDataDir(dataDir, certSrc, keySrc string) (string, string, error) {
	certSrc = strings.TrimSpace(certSrc)
	keySrc = strings.TrimSpace(keySrc)
	if certSrc == "" || keySrc == "" {
		return "", "", errors.New("both certificate and private key paths are required")
	}
	if _, err := tls.LoadX509KeyPair(certSrc, keySrc); err != nil {
		return "", "", fmt.Errorf("invalid TLS keypair: %w", err)
	}
	certBytes, err := os.ReadFile(certSrc)
	if err != nil {
		return "", "", fmt.Errorf("failed reading certificate %s: %w", certSrc, err)
	}
	keyBytes, err := os.ReadFile(keySrc)
	if err != nil {
		return "", "", fmt.Errorf("failed reading private key %s: %w", keySrc, err)
	}
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return "", "", err
	}
	certDst := filepath.Join(dataDir, panel.PanelCertFileName)
	keyDst := filepath.Join(dataDir, panel.PanelKeyFileName)
	if err := os.WriteFile(certDst, certBytes, 0644); err != nil {
		return "", "", err
	}
	_ = os.Chmod(certDst, 0644)
	if err := os.WriteFile(keyDst, keyBytes, 0600); err != nil {
		return "", "", err
	}
	_ = os.Chmod(keyDst, 0600)
	return certDst, keyDst, nil
}

func (m *Menu) actionShowPanelInfo() {
	th := m.t()
	svcState := "unavailable"
	if m.svc != nil && m.svc.Available() {
		svcState = m.svc.IsActive(m.opts.PanelServiceName)
	}
	snap, envMap, listenAddr, basePath, tlsMode, controlsEnabled := m.loadEffectivePanelView()
	hasTok := strings.TrimSpace(envMap["RAAH_DARO_PANEL_TOKEN"]) != ""
	hasTOTP := snap.TOTPSecret != "" || strings.TrimSpace(envMap["RAAH_DARO_PANEL_TOTP_SECRET"]) != ""
	hasPass := snap.Username != "" && snap.PasswordHash != ""

	hostHint := detectPublicHintIP()
	if hostHint == "" {
		hostHint = "<SERVER_IP>"
	}
	bindHost, bindPort, _ := net.SplitHostPort(listenAddr)
	if bindPort == "" {
		bindPort = "8088"
	}

	m.renderActionBanner("Web Panel Overview", m.opts.PanelServiceName)
	m.printf("  Service:        %s %s\n", colorServiceState(m, svcState), th.muted("("+m.opts.PanelServiceName+")"))
	m.printf("  Panel Env File: %s\n", th.muted(m.opts.PanelEnvFile))
	m.printf("  Panel Config:   %s\n", th.muted(filepath.Join(m.opts.DataDir, panel.PanelConfigFileName)))
	m.printf("  Listen / TLS:   %s (tls=%s, base_path=%s)\n", listenAddr, tlsMode, basePath)
	m.printf("  Controls Mode:  interactive=%v %s\n", controlsEnabled, th.muted("(RAAH_DARO_PANEL_CONTROLS)"))
	m.printf("  Password Auth:  configured=%v (user=%s)\n", hasPass, orDash(snap.Username))
	m.printf("  Bearer Token:   configured=%v %s\n", hasTok, th.muted("(shown only during rotation)"))
	m.printf("  TOTP 2FA:       configured=%v\n", hasTOTP)
	m.printf("  Passkeys:       %d registered\n", len(snap.Passkeys))

	m.println()
	if panel.IsLoopbackHost(bindHost) {
		scheme := "http"
		if tlsMode != panel.TLSModeOff {
			scheme = "https"
		}
		m.renderCommandBlock("Safe SSH port-forward command from your PC:", []string{
			fmt.Sprintf("ssh -N -L %s:127.0.0.1:%s root@%s", bindPort, bindPort, hostHint),
		})
		m.printf("  Browser URL:    %s://127.0.0.1:%s%s\n", scheme, bindPort, basePath)
	} else {
		scheme := "http"
		if tlsMode != panel.TLSModeOff {
			scheme = "https"
		}
		dispHost := bindHost
		if dispHost == "" || dispHost == "0.0.0.0" || dispHost == "::" {
			dispHost = hostHint
		}
		m.renderCommandBlock("External Web Panel Access & Firewall Hint:", []string{
			fmt.Sprintf("%s://%s%s", scheme, net.JoinHostPort(dispHost, bindPort), basePath),
			fmt.Sprintf("ufw allow %s/tcp   # manual firewall hint", bindPort),
		})
	}
}

func (m *Menu) actionRotatePanelToken() bool {
	m.renderActionBanner("Rotate Panel Bearer Token", m.opts.PanelEnvFile)
	existing := map[string]string{}
	if parsed, err := ParseEnvFile(m.opts.PanelEnvFile); err == nil {
		existing = parsed
	}
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		m.errMsg(err.Error())
		return false
	}
	gen := base64.RawURLEncoding.EncodeToString(buf)
	tok, err := m.promptLine("New Bearer Token (press Enter for random generated token)", gen)
	if err != nil {
		return true
	}
	if strings.TrimSpace(tok) == "" {
		m.info("Cancelled.")
		return false
	}
	existing["RAAH_DARO_PANEL_TOKEN"] = strings.TrimSpace(tok)
	bak, sErr := SaveEnvFile(
		m.opts.PanelEnvFile,
		"Raah-Daro Web Monitoring & Management Panel Environment (0640 root:raah-daro)",
		"raah-daro",
		0640,
		existing,
		orderedPanelEnvKeys,
	)
	if sErr != nil {
		m.errMsg(sErr.Error())
		return false
	}
	m.ok("Saved panel token into " + m.opts.PanelEnvFile + " (0640).")
	m.printf("    Token (shown once): %s\n", existing["RAAH_DARO_PANEL_TOKEN"])
	if bak != "" {
		m.printf("    Backup:             %s\n", m.t().muted(bak))
	}
	if m.svc != nil && m.svc.Available() {
		ok, cerr := m.promptConfirm("Restart "+m.opts.PanelServiceName+" now?", true)
		if cerr == nil && ok {
			m.actionControlService("restart", m.opts.PanelServiceName)
		}
	}
	return false
}

func (m *Menu) actionInitPanelTOTP() bool {
	m.renderActionBanner("Setup Offline 2FA TOTP", "RFC 6238 authenticator + 8 recovery codes")
	sec, err := panel.GenerateTOTPSecret()
	if err != nil {
		m.errMsg(err.Error())
		return false
	}
	account := "node-panel"
	if cs, cErr := panel.OpenConfigStore(m.opts.DataDir); cErr == nil {
		if u := strings.TrimSpace(cs.Snapshot().Username); u != "" {
			account = u
		}
	}
	uri, err := panel.ProvisioningURI("Raah-Daro", account, sec)
	if err != nil {
		m.errMsg(err.Error())
		return false
	}
	m.ok("Generated RFC 6238 TOTP Secret:")
	m.printf("    Base32 Secret: %s\n", sec)
	m.printf("    otpauth URI:   %s\n", m.t().muted(uri))
	if qrStr, qErr := panel.RenderQRTerminalUTF8(uri, !m.opts.NoColor && m.opts.PauseOnAction); qErr == nil {
		m.println()
		m.printf("%s", qrStr)
	}
	saveNow, cerr := m.promptConfirm("Save TOTP secret into "+m.opts.PanelEnvFile+"?", false)
	if cerr != nil {
		return true
	}
	if saveNow {
		existing := map[string]string{}
		if parsed, pErr := ParseEnvFile(m.opts.PanelEnvFile); pErr == nil {
			existing = parsed
		}
		existing["RAAH_DARO_PANEL_TOTP_SECRET"] = sec
		if _, sErr := SaveEnvFile(
			m.opts.PanelEnvFile,
			"Raah-Daro Web Monitoring & Management Panel Environment (0640 root:raah-daro)",
			"raah-daro",
			0640,
			existing,
			orderedPanelEnvKeys,
		); sErr != nil {
			m.errMsg(sErr.Error())
			return false
		}
		m.ok("Saved RAAH_DARO_PANEL_TOTP_SECRET into " + m.opts.PanelEnvFile + ".")

		if cs, cErr := panel.OpenConfigStore(m.opts.DataDir); cErr == nil {
			if recPlain, recHashes, rErr := panel.GenerateRecoveryCodes(8); rErr == nil {
				if _, uErr := cs.Update(func(cfg *panel.PanelConfigFile) error {
					cfg.TOTPSecret = sec
					cfg.RecoveryCodeHashes = recHashes
					return nil
				}); uErr == nil {
					syncDataDirOwner(m.opts.DataDir)
					m.ok("Saved 8 single-use recovery codes into " + cs.FilePath() + ":")
					m.printf("    %s\n", strings.Join(recPlain, "  "))
				}
			}
		}
	}
	return false
}

func (m *Menu) actionTogglePanelControls() bool {
	m.renderActionBanner("Toggle Interactive Controls", "panel POST management API")
	existing := map[string]string{}
	if parsed, err := ParseEnvFile(m.opts.PanelEnvFile); err == nil {
		existing = parsed
	}
	_, _, _, _, _, cur := m.loadEffectivePanelView()
	m.printf("  Current setting: %v\n", cur)
	enable, cerr := m.promptConfirm("Enable interactive management controls (policy mode, pin, drain, carriers, peer revoke)?", !cur)
	if cerr != nil {
		return true
	}
	val := "false"
	if enable {
		val = "true"
	}
	existing["RAAH_DARO_PANEL_CONTROLS"] = val
	bak, sErr := SaveEnvFile(
		m.opts.PanelEnvFile,
		"Raah-Daro Web Monitoring & Management Panel Environment (0640 root:raah-daro)",
		"raah-daro",
		0640,
		existing,
		orderedPanelEnvKeys,
	)
	if sErr != nil {
		m.errMsg(sErr.Error())
		return false
	}
	if cs, cErr := panel.OpenConfigStore(m.opts.DataDir); cErr == nil && cs.Exists() {
		_, _ = cs.Update(func(cfg *panel.PanelConfigFile) error {
			v := enable
			cfg.ControlsEnabled = &v
			return nil
		})
		syncDataDirOwner(m.opts.DataDir)
	}
	m.ok("Saved RAAH_DARO_PANEL_CONTROLS=" + val + " into " + m.opts.PanelEnvFile + ".")
	if bak != "" {
		m.printf("    Backup: %s\n", m.t().muted(bak))
	}
	if m.svc != nil && m.svc.Available() {
		ok, cerr := m.promptConfirm("Restart "+m.opts.PanelServiceName+" now to apply?", true)
		if cerr == nil && ok {
			m.actionControlService("restart", m.opts.PanelServiceName)
		}
	}
	return false
}

func normalizeMenuListenInput(raw, fallback string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return fallback, nil
	}
	if strings.EqualFold(s, "random") {
		p, err := panel.PickFreeRandomPort()
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("0.0.0.0:%d", p), nil
	}
	if !strings.Contains(s, ":") {
		if p, err := strconv.Atoi(s); err == nil && p > 0 && p <= 65535 {
			return fmt.Sprintf("0.0.0.0:%d", p), nil
		}
	}
	host, portStr, err := net.SplitHostPort(s)
	if err != nil {
		return "", fmt.Errorf("invalid address %q (expected IP:PORT or PORT)", s)
	}
	if host == "" {
		host = "0.0.0.0"
	}
	if portStr == "0" {
		p, pErr := panel.PickFreeRandomPort()
		if pErr != nil {
			return "", pErr
		}
		portStr = strconv.Itoa(p)
	}
	return net.JoinHostPort(host, portStr), nil
}

func (m *Menu) actionQuickPanelExternalSetup() bool {
	m.renderActionBanner("Quick External HTTPS Setup", "port · secret path · TLS · admin credentials")
	cs, err := panel.OpenConfigStore(m.opts.DataDir)
	if err != nil {
		m.errMsg(err.Error())
		return false
	}
	snap := cs.Snapshot()

	defListen := snap.ListenAddr
	if defListen == "" || isLoopbackHostOnly(defListen) {
		if p, pErr := panel.PickFreeRandomPort(); pErr == nil {
			defListen = fmt.Sprintf("0.0.0.0:%d", p)
		} else {
			defListen = "0.0.0.0:24580"
		}
	}
	inListen, err := m.promptLine("Listen IP:Port (or port / 'random')", defListen)
	if err != nil {
		return true
	}
	listenAddr, err := normalizeMenuListenInput(inListen, defListen)
	if err != nil {
		m.errMsg(err.Error())
		return false
	}

	defPath := snap.BasePath
	if defPath == "" || defPath == "/" {
		if rp, rErr := panel.GenerateRandomBasePath(); rErr == nil {
			defPath = rp
		} else {
			defPath = "/rd-panel/"
		}
	}
	inPath, err := m.promptLine("Secret Base Path (or 'random')", defPath)
	if err != nil {
		return true
	}
	var basePath string
	if strings.EqualFold(strings.TrimSpace(inPath), "random") {
		basePath, err = panel.GenerateRandomBasePath()
	} else {
		basePath, err = panel.NormalizeBasePath(inPath)
	}
	if err != nil {
		m.errMsg(err.Error())
		return false
	}

	defTLS := string(snap.TLSMode)
	if defTLS == "" {
		defTLS = string(panel.TLSModeAuto)
	}
	tlsChoices := []MenuChoice{
		{Key: "auto", Label: "auto — Auto-generate self-signed ECDSA certificate (Default)", IsDefault: true},
		{Key: "custom", Label: "custom — Use custom domain certificate and private key"},
		{Key: "off", Label: "off — Disabled (Plain unencrypted HTTP)"},
	}
	inTLS, err := m.promptChoice("Select Web Panel TLS Mode", tlsChoices, defTLS)
	if err != nil {
		return true
	}
	tlsMode, err := panel.NormalizeTLSMode(inTLS)
	if err != nil {
		m.errMsg(err.Error())
		return false
	}

	certPath := snap.TLSCertPath
	keyPath := snap.TLSKeyPath
	switch tlsMode {
	case panel.TLSModeCustom:
		cIn, cerr := m.promptLine("Path to TLS certificate PEM", certPath)
		if cerr != nil {
			return true
		}
		kIn, cerr := m.promptLine("Path to TLS private key PEM", keyPath)
		if cerr != nil {
			return true
		}
		certDst, keyDst, cpErr := copyCustomTLSFilesToDataDir(m.opts.DataDir, cIn, kIn)
		if cpErr != nil {
			m.errMsg(cpErr.Error())
			return false
		}
		certPath, keyPath = certDst, keyDst
	case panel.TLSModeAuto:
		host, _, _ := net.SplitHostPort(listenAddr)
		var extra []string
		if host != "" {
			extra = append(extra, host)
		}
		cp, kp, _, cErr := panel.EnsureSelfSignedCert(m.opts.DataDir, extra)
		if cErr != nil {
			m.errMsg(cErr.Error())
			return false
		}
		certPath, keyPath = cp, kp
	}

	defUser := snap.Username
	if defUser == "" {
		defUser = "admin"
	}
	username, err := m.promptLine("Admin Username", defUser)
	if err != nil {
		return true
	}
	username = strings.TrimSpace(username)
	if username == "" {
		username = defUser
	}

	passPrompt := "Admin Password (min 6 chars, or 'random')"
	if snap.PasswordHash != "" {
		passPrompt = "Admin Password (leave blank to keep existing, or enter new / 'random')"
	}
	inPass, err := m.promptLine(passPrompt, "")
	if err != nil {
		return true
	}
	passHash := snap.PasswordHash
	generatedPass := ""
	if strings.EqualFold(strings.TrimSpace(inPass), "random") {
		buf := make([]byte, 12)
		_, _ = rand.Read(buf)
		generatedPass = base64.RawURLEncoding.EncodeToString(buf)
		passHash, err = panel.HashPassword(generatedPass)
	} else if inPass != "" {
		passHash, err = panel.HashPassword(inPass)
	} else if passHash == "" && !isLoopbackHostOnly(listenAddr) {
		buf := make([]byte, 12)
		_, _ = rand.Read(buf)
		generatedPass = base64.RawURLEncoding.EncodeToString(buf)
		passHash, err = panel.HashPassword(generatedPass)
	}
	if err != nil {
		m.errMsg(err.Error())
		return false
	}

	defCtrl := true
	if snap.ControlsEnabled != nil {
		defCtrl = *snap.ControlsEnabled
	}
	enableCtrl, cerr := m.promptConfirm("Enable interactive controls in web panel?", defCtrl)
	if cerr != nil {
		return true
	}

	updated, uErr := cs.Update(func(cfg *panel.PanelConfigFile) error {
		cfg.ListenAddr = listenAddr
		cfg.BasePath = basePath
		cfg.TLSMode = tlsMode
		cfg.TLSCertPath = certPath
		cfg.TLSKeyPath = keyPath
		cfg.Username = username
		if passHash != "" {
			cfg.PasswordHash = passHash
		}
		v := enableCtrl
		cfg.ControlsEnabled = &v
		return nil
	})
	if uErr != nil {
		m.errMsg(uErr.Error())
		return false
	}
	syncDataDirOwner(m.opts.DataDir)

	if existingEnv, pErr := ParseEnvFile(m.opts.PanelEnvFile); pErr == nil {
		val := "false"
		if enableCtrl {
			val = "true"
		}
		existingEnv["RAAH_DARO_PANEL_CONTROLS"] = val
		_, _ = SaveEnvFile(m.opts.PanelEnvFile, "Raah-Daro Web Monitoring & Management Panel Environment (0640 root:raah-daro)", "raah-daro", 0640, existingEnv, orderedPanelEnvKeys)
	}

	hostHint := detectPublicHintIP()
	if hostHint == "" {
		hostHint = "<SERVER_IP>"
	}
	bHost, bPort, _ := net.SplitHostPort(updated.ListenAddr)
	if bHost == "" || bHost == "0.0.0.0" || bHost == "::" {
		bHost = hostHint
	}
	scheme := "http"
	if updated.TLSMode != panel.TLSModeOff {
		scheme = "https"
	}
	m.println()
	m.ok("Web Panel configured cleanly in " + cs.FilePath() + ":")
	m.printf("    URL:      %s://%s%s\n", scheme, net.JoinHostPort(bHost, bPort), updated.BasePath)
	m.printf("    Username: %s\n", updated.Username)
	if generatedPass != "" {
		m.printf("    Password: %s  (save safely — shown once)\n", generatedPass)
	}
	if !isLoopbackHostOnly(updated.ListenAddr) && bPort != "" {
		m.printf("    Firewall: ufw allow %s/tcp   (manual hint)\n", bPort)
	}
	return m.restartOrOfferPanelService()
}

func isLoopbackHostOnly(listenAddr string) bool {
	h, _, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return panel.IsLoopbackHost(listenAddr)
	}
	return panel.IsLoopbackHost(h)
}

func (m *Menu) actionEditPanelNetworkAndTLS() bool {
	m.renderActionBanner("Panel Listen, Base Path & TLS", "network binding & certificate mode")
	cs, err := panel.OpenConfigStore(m.opts.DataDir)
	if err != nil {
		m.errMsg(err.Error())
		return false
	}
	snap := cs.Snapshot()
	curListen := snap.ListenAddr
	if curListen == "" {
		curListen = panel.DefaultListenAddr
	}
	inListen, err := m.promptLine("Listen IP:Port (or 'random')", curListen)
	if err != nil {
		return true
	}
	listenAddr, err := normalizeMenuListenInput(inListen, curListen)
	if err != nil {
		m.errMsg(err.Error())
		return false
	}

	curPath := snap.BasePath
	if curPath == "" {
		curPath = "/"
	}
	inPath, err := m.promptLine("Secret Base Path (e.g. /rd-panel/ or 'random')", curPath)
	if err != nil {
		return true
	}
	var basePath string
	if strings.EqualFold(strings.TrimSpace(inPath), "random") {
		basePath, err = panel.GenerateRandomBasePath()
	} else {
		basePath, err = panel.NormalizeBasePath(inPath)
	}
	if err != nil {
		m.errMsg(err.Error())
		return false
	}

	curTLS := string(snap.TLSMode)
	if curTLS == "" {
		curTLS = string(panel.TLSModeAuto)
	}
	tlsChoices := []MenuChoice{
		{Key: "auto", Label: "auto — Auto-generate self-signed ECDSA certificate (Default)", IsDefault: true},
		{Key: "custom", Label: "custom — Use custom domain certificate and private key"},
		{Key: "off", Label: "off — Disabled (Plain unencrypted HTTP)"},
	}
	inTLS, err := m.promptChoice("Select Web Panel TLS Mode", tlsChoices, curTLS)
	if err != nil {
		return true
	}
	tlsMode, err := panel.NormalizeTLSMode(inTLS)
	if err != nil {
		m.errMsg(err.Error())
		return false
	}

	certPath := snap.TLSCertPath
	keyPath := snap.TLSKeyPath
	switch tlsMode {
	case panel.TLSModeCustom:
		cIn, cerr := m.promptLine("Path to TLS certificate PEM", certPath)
		if cerr != nil {
			return true
		}
		kIn, cerr := m.promptLine("Path to TLS private key PEM", keyPath)
		if cerr != nil {
			return true
		}
		certDst, keyDst, cpErr := copyCustomTLSFilesToDataDir(m.opts.DataDir, cIn, kIn)
		if cpErr != nil {
			m.errMsg(cpErr.Error())
			return false
		}
		certPath, keyPath = certDst, keyDst
	case panel.TLSModeAuto:
		host, _, _ := net.SplitHostPort(listenAddr)
		var extra []string
		if host != "" {
			extra = append(extra, host)
		}
		cp, kp, _, cErr := panel.EnsureSelfSignedCert(m.opts.DataDir, extra)
		if cErr != nil {
			m.errMsg(cErr.Error())
			return false
		}
		certPath, keyPath = cp, kp
	}

	if _, uErr := cs.Update(func(cfg *panel.PanelConfigFile) error {
		cfg.ListenAddr = listenAddr
		cfg.BasePath = basePath
		cfg.TLSMode = tlsMode
		cfg.TLSCertPath = certPath
		cfg.TLSKeyPath = keyPath
		return nil
	}); uErr != nil {
		m.errMsg(uErr.Error())
		return false
	}
	syncDataDirOwner(m.opts.DataDir)
	m.ok(fmt.Sprintf("Saved network & TLS settings (listen=%s, path=%s, tls=%s).", listenAddr, basePath, tlsMode))
	return m.restartOrOfferPanelService()
}

func (m *Menu) actionSetPanelCredentials() bool {
	m.renderActionBanner("Panel Admin Credentials", "username & Argon2id/scrypt password")
	cs, err := panel.OpenConfigStore(m.opts.DataDir)
	if err != nil {
		m.errMsg(err.Error())
		return false
	}
	snap := cs.Snapshot()
	defUser := snap.Username
	if defUser == "" {
		defUser = "admin"
	}
	user, err := m.promptLine("New Admin Username", defUser)
	if err != nil {
		return true
	}
	user = strings.TrimSpace(user)
	if user == "" {
		m.info("Cancelled.")
		return false
	}
	pass, err := m.promptLine("New Password (min 6 chars)", "")
	if err != nil {
		return true
	}
	hash, err := panel.HashPassword(pass)
	if err != nil {
		m.errMsg(err.Error())
		return false
	}
	sessSec, _ := panel.GenerateRandomSessionSecret()
	if _, uErr := cs.Update(func(cfg *panel.PanelConfigFile) error {
		cfg.Username = user
		cfg.PasswordHash = hash
		if sessSec != "" {
			cfg.SessionSecretB64 = sessSec
		}
		return nil
	}); uErr != nil {
		m.errMsg(uErr.Error())
		return false
	}
	syncDataDirOwner(m.opts.DataDir)
	m.ok("Updated panel credentials for user " + user + ".")
	return m.restartOrOfferPanelService()
}

func (m *Menu) actionManagePanelTOTP() bool {
	m.renderActionBanner("Manage 2FA TOTP", "view QR provisioning or disable 2FA")
	cs, err := panel.OpenConfigStore(m.opts.DataDir)
	if err != nil {
		m.errMsg(err.Error())
		return false
	}
	snap := cs.Snapshot()
	if snap.TOTPSecret == "" {
		m.info("TOTP 2FA is not active in panel-config.json yet (use option [3] to configure).")
		return false
	}
	account := snap.Username
	if account == "" {
		account = "panel"
	}
	if uri, uErr := panel.ProvisioningURI("Raah-Daro", account, snap.TOTPSecret); uErr == nil {
		m.printf("  Active TOTP URI: %s\n", m.t().muted(uri))
		if qrStr, qErr := panel.RenderQRTerminalUTF8(uri, !m.opts.NoColor && m.opts.PauseOnAction); qErr == nil {
			m.println()
			m.printf("%s", qrStr)
		}
	}
	clearNow, cerr := m.promptConfirm("Disable & clear TOTP 2FA and recovery codes?", false)
	if cerr != nil {
		return true
	}
	if !clearNow {
		return false
	}
	if _, uErr := cs.Update(func(cfg *panel.PanelConfigFile) error {
		cfg.TOTPSecret = ""
		cfg.RecoveryCodeHashes = nil
		return nil
	}); uErr != nil {
		m.errMsg(uErr.Error())
		return false
	}
	if existingEnv, pErr := ParseEnvFile(m.opts.PanelEnvFile); pErr == nil {
		delete(existingEnv, "RAAH_DARO_PANEL_TOTP_SECRET")
		_, _ = SaveEnvFile(m.opts.PanelEnvFile, "Raah-Daro Web Monitoring & Management Panel Environment (0640 root:raah-daro)", "raah-daro", 0640, existingEnv, orderedPanelEnvKeys)
	}
	syncDataDirOwner(m.opts.DataDir)
	m.ok("Cleared TOTP 2FA from panel config.")
	return m.restartOrOfferPanelService()
}

func (m *Menu) actionManagePanelPasskeys() bool {
	th := m.t()
	m.renderActionBanner("Manage WebAuthn Passkeys", "registered hardware / platform passkeys")
	cs, err := panel.OpenConfigStore(m.opts.DataDir)
	if err != nil {
		m.errMsg(err.Error())
		return false
	}
	snap := cs.Snapshot()
	if len(snap.Passkeys) == 0 {
		m.info("No WebAuthn Passkeys registered yet (add passkeys inside Web Panel -> Settings over HTTPS).")
		return false
	}
	var rows [][]string
	for i, pk := range snap.Passkeys {
		last := "-"
		if !pk.LastUsedAt.IsZero() {
			last = pk.LastUsedAt.Format("2006-01-02 15:04")
		}
		rows = append(rows, []string{
			th.accent(fmt.Sprintf("[%d]", i+1)),
			orDash(pk.Label),
			pk.RPID,
			fmt.Sprintf("%d", pk.Alg),
			fmt.Sprintf("%d", pk.SignCount),
			th.muted(last),
		})
	}
	m.renderTable([]string{"#", "Label", "RP ID", "Alg", "Signs", "Last Used"}, []int{3, 16, 20, 5, 6, 16}, rows)
	m.println()
	in, err := m.promptLine("Enter index to remove, 'clear' to remove all, or blank to keep", "")
	if err != nil {
		return true
	}
	in = strings.TrimSpace(in)
	if in == "" {
		return false
	}
	if strings.EqualFold(in, "clear") || strings.EqualFold(in, "all") {
		ok, cerr := m.promptConfirm("Remove ALL registered passkeys?", false)
		if cerr != nil {
			return true
		}
		if !ok {
			return false
		}
		_, _ = cs.Update(func(cfg *panel.PanelConfigFile) error {
			cfg.Passkeys = nil
			return nil
		})
		syncDataDirOwner(m.opts.DataDir)
		m.ok("Cleared all passkeys.")
		return m.restartOrOfferPanelService()
	}
	idx, pErr := strconv.Atoi(in)
	if pErr != nil || idx < 1 || idx > len(snap.Passkeys) {
		m.errMsg("Invalid passkey selection.")
		return false
	}
	targetID := snap.Passkeys[idx-1].ID
	_, _ = cs.Update(func(cfg *panel.PanelConfigFile) error {
		next := make([]panel.PanelPasskey, 0, len(cfg.Passkeys))
		for _, pk := range cfg.Passkeys {
			if pk.ID != targetID {
				next = append(next, pk)
			}
		}
		cfg.Passkeys = next
		return nil
	})
	syncDataDirOwner(m.opts.DataDir)
	m.ok("Removed passkey.")
	return m.restartOrOfferPanelService()
}

func (m *Menu) actionPanelServiceControl() bool {
	return m.controlOptionalSidecarService(m.opts.PanelServiceName)
}

func (m *Menu) controlOptionalSidecarService(unit string) bool {
	svcChoices := []MenuChoice{
		{Key: "restart", Label: "restart — Restart service", IsDefault: true},
		{Key: "start", Label: "start — Start service"},
		{Key: "stop", Label: "stop — Stop service"},
		{Key: "enable", Label: "enable — Enable systemd auto-start on boot"},
		{Key: "disable", Label: "disable — Disable systemd auto-start"},
	}
	act, err := m.promptChoice(fmt.Sprintf("Select Service Action for %s", unit), svcChoices, "restart")
	if err != nil {
		return true
	}
	act = strings.ToLower(strings.TrimSpace(act))
	switch act {
	case "enable":
		m.actionControlService("enable", unit)
		m.actionControlService("start", unit)
	case "disable":
		m.actionControlService("stop", unit)
		m.actionControlService("disable", unit)
	default:
		m.actionControlService(act, unit)
	}
	return false
}

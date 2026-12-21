package main

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"flag"
	"fmt"
	"math/big"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"raah-daro/internal/api"
	"raah-daro/internal/bot"
	"raah-daro/internal/logs"
	"raah-daro/internal/menu"
	"raah-daro/internal/panel"
)

func parseBoolEnv(key string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func runPanel(args []string) {
	if len(args) > 0 {
		switch args[0] {
		case "init":
			runPanelInit(args[1:])
			return
		case "reset-auth":
			runPanelResetAuth(args[1:])
			return
		case "totp-init":
			runPanelTOTPInit(args[1:])
			return
		case "rotate-secrets":
			runPanelRotateSecrets(args[1:])
			return
		case "help":
			fmt.Println("Usage: raah-daro panel [subcommand] [flags]")
			fmt.Println()
			fmt.Println("Subcommands:")
			fmt.Println("  (default)       Run standalone HTTP/HTTPS Persian RTL web panel")
			fmt.Println("  init            Configure external HTTPS access, secret path, password & optional TOTP")
			fmt.Println("  reset-auth      Recover or reset username/password, TOTP, passkeys, or active sessions")
			fmt.Println("  rotate-secrets  Rotate panel HMAC session signing key without erasing password/TOTP/passkeys")
			fmt.Println("  totp-init       Generate RFC 6238 TOTP secret, optional QR, and recovery codes")
			return
		}
	}

	fs := flag.NewFlagSet("panel", flag.ExitOnError)
	dataDir := fs.String("dir", resolveMenuDefaultDataDir(), "Directory where daemon Unix socket and panel-config.json reside")
	sockPath := fs.String("socket", "", "Custom path to daemon Unix domain socket (default: <dir>/raah-daro.sock)")
	listenAddr := fs.String("listen", panel.DefaultListenAddr, "HTTP/HTTPS listen address for Persian RTL web panel")
	basePath := fs.String("base-path", "", "Optional secret URL path prefix (e.g. /rd-panel/)")
	tlsMode := fs.String("tls-mode", "", "TLS mode: auto, custom, or off (default follows panel-config.json or off on loopback)")
	tlsCert := fs.String("tls-cert", "", "Path to custom TLS certificate PEM (with --tls-mode=custom)")
	tlsKey := fs.String("tls-key", "", "Path to custom TLS private key PEM (with --tls-mode=custom)")
	authToken := fs.String("token", "", "Optional Bearer token protecting /api and /metrics (or RAAH_DARO_PANEL_TOKEN env var)")
	totpSecret := fs.String("totp-secret", "", "Optional Base32 RFC 6238 TOTP 2FA secret protecting /api and /metrics (or RAAH_DARO_PANEL_TOTP_SECRET)")
	enableControls := fs.Bool("enable-controls", false, "Enable authenticated interactive management controls (or set RAAH_DARO_PANEL_CONTROLS=true)")
	allowRemote := fs.Bool("allow-remote", false, "Explicitly permit binding non-loopback address without authentication")

	_ = fs.Parse(args)

	var setListen, setBasePath, setTLSMode, setControls bool
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "listen":
			setListen = true
		case "base-path":
			setBasePath = true
		case "tls-mode":
			setTLSMode = true
		case "enable-controls":
			setControls = true
		}
	})
	controlsEnabled := parseBoolEnv("RAAH_DARO_PANEL_CONTROLS")
	if setControls {
		controlsEnabled = *enableControls
	}

	sock := strings.TrimSpace(*sockPath)
	if sock == "" {
		sock = api.SocketPath(*dataDir)
	}
	tok := strings.TrimSpace(*authToken)
	if tok == "" {
		tok = strings.TrimSpace(os.Getenv("RAAH_DARO_PANEL_TOKEN"))
	}
	totp := strings.TrimSpace(*totpSecret)
	if totp == "" {
		totp = strings.TrimSpace(os.Getenv("RAAH_DARO_PANEL_TOTP_SECRET"))
	}
	if totp != "" {
		if _, err := panel.DecodeTOTPSecret(totp); err != nil {
			fmt.Fprintf(os.Stderr, "Error: invalid --totp-secret: %v\n", err)
			os.Exit(2)
		}
	}

	effBasePath := strings.TrimSpace(*basePath)
	if effBasePath == "" && !setBasePath {
		effBasePath = strings.TrimSpace(os.Getenv("RAAH_DARO_PANEL_BASE_PATH"))
	}
	rawTLS := strings.TrimSpace(*tlsMode)
	if rawTLS == "" && !setTLSMode {
		rawTLS = strings.TrimSpace(os.Getenv("RAAH_DARO_PANEL_TLS_MODE"))
	}
	var effTLSMode panel.TLSMode
	if rawTLS != "" {
		parsedTLS, err := panel.NormalizeTLSMode(rawTLS)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(2)
		}
		effTLSMode = parsedTLS
	}
	effCert := strings.TrimSpace(*tlsCert)
	if effCert == "" {
		effCert = strings.TrimSpace(os.Getenv("RAAH_DARO_PANEL_TLS_CERT"))
	}
	effKey := strings.TrimSpace(*tlsKey)
	if effKey == "" {
		effKey = strings.TrimSpace(os.Getenv("RAAH_DARO_PANEL_TLS_KEY"))
	}

	apiCli := api.NewClient(sock)
	pCfg := panel.Config{
		ClientVersion:      Version,
		ListenAddr:         strings.TrimSpace(*listenAddr),
		BasePath:           effBasePath,
		TLSMode:            effTLSMode,
		TLSCertPath:        effCert,
		TLSKeyPath:         effKey,
		DataDir:            *dataDir,
		AllowLocalXrayScan: true,
		Backend:            apiCli,
		ControlBackend:     apiCli,
		EnableControls:     controlsEnabled,
		AuthToken:          tok,
		TOTPSecret:         totp,
		AllowRemoteNoAuth:  *allowRemote,
		ExplicitListenAddr: setListen,
		ExplicitBasePath:   setBasePath,
		ExplicitTLSMode:    setTLSMode,
		ExplicitControls:   setControls,
	}
	srv, err := panel.NewServer(pCfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(2)
	}
	if err := srv.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	scheme := "http"
	if srv.EffectiveTLSMode() != panel.TLSModeOff {
		scheme = "https"
	}
	panelURL := fmt.Sprintf("%s://%s%s", scheme, srv.Addr().String(), srv.EffectiveBasePath())
	ctrlActive := false
	if cs, err := panel.OpenConfigStore(*dataDir); err == nil {
		snap := cs.Snapshot()
		if snap.ControlsEnabled != nil {
			ctrlActive = *snap.ControlsEnabled
		} else {
			ctrlActive = controlsEnabled
		}
		if setControls {
			ctrlActive = controlsEnabled
		}
	} else {
		ctrlActive = controlsEnabled
	}

	if ctrlActive {
		fmt.Println("=== Raah-Daro Web Monitoring & Management Panel ===")
		fmt.Printf("  URL:          %s\n", panelURL)
		fmt.Printf("  TLS Mode:     %s\n", srv.EffectiveTLSMode())
		fmt.Printf("  Base Path:    %s\n", srv.EffectiveBasePath())
		fmt.Printf("  Daemon Sock:  %s (interactive proxy)\n", sock)
		fmt.Printf("  Controls:     true (POST management enabled)\n")
		fmt.Println("Panel running (GET/HEAD monitoring + POST controls). Press Ctrl+C to stop...")
	} else {
		fmt.Println("=== Raah-Daro Read-Only Web Panel ===")
		fmt.Printf("  URL:          %s\n", panelURL)
		fmt.Printf("  TLS Mode:     %s\n", srv.EffectiveTLSMode())
		fmt.Printf("  Base Path:    %s\n", srv.EffectiveBasePath())
		fmt.Printf("  Daemon Sock:  %s (read-only proxy)\n", sock)
		fmt.Printf("  Controls:     false\n")
		fmt.Println("Panel running (GET/HEAD only). Press Ctrl+C to stop...")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()

	fmt.Println("\nShutting down web panel...")
	shCtx, shCancel := context.WithTimeout(context.Background(), 3*time.Second)
	_ = srv.Shutdown(shCtx)
	shCancel()
	fmt.Println("Web panel stopped.")
}

func generatePanelPassword(length int) (string, error) {
	const alphabet = "23456789abcdefghijkmnopqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ!@#$%&*"
	if length < 12 {
		length = 16
	}
	buf := make([]byte, length)
	max := big.NewInt(int64(len(alphabet)))
	for i := range buf {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		buf[i] = alphabet[n.Int64()]
	}
	return string(buf), nil
}

func isLoopbackListenAddr(listenAddr string) bool {
	host, _, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return panel.IsLoopbackHost(listenAddr)
	}
	return panel.IsLoopbackHost(host)
}

func runPanelInit(args []string) {
	fs := flag.NewFlagSet("panel init", flag.ExitOnError)
	dataDir := fs.String("dir", resolveMenuDefaultDataDir(), "Directory where panel-config.json (0600) is stored")
	listenAddr := fs.String("listen", "", "Listen address (e.g. 0.0.0.0:24567 or 127.0.0.1:8088)")
	randomPort := fs.Bool("random-port", false, "Select a random free TCP port (15000-59999)")
	basePath := fs.String("base-path", "", "Secret panel URL path prefix (e.g. /rd-panel/)")
	randomPath := fs.Bool("random-path", false, "Generate a random 3x-ui-style secret URL base path (/rd-xxxxxxxx/)")
	tlsMode := fs.String("tls-mode", "auto", "TLS mode: auto (self-signed), custom, or off")
	tlsCert := fs.String("tls-cert", "", "Path to custom TLS certificate PEM (--tls-mode=custom)")
	tlsKey := fs.String("tls-key", "", "Path to custom TLS private key PEM (--tls-mode=custom)")
	username := fs.String("username", "admin", "Panel admin login username")
	password := fs.String("password", "", "Panel admin login password (min 6 chars; use --random-password to generate)")
	randomPassword := fs.Bool("random-password", false, "Generate a strong random login password automatically")
	enableControls := fs.Bool("enable-controls", false, "Enable interactive management controls in web panel")
	withTOTP := fs.Bool("totp", false, "Generate RFC 6238 TOTP 2FA secret and 8 recovery codes")
	showQR := fs.Bool("qr", false, "Display UTF-8 terminal QR code when --totp is enabled")
	asJSON := fs.Bool("json", false, "Output configuration summary in JSON format")

	_ = fs.Parse(args)

	var setListen, setBasePath, setTLSMode, setUser, setControls bool
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "listen":
			setListen = true
		case "base-path":
			setBasePath = true
		case "tls-mode":
			setTLSMode = true
		case "username":
			setUser = true
		case "enable-controls":
			setControls = true
		}
	})

	cs, err := panel.OpenConfigStore(*dataDir)
	if err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}
	snap := cs.Snapshot()

	targetListen := snap.ListenAddr
	if *randomPort {
		port, pErr := panel.PickFreeRandomPort()
		if pErr != nil {
			exitWithError(*asJSON, 1, pErr.Error())
		}
		host := "0.0.0.0"
		rawListen := strings.TrimSpace(*listenAddr)
		if rawListen != "" {
			if h, _, serr := net.SplitHostPort(rawListen); serr == nil {
				if strings.TrimSpace(h) != "" {
					host = h
				}
			} else {
				host = strings.Trim(rawListen, "[]")
			}
		} else if snap.ListenAddr != "" {
			if h, _, serr := net.SplitHostPort(snap.ListenAddr); serr == nil && strings.TrimSpace(h) != "" {
				host = h
			}
		}
		targetListen = net.JoinHostPort(host, strconv.Itoa(port))
	} else if setListen && strings.TrimSpace(*listenAddr) != "" {
		raw := strings.TrimSpace(*listenAddr)
		host, portStr, serr := net.SplitHostPort(raw)
		if serr != nil {
			exitWithError(*asJSON, 2, fmt.Sprintf("invalid --listen address %q: %v", raw, serr))
		}
		if host == "" {
			host = "0.0.0.0"
		}
		if portStr == "0" {
			port, pErr := panel.PickFreeRandomPort()
			if pErr != nil {
				exitWithError(*asJSON, 1, pErr.Error())
			}
			portStr = strconv.Itoa(port)
		}
		targetListen = net.JoinHostPort(host, portStr)
	}
	if targetListen == "" {
		targetListen = panel.DefaultListenAddr
	}

	targetBasePath := snap.BasePath
	if *randomPath {
		gen, gErr := panel.GenerateRandomBasePath()
		if gErr != nil {
			exitWithError(*asJSON, 1, gErr.Error())
		}
		targetBasePath = gen
	} else if setBasePath {
		norm, nErr := panel.NormalizeBasePath(*basePath)
		if nErr != nil {
			exitWithError(*asJSON, 2, nErr.Error())
		}
		targetBasePath = norm
	} else if targetBasePath == "" {
		if !isLoopbackListenAddr(targetListen) {
			gen, gErr := panel.GenerateRandomBasePath()
			if gErr != nil {
				exitWithError(*asJSON, 1, gErr.Error())
			}
			targetBasePath = gen
		} else {
			targetBasePath = "/"
		}
	}

	targetTLS := snap.TLSMode
	if setTLSMode || targetTLS == "" {
		m, tErr := panel.NormalizeTLSMode(*tlsMode)
		if tErr != nil {
			exitWithError(*asJSON, 2, tErr.Error())
		}
		targetTLS = m
	}

	targetCert := snap.TLSCertPath
	targetKey := snap.TLSKeyPath
	switch targetTLS {
	case panel.TLSModeCustom:
		if strings.TrimSpace(*tlsCert) != "" {
			targetCert = strings.TrimSpace(*tlsCert)
		}
		if strings.TrimSpace(*tlsKey) != "" {
			targetKey = strings.TrimSpace(*tlsKey)
		}
		if targetCert == "" || targetKey == "" {
			exitWithError(*asJSON, 2, "--tls-mode=custom requires --tls-cert and --tls-key")
		}
		if _, kErr := tls.LoadX509KeyPair(targetCert, targetKey); kErr != nil {
			exitWithError(*asJSON, 2, fmt.Sprintf("invalid custom TLS cert/key: %v", kErr))
		}
	case panel.TLSModeAuto:
		host, _, _ := net.SplitHostPort(targetListen)
		var extraHosts []string
		if host != "" {
			extraHosts = append(extraHosts, host)
		}
		cp, kp, _, cErr := panel.EnsureSelfSignedCert(*dataDir, extraHosts)
		if cErr != nil {
			exitWithError(*asJSON, 1, cErr.Error())
		}
		targetCert = cp
		targetKey = kp
	case panel.TLSModeOff:
		// Keep previous custom paths untouched or blank; listener binds plain HTTP
	}

	targetUser := snap.Username
	if setUser || targetUser == "" {
		targetUser = strings.TrimSpace(*username)
	}
	if targetUser == "" {
		targetUser = "admin"
	}

	generatedPassword := ""
	targetPassHash := snap.PasswordHash
	plainPass := *password
	if *randomPassword {
		gp, pErr := generatePanelPassword(16)
		if pErr != nil {
			exitWithError(*asJSON, 1, pErr.Error())
		}
		plainPass = gp
		generatedPassword = gp
	} else if plainPass == "" && targetPassHash == "" && !isLoopbackListenAddr(targetListen) {
		gp, pErr := generatePanelPassword(16)
		if pErr != nil {
			exitWithError(*asJSON, 1, pErr.Error())
		}
		plainPass = gp
		generatedPassword = gp
	}
	if plainPass != "" {
		hashed, hErr := panel.HashPassword(plainPass)
		if hErr != nil {
			exitWithError(*asJSON, 2, hErr.Error())
		}
		targetPassHash = hashed
	}

	var totpSec, totpURI string
	var recoveryPlain []string
	var recoveryHashes []string
	if *withTOTP {
		sec, gErr := panel.GenerateTOTPSecret()
		if gErr != nil {
			exitWithError(*asJSON, 1, gErr.Error())
		}
		uri, uErr := panel.ProvisioningURI("Raah-Daro", targetUser, sec)
		if uErr != nil {
			exitWithError(*asJSON, 1, uErr.Error())
		}
		pl, hs, rErr := panel.GenerateRecoveryCodes(8)
		if rErr != nil {
			exitWithError(*asJSON, 1, rErr.Error())
		}
		totpSec = sec
		totpURI = uri
		recoveryPlain = pl
		recoveryHashes = hs
	}

	updated, uErr := cs.Update(func(cfg *panel.PanelConfigFile) error {
		cfg.ListenAddr = targetListen
		cfg.BasePath = targetBasePath
		cfg.TLSMode = targetTLS
		cfg.TLSCertPath = targetCert
		cfg.TLSKeyPath = targetKey
		cfg.Username = targetUser
		if targetPassHash != "" {
			cfg.PasswordHash = targetPassHash
		}
		if setControls {
			v := *enableControls
			cfg.ControlsEnabled = &v
		} else if cfg.ControlsEnabled == nil {
			v := false
			cfg.ControlsEnabled = &v
		}
		if totpSec != "" {
			cfg.TOTPSecret = totpSec
			cfg.RecoveryCodeHashes = recoveryHashes
		}
		return nil
	})
	if uErr != nil {
		exitWithError(*asJSON, 1, uErr.Error())
	}
	menu.SyncDataDirOwner(*dataDir)

	scheme := "http"
	if updated.TLSMode != panel.TLSModeOff {
		scheme = "https"
	}
	host, portStr, _ := net.SplitHostPort(updated.ListenAddr)
	displayHost := host
	if displayHost == "" || displayHost == "0.0.0.0" || displayHost == "::" {
		displayHost = "<SERVER_IP>"
	}
	panelURL := fmt.Sprintf("%s://%s%s", scheme, net.JoinHostPort(displayHost, portStr), updated.BasePath)
	ctrlFlag := updated.ControlsEnabled != nil && *updated.ControlsEnabled

	if *asJSON {
		out := map[string]any{
			"status":           "initialized",
			"config_path":      cs.FilePath(),
			"listen_addr":      updated.ListenAddr,
			"base_path":        updated.BasePath,
			"tls_mode":         updated.TLSMode,
			"tls_cert_path":    updated.TLSCertPath,
			"tls_key_path":     updated.TLSKeyPath,
			"username":         updated.Username,
			"controls_enabled": ctrlFlag,
			"totp_enabled":     updated.TOTPSecret != "",
			"url_template":     panelURL,
		}
		if generatedPassword != "" {
			out["generated_password"] = generatedPassword
		}
		if totpSec != "" {
			out["totp_secret"] = totpSec
			out["totp_uri"] = totpURI
			out["recovery_codes"] = recoveryPlain
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(out)
		return
	}

	fmt.Println("Raah-Daro Web Panel Configuration Initialized:")
	fmt.Printf("  Config File:   %s (0600)\n", cs.FilePath())
	fmt.Printf("  Listen Addr:   %s\n", updated.ListenAddr)
	fmt.Printf("  Base Path:     %s\n", updated.BasePath)
	fmt.Printf("  TLS Mode:      %s\n", updated.TLSMode)
	fmt.Printf("  Panel URL:     %s\n", panelURL)
	fmt.Printf("  Controls:      %v\n", ctrlFlag)
	fmt.Printf("  Username:      %s\n", updated.Username)
	if generatedPassword != "" {
		fmt.Printf("  Password:      %s  (save safely — shown once)\n", generatedPassword)
	} else if updated.PasswordHash != "" {
		fmt.Println("  Password:      configured (PBKDF2-HMAC-SHA256)")
	}
	if totpSec != "" {
		fmt.Printf("  TOTP Secret:   %s\n", totpSec)
		fmt.Printf("  otpauth URI:   %s\n", totpURI)
		fmt.Printf("  Recovery:      %s\n", strings.Join(recoveryPlain, "  "))
		if *showQR {
			if qrStr, qErr := panel.RenderQRTerminalUTF8(totpURI, isCharDevice(os.Stdout)); qErr == nil {
				fmt.Println()
				fmt.Print(qrStr)
			}
		}
	}
	if !isLoopbackListenAddr(updated.ListenAddr) && portStr != "" {
		fmt.Printf("\nFirewall hint (manual, read-only): ufw allow %s/tcp\n", portStr)
	}
}

func runPanelResetAuth(args []string) {
	fs := flag.NewFlagSet("panel reset-auth", flag.ExitOnError)
	dataDir := fs.String("dir", resolveMenuDefaultDataDir(), "Directory containing panel-config.json")
	username := fs.String("username", "", "Set new admin login username")
	password := fs.String("password", "", "Set new admin login password (min 6 chars)")
	clearTOTP := fs.Bool("clear-totp", false, "Disable TOTP 2FA and remove recovery codes")
	clearPasskeys := fs.Bool("clear-passkeys", false, "Remove all registered WebAuthn passkeys")
	resetSessions := fs.Bool("reset-sessions", true, "Rotate session signing key to log out active browsers")
	asJSON := fs.Bool("json", false, "Output recovery status in JSON format")

	_ = fs.Parse(args)

	if strings.TrimSpace(*username) == "" && *password == "" && !*clearTOTP && !*clearPasskeys && !*resetSessions {
		exitWithError(*asJSON, 2, "at least one action is required (--username, --password, --clear-totp, --clear-passkeys, or --reset-sessions)")
	}

	cs, err := panel.OpenConfigStore(*dataDir)
	if err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}

	var newHash string
	if *password != "" {
		h, hErr := panel.HashPassword(*password)
		if hErr != nil {
			exitWithError(*asJSON, 2, hErr.Error())
		}
		newHash = h
	}
	var newSessionSecret string
	if *resetSessions {
		sec, sErr := panel.GenerateRandomSessionSecret()
		if sErr != nil {
			exitWithError(*asJSON, 1, sErr.Error())
		}
		newSessionSecret = sec
	}

	updated, uErr := cs.Update(func(cfg *panel.PanelConfigFile) error {
		if strings.TrimSpace(*username) != "" {
			cfg.Username = strings.TrimSpace(*username)
		}
		if newHash != "" {
			cfg.PasswordHash = newHash
		}
		if *clearTOTP {
			cfg.TOTPSecret = ""
			cfg.RecoveryCodeHashes = nil
		}
		if *clearPasskeys {
			cfg.Passkeys = nil
		}
		if newSessionSecret != "" {
			cfg.SessionSecretB64 = newSessionSecret
		}
		return nil
	})
	if uErr != nil {
		exitWithError(*asJSON, 1, uErr.Error())
	}
	menu.SyncDataDirOwner(*dataDir)

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{
			"status":           "updated",
			"config_path":      cs.FilePath(),
			"username":         updated.Username,
			"password_set":     updated.PasswordHash != "",
			"totp_enabled":     updated.TOTPSecret != "",
			"passkeys_count":   len(updated.Passkeys),
			"sessions_rotated": newSessionSecret != "",
		})
		return
	}

	fmt.Println("Panel Authentication Updated Cleanly:")
	fmt.Printf("  Config File:      %s\n", cs.FilePath())
	fmt.Printf("  Username:         %s\n", updated.Username)
	fmt.Printf("  Password Set:     %v\n", updated.PasswordHash != "")
	fmt.Printf("  TOTP Enabled:     %v\n", updated.TOTPSecret != "")
	fmt.Printf("  Passkeys Count:   %d\n", len(updated.Passkeys))
	fmt.Printf("  Sessions Rotated: %v\n", newSessionSecret != "")
	fmt.Println("  Note: restart raah-daro-panel service if already running to apply changes.")
}

func runPanelRotateSecrets(args []string) {
	fs := flag.NewFlagSet("panel rotate-secrets", flag.ExitOnError)
	dataDir := fs.String("dir", resolveMenuDefaultDataDir(), "Directory containing panel-config.json")
	asJSON := fs.Bool("json", false, "Output secret rotation summary in JSON format")

	_ = fs.Parse(args)

	cs, err := panel.OpenConfigStore(*dataDir)
	if err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}

	newSecret, err := panel.GenerateRandomSessionSecret()
	if err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}

	updated, uErr := cs.Update(func(cfg *panel.PanelConfigFile) error {
		cfg.SessionSecretB64 = newSecret
		return nil
	})
	if uErr != nil {
		exitWithError(*asJSON, 1, uErr.Error())
	}
	menu.SyncDataDirOwner(*dataDir)

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{
			"status":             "rotated",
			"config_path":        cs.FilePath(),
			"sessions_rotated":   true,
			"password_preserved": updated.PasswordHash != "",
			"totp_preserved":     updated.TOTPSecret != "",
			"passkeys_preserved": len(updated.Passkeys),
			"updated_at":         updated.UpdatedAt,
		})
		return
	}

	fmt.Println("Panel Session Signing Secret Rotated Cleanly:")
	fmt.Printf("  Config File:        %s (0600, .bak saved)\n", cs.FilePath())
	fmt.Println("  HMAC Session Key:   rotated (all active browser sessions invalidated)")
	fmt.Printf("  Password Preserved: %v\n", updated.PasswordHash != "")
	fmt.Printf("  TOTP Preserved:     %v\n", updated.TOTPSecret != "")
	fmt.Printf("  Passkeys Preserved: %d\n", len(updated.Passkeys))
	fmt.Println("  Note: restart raah-daro-panel service if running to apply the new key.")
}

func runBot(args []string) {
	if len(args) < 1 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Println("Usage: raah-daro bot <subcommand> [flags]")
		fmt.Println()
		fmt.Println("Subcommands:")
		fmt.Println("  init      Create 0600 bot.yaml configuration (intended for Kharej server)")
		fmt.Println("  enable    Enable Telegram bot module in existing 0600 bot.yaml")
		fmt.Println("  disable   Disable Telegram bot module in bot.yaml without erasing keys")
		fmt.Println("  run       Start independent read-only Telegram alert & command bot process")
		fmt.Println("  status    Inspect redacted bot.yaml settings and persistent queue depth")
		fmt.Println("  test      Verify Telegram Bot API credentials, local socket, and optionally send test ping")
		if len(args) < 1 {
			os.Exit(2)
		}
		return
	}

	switch args[0] {
	case "init":
		runBotInit(args[1:])
	case "enable":
		runBotSetEnabled(args[1:], true)
	case "disable":
		runBotSetEnabled(args[1:], false)
	case "run":
		runBotRun(args[1:])
	case "status":
		runBotStatus(args[1:])
	case "test":
		runBotTest(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "Error: unknown bot subcommand %q (expected init|enable|disable|run|status|test)\n", args[0])
		os.Exit(2)
	}
}

func runBotSetEnabled(args []string, enable bool) {
	subName := "bot disable"
	source := "cli-disable"
	if enable {
		subName = "bot enable"
		source = "cli-enable"
	}
	fs := flag.NewFlagSet(subName, flag.ExitOnError)
	dataDir := fs.String("dir", defaultDataDir(), "Node directory containing bot.yaml")
	cfgPathFlag := fs.String("config", "", "Custom path to bot.yaml (default: <dir>/bot.yaml)")
	asJSON := fs.Bool("json", false, "Output updated status in JSON format")

	_ = fs.Parse(args)

	cfg, path, changed, err := bot.UpdateEnabled(*dataDir, *cfgPathFlag, source, enable)
	if err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}

	red := cfg.Redacted()
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{
			"config_path": path,
			"enabled":     red.Enabled,
			"changed":     changed,
			"config":      red,
		})
		return
	}

	if enable {
		if changed {
			fmt.Printf("Telegram bot module enabled cleanly in %s (keys preserved).\n", path)
		} else {
			fmt.Printf("Telegram bot module is already enabled in %s.\n", path)
		}
		fmt.Println("  Hint: start/enable service via 'systemctl enable --now raah-daro-bot'")
	} else {
		if changed {
			fmt.Printf("Telegram bot module disabled cleanly in %s (tokens & allowed chats preserved).\n", path)
		} else {
			fmt.Printf("Telegram bot module is already disabled in %s.\n", path)
		}
		fmt.Println("  Hint: stop/disable service via 'systemctl disable --now raah-daro-bot'")
	}
}

func runBotInit(args []string) {
	fs := flag.NewFlagSet("bot init", flag.ExitOnError)
	dataDir := fs.String("dir", defaultDataDir(), "Directory where bot.yaml (0600) will be stored")
	cfgPathFlag := fs.String("config", "", "Custom path to bot.yaml (default: <dir>/bot.yaml)")
	tokenFlag := fs.String("token", "", "Telegram Bot API token (or set RAAH_DARO_BOT_TOKEN env var)")
	chatIDsRaw := fs.String("chat-ids", "", "Comma-separated list of authorized owner Telegram chat IDs [Required]")
	sockFlag := fs.String("socket", "", "Optional path to daemon Unix domain socket (default: <dir>/raah-daro.sock)")
	apiBaseURL := fs.String("api-base-url", bot.DefaultAPIBaseURL, "Telegram Bot API base URL")
	pollInterval := fs.Duration("poll-interval", 3*time.Second, "Daemon polling interval for alert evaluation")
	longPoll := fs.Duration("long-poll-timeout", 20*time.Second, "Telegram getUpdates long-poll timeout")
	cooldown := fs.Duration("cooldown", 30*time.Second, "Minimum cooldown between duplicate warning alerts")
	queueMax := fs.Int("queue-max", 200, "Maximum persistent queued alerts during Telegram outages")
	force := fs.Bool("force", false, "Overwrite existing bot.yaml (creating .bak backup first)")
	asJSON := fs.Bool("json", false, "Output redacted config metadata in JSON format")

	_ = fs.Parse(args)

	targetPath, err := bot.ResolveConfigPath(*dataDir, *cfgPathFlag)
	if err != nil {
		exitWithError(*asJSON, 2, err.Error())
	}
	if _, statErr := os.Stat(targetPath); statErr == nil && !*force {
		exitWithError(*asJSON, 1, fmt.Sprintf("bot config already exists at %s (use --force to overwrite)", targetPath))
	}

	tok := strings.TrimSpace(*tokenFlag)
	if tok == "" {
		tok = strings.TrimSpace(os.Getenv(bot.EnvBotToken))
	}
	if tok == "" {
		exitWithError(*asJSON, 2, "Telegram bot token required via --token or RAAH_DARO_BOT_TOKEN")
	}

	var chatIDs []int64
	for _, part := range strings.Split(*chatIDsRaw, ",") {
		p := strings.TrimSpace(part)
		if p == "" {
			continue
		}
		cid, perr := strconv.ParseInt(p, 10, 64)
		if perr != nil || cid == 0 {
			exitWithError(*asJSON, 2, fmt.Sprintf("invalid Telegram chat ID %q", p))
		}
		chatIDs = append(chatIDs, cid)
	}
	if len(chatIDs) == 0 {
		exitWithError(*asJSON, 2, "at least one authorized Telegram chat ID is required via --chat-ids")
	}

	cfg := bot.DefaultConfig()
	cfg.SocketPath = strings.TrimSpace(*sockFlag)
	cfg.BotToken = tok
	cfg.AllowedChatIDs = chatIDs
	cfg.APIBaseURL = strings.TrimSpace(*apiBaseURL)
	cfg.PollInterval = *pollInterval
	cfg.LongPollTimeout = *longPoll
	cfg.AlertCooldown = *cooldown
	cfg.QueueMaxItems = *queueMax
	cfg.Source = "cli-init"

	if err := cfg.ValidateRuntime(); err != nil {
		exitWithError(*asJSON, 2, err.Error())
	}
	if err := bot.SaveConfig(targetPath, cfg); err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}

	red := cfg.Redacted()
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{
			"status":      "initialized",
			"config_path": targetPath,
			"config":      red,
		})
		return
	}

	fmt.Println("Telegram bot configuration saved cleanly (0600).")
	fmt.Printf("  Config File:   %s\n", targetPath)
	fmt.Printf("  Allowed Chats: %v\n", red.AllowedChatIDs)
	fmt.Printf("  API Base URL:  %s\n", red.APIBaseURL)
	fmt.Printf("  Poll / Cool:   %v / %v (queue max=%d)\n", red.PollInterval, red.AlertCooldown, red.QueueMaxItems)
}

func runBotRun(args []string) {
	fs := flag.NewFlagSet("bot run", flag.ExitOnError)
	dataDir := fs.String("dir", defaultDataDir(), "Node directory containing bot.yaml and daemon socket")
	cfgPathFlag := fs.String("config", "", "Custom path to bot.yaml (default: <dir>/bot.yaml)")
	sockFlag := fs.String("socket", "", "Override path to daemon Unix domain socket")
	quiet := fs.Bool("quiet", false, "Suppress mirroring logs to stdout (still logged cleanly to disk)")

	_ = fs.Parse(args)
	var setDir bool
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "dir" {
			setDir = true
		}
	})

	cfg, loadedPath, err := bot.LoadConfig(*dataDir, *cfgPathFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
	if !cfg.Enabled {
		fmt.Printf("Telegram bot is disabled in %s (enabled=false). Exiting cleanly.\n", loadedPath)
		return
	}
	if err := cfg.ValidateRuntime(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: invalid bot configuration in %s: %v\n", loadedPath, err)
		os.Exit(2)
	}

	baseDir := *dataDir
	if *cfgPathFlag != "" && !setDir {
		baseDir = filepath.Dir(loadedPath)
	}
	sock := strings.TrimSpace(*sockFlag)
	if sock == "" {
		sock = strings.TrimSpace(cfg.SocketPath)
	}
	if sock == "" {
		sock = api.SocketPath(baseDir)
	}

	var mirror *os.File
	if !*quiet {
		mirror = os.Stdout
	}
	logCfg := logs.Config{
		Dir:          filepath.Join(baseDir, "logs"),
		FileName:     "raah-daro-bot.log",
		DedupeWindow: 5 * time.Second,
	}
	if mirror != nil {
		logCfg.MirrorWriter = mirror
	}
	logger, err := logs.NewLogger(logCfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to initialize bot logger: %v\n", err)
		os.Exit(1)
	}
	defer logger.Close()

	queue, err := bot.LoadAlertQueue(bot.QueuePath(baseDir), cfg.QueueMaxItems)
	if err != nil {
		logger.Errorf("bot", "failed to load persistent alert queue: %v", err)
		fmt.Fprintf(os.Stderr, "Error: failed to load persistent alert queue: %v\n", err)
		os.Exit(1)
	}

	tgClient, err := bot.NewHTTPTelegramClient(cfg.APIBaseURL, cfg.BotToken, cfg.RequestTimeout, cfg.LongPollTimeout)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	getMeCtx, getMeCancel := context.WithTimeout(context.Background(), cfg.RequestTimeout)
	me, meErr := tgClient.GetMe(getMeCtx)
	getMeCancel()
	if meErr != nil {
		logger.Warnf("bot", "initial telegram getMe failed (continuing with alert queueing enabled): %v", meErr)
	} else {
		logger.Infof("bot", "authenticated with Telegram as @%s (id=%d)", me.Username, me.ID)
	}

	cfg.ActionPeer = strings.TrimSpace(os.Getenv("RAAH_DARO_BOT_ACTION_PEER"))
	backend := api.NewClient(sock)
	svc, err := bot.NewService(cfg, backend, tgClient, queue, logger)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	fmt.Println("=== Raah-Daro Independent Telegram Alert Bot ===")
	fmt.Printf("  Config:        %s (0600)\n", loadedPath)
	fmt.Printf("  Daemon Sock:   %s (read-only)\n", sock)
	fmt.Printf("  Queue File:    %s (pending=%d max=%d)\n", bot.QueuePath(baseDir), queue.Len(), cfg.QueueMaxItems)
	fmt.Printf("  Allowed Chats: %v\n", cfg.AllowedChatIDs)
	fmt.Printf("  Poll / Cool:   %v / %v\n", cfg.PollInterval, cfg.AlertCooldown)
	fmt.Println("Bot running independently from tunnel Data Plane. Press Ctrl+C to stop...")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := svc.Run(ctx); err != nil {
		logger.Errorf("bot", "bot exited with error: %v", err)
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("Telegram bot stopped cleanly.")
}

func runBotStatus(args []string) {
	fs := flag.NewFlagSet("bot status", flag.ExitOnError)
	dataDir := fs.String("dir", defaultDataDir(), "Node directory containing bot.yaml")
	cfgPathFlag := fs.String("config", "", "Custom path to bot.yaml (default: <dir>/bot.yaml)")
	asJSON := fs.Bool("json", false, "Output redacted bot config and queue state in JSON")

	_ = fs.Parse(args)
	var setDir bool
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "dir" {
			setDir = true
		}
	})

	cfg, loadedPath, err := bot.LoadConfig(*dataDir, *cfgPathFlag)
	if err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}

	baseDir := *dataDir
	if *cfgPathFlag != "" && !setDir {
		baseDir = filepath.Dir(loadedPath)
	}
	queuePath := bot.QueuePath(baseDir)
	q, qErr := bot.LoadAlertQueue(queuePath, cfg.QueueMaxItems)
	pending := 0
	if qErr == nil && q != nil {
		pending = q.Len()
	}

	red := cfg.Redacted()
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{
			"config_path":   loadedPath,
			"queue_path":    queuePath,
			"queued_alerts": pending,
			"config":        red,
		})
		return
	}

	fmt.Println("Raah-Daro Telegram Bot Status (Redacted):")
	fmt.Printf("  Config File:   %s\n", loadedPath)
	fmt.Printf("  Enabled:       %v\n", red.Enabled)
	fmt.Printf("  Token:         %s\n", red.BotToken)
	fmt.Printf("  Allowed Chats: %v\n", red.AllowedChatIDs)
	fmt.Printf("  Queue File:    %s (pending=%d / max=%d)\n", queuePath, pending, red.QueueMaxItems)
}

func runBotTest(args []string) {
	fs := flag.NewFlagSet("bot test", flag.ExitOnError)
	dataDir := fs.String("dir", defaultDataDir(), "Node directory containing bot.yaml and daemon socket")
	cfgPathFlag := fs.String("config", "", "Custom path to bot.yaml (default: <dir>/bot.yaml)")
	sockFlag := fs.String("socket", "", "Override path to daemon Unix domain socket")
	sendPing := fs.Bool("send", false, "Send a test status message to all configured allowed_chat_ids")
	asJSON := fs.Bool("json", false, "Output test diagnostics in JSON format")

	_ = fs.Parse(args)
	var setDir bool
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "dir" {
			setDir = true
		}
	})

	cfg, loadedPath, err := bot.LoadConfig(*dataDir, *cfgPathFlag)
	if err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}
	if err := cfg.ValidateRuntime(); err != nil {
		exitWithError(*asJSON, 2, fmt.Sprintf("invalid bot configuration in %s: %v", loadedPath, err))
	}

	baseDir := *dataDir
	if *cfgPathFlag != "" && !setDir {
		baseDir = filepath.Dir(loadedPath)
	}
	sock := strings.TrimSpace(*sockFlag)
	if sock == "" {
		sock = strings.TrimSpace(cfg.SocketPath)
	}
	if sock == "" {
		sock = api.SocketPath(baseDir)
	}

	tgClient, err := bot.NewHTTPTelegramClient(cfg.APIBaseURL, cfg.BotToken, cfg.RequestTimeout, cfg.LongPollTimeout)
	if err != nil {
		exitWithError(*asJSON, 1, logs.Redact(err.Error()))
	}

	ctx, cancel := context.WithTimeout(context.Background(), cfg.RequestTimeout*2)
	defer cancel()

	me, meErr := tgClient.GetMe(ctx)
	if meErr != nil {
		safeErr := logs.Redact(strings.ReplaceAll(meErr.Error(), cfg.BotToken, "[REDACTED:BOT_TOKEN]"))
		exitWithError(*asJSON, 1, fmt.Sprintf("Telegram getMe failed: %s", safeErr))
	}

	st, stErr := api.NewClient(sock).GetStatus(ctx)
	daemonReachable := stErr == nil && st != nil

	sentChats := make([]int64, 0)
	if *sendPing {
		nodeLabel := baseDir
		peerInfo := "daemon offline"
		if daemonReachable {
			nodeLabel = fmt.Sprintf("%s (%s)", st.NodeID, st.Role)
			peerInfo = fmt.Sprintf("peer_reachable=%v active_paths=%d/%d best=%s",
				st.PeerReachable, st.ActivePathsCount, st.MaxWarmPaths, st.BestPathID)
		}
		testMsg := fmt.Sprintf("✅ Raah-Daro Bot Test OK\nBot: @%s\nNode: %s\nStatus: %s\nTime: %s",
			me.Username, nodeLabel, peerInfo, time.Now().UTC().Format("2006-01-02 15:04:05 UTC"))
		for _, cid := range cfg.AllowedChatIDs {
			if err := tgClient.SendMessage(ctx, cid, testMsg); err != nil {
				safeErr := logs.Redact(strings.ReplaceAll(err.Error(), cfg.BotToken, "[REDACTED:BOT_TOKEN]"))
				exitWithError(*asJSON, 1, fmt.Sprintf("Telegram sendMessage failed for chat_id=%d: %s", cid, safeErr))
			}
			sentChats = append(sentChats, cid)
		}
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{
			"telegram_ok":      true,
			"bot_id":           me.ID,
			"bot_username":     me.Username,
			"daemon_reachable": daemonReachable,
			"socket_path":      sock,
			"sent_chat_ids":    sentChats,
		})
		return
	}

	fmt.Println("Raah-Daro Telegram Bot Test:")
	fmt.Printf("  Telegram API:  OK (@%s, id=%d)\n", me.Username, me.ID)
	if daemonReachable {
		fmt.Printf("  Daemon Socket: OK (%s, node=%s, paths=%d/%d, peer_reachable=%v)\n",
			sock, st.NodeID, st.ActivePathsCount, st.MaxWarmPaths, st.PeerReachable)
	} else {
		fmt.Printf("  Daemon Socket: NOT RUNNING (%s: %v)\n", sock, stErr)
	}
	if *sendPing {
		fmt.Printf("  Test Message:  Sent cleanly to chat IDs %v\n", sentChats)
	}
}

func runPanelTOTPInit(args []string) {
	fs := flag.NewFlagSet("panel totp-init", flag.ExitOnError)
	issuer := fs.String("issuer", "Raah-Daro", "Authenticator issuer label")
	account := fs.String("account", "panel", "Authenticator account label")
	secretIn := fs.String("secret", "", "Optional Base32 TOTP secret (auto-generated randomly if omitted)")
	outFile := fs.String("out", "", "Optional 0600 file path to write the Base32 secret cleanly")
	dataDir := fs.String("dir", "", "Optional panel data directory to save into panel-config.json (with --save)")
	saveCfg := fs.Bool("save", false, "Save TOTP secret & 8 single-use recovery codes into <dir>/panel-config.json")
	showQR := fs.Bool("qr", false, "Print compact UTF-8 QR code directly in terminal")
	asJSON := fs.Bool("json", false, "Output TOTP provisioning metadata in JSON format")

	_ = fs.Parse(args)

	sec := strings.TrimSpace(*secretIn)
	if sec == "" {
		gen, err := panel.GenerateTOTPSecret()
		if err != nil {
			exitWithError(*asJSON, 1, err.Error())
		}
		sec = gen
	}
	uri, err := panel.ProvisioningURI(*issuer, *account, sec)
	if err != nil {
		exitWithError(*asJSON, 2, err.Error())
	}

	if strings.TrimSpace(*outFile) != "" {
		dest := strings.TrimSpace(*outFile)
		if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
			exitWithError(*asJSON, 1, fmt.Sprintf("failed to create directory for %s: %v", dest, err))
		}
		if err := os.WriteFile(dest, []byte(sec+"\n"), 0600); err != nil {
			exitWithError(*asJSON, 1, fmt.Sprintf("failed to write 0600 TOTP secret file %s: %v", dest, err))
		}
		_ = os.Chmod(dest, 0600)
	}

	var recoveryPlain []string
	var savedConfigPath string
	if *saveCfg {
		dir := strings.TrimSpace(*dataDir)
		if dir == "" {
			dir = resolveMenuDefaultDataDir()
		}
		cs, oErr := panel.OpenConfigStore(dir)
		if oErr != nil {
			exitWithError(*asJSON, 1, oErr.Error())
		}
		pl, hs, rErr := panel.GenerateRecoveryCodes(8)
		if rErr != nil {
			exitWithError(*asJSON, 1, rErr.Error())
		}
		if _, uErr := cs.Update(func(cfg *panel.PanelConfigFile) error {
			cfg.TOTPSecret = sec
			cfg.RecoveryCodeHashes = hs
			return nil
		}); uErr != nil {
			exitWithError(*asJSON, 1, uErr.Error())
		}
		menu.SyncDataDirOwner(dir)
		recoveryPlain = pl
		savedConfigPath = cs.FilePath()
	}

	if *asJSON {
		out := map[string]any{
			"secret":         sec,
			"otpauth_uri":    uri,
			"issuer":         *issuer,
			"account":        *account,
			"period_seconds": int(panel.DefaultTOTPPeriod.Seconds()),
			"digits":         panel.DefaultTOTPDigits,
			"algorithm":      "SHA1",
			"secret_file":    strings.TrimSpace(*outFile),
			"env_var":        "RAAH_DARO_PANEL_TOTP_SECRET",
			"request_header": panel.HeaderTOTP,
		}
		if savedConfigPath != "" {
			out["config_path"] = savedConfigPath
			out["recovery_codes"] = recoveryPlain
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(out)
		return
	}

	fmt.Println("Panel 2FA (RFC 6238 TOTP) Initialized:")
	fmt.Printf("  Issuer / Account: %s / %s\n", *issuer, *account)
	fmt.Printf("  Base32 Secret:    %s\n", sec)
	fmt.Printf("  otpauth URI:      %s\n", uri)
	if strings.TrimSpace(*outFile) != "" {
		fmt.Printf("  Saved File:       %s (0600)\n", strings.TrimSpace(*outFile))
	}
	if savedConfigPath != "" {
		fmt.Printf("  Saved Config:     %s (0600)\n", savedConfigPath)
		fmt.Printf("  Recovery Codes:   %s\n", strings.Join(recoveryPlain, "  "))
	}
	if *showQR {
		if qrStr, qErr := panel.RenderQRTerminalUTF8(uri, isCharDevice(os.Stdout)); qErr == nil {
			fmt.Println()
			fmt.Print(qrStr)
		}
	}
	fmt.Println()
	fmt.Println("Enable cleanly without shell history leakage:")
	fmt.Println("  export RAAH_DARO_PANEL_TOTP_SECRET=\"...\"")
	fmt.Println("  raah-daro panel --dir /var/lib/raah-daro --token \"$RAAH_DARO_PANEL_TOKEN\"")
}

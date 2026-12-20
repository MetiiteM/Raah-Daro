package menu

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"raah-daro/internal/api"
	"raah-daro/internal/bot"
	"raah-daro/internal/core"
	"raah-daro/internal/forwarder"
	"raah-daro/internal/logs"
	"raah-daro/internal/peer"
	"raah-daro/internal/policy"
	"raah-daro/internal/store"
	"raah-daro/internal/transport"
)

type fakeServiceRunner struct {
	mu      sync.Mutex
	avail   bool
	states  map[string]string
	actions []string
	journal map[string]string
}

func newFakeServiceRunner() *fakeServiceRunner {
	return &fakeServiceRunner{
		avail: true,
		states: map[string]string{
			DefaultDaemonService: "inactive",
			DefaultPanelService:  "inactive",
			DefaultBotService:    "inactive",
		},
		journal: map[string]string{
			DefaultDaemonService: "systemd journal sample line",
		},
	}
}

func (f *fakeServiceRunner) Available() bool { return f.avail }

func (f *fakeServiceRunner) IsActive(unit string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s, ok := f.states[unit]; ok {
		return s
	}
	return "inactive"
}

func (f *fakeServiceRunner) IsEnabled(unit string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.states[unit] == "active" {
		return "enabled"
	}
	return "disabled"
}

func (f *fakeServiceRunner) Control(action, unit string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.actions = append(f.actions, action+":"+unit)
	switch action {
	case "start", "restart", "enable":
		f.states[unit] = "active"
	case "stop", "disable":
		f.states[unit] = "inactive"
	}
	return nil
}

func (f *fakeServiceRunner) JournalTail(unit string, _ int) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.journal[unit], nil
}

func TestEnvFileParseSaveAndBackup(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, "daemon.env")

	// Initial save produces no .bak
	bak1, err := SaveEnvFile(envPath, "Header Comment", "", 0640, map[string]string{
		"RAAH_DARO_ARGS": "--listen 0.0.0.0:19443 --max-warm-paths 4",
		"EXTRA_KEY":      "alpha",
	}, []string{"RAAH_DARO_ARGS"})
	if err != nil {
		t.Fatalf("SaveEnvFile initial: %v", err)
	}
	if bak1 != "" {
		t.Fatalf("expected no backup on initial save, got %q", bak1)
	}

	parsed, err := ParseEnvFile(envPath)
	if err != nil {
		t.Fatalf("ParseEnvFile: %v", err)
	}
	if parsed["RAAH_DARO_ARGS"] != "--listen 0.0.0.0:19443 --max-warm-paths 4" || parsed["EXTRA_KEY"] != "alpha" {
		t.Fatalf("unexpected parsed env: %+v", parsed)
	}

	if runtime.GOOS != "windows" {
		info, sErr := os.Stat(envPath)
		if sErr != nil {
			t.Fatalf("stat envPath: %v", sErr)
		}
		if info.Mode().Perm() != 0640 {
			t.Fatalf("expected 0640 on env file, got %o", info.Mode().Perm())
		}
	}

	// Second identical save creates no .bak
	bakSame, err := SaveEnvFile(envPath, "Header Comment", "", 0640, parsed, []string{"RAAH_DARO_ARGS"})
	if err != nil || bakSame != "" {
		t.Fatalf("expected no .bak on identical content write, got bak=%q err=%v", bakSame, err)
	}

	// Mutating save creates .bak containing old content
	parsed["RAAH_DARO_ARGS"] = "--listen 0.0.0.0:29443"
	bak2, err := SaveEnvFile(envPath, "Header Comment", "", 0640, parsed, []string{"RAAH_DARO_ARGS"})
	if err != nil {
		t.Fatalf("SaveEnvFile update: %v", err)
	}
	if bak2 != envPath+".bak" {
		t.Fatalf("expected %s, got %q", envPath+".bak", bak2)
	}
	oldParsed, err := ParseEnvFile(bak2)
	if err != nil || oldParsed["RAAH_DARO_ARGS"] != "--listen 0.0.0.0:19443 --max-warm-paths 4" {
		t.Fatalf("expected old args in .bak, got %+v err=%v", oldParsed, err)
	}
}

func TestDaemonArgsRoundTripAndPreservation(t *testing.T) {
	raw := `--listen 0.0.0.0:19443 --listen-wss=0.0.0.0:19444/rd-ws --listen-quic=0.0.0.0:19445 --connect 198.51.100.10:19443,wss://198.51.100.10:19444/rd-ws,quic://198.51.100.10:19445 --stealth decoy --tls-fingerprint chrome --wss-decoy-title "Edge Gateway" --sni cdn.example.com --tls-fragment 24-64 --tls-fragment-delay 500us-2ms --perf-profile low-latency --pool-size 4 --max-warm-paths 6 --heartbeat 3s --unknown-flag foo`
	parsed := ParseDaemonArgs(raw)

	if parsed.Listen != "0.0.0.0:19443" {
		t.Fatalf("unexpected Listen: %q", parsed.Listen)
	}
	if parsed.ListenWSS != "0.0.0.0:19444/rd-ws" {
		t.Fatalf("unexpected ListenWSS: %q", parsed.ListenWSS)
	}
	if parsed.ListenQUIC != "0.0.0.0:19445" {
		t.Fatalf("unexpected ListenQUIC: %q", parsed.ListenQUIC)
	}
	if len(parsed.Connect) != 3 || parsed.Connect[1] != "wss://198.51.100.10:19444/rd-ws" || parsed.Connect[2] != "quic://198.51.100.10:19445" {
		t.Fatalf("unexpected Connect: %+v", parsed.Connect)
	}
	if parsed.Stealth != "decoy" || parsed.TLSFingerprint != "chrome" || parsed.WSSDecoyTitle != "Edge Gateway" || parsed.PerfProfile != "low-latency" || parsed.PoolSize != 4 || parsed.MaxWarmPaths != 6 {
		t.Fatalf("unexpected parsed stealth/perf/warm fields: %+v", parsed)
	}
	if len(parsed.ExtraArgs) != 4 {
		t.Fatalf("expected preserved unknown extra args (--heartbeat 3s --unknown-flag foo), got %+v", parsed.ExtraArgs)
	}

	formatted := FormatDaemonArgs(parsed)
	reParsed := ParseDaemonArgs(formatted)
	if reParsed.Listen != parsed.Listen || reParsed.ListenWSS != parsed.ListenWSS || reParsed.ListenQUIC != parsed.ListenQUIC || reParsed.TLSFingerprint != parsed.TLSFingerprint || reParsed.PerfProfile != parsed.PerfProfile || reParsed.PoolSize != parsed.PoolSize || reParsed.WSSDecoyTitle != parsed.WSSDecoyTitle || reParsed.MaxWarmPaths != parsed.MaxWarmPaths {
		t.Fatalf("round-trip mismatch: %+v vs %+v", parsed, reParsed)
	}
}

func TestBuildFirewallHintsReadOnly(t *testing.T) {
	d := DaemonArgs{
		Listen:     "0.0.0.0:19443",
		ListenWSS:  "0.0.0.0:19444/rd-ws",
		ListenQUIC: "0.0.0.0:19445",
	}
	rules := []*forwarder.MappingRule{
		{ID: "loopback-socks", Protocol: "tcp", ListenAddr: "127.0.0.1:10811", TargetAddr: "127.0.0.1:10811", Enabled: true},
		{ID: "pub-vless", Protocol: "tcp", ListenAddr: "0.0.0.0:443", TargetAddr: "127.0.0.1:443", Enabled: true},
		{ID: "pub-wg", Protocol: "udp", ListenAddr: "[::]:51820", TargetAddr: "127.0.0.1:51820", Enabled: true},
		{ID: "disabled-rule", Protocol: "tcp", ListenAddr: "0.0.0.0:9999", TargetAddr: "127.0.0.1:9999", Enabled: false},
	}

	hints := BuildFirewallHints(d, rules)
	if len(hints) != 5 {
		t.Fatalf("expected 5 firewall hints (excluding loopback and disabled), got %+v", hints)
	}
	joined := ""
	for _, h := range hints {
		joined += h.Proto + "/" + h.Port + ";"
	}
	if strings.Contains(joined, "10811") || strings.Contains(joined, "9999") {
		t.Fatalf("loopback/disabled ports leaked into firewall hints: %s", joined)
	}
	if !strings.Contains(joined, "tcp/19443") || !strings.Contains(joined, "tcp/19444") || !strings.Contains(joined, "udp/19445") || !strings.Contains(joined, "tcp/443") || !strings.Contains(joined, "udp/51820") {
		t.Fatalf("missing expected ports in hints: %s", joined)
	}
}

func TestMenuInteractiveWorkflowsOfflineAndLive(t *testing.T) {
	// Keep temp path short for Unix socket limit (<108 bytes).
	baseDir, err := os.MkdirTemp("", "rdm-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	defer os.RemoveAll(baseDir)

	dataDir := filepath.Join(baseDir, "data")
	envFile := filepath.Join(baseDir, "daemon.env")
	panelEnvFile := filepath.Join(baseDir, "panel.env")
	backupPath := filepath.Join(baseDir, "node.rdbak")
	xrayCfgPath := filepath.Join(baseDir, "xray.json")

	// Seed an Xray JSON config for menu option [5 -> 4/5].
	xrayJSON := `{
		"inbounds": [
			{"tag": "vless-in", "listen": "0.0.0.0", "port": 2443, "protocol": "vless", "settings": {}, "streamSettings": {"network": "ws"}}
		]
	}`
	if err := os.WriteFile(xrayCfgPath, []byte(xrayJSON), 0644); err != nil {
		t.Fatalf("write xray.json: %v", err)
	}

	fakeSvc := newFakeServiceRunner()

	// Part 1: Offline Menu workflows (Init identity, Configure daemon.env, Panel Token+TOTP, Bot Init, Backup Create/Inspect)
	scriptOffline := strings.Join([]string{
		"3", // Manage
		"6", // Advanced
		"6", // Identity & Pairing
		"1", // Init Identity
		"primary",
		"5", // List peers (empty)
		"0", // Back
		"8", // Service & Endpoints
		"2", // Wizard
		"advanced",
		"0.0.0.0:19443",
		"0.0.0.0:19444/rd-ws",
		"0.0.0.0:19445",
		"198.51.100.10:19443,quic://198.51.100.10:19445",
		"decoy",
		"EdgeGateway",
		"24-64",
		"500us-2ms",
		"cdn.example.com",
		"chrome",
		"high-throughput",
		"3",
		"6",
		"n", // Do not restart inactive service
		"1", // Show parsed env
		"3", // Start service
		"0", // Back
		"0", // Back from Advanced
		"3", // Web Panel
		"2", // Rotate token
		"super-test-panel-token",
		"y", // Restart panel service
		"3", // Init TOTP
		"y", // Save TOTP secret
		"5", // Toggle Interactive Management Controls -> enable
		"y",
		"n", // Do not restart again
		"1", // Show panel info
		"4", // Disable panel service
		"disable",
		"0", // Back
		"6", // Advanced
		"7", // Telegram Bot
		"2", // Init bot config
		"123456:FAKE_TELEGRAM_TOKEN_FOR_MENU_TEST",
		"987654321",
		"1", // Show redacted bot status
		"5", // Toggle Bot module disabled in bot.yaml (preserve token/chatIDs)
		"n", // Set enabled=false (preserving keys)
		"y", // Stop & disable raah-daro-bot service
		"5", // Toggle Bot module back enabled
		"y", // Set enabled=true
		"n", // Keep systemd inactive until explicit start below
		"4", // Bot service control -> enable
		"enable",
		"0", // Back
		"3", // Port mappings & integrate
		"2", // Add manual mapping
		"tcp",
		"0.0.0.0:443",
		"127.0.0.1:443",
		"v2",
		"n", // Do not restart now
		"4", // Discovery preview
		"xray-config",
		xrayCfgPath,
		"1", // List mappings
		"0", // Back
		"4", // Kernel, BBR & Ops submenu
		"4", // Show UFW / Port Firewall Hints
		"1", // Audit Kernel Networking (BBR / FQ / Buffers / PMTUD)
		"0", // Back from Ops
		"0", // Back from Advanced
		"5", // Backup & Restore
		"1", // Create encrypted backup
		backupPath,
		"StrongTestPass123!",
		"2", // Inspect backup
		backupPath,
		"StrongTestPass123!",
		"0", // Back
		"0", // Back from Manage
		"0", // Exit cleanly
	}, "\n") + "\n"

	var outOffline bytes.Buffer
	mOffline := New(Options{
		DataDir:       dataDir,
		EnvFile:       envFile,
		PanelEnvFile:  panelEnvFile,
		Version:       "test-v1",
		NoColor:       true,
		In:            strings.NewReader(scriptOffline),
		Out:           &outOffline,
		ServiceRunner: fakeSvc,
	})
	if err := mOffline.Run(context.Background()); err != nil {
		t.Fatalf("offline menu Run failed: %v\nOutput:\n%s", err, outOffline.String())
	}

	outStr := outOffline.String()
	for _, want := range []string{
		"Identity initialized cleanly:",
		"Saved " + envFile + " cleanly",
		"Listen QUIC: 0.0.0.0:19445",
		"fp=chrome",
		"high-throughput (pool_size=3 max_warm_paths=6)",
		"systemctl start raah-daro -> OK (state: active)",
		"Saved panel token into " + panelEnvFile,
		"Saved RAAH_DARO_PANEL_TOTP_SECRET",
		"Saved RAAH_DARO_PANEL_CONTROLS=true",
		"interactive=true",
		"ssh -N -L 8088:127.0.0.1:8088",
		"[REDACTED:BOT_TOKEN]",
		"enabled=false (tokens & allowed chats preserved)",
		"systemctl disable raah-daro-bot -> OK (state: inactive)",
		"enabled=true (tokens & allowed chats preserved)",
		"systemctl start raah-daro-bot -> OK (state: active)",
		"Mapping added:",
		"Port Mappings (1)",
		"vless-in",
		"Backup archive created (0600):",
		"Backup verified cleanly:",
		"ufw allow 19443/tcp",
		"ufw allow 19445/udp",
		"ufw allow 443/tcp",
		"net.ipv4.tcp_congestion_control = bbr",
		"Exiting Raah-Daro menu.",
	} {
		if !strings.Contains(outStr, want) {
			t.Fatalf("offline menu output missing %q.\nFull output:\n%s", want, outStr)
		}
	}

	// Verify persisted files on disk and fake systemd recorded modular enable/disable actions cleanly
	if _, err := os.Stat(backupPath); err != nil {
		t.Fatalf("expected backup archive at %s: %v", backupPath, err)
	}
	botCfg, _, err := bot.LoadConfig(dataDir, "")
	if err != nil || !botCfg.Enabled || botCfg.BotToken != "123456:FAKE_TELEGRAM_TOKEN_FOR_MENU_TEST" || len(botCfg.AllowedChatIDs) == 0 || botCfg.AllowedChatIDs[0] != 987654321 {
		t.Fatalf("unexpected bot config: %+v err=%v", botCfg, err)
	}
	if fakeSvc.IsActive(DefaultPanelService) != "inactive" || fakeSvc.IsActive(DefaultBotService) != "active" {
		t.Fatalf("unexpected sidecar states after disable/enable: panel=%s bot=%s",
			fakeSvc.IsActive(DefaultPanelService), fakeSvc.IsActive(DefaultBotService))
	}
	actionsJoined := strings.Join(fakeSvc.actions, ",")
	for _, expAct := range []string{"stop:" + DefaultPanelService, "disable:" + DefaultPanelService, "stop:" + DefaultBotService, "disable:" + DefaultBotService, "enable:" + DefaultBotService, "start:" + DefaultBotService} {
		if !strings.Contains(actionsJoined, expAct) {
			t.Fatalf("expected fake systemd action %q in %v", expAct, fakeSvc.actions)
		}
	}
	envMap, err := ParseEnvFile(envFile)
	if err != nil || !strings.Contains(envMap["RAAH_DARO_ARGS"], "--stealth decoy") ||
		!strings.Contains(envMap["RAAH_DARO_ARGS"], "--listen-quic 0.0.0.0:19445") ||
		!strings.Contains(envMap["RAAH_DARO_ARGS"], "--tls-fingerprint chrome") ||
		!strings.Contains(envMap["RAAH_DARO_ARGS"], "--perf-profile high-throughput") ||
		!strings.Contains(envMap["RAAH_DARO_ARGS"], "--pool-size 3") {
		t.Fatalf("unexpected saved daemon.env: %+v err=%v", envMap, err)
	}

	// Part 2: Live Daemon Socket Menu workflows (Status, Doctor, Policy/Pin/Drain/Transport via Unix socket)
	id, err := os.ReadFile(filepath.Join(dataDir, "node.json"))
	if err != nil || len(id) == 0 {
		t.Fatalf("expected initialized node.json: %v", err)
	}
	_ = id

	loadedID, err := store.LoadIdentity(dataDir)
	if err != nil {
		t.Fatalf("LoadIdentity: %v", err)
	}
	peerStore, _ := peer.NewStore(dataDir)
	mapStore, _ := forwarder.NewMapStore(dataDir)
	logger, _ := logs.NewLogger(logs.Config{Dir: filepath.Join(dataDir, "logs")})
	logger.Infof("menu-test", "daemon ready bot_token=999:VerySecretShouldRedact")
	_ = logger.Close()

	pm, _ := core.NewPathManager(loadedID, peerStore, core.DefaultManagerConfig())
	sockPath := api.SocketPath(dataDir)
	apiSrv, err := api.NewServer(api.ServerConfig{
		SocketPath:  sockPath,
		DataDir:     dataDir,
		LogFilePath: logs.LogFilePath(dataDir),
		Version:     "test-live",
		Identity:    loadedID,
		PeerStore:   peerStore,
		MapStore:    mapStore,
		PathManager: pm,
	})
	if err != nil {
		t.Fatalf("api.NewServer: %v", err)
	}
	if err := apiSrv.Start(); err != nil {
		t.Fatalf("api.Start: %v", err)
	}
	defer func() {
		sCtx, sCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer sCancel()
		_ = apiSrv.Shutdown(sCtx)
	}()

	scriptLive := strings.Join([]string{
		"3", // Manage
		"6", // Advanced
		"8", // Service & Endpoints -> Redacted logs
		"6",
		"0",
		"1", // Live Status, Paths & Diagnostics
		"1", // Status
		"3", // Doctor
		"4", // Events
		"0",
		"2", // Routing Policy, Failover & Carriers
		"1", // Show Policy & Transports
		"2", // Set Mode -> failover_only
		"failover_only",
		"3", // Pin Carrier -> tcp-tls (non-strict)
		"tcp-tls",
		"n",
		"4", // Unpin
		"5", // Drain path-test-1
		"path-test-1",
		"drain",
		"6", // Toggle wss-tls enable with real traffic + load balancing
		"wss-tls",
		"enable",
		"y",
		"y",
		"y",
		"6", // Toggle quic enable with real traffic + load balancing
		"quic",
		"enable",
		"y",
		"y",
		"y",
		"3", // Pin Carrier -> quic (non-strict)
		"quic",
		"n",
		"4", // Unpin back to quality
		"0", // Back from Routing Policy
		"0", // Back from Advanced
		"0", // Back from Manage
		"0", // Exit
	}, "\n") + "\n"

	var outLive bytes.Buffer
	mLive := New(Options{
		DataDir:       dataDir,
		SocketPath:    sockPath,
		EnvFile:       envFile,
		PanelEnvFile:  panelEnvFile,
		Version:       "test-live",
		NoColor:       true,
		In:            strings.NewReader(scriptLive),
		Out:           &outLive,
		ServiceRunner: fakeSvc,
	})
	if err := mLive.Run(context.Background()); err != nil {
		t.Fatalf("live menu Run failed: %v\nOutput:\n%s", err, outLive.String())
	}

	liveStr := outLive.String()
	for _, want := range []string{
		"Daemon:       RUNNING",
		"Doctor (",
		"[PASS] identity_integrity",
		"[PASS] daemon_runtime",
		"Updated routing mode to: failover_only",
		`Pinned (path="" carrier="tcp-tls" strict=false).`,
		"Routing unpinned (mode=quality).",
		"Drain=true applied on path-test-1",
		"Carrier wss-tls updated",
		"Carrier quic updated",
		`Pinned (path="" carrier="quic" strict=false).`,
	} {
		if !strings.Contains(liveStr, want) {
			t.Fatalf("live menu output missing %q.\nFull output:\n%s", want, liveStr)
		}
	}
	if strings.Contains(liveStr, "VerySecretShouldRedact") {
		t.Fatalf("secret leaked in menu daemon logs view!\n%s", liveStr)
	}

	// Confirm live policy state reflects drain & wss-tls enablement
	pol := pm.PolicyConfig()
	if !pol.IsDrained("path-test-1") || pol.Mode != policy.ModeQuality {
		t.Fatalf("unexpected live PolicyConfig after menu actions: %+v", pol)
	}
	foundWSS := false
	foundQUIC := false
	for _, tr := range pm.TransportEntries() {
		if tr.Spec.Name == transport.CarrierWSS && tr.Spec.Enabled && tr.Spec.EligibleFor.LoadBalancing {
			foundWSS = true
		}
		if tr.Spec.Name == transport.CarrierQUIC && tr.Spec.Enabled && tr.Spec.EligibleFor.LoadBalancing {
			foundQUIC = true
		}
	}
	if !foundWSS || !foundQUIC {
		t.Fatalf("expected wss-tls and quic updated on live PathManager via menu (wss=%v quic=%v)", foundWSS, foundQUIC)
	}

	// Part 3: Backup Restore + clean EOF exit check on fresh Menu
	restoreDir := filepath.Join(baseDir, "restored")
	scriptRestore := strings.Join([]string{
		"3",
		"5",
		"3",
		backupPath,
		"StrongTestPass123!",
		"y",
		"0",
		"0",
		"0",
	}, "\n") // intentionally no trailing choice -> tests clean EOF too if needed
	var outRestore bytes.Buffer
	mRestore := New(Options{
		DataDir:       restoreDir,
		NoColor:       true,
		In:            strings.NewReader(scriptRestore),
		Out:           &outRestore,
		ServiceRunner: newFakeServiceRunner(),
	})
	if err := mRestore.Run(context.Background()); err != nil {
		t.Fatalf("restore menu Run failed: %v\n%s", err, outRestore.String())
	}
	if !strings.Contains(outRestore.String(), "[Dry-Run OK]") || !strings.Contains(outRestore.String(), "Restored ") {
		t.Fatalf("unexpected restore output:\n%s", outRestore.String())
	}
	restoredID, err := store.LoadIdentity(restoreDir)
	if err != nil || restoredID.NodeID != loadedID.NodeID {
		t.Fatalf("expected restored identity %s, got %+v err=%v", loadedID.NodeID, restoredID, err)
	}
}

func TestMenuCleanEOFExit(t *testing.T) {
	var out bytes.Buffer
	m := New(Options{
		DataDir:       t.TempDir(),
		NoColor:       true,
		In:            strings.NewReader(""),
		Out:           &out,
		ServiceRunner: newFakeServiceRunner(),
	})
	if err := m.Run(context.Background()); err != nil {
		t.Fatalf("expected clean nil return on EOF, got %v", err)
	}
}

func TestMenuEmptyEnterDoesNotExitAndQuickPanelSetup(t *testing.T) {
	baseDir := t.TempDir()
	dataDir := filepath.Join(baseDir, "data")
	panelEnvFile := filepath.Join(baseDir, "panel.env")
	fakeSvc := newFakeServiceRunner()

	// Send two blank Enters at main menu (must NOT exit!), then enter [3] Manage -> [3] Web Panel -> Quick External HTTPS Setup [6].
	script := strings.Join([]string{
		"",
		"",
		"3",
		"3",
		"6",
		"0.0.0.0:29455",
		"/rd-secret77/",
		"auto",
		"netadmin",
		"Pass123456!",
		"y", // Enable interactive controls
		"y", // Enable and start raah-daro-panel service
		"1", // Show panel info (external URL hint)
		"0", // Back to Manage
		"0", // Back to main menu
		"0", // Exit explicitly
	}, "\n") + "\n"

	var out bytes.Buffer
	m := New(Options{
		DataDir:       dataDir,
		PanelEnvFile:  panelEnvFile,
		NoColor:       true,
		In:            strings.NewReader(script),
		Out:           &out,
		ServiceRunner: fakeSvc,
	})
	if err := m.Run(context.Background()); err != nil {
		t.Fatalf("Run failed: %v\nOutput:\n%s", err, out.String())
	}

	outStr := out.String()
	// Main Menu should appear 3 times before exit because empty Enter kept menu open twice.
	if strings.Count(outStr, "Main Menu:") < 3 {
		t.Fatalf("expected empty Enter at main menu to re-render Main Menu without exiting; got:\n%s", outStr)
	}
	if !strings.Contains(outStr, "https://") || !strings.Contains(outStr, ":29455/rd-secret77/") {
		t.Fatalf("expected external HTTPS URL output with secret path, got:\n%s", outStr)
	}
	if fakeSvc.IsActive(DefaultPanelService) != "active" {
		t.Fatalf("expected panel service started after Quick Setup, got %s", fakeSvc.IsActive(DefaultPanelService))
	}
}

func TestTUIBoxAlignmentAndANSIHelpers(t *testing.T) {
	colored := "\x1b[1;36m● RUNNING (2d 4h)\x1b[0m"
	if got := stripANSI(colored); got != "● RUNNING (2d 4h)" {
		t.Fatalf("stripANSI mismatch: %q", got)
	}
	if w := visibleWidth(colored); w != 17 {
		t.Fatalf("visibleWidth mismatch: want 17, got %d", w)
	}
	trunc := truncateANSI(colored, 10)
	if !strings.HasSuffix(trunc, "\x1b[0m") {
		t.Fatalf("truncateANSI did not close SGR attribute cleanly: %q", trunc)
	}
	if vw := visibleWidth(trunc); vw > 10 {
		t.Fatalf("truncateANSI exceeded maxCols 10: %d (%q)", vw, stripANSI(trunc))
	}

	if d := formatDurationCompact(3665); d != "1h 1m" {
		t.Fatalf("formatDurationCompact: got %q", d)
	}
	if b := formatBytesIEC(1500); b != "1.5 KB" {
		t.Fatalf("formatBytesIEC KB: got %q", b)
	}
	if b := formatBytesIEC(1_500_000_000_000_000); b != "1.5 PB" {
		t.Fatalf("formatBytesIEC PB: got %q", b)
	}

	for _, noColor := range []bool{true, false} {
		var buf bytes.Buffer
		m := New(Options{
			DataDir:       t.TempDir(),
			NoColor:       noColor,
			In:            strings.NewReader(""),
			Out:           &buf,
			ServiceRunner: newFakeServiceRunner(),
		})
		th := m.t()
		m.renderWordmarkHeader("v1.2.3", "IRAN · PRIMARY", toneOK)
		rows := []string{
			m.formatBoxTwoCol("Daemon", th.ok("● RUNNING"), "Peer", th.ok("● REACHABLE")),
			m.formatBoxTwoCol("VeryLongKeyLabel", th.err("an unusually long status value that must clamp cleanly"), "IP", "203.0.113.10"),
			m.formatBoxOneCol("Path", "/var/lib/raah-daro/with/extra/nested/config"),
		}
		buf.Reset()
		m.renderBoxCard("Node Overview", m.statusPill("active"), rows, "/var/lib/raah-daro", "nd-1234567890abcd")

		lines := strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n")
		if len(lines) != 5 {
			t.Fatalf("expected 5 box lines (noColor=%v), got %d:\n%s", noColor, len(lines), buf.String())
		}
		wantW := 2 + m.uiBoxWidth()
		for i, ln := range lines {
			if vw := visibleWidth(ln); vw != wantW {
				t.Fatalf("box line %d width mismatch (noColor=%v): want %d, got %d (%q)", i, noColor, wantW, vw, stripANSI(ln))
			}
			if noColor && strings.Contains(ln, "\x1b[") {
				t.Fatalf("ANSI escape leaked when NoColor=true in line %d: %q", i, ln)
			}
		}
	}
}

func TestTUINoColorAndClearScreenGuards(t *testing.T) {
	// NoColor=true must suppress BOTH SGR colors and ClearScreen sequences.
	var noColorBuf bytes.Buffer
	mNoColor := New(Options{
		DataDir:       t.TempDir(),
		Version:       "1.0.0",
		NoColor:       true,
		ClearScreen:   true,
		In:            strings.NewReader("9\n0\n"),
		Out:           &noColorBuf,
		ServiceRunner: newFakeServiceRunner(),
	})
	if err := mNoColor.Run(context.Background()); err != nil {
		t.Fatalf("mNoColor Run failed: %v", err)
	}
	if strings.Contains(noColorBuf.String(), "\x1b[") {
		t.Fatalf("found ANSI escape sequence despite NoColor=true:\n%q", noColorBuf.String())
	}

	// ClearScreen=true with NoColor=false must emit clear-screen sequence cleanly.
	var colorBuf bytes.Buffer
	mColor := New(Options{
		DataDir:       t.TempDir(),
		Version:       "1.0.0",
		NoColor:       false,
		ClearScreen:   true,
		In:            strings.NewReader("0\n"),
		Out:           &colorBuf,
		ServiceRunner: newFakeServiceRunner(),
	})
	if err := mColor.Run(context.Background()); err != nil {
		t.Fatalf("mColor Run failed: %v", err)
	}
	if !strings.Contains(colorBuf.String(), "\x1b[H\x1b[2J") {
		t.Fatalf("expected clear screen sequence when ClearScreen=true and NoColor=false")
	}
	plainColorOut := stripANSI(colorBuf.String())
	if !strings.Contains(plainColorOut, "╭─") || !strings.Contains(plainColorOut, "╰─") {
		t.Fatalf("expected rounded card borders in color TUI output:\n%s", plainColorOut)
	}
}

func TestGuidedFirstRunWizardWalkthrough(t *testing.T) {
	baseDir := t.TempDir()
	dataDir := filepath.Join(baseDir, "data")
	envFile := filepath.Join(baseDir, "daemon.env")

	// Flow 1 (New node):
	// - Enter "w" -> branch "1" (New node) -> Step 1 confirm "y" -> role "1" (primary)
	// - Step 2 pairing choice "3" (skip) -> Step 3 endpoints "n" -> Step 4 "3" (finish) -> Enter (pause)
	// Flow 2 (Existing node):
	// - Enter "w" -> branch "2" (Existing node) -> choice "6" (Return to Full Menu) -> "0" (exit)
	script := strings.Join([]string{
		"w",
		"1", // New node branch
		"y",
		"1", // primary (Iran)
		"3", // skip pairing
		"n", // skip endpoints
		"3", // finish wizard
		"",  // pause
		"w",
		"2", // Existing node branch
		"6", // Return to Full Menu
		"0", // exit
	}, "\n") + "\n"

	var out bytes.Buffer
	m := New(Options{
		DataDir:       dataDir,
		EnvFile:       envFile,
		NoColor:       true,
		In:            strings.NewReader(script),
		Out:           &out,
		ServiceRunner: newFakeServiceRunner(),
	})
	if err := m.Run(context.Background()); err != nil {
		t.Fatalf("Guided wizard Run failed: %v\nOutput:\n%s", err, out.String())
	}

	outStr := out.String()
	for _, want := range []string{
		"Guided First-Run Setup Wizard",
		"Is this a new node or an existing node?",
		"[Step 1/4]",
		"[Step 2/4]",
		"[Step 3/4]",
		"[Step 4/4]",
		"Guided setup finished!",
		"[Existing Node]",
	} {
		if !strings.Contains(outStr, want) {
			t.Fatalf("expected wizard output to contain %q, got:\n%s", want, outStr)
		}
	}

	id, err := store.LoadIdentity(dataDir)
	if err != nil || id.Role != "primary" {
		t.Fatalf("expected wizard Step 1 to initialize primary identity, got id=%+v err=%v", id, err)
	}
}

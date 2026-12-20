package menu

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"raah-daro/internal/api"
	"raah-daro/internal/bot"
	"raah-daro/internal/linktest"
	"raah-daro/internal/ops"
	"raah-daro/internal/panel"
	"raah-daro/internal/store"
	"raah-daro/internal/tunnels"
)

// Options configures the interactive terminal management panel (`rd`).
type Options struct {
	DataDir          string
	SocketPath       string
	EnvFile          string
	PanelEnvFile     string
	ServiceName      string
	PanelServiceName string
	BotServiceName   string
	Version          string
	NoColor          bool
	ClearScreen      bool
	Classic          bool
	In               io.Reader
	Out              io.Writer
	ServiceRunner    ServiceRunner
	PauseOnAction    bool
}

// Menu provides a numbered interactive TUI managing every operational workflow of Raah-Daro.
type Menu struct {
	opts                 Options
	reader               *bufio.Reader
	out                  io.Writer
	svc                  ServiceRunner
	liveClient           *api.Client
	live                 bool
	options              []MenuChoice
	menuCtx              context.Context
	testLinktestRunPatch func(*linktest.RunConfig)
}

// New constructs a Menu with safe defaults for stdio, socket paths, and systemd integration.
func New(opts Options) *Menu {
	if strings.TrimSpace(opts.DataDir) == "" {
		opts.DataDir = DefaultSystemDataDir
	}
	if strings.TrimSpace(opts.SocketPath) == "" {
		opts.SocketPath = api.SocketPath(opts.DataDir)
	}
	if strings.TrimSpace(opts.EnvFile) == "" {
		opts.EnvFile = DefaultDaemonEnvPath
	}
	if strings.TrimSpace(opts.PanelEnvFile) == "" {
		opts.PanelEnvFile = DefaultPanelEnvPath
	}
	if strings.TrimSpace(opts.ServiceName) == "" {
		opts.ServiceName = DefaultDaemonService
	}
	if strings.TrimSpace(opts.PanelServiceName) == "" {
		opts.PanelServiceName = DefaultPanelService
	}
	if strings.TrimSpace(opts.BotServiceName) == "" {
		opts.BotServiceName = DefaultBotService
	}
	if opts.In == nil {
		opts.In = os.Stdin
	}
	if opts.Out == nil {
		opts.Out = os.Stdout
	}
	if opts.ServiceRunner == nil {
		opts.ServiceRunner = SystemdRunner{}
	}
	return &Menu{
		opts:   opts,
		reader: bufio.NewReader(opts.In),
		out:    opts.Out,
		svc:    opts.ServiceRunner,
	}
}

func (m *Menu) printf(format string, args ...any) {
	_, _ = fmt.Fprintf(m.out, format, args...)
}

func (m *Menu) println(args ...any) {
	_, _ = fmt.Fprintln(m.out, args...)
}

// promptLine reads a single line (returning "", io.EOF when input closes cleanly).
func (m *Menu) promptLine(label, defVal string) (string, error) {
	if m.live && (label == "Choice" || label == "Select [0-3]") && len(m.options) > 0 {
		if choice, ok := m.optionPicker(); ok {
			return choice, nil
		}
	}
	th := m.t()
	if defVal != "" {
		m.printf("  %s %s %s: ", th.accent("▸"), label, th.muted("["+defVal+"]"))
	} else {
		m.printf("  %s %s: ", th.accent("▸"), label)
	}
	line, err := m.reader.ReadString('\n')
	if err != nil && len(line) == 0 {
		return "", err
	}
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return defVal, nil
	}
	return trimmed, nil
}

func (m *Menu) promptConfirm(label string, defaultYes bool) (bool, error) {
	th := m.t()
	hint := "[y/N]"
	if defaultYes {
		hint = "[Y/n]"
	}
	m.printf("  %s %s %s: ", th.accent("▸"), label, th.muted(hint))
	line, err := m.reader.ReadString('\n')
	if err != nil && len(line) == 0 {
		return false, err
	}
	ans := strings.ToLower(strings.TrimSpace(line))
	if ans == "" {
		return defaultYes, nil
	}
	return ans == "y" || ans == "yes", nil
}

// MenuChoice defines an option in a numbered selection prompt.
type MenuChoice struct {
	Key       string
	Label     string
	IsDefault bool
}

// promptChoice renders a numbered list of choices, and allows selection by:
// 1) number (1..N)
// 2) pressing Enter (choosing default)
// 3) typing the key directly (e.g. "quality" or "tcp")
func (m *Menu) promptChoice(title string, choices []MenuChoice, defKey string) (string, error) {
	th := m.t()
	m.printf("  %s %s:\n", th.accent("▸"), title)
	defaultIndex := 1
	for i, c := range choices {
		isDef := (c.Key == defKey) || (defKey == "" && c.IsDefault)
		if isDef {
			defaultIndex = i + 1
			m.printf("    %s %s %s\n", th.accent(fmt.Sprintf("%d)", i+1)), c.Label, th.muted("[default]"))
		} else {
			m.printf("    %s %s\n", th.brand(fmt.Sprintf("%d)", i+1)), c.Label)
		}
	}
	m.printf("  %s %s: ", th.accent("▸"), fmt.Sprintf("Option number or name [%d]", defaultIndex))
	line, err := m.reader.ReadString('\n')
	if err != nil && len(line) == 0 {
		return "", err
	}
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		if defKey != "" {
			return defKey, nil
		}
		if defaultIndex >= 1 && defaultIndex <= len(choices) {
			return choices[defaultIndex-1].Key, nil
		}
		return "", nil
	}
	if num, nErr := strconv.Atoi(trimmed); nErr == nil {
		if num >= 1 && num <= len(choices) {
			return choices[num-1].Key, nil
		}
	}
	low := strings.ToLower(trimmed)
	for _, c := range choices {
		if strings.ToLower(c.Key) == low {
			return c.Key, nil
		}
	}
	return trimmed, nil
}

func (m *Menu) pause() {
	if !m.opts.PauseOnAction {
		return
	}
	th := m.t()
	m.println()
	m.printf("  %s ", th.muted("Press Enter to continue..."))
	_, _ = m.reader.ReadString('\n')
}

func (m *Menu) client() *api.Client {
	return api.NewClient(m.opts.SocketPath)
}

func (m *Menu) handleErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.EOF) {
		return true
	}
	m.errMsg(err.Error())
	return false
}

// Run launches the crisp 3-entry interactive menu loop on all terminals (no legacy 15-item dashboard).
func (m *Menu) Run(ctx context.Context) error {
	th := m.t()
	flash := ""
	m.live = false
	m.menuCtx = ctx
	for {
		if ctx.Err() != nil {
			return nil
		}
		m.clearScreen()
		m.renderCompactStatusStrip(ctx)

		m.println("  " + th.title("Main Menu:"))
		m.println()
		m.renderMenuItem("1", "Setup Iran", "primary node · tunnels.yaml · generates rd:// link & QR")
		m.renderMenuItem("2", "Setup Kharej", "paste rd:// link (1-step sync) · zero manual pairing")
		m.renderMenuItem("3", "Manage", "tunnels · connection test · web panel · proxy · backup · advanced")
		m.println()
		m.renderMenuItem("0", "Exit", "")
		m.println()
		m.println("  " + th.muted("[1] Setup Iran   [2] Setup Kharej   [3] Manage   [t] Test   [0] Exit"))
		m.println()

		if flash != "" {
			m.warn(flash)
			flash = ""
			m.println()
		}

		choice, err := m.promptLine("Select [0-3] (Enter to refresh)", "")
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		var exitEOF bool
		switch strings.ToLower(choice) {
		case "":
			continue
		case "1":
			exitEOF = m.runSetupIran(ctx, "", "", 0)
		case "2":
			exitEOF = m.runSetupKharej(ctx)
		case "3":
			exitEOF = m.menuManageV11(ctx)
		case "t":
			exitEOF = m.runCoordTestMenu(ctx)
		case "w", "wizard":
			exitEOF = m.runGuidedFirstRunWizard(ctx)
		case "x", "y":
			if e := m.operator(ctx, choice); e != nil {
				m.errMsg(e.Error())
			}
			m.pause()
		case "m":
			exitEOF = m.profiles(ctx)
			if !exitEOF && ctx.Err() == nil {
				m.pause()
			}
		case "?", "h", "help":
			m.renderHelpGuide()
			m.pause()
		case "0", "q", "quit", "exit":
			m.info("Exiting Raah-Daro menu.")
			return nil
		default:
			flash = fmt.Sprintf("Unknown selection %q. Enter 1, 2, 3, or 0.", choice)
		}
		if exitEOF {
			return nil
		}
	}
}

func (m *Menu) renderCompactStatusStrip(ctx context.Context) {
	th := m.t()
	cols, rows := detectTermDimensions(m.out)
	if cols < 80 || rows < 24 {
		m.printf("  %s %s\n", th.warn("▲ Warning:"), th.muted(fmt.Sprintf("Terminal %dx%d is below 80x24 — please resize window.", cols, rows)))
	}
	roleLabel, roleTone := m.renderRoleBadge()
	m.renderWordmarkHeader(m.opts.Version, roleLabel, roleTone)

	svcState := "OFF"
	if m.svc != nil && m.svc.Available() {
		if m.svc.IsActive(m.opts.ServiceName) == "active" {
			svcState = "ACTIVE"
		}
	}
	qCtx, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
	st, stErr := m.client().GetStatus(qCtx)
	cancel()
	daemonPill := th.err("OFF")
	if (stErr == nil && st != nil && st.DaemonRunning) || svcState == "ACTIVE" {
		daemonPill = th.ok("ACTIVE")
	}

	tunnelTotal, tunnelUp := 0, 0
	if f, _, _, err := tunnels.ReadProfiles(m.opts.DataDir + "/tunnels.yaml"); err == nil {
		tunnelTotal = len(f.Tunnels)
		for _, p := range f.Tunnels {
			if p.Enabled == nil || *p.Enabled {
				tunnelUp++
			}
		}
	}
	if stErr == nil && st != nil && len(st.Profiles) > 0 {
		tunnelTotal = len(st.Profiles)
		tunnelUp = 0
		for _, ps := range st.Profiles {
			if ps.State == "UP" || ps.State == "DEGRADED" {
				tunnelUp++
			}
		}
	}

	panelURL := th.muted("disabled")
	if pCfg, csErr := panel.OpenConfigStore(m.opts.DataDir); csErr == nil && pCfg.Exists() {
		snap := pCfg.Snapshot()
		bind := snap.ListenAddr
		if bind == "" {
			bind = panel.DefaultListenAddr
		}
		scheme := "https"
		if snap.TLSMode == panel.TLSModeOff {
			scheme = "http"
		}
		host := orDash(detectPublicHintIP())
		if _, port, err := net.SplitHostPort(bind); err == nil && port != "" {
			bp := snap.BasePath
			if bp == "" {
				bp = "/"
			}
			panelURL = th.brand(fmt.Sprintf("%s://%s:%s%s", scheme, host, port, bp))
		}
	}

	ver := m.opts.Version
	if ver == "" {
		ver = "v1.2.0"
	}
	topBadge := th.muted(ver+" · ") + daemonPill
	cardRows := []string{
		m.formatBoxTwoCol("Role", roleLabel, "Daemon", daemonPill),
		m.formatBoxTwoCol("Tunnels", fmt.Sprintf("%d/%d active", tunnelUp, tunnelTotal), "Panel", panelURL),
	}
	m.renderBoxCard("Raah-Daro", topBadge, cardRows, m.opts.DataDir, "")
	m.println()
}

func (m *Menu) renderHeader(ctx context.Context) {
	th := m.t()
	cols, rows := detectTermDimensions(m.out)
	if cols < 80 || rows < 24 {
		m.printf("  %s %s\n\n", th.warn("▲ Warning:"), th.muted(fmt.Sprintf("Terminal size (%dx%d) is below 80x24. For optimal view, please resize window.", cols, rows)))
	}

	roleLabel, roleTone := m.renderRoleBadge()
	m.renderWordmarkHeader(m.opts.Version, roleLabel, roleTone)

	qCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	st, stErr := m.client().GetStatus(qCtx)
	cancel()

	svcState := "unavailable"
	panelState := "unavailable"
	botState := "unavailable"
	hasSvc := m.svc != nil && m.svc.Available()
	if hasSvc {
		svcState = m.svc.IsActive(m.opts.ServiceName)
		panelState = m.svc.IsActive(m.opts.PanelServiceName)
		botState = m.svc.IsActive(m.opts.BotServiceName)
	}

	hostIP := orDash(detectPublicHintIP())
	cardTitle := "Node Overview"
	if hostIP != "-" {
		cardTitle = "Node Overview · " + hostIP
	}
	var nodeID string
	var cardRows []string
	var topBadge string

	if stErr == nil && st != nil {
		nodeID = st.NodeID
		daemonVal := th.ok("● RUNNING") + " " + th.muted("("+formatDurationCompact(st.UptimeSeconds)+")")
		peerVal := th.warn("◐ WAITING")
		if st.PeerReachable {
			peerVal = th.ok("● REACHABLE")
		} else if st.UnreachableSince != nil || st.LastPeerSeenAt != nil {
			peerVal = th.err("○ UNREACHABLE")
		}
		routingVal := fmt.Sprintf("%s · %d/%d paths", orDash(string(st.RoutingMode)), st.ActivePathsCount, st.MaxWarmPaths)
		bestVal := orDash(st.BestPathID)
		if st.BestPathID != "" {
			bestVal = fmt.Sprintf("%s (%.0f)", st.BestPathID, st.BestPathScore)
		}
		invVal := fmt.Sprintf("%d peer · %d maps · %d live", st.PeersCount, st.MappingsCount, st.Totals.ActiveStreams)
		if st.PeersCount != 1 {
			invVal = fmt.Sprintf("%d peers · %d maps · %d live", st.PeersCount, st.MappingsCount, st.Totals.ActiveStreams)
		}
		trafficVal := th.ok("↑") + " " + formatBytesIEC(st.Totals.BytesSent) + "  " + th.brand("↓") + " " + formatBytesIEC(st.Totals.BytesReceived)
		quotaVal := th.muted("unlimited")
		if st.Quota != nil && st.Quota.LimitBytes > 0 {
			quotaVal = fmt.Sprintf("%s / %s (%.0f%%)", formatBytesIEC(int64(st.Quota.UsedBytes)), formatBytesIEC(int64(st.Quota.LimitBytes)), st.Quota.UsedPercent)
		}
		fbVal := orDash(st.FallbackState)
		if st.Quota != nil && st.Quota.NextRestartAt != nil {
			fbVal = fmt.Sprintf("%s · restart %s", fbVal, st.Quota.NextRestartAt.UTC().Format("15:04 UTC"))
		}

		if hasSvc {
			topBadge = th.muted("svc ") + m.statusPill(svcState)
		}
		sysM := ops.SampleSystemMetrics()
		ka := ops.AuditKernel()
		hostVal := fmt.Sprintf("CPU %.0f%% · RAM %.0f%% (%dM)", sysM.CPUPercent, sysM.RAMPercent, sysM.RAMUsedMB)
		kernVal := fmt.Sprintf("BBR/PMTUD %d%% (%d/%d)", ka.ScorePct, ka.AlignedCnt, ka.TotalCnt)
		cardRows = append(cardRows,
			m.formatBoxTwoCol("Daemon", daemonVal, "Peer", peerVal),
			m.formatBoxTwoCol("Routing", routingVal, "Best Path", bestVal),
			m.formatBoxTwoCol("Mesh", invVal, "Traffic", trafficVal),
			m.formatBoxTwoCol("Quota", quotaVal, "Fallback", fbVal),
			m.formatBoxTwoCol("Host", hostVal, "Kernel", kernVal),
		)
	} else {
		roleVal := th.warn("Not initialized")
		if store.Exists(m.opts.DataDir) {
			if id, iErr := store.LoadIdentity(m.opts.DataDir); iErr == nil {
				nodeID = id.NodeID
				if id.Role == "primary" {
					roleVal = th.ok("IRAN (primary)")
				} else if id.Role == "secondary" {
					roleVal = th.brand("KHAREJ (secondary)")
				} else {
					roleVal = id.Role
				}
			}
		}
		daemonVal := th.err("○ STOPPED")
		if hasSvc {
			topBadge = th.muted("svc ") + m.statusPill(svcState)
		}
		cardRows = append(cardRows,
			m.formatBoxTwoCol("Role", roleVal, "Daemon", daemonVal),
			m.formatBoxTwoCol("Host IP", hostIP, "Service", m.statusPill(svcState)),
		)
		if !store.Exists(m.opts.DataDir) {
			cardRows = append(cardRows, m.formatBoxOneCol("Next Step", th.warn("Choose [1] -> [1] to initialize Node Identity")))
		}
	}

	if hasSvc {
		panelSummary := m.statusPill(panelState)
		if pCfg, csErr := panel.OpenConfigStore(m.opts.DataDir); csErr == nil && pCfg.Exists() {
			snap := pCfg.Snapshot()
			bind := snap.ListenAddr
			if bind == "" {
				bind = panel.DefaultListenAddr
			}
			_, port, _ := net.SplitHostPort(bind)
			modeStr := "ro"
			if snap.ControlsEnabled != nil && *snap.ControlsEnabled {
				modeStr = "ctrl"
			} else if pEnv, pErr := ParseEnvFile(m.opts.PanelEnvFile); pErr == nil && isEnvTrue(pEnv, "RAAH_DARO_PANEL_CONTROLS") {
				modeStr = "ctrl"
			}
			if port != "" {
				panelSummary += " " + th.muted(":"+port+" "+modeStr)
			}
		}

		botSummary := m.statusPill(botState)
		if bCfg, _, bErr := bot.LoadConfig(m.opts.DataDir, ""); bErr == nil {
			if !bCfg.Enabled {
				botSummary += " " + th.muted("(disabled)")
			}
		} else if botState != "active" {
			botSummary += " " + th.muted("(unset)")
		}
		cardRows = append(cardRows, m.formatBoxTwoCol("Panel", panelSummary, "TG Bot", botSummary))
	}

	m.renderBoxCard(cardTitle, topBadge, cardRows, m.opts.DataDir, nodeID)
	m.println()
}

func (m *Menu) renderHelpGuide() {
	th := m.t()
	m.renderActionBanner("Console Keyboard Shortcuts & Help", "Navigation & Operation Guide")
	m.println("  " + th.title("Navigation Keys & Commands:"))
	m.printf("    %s %-16s %s\n", th.brand("0 .. 9"), "Select Option", th.muted("Direct navigation and action execution"))
	m.printf("    %s %-16s %s\n", th.brand("Enter"), "Refresh / Confirm", th.muted("Refresh live node telemetry or confirm default choice"))
	m.printf("    %s %-16s %s\n", th.brand("? / help"), "Show Help", th.muted("Display this comprehensive navigation guide"))
	m.printf("    %s %-16s %s\n", th.brand("q / exit"), "Clean Exit", th.muted("Return safely to shell without interrupting background tunnel"))
	m.println()
	m.println("  " + th.title("Numbered Selection in Menus:"))
	m.println("    In all interactive prompts (protocols, encryption, node roles, routing policies),")
	m.println("    all choices are clearly numbered. Simply enter the " + th.accent("option number") + ",")
	m.println("    or press " + th.accent("Enter") + " to accept the recommended default.")
	m.println()
	m.println("  " + th.title("Terminal Compatibility:"))
	m.printf("    Optimal window size: minimum %s columns by %s rows (80x24).\n", th.accent("80"), th.accent("24"))
	m.println("    Color support: Fully compatible with 16-color and 24-bit TrueColor ANSI standards.")
	m.println()
}

func colorServiceState(m *Menu, s string) string {
	th := m.t()
	switch s {
	case "active":
		return th.ok(s)
	case "activating", "deactivating":
		return th.warn(s)
	case "inactive", "failed":
		return th.err(s)
	default:
		return th.muted(s)
	}
}

func orDash(v string) string {
	if strings.TrimSpace(v) == "" {
		return "-"
	}
	return v
}

func detectPublicHintIP() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			v4 := ipNet.IP.To4()
			if v4 != nil && !v4.IsLoopback() && !v4.IsLinkLocalUnicast() {
				return v4.String()
			}
		}
	}
	return ""
}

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
	"raah-daro/internal/store"
	"raah-daro/internal/transport"
	"raah-daro/internal/tunnels"
)

// Keep status meaning legible with either ANSI 16 colors or true color.
type palette struct {
	noColor bool
}

func (p palette) wrap(code, s string) string {
	if p.noColor || s == "" {
		return s
	}
	return "\033[" + code + "m" + s + "\033[0m"
}

func (p palette) tint(ansi, rgb, s string) string {
	if os.Getenv("COLORTERM") == "truecolor" || os.Getenv("COLORTERM") == "24bit" {
		return p.wrap("38;2;"+rgb, s)
	}
	return p.wrap(ansi, s)
}
func (p palette) amber(s string) string   { return p.tint("93", "255;191;85", s) }
func (p palette) emerald(s string) string { return p.tint("92", "86;231;191", s) }
func (p palette) cyan(s string) string    { return p.tint("96", "181;255;234", s) }
func (p palette) muted(s string) string   { return p.tint("37", "158;179;196", s) }
func (p palette) danger(s string) string  { return p.tint("91", "255;124;124", s) }
func (p palette) bold(s string) string    { return p.wrap("1", s) }

// MenuChoice defines one selectable item in promptChoice.
type MenuChoice struct {
	Key       string
	Label     string
	IsDefault bool
}

func (m *Menu) p() palette {
	return palette{noColor: m.opts.NoColor || os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb"}
}

func (m *Menu) printf(format string, args ...any) {
	_, _ = fmt.Fprintf(m.out, format, args...)
}

func (m *Menu) println(args ...any) {
	_, _ = fmt.Fprintln(m.out, args...)
}

func (m *Menu) clearScreen() {
	if m.opts.ClearScreen {
		_, _ = fmt.Fprint(m.out, "\033[H\033[2J")
	}
}

func (m *Menu) ok(msg string)     { m.printf("  %s %s\n", m.p().emerald("✓"), msg) }
func (m *Menu) info(msg string)   { m.printf("  %s %s\n", m.p().cyan("•"), msg) }
func (m *Menu) warn(msg string)   { m.printf("  %s %s\n", m.p().amber("!"), msg) }
func (m *Menu) errMsg(msg string) { m.printf("  %s %s\n", m.p().danger("✗"), msg) }

func (m *Menu) checkTermSize() {
	if !m.opts.ClearScreen {
		return
	}
	cols, rows, err := fdTermSize(os.Stdout.Fd())
	if err == nil && (cols < 80 || rows < 24) {
		m.warn(fmt.Sprintf("Terminal %dx%d is below 80x24 — please resize for best layout.", cols, rows))
	}
}

func (m *Menu) roleLabel() string {
	id, err := store.LoadIdentity(m.opts.DataDir)
	if err != nil || id == nil {
		return "UNCONFIGURED"
	}
	switch strings.ToLower(id.Role) {
	case "primary":
		return "IRAN / PRIMARY"
	case "secondary":
		return "KHAREJ / SECONDARY"
	default:
		return strings.ToUpper(id.Role)
	}
}

func (m *Menu) width() int {
	if f, ok := m.out.(*os.File); ok {
		if n, err := fdTermCols(f.Fd()); err == nil {
			return min(n, 104)
		}
	}
	return 80
}

func (m *Menu) divider() {
	m.println(m.p().muted("  " + strings.Repeat("─", max(0, m.width()-4))))
}

func (m *Menu) renderHeader(ctx context.Context) {
	p := m.p()
	ver := strings.TrimSpace(m.opts.Version)
	if ver == "" {
		ver = "v2.0"
	}
	cctx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	status, err := api.NewClient(m.opts.SocketPath).GetStatus(cctx)
	cancel()
	state := p.amber("UNKNOWN")
	if err == nil && status != nil {
		state = p.emerald("RUNNING")
	} else if m.svc != nil && m.svc.Available() {
		switch m.svc.IsActive(m.opts.ServiceName) {
		case "active":
			state = p.emerald("RUNNING")
		case "inactive", "failed":
			state = p.danger("OFF")
		}
	}
	panelURL := "disabled"
	if cs, err := panel.OpenConfigStore(m.opts.DataDir); err == nil && cs.Exists() {
		cfg := cs.Snapshot()
		if cfg.ListenAddr != "" {
			scheme := "http"
			if cfg.TLSMode != "" && cfg.TLSMode != panel.TLSModeOff {
				scheme = "https"
			}
			host := cfg.Domain
			if host == "" {
				host = cfg.ListenAddr
			}
			panelURL = scheme + "://" + host + cfg.BasePath
		}
	}

	width := m.width()
	m.printf("  %s   %s  %s\n", p.emerald("╭─────╮"), p.emerald("RAAH-DARO"), p.muted(ver))
	m.printf("  %s   %s\n", p.emerald("│  \\  │"), p.muted("Tunnel manager"))
	m.printf("  %s   %s\n", p.emerald("│ /   │"), p.cyan(m.roleLabel()))
	m.divider()
	f, _, _, readErr := tunnels.ReadProfiles(filepath.Join(m.opts.DataDir, "tunnels.yaml"))
	count := strconv.Itoa(len(f.Tunnels))
	if readErr != nil {
		count = "?"
	}
	m.printf("  Daemon: %s   Tunnels: %s\n", state, p.bold(count))
	m.printf("  Panel: %s\n", p.muted(panelURL))
	if status != nil {
		m.printf("  Paths: %d   Streams: %d\n", status.ActivePathsCount, status.Totals.ActiveStreams)
	}
	m.divider()
	if readErr != nil {
		m.warn("Cannot read tunnels.yaml")
	} else {
		m.profileSummary(width, f.Tunnels, status)
	}
	if status != nil {
		m.divider()
		m.printf("  %s  RX %.1f MiB  TX %.1f MiB\n", p.muted("TOTAL"), float64(status.Totals.BytesReceived)/(1<<20), float64(status.Totals.BytesSent)/(1<<20))
	}
	m.divider()
}

// Configured profiles can be enabled while their peers are unreachable.
// Only daemon observations are evidence of a live path.
func (m *Menu) profileSummary(width int, profiles []tunnels.Profile, status *api.StatusResponse) {
	p := m.p()
	if len(profiles) == 0 {
		m.println(p.muted("  No tunnels configured."))
		return
	}
	live := map[string]tunnels.Status{}
	if status != nil {
		for _, s := range status.Profiles {
			live[s.Name] = s
		}
	}
	row := func(name, proto, dir, rtt, state string) {
		if width < 72 {
			m.printf("  %-14s %s\n", shortHex(name, 13), state)
			return
		}
		m.printf("  %-*s %-16s %-10s %8s  %s\n", width-55, shortHex(name, width-56), shortHex(proto, 15), shortHex(dir, 9), rtt, state)
	}
	row("PROFILE", "PROTO", "DIRECTION", "RTT", p.muted("STATE"))
	for _, prof := range profiles[:min(len(profiles), 3)] {
		ep, _ := transport.ParseEndpoint(prof.Endpoint)
		state, rtt := "UNKNOWN", "--"
		switch {
		case prof.Enabled != nil && !*prof.Enabled:
			state = "OFF"
		case prof.Peer == setuplink.PendingPeerSentinel:
			state = "UNPAIRED"
		default:
			if s, ok := live[prof.Name]; ok && s.State != "" {
				state = s.State
				if s.RTT > 0 {
					rtt = fmt.Sprintf("%.0fms", s.RTT)
				}
			}
		}
		switch state {
		case "UP":
			state = p.emerald(state)
		case "OFF":
			state = p.muted(state)
		case "ERROR", "DOWN":
			state = p.danger(state)
		default:
			state = p.amber(state)
		}
		row(prof.Name, transport.DisplayName(ep.Carrier), prof.Direction, rtt, state)
	}
	if len(profiles) > 3 {
		m.printf("  +%d more in Manage > Tunnels\n", len(profiles)-3)
	}
}

func (m *Menu) renderSectionTitle(code, title, subtitle string) {
	p := m.p()
	m.printf("  %s %s\n", p.emerald("["+code+"]"), p.bold(title))
	if subtitle != "" {
		m.printf("      %s\n", p.muted(subtitle))
	}
	m.divider()
}

func (m *Menu) renderItem(key, title, desc string) {
	p := m.p()
	if desc == "" || m.width() < 64 {
		m.printf("    %s  %s\n", p.emerald("["+key+"]"), p.bold(title))
		return
	}
	m.printf("    %s  %s %s\n", p.emerald("["+key+"]"), p.bold(fmt.Sprintf("%-22s", title)), p.muted(shortHex(desc, m.width()-34)))
}

func (m *Menu) promptLine(label, defVal string) (string, error) {
	p := m.p()
	if defVal != "" {
		m.printf("  %s %s %s: ", p.cyan("›"), label, p.muted("["+defVal+"]"))
	} else {
		m.printf("  %s %s: ", p.cyan("›"), label)
	}
	line, err := m.reader.ReadString('\n')
	if err != nil && len(line) == 0 {
		return "", err
	}
	if t := strings.TrimSpace(line); t != "" {
		return t, nil
	}
	return defVal, nil
}

func (m *Menu) secretLine(label string) (string, error) {
	return m.promptLine(label, "")
}

func (m *Menu) promptConfirm(label string, defYes bool) (bool, error) {
	hint := "[y/N]"
	if defYes {
		hint = "[Y/n]"
	}
	ans, err := m.promptLine(label+" "+hint, "")
	if err != nil {
		return false, err
	}
	low := strings.ToLower(strings.TrimSpace(ans))
	if low == "" {
		return defYes, nil
	}
	return low == "y" || low == "yes", nil
}

func (m *Menu) promptChoice(title string, choices []MenuChoice, defKey string) (string, error) {
	p := m.p()
	m.printf("  %s %s\n", p.cyan("›"), title)
	defIdx := 1
	for i, c := range choices {
		isDef := (c.Key == defKey) || (defKey == "" && c.IsDefault)
		if isDef {
			defIdx = i + 1
			m.printf("    %s %s %s\n", p.amber(fmt.Sprintf("%d)", i+1)), c.Label, p.muted("[default]"))
		} else {
			m.printf("    %s %s\n", p.cyan(fmt.Sprintf("%d)", i+1)), c.Label)
		}
	}
	raw, err := m.promptLine(fmt.Sprintf("Select [1-%d]", len(choices)), strconv.Itoa(defIdx))
	if err != nil {
		return "", err
	}
	if n, nErr := strconv.Atoi(raw); nErr == nil && n >= 1 && n <= len(choices) {
		return choices[n-1].Key, nil
	}
	low := strings.ToLower(raw)
	for _, c := range choices {
		if strings.ToLower(c.Key) == low {
			return c.Key, nil
		}
	}
	if defKey != "" && raw == strconv.Itoa(defIdx) {
		return defKey, nil
	}
	return raw, nil
}

func (m *Menu) pause() {
	if !m.opts.PauseOnAction {
		return
	}
	m.println()
	m.printf("  %s ", m.p().muted("Press Enter to continue..."))
	_, _ = m.reader.ReadString('\n')
}

func shortHex(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n || n <= 0 {
		return s
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

func detectPublicHintIP() string {
	conn, err := net.DialTimeout("udp", "192.0.2.1:53", 150*time.Millisecond)
	if err == nil {
		defer conn.Close()
		if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok && addr.IP != nil && !addr.IP.IsLoopback() {
			return addr.IP.String()
		}
	}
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
			if ipNet, ok := a.(*net.IPNet); ok {
				if v4 := ipNet.IP.To4(); v4 != nil && !v4.IsLoopback() && !v4.IsLinkLocalUnicast() {
					return v4.String()
				}
			}
		}
	}
	return ""
}

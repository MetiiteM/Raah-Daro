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
	"raah-daro/internal/store"
	"raah-daro/internal/tunnels"
)

// palette defines the distinct Raah-Daro v2 amber / emerald / cyan terminal grammar.
type palette struct {
	noColor bool
}

func (p palette) wrap(code, s string) string {
	if p.noColor || s == "" {
		return s
	}
	return "\033[" + code + "m" + s + "\033[0m"
}

func (p palette) amber(s string) string   { return p.wrap("1;38;5;214", s) }
func (p palette) emerald(s string) string { return p.wrap("1;38;5;42", s) }
func (p palette) cyan(s string) string    { return p.wrap("38;5;80", s) }
func (p palette) muted(s string) string   { return p.wrap("38;5;245", s) }
func (p palette) danger(s string) string  { return p.wrap("1;38;5;203", s) }
func (p palette) bold(s string) string    { return p.wrap("1", s) }

// MenuChoice defines one selectable item in promptChoice.
type MenuChoice struct {
	Key       string
	Label     string
	IsDefault bool
}

func (m *Menu) p() palette { return palette{noColor: m.opts.NoColor} }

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

func (m *Menu) rolePill() string {
	p := m.p()
	r := m.roleLabel()
	switch r {
	case "IRAN / PRIMARY":
		return p.emerald("[" + r + "]")
	case "KHAREJ / SECONDARY":
		return p.cyan("[" + r + "]")
	default:
		return p.amber("[" + r + "]")
	}
}

func (m *Menu) renderHeader(ctx context.Context) {
	p := m.p()
	ver := strings.TrimSpace(m.opts.Version)
	if ver == "" {
		ver = "v2.0"
	}
	daemonState := "OFF"
	if m.svc != nil && m.svc.Available() {
		if m.svc.IsActive(m.opts.ServiceName) == "active" {
			daemonState = "ACTIVE"
		}
	} else {
		cctx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
		if _, err := api.NewClient(m.opts.SocketPath).GetStatus(cctx); err == nil {
			daemonState = "ACTIVE"
		}
		cancel()
	}
	stateStr := p.danger(daemonState)
	if daemonState == "ACTIVE" {
		stateStr = p.emerald(daemonState)
	}
	up, total := 0, 0
	if f, _, _, err := tunnels.ReadProfiles(filepath.Join(m.opts.DataDir, "tunnels.yaml")); err == nil {
		total = len(f.Tunnels)
		for _, prof := range f.Tunnels {
			if prof.Enabled == nil || *prof.Enabled {
				up++
			}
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

	line := strings.Repeat("─", 68)
	m.println(p.cyan("  ┌" + line + "┐"))
	m.printf("  │  %s %-10s  %s\n", p.amber("RAAH-DARO"), p.muted(ver), m.rolePill())
	m.printf("  │  Daemon: %s   ·   Tunnels: %s   ·   Panel: %s\n",
		stateStr,
		p.bold(fmt.Sprintf("%d UP / %d Total", up, total)),
		p.muted(panelURL))
	m.println(p.cyan("  └" + line + "┘"))
	m.println()
}

func (m *Menu) renderSectionTitle(code, title, subtitle string) {
	p := m.p()
	m.printf("  %s %s\n", p.amber("["+code+"]"), p.bold(title))
	if subtitle != "" {
		m.printf("      %s\n", p.muted(subtitle))
	}
	m.println(p.cyan("  " + strings.Repeat("─", 64)))
}

func (m *Menu) renderItem(key, title, desc string) {
	p := m.p()
	if desc == "" {
		m.printf("    %s  %s\n", p.amber("["+key+"]"), p.bold(title))
		return
	}
	m.printf("    %s  %-22s %s\n", p.amber("["+key+"]"), p.bold(title), p.muted("— "+desc))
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
	return s[:n] + "…"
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

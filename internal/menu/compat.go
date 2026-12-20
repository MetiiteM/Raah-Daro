package menu

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"raah-daro/internal/peer"
	"raah-daro/internal/store"
	"raah-daro/internal/tunnels"
)

const (
	DefaultSystemDataDir  = "/var/lib/raah-daro"
	DefaultDaemonEnvPath  = "/etc/raah-daro/daemon.env"
	DefaultPanelEnvPath   = "/etc/raah-daro/panel.env"
	DefaultDaemonService  = "raah-daro"
	DefaultPanelService   = "raah-daro-panel"
	DefaultBotService     = "raah-daro-bot"
	DefaultReverseTCPPort = 19443
	DefaultReverseWSSPort = 19444
	DefaultReverseWSSPath = "/rd-ws"
)

// DaemonArgs captures legacy daemon.env flags solely for pre-flight duplicate-port validation
// and one-time non-destructive migration to tunnels.yaml (`rd migrate`).
type DaemonArgs struct {
	Listen     string
	ListenWSS  string
	ListenQUIC string
	Connect    []string
	Stealth    string
	ExtraArgs  []string
}

type listenBindEntry struct {
	flag  string
	proto string
	addr  string
	port  int
}

func collectDaemonListenBinds(d DaemonArgs) ([]listenBindEntry, error) {
	var entries []listenBindEntry
	add := func(flag, proto, raw string) error {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return nil
		}
		if strings.Contains(raw, "://") {
			u, err := url.Parse(raw)
			if err != nil || u.Host == "" {
				return fmt.Errorf("invalid %s address %q", flag, raw)
			}
			raw = u.Host
		} else if idx := strings.IndexByte(raw, '/'); idx > 0 {
			raw = raw[:idx]
		}
		host, portStr, err := net.SplitHostPort(raw)
		if err != nil {
			return fmt.Errorf("invalid %s address %q (expected host:port): %w", flag, raw, err)
		}
		port, err := strconv.Atoi(portStr)
		if err != nil || port < 1 || port > 65535 {
			return fmt.Errorf("invalid %s port %q (must be 1-65535)", flag, portStr)
		}
		entries = append(entries, listenBindEntry{
			flag:  flag,
			proto: proto,
			addr:  net.JoinHostPort(host, strconv.Itoa(port)),
			port:  port,
		})
		return nil
	}
	if err := add("--listen", "tcp", d.Listen); err != nil {
		return nil, err
	}
	if err := add("--listen-wss", "tcp", d.ListenWSS); err != nil {
		return nil, err
	}
	if err := add("--listen-quic", "udp", d.ListenQUIC); err != nil {
		return nil, err
	}
	for i := 0; i < len(d.ExtraArgs); i++ {
		tok := d.ExtraArgs[i]
		name, val, hasEq := tok, "", false
		if eq := strings.IndexByte(tok, '='); eq > 0 && strings.HasPrefix(tok, "-") {
			name, val, hasEq = tok[:eq], tok[eq+1:], true
		}
		var proto string
		switch name {
		case "--listen-h2", "-listen-h2", "--listen-split-http", "-listen-split-http":
			proto = "tcp"
		case "--listen-udp-obfs", "-listen-udp-obfs", "--listen-asymmetric", "-listen-asymmetric":
			proto = "udp"
		default:
			continue
		}
		if !hasEq && i+1 < len(d.ExtraArgs) {
			i++
			val = d.ExtraArgs[i]
		}
		if err := add(name, proto, val); err != nil {
			return nil, err
		}
	}
	return entries, nil
}

// ValidateDaemonArgsPorts hard-rejects invalid listen binds and duplicate TCP/UDP ports.
func ValidateDaemonArgsPorts(d DaemonArgs) error {
	if strings.TrimSpace(d.Listen) == "" && strings.TrimSpace(d.ListenWSS) == "" &&
		strings.TrimSpace(d.ListenQUIC) == "" && len(d.Connect) == 0 {
		return fmt.Errorf("at least one listener or --connect endpoint must be configured")
	}
	binds, err := collectDaemonListenBinds(d)
	if err != nil {
		return err
	}
	seen := make(map[string]listenBindEntry, len(binds))
	for _, b := range binds {
		key := fmt.Sprintf("%s:%d", b.proto, b.port)
		if prev, exists := seen[key]; exists {
			return fmt.Errorf("port conflict: %s and %s cannot both bind %s/%d (use separate ports, e.g. %d and %d)",
				prev.flag, b.flag, strings.ToUpper(b.proto), b.port, DefaultReverseTCPPort, DefaultReverseWSSPort)
		}
		seen[key] = b
	}
	return nil
}

// ProbeLocalBindAvailability verifies whether configured listen ports are free on this host.
func ProbeLocalBindAvailability(d DaemonArgs) []string {
	binds, err := collectDaemonListenBinds(d)
	if err != nil {
		return []string{err.Error()}
	}
	var conflicts []string
	for _, b := range binds {
		if b.proto == "tcp" {
			ln, lerr := net.Listen("tcp", b.addr)
			if lerr != nil {
				conflicts = append(conflicts, fmt.Sprintf("%s (%s/%d): %v", b.flag, strings.ToUpper(b.proto), b.port, lerr))
				continue
			}
			_ = ln.Close()
		} else {
			pc, lerr := net.ListenPacket("udp", b.addr)
			if lerr != nil {
				conflicts = append(conflicts, fmt.Sprintf("%s (%s/%d): %v", b.flag, strings.ToUpper(b.proto), b.port, lerr))
				continue
			}
			_ = pc.Close()
		}
	}
	return conflicts
}

// ProbeEndpointPortFree checks whether a single host:port for proto ("tcp" or "udp") can be bound.
func ProbeEndpointPortFree(proto, addr string) error {
	if proto == "udp" {
		pc, err := net.ListenPacket("udp", addr)
		if err != nil {
			return err
		}
		return pc.Close()
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	return ln.Close()
}

// BuildRoleAwareDaemonArgs builds collision-free legacy args (retained for preflight tests).
func BuildRoleAwareDaemonArgs(mode, role, peerIP string, tcpPort, wssPort, quicPort int, prev DaemonArgs) (DaemonArgs, error) {
	mode = strings.ToLower(strings.TrimSpace(mode))
	role = strings.ToLower(strings.TrimSpace(role))
	if mode != "reverse" && mode != "direct" {
		return prev, fmt.Errorf("mode must be 'reverse' or 'direct' (got %q)", mode)
	}
	if role != "primary" && role != "secondary" {
		return prev, fmt.Errorf("role must be 'primary' or 'secondary' (got %q)", role)
	}
	if tcpPort <= 0 {
		tcpPort = DefaultReverseTCPPort
	}
	if wssPort <= 0 {
		wssPort = DefaultReverseWSSPort
	}
	if tcpPort == wssPort {
		return prev, fmt.Errorf("tcp-tls and wss-tls must use different ports (both were %d)", tcpPort)
	}
	if quicPort < 0 || quicPort > 65535 {
		return prev, fmt.Errorf("invalid QUIC port %d (must be 0 to skip, or 1-65535)", quicPort)
	}
	out := prev
	out.Listen, out.ListenWSS, out.ListenQUIC, out.Connect = "", "", "", nil
	if (mode == "reverse" && role == "primary") || (mode == "direct" && role == "secondary") {
		out.Listen = fmt.Sprintf("0.0.0.0:%d", tcpPort)
		out.ListenWSS = fmt.Sprintf("0.0.0.0:%d%s", wssPort, DefaultReverseWSSPath)
		if quicPort > 0 {
			out.ListenQUIC = fmt.Sprintf("0.0.0.0:%d", quicPort)
		}
		if err := ValidateDaemonArgsPorts(out); err != nil {
			return prev, err
		}
		return out, nil
	}
	host := strings.TrimSpace(peerIP)
	if host == "" {
		return prev, errors.New("remote peer IP is required for connector mode")
	}
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		host = "[" + host + "]"
	}
	out.Connect = []string{
		fmt.Sprintf("%s:%d", host, tcpPort),
		fmt.Sprintf("wss://%s:%d%s", host, wssPort, DefaultReverseWSSPath),
	}
	if quicPort > 0 {
		out.Connect = append(out.Connect, fmt.Sprintf("quic://%s:%d", host, quicPort))
	}
	return out, nil
}

// ParseEnvFile parses simple KEY=VALUE lines without shell evaluation.
func ParseEnvFile(path string) (map[string]string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string)
	for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		t = strings.TrimSpace(strings.TrimPrefix(t, "export "))
		eq := strings.IndexByte(t, '=')
		if eq <= 0 {
			continue
		}
		k := strings.TrimSpace(t[:eq])
		v := strings.TrimSpace(t[eq+1:])
		if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
			v = v[1 : len(v)-1]
		}
		out[k] = v
	}
	return out, nil
}

// ParseDaemonArgs parses listen/connect flags from RAAH_DARO_ARGS for migration only.
func ParseDaemonArgs(raw string) DaemonArgs {
	var out DaemonArgs
	tokens := strings.Fields(raw)
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		name, val, hasEq := tok, "", false
		if eq := strings.IndexByte(tok, '='); eq > 0 && strings.HasPrefix(tok, "-") {
			name, val, hasEq = tok[:eq], tok[eq+1:], true
		}
		next := func() (string, bool) {
			if hasEq {
				return val, true
			}
			if i+1 < len(tokens) {
				i++
				return tokens[i], true
			}
			return "", false
		}
		switch name {
		case "--listen", "-listen":
			if v, ok := next(); ok {
				out.Listen = v
			}
		case "--listen-wss", "-listen-wss":
			if v, ok := next(); ok {
				out.ListenWSS = v
			}
		case "--listen-quic", "-listen-quic":
			if v, ok := next(); ok {
				out.ListenQUIC = v
			}
		case "--connect", "-connect":
			if v, ok := next(); ok {
				for _, part := range strings.Split(v, ",") {
					if p := strings.TrimSpace(part); p != "" {
						out.Connect = append(out.Connect, p)
					}
				}
			}
		}
	}
	return out
}

// MigrateLegacyDaemonEnv converts an existing legacy daemon.env into a clean tunnels.yaml
// profile without modifying or deleting daemon.env.
func MigrateLegacyDaemonEnv(dataDir, envPath string) (tunnels.Profile, bool, error) {
	tunnelsPath := filepath.Join(dataDir, "tunnels.yaml")
	if _, err := os.Stat(tunnelsPath); err == nil {
		return tunnels.Profile{}, false, nil
	}
	envMap, err := ParseEnvFile(envPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return tunnels.Profile{}, false, nil
		}
		return tunnels.Profile{}, false, err
	}
	rawArgs := strings.TrimSpace(envMap["RAAH_DARO_ARGS"])
	if rawArgs == "" {
		return tunnels.Profile{}, false, nil
	}
	da := ParseDaemonArgs(rawArgs)
	role := "primary"
	if id, iErr := store.LoadIdentity(dataDir); iErr == nil && id != nil && id.Role != "" {
		role = id.Role
	}
	peerID := "pending-peer"
	if ps, pErr := peer.NewStore(dataDir); pErr == nil {
		if peers := ps.ListPeers(); len(peers) > 0 && peers[0].NodeID != "" {
			peerID = peers[0].NodeID
		}
	}
	var direction, endpoint string
	switch {
	case len(da.Connect) > 0:
		endpoint = da.Connect[0]
		if role == "secondary" {
			direction = "reverse"
		} else {
			direction = "direct"
		}
	case da.Listen != "":
		endpoint = da.Listen
		direction = mapRoleDir(role)
	case da.ListenWSS != "":
		ep := da.ListenWSS
		if !strings.Contains(ep, "://") {
			ep = "wss://" + ep
		}
		endpoint, direction = ep, mapRoleDir(role)
	case da.ListenQUIC != "":
		ep := da.ListenQUIC
		if !strings.Contains(ep, "://") {
			ep = "quic://" + ep
		}
		endpoint, direction = ep, mapRoleDir(role)
	default:
		return tunnels.Profile{}, false, nil
	}
	on := true
	p := tunnels.Profile{
		Name:      "migrated",
		Peer:      peerID,
		Enabled:   &on,
		Direction: direction,
		Endpoint:  endpoint,
		CarryUDP:  true,
		Preset:    "balance",
	}
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return tunnels.Profile{}, false, err
	}
	f, _, _, err := tunnels.ReadProfiles(tunnelsPath)
	if err != nil {
		return tunnels.Profile{}, false, fmt.Errorf("read tunnels.yaml: %w", err)
	}
	f.Tunnels = append(f.Tunnels, p)
	if err := tunnels.SaveAtomic(tunnelsPath, f); err != nil {
		return tunnels.Profile{}, false, fmt.Errorf("write migrated profile: %w", err)
	}
	return p, true, nil
}

func mapRoleDir(role string) string {
	if role == "primary" {
		return "reverse"
	}
	return "direct"
}

// ServiceRunner abstracts systemd/init control for testable menu operations.
type ServiceRunner interface {
	Available() bool
	IsActive(unit string) string
	IsEnabled(unit string) string
	Control(action, unit string) error
	JournalTail(unit string, lines int) (string, error)
}

// SystemdRunner invokes systemctl and journalctl on Linux hosts.
type SystemdRunner struct {
	Timeout time.Duration
}

func (s SystemdRunner) Available() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	_, err := exec.LookPath("systemctl")
	return err == nil
}

func (s SystemdRunner) timeout() time.Duration {
	if s.Timeout > 0 {
		return s.Timeout
	}
	return 15 * time.Second
}

func (s SystemdRunner) IsActive(unit string) string {
	if !s.Available() {
		return "unavailable"
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.timeout())
	defer cancel()
	out, _ := exec.CommandContext(ctx, "systemctl", "is-active", unit).Output()
	if st := strings.TrimSpace(string(out)); st != "" {
		return st
	}
	return "unknown"
}

func (s SystemdRunner) IsEnabled(unit string) string {
	if !s.Available() {
		return "unavailable"
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.timeout())
	defer cancel()
	out, _ := exec.CommandContext(ctx, "systemctl", "is-enabled", unit).Output()
	if st := strings.TrimSpace(string(out)); st != "" {
		return st
	}
	return "disabled"
}

func (s SystemdRunner) Control(action, unit string) error {
	if !s.Available() {
		return errors.New("systemctl is not available on this host")
	}
	switch action {
	case "start", "stop", "restart", "enable", "disable":
	case "daemon-reload":
		ctx, cancel := context.WithTimeout(context.Background(), s.timeout())
		defer cancel()
		if out, err := exec.CommandContext(ctx, "systemctl", "daemon-reload").CombinedOutput(); err != nil {
			return fmt.Errorf("systemctl daemon-reload: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		return nil
	default:
		return fmt.Errorf("unsupported systemd action %q", action)
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.timeout())
	defer cancel()
	var buf bytes.Buffer
	cmd := exec.CommandContext(ctx, "systemctl", action, unit)
	cmd.Stdout, cmd.Stderr = &buf, &buf
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(buf.String()); msg != "" {
			return fmt.Errorf("systemctl %s %s: %v (%s)", action, unit, err, msg)
		}
		return fmt.Errorf("systemctl %s %s: %w", action, unit, err)
	}
	return nil
}

func (s SystemdRunner) JournalTail(unit string, lines int) (string, error) {
	if runtime.GOOS != "linux" {
		return "", errors.New("journalctl is only supported on Linux")
	}
	if _, err := exec.LookPath("journalctl"); err != nil {
		return "", errors.New("journalctl is not installed on this host")
	}
	if lines <= 0 {
		lines = 40
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.timeout())
	defer cancel()
	out, err := exec.CommandContext(ctx, "journalctl", "-u", unit, "-n", strconv.Itoa(lines), "--no-pager").CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("journalctl -u %s: %w", unit, err)
	}
	return string(out), nil
}

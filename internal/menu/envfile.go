package menu

import (
	"bytes"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"raah-daro/internal/forwarder"
)

const (
	DefaultSystemDataDir        = "/var/lib/raah-daro"
	DefaultDaemonEnvPath        = "/etc/raah-daro/daemon.env"
	DefaultPanelEnvPath         = "/etc/raah-daro/panel.env"
	DefaultDaemonService        = "raah-daro"
	DefaultPanelService         = "raah-daro-panel"
	DefaultBotService           = "raah-daro-bot"
	DefaultEnvFileMode   uint32 = 0640
)

// DaemonArgs represents parsed tunnel flags stored inside RAAH_DARO_ARGS in daemon.env.
type DaemonArgs struct {
	Listen         string
	ListenWSS      string
	ListenQUIC     string
	Connect        []string
	Stealth        string
	TLSFingerprint string
	SNI            string
	TLSFragment    string
	TLSFragDelay   string
	WSSHost        string
	WSSDecoyTitle  string
	PerfProfile    string
	PoolSize       int
	MaxWarmPaths   int
	ExtraArgs      []string
}

// ParseEnvFile parses simple KEY=VALUE lines from an environment file without shell evaluation.
func ParseEnvFile(path string) (map[string]string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string)
	for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "export ") {
			trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "export "))
		}
		eq := strings.IndexByte(trimmed, '=')
		if eq <= 0 {
			continue
		}
		key := strings.TrimSpace(trimmed[:eq])
		val := strings.TrimSpace(trimmed[eq+1:])
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		}
		out[key] = val
	}
	return out, nil
}

// SaveEnvFile atomically writes KEY=VALUE entries with a single .bak backup (preserving mode and root:raah-daro group).
func SaveEnvFile(path, headerComment, groupName string, mode os.FileMode, values map[string]string, orderedKeys []string) (string, error) {
	if mode == 0 {
		mode = 0640
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0750); err != nil {
		return "", fmt.Errorf("failed to create env directory %s: %w", dir, err)
	}
	chownRootServiceGroup(dir, groupName)

	var seen = make(map[string]bool)
	var keys []string
	for _, k := range orderedKeys {
		if _, ok := values[k]; ok && !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	var rest []string
	for k := range values {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	keys = append(keys, rest...)

	var buf bytes.Buffer
	if strings.TrimSpace(headerComment) != "" {
		for _, line := range strings.Split(strings.TrimSpace(headerComment), "\n") {
			fmt.Fprintf(&buf, "# %s\n", strings.TrimLeft(line, "# "))
		}
	}
	for _, k := range keys {
		fmt.Fprintf(&buf, "%s=%s\n", k, values[k])
	}
	data := buf.Bytes()

	var backupPath string
	if existing, err := os.ReadFile(path); err == nil && !bytes.Equal(existing, data) {
		backupPath = path + ".bak"
		if werr := os.WriteFile(backupPath, existing, mode); werr != nil {
			return "", fmt.Errorf("failed to create env backup %s: %w", backupPath, werr)
		}
		_ = os.Chmod(backupPath, mode)
		chownRootServiceGroup(backupPath, groupName)
	}

	tmpPath := path + ".tmp"
	if err := os.WriteFile(tmpPath, data, mode); err != nil {
		return "", fmt.Errorf("failed to write temp env file: %w", err)
	}
	_ = os.Chmod(tmpPath, mode)
	chownRootServiceGroup(tmpPath, groupName)
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("failed to commit env file %s: %w", path, err)
	}
	_ = os.Chmod(path, mode)
	chownRootServiceGroup(path, groupName)
	return backupPath, nil
}

// ParseDaemonArgs extracts typed daemon arguments from RAAH_DARO_ARGS while preserving unknown flags.
func ParseDaemonArgs(raw string) DaemonArgs {
	out := DaemonArgs{
		Stealth:        "off",
		TLSFingerprint: "off",
		PerfProfile:    "balanced",
		PoolSize:       1,
		MaxWarmPaths:   4,
	}
	tokens := splitArgsRespectingQuotes(raw)
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		name := tok
		var val string
		hasEq := false
		if eq := strings.IndexByte(tok, '='); eq > 0 && strings.HasPrefix(tok, "-") {
			name = tok[:eq]
			val = tok[eq+1:]
			hasEq = true
		}

		nextVal := func() (string, bool) {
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
			if v, ok := nextVal(); ok {
				out.Listen = v
			}
		case "--listen-wss", "-listen-wss":
			if v, ok := nextVal(); ok {
				out.ListenWSS = v
			}
		case "--listen-quic", "-listen-quic":
			if v, ok := nextVal(); ok {
				out.ListenQUIC = strings.TrimSpace(v)
			}
		case "--connect", "-connect":
			if v, ok := nextVal(); ok {
				for _, part := range strings.Split(v, ",") {
					p := strings.TrimSpace(part)
					if p != "" {
						out.Connect = append(out.Connect, p)
					}
				}
			}
		case "--stealth", "-stealth":
			if v, ok := nextVal(); ok && strings.TrimSpace(v) != "" {
				out.Stealth = strings.TrimSpace(v)
			}
		case "--tls-fingerprint", "-tls-fingerprint":
			if v, ok := nextVal(); ok && strings.TrimSpace(v) != "" {
				out.TLSFingerprint = strings.ToLower(strings.TrimSpace(v))
			}
		case "--perf-profile", "-perf-profile":
			if v, ok := nextVal(); ok && strings.TrimSpace(v) != "" {
				out.PerfProfile = strings.ToLower(strings.TrimSpace(v))
			}
		case "--pool-size", "-pool-size":
			if v, ok := nextVal(); ok {
				if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 0 {
					if n > 16 {
						n = 16
					}
					out.PoolSize = n
				}
			}
		case "--sni", "-sni":
			if v, ok := nextVal(); ok {
				out.SNI = v
			}
		case "--tls-fragment", "-tls-fragment":
			if v, ok := nextVal(); ok {
				out.TLSFragment = v
			}
		case "--tls-fragment-delay", "-tls-fragment-delay":
			if v, ok := nextVal(); ok {
				out.TLSFragDelay = v
			}
		case "--wss-host", "-wss-host":
			if v, ok := nextVal(); ok {
				out.WSSHost = v
			}
		case "--wss-decoy-title", "-wss-decoy-title":
			if v, ok := nextVal(); ok {
				out.WSSDecoyTitle = v
			}
		case "--max-warm-paths", "-max-warm-paths":
			if v, ok := nextVal(); ok {
				if n, err := strconv.Atoi(v); err == nil && n > 0 {
					out.MaxWarmPaths = n
				}
			}
		default:
			if hasEq {
				out.ExtraArgs = append(out.ExtraArgs, tok)
			} else {
				out.ExtraArgs = append(out.ExtraArgs, tok)
				if strings.HasPrefix(tok, "-") && i+1 < len(tokens) && !strings.HasPrefix(tokens[i+1], "-") {
					i++
					out.ExtraArgs = append(out.ExtraArgs, tokens[i])
				}
			}
		}
	}
	return out
}

// FormatDaemonArgs renders typed daemon arguments cleanly for systemd EnvironmentFile consumption.
func FormatDaemonArgs(d DaemonArgs) string {
	var parts []string
	if strings.TrimSpace(d.Listen) != "" {
		parts = append(parts, "--listen", strings.TrimSpace(d.Listen))
	}
	if strings.TrimSpace(d.ListenWSS) != "" {
		parts = append(parts, "--listen-wss", strings.TrimSpace(d.ListenWSS))
	}
	if strings.TrimSpace(d.ListenQUIC) != "" {
		parts = append(parts, "--listen-quic", strings.TrimSpace(d.ListenQUIC))
	}
	if len(d.Connect) > 0 {
		var clean []string
		for _, c := range d.Connect {
			if t := strings.TrimSpace(c); t != "" {
				clean = append(clean, t)
			}
		}
		if len(clean) > 0 {
			parts = append(parts, "--connect", strings.Join(clean, ","))
		}
	}
	if st := strings.TrimSpace(d.Stealth); st != "" && st != "off" {
		parts = append(parts, "--stealth", st)
	}
	if fp := strings.ToLower(strings.TrimSpace(d.TLSFingerprint)); fp != "" && fp != "off" {
		parts = append(parts, "--tls-fingerprint", fp)
	}
	if strings.TrimSpace(d.WSSDecoyTitle) != "" {
		parts = append(parts, "--wss-decoy-title", quoteArgIfNeeded(d.WSSDecoyTitle))
	}
	if strings.TrimSpace(d.SNI) != "" {
		parts = append(parts, "--sni", strings.TrimSpace(d.SNI))
	}
	if strings.TrimSpace(d.WSSHost) != "" {
		parts = append(parts, "--wss-host", strings.TrimSpace(d.WSSHost))
	}
	if strings.TrimSpace(d.TLSFragment) != "" && strings.ToLower(strings.TrimSpace(d.TLSFragment)) != "off" {
		parts = append(parts, "--tls-fragment", strings.TrimSpace(d.TLSFragment))
	}
	if strings.TrimSpace(d.TLSFragDelay) != "" {
		parts = append(parts, "--tls-fragment-delay", strings.TrimSpace(d.TLSFragDelay))
	}
	if prof := strings.ToLower(strings.TrimSpace(d.PerfProfile)); prof != "" && prof != "balanced" {
		parts = append(parts, "--perf-profile", prof)
	}
	if d.PoolSize > 1 {
		ps := d.PoolSize
		if ps > 16 {
			ps = 16
		}
		parts = append(parts, "--pool-size", strconv.Itoa(ps))
	}
	if d.MaxWarmPaths > 0 {
		parts = append(parts, "--max-warm-paths", strconv.Itoa(d.MaxWarmPaths))
	}
	for _, ex := range d.ExtraArgs {
		parts = append(parts, quoteArgIfNeeded(ex))
	}
	return strings.Join(parts, " ")
}

func quoteArgIfNeeded(s string) string {
	s = strings.TrimSpace(s)
	if strings.ContainsAny(s, " \t") && !strings.HasPrefix(s, `"`) {
		return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
	}
	return s
}

func splitArgsRespectingQuotes(raw string) []string {
	var args []string
	var cur strings.Builder
	var quote byte
	inTok := false
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			} else {
				cur.WriteByte(c)
			}
			continue
		}
		switch c {
		case '"', '\'':
			quote = c
			inTok = true
		case ' ', '\t', '\n', '\r':
			if inTok {
				args = append(args, cur.String())
				cur.Reset()
				inTok = false
			}
		default:
			cur.WriteByte(c)
			inTok = true
		}
	}
	if inTok {
		args = append(args, cur.String())
	}
	return args
}

// PortHint describes one recommended firewall port derived read-only from configuration.
type PortHint struct {
	Proto string
	Port  string
	Label string
}

// BuildFirewallHints inspects daemon args and port mapping rules (strictly read-only)
// to derive human-approved firewall rules without modifying host iptables/ufw.
func BuildFirewallHints(d DaemonArgs, rules []*forwarder.MappingRule) []PortHint {
	var hints []PortHint
	seen := make(map[string]bool)
	add := func(proto, port, label string) {
		if port == "" {
			return
		}
		k := proto + "/" + port
		if seen[k] {
			return
		}
		seen[k] = true
		hints = append(hints, PortHint{Proto: proto, Port: port, Label: label})
	}

	if p := extractPortFromEndpoint(d.Listen); p != "" {
		add("tcp", p, "Raah-Daro mTLS TCP session listener")
	}
	if p := extractPortFromEndpoint(d.ListenWSS); p != "" {
		add("tcp", p, "Raah-Daro WSS+TLS listener")
	}
	if p := extractPortFromEndpoint(d.ListenQUIC); p != "" {
		add("udp", p, "Raah-Daro QUIC mTLS listener")
	}
	for _, r := range rules {
		if r == nil || !r.Enabled {
			continue
		}
		host, port, err := net.SplitHostPort(r.ListenAddr)
		if err != nil || port == "" {
			continue
		}
		// Loopback-only bindings do not need public firewall openings.
		if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil && ip.IsLoopback() {
			continue
		}
		proto := strings.ToLower(strings.TrimSpace(r.Protocol))
		if proto == "" {
			proto = "tcp"
		}
		add(proto, port, fmt.Sprintf("Port mapping %s -> %s", r.ID, r.TargetAddr))
	}
	return hints
}

func extractPortFromEndpoint(ep string) string {
	ep = strings.TrimSpace(ep)
	if ep == "" {
		return ""
	}
	if strings.Contains(ep, "://") {
		if u, err := url.Parse(ep); err == nil && u.Host != "" {
			if _, p, serr := net.SplitHostPort(u.Host); serr == nil {
				return p
			}
		}
	}
	if idx := strings.IndexByte(ep, '/'); idx > 0 {
		ep = ep[:idx]
	}
	if _, p, err := net.SplitHostPort(ep); err == nil {
		return p
	}
	return ""
}

// BBRHintSnippet returns the print-only kernel BBR sysctl snippet recommended by Raah-Daro.
func BBRHintSnippet() string {
	return strings.TrimSpace(`
# Optional TCP BBR + FQ tuning (save to /etc/sysctl.d/99-zz-raah-daro-bbr.conf and run: sysctl --system)
net.core.default_qdisc = fq
net.ipv4.tcp_congestion_control = bbr
net.core.rmem_max = 16777216
net.core.wmem_max = 16777216
net.ipv4.tcp_rmem = 4096 87380 16777216
net.ipv4.tcp_wmem = 4096 65536 16777216
`)
}

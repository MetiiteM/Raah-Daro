package nginx

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"raah-daro/internal/logs"
)

const (
	// DefaultOutPath writes an isolated snippet in conf.d without ever altering main /etc/nginx/nginx.conf.
	DefaultOutPath = "/etc/nginx/conf.d/raah-daro.conf"
	// DefaultWSPath matches Raah-Daro's default WebSocket carrier path.
	DefaultWSPath = "/ws"
	// DefaultTunnelUpstream points to a local Raah-Daro listener backend.
	DefaultTunnelUpstream = "127.0.0.1:9443"
	// DefaultTestCmd validates Nginx configuration syntax before keeping changes.
	DefaultTestCmd = "nginx -t"
	// DefaultReloadCmd gracefully reloads Nginx only when explicitly requested by operator.
	DefaultReloadCmd = "nginx -s reload"
)

var (
	reServerNameToken = regexp.MustCompile(`^[A-Za-z0-9._*-]+$`)
	reSafePath        = regexp.MustCompile(`^/[A-Za-z0-9._~!$&'()*+,;=:@/-]*$`)
)

// Config defines parameters for an isolated Nginx conf.d server/location snippet.
type Config struct {
	OutPath        string `json:"out_path"`
	Mode           string `json:"mode"` // "server" (default) or "location"
	ServerName     string `json:"server_name"`
	ListenPort     int    `json:"listen_port"`
	ListenIPv6     bool   `json:"listen_ipv6"`
	SSLCert        string `json:"ssl_cert,omitempty"`
	SSLKey         string `json:"ssl_key,omitempty"`
	WSPath         string `json:"ws_path"`
	TunnelUpstream string `json:"tunnel_upstream"`
	PanelUpstream  string `json:"panel_upstream,omitempty"`
	PanelLocation  string `json:"panel_location,omitempty"`
	DecoyRoot      string `json:"decoy_root,omitempty"`
	DecoyUpstream  string `json:"decoy_upstream,omitempty"`
	DecoyTitle     string `json:"decoy_title,omitempty"`
}

// PlanResult describes the validated Nginx snippet preview and explicit caveats before writing.
type PlanResult struct {
	Config         Config   `json:"config"`
	OutPath        string   `json:"out_path"`
	BackupPath     string   `json:"backup_path"`
	ExistingExists bool     `json:"existing_exists"`
	ExistingSHA256 string   `json:"existing_sha256,omitempty"`
	RenderedSHA256 string   `json:"rendered_sha256"`
	Snippet        string   `json:"snippet"`
	Warnings       []string `json:"warnings"`
	UDPCaveat      string   `json:"udp_quic_caveat"`
}

// ApplyOptions controls transactional Nginx snippet deployment and rollback behavior.
type ApplyOptions struct {
	Config    Config
	DryRun    bool
	Reload    bool
	TestCmd   string
	ReloadCmd string
	Timeout   time.Duration
}

// ApplyResult captures exact files written, validation output, and rollback outcome.
type ApplyResult struct {
	Status          string   `json:"status"` // "dry_run", "applied", "rolled_back"
	OutPath         string   `json:"out_path"`
	BackupPath      string   `json:"backup_path,omitempty"`
	HadPrevious     bool     `json:"had_previous"`
	PreviousSHA256  string   `json:"previous_sha256,omitempty"`
	ActiveSHA256    string   `json:"active_sha256,omitempty"`
	TestCmd         string   `json:"test_cmd,omitempty"`
	TestPassed      bool     `json:"test_passed"`
	ReloadRequested bool     `json:"reload_requested"`
	ReloadRan       bool     `json:"reload_ran"`
	RolledBack      bool     `json:"rolled_back"`
	RollbackReason  string   `json:"rollback_reason,omitempty"`
	CommandOutput   string   `json:"command_output,omitempty"`
	Warnings        []string `json:"warnings,omitempty"`
}

// RollbackResult describes manual restoration from an Nginx snippet .bak file.
type RollbackResult struct {
	OutPath        string `json:"out_path"`
	BackupPath     string `json:"backup_path"`
	RestoredSHA256 string `json:"restored_sha256"`
	TestPassed     bool   `json:"test_passed"`
	ReloadRan      bool   `json:"reload_ran"`
	CommandOutput  string `json:"command_output,omitempty"`
}

func validateSafeToken(name, val string) error {
	if strings.ContainsAny(val, ";{}\"'\\\r\n\t\x00") {
		return fmt.Errorf("%s contains forbidden Nginx syntax/control characters", name)
	}
	return nil
}

func normalizeUpstream(name, raw string, defaultScheme string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	if err := validateSafeToken(name, s); err != nil {
		return "", err
	}
	if strings.ContainsAny(s, " ") {
		return "", fmt.Errorf("%s cannot contain whitespace", name)
	}
	if !strings.Contains(s, "://") {
		if _, _, err := net.SplitHostPort(s); err != nil {
			return "", fmt.Errorf("invalid %s address %q (expected host:port or URL): %w", name, raw, err)
		}
		return defaultScheme + "://" + s, nil
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("invalid %s URL %q (expected http:// or https://)", name, raw)
	}
	return strings.TrimRight(s, "/"), nil
}

// Normalized validates and applies defaults to Config.
func (c Config) Normalized() (Config, error) {
	out := c
	out.OutPath = strings.TrimSpace(out.OutPath)
	if out.OutPath == "" {
		out.OutPath = DefaultOutPath
	}
	if strings.EqualFold(filepath.Base(out.OutPath), "nginx.conf") {
		return Config{}, fmt.Errorf("refusing to write directly to main %s; specify an isolated snippet path such as %s", out.OutPath, DefaultOutPath)
	}

	out.Mode = strings.ToLower(strings.TrimSpace(out.Mode))
	if out.Mode == "" {
		out.Mode = "server"
	}
	if out.Mode != "server" && out.Mode != "location" {
		return Config{}, fmt.Errorf("invalid nginx snippet mode %q (expected server|location)", out.Mode)
	}

	out.ServerName = strings.TrimSpace(out.ServerName)
	if out.ServerName == "" {
		out.ServerName = "_"
	}
	if err := validateSafeToken("server_name", out.ServerName); err != nil {
		return Config{}, err
	}
	for _, tok := range strings.Fields(out.ServerName) {
		if !reServerNameToken.MatchString(tok) {
			return Config{}, fmt.Errorf("invalid server_name token %q", tok)
		}
	}

	out.SSLCert = strings.TrimSpace(out.SSLCert)
	out.SSLKey = strings.TrimSpace(out.SSLKey)
	if (out.SSLCert == "") != (out.SSLKey == "") {
		return Config{}, errors.New("--ssl-cert and --ssl-key must both be provided together")
	}
	if out.SSLCert != "" {
		if err := validateSafeToken("ssl_cert", out.SSLCert); err != nil {
			return Config{}, err
		}
		if err := validateSafeToken("ssl_key", out.SSLKey); err != nil {
			return Config{}, err
		}
	}

	if out.ListenPort == 0 {
		if out.SSLCert != "" {
			out.ListenPort = 443
		} else {
			out.ListenPort = 80
		}
	}
	if out.ListenPort < 1 || out.ListenPort > 65535 {
		return Config{}, fmt.Errorf("listen_port %d out of valid range (1-65535)", out.ListenPort)
	}

	out.WSPath = strings.TrimSpace(out.WSPath)
	if out.WSPath == "" {
		out.WSPath = DefaultWSPath
	}
	if err := validateSafeToken("ws_path", out.WSPath); err != nil {
		return Config{}, err
	}
	if !strings.HasPrefix(out.WSPath, "/") || strings.Contains(out.WSPath, "..") || strings.ContainsAny(out.WSPath, " ?#") {
		return Config{}, fmt.Errorf("invalid ws_path %q (must start with / and contain no spaces or '..')", out.WSPath)
	}
	if !reSafePath.MatchString(out.WSPath) {
		return Config{}, fmt.Errorf("invalid characters in ws_path %q", out.WSPath)
	}

	if strings.TrimSpace(out.TunnelUpstream) == "" {
		out.TunnelUpstream = DefaultTunnelUpstream
	}
	normTunnel, err := normalizeUpstream("tunnel_upstream", out.TunnelUpstream, "https")
	if err != nil {
		return Config{}, err
	}
	out.TunnelUpstream = normTunnel

	out.PanelUpstream = strings.TrimSpace(out.PanelUpstream)
	if out.PanelUpstream != "" {
		normPanel, err := normalizeUpstream("panel_upstream", out.PanelUpstream, "http")
		if err != nil {
			return Config{}, err
		}
		out.PanelUpstream = normPanel
	}
	out.PanelLocation = strings.TrimSpace(out.PanelLocation)
	if out.PanelLocation == "" {
		out.PanelLocation = "/raah-daro-panel/"
	}
	if err := validateSafeToken("panel_location", out.PanelLocation); err != nil {
		return Config{}, err
	}
	if !strings.HasPrefix(out.PanelLocation, "/") || strings.Contains(out.PanelLocation, "..") || strings.ContainsAny(out.PanelLocation, " ?#") {
		return Config{}, fmt.Errorf("invalid panel_location %q", out.PanelLocation)
	}

	out.DecoyRoot = strings.TrimSpace(out.DecoyRoot)
	if out.DecoyRoot != "" {
		if err := validateSafeToken("decoy_root", out.DecoyRoot); err != nil {
			return Config{}, err
		}
		if strings.Contains(out.DecoyRoot, "..") {
			return Config{}, errors.New("decoy_root cannot contain '..'")
		}
	}
	out.DecoyUpstream = strings.TrimSpace(out.DecoyUpstream)
	if out.DecoyUpstream != "" {
		normDecoy, err := normalizeUpstream("decoy_upstream", out.DecoyUpstream, "http")
		if err != nil {
			return Config{}, err
		}
		out.DecoyUpstream = normDecoy
	}

	out.DecoyTitle = strings.TrimSpace(out.DecoyTitle)
	if out.DecoyTitle == "" {
		out.DecoyTitle = "Welcome"
	}
	if err := validateSafeToken("decoy_title", out.DecoyTitle); err != nil {
		return Config{}, err
	}

	return out, nil
}

// Plan validates Config, renders an isolated Nginx snippet without writing to disk,
// and reports existing target digest + explicit UDP/QUIC caveats.
func Plan(cfg Config) (*PlanResult, error) {
	norm, err := cfg.Normalized()
	if err != nil {
		return nil, err
	}

	udpCaveat := "Nginx HTTP server {} blocks proxy HTTP/WebSocket over TCP only; raw UDP and QUIC listeners cannot be proxied inside http {} (UDP port mappings run tunneled inside the Raah-Daro WSS stream, while external UDP/QUIC requires direct daemon bind or ngx_stream)."
	warnings := []string{
		udpCaveat,
		"End-to-end mTLS note: HTTP proxy_pass terminates TLS at Nginx. To preserve pinned Ed25519 client certs directly end-to-end without terminating TLS on Nginx, bind Raah-Daro WSS directly or use ngx_stream ssl_preread outside conf.d.",
		"Non-destructive safety: main /etc/nginx/nginx.conf is never modified, and Nginx reload only runs when --reload --yes are explicitly specified.",
	}
	if norm.SSLCert == "" {
		warnings = append(warnings, fmt.Sprintf("HTTP-only snippet on port %d (--ssl-cert/--ssl-key omitted); add TLS certificates for production HTTPS camouflage.", norm.ListenPort))
	}

	snippet := renderSnippet(norm)
	renderedSum := sha256.Sum256([]byte(snippet))

	res := &PlanResult{
		Config:         norm,
		OutPath:        norm.OutPath,
		BackupPath:     norm.OutPath + ".bak",
		RenderedSHA256: hex.EncodeToString(renderedSum[:]),
		Snippet:        snippet,
		Warnings:       warnings,
		UDPCaveat:      udpCaveat,
	}

	if existing, err := os.ReadFile(norm.OutPath); err == nil {
		res.ExistingExists = true
		sum := sha256.Sum256(existing)
		res.ExistingSHA256 = hex.EncodeToString(sum[:])
	}
	return res, nil
}

func renderLocations(cfg Config, indent string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s# Secret WebSocket tunnel location\n", indent)
	fmt.Fprintf(&b, "%slocation = %s {\n", indent, cfg.WSPath)
	fmt.Fprintf(&b, "%s    proxy_pass %s;\n", indent, cfg.TunnelUpstream)
	fmt.Fprintf(&b, "%s    proxy_http_version 1.1;\n", indent)
	fmt.Fprintf(&b, "%s    proxy_set_header Upgrade $http_upgrade;\n", indent)
	fmt.Fprintf(&b, "%s    proxy_set_header Connection \"upgrade\";\n", indent)
	fmt.Fprintf(&b, "%s    proxy_set_header Host $host;\n", indent)
	fmt.Fprintf(&b, "%s    proxy_set_header X-Real-IP $remote_addr;\n", indent)
	fmt.Fprintf(&b, "%s    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;\n", indent)
	fmt.Fprintf(&b, "%s    proxy_read_timeout 3600s;\n", indent)
	fmt.Fprintf(&b, "%s    proxy_send_timeout 3600s;\n", indent)
	fmt.Fprintf(&b, "%s    proxy_buffering off;\n", indent)
	if strings.HasPrefix(cfg.TunnelUpstream, "https://") {
		fmt.Fprintf(&b, "%s    proxy_ssl_server_name on;\n", indent)
		fmt.Fprintf(&b, "%s    proxy_ssl_verify off;\n", indent)
	}
	fmt.Fprintf(&b, "%s}\n", indent)

	if cfg.PanelUpstream != "" {
		fmt.Fprintf(&b, "\n%s# Optional read-only web panel reverse proxy\n", indent)
		fmt.Fprintf(&b, "%slocation %s {\n", indent, cfg.PanelLocation)
		fmt.Fprintf(&b, "%s    proxy_pass %s/;\n", indent, cfg.PanelUpstream)
		fmt.Fprintf(&b, "%s    proxy_http_version 1.1;\n", indent)
		fmt.Fprintf(&b, "%s    proxy_set_header Host $host;\n", indent)
		fmt.Fprintf(&b, "%s    proxy_set_header X-Real-IP $remote_addr;\n", indent)
		fmt.Fprintf(&b, "%s}\n", indent)
	}

	fmt.Fprintf(&b, "\n%s# Default decoy landing path for active probers\n", indent)
	fmt.Fprintf(&b, "%slocation / {\n", indent)
	switch {
	case cfg.DecoyUpstream != "":
		fmt.Fprintf(&b, "%s    proxy_pass %s;\n", indent, cfg.DecoyUpstream)
		fmt.Fprintf(&b, "%s    proxy_http_version 1.1;\n", indent)
		fmt.Fprintf(&b, "%s    proxy_set_header Host $host;\n", indent)
	case cfg.DecoyRoot != "":
		fmt.Fprintf(&b, "%s    root %s;\n", indent, cfg.DecoyRoot)
		fmt.Fprintf(&b, "%s    index index.html index.htm;\n", indent)
		fmt.Fprintf(&b, "%s    try_files $uri $uri/ /index.html;\n", indent)
	default:
		safeTitle := html.EscapeString(cfg.DecoyTitle)
		fmt.Fprintf(&b, "%s    default_type text/html;\n", indent)
		fmt.Fprintf(&b, "%s    return 200 \"<!DOCTYPE html><html><head><meta charset=utf-8><title>%s</title></head><body><h1>%s</h1><p>Service online.</p></body></html>\\n\";\n", indent, safeTitle, safeTitle)
	}
	fmt.Fprintf(&b, "%s}\n", indent)
	return b.String()
}

func renderSnippet(cfg Config) string {
	var b strings.Builder
	b.WriteString("# Managed standalone Nginx conf.d snippet generated by Raah-Daro.\n")
	b.WriteString("# Safe isolation: /etc/nginx/nginx.conf is NEVER modified automatically.\n")
	b.WriteString("# Note on UDP/QUIC: Nginx http {} server blocks proxy HTTP/WebSocket over TCP only.\n")
	b.WriteString("# Tunneled UDP streams ride inside the WSS connection; raw UDP/QUIC cannot use http {} proxy_pass.\n\n")

	if cfg.Mode == "location" {
		b.WriteString(renderLocations(cfg, ""))
		return b.String()
	}

	b.WriteString("server {\n")
	if cfg.SSLCert != "" {
		fmt.Fprintf(&b, "    listen %d ssl;\n", cfg.ListenPort)
		if cfg.ListenIPv6 {
			fmt.Fprintf(&b, "    listen [::]:%d ssl;\n", cfg.ListenPort)
		}
		fmt.Fprintf(&b, "    server_name %s;\n\n", cfg.ServerName)
		fmt.Fprintf(&b, "    ssl_certificate %s;\n", cfg.SSLCert)
		fmt.Fprintf(&b, "    ssl_certificate_key %s;\n", cfg.SSLKey)
		b.WriteString("    ssl_protocols TLSv1.2 TLSv1.3;\n")
		b.WriteString("    ssl_prefer_server_ciphers off;\n\n")
	} else {
		fmt.Fprintf(&b, "    listen %d;\n", cfg.ListenPort)
		if cfg.ListenIPv6 {
			fmt.Fprintf(&b, "    listen [::]:%d;\n", cfg.ListenPort)
		}
		fmt.Fprintf(&b, "    server_name %s;\n\n", cfg.ServerName)
	}

	b.WriteString(renderLocations(cfg, "    "))
	b.WriteString("}\n")
	return b.String()
}

// Apply writes an isolated Nginx snippet atomically, creates a 0600 .bak backup if an existing file exists,
// validates configuration with TestCmd (default "nginx -t"), and AUTOMATICALLY ROLLS BACK if validation or reload fails.
func Apply(opts ApplyOptions) (*ApplyResult, error) {
	plan, err := Plan(opts.Config)
	if err != nil {
		return nil, err
	}

	testCmd := strings.TrimSpace(opts.TestCmd)
	if testCmd == "" {
		testCmd = DefaultTestCmd
	}
	reloadCmd := strings.TrimSpace(opts.ReloadCmd)
	if reloadCmd == "" {
		reloadCmd = DefaultReloadCmd
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}

	res := &ApplyResult{
		OutPath:         plan.OutPath,
		BackupPath:      plan.BackupPath,
		HadPrevious:     plan.ExistingExists,
		PreviousSHA256:  plan.ExistingSHA256,
		TestCmd:         testCmd,
		ReloadRequested: opts.Reload,
		Warnings:        plan.Warnings,
	}

	if opts.DryRun {
		res.Status = "dry_run"
		res.ActiveSHA256 = plan.ExistingSHA256
		return res, nil
	}

	outDir := filepath.Dir(plan.OutPath)
	if err := os.MkdirAll(outDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create nginx snippet directory %s: %w", outDir, err)
	}

	var prevBytes []byte
	if plan.ExistingExists {
		prevBytes, err = os.ReadFile(plan.OutPath)
		if err != nil {
			return nil, fmt.Errorf("failed to read existing nginx config %s: %w", plan.OutPath, err)
		}
		if err := writeFileAtomic(plan.BackupPath, prevBytes, 0600); err != nil {
			return nil, fmt.Errorf("failed to write 0600 nginx backup %s: %w", plan.BackupPath, err)
		}
	}

	if err := writeFileAtomic(plan.OutPath, []byte(plan.Snippet), 0644); err != nil {
		return nil, fmt.Errorf("failed to write nginx snippet %s: %w", plan.OutPath, err)
	}

	rollbackFn := func(reason string) (*ApplyResult, error) {
		res.RolledBack = true
		res.Status = "rolled_back"
		res.RollbackReason = logs.Redact(reason)
		if plan.ExistingExists {
			if rbErr := writeFileAtomic(plan.OutPath, prevBytes, 0644); rbErr != nil {
				return res, fmt.Errorf("%s AND automatic rollback restore to %s failed: %w", res.RollbackReason, plan.OutPath, rbErr)
			}
			res.ActiveSHA256 = plan.ExistingSHA256
		} else {
			if rmErr := os.Remove(plan.OutPath); rmErr != nil && !os.IsNotExist(rmErr) {
				return res, fmt.Errorf("%s AND automatic rollback removal of %s failed: %w", res.RollbackReason, plan.OutPath, rmErr)
			}
			res.ActiveSHA256 = ""
		}
		return res, fmt.Errorf("%s; automatically rolled back %s", res.RollbackReason, plan.OutPath)
	}

	testOut, testErr := runNginxShellHook(testCmd, timeout, plan.OutPath, plan.BackupPath)
	res.CommandOutput = logs.Redact(testOut)
	if testErr != nil {
		return rollbackFn(fmt.Sprintf("nginx validation command (%s) failed: %v", testCmd, testErr))
	}
	res.TestPassed = true

	if opts.Reload {
		reloadOut, reloadErr := runNginxShellHook(reloadCmd, timeout, plan.OutPath, plan.BackupPath)
		if reloadOut != "" {
			if res.CommandOutput != "" {
				res.CommandOutput += "\n"
			}
			res.CommandOutput += logs.Redact(reloadOut)
		}
		res.ReloadRan = true
		if reloadErr != nil {
			return rollbackFn(fmt.Sprintf("nginx reload command (%s) failed: %v", reloadCmd, reloadErr))
		}
	}

	res.Status = "applied"
	res.ActiveSHA256 = plan.RenderedSHA256
	return res, nil
}

// Rollback restores outPath from outPath+".bak" and optionally validates/reloads Nginx.
func Rollback(outPath, testCmd, reloadCmd string, runReload bool, timeout time.Duration) (*RollbackResult, error) {
	outPath = strings.TrimSpace(outPath)
	if outPath == "" {
		outPath = DefaultOutPath
	}
	if strings.EqualFold(filepath.Base(outPath), "nginx.conf") {
		return nil, fmt.Errorf("refusing rollback directly over main %s", outPath)
	}
	if timeout <= 0 {
		timeout = 10 * time.Second
	}

	bakPath := outPath + ".bak"
	bakBytes, err := os.ReadFile(bakPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read nginx backup %s: %w", bakPath, err)
	}
	if err := writeFileAtomic(outPath, bakBytes, 0644); err != nil {
		return nil, fmt.Errorf("failed to restore %s from backup: %w", outPath, err)
	}

	sum := sha256.Sum256(bakBytes)
	res := &RollbackResult{
		OutPath:        outPath,
		BackupPath:     bakPath,
		RestoredSHA256: hex.EncodeToString(sum[:]),
	}

	if strings.TrimSpace(testCmd) == "" {
		testCmd = DefaultTestCmd
	}
	tOut, tErr := runNginxShellHook(testCmd, timeout, outPath, bakPath)
	res.CommandOutput = logs.Redact(tOut)
	if tErr != nil {
		return res, fmt.Errorf("restored %s from backup, but validation (%s) failed: %w", outPath, testCmd, tErr)
	}
	res.TestPassed = true

	if runReload {
		if strings.TrimSpace(reloadCmd) == "" {
			reloadCmd = DefaultReloadCmd
		}
		rOut, rErr := runNginxShellHook(reloadCmd, timeout, outPath, bakPath)
		if rOut != "" {
			res.CommandOutput = strings.TrimSpace(res.CommandOutput + "\n" + logs.Redact(rOut))
		}
		res.ReloadRan = true
		if rErr != nil {
			return res, fmt.Errorf("restored %s, but reload (%s) failed: %w", outPath, reloadCmd, rErr)
		}
	}
	return res, nil
}

func writeFileAtomic(target string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, ".raah-daro-nginx-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, target); err != nil {
		return err
	}
	cleanup = false
	_ = os.Chmod(target, perm)
	return nil
}

func runNginxShellHook(command string, timeout time.Duration, confPath, bakPath string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "cmd", "/c", command)
	} else {
		cmd = exec.CommandContext(ctx, "sh", "-c", command)
	}
	cmd.Env = append(os.Environ(),
		"RAAH_DARO_NGINX_CONF="+confPath,
		"RAAH_DARO_NGINX_BACKUP="+bakPath,
	)

	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	out := strings.TrimSpace(buf.String())
	if err != nil {
		if out != "" {
			return out, fmt.Errorf("%w: %s", err, out)
		}
		return out, err
	}
	return out, nil
}

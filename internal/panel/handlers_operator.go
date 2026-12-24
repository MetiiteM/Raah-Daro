package panel

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"raah-daro/internal/api"
	"raah-daro/internal/localproxy"
	"raah-daro/internal/managed"
	"raah-daro/internal/setuplink"
)

func (s *Server) proxyStatus(ctx context.Context, _ *http.Request) (any, error) {
	b, ok := s.cfg.Backend.(interface {
		Proxy(context.Context, localproxy.Config) (localproxy.Status, error)
	})
	if !ok {
		return nil, errors.New("proxy control unavailable")
	}
	return b.Proxy(ctx, localproxy.Config{Action: "status"})
}

func (s *Server) proxyAction(ctx context.Context, w http.ResponseWriter, r *http.Request) (any, int, error) {
	var c struct {
		Action string `json:"action"`
		Kind   string `json:"kind,omitempty"`
		Bind   string `json:"bind,omitempty"`
		User   string `json:"user,omitempty"`
		Pass   string `json:"pass,omitempty"`
	}
	if err := decodeControlJSON(w, r, &c); err != nil {
		return nil, http.StatusBadRequest, errors.New("invalid proxy request JSON")
	}
	c.Action = strings.ToLower(strings.TrimSpace(c.Action))
	if c.Action != "enable" && c.Action != "disable" && c.Action != "status" {
		return nil, http.StatusBadRequest, errors.New("action must be enable, disable, or status")
	}
	b, ok := s.cfg.Backend.(interface {
		Proxy(context.Context, localproxy.Config) (localproxy.Status, error)
	})
	if !ok {
		return nil, http.StatusServiceUnavailable, errors.New("proxy control unavailable")
	}
	st, err := b.Proxy(ctx, localproxy.Config{
		Action: c.Action,
		Kind:   strings.ToLower(strings.TrimSpace(c.Kind)),
		Bind:   strings.TrimSpace(c.Bind),
		User:   c.User,
		Pass:   c.Pass,
	})
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	return st, http.StatusOK, nil
}

func (s *Server) exportTunnelLink(ctx context.Context, r *http.Request) (any, error) {
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	host := resolveCoordinatorPublicHost(strings.TrimSpace(r.URL.Query().Get("host")), r.Host, "")
	if name == "" {
		return nil, errors.New("name query parameter is required")
	}
	b, ok := s.cfg.Backend.(interface {
		Manage(context.Context, managed.Request) (managed.Response, error)
	})
	include := r.URL.Query().Get("include_mappings") == "true"
	var link string
	if !ok {
		if s.cfg.DataDir == "" {
			return nil, errors.New("management unavailable")
		}
		var err error
		link, err = setuplink.ExportBundleWithMappings(ctx, s.cfg.DataDir, api.SocketPath(s.cfg.DataDir), name, host, include)
		if err != nil {
			return nil, err
		}
	} else {
		v, err := b.Manage(ctx, managed.Request{Action: "list"})
		if err != nil {
			return nil, err
		}
		found := false
		for _, p := range v.Profiles {
			if p.Name == name {
				found = true
				if s.cfg.DataDir != "" {
					env, eErr := setuplink.BuildPairingEnvelope(ctx, s.cfg.DataDir, api.SocketPath(s.cfg.DataDir), host, p)
					if eErr != nil {
						return nil, eErr
					}
					if include {
						env.Profile.Mappings = p.Mappings
					}
					link, err = setuplink.EncodeBundle(env)
				} else {
					if !include {
						p.Mappings = nil
					}
					link, err = setuplink.Encode(p)
				}
				if err != nil {
					return nil, err
				}
				break
			}
		}
		if !found {
			return nil, errors.New("unknown tunnel")
		}
	}
	out := map[string]string{"name": name, "link": link}
	if qr, qerr := RenderQRDataURI(link); qerr == nil && qr != "" {
		out["qr_data_uri"] = qr
	}
	return out, nil
}

func (s *Server) applyTunnelLink(ctx context.Context, w http.ResponseWriter, r *http.Request) (any, int, error) {
	var req struct {
		Link           string `json:"link"`
		AcceptMappings *bool  `json:"accept_mappings,omitempty"`
		Role           string `json:"role,omitempty"`
	}
	if err := decodeControlJSON(w, r, &req); err != nil {
		return nil, http.StatusBadRequest, errors.New("invalid JSON payload")
	}
	raw := strings.TrimSpace(req.Link)
	if raw == "" {
		return nil, http.StatusBadRequest, errors.New("link is required")
	}
	if s.cfg.DataDir != "" {
		role := strings.TrimSpace(req.Role)
		if role == "" {
			role = "secondary"
		}
		p, env, err := setuplink.ApplyBundleWithMappings(ctx, s.cfg.DataDir, api.SocketPath(s.cfg.DataDir), raw, role, req.AcceptMappings == nil || *req.AcceptMappings)
		if err != nil {
			return nil, http.StatusBadRequest, err
		}
		return map[string]any{"profile": p, "peer_node_id": env.PeerNodeID, "applied": true}, http.StatusOK, nil
	}
	env, err := setuplink.DecodeBundle(raw)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	b, ok := s.cfg.Backend.(interface {
		Manage(context.Context, managed.Request) (managed.Response, error)
	})
	if !ok {
		return nil, http.StatusServiceUnavailable, errors.New("management unavailable")
	}
	v, err := b.Manage(ctx, managed.Request{Action: "list"})
	if err != nil {
		return nil, http.StatusServiceUnavailable, err
	}
	if req.AcceptMappings != nil && !*req.AcceptMappings {
		env.Profile.Mappings = nil
	}
	for _, existing := range v.Profiles {
		if existing.Name == env.Profile.Name {
			return nil, http.StatusConflict, errors.New("tunnel already exists")
		}
	}
	out, err := b.Manage(ctx, managed.Request{Action: "save", Revision: v.Revision, Profile: env.Profile})
	if err != nil {
		return nil, http.StatusConflict, err
	}
	return out, http.StatusOK, nil
}

// OfflineDiagnostic exposes actionable root-cause info when the daemon socket is unreachable.
type OfflineDiagnostic struct {
	DaemonReachable bool   `json:"daemon_reachable"`
	Reason          string `json:"reason"` // "ok" | "service_stopped" | "empty_config" | "port_conflict"
	ConfigSource    string `json:"config_source"`
	Summary         string `json:"summary"`
	FixCommand      string `json:"fix_command"`
}

func (s *Server) offlineDiagnostic(ctx context.Context, _ *http.Request) (any, error) {
	diag := OfflineDiagnostic{
		Reason:       "service_stopped",
		ConfigSource: "none",
		Summary:      "Tunnel daemon is not reachable on its local control socket.",
		FixCommand:   "sudo systemctl restart raah-daro",
	}

	dataDir := strings.TrimSpace(s.cfg.DataDir)
	if dataDir != "" {
		if _, err := os.Stat(filepath.Join(dataDir, "tunnels.yaml")); err == nil {
			diag.ConfigSource = "tunnels.yaml"
		}
	}
	envPath := "/etc/raah-daro/daemon.env"
	var envArgs string
	if raw, err := os.ReadFile(envPath); err == nil {
		for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
			t := strings.TrimSpace(line)
			if strings.HasPrefix(t, "RAAH_DARO_ARGS=") {
				envArgs = strings.TrimSpace(strings.Trim(strings.TrimPrefix(t, "RAAH_DARO_ARGS="), `"'`))
				break
			}
		}
		if diag.ConfigSource == "none" {
			diag.ConfigSource = "daemon.env"
		}
	}

	if s.cfg.Backend != nil {
		if st, err := s.cfg.Backend.GetStatus(ctx); err == nil && st.DaemonRunning {
			diag.DaemonReachable = true
			diag.Reason = "ok"
			diag.Summary = "Tunnel daemon is running and reachable."
			diag.FixCommand = ""
			return diag, nil
		}
	}

	if diag.ConfigSource == "none" || (diag.ConfigSource == "daemon.env" && envArgs == "") {
		diag.Reason = "empty_config"
		diag.Summary = "No tunnel endpoints are configured in /etc/raah-daro/daemon.env or tunnels.yaml."
		diag.FixCommand = "sudo rd"
		return diag, nil
	}

	if envArgs != "" {
		if err := detectArgPortConflict(envArgs); err != nil {
			diag.Reason = "port_conflict"
			diag.Summary = err.Error()
			diag.FixCommand = "sudo rd"
			return diag, nil
		}
	}

	return diag, nil
}

func detectArgPortConflict(raw string) error {
	tokens := strings.Fields(raw)
	seen := make(map[string]string)
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		name, val, hasEq := tok, "", false
		if eq := strings.IndexByte(tok, '='); eq > 0 && strings.HasPrefix(tok, "-") {
			name, val, hasEq = tok[:eq], tok[eq+1:], true
		}
		var proto string
		switch name {
		case "--listen", "-listen", "--listen-wss", "-listen-wss", "--listen-h2", "-listen-h2", "--listen-split-http", "-listen-split-http":
			proto = "TCP"
		case "--listen-quic", "-listen-quic", "--listen-udp-obfs", "-listen-udp-obfs", "--listen-asymmetric", "-listen-asymmetric":
			proto = "UDP"
		default:
			continue
		}
		if !hasEq && i+1 < len(tokens) {
			i++
			val = tokens[i]
		}
		addr := strings.TrimSpace(val)
		if strings.Contains(addr, "://") {
			if u, err := url.Parse(addr); err == nil {
				addr = u.Host
			}
		} else if idx := strings.IndexByte(addr, '/'); idx > 0 {
			addr = addr[:idx]
		}
		_, portStr, err := net.SplitHostPort(addr)
		if err != nil {
			continue
		}
		port, err := strconv.Atoi(portStr)
		if err != nil || port < 1 || port > 65535 {
			continue
		}
		key := proto + ":" + portStr
		if prev, exists := seen[key]; exists {
			return errors.New("port conflict: " + prev + " and " + name + " cannot both bind " + proto + "/" + portStr)
		}
		seen[key] = name
	}
	return nil
}

// Export may issue a pairing token, even though the legacy route uses GET.
func (s *Server) handleLinkExport(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.requireAuth(w, r) {
		return
	}
	if !s.controlsEnabled() {
		writeJSONError(w, http.StatusMethodNotAllowed, "controls disabled")
		return
	}
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	s.handleReadOnlyAPI(s.exportTunnelLink)(w, r)
}

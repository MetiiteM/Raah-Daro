package panel

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"

	"raah-daro/internal/api"
	"raah-daro/internal/doctor"
	"raah-daro/internal/localproxy"
	"raah-daro/internal/managed"
	"raah-daro/internal/ops"
	"raah-daro/internal/setuplink"
	"raah-daro/internal/transport"
	"raah-daro/internal/tunnels"
)

// TunnelView merges a tunnels.yaml profile with live runtime telemetry from the daemon.
type TunnelView struct {
	Name          string            `json:"name"`
	Peer          string            `json:"peer_id"`
	Enabled       bool              `json:"enabled"`
	Direction     string            `json:"direction"`
	Endpoint      string            `json:"endpoint"`
	Protocol      string            `json:"protocol"`
	Mode          string            `json:"mode,omitempty"`
	WireProfile   string            `json:"wire_profile,omitempty"`
	Preset        string            `json:"preset,omitempty"`
	QuotaGB       float64           `json:"quota_gb"`
	MSS           int               `json:"tcp_mss_clamp,omitempty"`
	TunName       string            `json:"tun_name,omitempty"`
	TunCIDR       string            `json:"tun_cidr,omitempty"`
	PeerCIDR      string            `json:"peer_cidr,omitempty"`
	MTU           int               `json:"mtu,omitempty"`
	Mappings      []tunnels.Mapping `json:"mappings,omitempty"`
	State         string            `json:"state"`
	PeerIP        string            `json:"peer_ip,omitempty"`
	RTT           float64           `json:"rtt"`
	Jitter        float64           `json:"jitter"`
	Loss          float64           `json:"loss"`
	RetransmitPct float64           `json:"retransmit_pct"`
	Up            float64           `json:"up"`
	Down          float64           `json:"down"`
	UsedBytes     uint64            `json:"used_bytes"`
	LimitReached  bool              `json:"limit_reached"`
	UptimeSec     int64             `json:"uptime_sec"`
	Connections   int64             `json:"connections"`
	Paths         int               `json:"paths"`
}

// handleTunnelsCollection serves GET /api/v1/tunnels and POST /api/v1/tunnels (with ?dry_run=true).
func (s *Server) handleTunnelsCollection(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.requireAuth(w, r) {
		return
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		data, err := s.listTunnelsV2(r.Context())
		if err != nil {
			writeJSONError(w, http.StatusServiceUnavailable, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, data)
	case http.MethodPost:
		if !s.controlsEnabled() {
			writeJSONError(w, http.StatusMethodNotAllowed, "panel controls are disabled (read-only)")
			return
		}
		var p tunnels.Profile
		if err := decodeControlJSON(w, r, &p); err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid tunnel JSON: "+err.Error())
			return
		}
		dryRun := strings.EqualFold(r.URL.Query().Get("dry_run"), "true") || r.URL.Query().Get("dry_run") == "1"
		res, code, err := s.upsertTunnelV2(r.Context(), "", p, dryRun)
		if err != nil {
			writeJSONError(w, code, err.Error())
			return
		}
		writeJSON(w, code, res)
	default:
		w.Header().Set("Allow", "GET, HEAD, POST")
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleTunnelsSubroute serves:
//   - GET /api/v1/tunnels/{name}
//   - PUT /api/v1/tunnels/{name} (?dry_run=true)
//   - DELETE /api/v1/tunnels/{name} (?dry_run=true)
//   - GET /api/v1/tunnels/{name}/link
func (s *Server) handleTunnelsSubroute(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	rest := strings.TrimPrefix(r.URL.Path, "/api/v1/tunnels/")
	rest = strings.Trim(rest, "/")
	if rest == "" {
		s.handleTunnelsCollection(w, r)
		return
	}
	// Preserve existing exact routes registered earlier on mux; only handle /{name} and /{name}/link.
	parts := strings.Split(rest, "/")
	name := strings.TrimSpace(parts[0])
	if name == "" || strings.Contains(name, "..") {
		writeJSONError(w, http.StatusBadRequest, "invalid tunnel name")
		return
	}
	if len(parts) == 2 && parts[1] == "link" {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if !s.requireAuth(w, r) {
			return
		}
		rCopy := r.Clone(r.Context())
		q := rCopy.URL.Query()
		q.Set("name", name)
		rCopy.URL.RawQuery = q.Encode()
		payload, err := s.exportTunnelLink(r.Context(), rCopy)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, payload)
		return
	}
	if len(parts) != 1 {
		writeJSONError(w, http.StatusNotFound, "unknown tunnels endpoint")
		return
	}
	if !s.requireAuth(w, r) {
		return
	}
	dryRun := strings.EqualFold(r.URL.Query().Get("dry_run"), "true") || r.URL.Query().Get("dry_run") == "1"
	switch r.Method {
	case http.MethodGet:
		p, err := s.getTunnelByName(r.Context(), name)
		if err != nil {
			writeJSONError(w, http.StatusNotFound, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, p)
	case http.MethodPut:
		if !s.controlsEnabled() {
			writeJSONError(w, http.StatusMethodNotAllowed, "panel controls are disabled (read-only)")
			return
		}
		var next tunnels.Profile
		if err := decodeControlJSON(w, r, &next); err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid tunnel JSON: "+err.Error())
			return
		}
		if next.Name == "" {
			next.Name = name
		}
		res, code, err := s.upsertTunnelV2(r.Context(), name, next, dryRun)
		if err != nil {
			writeJSONError(w, code, err.Error())
			return
		}
		writeJSON(w, code, res)
	case http.MethodDelete:
		if !s.controlsEnabled() {
			writeJSONError(w, http.StatusMethodNotAllowed, "panel controls are disabled (read-only)")
			return
		}
		res, code, err := s.deleteTunnelV2(r.Context(), name, dryRun)
		if err != nil {
			writeJSONError(w, code, err.Error())
			return
		}
		writeJSON(w, code, res)
	default:
		w.Header().Set("Allow", "GET, PUT, DELETE")
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) listTunnelsV2(ctx context.Context) (any, error) {
	var rev string
	var profiles []tunnels.Profile
	if s.cfg.DataDir != "" {
		f, r, _, err := tunnels.ReadProfiles(filepath.Join(s.cfg.DataDir, "tunnels.yaml"))
		if err != nil {
			return nil, err
		}
		rev, profiles = r, f.Tunnels
	} else if b, ok := s.cfg.Backend.(interface {
		Manage(context.Context, managed.Request) (managed.Response, error)
	}); ok {
		v, err := b.Manage(ctx, managed.Request{Action: "list"})
		if err != nil {
			return nil, err
		}
		rev, profiles = v.Revision, v.Profiles
	} else {
		return map[string]any{"revision": "empty", "tunnels": []TunnelView{}}, nil
	}

	liveByName := make(map[string]tunnels.Status)
	daemonOnline := false
	if s.cfg.Backend != nil {
		if st, err := s.cfg.Backend.GetStatus(ctx); err == nil {
			daemonOnline = st.DaemonRunning
			for _, row := range st.Profiles {
				liveByName[strings.ToLower(row.Name)] = row
			}
		}
	}

	views := make([]TunnelView, 0, len(profiles))
	for _, p := range profiles {
		ep, _ := transport.ParseEndpoint(p.Endpoint)
		carrier := ep.Carrier
		if carrier == "" {
			carrier = "tcp-tls"
		}
		enabled := p.Enabled == nil || *p.Enabled
		state := "OFF"
		if enabled {
			if daemonOnline {
				state = "CONNECTING"
			} else {
				state = "OFF"
			}
		}
		tv := TunnelView{
			Name:        p.Name,
			Peer:        p.Peer,
			Enabled:     enabled,
			Direction:   p.Direction,
			Endpoint:    p.Endpoint,
			Protocol:    carrier,
			Mode:        p.Mode,
			WireProfile: p.WireProfile,
			Preset:      p.Preset,
			QuotaGB:     p.QuotaGB,
			MSS:         p.MSS,
			TunName:     p.TunName,
			TunCIDR:     p.TunCIDR,
			PeerCIDR:    p.PeerCIDR,
			MTU:         p.MTU,
			Mappings:    p.Mappings,
			State:       state,
		}
		if live, ok := liveByName[strings.ToLower(p.Name)]; ok {
			if live.State != "" {
				tv.State = strings.ToUpper(live.State)
			}
			if live.Protocol != "" {
				tv.Protocol = live.Protocol
			}
			tv.PeerIP = live.PeerIP
			tv.RTT = live.RTT
			tv.Jitter = live.Jitter
			tv.Loss = live.Loss
			tv.RetransmitPct = live.RetransmitPct
			tv.Up = live.Up
			tv.Down = live.Down
			tv.UsedBytes = live.UsedBytes
			tv.LimitReached = live.LimitReached
			tv.UptimeSec = live.UptimeSec
			tv.Connections = live.Connections
			tv.Paths = live.Paths
			if live.QuotaGB > 0 {
				tv.QuotaGB = live.QuotaGB
			}
		}
		views = append(views, tv)
	}
	return map[string]any{"revision": rev, "daemon_running": daemonOnline, "tunnels": views}, nil
}

func (s *Server) getTunnelByName(ctx context.Context, name string) (tunnels.Profile, error) {
	if s.cfg.DataDir != "" {
		f, _, _, err := tunnels.ReadProfiles(filepath.Join(s.cfg.DataDir, "tunnels.yaml"))
		if err != nil {
			return tunnels.Profile{}, err
		}
		for _, p := range f.Tunnels {
			if strings.EqualFold(p.Name, name) {
				return p, nil
			}
		}
		return tunnels.Profile{}, errors.New("tunnel not found")
	}
	b, ok := s.cfg.Backend.(interface {
		Manage(context.Context, managed.Request) (managed.Response, error)
	})
	if !ok {
		return tunnels.Profile{}, errors.New("management unavailable")
	}
	v, err := b.Manage(ctx, managed.Request{Action: "list"})
	if err != nil {
		return tunnels.Profile{}, err
	}
	for _, p := range v.Profiles {
		if strings.EqualFold(p.Name, name) {
			return p, nil
		}
	}
	return tunnels.Profile{}, errors.New("tunnel not found")
}

func (s *Server) upsertTunnelV2(ctx context.Context, original string, next tunnels.Profile, dryRun bool) (any, int, error) {
	if next.Peer == "" {
		next.Peer = setuplink.PendingPeerSentinel
	}
	if next.Enabled == nil {
		on := true
		next.Enabled = &on
	}
	tPath := ""
	if s.cfg.DataDir != "" {
		tPath = filepath.Join(s.cfg.DataDir, "tunnels.yaml")
	}
	if dryRun {
		var oldPtr *tunnels.Profile
		if original != "" {
			oldP, err := s.getTunnelByName(ctx, original)
			if err != nil {
				return nil, http.StatusNotFound, err
			}
			oldPtr = &oldP
		}
		if _, err := tunnels.Parse([]byte("version: 1\ntunnels:\n  - name: " + jsonString(next.Name) +
			"\n    peer_id: " + jsonString(next.Peer) +
			"\n    direction: " + jsonString(next.Direction) +
			"\n    endpoint: " + jsonString(next.Endpoint) + "\n")); err != nil {
			return nil, http.StatusBadRequest, err
		}
		return map[string]any{
			"dry_run": true,
			"diff":    tunnels.DiffProfile(oldPtr, &next),
			"profile": next,
		}, http.StatusOK, nil
	}

	if tPath != "" {
		f, rev, _, err := tunnels.ReadProfiles(tPath)
		if err != nil {
			return nil, http.StatusInternalServerError, err
		}
		var oldPtr *tunnels.Profile
		if original != "" {
			found := false
			for i := range f.Tunnels {
				if strings.EqualFold(f.Tunnels[i].Name, original) {
					cp := f.Tunnels[i]
					oldPtr = &cp
					original = f.Tunnels[i].Name
					found = true
					break
				}
			}
			if !found {
				return nil, http.StatusNotFound, errors.New("tunnel not found")
			}
		}
		if err := tunnels.EditProfile(tPath, rev, original, next, func(tunnels.Profile) error { return nil }); err != nil {
			return nil, http.StatusBadRequest, err
		}
		return map[string]any{
			"saved":   true,
			"diff":    tunnels.DiffProfile(oldPtr, &next),
			"profile": next,
		}, http.StatusOK, nil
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
	out, err := b.Manage(ctx, managed.Request{Action: "save", Revision: v.Revision, Original: original, Profile: next})
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	return out, http.StatusOK, nil
}

func (s *Server) deleteTunnelV2(ctx context.Context, name string, dryRun bool) (any, int, error) {
	if dryRun {
		oldP, err := s.getTunnelByName(ctx, name)
		if err != nil {
			return nil, http.StatusNotFound, err
		}
		return map[string]any{
			"dry_run": true,
			"diff":    tunnels.DiffProfile(&oldP, nil),
		}, http.StatusOK, nil
	}
	if s.cfg.DataDir != "" {
		tPath := filepath.Join(s.cfg.DataDir, "tunnels.yaml")
		if err := tunnels.DeleteProfile(tPath, name); err != nil {
			return nil, http.StatusNotFound, err
		}
		return map[string]any{"deleted": true, "name": name}, http.StatusOK, nil
	}
	return nil, http.StatusServiceUnavailable, errors.New("management unavailable")
}

// importTunnelLinkV2 applies a unified v2 rd:// link and performs live handshake verification.
func (s *Server) importTunnelLinkV2(ctx context.Context, w http.ResponseWriter, r *http.Request) (any, int, error) {
	var req struct {
		Link string `json:"link"`
		Role string `json:"role,omitempty"`
	}
	if err := decodeControlJSON(w, r, &req); err != nil {
		return nil, http.StatusBadRequest, errors.New("invalid JSON payload")
	}
	raw := strings.TrimSpace(req.Link)
	if raw == "" {
		return nil, http.StatusBadRequest, errors.New("link is required")
	}
	if s.cfg.DataDir == "" {
		return nil, http.StatusServiceUnavailable, errors.New("panel data directory unavailable")
	}
	role := strings.TrimSpace(req.Role)
	if role == "" {
		role = "secondary"
	}
	p, env, err := setuplink.ApplyBundle(ctx, s.cfg.DataDir, api.SocketPath(s.cfg.DataDir), raw, role)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	daemonOnline := false
	if s.cfg.Backend != nil {
		if st, serr := s.cfg.Backend.GetStatus(ctx); serr == nil && st.DaemonRunning {
			daemonOnline = true
		}
	}
	verify := tunnels.VerifyTunnelHandshake(ctx, s.cfg.DataDir, p, daemonOnline)
	return map[string]any{
		"applied":      true,
		"profile":      p,
		"peer_node_id": env.PeerNodeID,
		"handshake":    verify,
	}, http.StatusOK, nil
}

// handleDoctorV2 returns structured diagnostics and supports ?mask=true IP redaction.
func (s *Server) handleDoctorV2(ctx context.Context, r *http.Request) (any, error) {
	if s.cfg.DataDir != "" {
		rep := doctor.Run(doctor.Options{
			ClientVersion: s.cfg.ClientVersion,
			DataDir:       s.cfg.DataDir,
			SocketPath:    api.SocketPath(s.cfg.DataDir),
		})
		if strings.EqualFold(r.URL.Query().Get("mask"), "true") || r.URL.Query().Get("mask") == "1" {
			return doctor.MaskReport(rep), nil
		}
		return map[string]any{
			"report":        rep,
			"masked_report": doctor.MaskReport(rep),
		}, nil
	}
	return s.cfg.Backend.GetDoctor(ctx)
}

// handleSettingsV2 consolidates GET/PUT /api/v1/settings (panel auth/port/domain, proxy, backup, kernel).
func (s *Server) handleSettingsV2(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.requireAuth(w, r) {
		return
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		out := map[string]any{}
		s.stateMu.RLock()
		out["panel"] = map[string]any{
			"base_path":        s.basePath,
			"tls_mode":         s.tlsMode,
			"controls_enabled": s.enableControls && s.availCtl != nil,
			"totp_enabled":     s.totp != nil,
			"passkeys_count":   len(s.passkeys),
			"has_password":     s.username != "" && s.passwordHash != "",
		}
		s.stateMu.RUnlock()
		if s.cfgStore != nil {
			cfg := s.cfgStore.Snapshot()
			out["config"] = map[string]any{
				"listen_addr":  cfg.ListenAddr,
				"base_path":    cfg.BasePath,
				"tls_mode":     cfg.TLSMode,
				"domain":       cfg.Domain,
				"totp_enabled": cfg.TOTPSecret != "",
			}
		}
		if b, ok := s.cfg.Backend.(interface {
			Proxy(context.Context, localproxy.Config) (localproxy.Status, error)
		}); ok {
			if pst, err := b.Proxy(r.Context(), localproxy.Config{Action: "status"}); err == nil {
				out["local_proxy"] = pst
			}
		}
		writeJSON(w, http.StatusOK, out)
	case http.MethodPut:
		if !s.controlsEnabled() {
			writeJSONError(w, http.StatusMethodNotAllowed, "panel controls are disabled (read-only)")
			return
		}
		var req struct {
			LocalProxy *localproxy.Config `json:"local_proxy,omitempty"`
		}
		if err := decodeControlJSON(w, r, &req); err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid settings JSON")
			return
		}
		resp := map[string]any{"updated": true}
		if req.LocalProxy != nil {
			b, ok := s.cfg.Backend.(interface {
				Proxy(context.Context, localproxy.Config) (localproxy.Status, error)
			})
			if !ok {
				writeJSONError(w, http.StatusServiceUnavailable, "proxy control unavailable")
				return
			}
			pst, err := b.Proxy(r.Context(), *req.LocalProxy)
			if err != nil {
				writeJSONError(w, http.StatusBadRequest, err.Error())
				return
			}
			resp["local_proxy"] = pst
		}
		writeJSON(w, http.StatusOK, resp)
	default:
		w.Header().Set("Allow", "GET, HEAD, PUT")
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// handleSystemCapabilities serves GET/POST /api/v1/system/capabilities for 1-click CAP_NET_RAW enablement.
func (s *Server) handleSystemCapabilities(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.requireAuth(w, r) {
		return
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		ok, detail := ops.CheckRawCapabilities()
		writeJSON(w, http.StatusOK, map[string]any{
			"enabled": ok,
			"status":  map[bool]string{true: "ENABLED", false: "MISSING"}[ok],
			"detail":  detail,
		})
	case http.MethodPost:
		if !s.controlsEnabled() {
			writeJSONError(w, http.StatusMethodNotAllowed, "panel controls are disabled (read-only)")
			return
		}
		err := ops.EnableRawCapabilities(
			ops.ResolveRaahDaroBinary(),
			[]string{
				"/etc/systemd/system/raah-daro.service",
				"/etc/systemd/system/raah-daro-panel.service",
			},
		)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		ok, detail := ops.CheckRawCapabilities()
		writeJSON(w, http.StatusOK, map[string]any{
			"applied": true,
			"enabled": ok,
			"status":  map[bool]string{true: "ENABLED", false: "MISSING"}[ok],
			"detail":  detail,
		})
	default:
		w.Header().Set("Allow", "GET, HEAD, POST")
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

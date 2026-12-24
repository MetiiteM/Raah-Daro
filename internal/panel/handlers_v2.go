package panel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"raah-daro/internal/api"
	"raah-daro/internal/doctor"
	"raah-daro/internal/localproxy"
	"raah-daro/internal/managed"
	"raah-daro/internal/ops"
	"raah-daro/internal/setuplink"
	"raah-daro/internal/transport"
	"raah-daro/internal/tunnels"
)

func (s *Server) usageHistory(_ context.Context, r *http.Request) (any, error) {
	if s.cfg.DataDir == "" {
		return nil, errors.New("usage history unavailable")
	}
	data, err := tunnels.ReadUsageHistory(s.cfg.DataDir)
	if err != nil {
		return nil, errors.New("cannot read usage history")
	}
	// Return only one profile per request, even on large installations.
	names := make([]string, 0, len(data.Profiles))
	for name := range data.Profiles {
		names = append(names, name)
	}
	slices.Sort(names)
	name := r.URL.Query().Get("name")
	if name == "" && len(names) > 0 {
		name = names[0]
	}
	local, _, _ := s.usageSource()
	return map[string]any{"peer_available": local != "" && name == local, "names": names, "name": name, "samples": data.Profiles[name], "observed_at": time.Now().UTC()}, nil
}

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
		var p struct {
			tunnels.Profile
			Quota      *float64 `json:"quota_gb"`
			Clamp      *int     `json:"tcp_mss_clamp"`
			PeerID     *string  `json:"peer_id"`
			UDP        *bool    `json:"carry_udp"`
			Device     *string  `json:"tun_name"`
			LocalCIDR  *string  `json:"tun_cidr"`
			RemoteCIDR *string  `json:"peer_cidr"`
			Wire       *string  `json:"wire_profile"`
		}
		if err := decodeControlJSON(w, r, &p); err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid tunnel JSON: "+err.Error())
			return
		}
		if p.Quota != nil {
			p.QuotaGB = *p.Quota
		}
		if p.Clamp != nil {
			p.MSS = *p.Clamp
		}
		if p.PeerID != nil {
			p.Peer = *p.PeerID
		}
		if p.UDP != nil {
			p.CarryUDP = *p.UDP
		}
		if p.Device != nil {
			p.TunName = *p.Device
		}
		if p.LocalCIDR != nil {
			p.TunCIDR = *p.LocalCIDR
		}
		if p.RemoteCIDR != nil {
			p.PeerCIDR = *p.RemoteCIDR
		}
		if p.Wire != nil {
			p.WireProfile = *p.Wire
		}
		dryRun := strings.EqualFold(r.URL.Query().Get("dry_run"), "true") || r.URL.Query().Get("dry_run") == "1"
		res, code, err := s.upsertTunnelV2(r.Context(), "", p.Profile, nil, dryRun)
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
//   - PATCH /api/v1/tunnels/{name} (revision and changed fields, ?dry_run=true)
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
		rCopy := r.Clone(r.Context())
		q := rCopy.URL.Query()
		q.Set("name", name)
		rCopy.URL.RawQuery = q.Encode()
		s.handleLinkExport(w, rCopy)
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
	case http.MethodPut, http.MethodPatch:
		if !s.controlsEnabled() {
			writeJSONError(w, http.StatusMethodNotAllowed, "panel controls are disabled (read-only)")
			return
		}
		var next tunnels.Profile
		var patch map[string]json.RawMessage
		if r.Method == http.MethodPatch {
			if err := checkSameOrigin(r); err != nil {
				writeJSONError(w, http.StatusForbidden, err.Error())
				return
			}
			if err := decodeControlJSON(w, r, &patch); err != nil || len(patch) < 2 {
				writeJSONError(w, http.StatusBadRequest, "expected revision and at least one profile change")
				return
			}
		} else {
			if err := decodeControlJSON(w, r, &next); err != nil {
				writeJSONError(w, http.StatusBadRequest, "invalid tunnel JSON: "+err.Error())
				return
			}
			if next.Name == "" {
				next.Name = name
			}
		}
		res, code, err := s.upsertTunnelV2(r.Context(), name, next, patch, dryRun)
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
		w.Header().Set("Allow", "GET, PUT, PATCH, DELETE")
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

type profileManager interface {
	Manage(context.Context, managed.Request) (managed.Response, error)
}

// A replacement is decoded separately so encoding/json cannot reuse the
// original slice or silently accept misspelled and null mapping fields.
func mappingReplacement(raw json.RawMessage) ([]tunnels.Mapping, error) {
	var rows []map[string]*string
	if json.Unmarshal(raw, &rows) != nil || rows == nil || len(rows) > 256 {
		return nil, errors.New("mappings must be an array with at most 256 entries")
	}
	result := make([]tunnels.Mapping, len(rows))
	for i, row := range rows {
		m := &result[i]
		seen := map[string]bool{}
		for key, value := range row {
			k := strings.ToLower(key)
			if value == nil || seen[k] || strings.ContainsAny(*value, "\x00\r\n\t\x1b") {
				return nil, fmt.Errorf("invalid mapping %d field %q", i+1, key)
			}
			seen[k] = true
			switch k {
			case "listen":
				m.Listen = *value
			case "target":
				m.Target = *value
			case "proxy":
				m.Proxy = *value
			default:
				return nil, fmt.Errorf("unknown mapping %d field %q", i+1, key)
			}
		}
		if m.Listen == "" || m.Target == "" {
			return nil, fmt.Errorf("mapping %d requires a listener and target", i+1)
		}
	}
	return result, nil
}

// Check configured listeners without touching sockets. The actual bind is
// still checked by EditProfile at commit time. An unspecified bind can
// reserve both families on a dual-stack host.
func checkProfileBindings(profiles []tunnels.Profile) error {
	type portKey struct {
		network string
		port    uint16
	}
	type owner struct {
		first, any string
		exact      map[netip.Addr]string
	}
	used := make(map[portKey]*owner)
	reserve := func(network, addr, name string) error {
		parsed, err := netip.ParseAddrPort(addr)
		if err != nil || parsed.Port() == 0 {
			return fmt.Errorf("invalid listener %q", addr)
		}
		ip := parsed.Addr().Unmap()
		k := portKey{network, parsed.Port()}
		o := used[k]
		if o == nil {
			o = &owner{first: name, exact: map[netip.Addr]string{}}
			used[k] = o
		} else {
			conflict := o.any
			if ip.IsUnspecified() {
				conflict = o.first
			} else if conflict == "" {
				conflict = o.exact[ip]
			}
			if conflict != "" {
				return fmt.Errorf("%s listener %s already used by %s", network, addr, conflict)
			}
		}
		if ip.IsUnspecified() {
			o.any = name
		} else {
			o.exact[ip] = name
		}
		return nil
	}
	for _, p := range profiles {
		if p.Enabled != nil && !*p.Enabled {
			continue
		}
		if p.Direction == "reverse" {
			ep, err := transport.ParseEndpoint(p.Endpoint)
			if err != nil {
				return err
			}
			network := "tcp"
			switch ep.Carrier {
			case transport.CarrierICMP:
				network = "icmp"
			case transport.CarrierQUIC, transport.CarrierUDPObfs, transport.CarrierWGUDP, transport.CarrierDNSTT, transport.CarrierAsymmetricQUIC:
				network = "udp"
			}
			if err := reserve(network, ep.Addr, p.Name); err != nil {
				return err
			}
		}
		for _, m := range p.Mappings {
			if err := reserve("tcp", m.Listen, p.Name); err != nil {
				return err
			}
			if p.CarryUDP {
				if err := reserve("udp", m.Listen, p.Name); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func applyProfilePatch(next *tunnels.Profile, patch map[string]json.RawMessage) (string, error) {
	var revision string
	var appendMapping struct {
		Listen string `json:"listen"`
		Target string `json:"target"`
	}
	allowed := map[string]any{
		"append_mapping": &appendMapping,
		"revision":       &revision, "endpoint": &next.Endpoint, "preset": &next.Preset,
		"quota_gb": &next.QuotaGB, "tcp_mss_clamp": &next.MSS, "enabled": &next.Enabled,
	}
	for field, raw := range patch {
		if field == "mappings" {
			continue
		}
		target, ok := allowed[field]
		if !ok || string(raw) == "null" || json.Unmarshal(raw, target) != nil {
			return "", fmt.Errorf("invalid tunnel patch field %q", field)
		}
	}
	if revision == "" {
		return "", errors.New("revision required")
	}
	if raw, replace := patch["mappings"]; replace {
		if _, add := patch["append_mapping"]; add || next.Mode == "l3" {
			return "", errors.New("mappings requires an L4 profile and cannot be combined with append_mapping")
		}
		mappings, err := mappingReplacement(raw)
		if err != nil {
			return "", err
		}
		next.Mappings = mappings
	}
	if _, add := patch["append_mapping"]; add {
		listen, target := strings.TrimSpace(appendMapping.Listen), strings.TrimSpace(appendMapping.Target)
		if next.Mode == "l3" || listen == "" || target == "" {
			return "", errors.New("a port mapping requires a listener and target on an L4 profile")
		}
		for _, existing := range next.Mappings {
			if existing.Listen == listen {
				return "", errors.New("listener already configured")
			}
		}
		next.Mappings = append(slices.Clone(next.Mappings), tunnels.Mapping{Listen: listen, Target: target})
	}
	return revision, nil
}

func (s *Server) upsertTunnelV2(ctx context.Context, original string, next tunnels.Profile, patch map[string]json.RawMessage, dryRun bool) (any, int, error) {
	var profiles []tunnels.Profile
	var rev, path string
	b, _ := s.cfg.Backend.(profileManager)
	if s.cfg.DataDir != "" {
		s.profileMu.Lock()
		defer s.profileMu.Unlock()
		path = filepath.Join(s.cfg.DataDir, "tunnels.yaml")
		f, r, _, err := tunnels.ReadProfiles(path)
		if err != nil {
			return nil, http.StatusInternalServerError, err
		}
		profiles, rev = f.Tunnels, r
	} else if b != nil {
		v, err := b.Manage(ctx, managed.Request{Action: "list"})
		if err != nil {
			return nil, http.StatusServiceUnavailable, err
		}
		profiles, rev = v.Profiles, v.Revision
	} else {
		return nil, http.StatusServiceUnavailable, errors.New("management unavailable")
	}

	var old *tunnels.Profile
	idx := -1
	if original != "" {
		idx = slices.IndexFunc(profiles, func(p tunnels.Profile) bool { return strings.EqualFold(p.Name, original) })
		if idx < 0 {
			return nil, http.StatusNotFound, errors.New("tunnel not found")
		}
		old = &profiles[idx]
		original = old.Name
	}
	if patch != nil {
		next = *old
		if old.Enabled != nil {
			on := *old.Enabled
			next.Enabled = &on
		}
		expected, err := applyProfilePatch(&next, patch)
		if err != nil {
			return nil, http.StatusBadRequest, err
		}
		if expected != rev {
			return nil, http.StatusConflict, errors.New("configuration changed, refresh before saving")
		}
	} else {
		if next.Peer == "" {
			next.Peer = setuplink.PendingPeerSentinel
		}
		if next.Enabled == nil {
			on := true
			next.Enabled = &on
		}
	}
	// Validate both paths before delegating writes to a local or managed backend.
	{
		candidate := slices.Clone(profiles)
		if idx < 0 {
			candidate = append(candidate, next)
		} else {
			candidate[idx] = next
		}
		data, err := yaml.Marshal(tunnels.File{Version: 1, Tunnels: candidate})
		if err != nil {
			return nil, http.StatusBadRequest, err
		}
		if len(data) > 1<<20 {
			return nil, http.StatusBadRequest, errors.New("configuration too large")
		}
		if strings.ContainsAny(next.Name, "\x00\x1b") {
			return nil, http.StatusBadRequest, errors.New("invalid name")
		}
		if _, err = tunnels.Parse(data); err != nil {
			return nil, http.StatusBadRequest, err
		}
		if err := checkProfileBindings(candidate); err != nil {
			return nil, http.StatusBadRequest, err
		}
		if dryRun {
			return map[string]any{"dry_run": true, "diff": tunnels.DiffProfile(old, &next), "profile": next}, http.StatusOK, nil
		}
	}
	var err error
	if path != "" {
		err = tunnels.EditProfile(path, rev, original, next, func(tunnels.Profile) error { return nil })
	} else {
		var out managed.Response
		out, err = b.Manage(ctx, managed.Request{Action: "save", Revision: rev, Original: original, Profile: next})
		if err == nil {
			return out, http.StatusOK, nil
		}
	}
	if err != nil {
		if strings.Contains(err.Error(), "configuration changed") {
			return nil, http.StatusConflict, err
		}
		return nil, http.StatusBadRequest, err
	}
	return map[string]any{"saved": true, "diff": tunnels.DiffProfile(old, &next), "profile": next}, http.StatusOK, nil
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
		s.profileMu.Lock()
		defer s.profileMu.Unlock()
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
	if s.cfg.DataDir == "" {
		return nil, http.StatusServiceUnavailable, errors.New("panel data directory unavailable")
	}
	role := strings.TrimSpace(req.Role)
	if role == "" {
		role = "secondary"
	}
	p, env, err := setuplink.ApplyBundleWithMappings(ctx, s.cfg.DataDir, api.SocketPath(s.cfg.DataDir), raw, role, req.AcceptMappings == nil || *req.AcceptMappings)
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

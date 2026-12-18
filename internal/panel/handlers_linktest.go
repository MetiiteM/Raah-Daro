package panel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"raah-daro/internal/api"
	"strconv"
	"strings"
	"time"

	"raah-daro/internal/linktest"
	"raah-daro/internal/peer"
	"raah-daro/internal/store"
)

type linktestAPIRequest struct {
	Direction        string   `json:"direction,omitempty"`
	ReverseBind      string   `json:"reverse_bind,omitempty"`
	ReverseHost      string   `json:"reverse_host,omitempty"`
	ReversePort      int      `json:"reverse_port,omitempty"`
	Mode             string   `json:"mode,omitempty"`
	TargetHost       string   `json:"target_host"`
	BasePort         int      `json:"base_port,omitempty"`
	WSSPort          int      `json:"wss_port,omitempty"`
	AsymPort         int      `json:"asym_port,omitempty"`
	ObfsPort         int      `json:"obfs_port,omitempty"`
	Token            string   `json:"token"`
	SNI              string   `json:"sni,omitempty"`
	Preset           string   `json:"preset,omitempty"`
	Protocols        []string `json:"protocols,omitempty"`
	SpoofSourceIPs   []string `json:"spoof_source_ips,omitempty"`
	PingCount        int      `json:"ping_count,omitempty"`
	PayloadBytes     int      `json:"payload_bytes,omitempty"`
	StreamCount      int      `json:"stream_count,omitempty"`
	SpeedDurationSec int      `json:"speed_duration_sec,omitempty"`
}

type linktestSpoofScanRequest struct {
	TargetHost string   `json:"target_host"`
	BasePort   int      `json:"base_port,omitempty"`
	AsymPort   int      `json:"asym_port,omitempty"`
	Token      string   `json:"token"`
	Candidates []string `json:"candidates,omitempty"`
	ProbesPer  int      `json:"probes_per,omitempty"`
}

type linktestServeStartRequest struct {
	EnableDNS      bool     `json:"enable_dns,omitempty"`
	BindAddr       string   `json:"bind_addr,omitempty"`
	BasePort       int      `json:"base_port,omitempty"`
	WSSPort        int      `json:"wss_port,omitempty"`
	AsymPort       int      `json:"asym_port,omitempty"`
	ObfsPort       int      `json:"obfs_port,omitempty"`
	PublicHost     string   `json:"public_host,omitempty"`
	AsymReturnIP   string   `json:"asym_return_ip,omitempty"`
	SpoofSourceIPs []string `json:"spoof_source_ips,omitempty"`
	TTLSeconds     int      `json:"ttl_seconds,omitempty"`
	ForceNew       bool     `json:"force_new,omitempty"`
}

type linktestServeStatusResponse struct {
	Active        bool           `json:"active"`
	BasePort      int            `json:"base_port,omitempty"`
	WSSPort       int            `json:"wss_port,omitempty"`
	AsymPort      int            `json:"asym_port,omitempty"`
	ObfsPort      int            `json:"obfs_port,omitempty"`
	ProtocolPorts map[string]int `json:"protocol_ports,omitempty"`
	Token         string         `json:"token,omitempty"`
	ConnectCode   string         `json:"connect_code,omitempty"`
	HostHint      string         `json:"host_hint,omitempty"`
	AsymReady     bool           `json:"asym_ready"`
	AsymNote      string         `json:"asym_note,omitempty"`
	ExpiresAt     *time.Time     `json:"expires_at,omitempty"`
}

// parseLinktestInput supports either standalone fields OR a single pasted "RD-LT1|<host>|<port>|<LT1-token>" bundle.
func parseLinktestInput(targetHost, rawToken string, basePort int) (string, string, int) {
	host := strings.TrimSpace(targetHost)
	tok := strings.TrimSpace(rawToken)
	port := basePort

	if strings.HasPrefix(tok, "RD-LT1|") {
		parts := strings.Split(tok, "|")
		if len(parts) >= 4 {
			if parsedHost := strings.TrimSpace(parts[1]); parsedHost != "" {
				host = parsedHost
			}
			if parsedPort, err := strconv.Atoi(strings.TrimSpace(parts[2])); err == nil && parsedPort > 0 && parsedPort <= 65535 {
				port = parsedPort
			}
			tok = strings.TrimSpace(parts[3])
		}
	}
	return host, tok, port
}

func extractRequestHostOnly(r *http.Request) string {
	raw := strings.TrimSpace(r.Host)
	if raw == "" {
		return ""
	}
	if h, _, err := net.SplitHostPort(raw); err == nil {
		raw = h
	}
	return strings.Trim(raw, "[]")
}

func pairedLinktestTokens(dataDir string) []string {
	if dataDir == "" || !store.Exists(dataDir) {
		return nil
	}
	id, err := store.LoadIdentity(dataDir)
	if err != nil || id == nil || id.Fingerprint == "" {
		return nil
	}
	ps, err := peer.NewStore(dataDir)
	if err != nil {
		return nil
	}
	peers := ps.ListPeers()
	out := make([]string, 0, len(peers))
	for _, p := range peers {
		if p != nil && p.Fingerprint != "" {
			if tok := linktest.DerivePairedToken(id.Fingerprint, p.Fingerprint); tok != "" {
				out = append(out, tok)
			}
		}
	}
	return out
}

func resolveAutoPairedToken(dataDir, targetHost string) string {
	if dataDir == "" || !store.Exists(dataDir) {
		return ""
	}
	id, err := store.LoadIdentity(dataDir)
	if err != nil || id == nil || id.Fingerprint == "" {
		return ""
	}
	ps, err := peer.NewStore(dataDir)
	if err != nil {
		return ""
	}
	peers := ps.ListPeers()
	if len(peers) == 0 {
		return ""
	}
	cleanHost := strings.TrimSpace(strings.Trim(targetHost, "[]"))
	for _, p := range peers {
		if p == nil || p.Fingerprint == "" {
			continue
		}
		h := p.LastAddress
		if hostOnly, _, splitErr := net.SplitHostPort(p.LastAddress); splitErr == nil {
			h = hostOnly
		}
		if cleanHost != "" && strings.EqualFold(strings.Trim(h, "[]"), cleanHost) {
			return linktest.DerivePairedToken(id.Fingerprint, p.Fingerprint)
		}
	}
	if len(peers) == 1 && peers[0] != nil && peers[0].Fingerprint != "" {
		return linktest.DerivePairedToken(id.Fingerprint, peers[0].Fingerprint)
	}
	return ""
}

func (s *Server) stopLinkTestServer() {
	s.ltMu.Lock()
	srv := s.activeLTSrv
	tm := s.activeLTTimer
	s.activeLTSrv = nil
	s.activeLTTimer = nil
	s.activeLTExp = time.Time{}
	s.activeLTHostHint = ""
	s.activeLTCode = ""
	s.ltMu.Unlock()

	if tm != nil {
		tm.Stop()
	}
	if srv != nil {
		_ = srv.Close()
	}
}

func (s *Server) scheduleLinkTestExpiryLocked(srv *linktest.Server, ttl time.Duration) {
	if s.activeLTTimer != nil {
		s.activeLTTimer.Stop()
	}
	s.activeLTExp = time.Now().UTC().Add(ttl)
	s.activeLTTimer = time.AfterFunc(ttl, func() {
		s.ltMu.Lock()
		if s.activeLTSrv != srv {
			s.ltMu.Unlock()
			return
		}
		s.activeLTSrv = nil
		s.activeLTTimer = nil
		s.activeLTExp = time.Time{}
		s.activeLTHostHint = ""
		s.activeLTCode = ""
		s.ltMu.Unlock()
		_ = srv.Close()
	})
}

func (s *Server) linktestStatusSnapshotLocked(now time.Time) linktestServeStatusResponse {
	if s.activeLTSrv != nil && !s.activeLTExp.IsZero() && now.After(s.activeLTExp) {
		srv := s.activeLTSrv
		tm := s.activeLTTimer
		s.activeLTSrv = nil
		s.activeLTTimer = nil
		s.activeLTExp = time.Time{}
		s.activeLTHostHint = ""
		s.activeLTCode = ""
		if tm != nil {
			tm.Stop()
		}
		go func(old *linktest.Server) { _ = old.Close() }(srv)
	}

	if s.activeLTSrv == nil {
		return linktestServeStatusResponse{Active: false}
	}
	exp := s.activeLTExp
	return linktestServeStatusResponse{
		Active:        true,
		BasePort:      s.activeLTSrv.BasePort(),
		WSSPort:       s.activeLTSrv.WSSPort(),
		AsymPort:      s.activeLTSrv.AsymPort(),
		ObfsPort:      s.activeLTSrv.ObfsPort(),
		ProtocolPorts: s.activeLTSrv.ProtocolPorts(),
		Token:         s.activeLTSrv.Token(),
		ConnectCode:   s.activeLTCode,
		HostHint:      s.activeLTHostHint,
		AsymReady:     s.activeLTSrv.AsymReady(),
		AsymNote:      s.activeLTSrv.AsymNote(),
		ExpiresAt:     &exp,
	}
}

func (s *Server) handleLinktestServeStatus(_ context.Context, _ *http.Request) (any, error) {
	s.ltMu.Lock()
	defer s.ltMu.Unlock()
	return s.linktestStatusSnapshotLocked(time.Now().UTC()), nil
}

func (s *Server) handleControlLinktestServeStart(_ context.Context, _ http.ResponseWriter, r *http.Request) (any, int, error) {
	var req linktestServeStartRequest
	if r.Body != nil {
		_ = json.NewDecoder(http.MaxBytesReader(nil, r.Body, 64<<10)).Decode(&req)
	}

	basePort := req.BasePort
	if basePort <= 0 {
		basePort = linktest.DefaultBasePort
	}
	if basePort > 65535 {
		return nil, http.StatusBadRequest, errors.New("base_port must be between 1 and 65535")
	}

	ttlSec := req.TTLSeconds
	if ttlSec <= 0 {
		ttlSec = 600
	} else if ttlSec < 60 {
		ttlSec = 60
	} else if ttlSec > 3600 {
		ttlSec = 3600
	}

	// Idempotent reuse: if an active receiver on the same port is already listening,
	// extend its lifetime instead of silently rotating tokens underneath an open session.
	now := time.Now().UTC()
	s.ltMu.Lock()
	snap := s.linktestStatusSnapshotLocked(now)
	if !req.ForceNew && snap.Active && s.activeLTSrv != nil && s.activeLTSrv.BasePort() == basePort {
		s.scheduleLinkTestExpiryLocked(s.activeLTSrv, time.Duration(ttlSec)*time.Second)
		resp := s.linktestStatusSnapshotLocked(time.Now().UTC())
		s.ltMu.Unlock()
		return resp, http.StatusOK, nil
	}
	s.ltMu.Unlock()

	bindAddr := strings.TrimSpace(req.BindAddr)
	if bindAddr == "" {
		bindAddr = "0.0.0.0"
	}

	s.stopLinkTestServer()

	srv, err := linktest.StartServer(linktest.ServerConfig{
		BindAddr: bindAddr, EnableDNS: req.EnableDNS,
		BasePort:       basePort,
		WSSPort:        req.WSSPort,
		AsymPort:       req.AsymPort,
		ObfsPort:       req.ObfsPort,
		AsymReturnIP:   strings.TrimSpace(req.AsymReturnIP),
		SpoofSourceIPs: req.SpoofSourceIPs,
		ExtraTokens:    pairedLinktestTokens(s.cfg.DataDir),
	})
	if err != nil {
		return nil, http.StatusConflict, fmt.Errorf("failed to start linktest receiver: %w", err)
	}

	hostHint := strings.TrimSpace(req.PublicHost)
	if hostHint == "" {
		hostHint = extractRequestHostOnly(r)
	}
	connectCode := srv.Token()
	if hostHint != "" {
		connectCode = fmt.Sprintf("RD-LT1|%s|%d|%s", hostHint, srv.BasePort(), srv.Token())
	}

	s.ltMu.Lock()
	s.activeLTSrv = srv
	s.activeLTHostHint = hostHint
	s.activeLTCode = connectCode
	s.scheduleLinkTestExpiryLocked(srv, time.Duration(ttlSec)*time.Second)
	resp := s.linktestStatusSnapshotLocked(time.Now().UTC())
	s.ltMu.Unlock()

	return resp, http.StatusOK, nil
}

func (s *Server) handleControlLinktestServeStop(_ context.Context, _ http.ResponseWriter, _ *http.Request) (any, int, error) {
	s.stopLinkTestServer()
	return linktestServeStatusResponse{Active: false}, http.StatusOK, nil
}

func (s *Server) ensureLTJobs() *linktest.JobManager {
	s.ltMu.Lock()
	defer s.ltMu.Unlock()
	if s.ltJobs == nil {
		s.ltJobs = linktest.NewJobManager()
	}
	return s.ltJobs
}

func (s *Server) parseLinktestRunConfig(r *http.Request) (linktest.RunConfig, error) {
	var req linktestAPIRequest
	if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 64<<10)).Decode(&req); err != nil {
		return linktest.RunConfig{}, fmt.Errorf("invalid linktest JSON payload: %w", err)
	}
	host, token, basePort := parseLinktestInput(req.TargetHost, req.Token, req.BasePort)
	if host == "" {
		return linktest.RunConfig{}, errors.New("target_host is required")
	}
	if token == "" || strings.EqualFold(token, "AUTO") {
		token = resolveAutoPairedToken(s.cfg.DataDir, host)
	}
	if token == "" {
		return linktest.RunConfig{}, errors.New("token is required (or pair with Kharej peer first)")
	}
	mode, err := linktest.ParseTestMode(req.Mode)
	if err != nil {
		return linktest.RunConfig{}, err
	}
	if req.PayloadBytes > 50_000_000 {
		return linktest.RunConfig{}, errors.New("payload_bytes cannot exceed 50 MB in panel test")
	}
	cfg := linktest.RunConfig{
		Mode:       mode,
		TargetHost: host,
		BasePort:   basePort,
		WSSPort:    req.WSSPort,
		AsymPort:   req.AsymPort,
		ObfsPort:   req.ObfsPort,
		Token:      token,
		SNI:        strings.TrimSpace(req.SNI),
		Preset:     strings.TrimSpace(req.Preset),
		Protocols:  req.Protocols, Direction: req.Direction, ReverseHost: req.ReverseHost, ReverseBind: req.ReverseBind, ReversePort: req.ReversePort,
		SpoofSourceIPs: req.SpoofSourceIPs,
		PingCount:      req.PingCount,
		PayloadBytes:   req.PayloadBytes,
		StreamCount:    req.StreamCount,
		SpeedDuration:  time.Duration(max(0, min(req.SpeedDurationSec, 30))) * time.Second,
	}
	if c, ok := s.cfg.Backend.(*api.Client); ok {
		cfg.Publish = c.PublishTest
	}
	return cfg, nil
}

func (*Server) handleControlLinktestSpoofPreview(_ context.Context, w http.ResponseWriter, r *http.Request) (any, int, error) {
	var req struct {
		Candidates []string `json:"candidates"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		return nil, http.StatusBadRequest, fmt.Errorf("invalid range preview request: %w", err)
	}
	result, err := linktest.PreviewSpoofCoverage(req.Candidates)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	return result, http.StatusOK, nil
}

func (s *Server) handleControlLinktestSpoofScan(ctx context.Context, _ http.ResponseWriter, r *http.Request) (any, int, error) {
	var req linktestSpoofScanRequest
	if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 64<<10)).Decode(&req); err != nil {
		return nil, http.StatusBadRequest, fmt.Errorf("invalid spoof scan JSON payload: %w", err)
	}
	host, token, basePort := parseLinktestInput(req.TargetHost, req.Token, req.BasePort)
	if host == "" {
		return nil, http.StatusBadRequest, errors.New("target_host is required")
	}
	if token == "" || strings.EqualFold(token, "AUTO") {
		token = resolveAutoPairedToken(s.cfg.DataDir, host)
	}
	if token == "" {
		return nil, http.StatusBadRequest, errors.New("token is required (or pair with Kharej peer first)")
	}
	scanCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	rep, err := linktest.RunSpoofScan(scanCtx, linktest.SpoofScanConfig{
		TargetHost: host,
		BasePort:   basePort,
		AsymPort:   req.AsymPort,
		Token:      token,
		Candidates: req.Candidates,
		ProbesPer:  req.ProbesPer,
	})
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	return rep, http.StatusOK, nil
}

func (s *Server) handleControlLinktest(ctx context.Context, _ http.ResponseWriter, r *http.Request) (any, int, error) {
	cfg, err := s.parseLinktestRunConfig(r)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	if cfg.Mode == "" && cfg.PayloadBytes <= 0 && (cfg.Preset == "" || strings.EqualFold(cfg.Preset, "quick")) {
		cfg.PayloadBytes = 250_000
		if cfg.PingCount <= 0 {
			cfg.PingCount = 3
		}
		cfg.Timeout = 4 * time.Second
	}

	runCtx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()

	rep, err := s.ensureLTJobs().RunExclusive(runCtx, cfg)
	if errors.Is(err, linktest.ErrTestBusy) {
		return nil, http.StatusConflict, err
	}
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	return rep, http.StatusOK, nil
}

func (s *Server) handleControlLinktestStart(_ context.Context, _ http.ResponseWriter, r *http.Request) (any, int, error) {
	cfg, err := s.parseLinktestRunConfig(r)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	if cfg.Mode == "" && cfg.Preset == "" {
		cfg.Preset = string(linktest.PresetBalance)
	}
	jm := s.ensureLTJobs()
	rep, err := jm.StartJob(context.Background(), cfg)
	if errors.Is(err, linktest.ErrTestBusy) {
		return nil, http.StatusConflict, err
	}
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	return rep, http.StatusOK, nil
}

func (s *Server) handleLinktestJobStatus(_ context.Context, r *http.Request) (any, error) {
	jobID := strings.TrimSpace(r.URL.Query().Get("id"))
	if jobID == "" {
		return nil, errors.New("job id is required")
	}
	snap, ok := s.ensureLTJobs().GetJob(jobID)
	if !ok {
		return nil, fmt.Errorf("linktest job %q not found", jobID)
	}
	return snap, nil
}

func (s *Server) handleControlLinktestCancel(_ context.Context, _ http.ResponseWriter, r *http.Request) (any, int, error) {
	jobID := strings.TrimSpace(r.URL.Query().Get("id"))
	if jobID == "" {
		return nil, http.StatusBadRequest, errors.New("job id is required")
	}
	if !s.ensureLTJobs().CancelJob(jobID) {
		return nil, http.StatusNotFound, fmt.Errorf("linktest job %q not found", jobID)
	}
	return map[string]any{"cancelled": true, "job_id": jobID}, http.StatusOK, nil
}

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"raah-daro/internal/localproxy"
	"raah-daro/internal/managed"
	"raah-daro/internal/tunnels"
	"runtime"
	"strconv"
	"sync"
	"time"

	"raah-daro/internal/core"
	"raah-daro/internal/forwarder"
	"raah-daro/internal/identity"
	"raah-daro/internal/logs"
	"raah-daro/internal/metrics"
	"raah-daro/internal/peer"
	"raah-daro/internal/policy"
	"raah-daro/internal/quota"
)

// ServerConfig configures the local Unix domain socket API server.
type ServerConfig struct {
	Managed          *managed.Service
	Profiles         *tunnels.Monitor
	SocketPath       string
	DataDir          string
	LogFilePath      string
	Version          string
	Identity         *identity.Identity
	PeerStore        *peer.Store
	MapStore         *forwarder.MapStore
	PathManager      *core.PathManager
	IngressProvider  func() []*forwarder.IngressListener
	DoctorProvider   func() *DoctorResponse
	OnMappingAdded   func(forwarder.MappingRule) error
	OnMappingRemoved func(id string) error
	StaleAfter       time.Duration
}

// Server exposes read/control endpoints strictly over a local 0600 Unix domain socket.
type Server struct {
	proxy      localproxy.Manager
	cfg        ServerConfig
	startedAt  time.Time
	staleAfter time.Duration

	mu       sync.Mutex
	listener net.Listener
	httpSrv  *http.Server
	stopped  bool
}

// NewServer constructs a local API server with validated dependencies.
func NewServer(cfg ServerConfig) (*Server, error) {
	if cfg.SocketPath == "" {
		return nil, errors.New("socket path cannot be empty")
	}
	if cfg.Identity == nil {
		return nil, errors.New("identity cannot be nil")
	}
	if cfg.PeerStore == nil {
		return nil, errors.New("peer store cannot be nil")
	}
	if cfg.PathManager == nil {
		return nil, errors.New("path manager cannot be nil")
	}

	staleAfter := cfg.StaleAfter
	if staleAfter <= 0 {
		sc := cfg.PathManager.SessionConfig()
		hb := sc.HeartbeatInterval
		if hb <= 0 {
			hb = 3 * time.Second
		}
		staleAfter = 2*hb + time.Second
	}

	s := &Server{
		cfg:        cfg,
		startedAt:  time.Now().UTC(),
		staleAfter: staleAfter,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/v1/proxy", s.handleProxy)
	mux.HandleFunc("/v1/managed", s.handleManaged)
	mux.HandleFunc("/v1/status", s.handleStatus)
	mux.HandleFunc("/v1/test-observation", s.testObservation)
	mux.HandleFunc("/v1/paths", s.handlePaths)
	mux.HandleFunc("/v1/paths/drain", s.handlePathDrain)
	mux.HandleFunc("/v1/peers", s.handlePeers)
	mux.HandleFunc("/v1/peers/remove", s.handlePeerRemove)
	mux.HandleFunc("/v1/mappings", s.handleMappings)
	mux.HandleFunc("/v1/mappings/add", s.handleMappingAdd)
	mux.HandleFunc("/v1/mappings/batch", s.handleMappingBatchAdd)
	mux.HandleFunc("/v1/mappings/limits", s.handleMappingLimits)
	mux.HandleFunc("/v1/mappings/remove", s.handleMappingRemove)
	mux.HandleFunc("/v1/policy", s.handlePolicy)
	mux.HandleFunc("/v1/policy/mode", s.handlePolicyMode)
	mux.HandleFunc("/v1/policy/pin", s.handlePolicyPin)
	mux.HandleFunc("/v1/transports", s.handleTransports)
	mux.HandleFunc("/v1/transports/update", s.handleTransportUpdate)
	mux.HandleFunc("/v1/events", s.handleEvents)
	mux.HandleFunc("/v1/logs", s.handleLogs)
	mux.HandleFunc("/v1/doctor", s.handleDoctor)
	mux.HandleFunc("/metrics", s.handleMetrics)

	s.httpSrv = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      10 * time.Second,
	}
	return s, nil
}

// Start binds the Unix socket with 0600 permissions and begins serving requests.
func (s *Server) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.listener != nil {
		return errors.New("api server already started")
	}

	dir := filepath.Dir(s.cfg.SocketPath)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("failed to create socket directory %s: %w", dir, err)
	}

	// Refuse to clobber a live daemon's socket; remove stale dead socket safely.
	if info, err := os.Lstat(s.cfg.SocketPath); err == nil {
		conn, dialErr := net.DialTimeout("unix", s.cfg.SocketPath, 300*time.Millisecond)
		if dialErr == nil {
			_ = conn.Close()
			return fmt.Errorf("another daemon instance is already listening on %s", s.cfg.SocketPath)
		}
		if info.Mode()&os.ModeSocket == 0 {
			return fmt.Errorf("refusing to overwrite non-socket file %s", s.cfg.SocketPath)
		}
		if rmErr := os.Remove(s.cfg.SocketPath); rmErr != nil {
			return fmt.Errorf("failed to remove stale socket %s: %w", s.cfg.SocketPath, rmErr)
		}
	}

	ln, err := net.Listen("unix", s.cfg.SocketPath)
	if err != nil {
		return fmt.Errorf("failed to listen on unix socket %s: %w", s.cfg.SocketPath, err)
	}
	_ = os.Chmod(s.cfg.SocketPath, 0600)

	s.listener = ln
	s.stopped = false

	go func() {
		_ = s.httpSrv.Serve(ln)
	}()

	return nil
}

// Shutdown gracefully stops the HTTP server and deletes the Unix socket file.
func (s *Server) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return nil
	}
	s.stopped = true
	s.proxy.Do(localproxy.Config{Action: "disable"})
	ln := s.listener
	s.mu.Unlock()

	var err error
	if s.httpSrv != nil {
		err = s.httpSrv.Shutdown(ctx)
	}
	if ln != nil {
		_ = ln.Close()
	}
	_ = os.Remove(s.cfg.SocketPath)
	return err
}

func (s *Server) ingressListeners() []*forwarder.IngressListener {
	if s.cfg.IngressProvider == nil {
		return nil
	}
	return s.cfg.IngressProvider()
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	now := time.Now().UTC()
	snap := s.cfg.PathManager.Snapshot()

	peersCount := len(s.cfg.PeerStore.ListPeers())
	mapsCount := 0
	if s.cfg.MapStore != nil {
		mapsCount = len(s.cfg.MapStore.ListRules())
	}

	var totals ForwarderTotals
	for _, il := range s.ingressListeners() {
		st := il.Stats()
		totals.ActiveStreams += st.ActiveStreams
		totals.TotalStreams += st.TotalStreams
		totals.BytesSent += st.BytesSent
		totals.BytesReceived += st.BytesReceived
		totals.PacketsSent += st.PacketsSent
		totals.PacketsReceived += st.PacketsReceived
		totals.PacketsDropped += st.PacketsDropped
	}

	pathStates := make(map[string]int)
	for _, p := range snap.ActivePaths {
		pathStates[string(p.Info.State)]++
	}
	var bestPathID string
	var bestPathScore float64
	if bestInfo, err := s.cfg.PathManager.PreviewBestPath(); err == nil {
		bestPathID = bestInfo.PathID
		bestPathScore = bestInfo.Score
	}
	polCfg := s.cfg.PathManager.PolicyConfig()
	rSnap := s.cfg.PathManager.RouterSnapshot()
	reach := s.cfg.PathManager.PeerReachability()
	fbState, fbBackups := s.cfg.PathManager.FallbackSnapshot()

	var quotaSnap *quota.Snapshot
	var restartEvery time.Duration
	if polCfg.Quota.RestartEvery != "" {
		restartEvery, _ = time.ParseDuration(polCfg.Quota.RestartEvery)
	}
	if tr, qErr := quota.NewTracker(quota.Config{
		LimitBytes:   polCfg.Quota.LimitBytes,
		WarnPercent:  polCfg.Quota.WarnPercent,
		Enforce:      polCfg.Quota.Enforce,
		RestartEvery: restartEvery,
		RestartAtUTC: polCfg.Quota.RestartAtUTC,
	}); qErr == nil {
		if s.cfg.DataDir != "" {
			_ = tr.Load(filepath.Join(s.cfg.DataDir, "quota.json"))
		}
		tr.Add(uint64(max(0, totals.BytesSent)), uint64(max(0, totals.BytesReceived)))
		qSnapVal := tr.Snapshot()
		quotaSnap = &qSnapVal
	}

	resp := StatusResponse{
		Profiles:          s.cfg.Profiles.Snapshot(),
		DaemonRunning:     true,
		Version:           s.cfg.Version,
		NodeID:            s.cfg.Identity.NodeID,
		Role:              s.cfg.Identity.Role,
		Fingerprint:       s.cfg.Identity.Fingerprint,
		StartedAt:         s.startedAt,
		UptimeSeconds:     now.Sub(s.startedAt).Seconds(),
		MaxWarmPaths:      snap.MaxWarmPaths,
		ActivePathsCount:  len(snap.ActivePaths),
		ConnectorsCount:   len(snap.Connectors),
		PeersCount:        peersCount,
		MappingsCount:     mapsCount,
		BestPathID:        bestPathID,
		BestPathScore:     bestPathScore,
		RoutingMode:       polCfg.Mode,
		LastSwitchReason:  rSnap.LastDecision.Reason,
		PathStates:        pathStates,
		PeerReachable:     reach.PeerReachable,
		LastPeerSeenAt:    reach.LastPeerSeenAt,
		UnreachableSince:  reach.UnreachableSince,
		LatestEventSeq:    reach.LatestEventSeq,
		Totals:            totals,
		Quota:             quotaSnap,
		FallbackState:     string(fbState),
		BackupEndpoints:   fbBackups,
		StaleThresholdSec: s.staleAfter.Seconds(),
		ObservedAt:        now,
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handlePaths(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	now := time.Now().UTC()
	snap := s.cfg.PathManager.Snapshot()

	entries := make([]PathEntry, 0, len(snap.ActivePaths))
	for _, p := range snap.ActivePaths {
		age := now.Sub(p.Info.LastSeen)
		if age < 0 {
			age = 0
		}
		pathStaleAfter := s.staleAfter
		if p.Info.AdaptiveHeartbeat > 0 {
			adapStale := 2*p.Info.AdaptiveHeartbeat + time.Second
			if adapStale > pathStaleAfter {
				pathStaleAfter = adapStale
			}
		}
		entries = append(entries, PathEntry{
			PathSnapshot: p,
			Stale:        age > pathStaleAfter,
			AgeSeconds:   age.Seconds(),
			ObservedAt:   now,
		})
	}

	resp := PathsResponse{
		NodeID:            snap.NodeID,
		Role:              snap.Role,
		MaxWarmPaths:      snap.MaxWarmPaths,
		ActivePaths:       entries,
		Connectors:        snap.Connectors,
		StaleThresholdSec: s.staleAfter.Seconds(),
		ObservedAt:        now,
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handlePeers(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	resp := PeersResponse{
		Peers:      s.cfg.PeerStore.ListPeers(),
		ObservedAt: time.Now().UTC(),
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handlePeerRemove(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req PeerRemoveRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("invalid request body: %v", err))
		return
	}
	if req.NodeID == "" {
		writeJSONError(w, http.StatusBadRequest, "node_id is required")
		return
	}

	if err := s.cfg.PeerStore.RemovePeer(req.NodeID); err != nil {
		writeJSONError(w, http.StatusNotFound, err.Error())
		return
	}

	// Enforce immediate revocation on active mTLS sessions belonging to this peer
	closedCount := s.cfg.PathManager.DisconnectPeer(req.NodeID)

	resp := PeerRemoveResponse{
		Removed:              true,
		NodeID:               req.NodeID,
		DisconnectedSessions: closedCount,
		ObservedAt:           time.Now().UTC(),
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleMappings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	liveByRule := make(map[string]*forwarder.IngressListener)
	for _, il := range s.ingressListeners() {
		liveByRule[il.Rule().ID] = il
	}

	var entries []MappingStatsEntry
	if s.cfg.MapStore != nil {
		for _, rule := range s.cfg.MapStore.ListRules() {
			entry := MappingStatsEntry{Rule: *rule}
			if il, ok := liveByRule[rule.ID]; ok {
				st := il.Stats()
				entry.Bound = true
				entry.BoundAddr = il.Addr().String()
				entry.ActiveStreams = st.ActiveStreams
				entry.TotalStreams = st.TotalStreams
				entry.BytesSent = st.BytesSent
				entry.BytesReceived = st.BytesReceived
				entry.PacketsSent = st.PacketsSent
				entry.PacketsReceived = st.PacketsReceived
				entry.PacketsDropped = st.PacketsDropped
				entry.ResumedStreams = st.ResumedStreams
				entry.MaxResumeMS = st.MaxResumeMS
				entry.MaxResumeGapMS = st.MaxResumeGapMS
				entry.QuotaExceeded = st.QuotaExceeded
			}
			entries = append(entries, entry)
		}
	}
	if entries == nil {
		entries = []MappingStatsEntry{}
	}

	resp := MappingsResponse{
		Mappings:   entries,
		ObservedAt: time.Now().UTC(),
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleMappingAdd(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.cfg.MapStore == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "mapping store unavailable")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req MappingAddRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("invalid request body: %v", err))
		return
	}
	proto := req.Protocol
	if proto == "" {
		proto = forwarder.ProtoTCP
	}
	rule, err := s.cfg.MapStore.AddRuleWithOptions(forwarder.AddRuleOptions{
		Protocol:      proto,
		ListenAddr:    req.ListenAddr,
		TargetAddr:    req.TargetAddr,
		ProxyProtocol: req.ProxyProtocol,
		QuotaBytes:    req.QuotaBytes,
		RateLimitMbps: req.RateLimitMbps,
	})
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	hotApplied := false
	var warnMsg string
	if s.cfg.OnMappingAdded != nil {
		if bindErr := s.cfg.OnMappingAdded(*rule); bindErr != nil {
			_ = s.cfg.MapStore.RemoveRule(rule.ID)
			writeJSONError(w, http.StatusConflict, fmt.Sprintf("failed to bind live listener: %v", bindErr))
			return
		}
		hotApplied = true
	} else {
		warnMsg = "mapping saved to disk; daemon live bind hook unavailable"
	}

	writeJSON(w, http.StatusOK, MappingMutateResponse{
		Rule:          rule,
		HotApplied:    hotApplied,
		Warning:       warnMsg,
		MappingsCount: len(s.cfg.MapStore.ListRules()),
		ObservedAt:    time.Now().UTC(),
	})
}

func (s *Server) handleMappingBatchAdd(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.cfg.MapStore == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "mapping store unavailable")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req MappingBatchAddRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("invalid request body: %v", err))
		return
	}
	if len(req.Rules) == 0 {
		writeJSONError(w, http.StatusBadRequest, "rules list cannot be empty")
		return
	}
	if len(req.Rules) > 200 {
		writeJSONError(w, http.StatusBadRequest, "cannot add more than 200 rules in a single batch")
		return
	}

	opts := make([]forwarder.AddRuleOptions, 0, len(req.Rules))
	for _, item := range req.Rules {
		proto := item.Protocol
		if proto == "" {
			proto = forwarder.ProtoTCP
		}
		opts = append(opts, forwarder.AddRuleOptions{
			Protocol:      proto,
			ListenAddr:    item.ListenAddr,
			TargetAddr:    item.TargetAddr,
			ProxyProtocol: item.ProxyProtocol,
			QuotaBytes:    item.QuotaBytes,
			RateLimitMbps: item.RateLimitMbps,
		})
	}

	rules, err := s.cfg.MapStore.AddRulesBatch(opts)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	hotApplied := false
	var warnMsg string
	if s.cfg.OnMappingAdded != nil {
		bound := make([]*forwarder.MappingRule, 0, len(rules))
		for _, rule := range rules {
			if bindErr := s.cfg.OnMappingAdded(*rule); bindErr != nil {
				for i := len(bound) - 1; i >= 0; i-- {
					if s.cfg.OnMappingRemoved != nil {
						_ = s.cfg.OnMappingRemoved(bound[i].ID)
					}
				}
				for _, cr := range rules {
					_ = s.cfg.MapStore.RemoveRule(cr.ID)
				}
				writeJSONError(w, http.StatusConflict, fmt.Sprintf("failed to bind live listener for %s (%s): %v", rule.ListenAddr, rule.Protocol, bindErr))
				return
			}
			bound = append(bound, rule)
		}
		hotApplied = true
	} else {
		warnMsg = "mappings saved to disk; daemon live bind hook unavailable"
	}

	writeJSON(w, http.StatusOK, MappingBatchMutateResponse{
		Added:         rules,
		AddedCount:    len(rules),
		HotApplied:    hotApplied,
		Warning:       warnMsg,
		MappingsCount: len(s.cfg.MapStore.ListRules()),
		ObservedAt:    time.Now().UTC(),
	})
}

func (s *Server) handleMappingLimits(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.cfg.MapStore == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "mapping store unavailable")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req MappingLimitsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("invalid request body: %v", err))
		return
	}
	if req.ID == "" {
		writeJSONError(w, http.StatusBadRequest, "mapping rule id is required")
		return
	}
	rule, err := s.cfg.MapStore.UpdateRuleLimits(req.ID, req.QuotaBytes, req.RateLimitMbps)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	hotApplied := false
	for _, il := range s.ingressListeners() {
		if il.Rule().ID == req.ID {
			if req.ResetUsage {
				il.ResetQuota()
			}
			il.SetLimits(req.QuotaBytes, req.RateLimitMbps)
			hotApplied = true
			break
		}
	}
	writeJSON(w, http.StatusOK, MappingMutateResponse{
		Rule:          rule,
		HotApplied:    hotApplied,
		MappingsCount: len(s.cfg.MapStore.ListRules()),
		ObservedAt:    time.Now().UTC(),
	})
}

func (s *Server) handleMappingRemove(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.cfg.MapStore == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "mapping store unavailable")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req MappingRemoveRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("invalid request body: %v", err))
		return
	}
	if req.ID == "" {
		writeJSONError(w, http.StatusBadRequest, "mapping rule id is required")
		return
	}

	var removedRule *forwarder.MappingRule
	for _, rRule := range s.cfg.MapStore.ListRules() {
		if rRule.ID == req.ID {
			copyRule := *rRule
			removedRule = &copyRule
			break
		}
	}

	if err := s.cfg.MapStore.RemoveRule(req.ID); err != nil {
		writeJSONError(w, http.StatusNotFound, err.Error())
		return
	}

	hotApplied := false
	var warnMsg string
	if s.cfg.OnMappingRemoved != nil {
		if remErr := s.cfg.OnMappingRemoved(req.ID); remErr != nil {
			warnMsg = remErr.Error()
		} else {
			hotApplied = true
		}
	}

	writeJSON(w, http.StatusOK, MappingMutateResponse{
		Removed:       removedRule,
		HotApplied:    hotApplied,
		Warning:       warnMsg,
		MappingsCount: len(s.cfg.MapStore.ListRules()),
		ObservedAt:    time.Now().UTC(),
	})
}

func (s *Server) buildPolicyResponse(cfg policy.PolicyConfig) PolicyResponse {
	return PolicyResponse{
		FilePath:    s.cfg.PathManager.PolicyFilePath(),
		FileExists:  s.cfg.PathManager.PolicyFileExists(),
		Policy:      cfg,
		RouterState: s.cfg.PathManager.RouterSnapshot(),
		ObservedAt:  time.Now().UTC(),
	}
}

func (s *Server) handlePolicy(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, s.buildPolicyResponse(s.cfg.PathManager.PolicyConfig()))
}

func (s *Server) handlePolicyMode(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req PolicyModeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("invalid request body: %v", err))
		return
	}
	cfg, err := s.cfg.PathManager.SetMode(req.Mode, "api")
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.buildPolicyResponse(cfg))
}

func (s *Server) handlePolicyPin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req PolicyPinRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("invalid request body: %v", err))
		return
	}
	cfg, err := s.cfg.PathManager.SetPin(req.PathID, req.Carrier, req.Strict, req.Unpin, "api")
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.buildPolicyResponse(cfg))
}

func (s *Server) handlePathDrain(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req PathDrainRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("invalid request body: %v", err))
		return
	}
	cfg, err := s.cfg.PathManager.SetDrain(req.PathID, req.Drain, "api")
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.buildPolicyResponse(cfg))
}

func (s *Server) handleTransports(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, TransportsResponse{
		Transports: s.cfg.PathManager.TransportEntries(),
		ObservedAt: time.Now().UTC(),
	})
}

func (s *Server) handleTransportUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req TransportUpdateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("invalid request body: %v", err))
		return
	}
	if _, err := s.cfg.PathManager.SetTransport(req.Name, req.Enabled, req.EligibleFor, req.Role, "api"); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, TransportsResponse{
		Transports: s.cfg.PathManager.TransportEntries(),
		ObservedAt: time.Now().UTC(),
	})
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	var sinceSeq uint64
	if raw := r.URL.Query().Get("since_seq"); raw != "" {
		if parsed, err := strconv.ParseUint(raw, 10, 64); err == nil {
			sinceSeq = parsed
		}
	}
	limit := 100
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			limit = parsed
		}
	}
	if limit > core.DefaultMaxEvents {
		limit = core.DefaultMaxEvents
	}

	events, latestSeq := s.cfg.PathManager.Events(sinceSeq, limit)
	reach := s.cfg.PathManager.PeerReachability()

	writeJSON(w, http.StatusOK, EventsResponse{
		NodeID:           s.cfg.Identity.NodeID,
		Role:             s.cfg.Identity.Role,
		Events:           events,
		LatestSeq:        latestSeq,
		PeerReachable:    reach.PeerReachable,
		LastPeerSeenAt:   reach.LastPeerSeenAt,
		UnreachableSince: reach.UnreachableSince,
		ObservedAt:       time.Now().UTC(),
	})
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	tail := 50
	if raw := r.URL.Query().Get("tail"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			tail = parsed
		}
	}
	if tail > 500 {
		tail = 500
	}

	logPath := s.cfg.LogFilePath
	if logPath == "" && s.cfg.DataDir != "" {
		logPath = logs.LogFilePath(s.cfg.DataDir)
	}
	if logPath == "" {
		writeJSON(w, http.StatusOK, LogsResponse{
			Count:      0,
			Entries:    []logs.LogEntry{},
			ObservedAt: time.Now().UTC(),
		})
		return
	}

	entries, err := logs.ReadTail(logPath, tail)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, fmt.Sprintf("failed to read logs: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, LogsResponse{
		LogFile:    logPath,
		Count:      len(entries),
		Entries:    entries,
		ObservedAt: time.Now().UTC(),
	})
}

func (s *Server) handleDoctor(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.cfg.DoctorProvider != nil {
		if rep := s.cfg.DoctorProvider(); rep != nil {
			writeJSON(w, http.StatusOK, rep)
			return
		}
	}

	peersCount := len(s.cfg.PeerStore.ListPeers())
	mapsCount := 0
	if s.cfg.MapStore != nil {
		mapsCount = len(s.cfg.MapStore.ListRules())
	}
	checks := []DiagnosticCheck{
		{
			Name:    "identity_integrity",
			Status:  "PASS",
			Summary: fmt.Sprintf("Ed25519 identity loaded in daemon (node_id=%s role=%s)", s.cfg.Identity.NodeID, s.cfg.Identity.Role),
		},
		{
			Name:    "stores_integrity",
			Status:  "PASS",
			Summary: fmt.Sprintf("%d paired peer(s), %d mapping rule(s)", peersCount, mapsCount),
		},
		{
			Name:    "daemon_runtime",
			Status:  "PASS",
			Summary: fmt.Sprintf("daemon active on %s", s.cfg.SocketPath),
		},
	}
	writeJSON(w, http.StatusOK, DoctorResponse{
		ObservedAt:    time.Now().UTC(),
		DataDir:       s.cfg.DataDir,
		OS:            runtime.GOOS,
		Arch:          runtime.GOARCH,
		OverallStatus: "PASS",
		PassCount:     len(checks),
		Checks:        checks,
	})
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	now := time.Now().UTC()
	snap := s.cfg.PathManager.Snapshot()
	reach := s.cfg.PathManager.PeerReachability()

	var bestScore float64
	if bestInfo, err := s.cfg.PathManager.PreviewBestPath(); err == nil {
		bestScore = bestInfo.Score
	}

	var totals metrics.ForwarderTotals
	liveByRule := make(map[string]*forwarder.IngressListener)
	for _, il := range s.ingressListeners() {
		liveByRule[il.Rule().ID] = il
		st := il.Stats()
		totals.ActiveStreams += st.ActiveStreams
		totals.TotalStreams += st.TotalStreams
		totals.BytesSent += st.BytesSent
		totals.BytesReceived += st.BytesReceived
		totals.PacketsSent += st.PacketsSent
		totals.PacketsReceived += st.PacketsReceived
		totals.PacketsDropped += st.PacketsDropped
	}

	pathMetrics := make([]metrics.PathMetric, 0, len(snap.ActivePaths))
	for _, p := range snap.ActivePaths {
		pathMetrics = append(pathMetrics, metrics.PathMetric{
			PathID:      p.Info.PathID,
			Carrier:     p.Info.Carrier,
			Direction:   string(p.Direction),
			State:       string(p.Info.State),
			Score:       p.Info.Score,
			EWMARTT:     p.Info.EWMARTT,
			Jitter:      p.Info.Jitter,
			LossRate:    p.Info.LossRate,
			RetransRate: p.Info.RetransRate,
			GoodputBps:  p.Info.GoodputBps,
		})
	}

	var mapMetrics []metrics.MappingMetric
	mapsCount := 0
	if s.cfg.MapStore != nil {
		rules := s.cfg.MapStore.ListRules()
		mapsCount = len(rules)
		for _, rule := range rules {
			mm := metrics.MappingMetric{
				ID:            rule.ID,
				Protocol:      rule.Protocol,
				ListenAddr:    rule.ListenAddr,
				ProxyProtocol: rule.ProxyProtocol,
			}
			if il, ok := liveByRule[rule.ID]; ok {
				st := il.Stats()
				mm.Bound = true
				mm.ActiveStreams = st.ActiveStreams
				mm.TotalStreams = st.TotalStreams
				mm.BytesSent = st.BytesSent
				mm.BytesReceived = st.BytesReceived
				mm.PacketsSent = st.PacketsSent
				mm.PacketsReceived = st.PacketsReceived
				mm.PacketsDropped = st.PacketsDropped
			}
			mapMetrics = append(mapMetrics, mm)
		}
	}

	var trMetrics []metrics.TransportMetric
	for _, tr := range s.cfg.PathManager.TransportEntries() {
		trMetrics = append(trMetrics, metrics.TransportMetric{
			Name:                tr.Spec.Name,
			Role:                tr.Spec.Role,
			Enabled:             tr.Spec.Enabled,
			Available:           tr.Availability.Available,
			ActivePaths:         tr.Availability.ActivePaths,
			ConsecutiveFailures: int64(tr.Availability.ConsecutiveFailures),
		})
	}

	body := metrics.FormatPrometheus(metrics.Snapshot{
		NodeID:           s.cfg.Identity.NodeID,
		Role:             s.cfg.Identity.Role,
		Version:          s.cfg.Version,
		DaemonRunning:    true,
		PeerReachable:    reach.PeerReachable,
		UptimeSeconds:    now.Sub(s.startedAt).Seconds(),
		MaxWarmPaths:     snap.MaxWarmPaths,
		ActivePathsCount: len(snap.ActivePaths),
		ConnectorsCount:  len(snap.Connectors),
		PeersCount:       len(s.cfg.PeerStore.ListPeers()),
		MappingsCount:    mapsCount,
		BestPathScore:    bestScore,
		Totals:           totals,
		Paths:            pathMetrics,
		Mappings:         mapMetrics,
		Transports:       trMetrics,
	})

	w.Header().Set("Content-Type", metrics.ContentType)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(body))
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeJSONError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, ErrorResponse{Error: msg})
}

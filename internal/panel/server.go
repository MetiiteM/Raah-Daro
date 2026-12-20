package panel

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"raah-daro/internal/api"
	"raah-daro/internal/core"
	"raah-daro/internal/forwarder"
	"raah-daro/internal/linktest"
	"raah-daro/internal/logs"
	"raah-daro/internal/metrics"
	"raah-daro/internal/pairing"
	"raah-daro/internal/peer"
	"raah-daro/internal/policy"
	"raah-daro/web"
)

const (
	// DefaultListenAddr binds strictly to loopback by default so the panel is never exposed accidentally.
	DefaultListenAddr = "127.0.0.1:8088"
	sessionCookieName = "raah_daro_session"
	defaultSessionTTL = 24 * time.Hour
	longSessionTTL    = 7 * 24 * time.Hour
)

// Backend defines the strictly read-only daemon query contract required by the web panel.
// Mutating daemon RPCs are isolated in ControlBackend so read-only deployments cannot mutate state.
type Backend interface {
	GetStatus(ctx context.Context) (*api.StatusResponse, error)
	GetPaths(ctx context.Context) (*api.PathsResponse, error)
	GetPeers(ctx context.Context) (*api.PeersResponse, error)
	GetMappings(ctx context.Context) (*api.MappingsResponse, error)
	GetPolicy(ctx context.Context) (*api.PolicyResponse, error)
	GetTransports(ctx context.Context) (*api.TransportsResponse, error)
	GetEvents(ctx context.Context, sinceSeq uint64, limit int) (*api.EventsResponse, error)
	GetLogs(ctx context.Context, tail int) (*api.LogsResponse, error)
	GetDoctor(ctx context.Context) (*api.DoctorResponse, error)
	GetMetrics(ctx context.Context) (string, error)
}

// ControlBackend defines optional authenticated management RPCs when EnableControls is true.
// Keeping it distinct from Backend guarantees read-only deployments remain strictly non-mutating.
type ControlBackend interface {
	SetPolicyMode(ctx context.Context, mode policy.Mode) (*api.PolicyResponse, error)
	SetPolicyPin(ctx context.Context, req api.PolicyPinRequest) (*api.PolicyResponse, error)
	SetPathDrain(ctx context.Context, pathID string, drain bool) (*api.PolicyResponse, error)
	UpdateTransport(ctx context.Context, req api.TransportUpdateRequest) (*api.TransportsResponse, error)
	RemovePeer(ctx context.Context, nodeID string) (*api.PeerRemoveResponse, error)
}

// MappingControlBackend extends ControlBackend with live port-mapping add/remove operations.
type MappingControlBackend interface {
	AddMapping(ctx context.Context, req api.MappingAddRequest) (*api.MappingMutateResponse, error)
	RemoveMapping(ctx context.Context, id string) (*api.MappingMutateResponse, error)
}

// MappingBatchControlBackend extends ControlBackend with atomic batch port-mapping creation.
type MappingBatchControlBackend interface {
	AddMappingsBatch(ctx context.Context, req api.MappingBatchAddRequest) (*api.MappingBatchMutateResponse, error)
}

// MappingLimitsControlBackend extends ControlBackend with live per-port quota/rate adjustments.
type MappingLimitsControlBackend interface {
	UpdateMappingLimits(ctx context.Context, req api.MappingLimitsRequest) (*api.MappingMutateResponse, error)
}

// CapabilitiesResponse advertises active panel security/control modes to the UI.
type CapabilitiesResponse struct {
	ControlsEnabled bool      `json:"controls_enabled"`
	TOTPEnabled     bool      `json:"totp_enabled"`
	TLSEnabled      bool      `json:"tls_enabled"`
	BasePath        string    `json:"base_path"`
	PasskeysCount   int       `json:"passkeys_count"`
	ObservedAt      time.Time `json:"observed_at"`
}

// Config configures the embedded web monitoring/management panel HTTP/HTTPS server.
type Config struct {
	ListenAddr         string
	BasePath           string
	Domain             string
	TLSMode            TLSMode
	TLSCertPath        string
	TLSKeyPath         string
	DataDir            string
	AllowLocalXrayScan bool
	Backend            Backend
	ControlBackend     ControlBackend
	EnableControls     bool
	AuthToken          string
	TOTPSecret         string
	Username           string
	PasswordHash       string
	SessionSecretB64   string
	AllowRemoteNoAuth  bool
	RequestTimeout     time.Duration

	ExplicitListenAddr bool
	ExplicitBasePath   bool
	ExplicitTLSMode    bool
	ExplicitControls   bool
}

func (c Config) withDefaults() Config {
	if c.RequestTimeout <= 0 {
		c.RequestTimeout = 5 * time.Second
	}
	c.AuthToken = strings.TrimSpace(c.AuthToken)
	c.TOTPSecret = strings.TrimSpace(c.TOTPSecret)
	c.Username = strings.TrimSpace(c.Username)
	c.BasePath = strings.TrimSpace(c.BasePath)
	c.TLSCertPath = strings.TrimSpace(c.TLSCertPath)
	c.TLSKeyPath = strings.TrimSpace(c.TLSKeyPath)
	return c
}

// IsLoopbackHost reports whether host refers exclusively to local loopback.
func IsLoopbackHost(host string) bool {
	h := strings.TrimSpace(strings.TrimSuffix(host, "."))
	if strings.EqualFold(h, "localhost") {
		return true
	}
	if zoneIdx := strings.IndexByte(h, '%'); zoneIdx >= 0 {
		h = h[:zoneIdx]
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// ValidateListenAddr enforces safe loopback-by-default panel binding unless explicitly authenticated or overridden.
func ValidateListenAddr(listenAddr, authToken string, allowRemoteNoAuth bool) error {
	return ValidateListenAddrWithAuth(listenAddr, strings.TrimSpace(authToken) != "", allowRemoteNoAuth)
}

// ValidateListenAddrWithAuth enforces safe loopback-by-default binding when any remote credential auth is configured.
func ValidateListenAddrWithAuth(listenAddr string, hasAuth, allowRemoteNoAuth bool) error {
	host, _, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return fmt.Errorf("invalid panel listen address %q: %w", listenAddr, err)
	}
	if !IsLoopbackHost(host) && !hasAuth && !allowRemoteNoAuth {
		return fmt.Errorf("refusing to bind read-only web panel on non-loopback address %q without authentication (set panel password/token or --panel-allow-remote)", listenAddr)
	}
	return nil
}

type authFailureTracker struct {
	failures    int
	lockedUntil time.Time
	lastAttempt time.Time
}

type pendingTOTPSecret struct {
	Secret    string
	CreatedAt time.Time
}

// Server serves the embedded Persian RTL static UI, monitoring endpoints, offline WebAuthn, and optional authenticated controls.
type Server struct {
	cfg         Config
	cfgStore    *ConfigStore
	coord       coordState
	availCtl    ControlBackend
	webAuthn    *WebAuthnManager
	staticFS    fs.FS
	staticETags map[string]string
	mux         *http.ServeMux

	stateMu        sync.RWMutex
	listenAddr     string
	basePath       string
	domain         string
	tlsMode        TLSMode
	tlsCertPath    string
	tlsKeyPath     string
	enableControls bool
	tokenSum       [32]byte
	hasToken       bool
	username       string
	passwordHash   string
	totpSecret     string
	totp           *TOTPVerifier
	recoveryHashes []string
	passkeys       []PanelPasskey
	sessionKey     []byte

	activeCert atomic.Pointer[tls.Certificate]

	pendingMu   sync.Mutex
	pendingTOTP map[string]pendingTOTPSecret

	rateMu sync.Mutex
	fails  map[string]*authFailureTracker

	pairMu         sync.Mutex
	activePairSrv  *pairing.Server
	activePairMgr  *pairing.Manager
	activePairCode *pairing.PairingCode
	activePairRaw  string
	activePairExp  time.Time
	activePairQR   string
	activePairAddr string
	activePaired   *peer.Peer

	ltMu             sync.Mutex
	activeLTSrv      *linktest.Server
	activeLTExp      time.Time
	activeLTHostHint string
	activeLTCode     string
	activeLTTimer    *time.Timer
	ltJobs           *linktest.JobManager

	mu       sync.Mutex
	listener net.Listener
	httpSrv  *http.Server
	stopped  bool
}

// NewServer constructs a web panel server backed by a Backend (and optional ControlBackend / persistent DataDir auth).
func NewServer(cfg Config) (*Server, error) {
	cfg = cfg.withDefaults()
	if cfg.Backend == nil {
		return nil, errors.New("panel backend cannot be nil")
	}

	var cfgStore *ConfigStore
	var stored PanelConfigFile
	if cfg.DataDir != "" {
		cs, err := OpenConfigStore(cfg.DataDir)
		if err != nil {
			return nil, fmt.Errorf("failed to open panel config store: %w", err)
		}
		cfgStore = cs
		stored = cs.Snapshot()
	}

	// Merge persistent config with explicit CLI flags / env defaults cleanly.
	effListen := cfg.ListenAddr
	if !cfg.ExplicitListenAddr && stored.ListenAddr != "" {
		effListen = stored.ListenAddr
	}
	if strings.TrimSpace(effListen) == "" {
		effListen = DefaultListenAddr
	}

	effBasePath := cfg.BasePath
	if !cfg.ExplicitBasePath && stored.BasePath != "" {
		effBasePath = stored.BasePath
	}
	normBase, err := NormalizeBasePath(effBasePath)
	if err != nil {
		return nil, fmt.Errorf("invalid panel base_path: %w", err)
	}

	effTLSMode := cfg.TLSMode
	if !cfg.ExplicitTLSMode && stored.TLSMode != "" {
		effTLSMode = stored.TLSMode
	}
	if effTLSMode == "" {
		effTLSMode = TLSModeOff
	}
	normTLSMode, err := NormalizeTLSMode(string(effTLSMode))
	if err != nil {
		return nil, err
	}

	effCertPath := cfg.TLSCertPath
	if effCertPath == "" {
		effCertPath = stored.TLSCertPath
	}
	effKeyPath := cfg.TLSKeyPath
	if effKeyPath == "" {
		effKeyPath = stored.TLSKeyPath
	}
	effDomain := strings.TrimSpace(cfg.Domain)
	if effDomain == "" {
		effDomain = strings.TrimSpace(stored.Domain)
	}

	effControls := cfg.EnableControls
	if !cfg.ExplicitControls && stored.ControlsEnabled != nil {
		effControls = *stored.ControlsEnabled
	}

	effUser := cfg.Username
	if effUser == "" {
		effUser = stored.Username
	}
	effPassHash := cfg.PasswordHash
	if effPassHash == "" {
		effPassHash = stored.PasswordHash
	}
	effTOTP := cfg.TOTPSecret
	if effTOTP == "" {
		effTOTP = stored.TOTPSecret
	}

	hasPasswordAuth := effUser != "" && effPassHash != ""
	hasCredAuth := cfg.AuthToken != "" || hasPasswordAuth || len(stored.Passkeys) > 0

	if err := ValidateListenAddrWithAuth(effListen, hasCredAuth, cfg.AllowRemoteNoAuth); err != nil {
		return nil, err
	}

	availCtrl := cfg.ControlBackend
	if availCtrl == nil {
		if cb, ok := cfg.Backend.(ControlBackend); ok {
			availCtrl = cb
		}
	}

	if effControls {
		host, _, _ := net.SplitHostPort(effListen)
		if !IsLoopbackHost(host) && !hasCredAuth {
			return nil, fmt.Errorf("refusing to enable interactive web panel controls on non-loopback address %q without authentication", effListen)
		}
		if availCtrl == nil {
			return nil, errors.New("panel interactive controls enabled, but backend does not implement ControlBackend")
		}
	}

	var totpVerifier *TOTPVerifier
	if effTOTP != "" {
		v, err := NewTOTPVerifier(effTOTP)
		if err != nil {
			return nil, fmt.Errorf("invalid panel TOTP secret: %w", err)
		}
		totpVerifier = v
	}

	sessionKey, err := resolveSessionKey(cfg.SessionSecretB64, stored.SessionSecretB64)
	if err != nil {
		return nil, err
	}

	staticFS, err := web.StaticFS()
	if err != nil {
		return nil, fmt.Errorf("failed to open embedded web assets: %w", err)
	}

	s := &Server{
		cfg:            cfg,
		cfgStore:       cfgStore,
		availCtl:       availCtrl,
		webAuthn:       NewWebAuthnManager(),
		staticFS:       staticFS,
		staticETags:    buildStaticETags(staticFS),
		listenAddr:     effListen,
		basePath:       normBase,
		domain:         effDomain,
		tlsMode:        normTLSMode,
		tlsCertPath:    effCertPath,
		tlsKeyPath:     effKeyPath,
		enableControls: effControls,
		username:       effUser,
		passwordHash:   effPassHash,
		totpSecret:     effTOTP,
		totp:           totpVerifier,
		recoveryHashes: append([]string(nil), stored.RecoveryCodeHashes...),
		passkeys:       append([]PanelPasskey(nil), stored.Passkeys...),
		sessionKey:     sessionKey,
		pendingTOTP:    make(map[string]pendingTOTPSecret),
		fails:          make(map[string]*authFailureTracker),
	}
	if cfg.AuthToken != "" {
		s.tokenSum = sha256.Sum256([]byte(cfg.AuthToken))
		s.hasToken = true
	}

	if normTLSMode != TLSModeOff {
		cert, certPath, keyPath, err := s.prepareTLSCertificate(normTLSMode, effCertPath, effKeyPath, effListen)
		if err != nil {
			return nil, err
		}
		s.tlsCertPath = certPath
		s.tlsKeyPath = keyPath
		s.activeCert.Store(cert)
	}

	s.mux = s.buildMux()
	s.httpSrv = s.newHTTPServer()
	return s, nil
}

func resolveSessionKey(cfgB64, storedB64 string) ([]byte, error) {
	for _, raw := range []string{cfgB64, storedB64} {
		if raw == "" {
			continue
		}
		if b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(raw)); err == nil && len(b) >= 32 {
			return b[:32], nil
		}
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("failed to initialize session HMAC key: %w", err)
	}
	return key, nil
}

func (s *Server) newHTTPServer() *http.Server {
	return &http.Server{
		Handler:           gzipMiddleware(s.wrapRootHandler()),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
}

func (s *Server) buildMux() *http.ServeMux {
	mux := http.NewServeMux()

	// Auth ceremony endpoints (always work within BasePath so login operates cleanly in both read-only & interactive modes)
	mux.HandleFunc("/api/v1/auth/status", s.handleAuthStatus)
	mux.HandleFunc("/api/v1/auth/login", s.handleAuthLogin)
	mux.HandleFunc("/api/v1/auth/logout", s.handleAuthLogout)
	mux.HandleFunc("/api/v1/auth/passkey/login/options", s.handlePasskeyLoginOptions)
	mux.HandleFunc("/api/v1/auth/passkey/login/finish", s.handlePasskeyLoginFinish)

	// Read-only telemetry endpoints
	mux.HandleFunc("/api/v1/capabilities", s.handleReadOnlyAPI(func(_ context.Context, _ *http.Request) (any, error) {
		s.stateMu.RLock()
		ctrlOn := s.enableControls && s.availCtl != nil
		totpOn := s.totp != nil
		tlsOn := s.tlsMode != TLSModeOff
		bp := s.basePath
		pkCount := len(s.passkeys)
		s.stateMu.RUnlock()
		return CapabilitiesResponse{
			ControlsEnabled: ctrlOn,
			TOTPEnabled:     totpOn,
			TLSEnabled:      tlsOn,
			BasePath:        bp,
			PasskeysCount:   pkCount,
			ObservedAt:      time.Now().UTC(),
		}, nil
	}))
	mux.HandleFunc("/api/v1/status", s.handleReadOnlyAPI(func(ctx context.Context, _ *http.Request) (any, error) {
		return s.cfg.Backend.GetStatus(ctx)
	}))
	mux.HandleFunc("/api/v1/paths", s.handleReadOnlyAPI(func(ctx context.Context, _ *http.Request) (any, error) {
		return s.cfg.Backend.GetPaths(ctx)
	}))
	mux.HandleFunc("/api/v1/peers", s.handleReadOnlyAPI(func(ctx context.Context, _ *http.Request) (any, error) {
		return s.cfg.Backend.GetPeers(ctx)
	}))
	mux.HandleFunc("/api/v1/mappings", s.handleReadOnlyAPI(func(ctx context.Context, _ *http.Request) (any, error) {
		return s.cfg.Backend.GetMappings(ctx)
	}))
	mux.HandleFunc("/api/v1/policy", s.handleReadOnlyAPI(func(ctx context.Context, _ *http.Request) (any, error) {
		return s.cfg.Backend.GetPolicy(ctx)
	}))
	mux.HandleFunc("/api/v1/transports", s.handleReadOnlyAPI(func(ctx context.Context, _ *http.Request) (any, error) {
		resp, err := s.cfg.Backend.GetTransports(ctx)
		return resp.Catalog(), err
	}))
	mux.HandleFunc("/api/v1/events", s.handleReadOnlyAPI(func(ctx context.Context, r *http.Request) (any, error) {
		var sinceSeq uint64
		if raw := r.URL.Query().Get("since_seq"); raw != "" {
			if parsed, perr := strconv.ParseUint(raw, 10, 64); perr == nil {
				sinceSeq = parsed
			}
		}
		limit := 100
		if raw := r.URL.Query().Get("limit"); raw != "" {
			if parsed, perr := strconv.Atoi(raw); perr == nil && parsed > 0 {
				limit = parsed
			}
		}
		if limit > core.DefaultMaxEvents {
			limit = core.DefaultMaxEvents
		}
		return s.cfg.Backend.GetEvents(ctx, sinceSeq, limit)
	}))
	mux.HandleFunc("/api/v1/logs", s.handleReadOnlyAPI(func(ctx context.Context, r *http.Request) (any, error) {
		tail := 50
		if raw := r.URL.Query().Get("tail"); raw != "" {
			if parsed, perr := strconv.Atoi(raw); perr == nil && parsed > 0 {
				tail = parsed
			}
		}
		if tail > 500 {
			tail = 500
		}
		return s.cfg.Backend.GetLogs(ctx, tail)
	}))
	mux.HandleFunc("/api/v1/doctor", s.handleReadOnlyAPI(func(ctx context.Context, _ *http.Request) (any, error) {
		return s.cfg.Backend.GetDoctor(ctx)
	}))
	mux.HandleFunc("/api/v1/integrate/discover", s.handleIntegrateDiscover)
	mux.HandleFunc("/api/v1/system/integrations", s.handleReadOnlyAPI(func(_ context.Context, r *http.Request) (any, error) {
		return s.buildSystemIntegrationsView(r), nil
	}))

	// Tunnel dataplane/policy control endpoints (enforced at runtime via s.controlsEnabled())
	mux.HandleFunc("/api/v1/policy/mode", s.handleControlAPI(func(ctx context.Context, w http.ResponseWriter, r *http.Request) (any, int, error) {
		var req api.PolicyModeRequest
		if err := decodeControlJSON(w, r, &req); err != nil {
			return nil, http.StatusBadRequest, err
		}
		resp, err := s.availCtl.SetPolicyMode(ctx, req.Mode)
		return resp, http.StatusBadRequest, err
	}))
	mux.HandleFunc("/api/v1/policy/pin", s.handleControlAPI(func(ctx context.Context, w http.ResponseWriter, r *http.Request) (any, int, error) {
		var req api.PolicyPinRequest
		if err := decodeControlJSON(w, r, &req); err != nil {
			return nil, http.StatusBadRequest, err
		}
		resp, err := s.availCtl.SetPolicyPin(ctx, req)
		return resp, http.StatusBadRequest, err
	}))
	mux.HandleFunc("/api/v1/paths/drain", s.handleControlAPI(func(ctx context.Context, w http.ResponseWriter, r *http.Request) (any, int, error) {
		var req api.PathDrainRequest
		if err := decodeControlJSON(w, r, &req); err != nil {
			return nil, http.StatusBadRequest, err
		}
		resp, err := s.availCtl.SetPathDrain(ctx, req.PathID, req.Drain)
		return resp, http.StatusBadRequest, err
	}))
	mux.HandleFunc("/api/v1/transports/update", s.handleControlAPI(func(ctx context.Context, w http.ResponseWriter, r *http.Request) (any, int, error) {
		var req api.TransportUpdateRequest
		if err := decodeControlJSON(w, r, &req); err != nil {
			return nil, http.StatusBadRequest, err
		}
		resp, err := s.availCtl.UpdateTransport(ctx, req)
		return resp.Catalog(), http.StatusBadRequest, err
	}))
	mux.HandleFunc("/api/v1/peers/remove", s.handleControlAPI(func(ctx context.Context, w http.ResponseWriter, r *http.Request) (any, int, error) {
		var req api.PeerRemoveRequest
		if err := decodeControlJSON(w, r, &req); err != nil {
			return nil, http.StatusBadRequest, err
		}
		if strings.TrimSpace(req.NodeID) == "" {
			return nil, http.StatusBadRequest, errors.New("node_id is required")
		}
		resp, err := s.availCtl.RemovePeer(ctx, strings.TrimSpace(req.NodeID))
		if err != nil && strings.Contains(strings.ToLower(err.Error()), "not found") {
			return nil, http.StatusNotFound, err
		}
		return resp, http.StatusBadRequest, err
	}))
	mux.HandleFunc("/api/v1/mappings/add", s.handleControlAPI(s.handleControlMappingAdd))
	mux.HandleFunc("/api/v1/mappings/batch", s.handleControlAPI(s.handleControlMappingBatchAdd))
	mux.HandleFunc("/api/v1/mappings/limits", s.handleControlAPI(s.handleControlMappingLimits))
	mux.HandleFunc("/api/v1/mappings/remove", s.handleControlAPI(s.handleControlMappingRemove))

	// Panel security, 2FA, QR, Passkey & listener self-management endpoints
	mux.HandleFunc("/api/v1/panel/settings", s.handlePanelSettings)
	mux.HandleFunc("/api/v1/panel/credentials", s.handlePanelCredentials)
	mux.HandleFunc("/api/v1/panel/totp/setup", s.handlePanelTOTPSetup)
	mux.HandleFunc("/api/v1/panel/totp/enable", s.handlePanelTOTPEnable)
	mux.HandleFunc("/api/v1/panel/totp/disable", s.handlePanelTOTPDisable)
	mux.HandleFunc("/api/v1/panel/recovery/regenerate", s.handlePanelRecoveryRegenerate)
	mux.HandleFunc("/api/v1/panel/passkeys/register/options", s.handlePasskeyRegisterOptions)
	mux.HandleFunc("/api/v1/panel/passkeys/register/finish", s.handlePasskeyRegisterFinish)
	mux.HandleFunc("/api/v1/panel/passkeys/remove", s.handlePasskeyRemove)

	// Node Pairing Center & One-Line Setup Link endpoints
	mux.HandleFunc("/api/v1/pair/info", s.handlePairInfo)
	mux.HandleFunc("/api/v1/pair/status", s.handlePairStatus)
	mux.HandleFunc("/api/v1/pair/decode", s.handlePairDecode)
	mux.HandleFunc("/api/v1/pair/listen", s.handlePairListen)
	mux.HandleFunc("/api/v1/pair/cancel", s.handlePairCancel)
	mux.HandleFunc("/api/v1/pair/join", s.handlePairJoin)
	mux.HandleFunc("/api/v1/setup-link", s.handleReadOnlyAPI(s.handleSetupLinkGet))
	mux.HandleFunc("/api/v1/setup-link/generate", s.handleControlAPI(s.handleControlSetupLinkGenerate))
	mux.HandleFunc("/api/v1/setup-link/apply", s.handleControlAPI(s.handleControlSetupLinkApply))

	// Quota, Scheduled Restart & CDN Fallback controls
	mux.HandleFunc("/api/v1/quota", s.handleReadOnlyAPI(s.handleQuotaStatus))
	mux.HandleFunc("/api/v1/quota/update", s.handleControlAPI(s.handleControlQuotaUpdate))
	mux.HandleFunc("/api/v1/quota/reset", s.handleControlAPI(s.handleControlQuotaReset))
	mux.HandleFunc("/api/v1/policy/fallback", s.handleControlAPI(s.handleControlFallbackUpdate))

	// Speed & Bandwidth test endpoints
	mux.HandleFunc("/api/v1/speedtest/ping", s.handleSpeedtestPing)
	mux.HandleFunc("/api/v1/speedtest/download", s.handleSpeedtestDownload)
	mux.HandleFunc("/api/v1/speedtest/upload", s.handleSpeedtestUpload)
	mux.HandleFunc("/api/v1/tunnels/quota", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			s.handleReadOnlyAPI(s.profileQuotas)(w, r)
			return
		}
		s.handleControlAPI(s.setProfileQuota)(w, r)
	})
	mux.HandleFunc("/api/v1/proxy/status", s.handleReadOnlyAPI(s.proxyStatus))
	mux.HandleFunc("/api/v1/proxy", s.handleControlAPI(s.proxyAction))
	mux.HandleFunc("/api/v1/tunnels/link", s.handleReadOnlyAPI(s.exportTunnelLink))
	mux.HandleFunc("/api/v1/tunnels/link/apply", s.handleControlAPI(s.applyTunnelLink))
	mux.HandleFunc("/api/v1/diagnostics/offline", s.handleReadOnlyAPI(s.offlineDiagnostic))
	mux.HandleFunc("/api/v1/linktest/coordinator/status", s.handleReadOnlyAPI(s.coordinatorStatus))
	mux.HandleFunc("/api/v1/linktest/coordinator/start", s.handleControlAPI(s.coordinatorStart))
	mux.HandleFunc("/api/v1/linktest/coordinator/stop", s.handleControlAPI(s.coordinatorStop))
	mux.HandleFunc("/api/v1/linktest/coordinator/join", s.handleControlAPI(s.coordinatorJoin))
	mux.HandleFunc("/api/v1/linktest/coordinator/stream", s.handleCoordinatorStream)
	mux.HandleFunc("/api/v1/managed", s.handleControlAPI(s.handleManaged))
	mux.HandleFunc("/api/v1/linktest", s.handleControlAPI(s.handleControlLinktest))
	mux.HandleFunc("/api/v1/linktest/start", s.handleControlAPI(s.handleControlLinktestStart))
	mux.HandleFunc("/api/v1/linktest/job", s.handleReadOnlyAPI(s.handleLinktestJobStatus))
	mux.HandleFunc("/api/v1/linktest/cancel", s.handleControlAPI(s.handleControlLinktestCancel))
	mux.HandleFunc("/api/v1/linktest/serve/status", s.handleReadOnlyAPI(s.handleLinktestServeStatus))
	mux.HandleFunc("/api/v1/linktest/serve/start", s.handleControlAPI(s.handleControlLinktestServeStart))
	mux.HandleFunc("/api/v1/linktest/serve/stop", s.handleControlAPI(s.handleControlLinktestServeStop))
	mux.HandleFunc("/api/v1/linktest/spoof-scan", s.handleControlAPI(s.handleControlLinktestSpoofScan))
	mux.HandleFunc("/api/v1/linktest/spoof-preview", s.handleControlAPI(s.handleControlLinktestSpoofPreview))

	// Host Ops, Kernel BBR/MTU Tuner & External Reachability Probe
	mux.HandleFunc("/api/v1/ops/telemetry", s.handleReadOnlyAPI(s.handleOpsTelemetry))
	mux.HandleFunc("/api/v1/ops/tune", s.handleControlAPI(s.handleControlOpsTune))
	mux.HandleFunc("/api/v1/ops/clock-sync", s.handleControlAPI(s.handleControlOpsClockSync))

	// Telegram Bot endpoints
	mux.HandleFunc("/api/v1/panel/bot", s.handlePanelBot)
	mux.HandleFunc("/api/v1/panel/bot/test", s.handlePanelBotTest)
	mux.HandleFunc("/api/v1/panel/bot/service", s.handlePanelBotService)

	// Domain & TLS certificate endpoints
	mux.HandleFunc("/api/v1/panel/domain", s.handlePanelDomain)
	mux.HandleFunc("/api/v1/panel/domain/apply", s.handlePanelDomainApply)

	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		if !s.requireAuth(w, r) {
			return
		}
		writeJSONError(w, http.StatusNotFound, "unknown panel API endpoint")
	})
	mux.HandleFunc("/metrics", s.handleMetrics)
	mux.Handle("/", staticHandler(s.staticFS, s.staticETags))
	return mux
}

func (s *Server) controlsEnabled() bool {
	s.stateMu.RLock()
	defer s.stateMu.RUnlock()
	return s.enableControls && s.availCtl != nil
}

func (s *Server) isReadOnlyStrict(r *http.Request) bool {
	if s.controlsEnabled() {
		return false
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return false
	}
	if r.Method == http.MethodPost {
		if strings.HasPrefix(r.URL.Path, "/api/v1/auth/") {
			return false
		}
		if strings.HasPrefix(r.URL.Path, "/api/v1/panel/") && s.cfgStore != nil {
			return false
		}
		if strings.HasPrefix(r.URL.Path, "/api/v1/speedtest/") {
			return false
		}
	}
	return true
}

func buildStaticETags(staticFS fs.FS) map[string]string {
	tags := make(map[string]string)
	if staticFS == nil {
		return tags
	}
	_ = fs.WalkDir(staticFS, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d == nil || d.IsDir() {
			return nil
		}
		data, rerr := fs.ReadFile(staticFS, p)
		if rerr != nil {
			return nil
		}
		sum := sha256.Sum256(data)
		key := "/" + strings.TrimPrefix(path.Clean(p), "/")
		tags[key] = `"` + hex.EncodeToString(sum[:16]) + `"`
		return nil
	})
	if idxTag, ok := tags["/index.html"]; ok {
		tags["/"] = idxTag
	}
	return tags
}

func matchesIfNoneMatch(headerVal, etag string) bool {
	trimmed := strings.TrimSpace(headerVal)
	if trimmed == "" || etag == "" {
		return false
	}
	if trimmed == "*" {
		return true
	}
	cleanTarget := strings.TrimPrefix(etag, "W/")
	for _, part := range strings.Split(trimmed, ",") {
		cand := strings.TrimSpace(part)
		cand = strings.TrimPrefix(cand, "W/")
		cand = strings.TrimPrefix(cand, "w/")
		if cand == "*" || cand == cleanTarget {
			return true
		}
	}
	return false
}

func staticHandler(staticFS fs.FS, etags map[string]string) http.Handler {
	fileSrv := http.FileServer(http.FS(staticFS))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		cleanPath := path.Clean("/" + strings.TrimPrefix(r.URL.Path, "/"))
		if cleanPath == "/" || strings.HasSuffix(strings.ToLower(cleanPath), ".html") {
			w.Header().Set("Cache-Control", "no-cache")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=300")
		}
		if etag, ok := etags[cleanPath]; ok && cleanPath != "/index.html" {
			w.Header().Set("ETag", etag)
			if matchesIfNoneMatch(r.Header.Get("If-None-Match"), etag) {
				w.WriteHeader(http.StatusNotModified)
				return
			}
		}
		fileSrv.ServeHTTP(w, r)
	})
}

const minGzipResponseBytes = 256

var gzipWriterPool = sync.Pool{
	New: func() any {
		w, _ := gzip.NewWriterLevel(io.Discard, gzip.DefaultCompression)
		return w
	},
}

func acceptsGzip(acceptEnc string) bool {
	if acceptEnc == "" {
		return false
	}
	for _, item := range strings.Split(acceptEnc, ",") {
		parts := strings.Split(strings.TrimSpace(item), ";")
		coding := strings.TrimSpace(parts[0])
		if !strings.EqualFold(coding, "gzip") {
			continue
		}
		qZero := false
		for _, param := range parts[1:] {
			kv := strings.SplitN(strings.TrimSpace(param), "=", 2)
			if len(kv) == 2 && strings.EqualFold(strings.TrimSpace(kv[0]), "q") {
				if q, err := strconv.ParseFloat(strings.TrimSpace(kv[1]), 64); err == nil && q == 0 {
					qZero = true
				}
			}
		}
		if !qZero {
			return true
		}
	}
	return false
}

func shouldBypassGzipPath(reqPath string) bool {
	lower := strings.ToLower(reqPath)
	for _, ext := range []string{".woff2", ".woff", ".png", ".jpg", ".jpeg", ".webp", ".gif", ".gz", ".br", ".zip"} {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	return false
}

func isCompressibleContentType(ct string, body []byte) bool {
	if strings.TrimSpace(ct) == "" && len(body) > 0 {
		ct = http.DetectContentType(body)
	}
	mediaType, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return false
	}
	mt := strings.ToLower(strings.TrimSpace(mediaType))
	if strings.HasPrefix(mt, "text/") {
		return true
	}
	switch mt {
	case "application/javascript", "application/json", "application/xml", "image/svg+xml":
		return true
	}
	return strings.HasSuffix(mt, "+json") || strings.HasSuffix(mt, "+xml")
}

func addVaryHeader(h http.Header, token string) {
	for _, v := range h.Values("Vary") {
		for _, part := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(part), token) {
				return
			}
		}
	}
	h.Add("Vary", token)
}

type gzipResponseWriter struct {
	w           http.ResponseWriter
	statusCode  int
	wroteHeader bool
	bypass      bool
	buf         bytes.Buffer
	gz          *gzip.Writer
}

func (g *gzipResponseWriter) Header() http.Header {
	return g.w.Header()
}

func (g *gzipResponseWriter) Unwrap() http.ResponseWriter {
	return g.w
}

func (g *gzipResponseWriter) WriteHeader(code int) {
	if g.wroteHeader {
		return
	}
	g.statusCode = code
	if code < 200 || code == http.StatusNoContent || code == http.StatusNotModified || code == http.StatusPartialContent {
		g.bypass = true
		g.wroteHeader = true
		g.w.WriteHeader(code)
	}
}

func (g *gzipResponseWriter) decide(allowCompress bool) error {
	if g.wroteHeader {
		return nil
	}
	if g.statusCode == 0 {
		g.statusCode = http.StatusOK
	}
	hdr := g.w.Header()
	compress := allowCompress &&
		!g.bypass &&
		g.buf.Len() >= minGzipResponseBytes &&
		g.statusCode >= 200 &&
		g.statusCode != http.StatusNoContent &&
		g.statusCode != http.StatusNotModified &&
		g.statusCode != http.StatusPartialContent &&
		hdr.Get("Content-Encoding") == "" &&
		isCompressibleContentType(hdr.Get("Content-Type"), g.buf.Bytes())

	if g.statusCode >= 200 && g.statusCode != http.StatusNoContent && g.statusCode != http.StatusNotModified {
		addVaryHeader(hdr, "Accept-Encoding")
	}

	if !compress {
		g.bypass = true
		g.wroteHeader = true
		g.w.WriteHeader(g.statusCode)
		if g.buf.Len() > 0 {
			_, err := g.w.Write(g.buf.Bytes())
			g.buf.Reset()
			return err
		}
		return nil
	}

	hdr.Del("Content-Length")
	hdr.Del("Accept-Ranges")
	hdr.Set("Content-Encoding", "gzip")
	g.wroteHeader = true
	g.w.WriteHeader(g.statusCode)

	gz := gzipWriterPool.Get().(*gzip.Writer)
	gz.Reset(g.w)
	g.gz = gz
	if g.buf.Len() > 0 {
		if _, err := g.gz.Write(g.buf.Bytes()); err != nil {
			g.buf.Reset()
			return err
		}
		g.buf.Reset()
	}
	return nil
}

func (g *gzipResponseWriter) Write(p []byte) (int, error) {
	if g.wroteHeader {
		if g.gz != nil {
			return g.gz.Write(p)
		}
		return g.w.Write(p)
	}
	if g.statusCode == 0 {
		g.statusCode = http.StatusOK
	}
	if len(p) == 0 {
		return 0, nil
	}
	g.buf.Write(p)
	if g.buf.Len() >= minGzipResponseBytes {
		if err := g.decide(true); err != nil {
			return len(p), err
		}
	}
	return len(p), nil
}

func (g *gzipResponseWriter) Flush() {
	if !g.wroteHeader {
		if g.statusCode == 0 {
			g.statusCode = http.StatusOK
		}
		_ = g.decide(false)
	}
	if g.gz != nil {
		_ = g.gz.Flush()
	}
	if f, ok := g.w.(http.Flusher); ok {
		f.Flush()
	}
}

func (g *gzipResponseWriter) finalize() {
	if !g.wroteHeader {
		if g.statusCode == 0 && g.buf.Len() == 0 {
			return
		}
		_ = g.decide(false)
	}
	if g.gz != nil {
		_ = g.gz.Close()
		g.gz.Reset(io.Discard)
		gzipWriterPool.Put(g.gz)
		g.gz = nil
	}
}

func gzipMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead ||
			strings.TrimSpace(r.Header.Get("Upgrade")) != "" ||
			shouldBypassGzipPath(r.URL.Path) ||
			!acceptsGzip(r.Header.Get("Accept-Encoding")) {
			next.ServeHTTP(w, r)
			return
		}
		grw := &gzipResponseWriter{w: w}
		defer grw.finalize()
		next.ServeHTTP(grw, r)
	})
}

func (s *Server) wrapRootHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self'; font-src 'self' data:; img-src 'self' data:; connect-src 'self'")

		s.stateMu.RLock()
		bp := s.basePath
		allowControlPosts := s.enableControls && s.availCtl != nil
		hasStore := s.cfgStore != nil
		hasInteractiveAuth := (s.username != "" && s.passwordHash != "") || len(s.passkeys) > 0 || s.hasToken
		s.stateMu.RUnlock()

		// BasePath stealth isolation (3x-ui style secret path): unknown paths return silent 404.
		reqToServe := r
		if bp != "/" && bp != "" {
			noSlash := strings.TrimSuffix(bp, "/")
			if r.URL.Path == noSlash {
				http.Redirect(w, r, bp, http.StatusFound)
				return
			}
			if !strings.HasPrefix(r.URL.Path, bp) {
				http.NotFound(w, r)
				return
			}
			stripped := "/" + strings.TrimPrefix(r.URL.Path, bp)
			rCopy := r.Clone(r.Context())
			rCopy.URL.Path = stripped
			reqToServe = rCopy
		}

		// Method enforcement preserving strict read-only 405 contract for tunnel routes.
		if !allowControlPosts {
			isAuthPost := reqToServe.Method == http.MethodPost && strings.HasPrefix(reqToServe.URL.Path, "/api/v1/auth/") && hasInteractiveAuth
			isPanelPost := reqToServe.Method == http.MethodPost && strings.HasPrefix(reqToServe.URL.Path, "/api/v1/panel/") && hasStore
			if reqToServe.Method != http.MethodGet && reqToServe.Method != http.MethodHead && !isAuthPost && !isPanelPost {
				h.Set("Allow", "GET, HEAD")
				writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed: monitoring panel is strictly read-only")
				return
			}
		} else {
			if reqToServe.Method != http.MethodGet && reqToServe.Method != http.MethodHead && reqToServe.Method != http.MethodPost {
				h.Set("Allow", "GET, HEAD, POST")
				writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
		}

		s.mux.ServeHTTP(w, reqToServe)
	})
}

// authContext inspects either session cookie or Bearer/X-Raah-Daro-Token (+ TOTP).
func (s *Server) authenticateRequest(r *http.Request) (ok bool, method string, user string) {
	s.stateMu.RLock()
	hasTok := s.hasToken
	tokSum := s.tokenSum
	totpVer := s.totp
	hasPass := s.username != "" && s.passwordHash != ""
	hasPK := len(s.passkeys) > 0
	cfgUser := s.username
	passHash := s.passwordHash
	sessKey := s.sessionKey
	s.stateMu.RUnlock()

	// 1. Check signed HttpOnly browser session cookie first (already validated 2FA/Passkey at login time)
	if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
		if u, valid := verifySessionToken(c.Value, sessKey, cfgUser, passHash); valid {
			return true, "session", u
		}
	}

	// 2. Check Bearer token + optional RFC 6238 TOTP header
	providedTok := extractBearerOrHeaderToken(r)
	if hasTok {
		if providedTok == "" {
			return false, "", ""
		}
		gotSum := sha256.Sum256([]byte(providedTok))
		if subtle.ConstantTimeCompare(gotSum[:], tokSum[:]) != 1 {
			return false, "", ""
		}
		if totpVer != nil {
			code := strings.TrimSpace(r.Header.Get(HeaderTOTP))
			if !totpVer.Verify(code, time.Now().UTC()) {
				return false, "token_needs_totp", ""
			}
		}
		label := cfgUser
		if label == "" {
			label = "token"
		}
		return true, "token", label
	}

	// 3. If password or passkeys configured without Bearer token, session cookie is required
	if hasPass || hasPK {
		return false, "", ""
	}

	// 4. Loopback unauthenticated mode with optional standalone TOTP gate
	if totpVer != nil {
		code := strings.TrimSpace(r.Header.Get(HeaderTOTP))
		if !totpVer.Verify(code, time.Now().UTC()) {
			return false, "totp_required", ""
		}
		return true, "totp", "panel"
	}

	return true, "open", "panel"
}

func (s *Server) requireAuth(w http.ResponseWriter, r *http.Request) bool {
	ok, reason, _ := s.authenticateRequest(r)
	if ok {
		return true
	}

	s.stateMu.RLock()
	hasTok := s.hasToken
	totpOn := s.totp != nil
	s.stateMu.RUnlock()

	if hasTok || reason == "totp_required" {
		w.Header().Set("WWW-Authenticate", `Bearer realm="raah-daro-panel"`)
	}
	if totpOn {
		w.Header().Set("X-Raah-Daro-TOTP-Required", "true")
	}
	if reason == "token_needs_totp" || reason == "totp_required" {
		writeJSONError(w, http.StatusUnauthorized, "missing or invalid 2FA TOTP code (X-Raah-Daro-TOTP)")
		return false
	}
	writeJSONError(w, http.StatusUnauthorized, "authentication required")
	return false
}

func sessionPasswordTag(passHash string) string {
	sum := sha256.Sum256([]byte(passHash))
	return base64.RawURLEncoding.EncodeToString(sum[:8])
}

func signSessionToken(key []byte, username, passHash string, ttl time.Duration) (string, time.Time, error) {
	exp := time.Now().UTC().Add(ttl)
	var nonce [12]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", time.Time{}, err
	}
	payload := fmt.Sprintf("%d.%s.%s.%s",
		exp.Unix(),
		base64.RawURLEncoding.EncodeToString([]byte(username)),
		sessionPasswordTag(passHash),
		base64.RawURLEncoding.EncodeToString(nonce[:]),
	)
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(payload))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return payload + "." + sig, exp, nil
}

func verifySessionToken(raw string, key []byte, expectedUser, passHash string) (string, bool) {
	if len(key) < 16 || raw == "" {
		return "", false
	}
	lastDot := strings.LastIndexByte(raw, '.')
	if lastDot <= 0 || lastDot >= len(raw)-1 {
		return "", false
	}
	payload := raw[:lastDot]
	sigB64 := raw[lastDot+1:]
	gotSig, err := base64.RawURLEncoding.DecodeString(sigB64)
	if err != nil {
		return "", false
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(payload))
	expectedSig := mac.Sum(nil)
	if subtle.ConstantTimeCompare(gotSig, expectedSig) != 1 {
		return "", false
	}

	parts := strings.Split(payload, ".")
	if len(parts) != 4 {
		return "", false
	}
	expUnix, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || time.Now().UTC().Unix() > expUnix {
		return "", false
	}
	uBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", false
	}
	user := string(uBytes)
	if expectedUser != "" && subtle.ConstantTimeCompare([]byte(user), []byte(expectedUser)) != 1 {
		return "", false
	}
	if subtle.ConstantTimeCompare([]byte(parts[2]), []byte(sessionPasswordTag(passHash))) != 1 {
		return "", false
	}
	if user == "" {
		user = "panel"
	}
	return user, true
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, user string, remember bool) error {
	ttl := defaultSessionTTL
	if remember {
		ttl = longSessionTTL
	}
	s.stateMu.RLock()
	key := s.sessionKey
	passHash := s.passwordHash
	bp := s.basePath
	isTLS := s.tlsMode != TLSModeOff
	s.stateMu.RUnlock()

	if bp == "" {
		bp = "/"
	}
	tok, exp, err := signSessionToken(key, user, passHash, ttl)
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    tok,
		Path:     bp,
		Expires:  exp,
		MaxAge:   int(ttl.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   r.TLS != nil || isTLS,
	})
	return nil
}

func (s *Server) clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	s.stateMu.RLock()
	bp := s.basePath
	isTLS := s.tlsMode != TLSModeOff
	s.stateMu.RUnlock()
	if bp == "" {
		bp = "/"
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     bp,
		Expires:  time.Unix(0, 0).UTC(),
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   r.TLS != nil || isTLS,
	})
}

func extractBearerOrHeaderToken(r *http.Request) string {
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); auth != "" {
		if len(auth) > 7 && strings.EqualFold(auth[:7], "Bearer ") {
			return strings.TrimSpace(auth[7:])
		}
	}
	return strings.TrimSpace(r.Header.Get("X-Raah-Daro-Token"))
}

func (s *Server) handleReadOnlyAPI(fn func(ctx context.Context, r *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed on read-only endpoint")
			return
		}
		if !s.requireAuth(w, r) {
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), s.cfg.RequestTimeout)
		defer cancel()

		payload, err := fn(ctx, r)
		if err != nil {
			if errors.Is(err, api.ErrDaemonNotRunning) {
				writeJSONError(w, http.StatusServiceUnavailable, logs.Redact(err.Error()))
				return
			}
			writeJSONError(w, http.StatusBadGateway, logs.Redact(err.Error()))
			return
		}

		writeJSON(w, http.StatusOK, payload)
	}
}

func (s *Server) handleControlAPI(fn func(ctx context.Context, w http.ResponseWriter, r *http.Request) (any, int, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !s.controlsEnabled() {
			if r.Method == http.MethodGet || r.Method == http.MethodHead {
				if !s.requireAuth(w, r) {
					return
				}
				writeJSONError(w, http.StatusNotFound, "unknown panel API endpoint")
				return
			}
			w.Header().Set("Allow", "GET, HEAD")
			writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed: monitoring panel is strictly read-only")
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeJSONError(w, http.StatusMethodNotAllowed, "control endpoints accept POST only")
			return
		}
		if !s.requireAuth(w, r) {
			return
		}
		if err := checkSameOrigin(r); err != nil {
			writeJSONError(w, http.StatusForbidden, err.Error())
			return
		}
		ct := strings.TrimSpace(r.Header.Get("Content-Type"))
		mediaType, _, mErr := mime.ParseMediaType(ct)
		if mErr != nil || !strings.EqualFold(mediaType, "application/json") {
			writeJSONError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), s.cfg.RequestTimeout)
		defer cancel()

		payload, errStatus, err := fn(ctx, w, r)
		if err != nil {
			if errors.Is(err, api.ErrDaemonNotRunning) {
				writeJSONError(w, http.StatusServiceUnavailable, logs.Redact(err.Error()))
				return
			}
			if errStatus < 400 || errStatus >= 600 {
				errStatus = http.StatusBadRequest
			}
			writeJSONError(w, errStatus, logs.Redact(err.Error()))
			return
		}

		writeJSON(w, http.StatusOK, payload)
	}
}

func (s *Server) handleControlMappingAdd(ctx context.Context, w http.ResponseWriter, r *http.Request) (any, int, error) {
	var req api.MappingAddRequest
	if err := decodeControlJSON(w, r, &req); err != nil {
		return nil, http.StatusBadRequest, err
	}
	if mcb, ok := s.availCtl.(MappingControlBackend); ok {
		resp, err := mcb.AddMapping(ctx, req)
		if err == nil {
			return resp, http.StatusOK, nil
		}
		if !errors.Is(err, api.ErrDaemonNotRunning) {
			return nil, http.StatusBadRequest, err
		}
	}
	if s.cfg.DataDir == "" {
		return nil, http.StatusNotImplemented, errors.New("port mapping mutation requires live daemon socket or persistent dataDir")
	}
	ms, err := forwarder.NewMapStore(s.cfg.DataDir)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	proto := req.Protocol
	if proto == "" {
		proto = forwarder.ProtoTCP
	}
	rule, err := ms.AddRuleWithOptions(forwarder.AddRuleOptions{
		Protocol:      proto,
		ListenAddr:    req.ListenAddr,
		TargetAddr:    req.TargetAddr,
		ProxyProtocol: req.ProxyProtocol,
		QuotaBytes:    req.QuotaBytes,
		RateLimitMbps: req.RateLimitMbps,
	})
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	return &api.MappingMutateResponse{
		Rule:          rule,
		HotApplied:    false,
		Warning:       "در فایل ذخیره شد؛ سرویس تونل برای فعال‌سازی پورت نیاز به اجرا یا راه‌اندازی مجدد دارد.",
		MappingsCount: len(ms.ListRules()),
		ObservedAt:    time.Now().UTC(),
	}, http.StatusOK, nil
}

func (s *Server) handleControlMappingBatchAdd(ctx context.Context, w http.ResponseWriter, r *http.Request) (any, int, error) {
	var req api.MappingBatchAddRequest
	if err := decodeControlJSON(w, r, &req); err != nil {
		return nil, http.StatusBadRequest, err
	}
	if len(req.Rules) == 0 {
		return nil, http.StatusBadRequest, errors.New("rules list cannot be empty")
	}
	if len(req.Rules) > 200 {
		return nil, http.StatusBadRequest, errors.New("cannot add more than 200 rules in a single batch")
	}

	if mcb, ok := s.availCtl.(MappingBatchControlBackend); ok {
		resp, err := mcb.AddMappingsBatch(ctx, req)
		if err == nil {
			return resp, http.StatusOK, nil
		}
		if !errors.Is(err, api.ErrDaemonNotRunning) {
			low := strings.ToLower(err.Error())
			if strings.Contains(low, "bind") || strings.Contains(low, "already") {
				return nil, http.StatusConflict, err
			}
			return nil, http.StatusBadRequest, err
		}
	}

	if s.cfg.DataDir == "" {
		return nil, http.StatusNotImplemented, errors.New("batch port mapping requires live daemon socket or persistent dataDir")
	}
	ms, err := forwarder.NewMapStore(s.cfg.DataDir)
	if err != nil {
		return nil, http.StatusInternalServerError, err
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
		})
	}
	rules, err := ms.AddRulesBatch(opts)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	return &api.MappingBatchMutateResponse{
		Added:         rules,
		AddedCount:    len(rules),
		HotApplied:    false,
		Warning:       "در فایل ذخیره شد؛ سرویس تونل برای فعال‌سازی پورت‌ها نیاز به اجرا یا راه‌اندازی مجدد دارد.",
		MappingsCount: len(ms.ListRules()),
		ObservedAt:    time.Now().UTC(),
	}, http.StatusOK, nil
}

func (s *Server) handleControlMappingLimits(ctx context.Context, w http.ResponseWriter, r *http.Request) (any, int, error) {
	var req api.MappingLimitsRequest
	if err := decodeControlJSON(w, r, &req); err != nil {
		return nil, http.StatusBadRequest, err
	}
	if strings.TrimSpace(req.ID) == "" {
		return nil, http.StatusBadRequest, errors.New("mapping id is required")
	}
	if mcb, ok := s.availCtl.(MappingLimitsControlBackend); ok {
		resp, err := mcb.UpdateMappingLimits(ctx, req)
		if err == nil {
			return resp, http.StatusOK, nil
		}
		if !errors.Is(err, api.ErrDaemonNotRunning) {
			return nil, http.StatusBadRequest, err
		}
	}
	if s.cfg.DataDir == "" {
		return nil, http.StatusNotImplemented, errors.New("mapping limits update requires live daemon or dataDir")
	}
	ms, err := forwarder.NewMapStore(s.cfg.DataDir)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	rule, err := ms.UpdateRuleLimits(req.ID, req.QuotaBytes, req.RateLimitMbps)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	return &api.MappingMutateResponse{
		Rule:          rule,
		HotApplied:    false,
		Warning:       "در فایل ذخیره شد؛ سرویس تونل برای اعمال روی پورت در حال اجرا نیاز به ری‌استارت دارد.",
		MappingsCount: len(ms.ListRules()),
		ObservedAt:    time.Now().UTC(),
	}, http.StatusOK, nil
}

func (s *Server) handleControlMappingRemove(ctx context.Context, w http.ResponseWriter, r *http.Request) (any, int, error) {
	var req api.MappingRemoveRequest
	if err := decodeControlJSON(w, r, &req); err != nil {
		return nil, http.StatusBadRequest, err
	}
	id := strings.TrimSpace(req.ID)
	if id == "" {
		return nil, http.StatusBadRequest, errors.New("id is required")
	}
	if mcb, ok := s.availCtl.(MappingControlBackend); ok {
		resp, err := mcb.RemoveMapping(ctx, id)
		if err == nil {
			return resp, http.StatusOK, nil
		}
		if !errors.Is(err, api.ErrDaemonNotRunning) {
			if strings.Contains(strings.ToLower(err.Error()), "not found") {
				return nil, http.StatusNotFound, err
			}
			return nil, http.StatusBadRequest, err
		}
	}
	if s.cfg.DataDir == "" {
		return nil, http.StatusNotImplemented, errors.New("port mapping removal requires live daemon socket or persistent dataDir")
	}
	ms, err := forwarder.NewMapStore(s.cfg.DataDir)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	if err := ms.RemoveRule(id); err != nil {
		return nil, http.StatusNotFound, err
	}
	return &api.MappingMutateResponse{
		HotApplied:    false,
		Warning:       "قانون از فایل حذف شد؛ سرویس تونل در صورت فعال بودن پس از ری‌استارت اعمال می‌شود.",
		MappingsCount: len(ms.ListRules()),
		ObservedAt:    time.Now().UTC(),
	}, http.StatusOK, nil
}

func decodeControlJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid JSON request body: %w", err)
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); err != io.EOF {
		return errors.New("request body must contain a single JSON object")
	}
	return nil
}

func checkSameOrigin(r *http.Request) error {
	if orig := strings.TrimSpace(r.Header.Get("Origin")); orig != "" {
		if strings.EqualFold(orig, "null") {
			return errors.New("cross-origin null origin rejected")
		}
		u, err := url.Parse(orig)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || !strings.EqualFold(u.Host, r.Host) {
			return fmt.Errorf("cross-origin request rejected (origin=%q host=%q)", orig, r.Host)
		}
		return nil
	}
	if ref := strings.TrimSpace(r.Header.Get("Referer")); ref != "" {
		u, err := url.Parse(ref)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || !strings.EqualFold(u.Host, r.Host) {
			return fmt.Errorf("cross-origin referer rejected (host=%q)", r.Host)
		}
	}
	return nil
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.requireAuth(w, r) {
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.RequestTimeout)
	defer cancel()

	body, err := s.cfg.Backend.GetMetrics(ctx)
	if err != nil {
		if errors.Is(err, api.ErrDaemonNotRunning) {
			writeJSONError(w, http.StatusServiceUnavailable, logs.Redact(err.Error()))
			return
		}
		writeJSONError(w, http.StatusBadGateway, logs.Redact(err.Error()))
		return
	}

	w.Header().Set("Content-Type", metrics.ContentType)
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write([]byte(body))
	}
}

func (s *Server) prepareTLSCertificate(mode TLSMode, certPath, keyPath, listenAddr string) (*tls.Certificate, string, string, error) {
	switch mode {
	case TLSModeCustom:
		if certPath == "" || keyPath == "" {
			return nil, "", "", errors.New("custom TLS mode requires both tls_cert_path and tls_key_path")
		}
		pair, err := tls.LoadX509KeyPair(certPath, keyPath)
		if err != nil {
			return nil, "", "", fmt.Errorf("failed to load custom panel TLS certificate: %w", err)
		}
		return &pair, certPath, keyPath, nil
	case TLSModeAuto:
		host, _, _ := net.SplitHostPort(listenAddr)
		var extraHosts []string
		if host != "" {
			extraHosts = append(extraHosts, host)
		}
		if s.domain != "" {
			extraHosts = append(extraHosts, s.domain)
		}
		if s.cfg.DataDir != "" {
			cPath, kPath, _, err := EnsureSelfSignedCert(s.cfg.DataDir, extraHosts)
			if err != nil {
				return nil, "", "", err
			}
			pair, err := tls.LoadX509KeyPair(cPath, kPath)
			if err != nil {
				return nil, "", "", fmt.Errorf("failed to load generated panel TLS keypair: %w", err)
			}
			return &pair, cPath, kPath, nil
		}
		certPEM, keyPEM, err := GenerateSelfSignedCertPEM(extraHosts)
		if err != nil {
			return nil, "", "", err
		}
		pair, err := tls.X509KeyPair(certPEM, keyPEM)
		if err != nil {
			return nil, "", "", err
		}
		return &pair, "", "", nil
	default:
		return nil, "", "", nil
	}
}

type prefixConn struct {
	net.Conn
	prefix []byte
}

func (p *prefixConn) Read(b []byte) (int, error) {
	if len(p.prefix) > 0 {
		n := copy(b, p.prefix)
		p.prefix = p.prefix[n:]
		return n, nil
	}
	return p.Conn.Read(b)
}

type dualHTTPTLSListener struct {
	net.Listener
	tlsCfg      *tls.Config
	getBasePath func() string
}

func (l *dualHTTPTLSListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}

		_ = c.SetReadDeadline(time.Now().Add(4 * time.Second))
		var b [1]byte
		n, rerr := c.Read(b[:])
		_ = c.SetReadDeadline(time.Time{})
		if rerr != nil || n == 0 {
			_ = c.Close()
			continue
		}

		if b[0] == 0x16 { // Standard TLS ClientHello handshake record
			prefixed := &prefixConn{Conn: c, prefix: b[:1]}
			return tls.Server(prefixed, l.tlsCfg), nil
		}

		// Plain HTTP request arriving on HTTPS port:
		// Respect secret BasePath stealth rules so probes outside BasePath never learn the secret path.
		go l.handlePlainHTTPRedirect(c, b[0])
	}
}

func (l *dualHTTPTLSListener) handlePlainHTTPRedirect(c net.Conn, firstByte byte) {
	defer c.Close()
	_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
	reader := bufio.NewReader(io.MultiReader(bytes.NewReader([]byte{firstByte}), c))
	req, err := http.ReadRequest(reader)
	if err != nil {
		return
	}
	bp := "/"
	if l.getBasePath != nil {
		if cur := l.getBasePath(); cur != "" {
			bp = cur
		}
	}

	// Stealth enforcement: if a secret BasePath is configured, any plain HTTP request
	// outside that secret path MUST receive a silent 404 without revealing BasePath.
	targetPath := req.URL.Path
	if targetPath == "" {
		targetPath = "/"
	}
	if bp != "/" {
		noSlash := strings.TrimSuffix(bp, "/")
		if targetPath == noSlash {
			targetPath = bp
		} else if !strings.HasPrefix(targetPath, bp) {
			const notFoundBody = "404 page not found\n"
			resp := fmt.Sprintf("HTTP/1.1 404 Not Found\r\nContent-Type: text/plain; charset=utf-8\r\nX-Content-Type-Options: nosniff\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(notFoundBody), notFoundBody)
			_, _ = c.Write([]byte(resp))
			return
		}
	}

	host := strings.TrimSpace(req.Host)
	if host == "" || strings.ContainsAny(host, "\r\n /\\@") {
		host = c.LocalAddr().String()
	}
	targetPath = strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' {
			return -1
		}
		return r
	}, targetPath)

	targetURL := fmt.Sprintf("https://%s%s", host, targetPath)
	const body = "Redirecting to HTTPS...\n"
	resp := fmt.Sprintf("HTTP/1.1 302 Found\r\nLocation: %s\r\nContent-Type: text/plain; charset=utf-8\r\nX-Content-Type-Options: nosniff\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", targetURL, len(body), body)
	_, _ = c.Write([]byte(resp))
}

func (s *Server) wrapListenerTLS(rawLn net.Listener, mode TLSMode) net.Listener {
	if mode == TLSModeOff {
		return rawLn
	}
	tlsCfg := &tls.Config{
		MinVersion: tls.VersionTLS12,
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			if cert := s.activeCert.Load(); cert != nil {
				return cert, nil
			}
			return nil, errors.New("no active panel TLS certificate loaded")
		},
	}
	return &dualHTTPTLSListener{
		Listener:    rawLn,
		tlsCfg:      tlsCfg,
		getBasePath: s.EffectiveBasePath,
	}
}

// Start opens the configured TCP/TLS listener and begins serving the web panel.
func (s *Server) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.listener != nil {
		return errors.New("panel server already started")
	}

	s.stateMu.RLock()
	bindAddr := s.listenAddr
	mode := s.tlsMode
	s.stateMu.RUnlock()

	rawLn, err := net.Listen("tcp", bindAddr)
	if err != nil {
		return fmt.Errorf("failed to bind panel listener on %s: %w", bindAddr, err)
	}
	ln := s.wrapListenerTLS(rawLn, mode)
	s.listener = ln
	s.stopped = false
	srv := s.httpSrv

	go func() {
		_ = srv.Serve(ln)
	}()
	return nil
}

// Addr returns the live listener address (useful when ListenAddr uses ephemeral port :0).
func (s *Server) Addr() net.Addr {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listener == nil {
		return nil
	}
	return s.listener.Addr()
}

// EffectiveBasePath returns the canonical base path ("/" or "/secret/").
func (s *Server) EffectiveBasePath() string {
	s.stateMu.RLock()
	defer s.stateMu.RUnlock()
	if s.basePath == "" {
		return "/"
	}
	return s.basePath
}

// EffectiveTLSMode returns active TLS mode ("auto", "custom", or "off").
func (s *Server) EffectiveTLSMode() TLSMode {
	s.stateMu.RLock()
	defer s.stateMu.RUnlock()
	if s.tlsMode == "" {
		return TLSModeOff
	}
	return s.tlsMode
}

// Shutdown gracefully stops the web panel HTTP/HTTPS server without touching the tunnel daemon.
func (s *Server) Shutdown(ctx context.Context) error {
	s.stopLinkTestServer()

	s.pairMu.Lock()
	if s.activePairSrv != nil {
		_ = s.activePairSrv.Close()
		s.activePairSrv = nil
	}
	s.pairMu.Unlock()

	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return nil
	}
	s.stopped = true
	ln := s.listener
	srv := s.httpSrv
	s.mu.Unlock()

	var err error
	if srv != nil {
		err = srv.Shutdown(ctx)
	}
	if ln != nil {
		_ = ln.Close()
	}
	return err
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeJSONError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, api.ErrorResponse{Error: msg})
}

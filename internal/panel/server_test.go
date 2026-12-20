package panel

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"raah-daro/internal/api"
	"raah-daro/internal/bot"
	"raah-daro/internal/core"
	"raah-daro/internal/forwarder"
	"raah-daro/internal/logs"
	"raah-daro/internal/peer"
	"raah-daro/internal/policy"
	"raah-daro/internal/transport"
	"raah-daro/internal/update"
)

type fakeBackend struct {
	err error
}

func (f *fakeBackend) GetStatus(context.Context) (*api.StatusResponse, error) {
	if f.err != nil {
		return nil, f.err
	}
	now := time.Now().UTC()
	return &api.StatusResponse{
		DaemonRunning:  true,
		Version:        "0.5.0-test",
		NodeID:         "node-test-kharej",
		Role:           "secondary",
		PeerReachable:  true,
		LastPeerSeenAt: &now,
		BestPathID:     "tcp-tls:p1",
		BestPathScore:  97.5,
		RoutingMode:    policy.ModeQuality,
		ObservedAt:     now,
	}, nil
}

func (f *fakeBackend) GetPaths(context.Context) (*api.PathsResponse, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &api.PathsResponse{
		NodeID:       "node-test-kharej",
		Role:         "secondary",
		MaxWarmPaths: 4,
		ObservedAt:   time.Now().UTC(),
	}, nil
}

func (f *fakeBackend) GetPeers(context.Context) (*api.PeersResponse, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &api.PeersResponse{ObservedAt: time.Now().UTC()}, nil
}

func (f *fakeBackend) GetMappings(context.Context) (*api.MappingsResponse, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &api.MappingsResponse{ObservedAt: time.Now().UTC()}, nil
}

func (f *fakeBackend) GetPolicy(context.Context) (*api.PolicyResponse, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &api.PolicyResponse{
		Policy:     policy.DefaultPolicyConfig(),
		ObservedAt: time.Now().UTC(),
	}, nil
}

func (f *fakeBackend) GetTransports(context.Context) (*api.TransportsResponse, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &api.TransportsResponse{
		Transports: transport.NewRegistry().List(),
		ObservedAt: time.Now().UTC(),
	}, nil
}

func (f *fakeBackend) GetEvents(context.Context, uint64, int) (*api.EventsResponse, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &api.EventsResponse{
		NodeID: "node-test-kharej",
		Events: []core.PathEvent{{
			Seq:       1,
			Timestamp: time.Now().UTC(),
			Type:      core.EventPathUP,
			Severity:  core.SeverityInfo,
			PathID:    "tcp-tls:p1",
			Message:   "path up",
		}},
		LatestSeq:  1,
		ObservedAt: time.Now().UTC(),
	}, nil
}

func (f *fakeBackend) GetLogs(context.Context, int) (*api.LogsResponse, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &api.LogsResponse{
		Count: 1,
		Entries: []logs.LogEntry{{
			Timestamp: time.Now().UTC(),
			Level:     "INFO",
			Component: "test",
			Message:   "redacted log entry",
		}},
		ObservedAt: time.Now().UTC(),
	}, nil
}

func (f *fakeBackend) GetDoctor(context.Context) (*api.DoctorResponse, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &api.DoctorResponse{
		OverallStatus: "PASS",
		PassCount:     1,
		ObservedAt:    time.Now().UTC(),
	}, nil
}

func (f *fakeBackend) GetMetrics(context.Context) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	return "# TYPE raah_daro_up gauge\nraah_daro_up{node_id=\"node-test-kharej\",role=\"secondary\"} 1\n", nil
}

func TestPanelSecurityBindValidation(t *testing.T) {
	if _, err := NewServer(Config{
		ListenAddr: "0.0.0.0:8088",
		Backend:    &fakeBackend{},
	}); err == nil {
		t.Fatal("expected non-loopback panel without AuthToken to be rejected")
	}

	srvWithToken, err := NewServer(Config{
		ListenAddr: "0.0.0.0:8088",
		Backend:    &fakeBackend{},
		AuthToken:  "panel-secret-token-123",
	})
	if err != nil {
		t.Fatalf("expected non-loopback panel with AuthToken to be accepted: %v", err)
	}
	if srvWithToken == nil {
		t.Fatal("expected non-nil server")
	}
}

func TestPanelReadOnlyAndAuthEnforcement(t *testing.T) {
	backend := &fakeBackend{}
	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Backend:    backend,
		AuthToken:  "panel-token-xyz",
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	if err := srv.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()

	baseURL := "http://" + srv.Addr().String()
	cli := &http.Client{Timeout: 3 * time.Second}

	// 1. Embedded static UI assets must load cleanly and include security headers + RTL HTML
	for _, asset := range []string{"/", "/style.css", "/app.js"} {
		resp, err := cli.Get(baseURL + asset)
		if err != nil {
			t.Fatalf("GET %s: %v", asset, err)
		}
		bodyBytes, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 on %s, got %d", asset, resp.StatusCode)
		}
		if resp.Header.Get("X-Frame-Options") != "DENY" || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("missing security headers on %s: %+v", asset, resp.Header)
		}
		if asset == "/" && !strings.Contains(string(bodyBytes), `dir="rtl"`) {
			t.Fatalf("expected Persian RTL Raah-Daro v2 index.html")
		}
	}

	// 2. Protected API & metrics routes reject unauthenticated requests with 401
	for _, ep := range []string{"/api/v1/status", "/api/v1/events", "/metrics"} {
		resp, err := cli.Get(baseURL + ep)
		if err != nil {
			t.Fatalf("GET %s without token: %v", ep, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401 on %s without token, got %d", ep, resp.StatusCode)
		}
	}

	// 3. Wrong bearer token -> 401; valid bearer token -> 200 across all read-only endpoints
	for _, ep := range []string{
		"/api/v1/status",
		"/api/v1/paths",
		"/api/v1/peers",
		"/api/v1/mappings",
		"/api/v1/policy",
		"/api/v1/transports",
		"/api/v1/events",
		"/api/v1/logs",
		"/api/v1/doctor",
		"/metrics",
	} {
		req, _ := http.NewRequest(http.MethodGet, baseURL+ep, nil)
		req.Header.Set("Authorization", "Bearer panel-token-xyz")
		resp, err := cli.Do(req)
		if err != nil {
			t.Fatalf("GET %s with token: %v", ep, err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 on %s, got %d (%s)", ep, resp.StatusCode, string(body))
		}
		if ep == "/metrics" && !strings.Contains(string(body), "raah_daro_up") {
			t.Fatalf("expected Prometheus metrics text, got %q", string(body))
		}
	}

	// 4. All mutating methods (POST, PUT, DELETE, PATCH) MUST return 405 Method Not Allowed
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		for _, path := range []string{"/api/v1/status", "/api/v1/policy/mode", "/api/v1/peers/remove", "/"} {
			req, _ := http.NewRequest(method, baseURL+path, strings.NewReader(`{"mode":"pinned"}`))
			req.Header.Set("Authorization", "Bearer panel-token-xyz")
			resp, err := cli.Do(req)
			if err != nil {
				t.Fatalf("%s %s: %v", method, path, err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusMethodNotAllowed {
				t.Fatalf("expected 405 for %s %s, got %d", method, path, resp.StatusCode)
			}
		}
	}

	// 5. Mutating API paths with GET also fail closed (404, not served & never reach index.html)
	reqMutGet, _ := http.NewRequest(http.MethodGet, baseURL+"/api/v1/policy/mode", nil)
	reqMutGet.Header.Set("Authorization", "Bearer panel-token-xyz")
	respMutGet, err := cli.Do(reqMutGet)
	if err != nil {
		t.Fatalf("GET /api/v1/policy/mode: %v", err)
	}
	_ = respMutGet.Body.Close()
	if respMutGet.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 on unmounted mutating endpoint GET /api/v1/policy/mode, got %d", respMutGet.StatusCode)
	}

	// 6. Daemon down returns 503 Service Unavailable cleanly
	backend.err = errors.Join(api.ErrDaemonNotRunning, errors.New("socket not found"))
	reqDown, _ := http.NewRequest(http.MethodGet, baseURL+"/api/v1/status", nil)
	reqDown.Header.Set("Authorization", "Bearer panel-token-xyz")
	respDown, err := cli.Do(reqDown)
	if err != nil {
		t.Fatalf("GET /api/v1/status when daemon down: %v", err)
	}
	_ = respDown.Body.Close()
	if respDown.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when daemon stopped, got %d", respDown.StatusCode)
	}
}

func TestPanelTOTP2FAAndRFC6238(t *testing.T) {
	// RFC 6238 SHA-1 vector with ASCII seed "12345678901234567890" (Base32 GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ)
	rfcSecret := "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	code59, err := GenerateTOTPCode(rfcSecret, time.Unix(59, 0).UTC())
	if err != nil {
		t.Fatalf("GenerateTOTPCode: %v", err)
	}
	if code59 != "287082" {
		t.Fatalf("RFC 6238 TOTP vector mismatch at t=59: got %s want 287082", code59)
	}

	genSecret, err := GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("GenerateTOTPSecret: %v", err)
	}
	uri, err := ProvisioningURI("Raah-Daro", "kharej-node", genSecret)
	if err != nil || !strings.HasPrefix(uri, "otpauth://totp/") || !strings.Contains(uri, "secret="+genSecret) {
		t.Fatalf("ProvisioningURI failed: uri=%q err=%v", uri, err)
	}

	// Reject short/invalid secrets
	if _, err := NewTOTPVerifier("SHORT"); err == nil {
		t.Fatal("expected short TOTP secret to be rejected")
	}

	// Verify monotonic step floor rejects superseded prior-window codes once newer step is accepted
	v, err := NewTOTPVerifier(rfcSecret)
	if err != nil {
		t.Fatalf("NewTOTPVerifier: %v", err)
	}
	tStep1 := time.Unix(30, 0).UTC()
	tStep2 := time.Unix(60, 0).UTC()
	codeStep1, _ := GenerateTOTPCode(rfcSecret, tStep1)
	codeStep2, _ := GenerateTOTPCode(rfcSecret, tStep2)
	if !v.Verify(codeStep2, tStep2) {
		t.Fatal("expected valid step2 code to pass")
	}
	if v.Verify(codeStep1, tStep2) {
		t.Fatal("expected superseded step1 code to be rejected once step2 has been used")
	}

	// Live HTTP Panel with BOTH Bearer token and RFC 6238 TOTP 2FA enabled
	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Backend:    &fakeBackend{},
		AuthToken:  "panel-secret-2fa",
		TOTPSecret: genSecret,
	})
	if err != nil {
		t.Fatalf("NewServer with TOTP: %v", err)
	}
	if err := srv.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()

	baseURL := "http://" + srv.Addr().String()
	cli := &http.Client{Timeout: 3 * time.Second}

	// Bearer token alone WITHOUT TOTP header -> 401 + X-Raah-Daro-TOTP-Required header
	reqNoTOTP, _ := http.NewRequest(http.MethodGet, baseURL+"/api/v1/status", nil)
	reqNoTOTP.Header.Set("Authorization", "Bearer panel-secret-2fa")
	respNoTOTP, err := cli.Do(reqNoTOTP)
	if err != nil {
		t.Fatalf("request without TOTP: %v", err)
	}
	_ = respNoTOTP.Body.Close()
	if respNoTOTP.StatusCode != http.StatusUnauthorized || respNoTOTP.Header.Get("X-Raah-Daro-TOTP-Required") != "true" {
		t.Fatalf("expected 401 + X-Raah-Daro-TOTP-Required when missing TOTP, got %d (%+v)",
			respNoTOTP.StatusCode, respNoTOTP.Header)
	}

	// Invalid TOTP -> 401
	reqBadTOTP, _ := http.NewRequest(http.MethodGet, baseURL+"/api/v1/status", nil)
	reqBadTOTP.Header.Set("Authorization", "Bearer panel-secret-2fa")
	reqBadTOTP.Header.Set(HeaderTOTP, "000000")
	// Make sure "000000" isn't coincidentally valid right now
	liveCode, _ := GenerateTOTPCode(genSecret, time.Now().UTC())
	if liveCode == "000000" {
		reqBadTOTP.Header.Set(HeaderTOTP, "111111")
	}
	respBadTOTP, err := cli.Do(reqBadTOTP)
	if err != nil {
		t.Fatalf("request bad TOTP: %v", err)
	}
	_ = respBadTOTP.Body.Close()
	if respBadTOTP.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on wrong TOTP, got %d", respBadTOTP.StatusCode)
	}

	// Valid Bearer + valid current TOTP -> 200 across multiple endpoints in same window
	for _, ep := range []string{"/api/v1/status", "/api/v1/paths", "/metrics"} {
		reqOK, _ := http.NewRequest(http.MethodGet, baseURL+ep, nil)
		reqOK.Header.Set("Authorization", "Bearer panel-secret-2fa")
		reqOK.Header.Set(HeaderTOTP, liveCode)
		respOK, err := cli.Do(reqOK)
		if err != nil {
			t.Fatalf("GET %s with 2FA: %v", ep, err)
		}
		_ = respOK.Body.Close()
		if respOK.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 on %s with valid 2FA, got %d", ep, respOK.StatusCode)
		}
	}

	// Mutating POST STILL returns 405 even with valid Bearer + TOTP
	reqPost, _ := http.NewRequest(http.MethodPost, baseURL+"/api/v1/status", strings.NewReader("{}"))
	reqPost.Header.Set("Authorization", "Bearer panel-secret-2fa")
	reqPost.Header.Set(HeaderTOTP, liveCode)
	respPost, err := cli.Do(reqPost)
	if err != nil {
		t.Fatalf("POST with 2FA: %v", err)
	}
	_ = respPost.Body.Close()
	if respPost.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 on POST even with valid 2FA, got %d", respPost.StatusCode)
	}

	// Read-only capabilities report controls_enabled=false & totp_enabled=true
	reqCaps, _ := http.NewRequest(http.MethodGet, baseURL+"/api/v1/capabilities", nil)
	reqCaps.Header.Set("Authorization", "Bearer panel-secret-2fa")
	reqCaps.Header.Set(HeaderTOTP, liveCode)
	respCaps, err := cli.Do(reqCaps)
	if err != nil {
		t.Fatalf("GET /api/v1/capabilities: %v", err)
	}
	defer respCaps.Body.Close()
	if respCaps.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on capabilities, got %d", respCaps.StatusCode)
	}
	var caps CapabilitiesResponse
	if err := json.NewDecoder(respCaps.Body).Decode(&caps); err != nil {
		t.Fatalf("decode capabilities: %v", err)
	}
	if caps.ControlsEnabled || !caps.TOTPEnabled {
		t.Fatalf("expected ControlsEnabled=false TOTPEnabled=true, got %+v", caps)
	}
}

type fakeInteractiveBackend struct {
	fakeBackend
	mu         sync.Mutex
	policy     policy.PolicyConfig
	transports *transport.Registry
	peers      []*peer.Peer
}

func newFakeInteractiveBackend() *fakeInteractiveBackend {
	reg := transport.NewRegistry()
	return &fakeInteractiveBackend{
		policy:     policy.DefaultPolicyConfig(),
		transports: reg,
		peers: []*peer.Peer{
			{
				NodeID:      "node-peer-1",
				Fingerprint: "sha256:testpeerfingerprint1234",
				Role:        "primary",
				LastAddress: "198.51.100.10:19443",
				PairedAt:    time.Now().UTC(),
				Status:      "active",
			},
		},
	}
}

func (f *fakeInteractiveBackend) GetPeers(context.Context) (*api.PeersResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]*peer.Peer, len(f.peers))
	copy(out, f.peers)
	return &api.PeersResponse{Peers: out, ObservedAt: time.Now().UTC()}, nil
}

func (f *fakeInteractiveBackend) GetPolicy(context.Context) (*api.PolicyResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return &api.PolicyResponse{
		Policy:     f.policy,
		ObservedAt: time.Now().UTC(),
	}, nil
}

func (f *fakeInteractiveBackend) GetTransports(context.Context) (*api.TransportsResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return &api.TransportsResponse{
		Transports: f.transports.List(),
		ObservedAt: time.Now().UTC(),
	}, nil
}

func (f *fakeInteractiveBackend) SetPolicyMode(_ context.Context, mode policy.Mode) (*api.PolicyResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch mode {
	case policy.ModeQuality, policy.ModeWeighted, policy.ModeFailoverOnly, policy.ModePinned:
		f.policy.Mode = mode
		f.policy.Source = "panel-test"
		return &api.PolicyResponse{Policy: f.policy, ObservedAt: time.Now().UTC()}, nil
	default:
		return nil, fmt.Errorf("unsupported routing mode %q", mode)
	}
}

func (f *fakeInteractiveBackend) SetPolicyPin(_ context.Context, req api.PolicyPinRequest) (*api.PolicyResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if req.Unpin {
		f.policy.PinnedPathID = ""
		f.policy.PinnedCarrier = ""
		f.policy.PinnedStrict = false
		if f.policy.Mode == policy.ModePinned {
			f.policy.Mode = policy.ModeQuality
		}
	} else {
		f.policy.PinnedPathID = req.PathID
		f.policy.PinnedCarrier = req.Carrier
		f.policy.PinnedStrict = req.Strict
		f.policy.Mode = policy.ModePinned
	}
	f.policy.Source = "panel-test"
	return &api.PolicyResponse{Policy: f.policy, ObservedAt: time.Now().UTC()}, nil
}

func (f *fakeInteractiveBackend) SetPathDrain(_ context.Context, pathID string, drain bool) (*api.PolicyResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if strings.TrimSpace(pathID) == "" {
		return nil, errors.New("path_id is required")
	}
	var next []string
	found := false
	for _, d := range f.policy.DrainedPaths {
		if d == pathID {
			found = true
			if drain {
				next = append(next, d)
			}
			continue
		}
		next = append(next, d)
	}
	if drain && !found {
		next = append(next, pathID)
	}
	f.policy.DrainedPaths = next
	return &api.PolicyResponse{Policy: f.policy, ObservedAt: time.Now().UTC()}, nil
}

func (f *fakeInteractiveBackend) UpdateTransport(_ context.Context, req api.TransportUpdateRequest) (*api.TransportsResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	entries := f.transports.List()
	var spec transport.TransportSpec
	found := false
	for _, e := range entries {
		if e.Spec.Name == req.Name {
			spec = e.Spec
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("unknown transport %q", req.Name)
	}
	if req.Enabled != nil {
		spec.Enabled = *req.Enabled
	}
	if req.EligibleFor != nil {
		spec.EligibleFor = *req.EligibleFor
	}
	if req.Role != nil {
		spec.Role = *req.Role
	}
	if err := f.transports.SetOwnerSpec(spec); err != nil {
		return nil, err
	}
	return &api.TransportsResponse{
		Transports: f.transports.List(),
		ObservedAt: time.Now().UTC(),
	}, nil
}

func (f *fakeInteractiveBackend) RemovePeer(_ context.Context, nodeID string) (*api.PeerRemoveResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, p := range f.peers {
		if p.NodeID == nodeID {
			f.peers = append(f.peers[:i], f.peers[i+1:]...)
			return &api.PeerRemoveResponse{
				Removed:              true,
				NodeID:               nodeID,
				DisconnectedSessions: 1,
				ObservedAt:           time.Now().UTC(),
			}, nil
		}
	}
	return nil, fmt.Errorf("peer %s not found", nodeID)
}

func TestPanelInteractiveControlSecurityValidation(t *testing.T) {
	ctrlBackend := newFakeInteractiveBackend()

	// 1. Non-loopback interactive panel MUST have AuthToken even if AllowRemoteNoAuth=true
	if _, err := NewServer(Config{
		ListenAddr:        "0.0.0.0:8088",
		Backend:           ctrlBackend,
		ControlBackend:    ctrlBackend,
		EnableControls:    true,
		AllowRemoteNoAuth: true,
	}); err == nil {
		t.Fatal("expected non-loopback interactive panel without AuthToken to be rejected even with AllowRemoteNoAuth=true")
	}

	// 2. EnableControls=true with read-only backend (does not implement ControlBackend) fails closed
	if _, err := NewServer(Config{
		ListenAddr:     "127.0.0.1:8088",
		Backend:        &fakeBackend{},
		EnableControls: true,
		AuthToken:      "tok",
	}); err == nil {
		t.Fatal("expected interactive panel with non-ControlBackend to be rejected")
	}

	// 3. Non-loopback interactive panel with strong AuthToken + ControlBackend succeeds
	if _, err := NewServer(Config{
		ListenAddr:     "0.0.0.0:8088",
		Backend:        ctrlBackend,
		EnableControls: true,
		AuthToken:      "strong-token-xyz",
	}); err != nil {
		t.Fatalf("expected non-loopback interactive panel with AuthToken to succeed: %v", err)
	}
}

func TestPanelInteractiveControlsAndCSRFEnforcement(t *testing.T) {
	totpSec, err := GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("GenerateTOTPSecret: %v", err)
	}
	ctrlBackend := newFakeInteractiveBackend()
	srv, err := NewServer(Config{
		ListenAddr:     "127.0.0.1:0",
		Backend:        ctrlBackend,
		EnableControls: true,
		AuthToken:      "ctrl-token-abc",
		TOTPSecret:     totpSec,
	})
	if err != nil {
		t.Fatalf("NewServer interactive: %v", err)
	}
	if err := srv.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()

	baseURL := "http://" + srv.Addr().String()
	cli := &http.Client{Timeout: 3 * time.Second}
	liveCode, err := GenerateTOTPCode(totpSec, time.Now().UTC())
	if err != nil {
		t.Fatalf("GenerateTOTPCode: %v", err)
	}

	// 1. Embedded HTML/JS assets expose interactive hooks without inline handlers
	for _, check := range []struct {
		asset  string
		needle string
	}{
		{"/", `id="tunnels-grid"`},
		{"/", `id="coord-rev-table"`},
		{"/app.js", `/api/v1/tunnels`},
		{"/style.css", `--amber`},
	} {
		resp, err := cli.Get(baseURL + check.asset)
		if err != nil {
			t.Fatalf("GET %s: %v", check.asset, err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(b), check.needle) {
			t.Fatalf("expected 200 and %q in %s (status=%d)", check.needle, check.asset, resp.StatusCode)
		}
	}

	doCtrl := func(method, path, body, origin, referer, contentType, tok, totp string) (int, []byte) {
		req, err := http.NewRequest(method, baseURL+path, strings.NewReader(body))
		if err != nil {
			t.Fatalf("NewRequest: %v", err)
		}
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		if totp != "" {
			req.Header.Set(HeaderTOTP, totp)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if referer != "" {
			req.Header.Set("Referer", referer)
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		resp, err := cli.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, raw
	}

	// 2. Capabilities endpoint reports controls_enabled=true, totp_enabled=true
	if st, _ := doCtrl(http.MethodGet, "/api/v1/capabilities", "", "", "", "", "", ""); st != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unauthenticated capabilities, got %d", st)
	}
	st, rawCaps := doCtrl(http.MethodGet, "/api/v1/capabilities", "", "", "", "", "ctrl-token-abc", liveCode)
	if st != http.StatusOK {
		t.Fatalf("expected 200 capabilities, got %d (%s)", st, string(rawCaps))
	}
	var caps CapabilitiesResponse
	if err := json.Unmarshal(rawCaps, &caps); err != nil || !caps.ControlsEnabled || !caps.TOTPEnabled {
		t.Fatalf("unexpected capabilities payload %s: %+v err=%v", string(rawCaps), caps, err)
	}

	// 3. Method, Auth, CSRF Origin/Referer, Content-Type, and JSON strictness guards
	if st, _ := doCtrl(http.MethodGet, "/api/v1/policy/mode", "", "", "", "", "ctrl-token-abc", liveCode); st != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 on GET /api/v1/policy/mode, got %d", st)
	}
	if st, _ := doCtrl(http.MethodPut, "/api/v1/policy/mode", `{"mode":"weighted"}`, baseURL, "", "application/json", "ctrl-token-abc", liveCode); st != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 on PUT /api/v1/policy/mode, got %d", st)
	}
	if st, _ := doCtrl(http.MethodPost, "/api/v1/policy/mode", `{"mode":"weighted"}`, baseURL, "", "application/json", "ctrl-token-abc", ""); st != http.StatusUnauthorized {
		t.Fatalf("expected 401 without TOTP on POST, got %d", st)
	}
	if st, _ := doCtrl(http.MethodPost, "/api/v1/policy/mode", `{"mode":"weighted"}`, "https://evil.example", "", "application/json", "ctrl-token-abc", liveCode); st != http.StatusForbidden {
		t.Fatalf("expected 403 on cross-origin Origin, got %d", st)
	}
	if st, _ := doCtrl(http.MethodPost, "/api/v1/policy/mode", `{"mode":"weighted"}`, "null", "", "application/json", "ctrl-token-abc", liveCode); st != http.StatusForbidden {
		t.Fatalf("expected 403 on null Origin, got %d", st)
	}
	if st, _ := doCtrl(http.MethodPost, "/api/v1/policy/mode", `{"mode":"weighted"}`, "", "https://evil.example/csrf", "application/json", "ctrl-token-abc", liveCode); st != http.StatusForbidden {
		t.Fatalf("expected 403 on cross-origin Referer, got %d", st)
	}
	if st, _ := doCtrl(http.MethodPost, "/api/v1/policy/mode", `{"mode":"weighted"}`, baseURL, "", "text/plain", "ctrl-token-abc", liveCode); st != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 on text/plain Content-Type, got %d", st)
	}
	if st, _ := doCtrl(http.MethodPost, "/api/v1/policy/mode", `{"mode":"weighted"}{"extra":1}`, baseURL, "", "application/json", "ctrl-token-abc", liveCode); st != http.StatusBadRequest {
		t.Fatalf("expected 400 on trailing JSON object, got %d", st)
	}
	if st, _ := doCtrl(http.MethodPost, "/api/v1/policy/mode", `{invalid`, baseURL, "", "application/json", "ctrl-token-abc", liveCode); st != http.StatusBadRequest {
		t.Fatalf("expected 400 on malformed JSON, got %d", st)
	}

	// 4. All 5 management POST actions succeed with valid same-origin + auth + application/json
	st, rawMode := doCtrl(http.MethodPost, "/api/v1/policy/mode", `{"mode":"weighted"}`, baseURL, "", "application/json", "ctrl-token-abc", liveCode)
	if st != http.StatusOK {
		t.Fatalf("expected 200 policy/mode, got %d (%s)", st, string(rawMode))
	}
	var polModeResp api.PolicyResponse
	if err := json.Unmarshal(rawMode, &polModeResp); err != nil || polModeResp.Policy.Mode != policy.ModeWeighted {
		t.Fatalf("expected weighted mode, got %+v err=%v", polModeResp, err)
	}

	st, rawPin := doCtrl(http.MethodPost, "/api/v1/policy/pin", `{"carrier":"wss-tls","strict":true}`, baseURL, "", "application/json", "ctrl-token-abc", liveCode)
	var polPinResp api.PolicyResponse
	if st != http.StatusOK || json.Unmarshal(rawPin, &polPinResp) != nil || polPinResp.Policy.PinnedCarrier != "wss-tls" || !polPinResp.Policy.PinnedStrict {
		t.Fatalf("expected pinned wss-tls strict, st=%d got=%+v", st, polPinResp.Policy)
	}

	st, rawUnpin := doCtrl(http.MethodPost, "/api/v1/policy/pin", `{"unpin":true}`, baseURL, "", "application/json", "ctrl-token-abc", liveCode)
	var polUnpinResp api.PolicyResponse
	if st != http.StatusOK || json.Unmarshal(rawUnpin, &polUnpinResp) != nil || polUnpinResp.Policy.PinnedCarrier != "" || polUnpinResp.Policy.Mode == policy.ModePinned {
		t.Fatalf("expected unpinned policy, st=%d got=%+v", st, polUnpinResp.Policy)
	}

	st, rawDrain := doCtrl(http.MethodPost, "/api/v1/paths/drain", `{"path_id":"tcp-tls:p1","drain":true}`, baseURL, "", "application/json", "ctrl-token-abc", liveCode)
	var polDrainResp api.PolicyResponse
	if st != http.StatusOK || json.Unmarshal(rawDrain, &polDrainResp) != nil || len(polDrainResp.Policy.DrainedPaths) != 1 || polDrainResp.Policy.DrainedPaths[0] != "tcp-tls:p1" {
		t.Fatalf("expected drained path tcp-tls:p1, st=%d got=%+v", st, polDrainResp.Policy.DrainedPaths)
	}

	st, rawTr := doCtrl(http.MethodPost, "/api/v1/transports/update",
		`{"name":"wss-tls","enabled":true,"eligible_for":{"health_check":true,"real_traffic":true,"load_balancing":true}}`,
		baseURL, "", "application/json", "ctrl-token-abc", liveCode)
	if st != http.StatusOK {
		t.Fatalf("expected 200 transports/update, got %d (%s)", st, string(rawTr))
	}
	var trResp api.TransportsResponse
	if err := json.Unmarshal(rawTr, &trResp); err != nil {
		t.Fatalf("decode transports: %v", err)
	}
	foundWSS := false
	for _, tr := range trResp.Transports {
		if tr.Spec.Name == transport.CarrierWSS && tr.Spec.Enabled && tr.Spec.EligibleFor.LoadBalancing {
			foundWSS = true
		}
	}
	if !foundWSS {
		t.Fatalf("expected wss-tls enabled+load_balancing in %+v", trResp.Transports)
	}

	st, rawRm := doCtrl(http.MethodPost, "/api/v1/peers/remove", `{"node_id":"node-peer-1"}`, baseURL, "", "application/json", "ctrl-token-abc", liveCode)
	if st != http.StatusOK {
		t.Fatalf("expected 200 peers/remove, got %d (%s)", st, string(rawRm))
	}
	var rmResp api.PeerRemoveResponse
	if err := json.Unmarshal(rawRm, &rmResp); err != nil || !rmResp.Removed || rmResp.DisconnectedSessions != 1 {
		t.Fatalf("unexpected peers/remove response: %+v err=%v", rmResp, err)
	}

	// Second remove of same peer maps cleanly to 404
	if st, _ := doCtrl(http.MethodPost, "/api/v1/peers/remove", `{"node_id":"node-peer-1"}`, baseURL, "", "application/json", "ctrl-token-abc", liveCode); st != http.StatusNotFound {
		t.Fatalf("expected 404 removing absent peer, got %d", st)
	}
}

func TestPanelGzipCompressionAndStaticETagCaching(t *testing.T) {
	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Backend:    &fakeBackend{},
		AuthToken:  "cache-gzip-token",
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	if err := srv.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer srv.Shutdown(context.Background())

	baseURL := "http://" + srv.Addr().String()
	// Disable auto-decompression on Transport so we inspect raw Content-Encoding & ETag cleanly.
	cli := &http.Client{
		Timeout: 4 * time.Second,
		Transport: &http.Transport{
			DisableCompression: true,
		},
	}

	// 1. Gzip + ETag + Cache-Control on large static assets (/, /style.css, /app.js)
	for _, tc := range []struct {
		path      string
		wantCache string
		wantSub   string
	}{
		{"/", "no-cache", `dir="rtl"`},
		{"/style.css", "public, max-age=300", ":root"},
		{"/app.js", "public, max-age=300", "/api/v1/"},
	} {
		req, _ := http.NewRequest(http.MethodGet, baseURL+tc.path, nil)
		req.Header.Set("Accept-Encoding", "gzip, deflate")
		resp, err := cli.Do(req)
		if err != nil {
			t.Fatalf("GET %s gzip: %v", tc.path, err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status=%d", tc.path, resp.StatusCode)
		}
		if gotEnc := resp.Header.Get("Content-Encoding"); gotEnc != "gzip" {
			t.Fatalf("expected Content-Encoding: gzip on %s, got %q", tc.path, gotEnc)
		}
		if gotCC := resp.Header.Get("Cache-Control"); gotCC != tc.wantCache {
			t.Fatalf("expected Cache-Control %q on %s, got %q", tc.wantCache, tc.path, gotCC)
		}
		etag := resp.Header.Get("ETag")
		if etag == "" {
			t.Fatalf("expected non-empty ETag on %s", tc.path)
		}
		gzr, gerr := gzip.NewReader(resp.Body)
		if gerr != nil {
			t.Fatalf("gzip.NewReader(%s): %v", tc.path, gerr)
		}
		decoded, derr := io.ReadAll(gzr)
		_ = gzr.Close()
		_ = resp.Body.Close()
		if derr != nil || !strings.Contains(string(decoded), tc.wantSub) {
			t.Fatalf("decoded %s missing %q: err=%v len=%d", tc.path, tc.wantSub, derr, len(decoded))
		}

		// Conditional If-None-Match (exact strong + weak variant) returns 304 without Content-Encoding: gzip
		for _, inm := range []string{etag, "W/" + etag} {
			req304, _ := http.NewRequest(http.MethodGet, baseURL+tc.path, nil)
			req304.Header.Set("Accept-Encoding", "gzip")
			req304.Header.Set("If-None-Match", inm)
			r304, err := cli.Do(req304)
			if err != nil {
				t.Fatalf("GET %s If-None-Match(%s): %v", tc.path, inm, err)
			}
			b304, _ := io.ReadAll(r304.Body)
			_ = r304.Body.Close()
			if r304.StatusCode != http.StatusNotModified {
				t.Fatalf("expected 304 for %s If-None-Match=%s, got %d", tc.path, inm, r304.StatusCode)
			}
			if r304.Header.Get("Content-Encoding") != "" || len(b304) != 0 {
				t.Fatalf("expected empty uncompressed 304 on %s, got enc=%q len=%d", tc.path, r304.Header.Get("Content-Encoding"), len(b304))
			}
		}

		// HEAD must NEVER compress or emit body
		reqHead, _ := http.NewRequest(http.MethodHead, baseURL+tc.path, nil)
		reqHead.Header.Set("Accept-Encoding", "gzip")
		rHead, err := cli.Do(reqHead)
		if err != nil {
			t.Fatalf("HEAD %s: %v", tc.path, err)
		}
		bHead, _ := io.ReadAll(rHead.Body)
		_ = rHead.Body.Close()
		if rHead.StatusCode != http.StatusOK || rHead.Header.Get("Content-Encoding") != "" || len(bHead) != 0 {
			t.Fatalf("HEAD %s compressed or non-empty: status=%d enc=%q len=%d", tc.path, rHead.StatusCode, rHead.Header.Get("Content-Encoding"), len(bHead))
		}
	}

	// 2. WOFF2 already-compressed font must NOT be gzip-compressed and uses max-age=300 + ETag
	reqFont, _ := http.NewRequest(http.MethodGet, baseURL+"/vazirmatn.woff2", nil)
	reqFont.Header.Set("Accept-Encoding", "gzip")
	rFont, err := cli.Do(reqFont)
	if err != nil {
		t.Fatalf("GET /vazirmatn.woff2: %v", err)
	}
	fontBytes, _ := io.ReadAll(rFont.Body)
	_ = rFont.Body.Close()
	if rFont.StatusCode != http.StatusOK || len(fontBytes) < 1000 || rFont.Header.Get("Content-Encoding") != "" || rFont.Header.Get("ETag") == "" {
		t.Fatalf("unexpected font response: status=%d len=%d enc=%q etag=%q",
			rFont.StatusCode, len(fontBytes), rFont.Header.Get("Content-Encoding"), rFont.Header.Get("ETag"))
	}

	// 3. Large API JSON response (>256B) compresses while retaining Cache-Control: no-store
	reqAPI, _ := http.NewRequest(http.MethodGet, baseURL+"/api/v1/transports", nil)
	reqAPI.Header.Set("Authorization", "Bearer cache-gzip-token")
	reqAPI.Header.Set("Accept-Encoding", "gzip")
	rAPI, err := cli.Do(reqAPI)
	if err != nil {
		t.Fatalf("GET /api/v1/transports: %v", err)
	}
	if rAPI.StatusCode != http.StatusOK || rAPI.Header.Get("Content-Encoding") != "gzip" || rAPI.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("expected gzip + Cache-Control: no-store on /api/v1/transports, got status=%d enc=%q cc=%q",
			rAPI.StatusCode, rAPI.Header.Get("Content-Encoding"), rAPI.Header.Get("Cache-Control"))
	}
	gzAPI, err := gzip.NewReader(rAPI.Body)
	if err != nil {
		t.Fatalf("gzip API reader: %v", err)
	}
	apiJSON, _ := io.ReadAll(gzAPI)
	_ = gzAPI.Close()
	_ = rAPI.Body.Close()
	if !strings.Contains(string(apiJSON), "tcp-tls") {
		t.Fatalf("expected decoded API JSON to contain tcp-tls, got %s", string(apiJSON))
	}

	// 4. Small JSON/metrics (<256B) stays uncompressed and retains Cache-Control: no-store
	for _, ep := range []string{"/api/v1/doctor", "/metrics"} {
		reqSm, _ := http.NewRequest(http.MethodGet, baseURL+ep, nil)
		reqSm.Header.Set("Authorization", "Bearer cache-gzip-token")
		reqSm.Header.Set("Accept-Encoding", "gzip")
		rSm, err := cli.Do(reqSm)
		if err != nil {
			t.Fatalf("GET %s: %v", ep, err)
		}
		bSm, _ := io.ReadAll(rSm.Body)
		_ = rSm.Body.Close()
		if len(bSm) >= minGzipResponseBytes {
			t.Fatalf("test assumption violated: %s returned %d >= %d bytes", ep, len(bSm), minGzipResponseBytes)
		}
		if rSm.Header.Get("Content-Encoding") != "" || rSm.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("expected small %s uncompressed with no-store, got enc=%q cc=%q",
				ep, rSm.Header.Get("Content-Encoding"), rSm.Header.Get("Cache-Control"))
		}
	}
}

type fakeBatchMappingBackend struct {
	fakeInteractiveBackend
	daemonDown bool
	failOn     string
	calls      int
}

func (f *fakeBatchMappingBackend) AddMapping(_ context.Context, req api.MappingAddRequest) (*api.MappingMutateResponse, error) {
	if f.daemonDown {
		return nil, api.ErrDaemonNotRunning
	}
	return &api.MappingMutateResponse{
		Rule:          &forwarder.MappingRule{ID: "single-1", Protocol: req.Protocol, ListenAddr: req.ListenAddr, TargetAddr: req.TargetAddr},
		HotApplied:    true,
		MappingsCount: 1,
		ObservedAt:    time.Now().UTC(),
	}, nil
}

func (f *fakeBatchMappingBackend) RemoveMapping(_ context.Context, id string) (*api.MappingMutateResponse, error) {
	if f.daemonDown {
		return nil, api.ErrDaemonNotRunning
	}
	return &api.MappingMutateResponse{HotApplied: true, MappingsCount: 0, ObservedAt: time.Now().UTC()}, nil
}

func (f *fakeBatchMappingBackend) AddMappingsBatch(_ context.Context, req api.MappingBatchAddRequest) (*api.MappingBatchMutateResponse, error) {
	f.calls++
	if f.daemonDown {
		return nil, api.ErrDaemonNotRunning
	}
	var added []*forwarder.MappingRule
	for i, r := range req.Rules {
		if f.failOn != "" && r.ListenAddr == f.failOn {
			return nil, fmt.Errorf("failed to bind live listener for %s: address already in use", r.ListenAddr)
		}
		added = append(added, &forwarder.MappingRule{
			ID:            fmt.Sprintf("batch-%d", i+1),
			Protocol:      r.Protocol,
			ListenAddr:    r.ListenAddr,
			TargetAddr:    r.TargetAddr,
			ProxyProtocol: r.ProxyProtocol,
			Enabled:       true,
		})
	}
	return &api.MappingBatchMutateResponse{
		Added:         added,
		AddedCount:    len(added),
		HotApplied:    true,
		MappingsCount: len(added),
		ObservedAt:    time.Now().UTC(),
	}, nil
}

func TestPanelMappingBatchAndSystemIntegrations(t *testing.T) {
	dataDir := t.TempDir()

	// Seed Telegram bot config + alert queue + offline updater state in DataDir.
	secretTok := "987654321:SUPER_SECRET_BOT_TOKEN_DO_NOT_LEAK"
	secretChatID := int64(5544332211)
	if err := bot.SaveConfig(bot.ConfigPath(dataDir), bot.Config{
		Version:        1,
		Enabled:        true,
		BotToken:       secretTok,
		AllowedChatIDs: []int64{secretChatID},
		PollInterval:   4 * time.Second,
		AlertCooldown:  45 * time.Second,
	}); err != nil {
		t.Fatalf("bot.SaveConfig: %v", err)
	}
	aq, err := bot.LoadAlertQueue(bot.QueuePath(dataDir), 50)
	if err != nil {
		t.Fatalf("LoadAlertQueue: %v", err)
	}
	if err := aq.Enqueue(bot.QueuedAlert{Key: "test-alert", Severity: "warn", Text: "pending offline alert"}); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	updatesDir := filepath.Join(dataDir, "updates")
	if err := os.MkdirAll(updatesDir, 0700); err != nil {
		t.Fatalf("mkdir updates: %v", err)
	}
	upState := update.UpdateState{
		LastOperation:     "apply",
		UpdatedAt:         time.Now().UTC(),
		TargetBinary:      "/usr/local/bin/raah-daro",
		Version:           "0.9.5",
		ActiveSHA256:      "aaaaaaaaaaaaaaaa1111111111111111",
		PreviousSHA256:    "bbbbbbbbbbbbbbbb2222222222222222",
		SignerFingerprint: "fp-ed25519-test",
	}
	upRaw, _ := json.Marshal(upState)
	if err := os.WriteFile(filepath.Join(updatesDir, update.StateFileName), upRaw, 0600); err != nil {
		t.Fatalf("write update-state.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(updatesDir, update.PreviousBackupName), []byte("old-bin"), 0700); err != nil {
		t.Fatalf("write previous.bin.bak: %v", err)
	}

	backend := &fakeBatchMappingBackend{
		fakeInteractiveBackend: *newFakeInteractiveBackend(),
		failOn:                 "0.0.0.0:2083",
	}
	srv, err := NewServer(Config{
		ListenAddr:     "127.0.0.1:0",
		DataDir:        dataDir,
		Backend:        backend,
		EnableControls: true,
		AuthToken:      "m3-test-token",
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	if err := srv.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer srv.Shutdown(context.Background())

	baseURL := "http://" + srv.Addr().String()
	cli := &http.Client{Timeout: 3 * time.Second}

	doReq := func(method, path, body, origin, tok string) (int, []byte) {
		req, err := http.NewRequest(method, baseURL+path, strings.NewReader(body))
		if err != nil {
			t.Fatalf("NewRequest: %v", err)
		}
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := cli.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, raw
	}

	// 1. /api/v1/system/integrations requires auth, rejects POST with 405, and NEVER leaks BotToken or AllowedChatIDs
	if st, _ := doReq(http.MethodGet, "/api/v1/system/integrations", "", "", ""); st != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated /api/v1/system/integrations, got %d", st)
	}
	if st, _ := doReq(http.MethodPost, "/api/v1/system/integrations", `{}`, baseURL, "m3-test-token"); st != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 POST /api/v1/system/integrations, got %d", st)
	}
	st, intRaw := doReq(http.MethodGet, "/api/v1/system/integrations", "", "", "m3-test-token")
	if st != http.StatusOK {
		t.Fatalf("expected 200 GET /api/v1/system/integrations, got %d (%s)", st, string(intRaw))
	}
	intStr := string(intRaw)
	if strings.Contains(intStr, secretTok) || strings.Contains(intStr, "SUPER_SECRET") || strings.Contains(intStr, "5544332211") {
		t.Fatalf("SECRET LEAKED in /api/v1/system/integrations: %s", intStr)
	}
	var intJSON struct {
		Telegram struct {
			Configured       bool `json:"configured"`
			Enabled          bool `json:"enabled"`
			HasBotToken      bool `json:"has_bot_token"`
			AllowedChatCount int  `json:"allowed_chat_count"`
			QueueDepth       int  `json:"queue_depth"`
		} `json:"telegram"`
		Updater struct {
			HasState          bool   `json:"has_state"`
			HasRollbackBackup bool   `json:"has_rollback_backup"`
			LastOperation     string `json:"last_operation"`
			Version           string `json:"version"`
			ActiveSHA256      string `json:"active_sha256"`
		} `json:"updater"`
		Passkey struct {
			RegisteredCount int  `json:"registered_count"`
			TOTPEnabled     bool `json:"totp_enabled"`
		} `json:"passkey"`
	}
	if err := json.Unmarshal(intRaw, &intJSON); err != nil {
		t.Fatalf("unmarshal integrations: %v", err)
	}
	if !intJSON.Telegram.Configured || !intJSON.Telegram.Enabled || !intJSON.Telegram.HasBotToken || intJSON.Telegram.AllowedChatCount != 1 || intJSON.Telegram.QueueDepth != 1 {
		t.Fatalf("unexpected telegram integration view: %+v", intJSON.Telegram)
	}
	if !intJSON.Updater.HasState || !intJSON.Updater.HasRollbackBackup || intJSON.Updater.Version != "0.9.5" || intJSON.Updater.LastOperation != "apply" {
		t.Fatalf("unexpected updater integration view: %+v", intJSON.Updater)
	}

	// 2. /api/v1/mappings/batch CSRF & live backend delegation + conflict 409
	if st, _ := doReq(http.MethodPost, "/api/v1/mappings/batch", `{"rules":[{"listen_addr":"0.0.0.0:443","target_addr":"127.0.0.1:443"}]}`, "https://evil.example", "m3-test-token"); st != http.StatusForbidden {
		t.Fatalf("expected 403 cross-origin batch POST, got %d", st)
	}
	st, batchRaw := doReq(http.MethodPost, "/api/v1/mappings/batch",
		`{"rules":[{"protocol":"tcp","listen_addr":"0.0.0.0:443","target_addr":"127.0.0.1:443","proxy_protocol":"v2"},{"protocol":"tcp","listen_addr":"0.0.0.0:2053","target_addr":"127.0.0.1:2053"}]}`,
		baseURL, "m3-test-token")
	if st != http.StatusOK {
		t.Fatalf("expected 200 live batch add, got %d (%s)", st, string(batchRaw))
	}
	var batchResp api.MappingBatchMutateResponse
	if err := json.Unmarshal(batchRaw, &batchResp); err != nil || !batchResp.HotApplied || batchResp.AddedCount != 2 {
		t.Fatalf("unexpected batch response: %+v err=%v", batchResp, err)
	}

	// Live bind failure returns 409 Conflict
	if st, _ := doReq(http.MethodPost, "/api/v1/mappings/batch",
		`{"rules":[{"protocol":"tcp","listen_addr":"0.0.0.0:2083","target_addr":"127.0.0.1:2083"}]}`,
		baseURL, "m3-test-token"); st != http.StatusConflict {
		t.Fatalf("expected 409 on bind conflict in live batch add, got %d", st)
	}

	// 3. Offline fallback when daemon is stopped -> persists cleanly via forwarder.MapStore.AddRulesBatch
	backend.daemonDown = true
	st, offRaw := doReq(http.MethodPost, "/api/v1/mappings/batch",
		`{"rules":[{"protocol":"tcp","listen_addr":"0.0.0.0:8443","target_addr":"127.0.0.1:8443"},{"protocol":"udp","listen_addr":"0.0.0.0:51820","target_addr":"127.0.0.1:51820"}]}`,
		baseURL, "m3-test-token")
	if st != http.StatusOK {
		t.Fatalf("expected 200 offline batch fallback, got %d (%s)", st, string(offRaw))
	}
	var offResp api.MappingBatchMutateResponse
	if err := json.Unmarshal(offRaw, &offResp); err != nil || offResp.HotApplied || offResp.AddedCount != 2 || offResp.MappingsCount != 2 {
		t.Fatalf("unexpected offline batch response: %+v err=%v", offResp, err)
	}
	ms, err := forwarder.NewMapStore(dataDir)
	if err != nil || len(ms.ListRules()) != 2 {
		t.Fatalf("expected 2 offline rules persisted in MapStore, got err=%v count=%d", err, len(ms.ListRules()))
	}
}

package panel

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"raah-daro/internal/setuplink"
	"raah-daro/internal/tunnels"
)

func TestCoordinatorPanelEndpoints(t *testing.T) {
	backend := newFakeInteractiveBackend()
	srv, err := NewServer(Config{
		DataDir:        t.TempDir(),
		ListenAddr:     "127.0.0.1:0",
		Backend:        backend,
		ControlBackend: backend,
		TLSMode:        TLSModeOff,
		EnableControls: true,
		AuthToken:      "test-coord-token",
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	mux := srv.buildMux()

	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer test-coord-token")
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}

	if w := doReq(http.MethodGet, "/api/v1/linktest/coordinator/status", ""); w.Code != http.StatusOK {
		t.Fatalf("status expected 200, got %d: %s", w.Code, w.Body.String())
	}

	wStart := doReq(http.MethodPost, "/api/v1/linktest/coordinator/start", `{"host":"127.0.0.1","bind":"127.0.0.1"}`)
	if wStart.Code != http.StatusOK {
		t.Fatalf("start expected 200, got %d: %s", wStart.Code, wStart.Body.String())
	}
	var env map[string]any
	if err := json.Unmarshal(wStart.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode start response: %v", err)
	}
	if wStop := doReq(http.MethodPost, "/api/v1/linktest/coordinator/stop", `{}`); wStop.Code != http.StatusOK {
		t.Fatalf("stop expected 200, got %d: %s", wStop.Code, wStop.Body.String())
	}
}

func TestResolveCoordinatorPublicHostNeverWildcard(t *testing.T) {
	if got := resolveCoordinatorPublicHost("", "203.0.113.10:55495", "0.0.0.0"); got != "203.0.113.10" {
		t.Fatalf("expected 203.0.113.10 from r.Host, got %q", got)
	}
	if got := resolveCoordinatorPublicHost("198.51.100.20", "127.0.0.1:8080", "0.0.0.0"); got != "198.51.100.20" {
		t.Fatalf("expected explicit host, got %q", got)
	}
	if got := resolveCoordinatorPublicHost("", "127.0.0.1:8080", "0.0.0.0"); got == "0.0.0.0" || got == "" {
		t.Fatalf("resolveCoordinatorPublicHost must never return wildcard/empty, got %q", got)
	}
}

func TestWebPanelRootCleanNoLegacyLinktestOrRaahdaro(t *testing.T) {
	backend := newFakeInteractiveBackend()
	srv, err := NewServer(Config{
		DataDir:        t.TempDir(),
		ListenAddr:     "127.0.0.1:0",
		Backend:        backend,
		ControlBackend: backend,
		TLSMode:        TLSModeOff,
		EnableControls: true,
		AuthToken:      "test-html-token",
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	mux := srv.buildMux()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET / expected 200, got %d", w.Code)
	}
	body := w.Body.String()
	for _, forbidden := range []string{"lt_serve_title", "lt_spoof_title", "local_speed_title", "raahdaro://"} {
		if bytes.Contains([]byte(body), []byte(forbidden)) {
			t.Fatalf("GET / leaked legacy marker %q", forbidden)
		}
	}
	for _, want := range []string{`dir="rtl"`, `id="tunnels-grid"`, `id="coord-rev-table"`, `id="settings-body"`} {
		if !bytes.Contains([]byte(body), []byte(want)) {
			t.Fatalf("GET / missing required v2 UI marker %s", want)
		}
	}
}

func TestExportTunnelLinkAutoResolvesHostAndBootstrapPort(t *testing.T) {
	dir := t.TempDir()
	defer setuplink.StopHostedBootstrap(dir)
	if _, err := setuplink.EnsureIdentity(dir, "primary"); err != nil {
		t.Fatalf("EnsureIdentity: %v", err)
	}
	on := true
	prof := tunnels.Profile{
		Name:      "demo-rev",
		Peer:      setuplink.PendingPeerSentinel,
		Enabled:   &on,
		Direction: "reverse",
		Endpoint:  "0.0.0.0:19443",
		CarryUDP:  true,
		Preset:    "balance",
	}
	if err := tunnels.EditProfile(filepath.Join(dir, "tunnels.yaml"), "empty", "", prof, func(tunnels.Profile) error { return nil }); err != nil {
		t.Fatalf("save tunnels.yaml: %v", err)
	}

	backend := newFakeInteractiveBackend()
	srv, err := NewServer(Config{
		DataDir:        dir,
		ListenAddr:     "127.0.0.1:0",
		Backend:        backend,
		ControlBackend: backend,
		TLSMode:        TLSModeOff,
		EnableControls: true,
		AuthToken:      "test-link-token",
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	mux := srv.buildMux()
	srv.enableControls = false
	for _, path := range []string{"/api/v1/tunnels/link?name=demo-rev", "/api/v1/tunnels/demo-rev/link"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer test-link-token")
		out := httptest.NewRecorder()
		mux.ServeHTTP(out, req)
		if out.Code != http.StatusMethodNotAllowed {
			t.Fatalf("read-only export %s: got %d", path, out.Code)
		}
	}
	srv.enableControls = true

	// Seed matching profile inside exportTunnelLink path via direct offline fallback (no Manage backend).
	// Use a dedicated wrapper? Actually fakeInteractiveBackend doesn't implement Manage, so exportTunnelLink hits ExportBundle!
	req := httptest.NewRequest(http.MethodGet, "http://203.0.113.10:55495/api/v1/tunnels/link?name=demo-rev", nil)
	req.Host = "203.0.113.10:55495"
	req.Header.Set("Authorization", "Bearer test-link-token")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/tunnels/link expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var envResp struct {
		Link string `json:"link"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &envResp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	decoded, err := setuplink.DecodeBundle(envResp.Link)
	if err != nil {
		t.Fatalf("DecodeBundle(%q): %v (body=%s)", envResp.Link, err, w.Body.String())
	}
	if decoded.Host != "203.0.113.10" {
		t.Fatalf("expected auto-resolved host 203.0.113.10, got %q", decoded.Host)
	}
	if decoded.BootstrapPort <= 0 {
		t.Fatalf("expected non-zero BootstrapPort, got %d", decoded.BootstrapPort)
	}
}

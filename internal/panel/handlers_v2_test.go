package panel

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"raah-daro/internal/identity"
	"raah-daro/internal/store"
)

func TestV2APIContractAndLegacyRemoved(t *testing.T) {
	dir := t.TempDir()
	id, err := identity.GenerateIdentity("primary")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveIdentity(dir, id, true); err != nil {
		t.Fatal(err)
	}
	backend := newFakeInteractiveBackend()
	srv, err := NewServer(Config{
		DataDir:        dir,
		ListenAddr:     "127.0.0.1:0",
		Backend:        backend,
		ControlBackend: backend,
		TLSMode:        TLSModeOff,
		EnableControls: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	h := srv.buildMux()

	// 1. Deleted legacy endpoints must return 404.
	for _, path := range []string{"/api/v1/pair/info", "/api/v1/setup-link", "/api/v1/linktest/job", "/api/v1/linktest/spoof-scan"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusNotFound {
			t.Fatalf("legacy endpoint %s returned %d, want 404", path, w.Code)
		}
	}

	// 2. POST /api/v1/tunnels?dry_run=true returns diff without writing.
	body := `{"name":"iran-v2","direction":"reverse","endpoint":"0.0.0.0:19443","preset":"turbo"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tunnels?dry_run=true", strings.NewReader(body))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("POST dry_run status=%d body=%s", w.Code, w.Body.String())
	}
	var dry map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &dry); err != nil || dry["dry_run"] != true {
		t.Fatalf("unexpected dry_run response: %s", w.Body.String())
	}

	// 3. POST /api/v1/tunnels creates tunnel atomically.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/tunnels", strings.NewReader(body))
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("POST tunnels status=%d body=%s", w.Code, w.Body.String())
	}

	// 4. PUT /api/v1/tunnels/iran-v2?dry_run=true previews field diff.
	upd := `{"name":"iran-v2","direction":"reverse","endpoint":"0.0.0.0:19444","preset":"balance"}`
	req = httptest.NewRequest(http.MethodPut, "/api/v1/tunnels/iran-v2?dry_run=true", bytes.NewBufferString(upd))
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "19444") {
		t.Fatalf("PUT dry_run status=%d body=%s", w.Code, w.Body.String())
	}

	// 5. GET /api/v1/tunnels/iran-v2/link returns v2 rd:// link with auto-resolved host & QR.
	req = httptest.NewRequest(http.MethodGet, "http://203.0.113.10:8080/api/v1/tunnels/iran-v2/link", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "rd://") {
		t.Fatalf("GET link status=%d body=%s", w.Code, w.Body.String())
	}

	// 6. GET /api/v1/doctor?mask=true returns masked JSON report.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/doctor?mask=true", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "tunnels_yaml") {
		t.Fatalf("GET doctor?mask=true status=%d body=%s", w.Code, w.Body.String())
	}

	// 7. GET /api/v1/settings succeeds.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/settings", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "panel") {
		t.Fatalf("GET settings status=%d body=%s", w.Code, w.Body.String())
	}

	// 8. DELETE /api/v1/tunnels/iran-v2 removes it cleanly.
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/tunnels/iran-v2", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("DELETE tunnel status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestListTunnelsV2MergesLiveTelemetry(t *testing.T) {
	dir := t.TempDir()
	backend := newFakeInteractiveBackend()
	srv, err := NewServer(Config{
		DataDir:        dir,
		ListenAddr:     "127.0.0.1:0",
		Backend:        backend,
		ControlBackend: backend,
		TLSMode:        TLSModeOff,
		EnableControls: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	h := srv.buildMux()

	body := `{"name":"telem-demo","direction":"reverse","endpoint":"0.0.0.0:19443","preset":"balance","quota_gb":10}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tunnels", strings.NewReader(body))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("POST tunnel status=%d body=%s", w.Code, w.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/tunnels", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET tunnels status=%d body=%s", w.Code, w.Body.String())
	}
	raw := w.Body.String()
	for _, field := range []string{`"state"`, `"rtt"`, `"jitter"`, `"loss"`, `"retransmit_pct"`, `"up"`, `"down"`, `"used_bytes"`, `"quota_gb"`, `"uptime_sec"`, `"protocol"`} {
		if !strings.Contains(raw, field) {
			t.Fatalf("GET /api/v1/tunnels missing live telemetry field %s in: %s", field, raw)
		}
	}
}

func TestV2TestStatusDepthAndCapabilities(t *testing.T) {
	backend := newFakeInteractiveBackend()
	srv, err := NewServer(Config{
		DataDir:        t.TempDir(),
		ListenAddr:     "127.0.0.1:0",
		Backend:        backend,
		ControlBackend: backend,
		TLSMode:        TLSModeOff,
		EnableControls: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	h := srv.buildMux()

	// 1. GET /api/v1/test/status
	req := httptest.NewRequest(http.MethodGet, "/api/v1/test/status", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/test/status status=%d body=%s", w.Code, w.Body.String())
	}

	// 2. POST /api/v1/test/start with depth + direction_scope
	req = httptest.NewRequest(http.MethodPost, "/api/v1/test/start", strings.NewReader(`{"host":"127.0.0.1","bind":"127.0.0.1","depth":"quick","direction_scope":"reverse"}`))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"depth":"quick"`) || !strings.Contains(w.Body.String(), `"direction_scope":"reverse"`) {
		t.Fatalf("POST /api/v1/test/start status=%d body=%s", w.Code, w.Body.String())
	}
	req = httptest.NewRequest(http.MethodPost, "/api/v1/test/stop", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)

	// 3. GET /api/v1/system/capabilities
	req = httptest.NewRequest(http.MethodGet, "/api/v1/system/capabilities", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status"`) {
		t.Fatalf("GET /api/v1/system/capabilities status=%d body=%s", w.Code, w.Body.String())
	}
}

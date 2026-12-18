package panel

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPanelV3SetupLinkQuotaAndFallbackEndpoints(t *testing.T) {
	dataDir := t.TempDir()
	backend := newFakeInteractiveBackend()
	srv, err := NewServer(Config{
		ListenAddr:     "127.0.0.1:0",
		DataDir:        dataDir,
		Backend:        backend,
		ControlBackend: backend,
		EnableControls: true,
		AuthToken:      "test-secret-v3-panel",
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	authHdr := "Bearer test-secret-v3-panel"

	// 1. Configure CDN Fallback backup wss-tls endpoints
	fbBody := `{"enabled":true,"backup_endpoints":["wss://cdn1.example.com/rd-ws","wss://cdn2.example.com/rd-ws"]}`
	reqFB := httptest.NewRequest(http.MethodPost, "/api/v1/policy/fallback", strings.NewReader(fbBody))
	reqFB.Header.Set("Authorization", authHdr)
	reqFB.Header.Set("Content-Type", "application/json")
	wFB := httptest.NewRecorder()
	srv.mux.ServeHTTP(wFB, reqFB)
	if wFB.Code != http.StatusOK {
		t.Fatalf("fallback update expected 200, got %d: %s", wFB.Code, wFB.Body.String())
	}
	var fbResp struct {
		FallbackState   string   `json:"fallback_state"`
		BackupEndpoints []string `json:"backup_endpoints"`
	}
	if err := json.Unmarshal(wFB.Body.Bytes(), &fbResp); err != nil {
		t.Fatalf("unmarshal fallback resp: %v", err)
	}
	if fbResp.FallbackState != "PRIMARY" || len(fbResp.BackupEndpoints) != 2 {
		t.Fatalf("unexpected fallback response: %+v", fbResp)
	}

	// 2. Generate & decode/apply RD-SETUP1 setup link (including messy Telegram formatting)
	genBody := `{"endpoints":["203.0.113.10:19443"],"sni":"cdn1.example.com"}`
	reqGen := httptest.NewRequest(http.MethodPost, "/api/v1/setup-link/generate", strings.NewReader(genBody))
	reqGen.Header.Set("Authorization", authHdr)
	reqGen.Header.Set("Content-Type", "application/json")
	wGen := httptest.NewRecorder()
	srv.mux.ServeHTTP(wGen, reqGen)
	if wGen.Code != http.StatusOK {
		t.Fatalf("setup-link/generate expected 200, got %d: %s", wGen.Code, wGen.Body.String())
	}
	var genResp struct {
		SetupLink string `json:"setup_link"`
	}
	if err := json.Unmarshal(wGen.Body.Bytes(), &genResp); err != nil {
		t.Fatalf("unmarshal setup link: %v", err)
	}
	if !strings.HasPrefix(genResp.SetupLink, "RD-SETUP1|") {
		t.Fatalf("expected RD-SETUP1| prefix, got %q", genResp.SetupLink)
	}

	messy := "\n  `" + genResp.SetupLink[:18] + "\n  " + genResp.SetupLink[18:] + "`  \n"
	applyPayload, _ := json.Marshal(setupLinkApplyRequest{SetupLink: messy, DryRun: true})
	reqApply := httptest.NewRequest(http.MethodPost, "/api/v1/setup-link/apply", bytes.NewReader(applyPayload))
	reqApply.Header.Set("Authorization", authHdr)
	reqApply.Header.Set("Content-Type", "application/json")
	wApply := httptest.NewRecorder()
	srv.mux.ServeHTTP(wApply, reqApply)
	if wApply.Code != http.StatusOK {
		t.Fatalf("setup-link/apply expected 200, got %d: %s", wApply.Code, wApply.Body.String())
	}

	// 3. Configure quota & scheduled restart and read live status snapshot
	qBody := `{"limit_gb":100,"warn_percent":85,"enforce":true,"restart_at_utc":"04:30"}`
	reqQ := httptest.NewRequest(http.MethodPost, "/api/v1/quota/update", strings.NewReader(qBody))
	reqQ.Header.Set("Authorization", authHdr)
	reqQ.Header.Set("Content-Type", "application/json")
	wQ := httptest.NewRecorder()
	srv.mux.ServeHTTP(wQ, reqQ)
	if wQ.Code != http.StatusOK {
		t.Fatalf("quota/update expected 200, got %d: %s", wQ.Code, wQ.Body.String())
	}

	reqQGet := httptest.NewRequest(http.MethodGet, "/api/v1/quota", nil)
	reqQGet.Header.Set("Authorization", authHdr)
	wQGet := httptest.NewRecorder()
	srv.mux.ServeHTTP(wQGet, reqQGet)
	if wQGet.Code != http.StatusOK {
		t.Fatalf("quota GET expected 200, got %d: %s", wQGet.Code, wQGet.Body.String())
	}
	var qResp struct {
		Quota struct {
			LimitBytes    uint64  `json:"limit_bytes"`
			NextRestartAt *string `json:"next_restart_at"`
		} `json:"quota"`
	}
	if err := json.Unmarshal(wQGet.Body.Bytes(), &qResp); err != nil {
		t.Fatalf("unmarshal quota GET: %v", err)
	}
	if qResp.Quota.LimitBytes == 0 || qResp.Quota.NextRestartAt == nil {
		t.Fatalf("expected non-zero limit_bytes and next_restart_at, got %+v", qResp)
	}
}

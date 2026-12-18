package panel

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPanelSpeedtestEndpoints(t *testing.T) {
	backend := &fakeBackend{}
	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Backend:    backend,
		AuthToken:  "test-secret-speedtest",
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	authHeader := "Bearer test-secret-speedtest"

	// 1. Ping test
	reqPing := httptest.NewRequest(http.MethodGet, "/api/v1/speedtest/ping", nil)
	reqPing.Header.Set("Authorization", authHeader)
	wPing := httptest.NewRecorder()
	srv.mux.ServeHTTP(wPing, reqPing)

	if wPing.Code != http.StatusOK {
		t.Fatalf("expected 200 from speedtest/ping, got %d: %s", wPing.Code, wPing.Body.String())
	}
	var pingResp speedtestPingResponse
	if err := json.Unmarshal(wPing.Body.Bytes(), &pingResp); err != nil {
		t.Fatalf("unmarshal ping response: %v", err)
	}
	if pingResp.Timestamp <= 0 {
		t.Errorf("expected positive timestamp, got %d", pingResp.Timestamp)
	}

	// 2. Download test (request 1MB)
	reqDl := httptest.NewRequest(http.MethodGet, "/api/v1/speedtest/download?size=1048576", nil)
	reqDl.Header.Set("Authorization", authHeader)
	wDl := httptest.NewRecorder()
	srv.mux.ServeHTTP(wDl, reqDl)

	if wDl.Code != http.StatusOK {
		t.Fatalf("expected 200 from speedtest/download, got %d", wDl.Code)
	}
	if wDl.Body.Len() != 1048576 {
		t.Fatalf("expected exactly 1048576 bytes, got %d", wDl.Body.Len())
	}

	// 3. Upload test (send 512KB)
	uploadData := bytes.Repeat([]byte{0xAA}, 512*1024)
	reqUl := httptest.NewRequest(http.MethodPost, "/api/v1/speedtest/upload", bytes.NewReader(uploadData))
	reqUl.Header.Set("Authorization", authHeader)
	wUl := httptest.NewRecorder()
	srv.mux.ServeHTTP(wUl, reqUl)

	if wUl.Code != http.StatusOK {
		t.Fatalf("expected 200 from speedtest/upload, got %d: %s", wUl.Code, wUl.Body.String())
	}
	var ulResp map[string]any
	if err := json.Unmarshal(wUl.Body.Bytes(), &ulResp); err != nil {
		t.Fatalf("unmarshal upload response: %v", err)
	}
	if bytesRecv, ok := ulResp["bytes_received"].(float64); !ok || bytesRecv != 512*1024 {
		t.Errorf("expected bytes_received=524288, got %v", ulResp["bytes_received"])
	}
}

func TestPanelBotAndDomainManagement(t *testing.T) {
	dataDir := t.TempDir()
	backend := &fakeBackend{}
	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		DataDir:    dataDir,
		Backend:    backend,
		AuthToken:  "test-secret-bot-domain",
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	authHeader := "Bearer test-secret-bot-domain"

	// 1. Bot status before config
	reqBotGet := httptest.NewRequest(http.MethodGet, "/api/v1/panel/bot", nil)
	reqBotGet.Header.Set("Authorization", authHeader)
	wBotGet := httptest.NewRecorder()
	srv.mux.ServeHTTP(wBotGet, reqBotGet)

	if wBotGet.Code != http.StatusOK {
		t.Fatalf("expected 200 from panel/bot GET, got %d", wBotGet.Code)
	}
	var botStatus map[string]any
	if err := json.Unmarshal(wBotGet.Body.Bytes(), &botStatus); err != nil {
		t.Fatalf("unmarshal bot GET: %v", err)
	}

	// 2. Bot config save via POST
	botCfgBody := map[string]any{
		"enabled":          true,
		"bot_token":        "123456789:ABCdefGHIjklMNOpqrSTUvwxYZ_test",
		"allowed_chat_ids": []int64{99887766},
		"api_base_url":     "https://api.telegram.org",
	}
	rawJSON, _ := json.Marshal(botCfgBody)
	reqBotPost := httptest.NewRequest(http.MethodPost, "/api/v1/panel/bot", bytes.NewReader(rawJSON))
	reqBotPost.Header.Set("Authorization", authHeader)
	reqBotPost.Header.Set("Content-Type", "application/json")
	wBotPost := httptest.NewRecorder()
	srv.mux.ServeHTTP(wBotPost, reqBotPost)

	if wBotPost.Code != http.StatusOK {
		t.Fatalf("expected 200 from panel/bot POST, got %d: %s", wBotPost.Code, wBotPost.Body.String())
	}

	// Verify bot status now has token masked
	reqBotGet2 := httptest.NewRequest(http.MethodGet, "/api/v1/panel/bot", nil)
	reqBotGet2.Header.Set("Authorization", authHeader)
	wBotGet2 := httptest.NewRecorder()
	srv.mux.ServeHTTP(wBotGet2, reqBotGet2)

	var botStatus2 map[string]any
	_ = json.Unmarshal(wBotGet2.Body.Bytes(), &botStatus2)
	if botStatus2["has_token"] != true {
		t.Errorf("expected has_token=true, got %v", botStatus2["has_token"])
	}
	maskedToken, _ := botStatus2["token_masked"].(string)
	if !strings.Contains(maskedToken, "123456789:") || strings.Contains(maskedToken, "ABCdefGHIjkl") {
		t.Errorf("expected token to be masked properly, got %q", maskedToken)
	}

	// 3. Domain endpoints
	reqDomainGet := httptest.NewRequest(http.MethodGet, "/api/v1/panel/domain", nil)
	reqDomainGet.Header.Set("Authorization", authHeader)
	wDomainGet := httptest.NewRecorder()
	srv.mux.ServeHTTP(wDomainGet, reqDomainGet)

	if wDomainGet.Code != http.StatusOK {
		t.Fatalf("expected 200 from panel/domain GET, got %d", wDomainGet.Code)
	}

	// Apply new domain
	domainApplyBody := map[string]any{
		"domain": "tunnel.example.org",
	}
	rawDomJSON, _ := json.Marshal(domainApplyBody)
	reqDomainApply := httptest.NewRequest(http.MethodPost, "/api/v1/panel/domain/apply", bytes.NewReader(rawDomJSON))
	reqDomainApply.Header.Set("Authorization", authHeader)
	reqDomainApply.Header.Set("Content-Type", "application/json")
	wDomainApply := httptest.NewRecorder()
	srv.mux.ServeHTTP(wDomainApply, reqDomainApply)

	if wDomainApply.Code != http.StatusOK {
		t.Fatalf("expected 200 from panel/domain/apply, got %d: %s", wDomainApply.Code, wDomainApply.Body.String())
	}
	var domResp map[string]any
	if err := json.Unmarshal(wDomainApply.Body.Bytes(), &domResp); err != nil {
		t.Fatalf("unmarshal domain apply resp: %v", err)
	}
	if domResp["domain"] != "tunnel.example.org" {
		t.Errorf("expected domain=tunnel.example.org, got %v", domResp["domain"])
	}
}

package panel

import (
	"net/http"
	"net/http/httptest"
	"os"
	"raah-daro/internal/bot"
	"strings"
	"testing"
	"time"
)

func TestAlertPreferencesAndLocalDelivery(t *testing.T) {
	dir := t.TempDir()
	const secret = "123456789:environment-token-only"
	t.Setenv(bot.EnvBotToken, secret)
	tg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/bot"+secret+"/sendMessage" {
			t.Error("wrong endpoint")
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{}}`))
	}))
	defer tg.Close()
	cfg := bot.DefaultConfig()
	cfg.BotToken = "123456789:original-file-token"
	cfg.APIBaseURL = tg.URL
	cfg.AllowedChatIDs = []int64{123, -456}
	file := bot.ConfigPath(dir)
	if err := bot.SaveConfig(file, cfg); err != nil {
		t.Fatal(err)
	}
	s, err := NewServer(Config{ListenAddr: "127.0.0.1:0", DataDir: dir, Backend: &fakeBackend{}, AuthToken: "test-alerts"})
	if err != nil {
		t.Fatal(err)
	}
	call := func(suffix, body string, want int) string {
		t.Helper()
		method := "POST"
		if body == "" {
			method = "GET"
		}
		r := httptest.NewRequest(method, "/api/v1/panel/bot"+suffix, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer test-alerts")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.mux.ServeHTTP(w, r)
		if w.Code != want || strings.Contains(w.Body.String(), secret) || strings.Contains(w.Body.String(), cfg.BotToken) {
			t.Fatalf("unexpected or unsafe response, status %d", w.Code)
		}
		return w.Body.String()
	}
	call("", `{"enabled":true,"muted_events":["route_switch"],"cooldown_seconds":45}`, 200)
	call("", `{"enabled":true}`, 200)
	call("", `{"cooldown_seconds":0}`, 400)
	call("", `{"muted_events":["bad"]}`, 400)
	call("", `{"api_base_url":"https://example.invalid"}`, 400)
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := bot.UnmarshalYAML(data)
	if err != nil || saved.BotToken != cfg.BotToken || saved.AlertCooldown != 45*time.Second || strings.Join(saved.MutedEvents, ",") != "route_switch" || saved.APIBaseURL != tg.URL || strings.Contains(string(data), secret) {
		t.Fatal("unexpected persisted preferences")
	}
	if !strings.Contains(call("", "", 200), "route_switch") {
		t.Fatal("missing preferences")
	}
	if !strings.Contains(call("/test", "{}", 200), `"delivered":2`) {
		t.Fatal("expected two deliveries")
	}
	call("", `{"enabled":true,"muted_events":[]}`, 200)
	if strings.Contains(call("", "", 200), "route_switch") {
		t.Fatal("failed to unmute")
	}
}

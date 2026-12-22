package panel

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUsageFeedBoundary(t *testing.T) {
	s := &Server{}
	s.cfg.DataDir = t.TempDir()
	key := strings.Repeat("ab", 32)
	t.Setenv("RAAH_DARO_USAGE_SHARE_KEY", key)
	t.Setenv("RAAH_DARO_USAGE_SHARE_PROFILE", "alpha")
	for _, v := range []string{"", key, "Bearer " + key + "1"} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/api/v1/usage/feed", nil)
		req.Header.Set("Authorization", v)
		s.serveUsageFeed(w, req)
		if w.Code != 404 || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(w.Code)
		}
	}
	t.Setenv("RAAH_DARO_USAGE_LOCAL_PROFILE", "lab")
	t.Setenv("RAAH_DARO_USAGE_PEER_KEY", key)
	t.Setenv("RAAH_DARO_USAGE_PEER_URL", "https://peer.example/panel/")
	if n, _, _ := s.usageSource(); n != "" {
		t.Fatal("anonymous panel")
	}
	s.hasToken = true
	if n, u, _ := s.usageSource(); n != "lab" || u != "https://peer.example/panel/api/v1/usage/feed" {
		t.Fatal("invalid source")
	}
	for _, u := range []string{"http://peer.example", "https://user@peer.example", "https://peer.example/?q=1", "file:///tmp"} {
		t.Setenv("RAAH_DARO_USAGE_PEER_URL", u)
		if n, _, _ := s.usageSource(); n != "" {
			t.Fatal(u)
		}
	}
	redirected := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/usage/feed" {
			redirected = true
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+key || r.Header.Get("Cookie") != "" {
			t.Error("credential isolation")
		}
		http.Redirect(w, r, "/elsewhere", 302)
	}))
	defer server.Close()
	t.Setenv("RAAH_DARO_USAGE_PEER_URL", server.URL)
	req := httptest.NewRequest("GET", "/api/v1/usage/peer?name=lab", nil)
	req.Header.Set("Cookie", "private=1")
	if _, err := s.peerUsage(req.Context(), req); err == nil || redirected {
		t.Fatal("accepted redirect")
	}
}

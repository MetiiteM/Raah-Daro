package panel

import (
	"context"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"time"

	"raah-daro/internal/tunnels"
)

type usageFeed struct {
	Version  int                   `json:"version"`
	Observed time.Time             `json:"observed_at"`
	Samples  []tunnels.UsageSample `json:"samples"`
}

func usageKey(key string) bool {
	if len(key) != 64 {
		return false
	}
	_, err := hex.DecodeString(key)
	return err == nil
}

// Each side explicitly selects a profile. No peer URL, credential or remote
// profile selection is accepted from an HTTP request.
func (s *Server) usageSource() (string, string, string) {
	s.stateMu.RLock()
	private := s.hasToken || (s.username != "" && s.passwordHash != "") || len(s.passkeys) > 0
	s.stateMu.RUnlock()
	name, key := os.Getenv("RAAH_DARO_USAGE_LOCAL_PROFILE"), os.Getenv("RAAH_DARO_USAGE_PEER_KEY")
	u, err := url.Parse(os.Getenv("RAAH_DARO_USAGE_PEER_URL"))
	if !private || name == "" || !usageKey(key) || err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return "", "", ""
	}
	ip, _ := netip.ParseAddr(u.Hostname())
	if u.Scheme != "https" && !(u.Scheme == "http" && ip.IsLoopback()) {
		return "", "", ""
	}
	return name, strings.TrimRight(u.String(), "/") + "/api/v1/usage/feed", key
}

func (s *Server) serveUsageFeed(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	name, key := os.Getenv("RAAH_DARO_USAGE_SHARE_PROFILE"), os.Getenv("RAAH_DARO_USAGE_SHARE_KEY")
	if r.Method != "GET" || name == "" || !usageKey(key) || s.cfg.DataDir == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+key)) != 1 {
		http.NotFound(w, r)
		return
	}
	history, err := tunnels.ReadUsageHistory(s.cfg.DataDir)
	if err != nil {
		writeJSONError(w, 503, "history unavailable")
		return
	}
	samples := history.Profiles[name]
	if len(samples) == 0 {
		samples = []tunnels.UsageSample{}
	}
	writeJSON(w, 200, usageFeed{1, time.Now().UTC(), samples})
}

var usageClient = &http.Client{
	Timeout:       5 * time.Second,
	Transport:     &http.Transport{MaxResponseHeaderBytes: 16384, IdleConnTimeout: 45 * time.Second},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (s *Server) peerUsage(ctx context.Context, r *http.Request) (any, error) {
	name, endpoint, key := s.usageSource()
	unavailable := errors.New("peer history unavailable")
	if name == "" || name != r.URL.Query().Get("name") {
		return nil, unavailable
	}
	req, err := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
	if err != nil {
		return nil, unavailable
	}
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := usageClient.Do(req)
	if err != nil {
		return nil, unavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, unavailable
	}
	const limit = 1 << 20
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	var feed usageFeed
	if err != nil || len(b) > limit || json.Unmarshal(b, &feed) != nil || feed.Version != 1 || feed.Observed.IsZero() || feed.Samples == nil || len(feed.Samples) > 1800 {
		return nil, unavailable
	}
	return feed, nil
}

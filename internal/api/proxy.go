package api

import (
	"context"
	"encoding/json"
	"net/http"
	"raah-daro/internal/localproxy"
)

func (s *Server) handleProxy(w http.ResponseWriter, r *http.Request) {
	var c localproxy.Config
	if r.Method != "POST" || json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&c) != nil {
		writeJSONError(w, 400, "invalid proxy request")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		writeJSONError(w, 503, "daemon stopping")
		return
	}
	out, err := s.proxy.Do(c)
	if err != nil {
		writeJSONError(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, out)
}
func (c *Client) Proxy(ctx context.Context, q localproxy.Config) (localproxy.Status, error) {
	var out localproxy.Status
	e := c.doJSON(ctx, "POST", "/v1/proxy", q, &out)
	return out, e
}

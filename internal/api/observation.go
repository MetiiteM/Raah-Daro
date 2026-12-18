package api

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"raah-daro/internal/control"
	"strings"
	"time"
)

type observation struct {
	Host string
	Test *control.Test
}

// PublishTest forwards measured fields only. No token, error text or credentials.
func (c *Client) PublishTest(host string, t *control.Test) {
	if !t.Valid() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_ = c.doJSON(ctx, http.MethodPost, "/v1/test-observation", observation{host, t}, nil)
}
func (s *Server) testObservation(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		w.WriteHeader(405)
		return
	}
	var o observation
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&o) != nil || !o.Test.Valid() || o.Host == "" {
		w.WriteHeader(400)
		return
	}
	id := ""
	for _, p := range s.cfg.PeerStore.ListPeers() {
		h := p.LastAddress
		if host, _, err := net.SplitHostPort(h); err == nil {
			h = host
		}
		if p.Status != "revoked" && strings.EqualFold(strings.Trim(o.Host, "[]"), strings.Trim(h, "[]")) {
			if id != "" {
				w.WriteHeader(409)
				return
			}
			id = p.NodeID
		}
	}
	if id == "" {
		w.WriteHeader(404)
		return
	}
	s.cfg.Profiles.Record(id, o.Test)
	w.WriteHeader(204)
}

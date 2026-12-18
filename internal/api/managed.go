package api

import (
	"context"
	"encoding/json"
	"net/http"
	"raah-daro/internal/managed"
)

func (s *Server) handleManaged(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" || s.cfg.Managed == nil {
		writeJSONError(w, 405, "management unavailable")
		return
	}
	var req managed.Request
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSONError(w, 400, "bad management request")
		return
	}
	out, e := s.cfg.Managed.Do(r.Context(), req)
	if e != nil {
		writeJSONError(w, 400, e.Error())
		return
	}
	writeJSON(w, 200, out)
}
func (c *Client) Manage(ctx context.Context, r managed.Request) (managed.Response, error) {
	var out managed.Response
	err := c.doJSON(ctx, http.MethodPost, "/v1/managed", r, &out)
	return out, err
}

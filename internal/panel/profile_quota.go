package panel

import (
	"context"
	"errors"
	"net/http"
	"raah-daro/internal/managed"
)

func (s *Server) profileQuotas(ctx context.Context, r *http.Request) (any, error) {
	st, e := s.cfg.Backend.GetStatus(ctx)
	if e != nil {
		return nil, e
	}
	if st == nil {
		return nil, errors.New("status unavailable")
	}
	name := r.URL.Query().Get("name")
	if name == "" {
		return st.Profiles, nil
	}
	for _, v := range st.Profiles {
		if v.Name == name {
			return v, nil
		}
	}
	return nil, errors.New("unknown tunnel")
}
func (s *Server) setProfileQuota(ctx context.Context, w http.ResponseWriter, r *http.Request) (any, int, error) {
	var q struct {
		Name string   `json:"name"`
		GB   *float64 `json:"quota_gb"`
	}
	if err := decodeControlJSON(w, r, &q); err != nil || q.Name == "" || q.GB == nil || *q.GB < 0 || *q.GB > 1e10 {
		return nil, 400, errors.New("name and valid quota_gb required")
	}
	b, ok := s.cfg.Backend.(interface {
		Manage(context.Context, managed.Request) (managed.Response, error)
	})
	if !ok {
		return nil, 503, errors.New("management unavailable")
	}
	v, e := b.Manage(ctx, managed.Request{Action: "list"})
	if e != nil {
		return nil, 503, e
	}
	for _, p := range v.Profiles {
		if p.Name == q.Name {
			p.QuotaGB = *q.GB
			out, e := b.Manage(ctx, managed.Request{Action: "save", Revision: v.Revision, Original: p.Name, Profile: p})
			if e != nil {
				return nil, 409, e
			}
			return out, 200, nil
		}
	}
	return nil, 404, errors.New("unknown profile")
}

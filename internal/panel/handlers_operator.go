package panel

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"raah-daro/internal/api"
	"raah-daro/internal/localproxy"
	"raah-daro/internal/managed"
	"raah-daro/internal/setuplink"
)

func (s *Server) proxyStatus(ctx context.Context, _ *http.Request) (any, error) {
	b, ok := s.cfg.Backend.(interface {
		Proxy(context.Context, localproxy.Config) (localproxy.Status, error)
	})
	if !ok {
		return nil, errors.New("proxy control unavailable")
	}
	return b.Proxy(ctx, localproxy.Config{Action: "status"})
}

func (s *Server) proxyAction(ctx context.Context, w http.ResponseWriter, r *http.Request) (any, int, error) {
	var c struct {
		Action string `json:"action"`
		Kind   string `json:"kind,omitempty"`
		Bind   string `json:"bind,omitempty"`
		User   string `json:"user,omitempty"`
		Pass   string `json:"pass,omitempty"`
	}
	if err := decodeControlJSON(w, r, &c); err != nil {
		return nil, http.StatusBadRequest, errors.New("invalid proxy request JSON")
	}
	c.Action = strings.ToLower(strings.TrimSpace(c.Action))
	if c.Action != "enable" && c.Action != "disable" && c.Action != "status" {
		return nil, http.StatusBadRequest, errors.New("action must be enable, disable, or status")
	}
	b, ok := s.cfg.Backend.(interface {
		Proxy(context.Context, localproxy.Config) (localproxy.Status, error)
	})
	if !ok {
		return nil, http.StatusServiceUnavailable, errors.New("proxy control unavailable")
	}
	st, err := b.Proxy(ctx, localproxy.Config{
		Action: c.Action,
		Kind:   strings.ToLower(strings.TrimSpace(c.Kind)),
		Bind:   strings.TrimSpace(c.Bind),
		User:   c.User,
		Pass:   c.Pass,
	})
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	return st, http.StatusOK, nil
}

func (s *Server) exportTunnelLink(ctx context.Context, r *http.Request) (any, error) {
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if name == "" {
		return nil, errors.New("name query parameter is required")
	}
	b, ok := s.cfg.Backend.(interface {
		Manage(context.Context, managed.Request) (managed.Response, error)
	})
	if !ok {
		if s.cfg.DataDir == "" {
			return nil, errors.New("management unavailable")
		}
		link, err := setuplink.Run(ctx, s.cfg.DataDir, api.SocketPath(s.cfg.DataDir), "export", name)
		if err != nil {
			return nil, err
		}
		return map[string]string{"name": name, "link": link}, nil
	}
	v, err := b.Manage(ctx, managed.Request{Action: "list"})
	if err != nil {
		return nil, err
	}
	for _, p := range v.Profiles {
		if p.Name == name {
			link, err := setuplink.Encode(p)
			if err != nil {
				return nil, err
			}
			return map[string]string{"name": name, "link": link}, nil
		}
	}
	return nil, errors.New("unknown tunnel")
}

func (s *Server) applyTunnelLink(ctx context.Context, w http.ResponseWriter, r *http.Request) (any, int, error) {
	var req struct {
		Link string `json:"link"`
	}
	if err := decodeControlJSON(w, r, &req); err != nil {
		return nil, http.StatusBadRequest, errors.New("invalid JSON payload")
	}
	raw := strings.TrimSpace(req.Link)
	if raw == "" {
		return nil, http.StatusBadRequest, errors.New("link is required")
	}
	p, err := setuplink.Decode(raw)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	b, ok := s.cfg.Backend.(interface {
		Manage(context.Context, managed.Request) (managed.Response, error)
	})
	if !ok {
		return nil, http.StatusServiceUnavailable, errors.New("management unavailable")
	}
	v, err := b.Manage(ctx, managed.Request{Action: "list"})
	if err != nil {
		return nil, http.StatusServiceUnavailable, err
	}
	for _, existing := range v.Profiles {
		if existing.Name == p.Name {
			return nil, http.StatusConflict, errors.New("tunnel already exists")
		}
	}
	out, err := b.Manage(ctx, managed.Request{Action: "save", Revision: v.Revision, Profile: p})
	if err != nil {
		return nil, http.StatusConflict, err
	}
	return out, http.StatusOK, nil
}

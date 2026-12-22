package panel

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"

	"raah-daro/internal/rollout"
)

func (s *Server) rolloutRoot() string {
	d := s.cfg.DataDir
	if d == "/var/lib/raah-daro/blue" || d == "/var/lib/raah-daro/green" {
		return filepath.Dir(d)
	}
	return d
}

func (s *Server) rolloutView(ctx context.Context, r *http.Request) (any, error) {
	if ok, method, _ := s.authenticateRequest(r); !ok || method != "session" {
		return nil, errors.New("browser session required")
	}
	res := map[string]any{"version": s.cfg.ClientVersion, "installed": false}
	if s.rolloutRoot() != "/var/lib/raah-daro" {
		return res, nil
	}
	_, e := os.Stat(rollout.SetupPath)
	res["installed"] = e == nil
	if st, e := rollout.Status(ctx, ""); e == nil {
		res["supervisor"] = st
		res["operation"] = rollout.CurrentOperation("")
	}
	return res, nil
}

func (s *Server) rolloutCommand(ctx context.Context, w http.ResponseWriter, r *http.Request) (any, int, error) {
	if ok, method, _ := s.authenticateRequest(r); !ok || method != "session" || r.Header.Get("X-RD-Rollout") != "1" || s.cfg.DataDir == "" {
		return nil, 403, errors.New("browser session required")
	}
	var req struct {
		Action string         `json:"action"`
		Config rollout.Config `json:"config"`
		ID     string         `json:"id"`
	}
	if err := decodeControlJSON(w, r, &req); err != nil {
		return nil, 400, errors.New("invalid deployment request")
	}
	dir := s.rolloutRoot()
	switch req.Action {
	case "plan", "save":
		p, e := rollout.PlanSetup(dir, req.Config)
		if e != nil {
			return nil, 400, errors.New("cannot validate setup")
		}
		if req.Action == "save" {
			if dir != "/var/lib/raah-daro" || !p.Ready {
				return nil, 403, errors.New("system installation and valid profiles required")
			}
			if e = rollout.SaveSetup(dir, rollout.SetupPath, req.Config); e != nil {
				return nil, 409, errors.New("cannot create settings; use terminal setup")
			}
		}
		return p, 200, nil
	case "approve", "cancel":
		if dir != "/var/lib/raah-daro" {
			return nil, 403, errors.New("system installation required")
		}
		if e := rollout.Decide(ctx, "", req.ID, req.Action == "approve"); e != nil {
			return nil, 409, rollout.ErrExpired
		}
		return map[string]bool{"accepted": true}, 200, nil
	}
	return nil, 400, errors.New("unknown operation")
}

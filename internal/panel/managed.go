package panel

import (
	"context"
	"errors"
	"net/http"
	"raah-daro/internal/managed"
)

func (s *Server) handleManaged(ctx context.Context, w http.ResponseWriter, r *http.Request) (any, int, error) {
	backend, ok := s.cfg.Backend.(interface {
		Manage(context.Context, managed.Request) (managed.Response, error)
	})
	if !ok {
		return nil, 503, errors.New("management requires an updated daemon")
	}
	var q managed.Request
	if e := decodeControlJSON(w, r, &q); e != nil {
		return nil, 400, e
	}
	if q.Token != "" || q.Result != nil {
		return nil, 400, errors.New("invalid panel fields")
	}
	out, err := backend.Manage(ctx, q)
	if err != nil {
		return nil, 400, err
	}
	return out, 200, nil
}

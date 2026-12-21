package panel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"raah-daro/internal/linktest"
)

type coordState struct {
	ops        sync.Mutex
	generation uint64
	mu         sync.RWMutex
	coord      *linktest.Coordinator
	joinCancel context.CancelFunc
	last       *linktest.CoordSnapshot
	subs       map[chan linktest.CoordSnapshot]struct{}
}

func (c *coordState) setSnapshot(generation uint64, s linktest.CoordSnapshot) {
	c.mu.Lock()
	if generation != c.generation {
		c.mu.Unlock()
		return
	}
	cp := s
	c.last = &cp
	for ch := range c.subs {
		select {
		case ch <- cp:
		default:
		}
	}
	c.mu.Unlock()
}

func (c *coordState) subscribe() (<-chan linktest.CoordSnapshot, func()) {
	ch := make(chan linktest.CoordSnapshot, 16)
	c.mu.Lock()
	if c.subs == nil {
		c.subs = make(map[chan linktest.CoordSnapshot]struct{})
	}
	c.subs[ch] = struct{}{}
	if c.last != nil {
		ch <- *c.last
	}
	c.mu.Unlock()
	return ch, func() {
		c.mu.Lock()
		delete(c.subs, ch)
		close(ch)
		c.mu.Unlock()
	}
}

func (s *Server) coordinatorStatus(_ context.Context, _ *http.Request) (any, error) {
	s.coord.mu.RLock()
	defer s.coord.mu.RUnlock()
	if s.coord.coord != nil {
		snap := s.coord.coord.Snapshot()
		return snap, nil
	}
	if s.coord.last != nil {
		return *s.coord.last, nil
	}
	return map[string]any{"phase": "idle", "done": false}, nil
}

func (s *Server) coordinatorStart(_ context.Context, w http.ResponseWriter, r *http.Request) (any, int, error) {
	var req struct {
		Host           string `json:"host,omitempty"`
		Bind           string `json:"bind,omitempty"`
		Port           int    `json:"port,omitempty"`
		Depth          string `json:"depth,omitempty"`
		DirectionScope string `json:"direction_scope,omitempty"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeControlJSON(w, r, &req); err != nil {
			return nil, http.StatusBadRequest, errors.New("invalid coordinator start JSON")
		}
	}
	s.coord.ops.Lock()
	defer s.coord.ops.Unlock()
	s.coord.mu.Lock()
	s.coord.generation++
	generation := s.coord.generation
	s.coord.last = nil
	if s.coord.coord != nil {
		s.coord.coord.Stop()
		s.coord.coord = nil
	}
	if s.coord.joinCancel != nil {
		s.coord.joinCancel()
		s.coord.joinCancel = nil
	}
	s.coord.mu.Unlock()

	bind := strings.TrimSpace(req.Bind)
	if bind == "" {
		bind = "0.0.0.0"
	}
	pubHost := resolveCoordinatorPublicHost(req.Host, r.Host, bind)
	coord, err := linktest.StartCoordinator(context.Background(), linktest.CoordinatorConfig{
		BindAddr:       bind,
		PublicHost:     pubHost,
		Port:           req.Port,
		Depth:          req.Depth,
		DirectionScope: req.DirectionScope,
	})
	if err != nil {
		return nil, http.StatusBadRequest, err
	}

	s.coord.mu.Lock()
	s.coord.coord = coord
	snap := coord.Snapshot()
	s.coord.last = &snap
	s.coord.mu.Unlock()

	go func() {
		ch, unsub := coord.Subscribe()
		defer unsub()
		for ev := range ch {
			s.coord.setSnapshot(generation, ev)
			if ev.Done {
				return
			}
		}
	}()

	return snap, http.StatusOK, nil
}

func (s *Server) coordinatorStop(_ context.Context, _ http.ResponseWriter, _ *http.Request) (any, int, error) {
	s.coord.ops.Lock()
	defer s.coord.ops.Unlock()
	s.coord.mu.Lock()
	s.coord.generation++
	generation := s.coord.generation
	coord := s.coord.coord
	s.coord.coord = nil
	cancel := s.coord.joinCancel
	s.coord.joinCancel = nil
	s.coord.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if coord != nil {
		coord.Stop()
	}
	if coord != nil || cancel != nil {
		s.coord.setSnapshot(generation, linktest.CoordSnapshot{Phase: "cancelled", Done: true, UpdatedAt: time.Now().UTC()})
	}
	return map[string]any{"stopped": true}, http.StatusOK, nil
}

// resolveCoordinatorPublicHost never emits 0.0.0.0 in RD-TEST1 join codes; it prefers
// explicit request host, then non-loopback r.Host, then the host's first non-loopback IPv4 interface.
func resolveCoordinatorPublicHost(reqHost, httpHost, bind string) string {
	isWildcard := func(h string) bool {
		h = strings.Trim(strings.TrimSpace(h), "[]")
		return h == "" || h == "0.0.0.0" || h == "::"
	}
	if h := strings.TrimSpace(reqHost); !isWildcard(h) {
		return h
	}
	if h := strings.TrimSpace(httpHost); h != "" {
		if splitH, _, err := net.SplitHostPort(h); err == nil {
			h = splitH
		}
		if !isWildcard(h) && h != "127.0.0.1" && h != "::1" && !strings.EqualFold(h, "localhost") {
			return strings.Trim(h, "[]")
		}
	}
	if !isWildcard(bind) {
		return strings.Trim(bind, "[]")
	}
	if ifaces, err := net.Interfaces(); err == nil {
		for _, iface := range ifaces {
			if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
				continue
			}
			addrs, aerr := iface.Addrs()
			if aerr != nil {
				continue
			}
			for _, a := range addrs {
				if ipNet, ok := a.(*net.IPNet); ok {
					if v4 := ipNet.IP.To4(); v4 != nil && !v4.IsLoopback() && !v4.IsLinkLocalUnicast() {
						return v4.String()
					}
				}
			}
		}
	}
	return "127.0.0.1"
}

func (s *Server) coordinatorJoin(_ context.Context, w http.ResponseWriter, r *http.Request) (any, int, error) {
	var req struct {
		Code string `json:"code"`
		Bind string `json:"bind,omitempty"`
	}
	if err := decodeControlJSON(w, r, &req); err != nil {
		return nil, http.StatusBadRequest, errors.New("invalid coordinator join JSON")
	}
	code := strings.TrimSpace(req.Code)
	if _, _, _, err := linktest.ParseCoordinatorCode(code); err != nil {
		return nil, http.StatusBadRequest, err
	}

	s.coord.ops.Lock()
	defer s.coord.ops.Unlock()
	s.coord.mu.Lock()
	s.coord.generation++
	generation := s.coord.generation
	s.coord.last = nil
	if s.coord.coord != nil {
		s.coord.coord.Stop()
		s.coord.coord = nil
	}
	if s.coord.joinCancel != nil {
		s.coord.joinCancel()
	}
	jCtx, cancel := context.WithCancel(context.Background())
	s.coord.joinCancel = cancel
	s.coord.mu.Unlock()

	bind := strings.TrimSpace(req.Bind)
	if bind == "" {
		bind = "0.0.0.0"
	}

	go func() {
		_, err := linktest.JoinCoordinator(jCtx, code, bind, func(ev linktest.CoordSnapshot) {
			s.coord.setSnapshot(generation, ev)
		})
		if err != nil {
			s.coord.setSnapshot(generation, linktest.CoordSnapshot{
				Code:      code,
				Phase:     "error",
				Done:      true,
				Error:     err.Error(),
				UpdatedAt: time.Now().UTC(),
			})
		}
	}()

	return map[string]any{"joined": true, "code": code}, http.StatusOK, nil
}

// handleCoordinatorStream streams live dual-synced coordinator snapshots via SSE.
func (s *Server) handleCoordinatorStream(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	authenticated, method, _ := s.authenticateRequest(r)
	if !authenticated {
		writeJSONError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	id := cookieID(r)
	active := func() bool {
		return method != "session" || s.sessions.touch(id)
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	ch, unsub := s.coord.subscribe()
	defer unsub()

	keepalive := time.NewTicker(15 * time.Second)
	defer keepalive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case snap, open := <-ch:
			if !open || !active() {
				return
			}
			b, err := json.Marshal(snap)
			if err != nil {
				continue
			}
			fmt.Fprintf(w, "data: %s\n\n", b)
			flusher.Flush()
		case <-keepalive.C:
			if !active() {
				return
			}
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

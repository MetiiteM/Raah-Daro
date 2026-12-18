package managed

import (
	"context"
	"errors"
	"net"
	"raah-daro/internal/control"
	"raah-daro/internal/linktest"
	"raah-daro/internal/tunnels"
	"time"
)

type Job struct {
	Node    string           `json:"node"`
	Phase   string           `json:"phase"`
	Percent int              `json:"percent"`
	Done    bool             `json:"done"`
	Error   string           `json:"error,omitempty"`
	Best    string           `json:"best,omitempty"`
	Rows    []tunnels.Sample `json:"rows,omitempty"`
}
type receiver struct {
	node, token string
	server      *linktest.Server
}

func (s *Service) job() Response {
	s.jobs.Lock()
	defer s.jobs.Unlock()
	return Response{ID: s.id.NodeID, Job: s.current}
}
func (s *Service) update(j Job) {
	s.jobs.Lock()
	s.current = &j
	s.jobs.Unlock()
}
func (s *Service) eligible(node string) bool {
	g := s.config.Nodes[node]
	valid := func(p int) bool { return p >= 1024 && p <= 65525 && (!s.config.TestDNS || p <= 65524) }
	return g.Test && valid(g.TestPort) && valid(s.config.TestPort) && s.config.Listen != ""
}
func (s *Service) start(node string) (Response, error) {
	if !s.eligible(node) {
		return Response{}, errors.New("two-way test requires enrolled test ports and permission")
	}
	if _, e := s.paired(node); e != nil {
		return Response{}, e
	}
	s.jobs.Lock()
	if s.busy || s.receiver != nil {
		s.jobs.Unlock()
		return Response{}, errors.New("test in progress")
	}
	s.busy = true
	j := Job{Node: node, Phase: "direct"}
	s.current = &j
	s.jobs.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(s.ctx, 110*time.Second)
		defer cancel()
		err := s.run(ctx, node)
		s.jobs.Lock()
		done := *s.current
		done.Done = true
		done.Phase = "complete"
		done.Percent = 100
		if err != nil {
			done.Phase = "failed"
			done.Error = err.Error()
		}
		s.current = &done
		s.busy = false
		s.jobs.Unlock()
		s.logf("two-way test peer=%q success=%t", node, err == nil)
	}()
	return Response{ID: s.id.NodeID, Job: &j}, nil
}
func (s *Service) listenTest(token string) (*linktest.Server, error) {
	host, _, _ := net.SplitHostPort(s.config.Listen)
	return linktest.StartServer(linktest.ServerConfig{Managed: true, EnableDNS: s.config.TestDNS, EnableAsymmetric: s.config.TestAsymmetric, BindAddr: host, BasePort: s.config.TestPort, Token: token})
}
func (s *Service) probe(ctx context.Context, node, token string, local bool) (*control.Test, error) {
	g := s.config.Nodes[node]
	host, _, _ := net.SplitHostPort(g.Address)
	cfg := linktest.RunConfig{Mode: linktest.ModeQuick, TargetHost: host, BasePort: g.TestPort, Token: token, Protocols: []string{"tcp-tls", "wss-tls", "h2-tls", "split-http", "quic", "udp-obfs", "wg-udp"}}
	if s.config.TestDNS {
		cfg.Protocols = append(cfg.Protocols, "dnstt")
	}
	if s.config.TestAsymmetric {
		cfg.Protocols = append(cfg.Protocols, "asymmetric-quic")
	}
	var result *control.Test
	cfg.Publish = func(_ string, t *control.Test) {
		s.mon.Record(node, t)
		if local {
			s.update(Job{Node: node, Phase: "direct", Percent: t.Progress / 2})
		}
		result = t
	}
	_, e := linktest.RunWithProgress(ctx, cfg, nil)
	if e != nil {
		return nil, e
	}
	if !result.Valid() || !result.Done {
		return nil, errors.New("incomplete test")
	}
	s.mon.Measurements(node, result, nil, time.Now().UTC())
	return result, nil
}
func (s *Service) run(ctx context.Context, node string) error {
	token := linktest.GenerateToken()
	if _, e := s.call(ctx, node, Request{Action: "receive", Token: token}); e != nil {
		return e
	}
	direct, e := s.probe(ctx, node, token, true)
	_, stop := s.call(ctx, node, Request{Action: "finish", Token: token, Result: direct})
	if e != nil {
		return e
	}
	if stop != nil {
		return stop
	}
	token = linktest.GenerateToken()
	srv, e := s.listenTest(token)
	if e != nil {
		return e
	}
	defer srv.Close()
	s.update(Job{Node: node, Phase: "reverse", Percent: 50})
	reply, e := s.call(ctx, node, Request{Action: "probe", Token: token})
	if e != nil {
		return e
	}
	if !reply.Result.Valid() || !reply.Result.Done {
		return errors.New("invalid reverse report")
	}
	now := time.Now().UTC()
	s.mon.Measurements(node, direct, reply.Result, now)
	// Rank only this sweep. Older observations remain in the history view.
	var sweep tunnels.Monitor
	rows, best := sweep.Measurements(node, direct, reply.Result, now)
	s.update(Job{Node: node, Phase: "reverse", Percent: 99, Rows: rows, Best: best})
	return nil
}
func (s *Service) stopReceiver(node, token string) bool {
	s.jobs.Lock()
	defer s.jobs.Unlock()
	if s.receiver == nil || s.receiver.node != node || s.receiver.token != token {
		return false
	}
	_ = s.receiver.server.Close()
	s.receiver = nil
	return true
}
func (s *Service) testRPC(ctx context.Context, node string, r Request) (Response, error) {
	out := Response{ID: s.id.NodeID}
	if !s.eligible(node) || len(r.Token) < 16 || len(r.Token) > 128 {
		return out, errors.New("test not authorized")
	}
	for _, c := range r.Token {
		if c < 33 || c > 126 {
			return out, errors.New("invalid token")
		}
	}
	if r.Action == "finish" {
		if !s.stopReceiver(node, r.Token) {
			return out, errors.New("no such receiver")
		}
		if r.Result.Valid() && r.Result.Done {
			s.mon.Measurements(node, nil, r.Result, time.Now().UTC())
		}
		return out, nil
	}
	s.jobs.Lock()
	if s.busy || s.receiver != nil {
		s.jobs.Unlock()
		return out, errors.New("test already in progress")
	}
	if r.Action == "receive" {
		defer s.jobs.Unlock()
		srv, e := s.listenTest(r.Token)
		if e != nil {
			return out, e
		}
		s.receiver = &receiver{node, r.Token, srv}
		go func() {
			select {
			case <-s.ctx.Done():
			case <-time.After(60 * time.Second):
			}
			s.stopReceiver(node, r.Token)
		}()
		return out, nil
	}
	s.busy = true
	s.jobs.Unlock()
	defer func() { s.jobs.Lock(); s.busy = false; s.jobs.Unlock() }()
	var err error
	out.Result, err = s.probe(ctx, node, r.Token, false)
	return out, err
}

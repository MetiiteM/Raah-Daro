package managed

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"raah-daro/internal/identity"
	"raah-daro/internal/session"
	"time"
)

const alpn = "http/1.1"

func (s *Service) Listen() error {
	if s.config.Listen == "" {
		return nil
	}
	cfg, e := session.ServerTLSConfigWithALPN(s.id, s.peers, []string{alpn})
	if e != nil {
		return e
	}
	cfg.SessionTicketsDisabled = true
	l, e := net.Listen("tcp", s.config.Listen)
	if e != nil {
		return e
	}
	srv := &http.Server{Handler: http.HandlerFunc(s.handle), ReadHeaderTimeout: 4 * time.Second, ReadTimeout: 8 * time.Second, WriteTimeout: 90 * time.Second, MaxHeaderBytes: 8192}
	srv.SetKeepAlivesEnabled(false)
	go func() { <-s.ctx.Done(); _ = srv.Close() }()
	go func() {
		if err := srv.Serve(tls.NewListener(l, cfg)); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.logf("management: %v", err)
		}
	}()
	return nil
}
func (s *Service) handle(w http.ResponseWriter, r *http.Request) {
	deny := func() { http.Error(w, "management access denied", 403) }
	if r.Method != "POST" || r.URL.Path != "/profiles" || r.TLS == nil || r.TLS.NegotiatedProtocol != alpn || len(r.TLS.PeerCertificates) == 0 {
		deny()
		return
	}
	key, ok := r.TLS.PeerCertificates[0].PublicKey.(ed25519.PublicKey)
	if !ok || s.peers.Reload() != nil {
		deny()
		return
	}
	fp, _, _, e := identity.CalculateFingerprint(key)
	p, ok := s.peers.FindByFingerprint(fp)
	if e != nil || !ok || p.Status == "revoked" {
		deny()
		return
	}
	actor := p.NodeID
	grant, ok := s.config.Nodes[actor]
	if !ok {
		deny()
		return
	}
	var req Request
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF || req.Node != "" {
		deny()
		return
	}
	var out Response
	switch req.Action {
	case "list", "save":
		out, e = s.local(actor, req)
	case "receive", "probe", "finish":
		if !grant.Test {
			deny()
			return
		}
		out, e = s.testRPC(r.Context(), actor, req)
	default:
		deny()
		return
	}
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}
func (s *Service) call(ctx context.Context, node string, r Request) (out Response, err error) {
	g, ok := s.config.Nodes[node]
	if !ok {
		return out, errors.New("unknown managed node")
	}
	p, e := s.paired(node)
	if e != nil {
		return out, e
	}
	cfg, e := session.ClientTLSConfigWithALPN(s.id, s.peers.TLSView(node), p.Fingerprint, []string{alpn})
	if e != nil {
		return out, e
	}
	cfg.VerifyConnection = func(st tls.ConnectionState) error {
		if st.NegotiatedProtocol != alpn {
			return errors.New("management protocol unavailable")
		}
		return nil
	}
	tr := &http.Transport{TLSClientConfig: cfg, DisableKeepAlives: true, TLSHandshakeTimeout: 4 * time.Second}
	defer tr.CloseIdleConnections()
	raw, e := json.Marshal(r)
	if e != nil {
		return out, e
	}
	req, e := http.NewRequestWithContext(ctx, "POST", "https://"+g.Address+"/profiles", bytes.NewReader(raw))
	if e != nil {
		return out, e
	}
	req.Header.Set("Content-Type", "application/json")
	res, e := tr.RoundTrip(req)
	if e != nil {
		return out, e
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 500))
		return out, fmt.Errorf("node: %s", msg)
	}
	if e = json.NewDecoder(io.LimitReader(res.Body, 3<<20)).Decode(&out); e != nil {
		return out, e
	}
	if out.ID != node {
		return Response{}, errors.New("unexpected node ID")
	}
	return out, nil
}

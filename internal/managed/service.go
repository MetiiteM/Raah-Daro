// Package managed implements owner-enrolled, pinned control connections.
package managed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"raah-daro/internal/control"
	"raah-daro/internal/identity"
	"raah-daro/internal/peer"
	"raah-daro/internal/tunnels"
	"slices"
	"sync"
	"time"
)

type Grant struct {
	Address   string   `json:"address"`
	Read      bool     `json:"read"`
	Write     bool     `json:"write"`
	Test      bool     `json:"test"`
	Endpoints []string `json:"endpoints"`
	Listens   []string `json:"listens"`
	Targets   []string `json:"targets"`
	TestPort  int      `json:"test_port"`
}
type Config struct {
	TestDNS        bool             `json:"test_dnstt,omitempty"`
	TestAsymmetric bool             `json:"test_asymmetric_quic,omitempty"`
	Listen         string           `json:"listen"`
	TestPort       int              `json:"test_port"`
	Nodes          map[string]Grant `json:"nodes"`
}
type Request struct {
	Result   *control.Test   `json:"result,omitempty"`
	Node     string          `json:"node"`
	Action   string          `json:"action"`
	Revision string          `json:"revision,omitempty"`
	Original string          `json:"original,omitempty"`
	Profile  tunnels.Profile `json:"profile,omitempty"`
	Token    string          `json:"token,omitempty"`
}
type Response struct {
	Result        *control.Test     `json:"result,omitempty"`
	ID            string            `json:"id"`
	Nodes         []string          `json:"nodes,omitempty"`
	Peers         []string          `json:"peers,omitempty"`
	Profiles      []tunnels.Profile `json:"profiles,omitempty"`
	Status        []tunnels.Status  `json:"status,omitempty"`
	Revision      string            `json:"revision,omitempty"`
	Writable      bool              `json:"writable"`
	CanTest       bool              `json:"can_test"`
	BootstrapPort int               `json:"bootstrap_port,omitempty"`
	Job           *Job              `json:"job,omitempty"`
}
type Service struct {
	EnsureBootstrapFunc func() (int, error)
	ctx                 context.Context
	id                  *identity.Identity
	peers               *peer.Store
	mon                 *tunnels.Monitor
	config              Config
	file                string
	logf                func(string, ...any)
	edits               sync.Mutex
	jobs                sync.Mutex
	current             *Job
	busy                bool
	receiver            *receiver
}

func New(ctx context.Context, dir, file string, id *identity.Identity, ps *peer.Store, m *tunnels.Monitor, logf func(string, ...any)) (*Service, error) {
	s := &Service{ctx: ctx, id: id, peers: ps, mon: m, file: file, logf: logf}
	path := filepath.Join(dir, "managed-nodes.json")
	data, e := os.ReadFile(path)
	if errors.Is(e, os.ErrNotExist) {
		return s, nil
	}
	if e != nil {
		return s, e
	}
	var cfg Config
	if e = json.Unmarshal(data, &cfg); e != nil {
		return s, e
	}
	if cfg.Listen != "" && !validAddress(cfg.Listen) {
		return s, errors.New("management listener requires a specific IP and port")
	}
	for key, v := range cfg.Nodes {
		if key == "" || key == id.NodeID || !validAddress(v.Address) {
			return s, errors.New("invalid management peer or address")
		}
	}
	s.config = cfg
	return s, nil
}
func validAddress(addr string) bool {
	h, _, e := net.SplitHostPort(addr)
	ip := net.ParseIP(h)
	if e != nil || ip == nil || ip.IsUnspecified() || ip.IsMulticast() {
		return false
	}
	a, e := net.ResolveTCPAddr("tcp", addr)
	return e == nil && a.Port > 0
}
func (s *Service) paired(node string) (*peer.Peer, error) {
	if e := s.peers.Reload(); e != nil {
		return nil, e
	}
	p, ok := s.peers.GetPeer(node)
	if !ok || p.Status == "revoked" || p.Fingerprint == "" {
		return nil, errors.New("peer not paired or revoked")
	}
	return p, nil
}
func (s *Service) authorize(actor string, p tunnels.Profile) error {
	if _, e := s.paired(p.Peer); e != nil {
		return e
	}
	if actor == "" {
		return nil
	}
	if p.Mode == "l3" || p.WireProfile != "" {
		return errors.New("privileged network profiles require a local operator")
	}
	g := s.config.Nodes[actor]
	if !g.Write || actor != p.Peer || !slices.Contains(g.Endpoints, p.Endpoint) {
		return errors.New("profile or endpoint outside delegated scope")
	}
	for _, m := range p.Mappings {
		if !slices.Contains(g.Listens, m.Listen) || !slices.Contains(g.Targets, m.Target) {
			return errors.New("mapping outside delegated scope")
		}
	}
	return nil
}
func (s *Service) local(actor string, r Request) (out Response, err error) {
	s.edits.Lock()
	defer s.edits.Unlock()
	remote := actor != ""
	grant := s.config.Nodes[actor]
	if remote && !grant.Read {
		return out, errors.New("inspection not delegated")
	}
	out.ID = s.id.NodeID
	out.Writable = !remote || grant.Write
	out.CanTest = remote && s.eligible(actor)
	if r.Action == "save" {
		defer func() { s.logf("profile write actor=%q name=%q success=%t", actor, r.Profile.Name, err == nil) }()
		if !out.Writable {
			return out, errors.New("write not delegated")
		}
		if err = tunnels.EditProfile(s.file, r.Revision, r.Original, r.Profile, func(p tunnels.Profile) error { return s.authorize(actor, p) }); err != nil {
			return out, err
		}
	} else if r.Action != "list" {
		return out, errors.New("unsupported management action")
	}
	f, rev, _, e := tunnels.ReadProfiles(s.file)
	if e != nil {
		return out, e
	}
	out.Revision = rev
	for _, p := range s.peers.ListPeers() {
		if p.Status == "revoked" || remote && p.NodeID != actor {
			continue
		}
		out.Peers = append(out.Peers, p.NodeID)
		if !remote {
			if _, ok := s.config.Nodes[p.NodeID]; ok {
				out.Nodes = append(out.Nodes, p.NodeID)
			}
		}
	}
	slices.Sort(out.Nodes)
	slices.Sort(out.Peers)
	for _, p := range f.Tunnels {
		if remote && p.Peer != actor {
			continue
		}
		out.Profiles = append(out.Profiles, p)
		for _, v := range s.mon.Snapshot() {
			if v.Name == p.Name {
				v.History = nil
				v.Test = nil
				v.Peer = nil
				out.Status = append(out.Status, v)
				break
			}
		}
	}
	return out, nil
}
func (s *Service) Do(ctx context.Context, r Request) (Response, error) {
	switch r.Action {
	case "ensure_bootstrap":
		if s.EnsureBootstrapFunc == nil {
			return Response{}, errors.New("bootstrap listener unavailable")
		}
		port, err := s.EnsureBootstrapFunc()
		if err != nil {
			return Response{}, err
		}
		return Response{ID: s.id.NodeID, BootstrapPort: port}, nil
	case "history":
		if _, ok := s.config.Nodes[r.Node]; !ok {
			return Response{}, errors.New("node not enrolled")
		}
		if _, e := s.paired(r.Node); e != nil {
			return Response{}, e
		}
		rows, best := s.mon.Measurements(r.Node, nil, nil, time.Now().UTC())
		return Response{ID: s.id.NodeID, Job: &Job{Node: r.Node, Done: true, Phase: "history", Rows: rows, Best: best}}, nil
	case "job":
		return s.job(), nil
	case "test":
		return s.start(r.Node)
	case "list", "save":
		if r.Node == "" || r.Node == s.id.NodeID {
			return s.local("", r)
		}
		node := r.Node
		r.Node = ""
		out, e := s.call(ctx, node, r)
		out.CanTest = out.CanTest && s.eligible(node)
		if r.Action == "save" {
			s.logf("remote write node=%q name=%q success=%t", node, r.Profile.Name, e == nil)
		}
		return out, e
	default:
		return Response{}, fmt.Errorf("unknown operation %q", r.Action)
	}
}
func (s *Service) Prune() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case t := <-ticker.C:
			s.mon.Prune(t)
		}
	}
}

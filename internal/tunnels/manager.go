package tunnels

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"raah-daro/internal/control"
	"reflect"
	"time"

	"raah-daro/internal/core"
	"raah-daro/internal/forwarder"
	"raah-daro/internal/identity"
	"raah-daro/internal/l3tun"
	"raah-daro/internal/peer"
	"raah-daro/internal/transport"
)

type instance struct {
	l3       *l3tun.Engine
	exchange *control.Exchange
	previous Status
	profile  Profile
	manager  *core.PathManager
	ctx      context.Context
	opts     forwarder.IngressOptions
	cancel   context.CancelFunc
	ingress  []*forwarder.IngressListener
	ports    []binding
}

func (i *instance) close() {
	i.cancel()
	if i.l3 != nil {
		i.l3.Close()
		return
	}
	for _, l := range i.ingress {
		_ = l.Close()
	}
	i.manager.Wait()
}

// A single reconciliation loop owns the instances. Each manager supervises
// only its own paths and has a separate registry, session pool and router.
type group struct {
	monitor *Monitor
	id      *identity.Identity
	peers   *peer.Store
	active  map[string]*instance
	logf    func(string, ...any)
}
type binding struct{ network, addr string }

func bindings(p Profile, ep transport.Endpoint) []binding {
	var out []binding
	if p.Direction == "reverse" {
		network := "tcp"
		if ep.Carrier == transport.CarrierICMP {
			network = "icmp"
		} else if ep.Carrier == transport.CarrierQUIC || ep.Carrier == transport.CarrierUDPObfs || ep.Carrier == transport.CarrierWGUDP || ep.Carrier == transport.CarrierDNSTT || ep.Carrier == transport.CarrierAsymmetricQUIC {
			network = "udp"
		}
		out = append(out, binding{network, ep.Addr})
	}
	for _, m := range p.Mappings {
		out = append(out, binding{"tcp", m.Listen})
		if p.CarryUDP {
			out = append(out, binding{"udp", m.Listen})
		}
	}
	return out
}

// Hold all probes until the set has passed, including wildcard conflicts.
// The real listener bind remains authoritative in case of a competing process.
func checkPorts(ports []binding, old *instance) error {
	seen := map[binding]bool{}
	for _, b := range ports {
		if seen[b] {
			return fmt.Errorf("duplicate %s listener on %s", b.network, b.addr)
		}
		seen[b] = true
		if old != nil && old.owns(b) {
			continue
		}
		if b.network == "tcp" {
			l, e := net.Listen("tcp", b.addr)
			if e != nil {
				return fmt.Errorf("TCP %s unavailable, check other tunnels and services: %w", b.addr, e)
			}
			defer l.Close()
		} else {
			l, e := net.ListenPacket("udp", b.addr)
			if e != nil {
				return fmt.Errorf("UDP %s unavailable, check other tunnels and services: %w", b.addr, e)
			}
			defer l.Close()
		}
	}
	return nil
}
func (i *instance) owns(b binding) bool {
	for _, v := range i.ports {
		if v == b {
			return true
		}
	}
	return false
}

// A single ordered TCP session couples all pinned clients during drain.
// Preserve explicit pool sizes, non-default presets and all other modes.
func workerPool(p Profile, carrier string, configured int) int {
	if p.Direction == "direct" && carrier == transport.CarrierTCPTLS && p.Mode != "l3" && !p.CarryUDP &&
		p.Fine.Pool == 0 && (p.Preset == "" || p.Preset == "balance") && os.Getenv("RAAH_DARO_ROLLOUT_WORKER") == "1" {
		return 2
	}
	return configured
}

func (g *group) prepare(ctx context.Context, p Profile, old *instance) (*instance, error) {
	cfg, ep, e := p.config()
	if e != nil {
		return nil, e
	}
	cfg.PoolSize = workerPool(p, ep.Carrier, cfg.PoolSize)
	cfg.SessionConfig.EnableTCPResume = resumeEnabled(ctx, p, ep.Carrier)
	paired, ok := g.peers.GetPeer(p.Peer)
	if !ok || paired.Status == "revoked" {
		return nil, fmt.Errorf("peer %q not paired or revoked", p.Peer)
	}
	if ep.Carrier == transport.CarrierAsymmetricQUIC {
		// The profile inherits no daemon-level source overrides. Restrict the endpoint
		// to the enrolled peer and require a concrete local bind for listeners.
		host := paired.LastAddress
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		ip := net.ParseIP(host).To4()
		if ip == nil || ip.IsUnspecified() || ip.IsMulticast() || ip.Equal(net.IPv4bcast) {
			return nil, errors.New("a recorded unicast peer IPv4 is required")
		}
		target, _, _ := net.SplitHostPort(ep.Addr)
		if p.Direction == "direct" && !net.ParseIP(target).Equal(ip) {
			return nil, errors.New("endpoint does not match paired peer")
		}
	}
	ports := bindings(p, ep)
	if e = checkPorts(ports, old); e != nil {
		return nil, e
	}
	cfg.Logf = func(format string, a ...any) { g.logf("[%s] %s", p.Name, fmt.Sprintf(format, a...)) }
	v, err := g.monitor.counter(p.Name)
	if err != nil {
		return nil, err
	}
	if v != nil {
		cfg.SessionConfig.Traffic = v.meter
	}
	cfg.SessionConfig.Exchange = &control.Exchange{}
	if p.Mode == "l3" {
		lcfg, err := p.l3Config()
		if err != nil {
			return nil, err
		}
		engine, err := l3tun.New(lcfg, ep.Addr, p.Direction == "direct", g.id, g.peers, p.Peer, cfg.SessionConfig.Traffic, cfg.Logf)
		if err != nil {
			return nil, err
		}
		return &instance{l3: engine, exchange: cfg.SessionConfig.Exchange, profile: p, ports: ports}, nil
	}
	pm, e := core.NewPathManager(g.id, g.peers.TLSView(p.Peer), cfg)
	if e != nil {
		return nil, e
	}
	pm.EnsureCarrierFromFlag(ep.Carrier)
	return &instance{exchange: cfg.SessionConfig.Exchange, profile: p, manager: pm, ports: ports}, nil
}
func (i *instance) start(parent context.Context) error {
	ctx, cancel := context.WithCancel(parent)
	i.cancel = cancel
	if i.l3 != nil {
		err := i.l3.Start(ctx)
		if err != nil {
			cancel()
		}
		return err
	}
	p := i.profile
	i.ctx = ctx
	i.opts = forwarder.IngressOptions{Budget: forwarder.NewBudget(ctx, p.MaxConns, p.MaxMbps), PerfProfile: i.manager.SessionConfig().PerfProfile, MSS: p.MSS}
	if err := i.addMappings(p.Mappings); err != nil {
		i.close()
		return err
	}
	i.manager.StartHealthMonitor(ctx)
	var err error
	if p.Direction == "direct" {
		err = i.manager.StartConnector(ctx, p.Endpoint)
	} else {
		_, err = i.manager.StartListener(ctx, p.Endpoint)
	}
	if err != nil {
		i.close()
	}
	return err
}
func (g *group) apply(ctx context.Context, f File) error {
	wanted := map[string]bool{}
	for _, p := range f.Tunnels {
		wanted[p.Name] = p.Enabled == nil || *p.Enabled
		v, e := g.monitor.counter(p.Name)
		if e != nil {
			wanted[p.Name] = false
			g.logf("[%s] quota: %v", p.Name, e)
			continue
		}
		if v != nil {
			v.meter.SetLimit(p.limit())
			if p.limit() > 0 && v.meter.Used() >= p.limit() {
				wanted[p.Name] = false
			}
			if old := g.active[p.Name]; old != nil {
				old.profile.QuotaGB = p.QuotaGB
			}
		}
	}
	for name, old := range g.active {
		paired, ok := g.peers.GetPeer(old.profile.Peer)
		if !wanted[name] || !ok || paired.Status == "revoked" || old.l3 != nil && old.l3.Failed() {
			old.close()
			delete(g.active, name)
			g.logf("[%s] stopped", name)
		}
	}
	var errs []error
	for _, p := range f.Tunnels {
		old := g.active[p.Name]
		if !wanted[p.Name] || old != nil && reflect.DeepEqual(p, old.profile) {
			continue
		}
		if old != nil {
			if handled, err := old.reload(p); handled {
				if err != nil {
					errs = append(errs, fmt.Errorf("tunnel %q: %w", p.Name, err))
				} else {
					g.logf("[%s] reloaded in place", p.Name)
				}
				continue
			}
		}
		next, e := g.prepare(ctx, p, old)
		if e == nil {
			if old != nil {
				old.close()
				delete(g.active, p.Name)
			}
			e = next.start(ctx)
			if e == nil {
				g.active[p.Name] = next
				g.logf("[%s] started %s", p.Name, p.Direction)
				continue
			}
			if old != nil {
				prev, rollback := g.prepare(ctx, old.profile, nil)
				if rollback == nil {
					rollback = prev.start(ctx)
				}
				if rollback == nil {
					g.active[p.Name] = prev
				} else {
					e = errors.Join(e, fmt.Errorf("rollback: %w", rollback))
				}
			}
		}
		errs = append(errs, fmt.Errorf("tunnel %q: %w", p.Name, e))
	}
	return errors.Join(errs...)
}

const profileInterval = 750 * time.Millisecond

type resumeKey struct{}

// WithTCPResume forwards the daemon opt-in to each independently managed profile.
// Both endpoints still need to negotiate resume, and the session registry stays per profile.
func WithTCPResume(ctx context.Context) context.Context {
	return context.WithValue(ctx, resumeKey{}, true)
}
func resumeEnabled(ctx context.Context, p Profile, carrier string) bool {
	if p.Mode == "l3" || p.CarryUDP || carrier != transport.CarrierTCPTLS {
		return false
	}
	return ctx.Value(resumeKey{}) == true || (p.Direction == "direct" &&
		os.Getenv("RAAH_DARO_ROLLOUT_WORKER") == "1" && os.Getenv("RAAH_DARO_ROLLOUT_RESUME_TCP") == "1")
}

// Watch retains the last valid configuration on read/parse errors.
// Explicitly saving tunnels: [] stops all named profiles.
func Watch(ctx context.Context, monitor *Monitor, path string, id *identity.Identity, peers *peer.Store, logf func(string, ...any)) {
	g := group{monitor, id, peers, map[string]*instance{}, logf}
	tick := time.NewTicker(profileInterval)
	defer tick.Stop()
	g.watch(ctx, path, tick.C)
}

func (g *group) watch(ctx context.Context, path string, ticks <-chan time.Time) {
	if g.monitor != nil {
		g.monitor.quotaDir = filepath.Dir(path)
		g.monitor.usageLog = openUsageJournal(g.monitor.quotaDir, g.logf)
		defer func() {
			if j := g.monitor.usageLog; j != nil {
				j.finish()
				g.monitor.usageLog = nil
			}
		}()
	}
	defer g.flushUsage()
	defer func() {
		for _, i := range g.active {
			i.close()
		}
	}()
	last := ""
	var current File
	meter := time.NewTicker(time.Second)
	defer meter.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		f, e := Load(path)
		if errors.Is(e, os.ErrNotExist) && current.Tunnels == nil {
			e = nil
			f = File{}
		}
		if e == nil {
			if e = g.peers.Reload(); e == nil {
				current = f
				e = g.apply(ctx, f)
			}
		}
		if e != nil {
			if e.Error() != last {
				g.logf("configuration error: %v", e)
				last = e.Error()
			}
		} else {
			last = ""
		}
		g.sample(current, time.Now().UTC())
	wait:
		for {
			select {
			case <-ctx.Done():
				return
			case <-meter.C:
				g.flushUsage()
				g.sample(current, time.Now().UTC())
			case <-ticks:
				break wait
			}
		}
	}
}

// The reconciliation loop owns the listener slice. New bindings share the
// session, connection slots, rate limiter and shutdown context of the profile.
func (i *instance) addMappings(mappings []Mapping) error {
	p := i.profile
	first := len(i.ingress)
	for idx, m := range mappings {
		proxy, _ := forwarder.NormalizeProxyProtocol(m.Proxy)
		rule := forwarder.MappingRule{ID: fmt.Sprintf("%s-%d", p.Name, first+idx), Enabled: true, ListenAddr: m.Listen, TargetAddr: m.Target, Protocol: "tcp", ProxyProtocol: proxy}
		for {
			il, e := forwarder.StartIngressWithOptions(i.ctx, i.manager, rule, i.opts)
			if e != nil {
				for _, l := range i.ingress[first:] {
					_ = l.Close()
				}
				i.ingress = i.ingress[:first]
				return fmt.Errorf("%s %s: %w", rule.Protocol, m.Listen, e)
			}
			i.ingress = append(i.ingress, il)
			if !p.CarryUDP || rule.Protocol == "udp" {
				break
			}
			rule.Protocol = "udp"
			rule.ProxyProtocol = ""
			rule.ID += "-udp"
		}
	}

	return nil
}

// Additions and reordering must leave every previously bound target intact.
// A failed addition is retried by Watch, never by restarting the live instance.
func (i *instance) reload(p Profile) (bool, error) {
	if i.l3 != nil {
		return false, nil
	}
	old := i.profile
	old.MaxMbps = p.MaxMbps
	old.Enabled = p.Enabled // apply has already stopped disabled profiles
	old.Mappings = p.Mappings
	if !reflect.DeepEqual(old, p) {
		return false, nil
	}
	existing := make(map[Mapping]bool, len(i.profile.Mappings))
	for _, m := range i.profile.Mappings {
		existing[m] = true
	}
	var added []Mapping
	for _, m := range p.Mappings {
		if !existing[m] {
			added = append(added, m)
		}
		delete(existing, m)
	}
	if len(existing) != 0 {
		return false, nil
	}
	_, ep, err := p.config()
	if err != nil {
		return true, err
	}
	ports := bindings(p, ep)
	if err = checkPorts(ports, i); err != nil {
		return true, err
	}
	if err = i.addMappings(added); err != nil {
		return true, err
	}
	if p.MaxMbps != i.profile.MaxMbps {
		i.opts.Budget.SetRate(p.MaxMbps)
	}
	i.profile = p
	i.ports = ports
	return true, nil
}

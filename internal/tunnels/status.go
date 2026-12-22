package tunnels

import (
	"net"
	"raah-daro/internal/control"
	"raah-daro/internal/linktest"
	"raah-daro/internal/session"
	"raah-daro/internal/transport"
	"sort"
	"strconv"
	"sync"
	"time"
)

type Sample struct {
	At        time.Time `json:"at"`
	Direction string    `json:"direction"`
	control.Result
}

const reasonPendingPeer = "pending_peer"

type Status struct {
	Mode          string        `json:"mode,omitempty"`
	QuotaGB       float64       `json:"quota_gb"`
	UsedBytes     uint64        `json:"used_bytes"`
	LimitReached  bool          `json:"limit_reached"`
	PeerID        string        `json:"peer_id"`
	PeerIP        string        `json:"peer_ip,omitempty"`
	PeerRole      string        `json:"peer_role,omitempty"`
	PeerVersion   string        `json:"peer_version,omitempty"`
	RetransmitPct float64       `json:"retransmit_pct,omitempty"`
	UptimeSec     int64         `json:"uptime_sec,omitempty"`
	Ports         []int         `json:"ports,omitempty"`
	Name          string        `json:"name"`
	Direction     string        `json:"direction"`
	Protocol      string        `json:"protocol"`
	State         string        `json:"state"`
	Reason        string        `json:"reason,omitempty"`
	Paths         int           `json:"paths"`
	Connections   int64         `json:"connections"`
	TX            int64         `json:"tx"`
	RX            int64         `json:"rx"`
	Up            float64       `json:"up"`
	Down          float64       `json:"down"`
	RTT           float64       `json:"rtt"`
	Loss          float64       `json:"loss"`
	Jitter        float64       `json:"jitter"`
	Observed      time.Time     `json:"observed"`
	Outage        time.Time     `json:"outage,omitzero"`
	Recovery      time.Time     `json:"recovery,omitzero"`
	Peer          *control.View `json:"peer,omitempty"`
	Test          *control.Test `json:"test,omitempty"`
	History       []Sample      `json:"history,omitempty"`
	Best          string        `json:"best,omitempty"`
}
type Monitor struct {
	// Owned by the single reconciliation loop.
	quotaDir string
	counters map[string]*counter
	usageLog *usageJournal
	store    journal
	mu       sync.RWMutex
	rows     []Status
	tests    map[string]*control.Test
	history  map[string][]Sample
}

func (m *Monitor) Snapshot() []Status {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.rows
}
func (m *Monitor) Record(peer string, t *control.Test) {
	if m == nil || !t.Valid() || peer == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.tests == nil {
		m.tests = map[string]*control.Test{}
	}
	if prev := m.tests[peer]; prev != nil && (prev.Started.After(t.Started) || prev.Started.Equal(t.Started) && (prev.Done || prev.Progress > t.Progress)) {
		return
	}
	m.tests[peer] = t
	if t.Done {
		m.Measurements(peer, t, nil, time.Now().UTC())
	}
}
func (m *Monitor) recent(peer string, now time.Time) *control.Test {
	m.mu.RLock()
	defer m.mu.RUnlock()
	t := m.tests[peer]
	if t == nil || now.Sub(t.Started) > 24*time.Hour || !t.Done && now.Sub(t.Started) > 20*time.Minute {
		return nil
	}
	return t
}
func summarize(i *instance, now time.Time) Status {
	p := i.profile
	ep, _ := transport.ParseEndpoint(p.Endpoint)
	s := Status{PeerID: p.Peer, Name: p.Name, Direction: p.Direction, Protocol: transport.DisplayName(ep.Carrier), Observed: now, State: "WAITING"}
	s.Mode = p.Mode
	if i.l3 != nil {
		var up bool
		up, s.TX, s.RX = i.l3.Stats()
		if up {
			s.Paths = 1
			s.State = "UP"
		}
	} else {
		paths := i.manager.Snapshot().ActivePaths
		s.Paths = len(paths)
		for _, l := range i.ingress {
			v := l.Stats()
			s.Connections += v.ActiveStreams
			s.TX += v.BytesSent
			s.RX += v.BytesReceived
		}
		var best session.PathInfo
		for j, path := range paths {
			v := path.Info
			if j == 0 || v.State == session.PathStateUp && best.State != session.PathStateUp || v.State == best.State && v.Score > best.Score {
				best = v
			}
		}
		if len(paths) > 0 {
			s.State = string(best.State)
			s.RTT = float64(best.EWMARTT) / 1e6
			s.Loss = best.LossRate * 100
			s.Jitter = float64(best.Jitter) / 1e6
			s.RetransmitPct = best.RetransRate * 100
			s.PeerIP = best.RemoteAddr
		}
	}
	prev := i.previous
	s.Outage = prev.Outage
	s.Recovery = prev.Recovery
	if !prev.Observed.IsZero() && now.After(prev.Observed) {
		sec := now.Sub(prev.Observed).Seconds()
		s.Up = float64(max(int64(0), s.TX-prev.TX)) * 8e-6 / sec
		s.Down = float64(max(int64(0), s.RX-prev.RX)) * 8e-6 / sec
	}
	ok := s.State == "UP" || s.State == "DEGRADED"
	if !ok && (prev.State == "UP" || prev.State == "DEGRADED") {
		s.Outage = now
		s.Recovery = time.Time{}
	}
	if !s.Outage.IsZero() && s.Recovery.IsZero() {
		if ok {
			s.Recovery = now
		} else if s.State == "WAITING" {
			s.State = "RECOVERING"
		}
	}
	i.previous = s
	return s
}

func record(samples []Sample, direction string, t *control.Test, now time.Time) []Sample {
	if t == nil || !t.Done || now.Sub(t.Started) >= 24*time.Hour || t.Started.After(now.Add(time.Minute)) {
		return samples
	}
	for _, r := range t.Results {
		d := direction
		if r.Direction == "reverse" {
			if d == "direct" {
				d = "reverse"
			} else {
				d = "direct"
			}
		}
		duplicate := false
		for _, s := range samples {
			if s.At.Equal(t.Started) && s.Direction == d && s.Protocol == r.Protocol {
				duplicate = true
				break
			}
		}
		if !duplicate {
			r.Direction = d
			samples = append(samples, Sample{t.Started, d, r})
		}
	}
	return samples
}
func history(samples []Sample, local, remote *control.Test, now time.Time) ([]Sample, string) {
	next := make([]Sample, 0, len(samples))
	for _, v := range samples {
		if now.Sub(v.At) < 24*time.Hour {
			next = append(next, v)
		}
	}
	next = record(next, "direct", local, now)
	next = record(next, "reverse", remote, now)
	sort.SliceStable(next, func(a, b int) bool { return next[a].At.After(next[b].At) })
	if len(next) > 48 {
		next = next[:48]
	}
	seen := map[string]bool{}
	var eligible []control.Result
	var candidates []Sample
	for _, v := range next {
		k := v.Direction + "/" + v.Protocol
		if seen[k] {
			continue
		}
		seen[k] = true
		if v.Passed && v.Up > 0 && v.Down > 0 {
			eligible = append(eligible, v.Result)
			candidates = append(candidates, v)
		}
	}
	if index := linktest.BestMeasured(eligible); index >= 0 {
		best := candidates[index]
		return next, best.Protocol + " / " + best.Direction
	}
	return next, ""
}
func (g *group) sample(f File, now time.Time) {
	m := g.monitor
	if m == nil {
		return
	}
	var rows []Status

	for _, p := range f.Tunnels {
		i := g.active[p.Name]
		if i == nil {
			state := "ERROR"
			if p.Enabled != nil && !*p.Enabled {
				state = "OFF"
			}
			ep, _ := transport.ParseEndpoint(p.Endpoint)
			row := Status{Mode: p.Mode, PeerID: p.Peer, Name: p.Name, Direction: p.Direction, Protocol: transport.DisplayName(ep.Carrier), State: state, Observed: now}
			row.usage(p, m.counters[p.Name])
			if row.LimitReached && state != "OFF" {
				row.State = "LIMIT_REACHED"
			} else if state == "ERROR" && p.Peer == "pending-peer" {
				row.Reason = reasonPendingPeer
			}
			rows = append(rows, row)
			continue
		}
		s := summarize(i, now)
		s.usage(i.profile, m.counters[p.Name])
		s.PeerID = i.profile.Peer
		s.Test = m.recent(i.profile.Peer, now)
		ports := make([]control.Port, 0, len(i.profile.Mappings))
		for _, v := range i.profile.Mappings {
			_, raw, _ := net.SplitHostPort(v.Listen)
			n, _ := strconv.Atoi(raw)
			s.Ports = append(s.Ports, n)
			ports = append(ports, control.Port{Number: n, UDP: i.profile.CarryUDP})
		}
		i.exchange.Publish(ports, s.Test)
		s.Peer = i.exchange.Read(now)
		var remote *control.Test
		if s.Peer != nil {
			if s.Paths == 0 {
				s.Peer.Stale = true
			}
			if !s.Peer.Stale {
				remote = s.Peer.Test
			}
		}
		key := i.profile.Peer
		s.History, s.Best = m.Measurements(key, s.Test, remote, now)
		rows = append(rows, s)
	}

	m.mu.Lock()
	m.rows = rows
	m.mu.Unlock()
	if m.usageLog != nil && f.Tunnels != nil {
		m.usageLog.observe(rows, g.active, now)
	}
}

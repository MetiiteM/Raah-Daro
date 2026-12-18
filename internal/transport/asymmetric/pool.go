package asymmetric

import (
	"net"
	"sync"
	"time"
)

// PoolEntryStat exposes runtime health and rotation counters for a source IP in SourcePool.
type PoolEntryStat struct {
	IP                  string    `json:"ip"`
	Sent                uint64    `json:"sent"`
	ConsecutiveFailures int       `json:"consecutive_failures"`
	CoolingDown         bool      `json:"cooling_down"`
	CooldownUntil       time.Time `json:"cooldown_until,omitempty"`
}

type poolEntry struct {
	ip            net.IP
	ipKey         string
	sent          uint64
	consecFail    int
	cooldownUntil time.Time
}

// SourcePool manages adaptive round-robin rotation over configured outbound source IPs
// with automatic per-IP failure cooldown so rate-limited or blocked IPs are bypassed.
type SourcePool struct {
	mu          sync.Mutex
	entries     []poolEntry
	index       map[string]int
	cursor      int
	maxFailures int
	cooldown    time.Duration
	nowFn       func() time.Time
}

// NewSourcePool builds a SourcePool from a slice of IPv4 addresses.
// If ips is empty, fallbackIP is used (enabling one-way asymmetric mode).
func NewSourcePool(ips []net.IP, fallbackIP net.IP, maxFailures int, cooldown time.Duration) *SourcePool {
	if maxFailures <= 0 {
		maxFailures = DefaultMaxFailures
	}
	if cooldown <= 0 {
		cooldown = DefaultCooldown
	}
	list := ips
	if len(list) == 0 && fallbackIP != nil {
		if v4 := fallbackIP.To4(); v4 != nil {
			list = []net.IP{v4}
		}
	}
	entries := make([]poolEntry, 0, len(list))
	idx := make(map[string]int, len(list))
	for _, raw := range list {
		v4 := raw.To4()
		if v4 == nil {
			continue
		}
		cp := make(net.IP, 4)
		copy(cp, v4)
		k := cp.String()
		if _, exists := idx[k]; exists {
			continue
		}
		idx[k] = len(entries)
		entries = append(entries, poolEntry{
			ip:    cp,
			ipKey: k,
		})
	}
	return &SourcePool{
		entries:     entries,
		index:       idx,
		maxFailures: maxFailures,
		cooldown:    cooldown,
		nowFn:       time.Now,
	}
}

// Next selects the next healthy IPv4 address in round-robin order.
// If every IP is currently cooling down, it falls back to the entry whose cooldown expires soonest.
func (p *SourcePool) Next() net.IP {
	p.mu.Lock()
	defer p.mu.Unlock()

	n := len(p.entries)
	if n == 0 {
		return nil
	}
	now := p.nowFn()
	bestIdx := -1
	for i := 0; i < n; i++ {
		idx := (p.cursor + i) % n
		e := &p.entries[idx]
		if e.cooldownUntil.IsZero() || !now.Before(e.cooldownUntil) {
			bestIdx = idx
			break
		}
	}
	if bestIdx == -1 {
		// All entries cooling down; pick the earliest expiring one to avoid stalling.
		bestIdx = 0
		for i := 1; i < n; i++ {
			if p.entries[i].cooldownUntil.Before(p.entries[bestIdx].cooldownUntil) {
				bestIdx = i
			}
		}
	}
	p.cursor = (bestIdx + 1) % n
	p.entries[bestIdx].sent++
	out := make(net.IP, 4)
	copy(out, p.entries[bestIdx].ip)
	return out
}

// RecordSuccess clears consecutive failure counters and cooldown for ip.
func (p *SourcePool) RecordSuccess(ip net.IP) {
	if ip == nil {
		return
	}
	v4 := ip.To4()
	if v4 == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if idx, ok := p.index[v4.String()]; ok {
		p.entries[idx].consecFail = 0
		p.entries[idx].cooldownUntil = time.Time{}
	}
}

// RecordFailure increments consecutive failures for ip and places it on cooldown once threshold is reached.
func (p *SourcePool) RecordFailure(ip net.IP) {
	if ip == nil {
		return
	}
	v4 := ip.To4()
	if v4 == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if idx, ok := p.index[v4.String()]; ok {
		e := &p.entries[idx]
		e.consecFail++
		if e.consecFail >= p.maxFailures {
			e.cooldownUntil = p.nowFn().Add(p.cooldown)
		}
	}
}

// Stats returns a point-in-time snapshot of every source IP's rotation and cooldown state.
func (p *SourcePool) Stats() []PoolEntryStat {
	p.mu.Lock()
	defer p.mu.Unlock()

	now := p.nowFn()
	out := make([]PoolEntryStat, len(p.entries))
	for i, e := range p.entries {
		cooling := !e.cooldownUntil.IsZero() && now.Before(e.cooldownUntil)
		out[i] = PoolEntryStat{
			IP:                  e.ipKey,
			Sent:                e.sent,
			ConsecutiveFailures: e.consecFail,
			CoolingDown:         cooling,
			CooldownUntil:       e.cooldownUntil,
		}
	}
	return out
}

package forwarder

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"time"
)

func ValidateBackends(raw string) error {
	parts := strings.Split(raw, "|")
	if len(parts) > 16 {
		return errors.New("maximum 16 targets per mapping")
	}
	for _, a := range parts {
		if _, _, e := net.SplitHostPort(a); e != nil {
			return e
		}
	}
	return nil
}

// An egress session owns its health table. Probe only recently used pools.
type backendPool struct {
	mu     sync.Mutex
	groups map[string]*backendGroup
}
type backendGroup struct {
	next int
	used time.Time
	down map[string]bool
}

func (p *backendPool) order(raw string) []string {
	parts := strings.Split(raw, "|")
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.groups == nil {
		p.groups = map[string]*backendGroup{}
	}
	g := p.groups[raw]
	if g == nil {
		if len(p.groups) >= 256 {
			return parts
		}
		g = &backendGroup{down: map[string]bool{}}
		p.groups[raw] = g
	}
	g.used = time.Now()
	var good, bad []string
	for _, a := range parts {
		if g.down[a] {
			bad = append(bad, a)
		} else {
			good = append(good, a)
		}
	}
	if len(good) == 0 {
		return bad
	}
	i := g.next % len(good)
	g.next = i + 1
	return append(append(good[i:len(good):len(good)], good[:i]...), bad...)
}
func (p *backendPool) mark(raw, addr string, down bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if g := p.groups[raw]; g != nil {
		g.down[addr] = down
	}
}
func (p *backendPool) poll(ctx context.Context) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			p.mu.Lock()
			var keys []string
			for k, g := range p.groups {
				if now.Sub(g.used) > time.Minute {
					delete(p.groups, k)
				} else {
					keys = append(keys, k)
				}
			}
			p.mu.Unlock()
			d := net.Dialer{Timeout: 500 * time.Millisecond}
			for _, k := range keys {
				for _, a := range strings.Split(k, "|") {
					if ctx.Err() != nil {
						return
					}
					c, e := d.DialContext(ctx, "tcp", a)
					if e == nil {
						c.Close()
					}
					p.mark(k, a, e != nil)
				}
			}
		}
	}
}
func (p *backendPool) dial(ctx context.Context, raw string) (net.Conn, error) {
	d := net.Dialer{Timeout: 10 * time.Second}
	if !strings.Contains(raw, "|") {
		return d.DialContext(ctx, "tcp", raw)
	}
	if err := ValidateBackends(raw); err != nil {
		return nil, err
	}
	addrs := p.order(raw)
	d.Timeout = min(2*time.Second, 9*time.Second/time.Duration(len(addrs)))
	for _, a := range addrs {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		c, e := d.DialContext(ctx, "tcp", a)
		p.mark(raw, a, e != nil)
		if e == nil {
			return c, nil
		}
	}
	return nil, errors.New("no reachable TCP backend")
}

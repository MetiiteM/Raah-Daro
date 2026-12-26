package rollout

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"raah-daro/internal/api"
)

var errHTTPStatus = errors.New("HTTP probe returned status")

// CheckReport contains only bounded reason codes. Never expose probe errors or URLs.
type CheckReport struct {
	Slot    string    `json:"slot"`
	Started time.Time `json:"started"`
	Elapsed int64     `json:"elapsed_ms"`
	Reason  string    `json:"reason"`
	Passed  int       `json:"passed"`
	Reuse   bool      `json:"reuse"`
}

func (g *gate) note(reason string, n int) {
	g.mu.Lock()
	g.report.Reason, g.report.Passed = reason, n
	g.mu.Unlock()
}

func probeReason(e error) string {
	var ne net.Error
	switch {
	case e == nil:
		return ""
	case errors.Is(e, errMismatch):
		return "echo_mismatch"
	case errors.Is(e, errHTTPStatus):
		return "http_status"
	case errors.Is(e, context.DeadlineExceeded) || errors.As(e, &ne) && ne.Timeout():
		return "probe_timeout"
	default:
		return "probe_failed"
	}
}

// A reused worker can have high RTT while still delivering data. Require
// live application checks spanning independent authenticated peer updates.
// Neither a cached UP sample nor a successful socket dial is sufficient.
type confirmation struct {
	version, peer, state string
	first, received      time.Time
	seq                  uint64
}

func readinessReason(st *api.StatusResponse, reuse bool, now time.Time) string {
	if st == nil || !st.DaemonRunning {
		return "status_unavailable"
	}
	if len(st.Profiles) != 1 {
		return "profile_count"
	}
	p := st.Profiles[0]
	if age := now.Sub(p.Observed); age < 0 || age > 3*time.Second {
		return "status_stale"
	}
	if p.Paths == 0 {
		return "not_up"
	}
	switch p.State {
	case "UP":
		return ""
	case "DEGRADED":
		if !reuse {
			return "degraded"
		}
		if p.PeerID == "" || p.Peer == nil || p.Peer.Stale || p.Peer.Seq == 0 || p.Peer.Received.After(now) || now.Sub(p.Peer.Received) > 6*time.Second {
			return "peer_stale"
		}
		return ""
	default:
		return "not_up"
	}
}

// confirmed is called only after a successful probe on a new connection.
// Never combine successes across profiles, versions or health transitions.
func (c *confirmation) confirmed(st *api.StatusResponse, now time.Time) bool {
	p := st.Profiles[0]
	if c.first.IsZero() || c.version != st.Version || c.peer != p.PeerID || c.state != p.State {
		*c = confirmation{version: st.Version, peer: p.PeerID, state: p.State, first: now}
		if p.State == "DEGRADED" {
			c.received, c.seq = p.Peer.Received, p.Peer.Seq
		}
		return false
	}
	return p.State == "UP" || now.Sub(c.first) >= time.Second && p.Peer.Received.After(c.first) && p.Peer.Received.After(c.received) && p.Peer.Seq > c.seq
}

func (g *gate) ready(ctx context.Context, s *slot, reuse bool) (string, error) {
	client := api.NewClient(api.SocketPath(s.dir))
	return g.verify(ctx, s, reuse, client.GetStatus, Probe)
}

func (g *gate) verify(ctx context.Context, s *slot, reuse bool, get func(context.Context) (*api.StatusResponse, error), probe func(context.Context, string, string) error) (string, error) {
	var confirmed confirmation
	reason := "status_unavailable"
	passed := 0
	for {
		if !s.running() {
			g.note("exited", 0)
			return "", errors.New("candidate exited")
		}
		if ctx.Err() != nil {
			break
		}
		probeCtx, cancel := context.WithTimeout(ctx, time.Second)
		st, e := get(probeCtx)
		cancel()
		if ctx.Err() != nil {
			break
		}
		previous := reason
		reason = readinessReason(st, reuse, time.Now())
		if e != nil {
			reason = "status_unavailable"
		}
		if reason == "" {
			g.note("probing", passed)
			result := probeReason(probe(ctx, s.addr, g.cfg.Check))
			// A probe interrupted by the outer deadline did not complete. Preserve the last completed failure.
			if ctx.Err() != nil && passed == 0 && previous != "status_unavailable" {
				reason = previous
				g.note(reason, 0)
				continue
			}
			reason = result
			if reason == "" {
				reason = readinessReason(st, reuse, time.Now())
			}
		}
		if reason == "" {
			passed = 1
			if confirmed.confirmed(st, time.Now()) && ctx.Err() == nil && s.running() {
				g.note("ready", 2)
				return st.Version, nil
			}
			reason = "confirming"
		} else {
			passed = 0
			confirmed = confirmation{}
		}
		g.note(reason, passed)
		select {
		case <-ctx.Done():
		case <-s.done:
		case <-time.After(150 * time.Millisecond):
		}
	}
	if !s.deadline.IsZero() && !time.Now().Before(s.deadline) {
		reason = "drain_expired"
	}
	g.note(reason, passed)
	return "", fmt.Errorf("worker %s readiness failed: %s (%d/2)", s.name, reason, passed)
}

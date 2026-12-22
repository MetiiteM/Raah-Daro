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

func (g *gate) ready(ctx context.Context, s *slot) (string, error) {
	client := api.NewClient(api.SocketPath(s.dir))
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
		st, e := client.GetStatus(probeCtx)
		cancel()
		if ctx.Err() != nil {
			break
		}
		switch {
		case e != nil || st == nil:
			reason = "status_unavailable"
		case len(st.Profiles) != 1:
			reason = "profile_count"
		case st.Profiles[0].State == "DEGRADED":
			reason = "degraded"
		case st.Profiles[0].State != "UP":
			reason = "not_up"
		default:
			g.note("probing", passed)
			result := probeReason(Probe(ctx, s.addr, g.cfg.Check))
			// A probe interrupted by the outer deadline did not complete. Preserve the last completed failure.
			if ctx.Err() != nil && passed == 0 && reason != "status_unavailable" {
				g.note(reason, 0)
				continue
			}
			reason = result
		}
		if reason == "" {
			passed++
			if passed == 2 && ctx.Err() == nil && s.running() {
				g.note("ready", 2)
				return st.Version, nil
			}
			reason = "confirming"
		} else {
			passed = 0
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

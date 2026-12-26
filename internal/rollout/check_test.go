package rollout

import (
	"context"
	"os/exec"
	"testing"
	"time"

	"raah-daro/internal/api"
	"raah-daro/internal/control"
	"raah-daro/internal/tunnels"
)

func rollbackStatus(now time.Time) *api.StatusResponse {
	return &api.StatusResponse{DaemonRunning: true, Version: "prior", Profiles: []tunnels.Status{{
		State: "DEGRADED", PeerID: "peer", Paths: 1, Observed: now, Peer: &control.View{Frame: control.Frame{Version: 1, Seq: 1}, Received: now},
	}}}
}

func TestRollbackEvidence(t *testing.T) {
	now := time.Now()
	st := rollbackStatus(now)
	if readinessReason(st, false, now) != "degraded" {
		t.Fatal("new degraded candidate accepted")
	}
	if why := readinessReason(st, true, now); why != "" {
		t.Fatal(why)
	}
	var c confirmation
	if c.confirmed(st, now) || c.confirmed(st, now.Add(2*time.Second)) {
		t.Fatal("cached heartbeats accepted")
	}
	p := &st.Profiles[0]
	p.Peer.Received = now.Add(time.Second)
	if c.confirmed(st, now.Add(time.Second)) {
		t.Fatal("repeated sequence accepted")
	}
	p.Peer.Seq++
	if !c.confirmed(st, now.Add(time.Second)) {
		t.Fatal("fresh heartbeat ignored")
	}
	if readinessReason(st, true, now.Add(4*time.Second)) != "status_stale" {
		t.Fatal("old local observation")
	}
	p.Peer.Stale = true
	if readinessReason(st, true, now.Add(time.Second)) != "peer_stale" {
		t.Fatal("stale remote")
	}
	p.State = "ONE_WAY"
	if readinessReason(st, true, now.Add(time.Second)) != "not_up" {
		t.Fatal("one way")
	}
	p.State = "UP"
	if c.confirmed(st, now.Add(time.Second)) {
		t.Fatal("combined confirmations across health states")
	}
}

func TestRollbackProbePolicy(t *testing.T) {
	for _, tc := range []string{"normal", "reuse", "bad echo", "cancel", "no progress", "new degraded"} {
		t.Run(tc, func(t *testing.T) {
			g := &gate{}
			s := &slot{cmd: &exec.Cmd{}, done: make(chan struct{})}
			timeout := 450 * time.Millisecond
			if tc == "reuse" {
				timeout = 4 * time.Second
			}
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			calls := 0
			start := time.Now()
			get := func(context.Context) (*api.StatusResponse, error) {
				st := rollbackStatus(time.Now())
				p := &st.Profiles[0]
				if tc == "normal" {
					p.State = "UP"
				}
				if tc == "no progress" {
					p.Peer.Received = start
				} else {
					p.Peer.Seq += uint64(calls)
				}
				return st, nil
			}
			probe := func(context.Context, string, string) error {
				calls++
				if tc == "bad echo" {
					return errMismatch
				}
				if tc == "cancel" {
					cancel()
				}
				return nil
			}
			version, err := g.verify(ctx, s, tc != "new degraded", get, probe)
			switch tc {
			case "normal", "reuse":
				if err != nil || version != "prior" || g.report.Passed != 2 || calls < 2 {
					t.Fatalf("failed confirmation: %d %v", calls, err)
				}
				if tc == "reuse" && time.Since(start) < time.Second {
					t.Fatal("too brief")
				}
			default:
				if err == nil || version != "" {
					t.Fatal("accepted invalid candidate")
				}
				if tc == "bad echo" && g.report.Reason != "echo_mismatch" {
					t.Fatal(g.report.Reason)
				}
				if tc == "new degraded" && calls != 0 {
					t.Fatal("new degraded worker probed")
				}
			}
		})
	}
}

package linktest

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net"
	"testing"
	"time"
)

func TestQuickCoordinatorEchoOnly(t *testing.T) {
	for _, scope := range []string{"direct", "reverse", "both"} {
		t.Run(scope, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			c, err := StartCoordinator(ctx, CoordinatorConfig{BindAddr: "127.0.0.1", PublicHost: "127.0.0.1", Depth: "quick", DirectionScope: scope, Protocols: []string{"tcp-tls"}})
			if err != nil {
				t.Fatal(err)
			}
			defer c.Stop()
			s, err := JoinCoordinator(ctx, c.Snapshot().Code, "127.0.0.1", nil)
			if err != nil {
				t.Fatal(err)
			}
			if !s.Done || s.Percent != 100 || s.Best.Winner() == nil || (scope != "both" && s.Best.RecommendedDirection != scope) {
				t.Fatal("unexpected recommendation", s.Best)
			}
			if (len(s.DirectRows) == 1) != (scope != "reverse") || (len(s.ReverseRows) == 1) != (scope != "direct") {
				t.Fatal("wrong rows")
			}
			for _, r := range append(s.DirectRows, s.ReverseRows...) {
				if r.UpMbps != 0 || r.DownMbps != 0 || r.Detail != "Echo only" || (r.Status != "OK" && r.Status != "UNSTABLE") || r.Score <= 0 {
					t.Fatalf("not echo-only: %+v", r)
				}
			}
		})
	}
}

func TestCoordinatorStopsWithSilentPeer(t *testing.T) {
	c, err := StartCoordinator(context.Background(), CoordinatorConfig{BindAddr: "127.0.0.1", DirectionScope: "direct", Protocols: []string{"tcp-tls"}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	ch, unsub := c.Subscribe()
	defer unsub()
	// The loopback client uses the same certificate pin as a normal join.
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 3 * time.Second}, "tcp", c.ln.Addr().String(), coordinatorClientTLS(c.pin))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err = json.NewEncoder(conn).Encode(coordWireMsg{Type: "auth", Token: c.token}); err != nil {
		t.Fatal(err)
	}
	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	dec := json.NewDecoder(conn)
	for {
		var msg coordWireMsg
		if err := dec.Decode(&msg); err != nil {
			t.Fatal(err)
		}
		if msg.Type == "serve_direct" {
			break
		}
	}
	stopped := make(chan struct{})
	go func() { c.Stop(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("Stop blocked on peer")
	}
	for {
		select {
		case s := <-ch:
			if s.Done {
				if s.Phase != "cancelled" {
					t.Fatal(s.Phase)
				}
				return
			}
		case <-time.After(time.Second):
			t.Fatal("subscriber never saw cancellation")
		}
	}
}

func TestCoordinatorCancelWaiting(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c, err := StartCoordinator(ctx, CoordinatorConfig{BindAddr: "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	ch, unsub := c.Subscribe()
	defer unsub()
	<-ch
	cancel()
	select {
	case s := <-ch:
		if !s.Done || s.Phase != "cancelled" {
			t.Fatal(s.Phase)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("parent cancellation did not stop accept")
	}
}

func TestIncompleteRatesAndRecommendations(t *testing.T) {
	if averageMbps(2500000, 2*time.Second) != 10 || averageMbps(100, 0) != 0 {
		t.Fatal("rate calculation")
	}
	r := ProtocolResult{Status: StatusUnstable, Score: 93, Upload: DirectionResult{Status: DirectionPass, Mbps: 200}, Download: DirectionResult{Status: DirectionPartial, Mbps: 15}}
	partial := measuredRow(CoordRow{}, r, false)
	if partial.Score != 0 || partial.Status != "UNSTABLE" || partial.Detail == "" {
		t.Fatal(partial)
	}
	empty := computeBestSummary(nil, []CoordRow{partial}, 0, 0)
	if empty.Winner() != nil || empty.RecommendedPreset != "" {
		t.Fatal(empty)
	}
	d := CoordRow{Status: "OK", Direction: "direct", Score: 95, RTTMs: 20}
	rev := CoordRow{Status: "OK", Direction: "reverse", Score: 70, RTTMs: 90}
	best := computeBestSummary([]CoordRow{rev}, []CoordRow{d}, 0, 0)
	if best.Winner().Direction != "direct" || best.RecommendedPreset != "turbo" {
		t.Fatal(best)
	}
	d.Status = "UNSTABLE"
	if computeBestSummary([]CoordRow{rev}, []CoordRow{d}, 0, 0).Winner().Direction != "reverse" {
		t.Fatal("unstable beat healthy")
	}
}

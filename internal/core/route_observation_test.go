package core

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"raah-daro/internal/forwarder"
	"raah-daro/internal/policy"
	"raah-daro/internal/session"
	"raah-daro/internal/transport"
)

func TestRouteObservationIsolatedOutageAndFlapping(t *testing.T) {
	pol := policy.DefaultPolicyConfig()
	pol.Recovery.WarmupDuration = 4 * time.Second
	pol.Hysteresis.MinHoldTime = time.Second
	backup := pol.Transports[transport.CarrierWSS]
	backup.Enabled = true
	backup.EligibleFor.RealTraffic = true
	pol.Transports[transport.CarrierWSS] = backup

	cfg := DefaultManagerConfig()
	cfg.Policy = &pol
	cfg.PoolSize = 1
	cfg.SessionConfig.HeartbeatInterval = 125 * time.Millisecond
	cfg.SessionConfig.AdaptiveTimers = false
	iran, abroad, cleanup := setupPairedManagers(t, cfg, cfg)
	defer cleanup()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer func() {
		cancel()
		iran.Wait()
		abroad.Wait()
	}()

	wss, err := abroad.StartListener(ctx, "wss://127.0.0.1:0/ws")
	if err != nil {
		t.Fatal(err)
	}
	if err := iran.StartConnector(ctx, "wss://"+wss.Addr().String()+"/ws"); err != nil {
		t.Fatal(err)
	}

	startPrimary := func() context.CancelFunc {
		t.Helper()
		pathCtx, stop := context.WithCancel(ctx)
		listener, err := abroad.StartListener(pathCtx, "127.0.0.1:0")
		if err != nil {
			stop()
			t.Fatal(err)
		}
		if err := iran.StartConnector(pathCtx, listener.Addr().String()); err != nil {
			stop()
			t.Fatal(err)
		}
		return stop
	}
	stopPrimary := startPrimary()

	backend, closeBackend := startEchoBackend(t)
	defer closeBackend()
	ingress, err := forwarder.StartIngress(ctx, iran, forwarder.MappingRule{
		ID: "observation", Protocol: "tcp", ListenAddr: "127.0.0.1:0", TargetAddr: backend, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ingress.Close()

	wait := func(check func() bool, label string) {
		t.Helper()
		timer := time.NewTicker(20 * time.Millisecond)
		defer timer.Stop()
		for !check() {
			select {
			case <-timer.C:
			case <-ctx.Done():
				events, _ := iran.Events(0, 256)
				t.Fatalf("waiting for %s: %v; events=%+v", label, ctx.Err(), events)
			}
		}
	}

	wait(func() bool {
		paths := iran.Snapshot().ActivePaths
		if len(paths) != 2 {
			return false
		}
		for _, path := range paths {
			if path.Info.State != session.PathStateUp || path.Info.LastProbeAckedAt.IsZero() {
				return false
			}
		}
		return true
	}, "two confirmed paths")
	iran.StartHealthMonitor(ctx)

	var seq uint64
	waitAdvice := func(carrier, code string) PathEvent {
		t.Helper()
		var found PathEvent
		wait(func() bool {
			events, _ := iran.Events(seq, 256)
			for _, event := range events {
				if event.Type == EventRouteObservation && event.Carrier == carrier && event.State == code {
					found = event
					return true
				}
			}
			return false
		}, carrier+" "+code)
		seq = found.Seq
		t.Logf("OBSERVED decision=%s carrier=%s live_carrier=%s live_matches=%t challenger_present=%t reason=%q",
			found.State, found.Carrier, strings.SplitN(found.FromPathID, ":", 2)[0], found.FromPathID == found.ToPathID, found.ChallengerPathID != "", found.Reason)
		return found
	}

	waitAdvice(transport.CarrierTCPTLS, "initial_path")
	if got := iran.RouterSnapshot().LastDecision; !got.DecidedAt.IsZero() {
		t.Fatalf("observation changed live routing: %+v", got)
	}
	verifyEchoRoundTrip(t, ingress.Addr().String(), "before-outage")
	stopPrimary()
	waitAdvice(transport.CarrierWSS, "current_unavailable")
	verifyEchoRoundTrip(t, ingress.Addr().String(), "while-primary-unavailable")
	live := iran.RouterSnapshot().LastDecision

	for i := 0; i < 2; i++ {
		stop := startPrimary()
		held := waitAdvice(transport.CarrierWSS, "hold")
		if held.ChallengerPathID == "" {
			t.Fatal("held decision omitted challenger")
		}
		stop()
		waitAdvice(transport.CarrierWSS, "retain")
	}
	startPrimary()
	held := waitAdvice(transport.CarrierWSS, "hold")
	recovered := waitAdvice(transport.CarrierTCPTLS, "stable_improvement")
	t.Logf("OBSERVED uninterrupted_hold_ms=%d", recovered.Timestamp.Sub(held.Timestamp).Milliseconds())
	if recovered.Timestamp.Sub(held.Timestamp) < pol.Recovery.WarmupDuration {
		t.Fatalf("recommendation returned before stability window: held=%s recovered=%s", held.Timestamp, recovered.Timestamp)
	}
	if got := iran.RouterSnapshot().LastDecision; !reflect.DeepEqual(got, live) {
		t.Fatalf("advisory recovery changed the live decision: got %+v, want %+v", got, live)
	}
	verifyEchoRoundTrip(t, ingress.Addr().String(), "after-stable-recovery")

	events, _ := iran.Events(0, 256)
	var carriers []string
	for _, event := range events {
		if event.Type != EventRouteObservation || event.Carrier == "" {
			continue
		}
		if len(carriers) == 0 || carriers[len(carriers)-1] != event.Carrier {
			carriers = append(carriers, event.Carrier)
		}
	}
	want := []string{transport.CarrierTCPTLS, transport.CarrierWSS, transport.CarrierTCPTLS}
	if !reflect.DeepEqual(carriers, want) {
		t.Fatalf("unexpected recommendation transitions: %v, want %v", carriers, want)
	}
}

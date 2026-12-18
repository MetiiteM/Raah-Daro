package core

import (
	"context"
	"testing"
	"time"

	"raah-daro/internal/policy"
	"raah-daro/internal/session"
	"raah-daro/internal/transport"
)

func TestFallbackControllerHysteresis(t *testing.T) {
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	fc := NewFallbackController(FallbackConfig{
		Enabled:         true,
		FailThreshold:   3,
		RecoveryHold:    30 * time.Second,
		BackupEndpoints: []string{"wss://cdn.example.com:443/ws"},
	})
	fc.nowFn = func() time.Time { return now }

	// 2 failures should not trigger fallback yet.
	if st, sw := fc.ObservePrimary(false); st != FallbackStatePrimary || sw {
		t.Fatalf("unexpected early switch: %s %v", st, sw)
	}
	if st, sw := fc.ObservePrimary(false); st != FallbackStatePrimary || sw {
		t.Fatalf("unexpected early switch on 2nd fail: %s %v", st, sw)
	}
	// 3rd consecutive failure switches to CDN_FALLBACK.
	if st, sw := fc.ObservePrimary(false); st != FallbackStateCDNRelay || !sw {
		t.Fatalf("expected switch to CDN_FALLBACK, got %s %v", st, sw)
	}

	// Single healthy probe starts recovery timer without flapping back immediately.
	if st, sw := fc.ObservePrimary(true); st != FallbackStateCDNRelay || sw {
		t.Fatalf("expected hold during recovery, got %s %v", st, sw)
	}
	now = now.Add(31 * time.Second)
	if st, sw := fc.ObservePrimary(true); st != FallbackStatePrimary || !sw {
		t.Fatalf("expected failback to PRIMARY after hold, got %s %v", st, sw)
	}
}

func TestFallbackHealthRunsWithoutStatusReaders(t *testing.T) {
	pol := policy.DefaultPolicyConfig()
	pol.Fallback = policy.FallbackPolicy{
		Enabled: true, FailThreshold: 2, BackupEndpoints: []string{"wss://example.invalid/ws"},
	}
	backup := pol.Transports[transport.CarrierWSS]
	backup.Enabled = true
	backup.EligibleFor.RealTraffic = true
	pol.Transports[transport.CarrierWSS] = backup
	cfg := DefaultManagerConfig()
	cfg.Policy = &pol

	primary, peer, cleanup := setupPairedManagers(t, cfg, cfg)
	defer cleanup()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer func() {
		cancel()
		primary.Wait()
		peer.Wait()
	}()

	listener, err := peer.StartListener(ctx, "wss://127.0.0.1:0/ws")
	if err != nil {
		t.Fatal(err)
	}
	if err := primary.StartConnector(ctx, "wss://"+listener.Addr().String()+"/ws"); err != nil {
		t.Fatal(err)
	}
	if err := primary.WaitForPath(ctx); err != nil {
		t.Fatal(err)
	}
	paths := primary.Snapshot().ActivePaths
	if len(paths) == 0 || paths[0].Info.Carrier != transport.CarrierWSS ||
		paths[0].Info.State != session.PathStateUp {
		t.Fatalf("expected live backup before starting monitor: %+v", paths)
	}

	for i := 0; i < 20; i++ {
		if state, _ := primary.FallbackSnapshot(); state != FallbackStatePrimary {
			t.Fatalf("status read advanced fallback counter: %s", state)
		}
	}
	primary.StartHealthMonitor(ctx)
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for primary.fallbackCtl.State() != FallbackStateCDNRelay {
		select {
		case <-ctx.Done():
			t.Fatal("monitor failed to detect absent primary independently of status reads")
		case <-ticker.C:
		}
	}
}

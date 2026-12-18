package router

import (
	"errors"
	"testing"
	"time"

	"raah-daro/internal/policy"
	"raah-daro/internal/session"
	"raah-daro/internal/transport"
)

func mkCand(pathID, carrier string, state session.PathState, score float64, rtt time.Duration, target string) Candidate {
	return Candidate{
		Info: session.PathInfo{
			PathID:  pathID,
			Carrier: carrier,
			State:   state,
			Score:   score,
			EWMARTT: rtt,
		},
		TargetAddr: target,
	}
}

func makeDualCarrierPolicyAndReg(wssRealTraffic, wssLB bool) (policy.PolicyConfig, *transport.Registry) {
	pol := policy.DefaultPolicyConfig()
	pol.Hysteresis.MinHoldTime = 8 * time.Second
	pol.Hysteresis.SwitchMargin = 8.0
	pol.Hysteresis.SustainDuration = 2 * time.Second
	pol.Recovery.WarmupDuration = 10 * time.Second
	pol.Recovery.InitialWeightFactor = 0.25

	wss := pol.Transports[transport.CarrierWSS]
	wss.Enabled = wssRealTraffic
	wss.EligibleFor = transport.EligibleScopes{
		HealthCheck:   wssRealTraffic,
		RealTraffic:   wssRealTraffic,
		LoadBalancing: wssLB,
	}
	pol.Transports[transport.CarrierWSS] = wss

	reg := transport.NewRegistry()
	_ = reg.SetOwnerSpec(pol.Transports[transport.CarrierTCPTLS])
	_ = reg.SetOwnerSpec(wss)
	return pol, reg
}

func TestRouterHysteresisPreventsFlapping(t *testing.T) {
	pol, reg := makeDualCarrierPolicyAndReg(true, true)
	r := New()
	t0 := time.Date(2026, 11, 9, 14, 0, 0, 0, time.UTC)

	cA := mkCand("tcp-tls:n1:a", transport.CarrierTCPTLS, session.PathStateUp, 92, 10*time.Millisecond, "10.0.0.1:9091")
	cB := mkCand("wss-tls:n1:b", transport.CarrierWSS, session.PathStateUp, 86, 20*time.Millisecond, "10.0.0.2:9443")

	d, err := r.Select([]Candidate{cA, cB}, pol, reg, t0)
	if err != nil {
		t.Fatalf("Select baseline: %v", err)
	}
	if d.SelectedPathID != cA.Info.PathID {
		t.Fatalf("expected initial best path A, got %s", d.SelectedPathID)
	}

	// Oscillating noisy challenger within SwitchMargin (B=96 vs A=90, lead 6 < M=8) -> zero switches!
	for step := 1; step <= 10; step++ {
		ts := t0.Add(time.Duration(step) * time.Second)
		if step%2 == 1 {
			cA.Info.Score, cB.Info.Score = 90, 96
		} else {
			cA.Info.Score, cB.Info.Score = 94, 92
		}
		d, err = r.Select([]Candidate{cA, cB}, pol, reg, ts)
		if err != nil {
			t.Fatalf("Select step %d: %v", step, err)
		}
		if d.SelectedPathID != cA.Info.PathID {
			t.Fatalf("flapped on step %d: switched to %s inside margin M!", step, d.SelectedPathID)
		}
	}

	// Strong challenger (B=99 vs A=80 -> lead 19 >= M=8), but only for 1s (< D=2s), then drops back -> MUST NOT flap!
	cA.Info.Score, cB.Info.Score = 80, 99
	d, _ = r.Select([]Candidate{cA, cB}, pol, reg, t0.Add(11*time.Second))
	if d.SelectedPathID != cA.Info.PathID {
		t.Fatal("switched immediately before SustainDuration D!")
	}
	cA.Info.Score, cB.Info.Score = 95, 80
	d, _ = r.Select([]Candidate{cA, cB}, pol, reg, t0.Add(12*time.Second))
	if d.SelectedPathID != cA.Info.PathID {
		t.Fatal("did not hold cleanly when spike subsided")
	}

	// Persistent superior challenger >= M=8 for full SustainDuration D=2s AFTER MinHoldTime R=8s -> switches once!
	cA.Info.Score, cB.Info.Score = 70, 98
	d, _ = r.Select([]Candidate{cA, cB}, pol, reg, t0.Add(13*time.Second))
	if d.SelectedPathID != cA.Info.PathID {
		t.Fatal("switched prematurely at challenger start")
	}
	d, _ = r.Select([]Candidate{cA, cB}, pol, reg, t0.Add(15500*time.Millisecond))
	if d.SelectedPathID != cB.Info.PathID || !d.Switched {
		t.Fatalf("expected clean hysteresis switch to B after sustain D=2s, got path=%s switched=%v (%s)",
			d.SelectedPathID, d.Switched, d.Reason)
	}
}

func TestRouterImmediateFailoverOnOneWayStalledDownAndOwnerEligibility(t *testing.T) {
	pol, reg := makeDualCarrierPolicyAndReg(true, true)
	r := New()
	t0 := time.Date(2026, 11, 9, 14, 10, 0, 0, time.UTC)

	cA := mkCand("tcp-tls:n1:a", transport.CarrierTCPTLS, session.PathStateUp, 95, 10*time.Millisecond, "10.0.0.1:9091")
	cB := mkCand("wss-tls:n1:b", transport.CarrierWSS, session.PathStateUp, 85, 30*time.Millisecond, "10.0.0.2:9443")

	_, err := r.Select([]Candidate{cA, cB}, pol, reg, t0)
	if err != nil {
		t.Fatalf("initial Select: %v", err)
	}

	// At t+1s (deep inside MinHoldTime=8s!), path A goes STALLED -> MUST fail over IMMEDIATELY to B!
	cA.Info.State = session.PathStateStalled
	cA.Info.Score = 5
	d, err := r.Select([]Candidate{cA, cB}, pol, reg, t0.Add(1*time.Second))
	if err != nil {
		t.Fatalf("STALLED failover Select: %v", err)
	}
	if d.SelectedPathID != cB.Info.PathID || !d.Switched {
		t.Fatalf("expected immediate STALLED failover to B, got %s (%s)", d.SelectedPathID, d.Reason)
	}

	// Now owner disables real_traffic on wss-tls even though it is UP and carrying traffic:
	// Owner decision MUST NEVER be bypassed! Immediately switch away (say back to a healthy tcp path, or fail closed if none).
	_ = reg.SetOwnerEnabled(transport.CarrierWSS, false)
	_, err = r.Select([]Candidate{cA, cB}, pol, reg, t0.Add(2*time.Second))
	if !errors.Is(err, ErrNoEligiblePath) {
		t.Fatalf("expected ErrNoEligiblePath when A is STALLED and owner disabled B, got %v", err)
	}

	// Make a clean path C on tcp-tls -> immediately selects C, while B stays excluded even at Score=99!
	_ = reg.SetOwnerEnabled(transport.CarrierWSS, true)
	_ = reg.SetOwnerEligibility(transport.CarrierWSS, transport.EligibleScopes{HealthCheck: true, RealTraffic: false})
	cB.Info.Score = 99
	cC := mkCand("tcp-tls:n1:c", transport.CarrierTCPTLS, session.PathStateUp, 60, 40*time.Millisecond, "10.0.0.3:9091")
	d, err = r.Select([]Candidate{cB, cC}, pol, reg, t0.Add(3*time.Second))
	if err != nil {
		t.Fatalf("Select with health-only B + C: %v", err)
	}
	if d.SelectedPathID != cC.Info.PathID {
		t.Fatalf("owner RealTraffic=false on B was bypassed! picked %s instead of %s", d.SelectedPathID, cC.Info.PathID)
	}
}

func TestRouterOwnerPinFailoverOnlyDrainAndWeightedSWRR(t *testing.T) {
	pol, reg := makeDualCarrierPolicyAndReg(true, true)
	r := New()
	t0 := time.Date(2026, 11, 9, 14, 20, 0, 0, time.UTC)

	cTCP := mkCand("tcp-tls:n1:t", transport.CarrierTCPTLS, session.PathStateUp, 98, 5*time.Millisecond, "10.0.0.1:9091")
	cWSS := mkCand("wss-tls:n1:w", transport.CarrierWSS, session.PathStateUp, 72, 40*time.Millisecond, "10.0.0.2:9443")

	// 1. Strict Owner Pin to lower-scoring wss-tls -> MUST pick wss-tls regardless of score gap
	pol.Mode = policy.ModePinned
	pol.PinnedCarrier = transport.CarrierWSS
	pol.PinnedStrict = true
	d, err := r.Select([]Candidate{cTCP, cWSS}, pol, reg, t0)
	if err != nil || d.SelectedPathID != cWSS.Info.PathID {
		t.Fatalf("expected strict pin to choose wss-tls, got d=%+v err=%v", d, err)
	}

	// If pinned target goes ONE_WAY under PinnedStrict=true -> MUST NOT fail over secretly to cTCP!
	cWSS.Info.State = session.PathStateOneWay
	if _, err := r.Select([]Candidate{cTCP, cWSS}, pol, reg, t0.Add(time.Second)); !errors.Is(err, ErrPinnedUnavailable) {
		t.Fatalf("expected ErrPinnedUnavailable under PinnedStrict=true, got %v", err)
	}

	// 2. Drain: restore cWSS UP, remove pin, drain cTCP -> zero new flows on drained cTCP
	cWSS.Info.State = session.PathStateUp
	pol.Mode = policy.ModeQuality
	pol.PinnedCarrier = ""
	pol.PinnedStrict = false
	pol.DrainedPaths = []string{cTCP.Info.PathID}
	d, err = r.Select([]Candidate{cTCP, cWSS}, pol, reg, t0.Add(2*time.Second))
	if err != nil || d.SelectedPathID != cWSS.Info.PathID {
		t.Fatalf("expected drained cTCP excluded and cWSS selected, got d=%+v err=%v", d, err)
	}

	// 3. Weighted per-flow distribution (SWRR):
	// First right after cWSS recovers from ONE_WAY (1s into 10s warmup), recFactor=0.325 -> effective weight ~9.75 vs 90 -> ~36:4!
	pol.DrainedPaths = nil
	pol.Mode = policy.ModeWeighted
	cTCP.Info.Score = 90
	cWSS.Info.Score = 30
	warmCounts := map[string]int{}
	for i := 0; i < 40; i++ {
		dw, werr := r.Select([]Candidate{cTCP, cWSS}, pol, reg, t0.Add(3*time.Second))
		if werr != nil {
			t.Fatalf("weighted Select during warmup %d: %v", i, werr)
		}
		warmCounts[dw.SelectedPathID]++
	}
	if warmCounts[cWSS.Info.PathID] >= 10 {
		t.Fatalf("expected recovering cWSS to receive reduced share (<10/40) during warmup, got %+v", warmCounts)
	}

	// After recovery WarmupDuration finishes (t0+13s), weights become full 90 vs 30 -> exact 30:10 SWRR split!
	rFull := New()
	counts := map[string]int{}
	for i := 0; i < 40; i++ {
		dw, werr := rFull.Select([]Candidate{cTCP, cWSS}, pol, reg, t0.Add(13*time.Second))
		if werr != nil {
			t.Fatalf("weighted Select %d: %v", i, werr)
		}
		counts[dw.SelectedPathID]++
	}
	if counts[cTCP.Info.PathID] != 30 || counts[cWSS.Info.PathID] != 10 {
		t.Fatalf("expected exact 30:10 SWRR per-flow split once warmed up, got tcp=%d wss=%d",
			counts[cTCP.Info.PathID], counts[cWSS.Info.PathID])
	}

	// 4. FailoverOnly: primary (tcp-tls) strictly beats backup (wss-tls) even if backup scores slightly higher
	pol.Mode = policy.ModeFailoverOnly
	rFO := New()
	cTCP.Info.Score = 82
	cWSS.Info.Score = 96
	d, err = rFO.Select([]Candidate{cTCP, cWSS}, pol, reg, t0)
	if err != nil || d.SelectedPathID != cTCP.Info.PathID {
		t.Fatalf("failover_only should prefer primary tcp-tls while UP, got d=%+v err=%v", d, err)
	}
}

func TestRouterRecoveryWarmupRampAndBouncePrevention(t *testing.T) {
	pol, reg := makeDualCarrierPolicyAndReg(true, true)
	pol.Hysteresis.MinHoldTime = 3 * time.Second
	pol.Hysteresis.SustainDuration = 1 * time.Second
	pol.Recovery.WarmupDuration = 10 * time.Second
	pol.Recovery.InitialWeightFactor = 0.25

	r := New()
	t0 := time.Date(2026, 11, 9, 14, 30, 0, 0, time.UTC)

	cPrimary := mkCand("tcp-tls:n1:p1", transport.CarrierTCPTLS, session.PathStateUp, 95, 5*time.Millisecond, "10.0.0.1:9091")
	cBackup := mkCand("wss-tls:n1:b1", transport.CarrierWSS, session.PathStateUp, 85, 35*time.Millisecond, "10.0.0.2:9443")

	_, _ = r.Select([]Candidate{cPrimary, cBackup}, pol, reg, t0)

	// Primary disconnects completely -> NotifyDisconnected -> failover immediately to backup
	r.NotifyDisconnected(cPrimary.Info.Carrier, "", cPrimary.TargetAddr, cPrimary.Info.PathID, t0.Add(time.Second))
	d, err := r.Select([]Candidate{cBackup}, pol, reg, t0.Add(time.Second))
	if err != nil || d.SelectedPathID != cBackup.Info.PathID {
		t.Fatalf("expected immediate failover to backup: %v", err)
	}

	// Primary reconnects with new SessionID ("p2") at t+2s -> must enter Recovery Warmup (0.25 * 95 = 23.75 < 85)!
	cRecovered := mkCand("tcp-tls:n1:p2", transport.CarrierTCPTLS, session.PathStateUp, 95, 5*time.Millisecond, "10.0.0.1:9091")
	d, err = r.Select([]Candidate{cRecovered, cBackup}, pol, reg, t0.Add(2*time.Second))
	if err != nil {
		t.Fatalf("Select on recovery: %v", err)
	}
	if d.SelectedPathID != cBackup.Info.PathID {
		t.Fatalf("flapped back immediately to just-recovered path! factor=%v eff=%v",
			d.RecoveryFactor, d.EffectiveScore)
	}
	snap := r.Snapshot()
	if f, ok := snap.RecoveringPaths[cRecovered.Info.PathID]; !ok || f >= 0.5 {
		t.Fatalf("expected low initial recovery factor in Snapshot, got %+v", snap.RecoveringPaths)
	}

	// Advance past WarmupDuration (10s -> t+13s) + SustainDuration (1s) -> recovered healthy primary takes back traffic!
	_, _ = r.Select([]Candidate{cRecovered, cBackup}, pol, reg, t0.Add(12*time.Second))
	d, _ = r.Select([]Candidate{cRecovered, cBackup}, pol, reg, t0.Add(13500*time.Millisecond))
	if d.SelectedPathID != cRecovered.Info.PathID || !d.Switched {
		t.Fatalf("expected stabilized recovered primary to win back after warmup+sustain, got %s (%s)",
			d.SelectedPathID, d.Reason)
	}
}

func TestRouterPooledSiblingDistributionAndIsolatedRecovery(t *testing.T) {
	pol, reg := makeDualCarrierPolicyAndReg(false, false)
	pol.Recovery.WarmupDuration = 10 * time.Second
	pol.Recovery.InitialWeightFactor = 0.25

	r := New()
	t0 := time.Date(2026, 11, 11, 15, 0, 0, 0, time.UTC)

	p1 := mkCand("tcp-tls:n1:slot1", transport.CarrierTCPTLS, session.PathStateUp, 95, 10*time.Millisecond, "10.0.0.1:9091")
	p2 := mkCand("tcp-tls:n1:slot2", transport.CarrierTCPTLS, session.PathStateUp, 95, 10*time.Millisecond, "10.0.0.1:9091")
	p3 := mkCand("tcp-tls:n1:slot3", transport.CarrierTCPTLS, session.PathStateUp, 95, 10*time.Millisecond, "10.0.0.1:9091")

	counts := make(map[string]int)
	for i := 0; i < 9; i++ {
		d, err := r.Select([]Candidate{p1, p2, p3}, pol, reg, t0.Add(time.Duration(i)*10*time.Millisecond))
		if err != nil {
			t.Fatalf("Select pooled #%d: %v", i, err)
		}
		if d.Switched {
			t.Fatalf("intra-pool sibling rotation should not mark Switched=true on iter %d (%+v)", i, d)
		}
		counts[d.SelectedPathID]++
	}
	if counts[p1.Info.PathID] != 3 || counts[p2.Info.PathID] != 3 || counts[p3.Info.PathID] != 3 {
		t.Fatalf("expected exact 3/3/3 pooled distribution, got %+v", counts)
	}

	// Disconnect p1 only: healthy established siblings p2 & p3 MUST stay unpenalized (RecFactor == 1.0)!
	r.NotifyDisconnected(transport.CarrierTCPTLS, "", "10.0.0.1:9091", p1.Info.PathID, t0.Add(time.Second))
	dSurvive, err := r.Select([]Candidate{p2, p3}, pol, reg, t0.Add(time.Second))
	if err != nil {
		t.Fatalf("Select survivors: %v", err)
	}
	if dSurvive.RecoveryFactor < 0.999 {
		t.Fatalf("expected healthy pooled survivor to remain unpenalized, got factor=%v", dSurvive.RecoveryFactor)
	}

	// New replacement p4 arrives -> only p4 enters warmup while p2 & p3 stay full score!
	p4 := mkCand("tcp-tls:n1:slot4", transport.CarrierTCPTLS, session.PathStateUp, 95, 10*time.Millisecond, "10.0.0.1:9091")
	_, err = r.Select([]Candidate{p2, p3, p4}, pol, reg, t0.Add(1500*time.Millisecond))
	if err != nil {
		t.Fatalf("Select with p4 recovery: %v", err)
	}
	snap := r.Snapshot()
	if f, ok := snap.RecoveringPaths[p4.Info.PathID]; !ok || f >= 0.5 {
		t.Fatalf("expected only new replacement p4 in warmup, got RecoveringPaths=%+v", snap.RecoveringPaths)
	}
	if _, penalized := snap.RecoveringPaths[p2.Info.PathID]; penalized {
		t.Fatalf("pooled sibling p2 should NOT be in warmup: %+v", snap.RecoveringPaths)
	}
	if _, penalized := snap.RecoveringPaths[p3.Info.PathID]; penalized {
		t.Fatalf("pooled sibling p3 should NOT be in warmup: %+v", snap.RecoveringPaths)
	}
}

func TestPreviewDoesNotAdvanceLiveRoutingState(t *testing.T) {
	pol, reg := makeDualCarrierPolicyAndReg(true, true)
	r := New()
	now := time.Now()
	path := mkCand("primary", transport.CarrierTCPTLS, session.PathStateUp, 90, 10*time.Millisecond, "192.0.2.2:9091")
	candidates := []Candidate{path}
	for i := 0; i < 3; i++ {
		decision, err := r.Preview(candidates, pol, reg, now)
		if err != nil || decision.SelectedPathID != path.Info.PathID {
			t.Fatalf("preview %d: %+v, %v", i, decision, err)
		}
	}
	if snap := r.Snapshot(); snap.ActivePathID != "" || !snap.LastDecision.DecidedAt.IsZero() || len(r.establishedPaths) != 0 {
		t.Fatalf("preview advanced live state: %+v", snap)
	}
	if selected, err := r.Select(candidates, pol, reg, now); err != nil || selected.SelectedPathID != path.Info.PathID {
		t.Fatalf("real selection: %+v, %v", selected, err)
	}
}

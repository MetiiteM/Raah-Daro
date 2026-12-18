package router

import (
	"strings"
	"testing"
	"time"

	"raah-daro/internal/policy"
	"raah-daro/internal/session"
	"raah-daro/internal/transport"
)

func TestObserverRejectsUnverifiedPathsAndRespectsOwnerPolicy(t *testing.T) {
	pol, reg := makeDualCarrierPolicyAndReg(true, true)
	now := time.Now()
	primary := observerCandidate("primary", transport.CarrierTCPTLS, now)
	backup := observerCandidate("backup", transport.CarrierWSS, now)
	primary.Info.LastProbeAckedAt = now.Add(-10 * time.Second)
	var observer Observer

	choice := observer.Observe([]Candidate{primary, backup}, pol, reg, now)
	if choice.PathID != "backup" {
		t.Fatalf("stale primary was not rejected: %+v", choice)
	}

	pol.Mode = policy.ModePinned
	pol.PinnedPathID = "primary"
	pol.PinnedStrict = true
	choice = observer.Observe([]Candidate{primary, backup}, pol, reg, now)
	if choice.PathID != "" || choice.Code != "strict_pin_unavailable" || !strings.Contains(choice.Reason, "stale") {
		t.Fatalf("strict pin was bypassed: %+v", choice)
	}

	pol.Mode = policy.ModeQuality
	pol.DrainedPaths = []string{"backup"}
	primary.Info.LastProbeAckedAt = time.Time{}
	choice = observer.Observe([]Candidate{primary, backup}, pol, reg, now)
	if choice.PathID != "" || !strings.Contains(choice.Reason, "probe evidence") || !strings.Contains(choice.Reason, "drained") {
		t.Fatalf("missing evidence or drain was ignored: %+v", choice)
	}
}

func TestObserverRejectsOneWayAndWaitsForContinuousRecovery(t *testing.T) {
	pol, reg := makeDualCarrierPolicyAndReg(true, true)
	pol.Recovery.WarmupDuration = 3 * time.Second
	pol.Hysteresis.MinHoldTime = time.Second
	now := time.Now()
	var observer Observer

	sample := func(after time.Duration, state session.PathState) RouteObservation {
		at := now.Add(after)
		primary := observerCandidate("primary", transport.CarrierTCPTLS, at)
		primary.Info.State = state
		if state == session.PathStateOneWay {
			primary.Info.OneWayDirection = "outbound"
		}
		return observer.Observe([]Candidate{primary, observerCandidate("backup", transport.CarrierWSS, at)}, pol, reg, at)
	}

	if choice := sample(0, session.PathStateUp); choice.PathID != "primary" {
		t.Fatalf("initial recommendation: %+v", choice)
	}
	if choice := sample(time.Second, session.PathStateOneWay); choice.PathID != "backup" ||
		choice.Code != "current_unavailable" || !strings.Contains(choice.Reason, "outbound") {
		t.Fatalf("did not fail over immediately on directional failure: %+v", choice)
	}
	if choice := sample(2*time.Second, session.PathStateUp); choice.Code != "hold" || choice.Challenger != "primary" {
		t.Fatalf("recovery was not held: %+v", choice)
	}
	if choice := sample(3*time.Second, session.PathStateDown); choice.Challenger != "" {
		t.Fatalf("a failed challenger remained eligible: %+v", choice)
	}
	if choice := sample(4*time.Second, session.PathStateUp); choice.PathID != "backup" || choice.Code != "hold" {
		t.Fatalf("recovery did not restart: %+v", choice)
	}
	if choice := sample(6*time.Second, session.PathStateUp); choice.PathID != "backup" {
		t.Fatalf("brief flaps accumulated into a recovery: %+v", choice)
	}
	if choice := sample(7*time.Second, session.PathStateUp); choice.PathID != "primary" || choice.Code != "stable_improvement" {
		t.Fatalf("stable primary not recommended: %+v", choice)
	}
}

func observerCandidate(id, carrier string, now time.Time) Candidate {
	c := mkCand(id, carrier, session.PathStateUp, 85, 20*time.Millisecond, "")
	c.Info.HealthSampledAt = now
	c.Info.LastProbeReceivedAt = now
	c.Info.LastProbeAckedAt = now
	c.Info.AdaptiveHeartbeat = time.Second
	c.Info.AdaptiveDeadAfter = 6 * time.Second
	return c
}

func TestObserverResetsStabilityAfterMissedSamples(t *testing.T) {
	pol, reg := makeDualCarrierPolicyAndReg(true, true)
	now := time.Now()
	var observer Observer
	observer.Observe([]Candidate{observerCandidate("backup", transport.CarrierWSS, now)}, pol, reg, now)
	for _, offset := range []time.Duration{time.Second, 30 * time.Second} {
		at := now.Add(offset)
		got := observer.Observe([]Candidate{
			observerCandidate("primary", transport.CarrierTCPTLS, at),
			observerCandidate("backup", transport.CarrierWSS, at),
		}, pol, reg, at)
		if got.PathID != "backup" || got.Code != "hold" {
			t.Fatalf("gap in measurements counted as stable time: %+v", got)
		}
	}
}

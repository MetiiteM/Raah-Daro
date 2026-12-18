package router

import (
	"slices"
	"strings"
	"testing"
	"time"

	"raah-daro/internal/policy"
	"raah-daro/internal/session"
	"raah-daro/internal/transport"
)

func TestHybridFailoverAndConfirmedReturn(t *testing.T) {
	pol, reg := makeDualCarrierPolicyAndReg(true, false)
	pol.Mode = policy.ModeHybrid
	pol.Hysteresis.MinHoldTime = 2 * time.Second
	pol.Hysteresis.SustainDuration = time.Second
	pol.Recovery.WarmupDuration = 6 * time.Second
	start := time.Now()
	r := New()

	selectPath := func(offset time.Duration, primaryState, backupState session.PathState, healthySince time.Duration, evidenceStale bool) Decision {
		t.Helper()
		now := start.Add(offset)
		primary := observerCandidate("primary", transport.CarrierTCPTLS, now)
		primary.Info.State = primaryState
		primary.Info.ConfirmedUpSince = start.Add(healthySince)
		if evidenceStale {
			primary.Info.LastProbeAckedAt = now.Add(-8 * time.Second)
		}
		backup := observerCandidate("backup", transport.CarrierWSS, now)
		backup.Info.State = backupState
		decision, err := r.Select([]Candidate{primary, backup}, pol, reg, now)
		if err != nil {
			t.Fatal(err)
		}
		return decision
	}
	if got := selectPath(0, session.PathStateUp, session.PathStateUp, 0, false); got.SelectedPathID != "primary" {
		t.Fatalf("startup should use primary immediately: %+v", got)
	}
	if got := selectPath(time.Second, session.PathStateOneWay, session.PathStateUp, 0, false); got.SelectedPathID != "backup" {
		t.Fatalf("hard failure did not use backup immediately: %+v", got)
	}
	if got := selectPath(4*time.Second, session.PathStateUp, session.PathStateUp, 4*time.Second, false); got.SelectedPathID != "backup" ||
		!strings.Contains(got.Reason, "hybrid recovery hold") || !slices.Equal(got.OrderedIDs, []string{"backup", "primary"}) {
		t.Fatalf("return was not held or the alternate was lost: %+v", got)
	}
	if got := selectPath(10*time.Second, session.PathStateUp, session.PathStateUp, 4*time.Second, true); got.SelectedPathID != "backup" {
		t.Fatalf("stale evidence allowed return: %+v", got)
	}
	if got := selectPath(11*time.Second, session.PathStateUp, session.PathStateUp, 11*time.Second, false); got.SelectedPathID != "backup" {
		t.Fatalf("new confirmation should restart stability window: %+v", got)
	}
	if got := selectPath(17*time.Second, session.PathStateUp, session.PathStateUp, 11*time.Second, false); got.SelectedPathID != "primary" {
		t.Fatalf("stable primary not chosen: %+v", got)
	}

	selectPath(18*time.Second, session.PathStateDown, session.PathStateUp, 11*time.Second, false)
	if got := selectPath(19*time.Second, session.PathStateUp, session.PathStateDown, 19*time.Second, false); got.SelectedPathID != "primary" {
		t.Fatalf("hold suppressed emergency return when backup failed: %+v", got)
	}
}

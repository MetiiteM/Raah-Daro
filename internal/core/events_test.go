package core

import (
	"testing"
	"time"
)

func TestEventTrackerBoundedAndReachabilityTransitions(t *testing.T) {
	et := newEventTracker(4)
	t0 := time.Now().UTC().Add(-5 * time.Minute)

	// 1. Peer contact transitions to reachable without emitting spurious recovery event on first seen
	et.NotePeerContact(t0, 1, "initial connect")
	r1 := et.Reachability(nil)
	if !r1.HasSeenPeer || !r1.PeerReachable || r1.LastPeerSeenAt == nil || !r1.LastPeerSeenAt.Equal(t0) {
		t.Fatalf("unexpected initial reachability: %+v", r1)
	}

	// 2. Drop last active path -> emits EventAllPathsLost and captures UnreachableSince
	et.NotePathRemoved(t0.Add(time.Minute), 0, "tcp-tls:p1", "tcp-tls", "peer1", "dead timeout")
	r2 := et.Reachability(nil)
	if r2.PeerReachable || r2.UnreachableSince == nil || r2.LastPeerSeenAt == nil {
		t.Fatalf("expected unreachable peer with timestamps, got %+v", r2)
	}
	evs, seq := et.Events(0, 10)
	if len(evs) != 1 || evs[0].Type != EventAllPathsLost || evs[0].Severity != SeverityCritical {
		t.Fatalf("expected 1 critical all_paths_lost event, got %+v", evs)
	}

	// 3. Peer recovers -> emits EventPathsRecovered
	t1 := t0.Add(2 * time.Minute)
	et.NotePeerContact(t1, 1, "recovered via wss-tls")
	r3 := et.Reachability(nil)
	if !r3.PeerReachable || r3.UnreachableSince != nil {
		t.Fatalf("expected peer recovered, got %+v", r3)
	}
	evsAfter, seq2 := et.Events(seq, 10)
	if len(evsAfter) != 1 || evsAfter[0].Type != EventPathsRecovered {
		t.Fatalf("expected EventPathsRecovered, got %+v", evsAfter)
	}

	// 4. Route switches and bounded ring buffer cap (maxEvents=4)
	et.NoteRouteDecision("path-A", "tcp-tls", "initial") // establishes baseline (no switch event yet)
	et.NoteRouteDecision("path-B", "wss-tls", "quality failover")
	et.NoteRouteDecision("path-B", "wss-tls", "same path") // duplicate suppressed
	et.NoteRouteDecision("path-C", "tcp-tls", "recovered")
	et.NoteRouteDecision("path-D", "wss-tls", "manual pin")

	bounded, finalSeq := et.Events(0, 10)
	if len(bounded) != 4 {
		t.Fatalf("expected ring buffer capped at 4 events, got %d", len(bounded))
	}
	if bounded[0].Seq != finalSeq-3 || bounded[len(bounded)-1].ToPathID != "path-D" {
		t.Fatalf("unexpected bounded ring contents (seq2=%d finalSeq=%d): %+v", seq2, finalSeq, bounded)
	}
}

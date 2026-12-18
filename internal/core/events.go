package core

import (
	"sync"
	"time"
)

const (
	// DefaultMaxEvents caps the bounded in-memory event ring buffer per PathManager.
	DefaultMaxEvents = 256

	EventPathUP           = "path_up"
	EventPathDown         = "path_down"
	EventPathHealth       = "path_health"
	EventRouteSwitch      = "route_switch"
	EventRouteObservation = "route_observation"
	EventAllPathsLost     = "all_paths_lost"
	EventPathsRecovered   = "paths_recovered"

	SeverityInfo     = "info"
	SeverityWarn     = "warn"
	SeverityCritical = "critical"
)

// PathEvent records a tunnel topology, health transition, failover, or reachability event.
type PathEvent struct {
	Seq              uint64     `json:"seq"`
	Timestamp        time.Time  `json:"timestamp"`
	Type             string     `json:"type"`
	Severity         string     `json:"severity"`
	PathID           string     `json:"path_id,omitempty"`
	Carrier          string     `json:"carrier,omitempty"`
	RemoteNodeID     string     `json:"remote_node_id,omitempty"`
	State            string     `json:"state,omitempty"`
	FromPathID       string     `json:"from_path_id,omitempty"`
	ChallengerPathID string     `json:"challenger_path_id,omitempty"`
	ToPathID         string     `json:"to_path_id,omitempty"`
	Reason           string     `json:"reason,omitempty"`
	Message          string     `json:"message"`
	LastPeerSeenAt   *time.Time `json:"last_peer_seen_at,omitempty"`
}

// PeerReachability summarizes remote peer connectivity and last confirmed contact timestamp.
type PeerReachability struct {
	HasSeenPeer      bool       `json:"has_seen_peer"`
	PeerReachable    bool       `json:"peer_reachable"`
	LastPeerSeenAt   *time.Time `json:"last_peer_seen_at,omitempty"`
	UnreachableSince *time.Time `json:"unreachable_since,omitempty"`
	LatestEventSeq   uint64     `json:"latest_event_seq"`
}

type eventTracker struct {
	mu               sync.Mutex
	maxEvents        int
	nextSeq          uint64
	events           []PathEvent
	hasSeenPeer      bool
	peerReachable    bool
	lastPeerSeenAt   time.Time
	unreachableSince time.Time
	lastSelectedPath string
}

func newEventTracker(maxEvents int) *eventTracker {
	if maxEvents <= 0 {
		maxEvents = DefaultMaxEvents
	}
	return &eventTracker{
		maxEvents: maxEvents,
		events:    make([]PathEvent, 0, maxEvents),
	}
}

func (et *eventTracker) recordLocked(ev PathEvent) {
	et.nextSeq++
	ev.Seq = et.nextSeq
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}
	if ev.Severity == "" {
		ev.Severity = SeverityInfo
	}
	if len(et.events) >= et.maxEvents {
		copy(et.events, et.events[1:])
		et.events[len(et.events)-1] = ev
		return
	}
	et.events = append(et.events, ev)
}

func (et *eventTracker) Record(ev PathEvent) uint64 {
	et.mu.Lock()
	defer et.mu.Unlock()
	et.recordLocked(ev)
	return et.nextSeq
}

func (et *eventTracker) NotePeerContact(seenAt time.Time, activeCount int, recoverMsg string) {
	if seenAt.IsZero() {
		seenAt = time.Now().UTC()
	}
	et.mu.Lock()
	defer et.mu.Unlock()

	wasDown := et.hasSeenPeer && !et.peerReachable
	et.hasSeenPeer = true
	if seenAt.After(et.lastPeerSeenAt) {
		et.lastPeerSeenAt = seenAt
	}
	if activeCount > 0 {
		downSince := et.unreachableSince
		et.peerReachable = true
		et.unreachableSince = time.Time{}
		if wasDown {
			reason := ""
			if !downSince.IsZero() {
				reason = "downtime=" + time.Since(downSince).Round(time.Second).String()
			}
			lastSeen := et.lastPeerSeenAt
			et.recordLocked(PathEvent{
				Timestamp:      time.Now().UTC(),
				Type:           EventPathsRecovered,
				Severity:       SeverityInfo,
				Reason:         reason,
				Message:        recoverMsg,
				LastPeerSeenAt: &lastSeen,
			})
		}
	}
}

func (et *eventTracker) NotePathRemoved(lastSeenAt time.Time, remaining int, pathID, carrier, remoteNodeID, reason string) {
	now := time.Now().UTC()
	et.mu.Lock()
	defer et.mu.Unlock()

	if !lastSeenAt.IsZero() && lastSeenAt.After(et.lastPeerSeenAt) {
		et.lastPeerSeenAt = lastSeenAt
	}
	if et.hasSeenPeer && remaining == 0 && et.peerReachable {
		et.peerReachable = false
		et.unreachableSince = now
		var lastSeenPtr *time.Time
		if !et.lastPeerSeenAt.IsZero() {
			ls := et.lastPeerSeenAt
			lastSeenPtr = &ls
		}
		et.recordLocked(PathEvent{
			Timestamp:      now,
			Type:           EventAllPathsLost,
			Severity:       SeverityCritical,
			PathID:         pathID,
			Carrier:        carrier,
			RemoteNodeID:   remoteNodeID,
			Reason:         reason,
			Message:        "all tunnel paths to remote peer are disconnected",
			LastPeerSeenAt: lastSeenPtr,
		})
	}
}

func (et *eventTracker) NoteRouteDecision(selectedPathID, carrier, reason string) {
	if selectedPathID == "" {
		return
	}
	et.mu.Lock()
	defer et.mu.Unlock()

	prev := et.lastSelectedPath
	if prev == selectedPathID {
		return
	}
	et.lastSelectedPath = selectedPathID
	if prev == "" {
		return
	}
	et.recordLocked(PathEvent{
		Timestamp:  time.Now().UTC(),
		Type:       EventRouteSwitch,
		Severity:   SeverityWarn,
		PathID:     selectedPathID,
		Carrier:    carrier,
		FromPathID: prev,
		ToPathID:   selectedPathID,
		Reason:     reason,
		Message:    "active route switched",
	})
}

func (et *eventTracker) Reachability(activePaths []PathSnapshot) PeerReachability {
	var latestFromLive time.Time
	for _, p := range activePaths {
		if p.Info.LastSeen.After(latestFromLive) {
			latestFromLive = p.Info.LastSeen
		}
	}

	et.mu.Lock()
	defer et.mu.Unlock()

	if len(activePaths) > 0 {
		et.hasSeenPeer = true
		et.peerReachable = true
		et.unreachableSince = time.Time{}
		if latestFromLive.After(et.lastPeerSeenAt) {
			et.lastPeerSeenAt = latestFromLive
		}
	}

	out := PeerReachability{
		HasSeenPeer:    et.hasSeenPeer,
		PeerReachable:  et.peerReachable,
		LatestEventSeq: et.nextSeq,
	}
	if !et.lastPeerSeenAt.IsZero() {
		t := et.lastPeerSeenAt
		out.LastPeerSeenAt = &t
	}
	if !et.peerReachable && !et.unreachableSince.IsZero() {
		t := et.unreachableSince
		out.UnreachableSince = &t
	}
	return out
}

func (et *eventTracker) Events(sinceSeq uint64, limit int) ([]PathEvent, uint64) {
	if limit <= 0 {
		limit = DefaultMaxEvents
	}

	et.mu.Lock()
	defer et.mu.Unlock()

	matched := make([]PathEvent, 0, len(et.events))
	for _, ev := range et.events {
		if ev.Seq > sinceSeq {
			matched = append(matched, ev)
		}
	}
	if len(matched) > limit {
		matched = matched[len(matched)-limit:]
	}
	return matched, et.nextSeq
}

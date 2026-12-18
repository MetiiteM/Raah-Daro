package core

import "time"

// observeRoutes is called only by the manager health loop. It previews the next
// legacy choice over the same candidates and records the advisory result.
func (pm *PathManager) observeRoutes() {
	pm.mu.RLock()
	candidates, _ := pm.snapshotCandidatesLocked()
	pol := pm.policyConfigLocked().WithDefaults()
	pm.mu.RUnlock()

	// Give both selectors the same owner settings even if the registry
	// is updated by an operator while decisions are being computed.
	for _, entry := range pm.reg.List() {
		pol.Transports[entry.Spec.Name] = entry.Spec
	}

	now := time.Now().UTC()
	live, _ := pm.router.Preview(candidates, pol, nil, now)
	advice := pm.observer.Observe(candidates, pol, nil, now)
	if advice == pm.lastObservation && live.SelectedPathID == pm.lastObservedLivePath {
		return
	}

	pm.lastObservation = advice
	pm.lastObservedLivePath = live.SelectedPathID
	pm.events.Record(PathEvent{
		Timestamp:        now,
		Type:             EventRouteObservation,
		Carrier:          advice.Carrier,
		State:            advice.Code,
		FromPathID:       live.SelectedPathID,
		ToPathID:         advice.PathID,
		ChallengerPathID: advice.Challenger,
		Reason:           advice.Reason,
		Message:          "advisory routing decision",
	})
	pm.cfg.Logf("[Route Observation] live_next=%q proposed=%q challenger=%q decision=%s reason=%q",
		live.SelectedPathID, advice.PathID, advice.Challenger, advice.Code, advice.Reason)
}

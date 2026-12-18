package router

import (
	"fmt"
	"maps"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"raah-daro/internal/policy"
	"raah-daro/internal/session"
	"raah-daro/internal/transport"
)

// Router enforces owner-first transport eligibility, per-flow path affinity, anti-flapping hysteresis,
// graceful draining, and conservative warmup for recovering paths.
type Router struct {
	mu sync.Mutex

	activePathID    string
	activeCarrier   string
	lastSwitchAt    time.Time
	challengerID    string
	challengerSince time.Time
	lastDecision    Decision

	wasUnhealthyLink map[string]int
	wasUnhealthyPath map[string]bool
	establishedPaths map[string]bool
	recoveryStart    map[string]time.Time
	wrrCredits       map[string]float64
	lastRecFactor    map[string]float64
	poolRR           map[string]int
}

// New constructs a Phase 3 per-flow policy router.
func New() *Router {
	return &Router{
		wasUnhealthyLink: make(map[string]int),
		wasUnhealthyPath: make(map[string]bool),
		establishedPaths: make(map[string]bool),
		recoveryStart:    make(map[string]time.Time),
		wrrCredits:       make(map[string]float64),
		lastRecFactor:    make(map[string]float64),
		poolRR:           make(map[string]int),
	}
}

func logicalLinkKey(carrier, remoteNodeID, targetAddr, pathID string) string {
	c := strings.ToLower(strings.TrimSpace(carrier))
	if c == "" {
		c = transport.CarrierTCPTLS
	}
	if targetAddr != "" {
		return c + "|out|" + targetAddr
	}
	if remoteNodeID != "" {
		return c + "|in|" + remoteNodeID
	}
	return pathID
}

// NotifyDisconnected informs Router that a path terminated so reconnections over the same
// logical link undergo recovery warmup rather than immediately snapping full traffic back.
func (r *Router) NotifyDisconnected(carrier, remoteNodeID, targetAddr, pathID string, now time.Time) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	key := logicalLinkKey(carrier, remoteNodeID, targetAddr, pathID)

	r.mu.Lock()
	defer r.mu.Unlock()
	r.wasUnhealthyLink[key]++
	delete(r.wasUnhealthyPath, pathID)
	delete(r.establishedPaths, pathID)
	delete(r.recoveryStart, pathID)
	delete(r.wrrCredits, pathID)
	delete(r.lastRecFactor, pathID)
	if r.challengerID == pathID {
		r.challengerID = ""
		r.challengerSince = time.Time{}
	}
	if r.activePathID == pathID {
		// Force immediate re-selection on next flow without holding stale active ID
		r.activePathID = ""
		r.activeCarrier = ""
	}
}

type evaluatedCandidate struct {
	cand              Candidate
	key               string
	spec              transport.TransportSpec
	roleRank          int
	threshRank        int
	stateRank         int
	priority          int
	recoveryFactor    float64
	effectiveScore    float64
	lbEligible        bool
	thresholdExceeded bool
}

func rolePriorityRank(role string) int {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case transport.RolePrimary:
		return 0
	case transport.RoleBackup:
		return 1
	case transport.RoleEmergency:
		return 2
	default:
		return 1
	}
}

// Preview computes the next choice without advancing live per-flow routing state.
func (r *Router) Preview(candidates []Candidate, pol policy.PolicyConfig, reg *transport.Registry, now time.Time) (Decision, error) {
	r.mu.Lock()
	preview := &Router{
		activePathID:     r.activePathID,
		activeCarrier:    r.activeCarrier,
		lastSwitchAt:     r.lastSwitchAt,
		challengerID:     r.challengerID,
		challengerSince:  r.challengerSince,
		wasUnhealthyLink: maps.Clone(r.wasUnhealthyLink),
		wasUnhealthyPath: maps.Clone(r.wasUnhealthyPath),
		establishedPaths: maps.Clone(r.establishedPaths),
		recoveryStart:    maps.Clone(r.recoveryStart),
		wrrCredits:       maps.Clone(r.wrrCredits),
		lastRecFactor:    maps.Clone(r.lastRecFactor),
		poolRR:           maps.Clone(r.poolRR),
	}
	r.mu.Unlock()

	return preview.Select(candidates, pol, reg, now)
}

// Select evaluates current active candidates against owner PolicyConfig and transport Registry,
// returning the chosen path for a new flow plus ordered fallback candidates.
// Per-flow affinity is preserved by callers calling Select once when opening a new stream.
func (r *Router) Select(candidates []Candidate, pol policy.PolicyConfig, reg *transport.Registry, now time.Time) (Decision, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	pol = pol.WithDefaults()

	r.mu.Lock()
	defer r.mu.Unlock()

	livePathSet := make(map[string]struct{}, len(candidates))
	liveRecFactors := make(map[string]float64)
	evaluated := make([]evaluatedCandidate, 0, len(candidates))

	for _, c := range candidates {
		pID := c.Info.PathID
		livePathSet[pID] = struct{}{}
		carrier := strings.ToLower(strings.TrimSpace(c.Info.Carrier))
		if carrier == "" {
			carrier = transport.CarrierTCPTLS
		}
		key := logicalLinkKey(carrier, c.Info.RemoteNodeID, c.TargetAddr, pID)

		// Update recovery tracking from health transitions without penalizing already-healthy pooled siblings
		if c.Info.State != session.PathStateUp {
			r.wasUnhealthyPath[pID] = true
			delete(r.recoveryStart, pID)
		} else {
			if r.wasUnhealthyPath[pID] {
				r.recoveryStart[pID] = now
				delete(r.wasUnhealthyPath, pID)
			} else if !r.establishedPaths[pID] && r.wasUnhealthyLink[key] > 0 {
				r.recoveryStart[pID] = now
				if r.wasUnhealthyLink[key] <= 1 {
					delete(r.wasUnhealthyLink, key)
				} else {
					r.wasUnhealthyLink[key]--
				}
			}
			r.establishedPaths[pID] = true
		}

		recFactor := 1.0
		if recAt, ok := r.recoveryStart[pID]; ok {
			if pol.Recovery.WarmupDuration <= 0 {
				delete(r.recoveryStart, pID)
			} else {
				elapsed := now.Sub(recAt)
				if elapsed >= pol.Recovery.WarmupDuration {
					delete(r.recoveryStart, pID)
					recFactor = 1.0
				} else if elapsed <= 0 {
					recFactor = pol.Recovery.InitialWeightFactor
				} else {
					frac := elapsed.Seconds() / pol.Recovery.WarmupDuration.Seconds()
					recFactor = pol.Recovery.InitialWeightFactor + (1.0-pol.Recovery.InitialWeightFactor)*frac
				}
			}
		}
		if recFactor < 1.0 {
			liveRecFactors[pID] = math.Round(recFactor*1000) / 1000
		}

		// Gate 1: Reject hard unhealthy states & drained paths
		if c.Info.State == session.PathStateDown ||
			c.Info.State == session.PathStateOneWay ||
			c.Info.State == session.PathStateStalled {
			continue
		}
		if pol.IsDrained(c.Info.PathID) {
			continue
		}

		// Gate 2: Owner transport Enabled & RealTraffic eligibility (NEVER bypassed)
		spec, ok := resolveTransportSpec(carrier, reg, pol)
		if !ok || !spec.Enabled || !spec.EligibleFor.RealTraffic {
			continue
		}

		var stateRank int
		switch c.Info.State {
		case session.PathStateUp:
			stateRank = 0
		case session.PathStateDegraded:
			stateRank = 1
		default:
			continue
		}

		threshViolated := false
		if spec.Thresholds.MaxLoss > 0 && c.Info.LossRate > spec.Thresholds.MaxLoss {
			threshViolated = true
		}
		if spec.Thresholds.MaxRTT > 0 && c.Info.EWMARTT > spec.Thresholds.MaxRTT {
			threshViolated = true
		}
		if spec.Thresholds.MinScore > 0 && c.Info.Score > 0 && c.Info.Score < spec.Thresholds.MinScore {
			threshViolated = true
		}
		threshRank := 0
		if threshViolated {
			threshRank = 1
		}

		rRank := 0
		if pol.Mode == policy.ModeFailoverOnly || pol.Mode == policy.ModeHybrid {
			rRank = rolePriorityRank(spec.Role)
		}

		effScore := c.Info.Score * recFactor
		evaluated = append(evaluated, evaluatedCandidate{
			cand:              c,
			key:               key,
			spec:              spec,
			roleRank:          rRank,
			threshRank:        threshRank,
			stateRank:         stateRank,
			priority:          spec.Priority,
			recoveryFactor:    recFactor,
			effectiveScore:    effScore,
			lbEligible:        spec.Enabled && spec.EligibleFor.RealTraffic && spec.EligibleFor.LoadBalancing && stateRank == 0 && !threshViolated,
			thresholdExceeded: threshViolated,
		})
	}
	r.lastRecFactor = liveRecFactors

	// Prune dead WRR credits cleanly so long runs never leak map keys
	for id := range r.wrrCredits {
		if _, alive := livePathSet[id]; !alive {
			delete(r.wrrCredits, id)
		}
	}

	if len(evaluated) == 0 {
		r.activePathID = ""
		r.activeCarrier = ""
		r.challengerID = ""
		r.challengerSince = time.Time{}
		return Decision{}, ErrNoEligiblePath
	}

	// Gate 3: Mode-specific filtering (owner Pinned precedence)
	var pool []evaluatedCandidate
	fallbackPinMsg := ""
	if pol.Mode == policy.ModePinned {
		matched := make([]evaluatedCandidate, 0, len(evaluated))
		for _, ec := range evaluated {
			if pol.PinnedPathID != "" && ec.cand.Info.PathID != pol.PinnedPathID {
				continue
			}
			if pol.PinnedCarrier != "" && !strings.EqualFold(ec.cand.Info.Carrier, pol.PinnedCarrier) {
				continue
			}
			matched = append(matched, ec)
		}
		if len(matched) > 0 {
			pool = matched
		} else if pol.PinnedStrict {
			r.activePathID = ""
			r.activeCarrier = ""
			r.challengerID = ""
			r.challengerSince = time.Time{}
			return Decision{}, ErrPinnedUnavailable
		} else {
			pool = evaluated
			fallbackPinMsg = " (pinned target unavailable; owner allowed fallback)"
		}
	} else {
		pool = evaluated
	}

	// Sort deterministically by tier, quality score, priority, RTT, PathID
	sort.Slice(pool, func(i, j int) bool {
		return evaluatedLess(pool[i], pool[j])
	})

	orderedIDs := make([]string, len(pool))
	for i, ec := range pool {
		orderedIDs[i] = ec.cand.Info.PathID
	}

	// Special handling for Weighted per-flow distribution when 2+ LB-eligible UP paths exist
	if pol.Mode == policy.ModeWeighted {
		lbPool := make([]evaluatedCandidate, 0, len(pool))
		for _, ec := range pool {
			if ec.lbEligible {
				lbPool = append(lbPool, ec)
			}
		}
		if len(lbPool) >= 2 {
			chosen := r.pickWeightedSWRR(lbPool)
			// Reorder OrderedIDs so chosen comes first for OpenDataStream fallback sequence
			orderedWeighted := make([]string, 0, len(pool))
			orderedWeighted = append(orderedWeighted, chosen.cand.Info.PathID)
			for _, id := range orderedIDs {
				if id != chosen.cand.Info.PathID {
					orderedWeighted = append(orderedWeighted, id)
				}
			}

			switched := r.activePathID != "" && r.activePathID != chosen.cand.Info.PathID
			if r.activePathID != chosen.cand.Info.PathID {
				r.activePathID = chosen.cand.Info.PathID
				r.activeCarrier = chosen.cand.Info.Carrier
				r.lastSwitchAt = now
			}
			r.challengerID = ""
			r.challengerSince = time.Time{}

			reason := fmt.Sprintf("weighted per-flow SWRR (score=%.1f factor=%.2f)", chosen.cand.Info.Score, chosen.recoveryFactor)
			dec := Decision{
				SelectedPathID: chosen.cand.Info.PathID,
				Carrier:        chosen.cand.Info.Carrier,
				Mode:           pol.Mode,
				Reason:         reason,
				Switched:       switched,
				EffectiveScore: chosen.effectiveScore,
				RecoveryFactor: chosen.recoveryFactor,
				OrderedIDs:     orderedWeighted,
				DecidedAt:      now,
			}
			r.lastDecision = dec
			return dec, nil
		}
	}

	best := pool[0]
	var curr *evaluatedCandidate
	for i := range pool {
		if pool[i].cand.Info.PathID == r.activePathID {
			curr = &pool[i]
			break
		}
	}

	var chosen evaluatedCandidate
	var reason string
	var switched bool

	switch {
	case curr == nil:
		// Previous path unavailable/drained/disqualified -> immediate selection
		hadPrev := r.activePathID != ""
		chosen = best
		switched = hadPrev
		r.activePathID = chosen.cand.Info.PathID
		r.activeCarrier = chosen.cand.Info.Carrier
		r.lastSwitchAt = now
		r.challengerID = ""
		r.challengerSince = time.Time{}
		if pol.Mode == policy.ModePinned && fallbackPinMsg == "" {
			reason = "owner pin selected"
		} else if hadPrev {
			reason = "immediate failover: prior active path ineligible or unhealthy" + fallbackPinMsg
		} else {
			reason = "initial best eligible path" + fallbackPinMsg
		}

	case best.cand.Info.PathID == curr.cand.Info.PathID:
		chosen = *curr
		r.challengerID = ""
		r.challengerSince = time.Time{}
		reason = "steady on best path" + fallbackPinMsg

	default:
		// Evaluate anti-flapping hysteresis (margin M + sustain D + hold R)
		betterTier := best.roleRank < curr.roleRank ||
			best.threshRank < curr.threshRank ||
			best.stateRank < curr.stateRank
		marginOK := (best.effectiveScore - curr.effectiveScore) >= pol.Hysteresis.SwitchMargin

		if !betterTier && !marginOK {
			// Challenger is not materially better -> stay steady
			chosen = *curr
			r.challengerID = ""
			r.challengerSince = time.Time{}
			reason = fmt.Sprintf("hysteresis hold: lead %.1f < margin %.1f",
				best.effectiveScore-curr.effectiveScore, pol.Hysteresis.SwitchMargin)
		} else {
			if r.challengerID != best.cand.Info.PathID {
				r.challengerID = best.cand.Info.PathID
				r.challengerSince = now
			}
			sustainElapsed := now.Sub(r.challengerSince)
			holdElapsed := now.Sub(r.lastSwitchAt)

			// If active path degraded below UP and ImmediateOnUnhealthy is set, still honor sustain D
			// (avoiding flapping on micro-bursts) OR switch once D & R pass:
			sustainMet := sustainElapsed >= pol.Hysteresis.SustainDuration
			holdMet := holdElapsed >= pol.Hysteresis.MinHoldTime

			if pol.Hysteresis.ImmediateOnUnhealthy && curr.stateRank > best.stateRank && sustainMet {
				holdMet = true
			}

			// Only elective promotion of a primary over a working backup
			// requires continuous confirmation. The unavailable-current
			// branch and ordered stream-open fallback still take effect.
			returningToPrimary := pol.Mode == policy.ModeHybrid &&
				curr.spec.Role != transport.RolePrimary && best.spec.Role == transport.RolePrimary
			info := best.cand.Info
			if returningToPrimary && !primaryReadyForReturn(best, now, pol.Recovery.WarmupDuration) {
				chosen = *curr
				reason = fmt.Sprintf("hybrid recovery hold: primary %s needs %v of continuously confirmed UP health",
					info.PathID, pol.Recovery.WarmupDuration)
			} else if sustainMet && holdMet {
				chosen = best
				switched = true
				r.activePathID = chosen.cand.Info.PathID
				r.activeCarrier = chosen.cand.Info.Carrier
				r.lastSwitchAt = now
				r.challengerID = ""
				r.challengerSince = time.Time{}
				reason = fmt.Sprintf("hysteresis switch after sustain=%s hold=%s (eff=%.1f vs %.1f)%s",
					sustainElapsed.Round(time.Millisecond), holdElapsed.Round(time.Millisecond),
					best.effectiveScore, curr.effectiveScore, fallbackPinMsg)
				if returningToPrimary {
					reason = fmt.Sprintf("hybrid return: primary has continuously confirmed UP health for %v",
						now.Sub(info.ConfirmedUpSince).Round(time.Millisecond))
				}
			} else {
				chosen = *curr
				reason = fmt.Sprintf("hysteresis hold: candidate=%s sustain=%s/%s hold=%s/%s",
					best.cand.Info.PathID,
					sustainElapsed.Round(time.Millisecond), pol.Hysteresis.SustainDuration,
					holdElapsed.Round(time.Millisecond), pol.Hysteresis.MinHoldTime)
			}
		}
	}

	// Pool-aware distribution across healthy, equal-tier sibling connections sharing chosen.key.
	// Skipped under ModeWeighted (handled above by SWRR) or when owner pinned a specific PathID.
	if pol.Mode != policy.ModeWeighted && pol.PinnedPathID == "" && chosen.stateRank == 0 && !chosen.thresholdExceeded && chosen.recoveryFactor >= 0.999 {
		siblings := make([]evaluatedCandidate, 0, 4)
		for _, ec := range pool {
			if ec.key == chosen.key &&
				ec.roleRank == chosen.roleRank &&
				ec.threshRank == chosen.threshRank &&
				ec.stateRank == 0 &&
				!ec.thresholdExceeded &&
				ec.recoveryFactor >= 0.999 &&
				math.Abs(ec.effectiveScore-chosen.effectiveScore) <= 2.0 {
				siblings = append(siblings, ec)
			}
		}
		if len(siblings) > 1 {
			sort.Slice(siblings, func(i, j int) bool {
				return siblings[i].cand.Info.PathID < siblings[j].cand.Info.PathID
			})
			idx := r.poolRR[chosen.key] % len(siblings)
			r.poolRR[chosen.key] = (idx + 1) % len(siblings)
			picked := siblings[idx]
			if picked.cand.Info.PathID != chosen.cand.Info.PathID {
				chosen = picked
				r.activePathID = chosen.cand.Info.PathID
				r.activeCarrier = chosen.cand.Info.Carrier
				if !switched {
					reason = fmt.Sprintf("pooled per-flow rotation (%d/%d on %s)", idx+1, len(siblings), chosen.cand.Info.Carrier)
				}
			}
		}
	}

	// Ensure chosen comes first in OrderedIDs
	if len(orderedIDs) > 0 && orderedIDs[0] != chosen.cand.Info.PathID {
		reordered := make([]string, 0, len(orderedIDs))
		reordered = append(reordered, chosen.cand.Info.PathID)
		for _, id := range orderedIDs {
			if id != chosen.cand.Info.PathID {
				reordered = append(reordered, id)
			}
		}
		orderedIDs = reordered
	}

	dec := Decision{
		SelectedPathID: chosen.cand.Info.PathID,
		Carrier:        chosen.cand.Info.Carrier,
		Mode:           pol.Mode,
		Reason:         reason,
		Switched:       switched,
		EffectiveScore: chosen.effectiveScore,
		RecoveryFactor: chosen.recoveryFactor,
		OrderedIDs:     orderedIDs,
		DecidedAt:      now,
	}
	r.lastDecision = dec
	return dec, nil
}

func primaryReadyForReturn(candidate evaluatedCandidate, now time.Time, hold time.Duration) bool {
	info := candidate.cand.Info
	_, fresh := info.BidirectionalEvidence(now)
	return info.State == session.PathStateUp && !candidate.thresholdExceeded && fresh &&
		!info.ConfirmedUpSince.IsZero() && now.Sub(info.ConfirmedUpSince) >= hold
}

func (r *Router) pickWeightedSWRR(lbPool []evaluatedCandidate) evaluatedCandidate {
	var totalWeight float64
	bestIdx := 0
	bestCredit := -math.MaxFloat64

	for i, ec := range lbPool {
		w := ec.effectiveScore
		if w < 1.0 {
			w = 1.0
		}
		totalWeight += w
		id := ec.cand.Info.PathID
		c := r.wrrCredits[id] + w
		r.wrrCredits[id] = c
		if i == 0 || c > bestCredit {
			bestCredit = c
			bestIdx = i
		}
	}

	chosen := lbPool[bestIdx]
	r.wrrCredits[chosen.cand.Info.PathID] -= totalWeight
	return chosen
}

func resolveTransportSpec(carrier string, reg *transport.Registry, pol policy.PolicyConfig) (transport.TransportSpec, bool) {
	if reg != nil {
		if entry, ok := reg.Get(carrier); ok {
			return entry.Spec, true
		}
	}
	spec, ok := pol.Transports[carrier]
	return spec, ok
}

func evaluatedLess(a, b evaluatedCandidate) bool {
	if a.roleRank != b.roleRank {
		return a.roleRank < b.roleRank
	}
	if a.threshRank != b.threshRank {
		return a.threshRank < b.threshRank
	}
	if a.stateRank != b.stateRank {
		return a.stateRank < b.stateRank
	}
	if math.Abs(a.effectiveScore-b.effectiveScore) > 1e-6 {
		return a.effectiveScore > b.effectiveScore
	}
	if a.priority != b.priority {
		return a.priority < b.priority
	}
	if a.cand.Info.EWMARTT > 0 && b.cand.Info.EWMARTT > 0 && a.cand.Info.EWMARTT != b.cand.Info.EWMARTT {
		return a.cand.Info.EWMARTT < b.cand.Info.EWMARTT
	}
	return a.cand.Info.PathID < b.cand.Info.PathID
}

// Snapshot returns an immutable snapshot of Router's live hysteresis/recovery state.
func (r *Router) Snapshot() StateSnapshot {
	r.mu.Lock()
	defer r.mu.Unlock()

	recCopy := make(map[string]float64, len(r.lastRecFactor))
	for k, v := range r.lastRecFactor {
		recCopy[k] = v
	}
	return StateSnapshot{
		ActivePathID:     r.activePathID,
		ActiveCarrier:    r.activeCarrier,
		LastSwitchAt:     r.lastSwitchAt,
		ChallengerPathID: r.challengerID,
		ChallengerSince:  r.challengerSince,
		LastDecision:     r.lastDecision,
		RecoveringPaths:  recCopy,
	}
}

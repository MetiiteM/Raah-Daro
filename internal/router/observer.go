package router

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"raah-daro/internal/policy"
	"raah-daro/internal/session"
	"raah-daro/internal/transport"
)

// RouteObservation describes a recommendation that has no effect on live routing.
type RouteObservation struct {
	PathID     string
	Carrier    string
	Code       string
	Reason     string
	Challenger string
}

// Observer keeps advisory hysteresis independently of the live per-flow Router.
// Its owner must call Observe serially.
type Observer struct {
	lastSampleAt    time.Time
	pathID          string
	selectedAt      time.Time
	challenger      string
	challengerSince time.Time
}

type observedPath struct {
	role     string
	info     session.PathInfo
	tier     int
	priority int
}

// Observe recommends an eligible, recently confirmed path. A failed current
// recommendation is replaced immediately; elective changes require stability.
func (o *Observer) Observe(candidates []Candidate, pol policy.PolicyConfig, reg *transport.Registry, now time.Time) RouteObservation {
	// The daemon samples once per second. A gap in observations cannot
	// count toward a challenger's stability window.
	if !o.lastSampleAt.IsZero() && (now.Before(o.lastSampleAt) || now.Sub(o.lastSampleAt) > 2*time.Second) {
		o.challenger = ""
	}
	o.lastSampleAt = now
	pol = pol.WithDefaults()
	eligible := make([]observedPath, 0, len(candidates))
	rejected := make(map[string]string, len(candidates))
	pinned := make([]observedPath, 0, 1)
	for _, c := range candidates {
		info := c.Info
		spec, ok := resolveTransportSpec(info.Carrier, reg, pol)
		reason := observationRejection(info, spec, ok, pol, now)
		if reason != "" {
			rejected[info.PathID] = reason
			continue
		}
		path := observedPath{info: info, role: spec.Role, tier: observationTier(info.State, spec.Role, pol.Mode), priority: spec.Priority}
		eligible = append(eligible, path)
		if pol.Mode == policy.ModePinned && (pol.PinnedPathID == info.PathID ||
			pol.PinnedCarrier != "" && strings.EqualFold(pol.PinnedCarrier, info.Carrier)) {
			pinned = append(pinned, path)
		}
	}

	if pol.Mode == policy.ModePinned {
		if len(pinned) > 0 {
			eligible = pinned
		} else if pol.PinnedStrict {
			return o.clear("strict_pin_unavailable", "no eligible path satisfies the strict owner pin"+rejectionSummary(rejected))
		}
	}
	if len(eligible) == 0 {
		return o.clear("no_eligible_path", "no fresh bidirectional path is eligible"+rejectionSummary(rejected))
	}

	slices.SortFunc(eligible, func(a, b observedPath) int {
		return cmp.Or(cmp.Compare(a.tier, b.tier), cmp.Compare(b.info.Score, a.info.Score),
			cmp.Compare(a.priority, b.priority), cmp.Compare(a.info.PathID, b.info.PathID))
	})
	best := eligible[0]
	currentIndex := slices.IndexFunc(eligible, func(p observedPath) bool { return p.info.PathID == o.pathID })
	switch {
	case o.pathID == "":
		return o.selectPath(best, now, "initial_path", fmt.Sprintf("highest-ranked eligible path has recent probes in both directions (health=%s, role=%s)", best.info.State, best.role))
	case currentIndex < 0:
		cause := rejected[o.pathID]
		if cause == "" {
			cause = "path is no longer active or allowed by the owner pin"
		}
		return o.selectPath(best, now, "current_unavailable", fmt.Sprintf("previous recommendation %s rejected: %s", o.pathID, cause))
	}

	current := eligible[currentIndex]
	if best.info.PathID == current.info.PathID ||
		(best.tier == current.tier && best.info.Score-current.info.Score < pol.Hysteresis.SwitchMargin) {
		o.challenger = ""
		return current.result("retain", "current route remains eligible and no alternative has a sustained qualifying advantage", "")
	}

	advantage := "score advantage exceeds the owner switch margin"
	if best.tier != current.tier {
		advantage = fmt.Sprintf("prefer candidate health=%s role=%s over current health=%s role=%s",
			best.info.State, best.role, current.info.State, current.role)
	}
	if o.challenger != best.info.PathID {
		o.challenger = best.info.PathID
		o.challengerSince = now
	}
	stability := max(pol.Recovery.WarmupDuration, pol.Hysteresis.SustainDuration)
	if now.Sub(o.challengerSince) < stability || now.Sub(o.selectedAt) < pol.Hysteresis.MinHoldTime {
		return current.result("hold", advantage+"; waiting for stability and minimum hold time", o.challenger)
	}
	return o.selectPath(best, now, "stable_improvement", advantage+"; challenger satisfied the stability window")
}

func observationRejection(info session.PathInfo, spec transport.TransportSpec, exists bool, pol policy.PolicyConfig, now time.Time) string {
	switch {
	case pol.IsDrained(info.PathID):
		return "owner drained path"
	case !exists || !spec.Enabled || !spec.EligibleFor.RealTraffic:
		return "carrier is not enabled for user traffic"
	case info.State != session.PathStateUp && info.State != session.PathStateDegraded:
		if info.OneWayDirection != "" {
			return fmt.Sprintf("health=%s (%s)", info.State, info.OneWayDirection)
		}
		return "health=" + string(info.State)
	}

	present, fresh := info.BidirectionalEvidence(now)
	if !present {
		return "awaiting bidirectional probe evidence"
	}
	if !fresh {
		return "bidirectional probe evidence is stale"
	}
	return ""
}

func observationTier(state session.PathState, role string, mode policy.Mode) int {
	roleRank := rolePriorityRank(role)
	stateRank := 0
	if state == session.PathStateDegraded {
		stateRank = 1
	}
	if mode == policy.ModeFailoverOnly || mode == policy.ModeHybrid || roleRank == 2 {
		return 2*roleRank + stateRank
	}
	return 2*stateRank + roleRank
}

func (o *Observer) clear(code, reason string) RouteObservation {
	*o = Observer{}
	return RouteObservation{Code: code, Reason: reason}
}

func (o *Observer) selectPath(path observedPath, now time.Time, code, reason string) RouteObservation {
	*o = Observer{pathID: path.info.PathID, selectedAt: now, lastSampleAt: now}
	return path.result(code, reason, "")
}

func (p observedPath) result(code, reason, challenger string) RouteObservation {
	return RouteObservation{PathID: p.info.PathID, Carrier: p.info.Carrier, Code: code, Reason: reason, Challenger: challenger}
}

func rejectionSummary(rejected map[string]string) string {
	reasons := make([]string, 0, len(rejected))
	for id, reason := range rejected {
		reasons = append(reasons, id+": "+reason)
	}
	if len(reasons) == 0 {
		return ""
	}
	slices.Sort(reasons)
	return " (" + strings.Join(reasons, ", ") + ")"
}

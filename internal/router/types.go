package router

import (
	"errors"
	"time"

	"raah-daro/internal/policy"
	"raah-daro/internal/session"
)

var (
	// ErrNoEligiblePath is returned when no connected path satisfies health and owner eligibility rules.
	ErrNoEligiblePath = errors.New("no eligible tunnel path available")

	// ErrPinnedUnavailable is returned in strict pinned mode when no matching pinned path is usable.
	ErrPinnedUnavailable = errors.New("pinned tunnel target is unavailable (strict owner pin active)")
)

// Candidate represents an active session path evaluated by Router.
type Candidate struct {
	Info        session.PathInfo
	TargetAddr  string
	ConnectedAt time.Time
}

// Decision captures the outcome and explanation of a per-flow routing decision.
type Decision struct {
	SelectedPathID string      `json:"selected_path_id"`
	Carrier        string      `json:"carrier"`
	Mode           policy.Mode `json:"mode"`
	Reason         string      `json:"reason"`
	Switched       bool        `json:"switched"`
	EffectiveScore float64     `json:"effective_score"`
	RecoveryFactor float64     `json:"recovery_factor"`
	OrderedIDs     []string    `json:"ordered_ids,omitempty"`
	DecidedAt      time.Time   `json:"decided_at"`
}

// StateSnapshot exposes the internal anti-flapping, recovery, and last-decision state for inspection.
type StateSnapshot struct {
	ActivePathID     string             `json:"active_path_id,omitempty"`
	ActiveCarrier    string             `json:"active_carrier,omitempty"`
	LastSwitchAt     time.Time          `json:"last_switch_at,omitempty"`
	ChallengerPathID string             `json:"challenger_path_id,omitempty"`
	ChallengerSince  time.Time          `json:"challenger_since,omitempty"`
	LastDecision     Decision           `json:"last_decision"`
	RecoveringPaths  map[string]float64 `json:"recovering_paths,omitempty"`
}

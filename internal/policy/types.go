package policy

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"raah-daro/internal/transport"
)

const PolicyVersion = 1

// Mode determines how the Phase 3 router selects paths for new flows.
type Mode string

const (
	ModeQuality      Mode = "quality"
	ModePinned       Mode = "pinned"
	ModeWeighted     Mode = "weighted"
	ModeFailoverOnly Mode = "failover_only"
	ModeHybrid       Mode = "hybrid"
)

// HysteresisConfig prevents rapid flapping between paths while allowing instant failover on hard failures.
type HysteresisConfig struct {
	MinHoldTime          time.Duration `json:"min_hold_time"`
	SwitchMargin         float64       `json:"switch_margin"`
	SustainDuration      time.Duration `json:"sustain_duration"`
	ImmediateOnUnhealthy bool          `json:"immediate_on_unhealthy"`
}

// RecoveryConfig throttles newly recovered paths so they prove stability before absorbing full load.
type RecoveryConfig struct {
	WarmupDuration      time.Duration `json:"warmup_duration"`
	InitialWeightFactor float64       `json:"initial_weight_factor"`
}

// QuotaPolicy configures optional traffic byte cap and scheduled restart timing.
type QuotaPolicy struct {
	LimitBytes   uint64  `json:"limit_bytes" yaml:"limit_bytes"`
	WarnPercent  float64 `json:"warn_percent,omitempty" yaml:"warn_percent,omitempty"`
	Enforce      bool    `json:"enforce" yaml:"enforce"`
	RestartEvery string  `json:"restart_every,omitempty" yaml:"restart_every,omitempty"`
	RestartAtUTC string  `json:"restart_at_utc,omitempty" yaml:"restart_at_utc,omitempty"`
}

// FallbackPolicy configures automatic CDN/relay fallback endpoints and hysteresis thresholds.
type FallbackPolicy struct {
	Enabled         bool     `json:"enabled" yaml:"enabled"`
	FailThreshold   int      `json:"fail_threshold,omitempty" yaml:"fail_threshold,omitempty"`
	RecoveryHoldSec int      `json:"recovery_hold_sec,omitempty" yaml:"recovery_hold_sec,omitempty"`
	BackupEndpoints []string `json:"backup_endpoints,omitempty" yaml:"backup_endpoints,omitempty"`
}

// PolicyConfig holds owner-defined routing, anti-flapping, recovery, and transport eligibility policy.
// Explicit owner policy ALWAYS takes precedence over automatic routing or health heuristics.
type PolicyConfig struct {
	Version       int                                `json:"version"`
	Mode          Mode                               `json:"mode"`
	PinnedPathID  string                             `json:"pinned_path_id,omitempty"`
	PinnedCarrier string                             `json:"pinned_carrier,omitempty"`
	PinnedStrict  bool                               `json:"pinned_strict"`
	DrainedPaths  []string                           `json:"drained_paths,omitempty"`
	Hysteresis    HysteresisConfig                   `json:"hysteresis"`
	Recovery      RecoveryConfig                     `json:"recovery"`
	Quota         QuotaPolicy                        `json:"quota,omitempty"`
	Fallback      FallbackPolicy                     `json:"fallback,omitempty"`
	Transports    map[string]transport.TransportSpec `json:"transports"`
	UpdatedAt     time.Time                          `json:"updated_at,omitempty"`
	Source        string                             `json:"source,omitempty"`
}

// DefaultPolicyConfig returns safe production defaults matching Master Plan Sections 5 and 7:
// core tcp-tls enabled/eligible; secondary carriers conservative/ineligible unless owner enables them.
func DefaultPolicyConfig() PolicyConfig {
	return PolicyConfig{
		Version: PolicyVersion,
		Mode:    ModeQuality,
		Hysteresis: HysteresisConfig{
			MinHoldTime:          5 * time.Second,
			SwitchMargin:         8.0,
			SustainDuration:      1500 * time.Millisecond,
			ImmediateOnUnhealthy: true,
		},
		Recovery: RecoveryConfig{
			WarmupDuration:      6 * time.Second,
			InitialWeightFactor: 0.25,
		},
		Transports: map[string]transport.TransportSpec{
			transport.CarrierTCPTLS:         transport.DefaultTCPTLSSpec(),
			transport.CarrierWSS:            transport.DefaultWSSSpec(),
			transport.CarrierSplitHTTP:      transport.DefaultSplitHTTPSpec(),
			transport.CarrierH2:             transport.DefaultH2Spec(),
			transport.CarrierQUIC:           transport.DefaultQUICSpec(),
			transport.CarrierUDPObfs:        transport.DefaultUDPObfsSpec(),
			transport.CarrierAsymmetricQUIC: transport.DefaultAsymmetricQUICSpec(),
			transport.CarrierWGUDP:          transport.DefaultWGUDPSpec(),
			transport.CarrierDNSTT:          transport.DefaultDNSTTSpec(),
			transport.CarrierICMP:           transport.DefaultICMPSpec(),
		},
		Source: "default",
	}
}

// Clone returns a deep copy of PolicyConfig safe for concurrent mutation without sharing maps or slices.
func (c PolicyConfig) Clone() PolicyConfig {
	out := c
	if c.DrainedPaths != nil {
		out.DrainedPaths = append([]string(nil), c.DrainedPaths...)
	}
	if c.Fallback.BackupEndpoints != nil {
		out.Fallback.BackupEndpoints = append([]string(nil), c.Fallback.BackupEndpoints...)
	}
	if c.Transports != nil {
		out.Transports = make(map[string]transport.TransportSpec, len(c.Transports))
		for k, v := range c.Transports {
			out.Transports[k] = v
		}
	}
	return out
}

// WithDefaults fills unset fields and normalizes transport specs while preserving explicit zero/false booleans.
func (c PolicyConfig) WithDefaults() PolicyConfig {
	def := DefaultPolicyConfig()
	out := c.Clone()
	if out.Version == 0 {
		out.Version = PolicyVersion
	}
	if out.Mode == "" {
		out.Mode = ModeQuality
	}
	out.Mode = Mode(strings.ToLower(strings.TrimSpace(string(out.Mode))))
	out.PinnedPathID = strings.TrimSpace(out.PinnedPathID)
	out.PinnedCarrier = strings.ToLower(strings.TrimSpace(out.PinnedCarrier))

	if out.Hysteresis.MinHoldTime <= 0 {
		out.Hysteresis.MinHoldTime = def.Hysteresis.MinHoldTime
	}
	if out.Hysteresis.SwitchMargin <= 0 {
		out.Hysteresis.SwitchMargin = def.Hysteresis.SwitchMargin
	}
	if out.Hysteresis.SustainDuration <= 0 {
		out.Hysteresis.SustainDuration = def.Hysteresis.SustainDuration
	}
	if out.Recovery.WarmupDuration <= 0 {
		out.Recovery.WarmupDuration = def.Recovery.WarmupDuration
	}
	if out.Recovery.InitialWeightFactor <= 0 || out.Recovery.InitialWeightFactor > 1 {
		out.Recovery.InitialWeightFactor = def.Recovery.InitialWeightFactor
	}

	if out.Transports == nil {
		out.Transports = make(map[string]transport.TransportSpec)
	}
	for name, spec := range def.Transports {
		if _, exists := out.Transports[name]; !exists {
			out.Transports[name] = spec
		}
	}
	for name, spec := range out.Transports {
		spec.Name = strings.ToLower(strings.TrimSpace(name))
		if spec.Role == "" {
			if d, ok := def.Transports[spec.Name]; ok {
				spec.Role = d.Role
			} else {
				spec.Role = transport.RoleBackup
			}
		}
		if spec.Priority == 0 {
			if d, ok := def.Transports[spec.Name]; ok {
				spec.Priority = d.Priority
			} else {
				spec.Priority = 50
			}
		}
		out.Transports[spec.Name] = spec
	}

	seenDrain := make(map[string]struct{}, len(out.DrainedPaths))
	cleanDrain := make([]string, 0, len(out.DrainedPaths))
	for _, p := range out.DrainedPaths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if _, dup := seenDrain[p]; !dup {
			seenDrain[p] = struct{}{}
			cleanDrain = append(cleanDrain, p)
		}
	}
	sort.Strings(cleanDrain)
	out.DrainedPaths = cleanDrain

	return out
}

// Validate enforces semantic consistency on an owner PolicyConfig.
func (c PolicyConfig) Validate() error {
	if c.Version != 0 && c.Version != PolicyVersion {
		return fmt.Errorf("unsupported policy version %d", c.Version)
	}
	switch Mode(strings.ToLower(strings.TrimSpace(string(c.Mode)))) {
	case "", ModeQuality, ModePinned, ModeWeighted, ModeFailoverOnly, ModeHybrid:
	default:
		return fmt.Errorf("invalid policy mode %q (expected quality|pinned|weighted|failover_only|hybrid)", c.Mode)
	}
	if Mode(c.Mode) == ModePinned && strings.TrimSpace(c.PinnedPathID) == "" && strings.TrimSpace(c.PinnedCarrier) == "" {
		return errors.New("pinned mode requires pinned_path_id or pinned_carrier")
	}
	if c.Hysteresis.MinHoldTime < 0 {
		return errors.New("hysteresis.min_hold_time cannot be negative")
	}
	if c.Hysteresis.SwitchMargin < 0 {
		return errors.New("hysteresis.switch_margin cannot be negative")
	}
	if c.Hysteresis.SustainDuration < 0 {
		return errors.New("hysteresis.sustain_duration cannot be negative")
	}
	if c.Recovery.WarmupDuration < 0 {
		return errors.New("recovery.warmup_duration cannot be negative")
	}
	if c.Recovery.InitialWeightFactor < 0 || c.Recovery.InitialWeightFactor > 1 {
		return errors.New("recovery.initial_weight_factor must be in [0, 1]")
	}
	for name, spec := range c.Transports {
		if strings.TrimSpace(name) == "" {
			return errors.New("transport key cannot be empty")
		}
		if spec.Role != "" {
			switch strings.ToLower(strings.TrimSpace(spec.Role)) {
			case transport.RolePrimary, transport.RoleBackup, transport.RoleEmergency:
			default:
				return fmt.Errorf("transport %q has invalid role %q", name, spec.Role)
			}
		}
		if spec.Thresholds.MaxLoss < 0 || spec.Thresholds.MaxLoss > 1 {
			return fmt.Errorf("transport %q thresholds.max_loss must be in [0, 1]", name)
		}
	}
	return nil
}

// IsDrained returns true when pathID has been marked by the owner to reject new flows gracefully.
func (c PolicyConfig) IsDrained(pathID string) bool {
	for _, p := range c.DrainedPaths {
		if p == pathID {
			return true
		}
	}
	return false
}

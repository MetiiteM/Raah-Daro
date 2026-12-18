package core

import (
	"sync"
	"time"
)

// FallbackState reports the health policy's preferred primary or CDN/relay tier.
type FallbackState string

const (
	FallbackStatePrimary  FallbackState = "PRIMARY"
	FallbackStateCDNRelay FallbackState = "CDN_FALLBACK"
)

// FallbackConfig tunes hysteresis thresholds to prevent rapid route flapping.
type FallbackConfig struct {
	Enabled         bool          `json:"enabled" yaml:"enabled"`
	FailThreshold   int           `json:"fail_threshold,omitempty" yaml:"fail_threshold,omitempty"`
	RecoveryHold    time.Duration `json:"recovery_hold,omitempty" yaml:"recovery_hold,omitempty"`
	BackupEndpoints []string      `json:"backup_endpoints,omitempty" yaml:"backup_endpoints,omitempty"`
}

// FallbackController recommends a tier from primary-path health and recovery history.
type FallbackController struct {
	mu              sync.Mutex
	cfg             FallbackConfig
	state           FallbackState
	consecUnhealthy int
	healthySince    time.Time
	lastSwitchAt    time.Time
	nowFn           func() time.Time
}

// NewFallbackController builds a FallbackController with conservative anti-flap defaults.
func NewFallbackController(cfg FallbackConfig) *FallbackController {
	return &FallbackController{
		cfg:   cfg.withDefaults(),
		state: FallbackStatePrimary,
		nowFn: time.Now,
	}
}

func (cfg FallbackConfig) withDefaults() FallbackConfig {
	if cfg.FailThreshold <= 0 {
		cfg.FailThreshold = 3
	}
	if cfg.RecoveryHold <= 0 {
		cfg.RecoveryHold = 60 * time.Second
	}
	cfg.BackupEndpoints = append([]string(nil), cfg.BackupEndpoints...)
	return cfg
}

func (f *FallbackController) configure(cfg FallbackConfig) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if cfg.Enabled != f.cfg.Enabled {
		f.consecUnhealthy = 0
		f.healthySince = time.Time{}
	}
	f.cfg = cfg.withDefaults()
}

// UpdateBackupEndpoints hot-updates the backup endpoint pool without resetting hysteresis state.
func (f *FallbackController) UpdateBackupEndpoints(endpoints []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cfg.BackupEndpoints = append([]string(nil), endpoints...)
}

// ObservePrimary updates the state machine based on whether at least one direct primary path is healthy.
// Returns (currentState, switched).
func (f *FallbackController) ObservePrimary(primaryHealthy bool) (FallbackState, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if !f.cfg.Enabled || len(f.cfg.BackupEndpoints) == 0 {
		f.state = FallbackStatePrimary
		f.consecUnhealthy = 0
		f.healthySince = time.Time{}
		return f.state, false
	}

	now := f.nowFn().UTC()
	if !primaryHealthy {
		f.healthySince = time.Time{}
		f.consecUnhealthy++
		if f.state == FallbackStatePrimary && f.consecUnhealthy >= f.cfg.FailThreshold {
			f.state = FallbackStateCDNRelay
			f.lastSwitchAt = now
			return f.state, true
		}
		return f.state, false
	}

	f.consecUnhealthy = 0
	if f.state == FallbackStateCDNRelay {
		if f.healthySince.IsZero() {
			f.healthySince = now
			return f.state, false
		}
		if now.Sub(f.healthySince) >= f.cfg.RecoveryHold {
			f.state = FallbackStatePrimary
			f.lastSwitchAt = now
			return f.state, true
		}
	}
	return f.state, false
}

// State returns the latest recommended routing tier.
func (f *FallbackController) State() FallbackState {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state
}

// BackupEndpoints returns a copy of configured CDN/relay fallback endpoints.
func (f *FallbackController) BackupEndpoints() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.cfg.BackupEndpoints...)
}

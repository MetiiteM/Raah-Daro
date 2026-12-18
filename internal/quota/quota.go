package quota

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Config defines per-node or per-tunnel traffic quota and optional scheduled restart policy.
type Config struct {
	LimitBytes   uint64        `json:"limit_bytes" yaml:"limit_bytes"`
	WarnPercent  float64       `json:"warn_percent,omitempty" yaml:"warn_percent,omitempty"`
	Enforce      bool          `json:"enforce" yaml:"enforce"`
	RestartEvery time.Duration `json:"restart_every,omitempty" yaml:"restart_every,omitempty"`
	RestartAtUTC string        `json:"restart_at_utc,omitempty" yaml:"restart_at_utc,omitempty"` // "HH:MM"
}

// Snapshot is a JSON-serializable view of live traffic quota usage and next scheduled restart.
type Snapshot struct {
	TxBytes       uint64     `json:"tx_bytes"`
	RxBytes       uint64     `json:"rx_bytes"`
	UsedBytes     uint64     `json:"used_bytes"`
	LimitBytes    uint64     `json:"limit_bytes"`
	UsedPercent   float64    `json:"used_percent"`
	WarnTriggered bool       `json:"warn_triggered"`
	Exceeded      bool       `json:"exceeded"`
	Enforce       bool       `json:"enforce"`
	NextRestartAt *time.Time `json:"next_restart_at,omitempty"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

// Tracker maintains lock-free traffic counters, threshold notifications, and JSON persistence.
type Tracker struct {
	cfg       Config
	tx        atomic.Uint64
	rx        atomic.Uint64
	warnSent  atomic.Bool
	limitSent atomic.Bool
	startedAt time.Time
	nowFn     func() time.Time

	mu     sync.Mutex
	onWarn func(Snapshot)
	onHit  func(Snapshot)
}

// NewTracker constructs a quota Tracker with safe defaults.
func NewTracker(cfg Config) (*Tracker, error) {
	if cfg.WarnPercent <= 0 {
		cfg.WarnPercent = 80
	}
	if cfg.WarnPercent > 100 {
		return nil, errors.New("warn_percent cannot exceed 100")
	}
	if cfg.RestartAtUTC != "" {
		if _, _, err := parseHHMM(cfg.RestartAtUTC); err != nil {
			return nil, fmt.Errorf("invalid restart_at_utc %q: %w", cfg.RestartAtUTC, err)
		}
	}
	return &Tracker{
		cfg:       cfg,
		startedAt: time.Now().UTC(),
		nowFn:     time.Now,
	}, nil
}

// SetHooks registers optional callbacks invoked once when WarnPercent or LimitBytes is crossed.
func (t *Tracker) SetHooks(onWarn, onExceeded func(Snapshot)) {
	t.mu.Lock()
	t.onWarn = onWarn
	t.onHit = onExceeded
	t.mu.Unlock()
}

// Add records transmitted and received bytes and returns whether traffic is still allowed.
func (t *Tracker) Add(txBytes, rxBytes uint64) (allowed bool) {
	if txBytes > 0 {
		t.tx.Add(txBytes)
	}
	if rxBytes > 0 {
		t.rx.Add(rxBytes)
	}
	if t.cfg.LimitBytes == 0 {
		return true
	}
	snap := t.Snapshot()
	if snap.WarnTriggered && t.warnSent.CompareAndSwap(false, true) {
		t.mu.Lock()
		fn := t.onWarn
		t.mu.Unlock()
		if fn != nil {
			fn(snap)
		}
	}
	if snap.Exceeded && t.limitSent.CompareAndSwap(false, true) {
		t.mu.Lock()
		fn := t.onHit
		t.mu.Unlock()
		if fn != nil {
			fn(snap)
		}
	}
	if snap.Exceeded && t.cfg.Enforce {
		return false
	}
	return true
}

// Reset zeroes byte counters and re-arms threshold hooks (e.g. on monthly billing cycle reset).
func (t *Tracker) Reset() {
	t.tx.Store(0)
	t.rx.Store(0)
	t.warnSent.Store(false)
	t.limitSent.Store(false)
}

// Snapshot returns the current quota usage and computed next restart time.
func (t *Tracker) Snapshot() Snapshot {
	now := t.nowFn().UTC()
	tx := t.tx.Load()
	rx := t.rx.Load()
	used := tx + rx

	var pct float64
	if t.cfg.LimitBytes > 0 {
		pct = float64(used) * 100.0 / float64(t.cfg.LimitBytes)
		if pct > 100 {
			pct = 100
		}
	}

	snap := Snapshot{
		TxBytes:       tx,
		RxBytes:       rx,
		UsedBytes:     used,
		LimitBytes:    t.cfg.LimitBytes,
		UsedPercent:   pct,
		WarnTriggered: t.cfg.LimitBytes > 0 && pct >= t.cfg.WarnPercent,
		Exceeded:      t.cfg.LimitBytes > 0 && used >= t.cfg.LimitBytes,
		Enforce:       t.cfg.Enforce,
		UpdatedAt:     now,
	}
	if next := t.nextRestart(now); !next.IsZero() {
		snap.NextRestartAt = &next
	}
	return snap
}

// Save atomically persists current counters to path (0600) so totals survive restarts.
func (t *Tracker) Save(path string) error {
	snap := t.Snapshot()
	raw, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Load restores previously saved counters from path if the file exists.
func (t *Tracker) Load(path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var snap Snapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return err
	}
	t.tx.Store(snap.TxBytes)
	t.rx.Store(snap.RxBytes)
	return nil
}

func (t *Tracker) nextRestart(now time.Time) time.Time {
	if t.cfg.RestartAtUTC != "" {
		h, m, err := parseHHMM(t.cfg.RestartAtUTC)
		if err == nil {
			cand := time.Date(now.Year(), now.Month(), now.Day(), h, m, 0, 0, time.UTC)
			if !cand.After(now) {
				cand = cand.Add(24 * time.Hour)
			}
			return cand
		}
	}
	if t.cfg.RestartEvery > 0 {
		elapsed := now.Sub(t.startedAt)
		if elapsed < 0 {
			return t.startedAt.Add(t.cfg.RestartEvery)
		}
		steps := elapsed/t.cfg.RestartEvery + 1
		return t.startedAt.Add(steps * t.cfg.RestartEvery)
	}
	return time.Time{}
}

func parseHHMM(s string) (int, int, error) {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) != 2 {
		return 0, 0, errors.New("expected HH:MM")
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, 0, errors.New("hour must be 00..23 and minute 00..59")
	}
	return h, m, nil
}

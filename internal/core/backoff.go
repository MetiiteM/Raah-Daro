package core

import (
	"crypto/rand"
	"encoding/binary"
	"math"
	"sync"
	"time"
)

// Backoff implements thread-safe exponential backoff with symmetric jitter
// to prevent reconnect storms during network outages.
type Backoff struct {
	mu       sync.Mutex
	minDelay time.Duration
	maxDelay time.Duration
	factor   float64
	jitter   float64
	attempt  int
}

// BackoffConfig configures reconnect backoff timing.
type BackoffConfig struct {
	MinDelay    time.Duration
	MaxDelay    time.Duration
	Factor      float64
	JitterRatio float64
}

// DefaultBackoffConfig returns safe operational backoff settings (1s -> 60s, factor 2, +/-20% jitter).
func DefaultBackoffConfig() BackoffConfig {
	return BackoffConfig{
		MinDelay:    1 * time.Second,
		MaxDelay:    60 * time.Second,
		Factor:      2.0,
		JitterRatio: 0.2,
	}
}

// NewBackoff constructs a Backoff instance with normalized bounds.
func NewBackoff(cfg BackoffConfig) *Backoff {
	if cfg.MinDelay <= 0 {
		cfg.MinDelay = 1 * time.Second
	}
	if cfg.MaxDelay < cfg.MinDelay {
		cfg.MaxDelay = cfg.MinDelay
	}
	if cfg.Factor < 1.0 {
		cfg.Factor = 2.0
	}
	if cfg.JitterRatio < 0 {
		cfg.JitterRatio = 0
	}
	if cfg.JitterRatio > 0.5 {
		cfg.JitterRatio = 0.5
	}

	return &Backoff{
		minDelay: cfg.MinDelay,
		maxDelay: cfg.MaxDelay,
		factor:   cfg.Factor,
		jitter:   cfg.JitterRatio,
	}
}

// Next returns the next delay duration and advances the attempt counter.
func (b *Backoff) Next() time.Duration {
	b.mu.Lock()
	attempt := b.attempt
	b.attempt++
	b.mu.Unlock()

	base := float64(b.minDelay) * math.Pow(b.factor, float64(attempt))
	if math.IsNaN(base) || math.IsInf(base, 0) || base > float64(b.maxDelay) {
		base = float64(b.maxDelay)
	}

	if b.jitter <= 0 {
		return time.Duration(base)
	}

	r := cryptoRandFloat64() // [0.0, 1.0)
	delta := base * b.jitter

	var result float64
	if base >= float64(b.maxDelay) {
		// At the ceiling, jitter downward [MaxDelay*(1-jitter), MaxDelay]
		// so multiple disconnected nodes don't synchronize on MaxDelay.
		result = float64(b.maxDelay) - (delta * r)
	} else {
		result = base - delta + (2.0 * delta * r)
	}

	if result < float64(time.Millisecond) && b.minDelay >= time.Millisecond {
		result = float64(time.Millisecond)
	}
	if result > float64(b.maxDelay) {
		result = float64(b.maxDelay)
	}
	if result < 0 {
		result = 0
	}

	return time.Duration(result)
}

// Reset restores the attempt counter to zero after a healthy connection period.
func (b *Backoff) Reset() {
	b.mu.Lock()
	b.attempt = 0
	b.mu.Unlock()
}

// Attempt returns the number of consecutive failed attempts recorded so far.
func (b *Backoff) Attempt() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.attempt
}

func cryptoRandFloat64() float64 {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return 0.5
	}
	// Use top 53 bits to produce uniform float64 in [0.0, 1.0)
	val := binary.BigEndian.Uint64(buf[:]) >> 11
	return float64(val) / float64(uint64(1)<<53)
}

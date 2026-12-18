package health

import (
	"time"
)

// ProgressWatchdog implements the Phase 2 rule:
// "data queued/waiting to move, forward ACK progress = 0, while keepalive responds => STALLED".
type ProgressWatchdog struct {
	stallTimeout   time.Duration
	minPending     uint64
	lastAckedBytes uint64
	initialized    bool
	stallSince     time.Time
	stalled        bool
}

// NewProgressWatchdog creates a ProgressWatchdog with configured stall window and byte threshold.
func NewProgressWatchdog(stallTimeout time.Duration, minPending uint64) *ProgressWatchdog {
	if stallTimeout <= 0 {
		stallTimeout = 6 * time.Second
	}
	if minPending == 0 {
		minPending = 1
	}
	return &ProgressWatchdog{
		stallTimeout: stallTimeout,
		minPending:   minPending,
	}
}

// Observe evaluates current pending outbound bytes against confirmed cumulative acknowledged bytes.
// It returns true when the path is classified as STALLED (queued data making zero forward progress while keepalive works).
func (pw *ProgressWatchdog) Observe(pendingBytes, confirmedBytesAcked uint64, keepaliveHealthy bool, now time.Time) bool {
	if !pw.initialized {
		pw.initialized = true
		pw.lastAckedBytes = confirmedBytesAcked
		if pendingBytes >= pw.minPending && keepaliveHealthy {
			pw.stallSince = now
		}
		return false
	}

	// Forward progress confirmed -> clear stall immediately
	if confirmedBytesAcked > pw.lastAckedBytes {
		pw.lastAckedBytes = confirmedBytesAcked
		pw.stallSince = time.Time{}
		pw.stalled = false
		return false
	}

	// No pending data to deliver -> link is merely idle, not stalled
	if pendingBytes < pw.minPending || !keepaliveHealthy {
		pw.stallSince = time.Time{}
		pw.stalled = false
		return false
	}

	// Pending data exists, keepalive is alive, and acknowledged bytes did not advance
	if pw.stallSince.IsZero() {
		pw.stallSince = now
		return false
	}

	if now.Sub(pw.stallSince) >= pw.stallTimeout {
		pw.stalled = true
	}
	return pw.stalled
}

// Reset clears stall tracking state.
func (pw *ProgressWatchdog) Reset() {
	pw.lastAckedBytes = 0
	pw.initialized = false
	pw.stallSince = time.Time{}
	pw.stalled = false
}

// IsStalled reports whether data delivery is currently stalled.
func (pw *ProgressWatchdog) IsStalled() bool {
	return pw.stalled
}

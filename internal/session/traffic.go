package session

import (
	"errors"
	"sync"
)

var errLimit = errors.New("tunnel traffic limit reached")

// Traffic is shared by every data stream of one profile, including accepted streams.
// Control frames stay outside the allowance. No lock spans network I/O.
type Traffic struct {
	mu          sync.Mutex
	used, limit uint64
}

func NewTraffic(used uint64) *Traffic { return &Traffic{used: used} }
func (t *Traffic) SetLimit(n uint64)  { t.mu.Lock(); t.limit = n; t.mu.Unlock() }
func (t *Traffic) Used() uint64       { t.mu.Lock(); defer t.mu.Unlock(); return t.used }
func (t *Traffic) take(n int) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.limit > 0 {
		if t.used >= t.limit {
			return 0
		}
		n = int(min(uint64(n), t.limit-t.used))
	}
	t.used += uint64(n)
	return n
}

// ChargePacket reserves an entire packet or accounts the remaining allowance and stops.
func (t *Traffic) ChargePacket(n int) bool { return t == nil || n > 0 && t.take(n) == n }
func (t *Traffic) refund(n int)            { t.mu.Lock(); t.used -= uint64(n); t.mu.Unlock() }

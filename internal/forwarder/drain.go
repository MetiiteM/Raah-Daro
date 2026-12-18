package forwarder

import (
	"context"
	"sync"
)

// Drain tracks streams across all path managers belonging to one daemon.
// Closing admission and testing for zero must be one atomic operation.
type Drain struct {
	mu      sync.Mutex
	active  int
	closing bool
	empty   chan struct{}
}

type drainKey struct{}

func WithDrain(ctx context.Context) (context.Context, *Drain) {
	d := &Drain{empty: make(chan struct{})}
	return context.WithValue(ctx, drainKey{}, d), d
}

func admit(ctx context.Context) (func(), bool) {
	d, _ := ctx.Value(drainKey{}).(*Drain)
	if d == nil {
		return func() {}, true
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closing {
		return nil, false
	}
	d.active++
	return d.release, true
}

func (d *Drain) release() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.active--
	if d.closing && d.active == 0 {
		close(d.empty)
	}
}

// Wait closes admission permanently and returns the number still active at timeout.
func (d *Drain) Wait(ctx context.Context) int {
	d.mu.Lock()
	if !d.closing {
		d.closing = true
		if d.active == 0 {
			close(d.empty)
		}
	}
	d.mu.Unlock()
	select {
	case <-d.empty:
		return 0
	case <-ctx.Done():
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.active
	}
}

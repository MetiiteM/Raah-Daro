package panel

import (
	"context"
	"net/http"
	"sync"
	"time"
)

// A missing observation differs from a real zero. Keep all five keys present.
type hostResources struct {
	CPU       *float64 `json:"cpu_pct"`
	RAM       *float64 `json:"ram_pct"`
	Disk      *float64 `json:"disk_pct"`
	RAMTotal  *uint64  `json:"ram_total_bytes"`
	DiskTotal *uint64  `json:"disk_total_bytes"`
}

type cpuTicks struct{ total, idle uint64 }

func (c cpuTicks) usageSince(old cpuTicks) *float64 {
	if old.total == 0 || c.total <= old.total || c.idle < old.idle {
		return nil
	}
	return usedPercent(c.total-old.total, c.idle-old.idle)
}

func usedPercent(total, free uint64) *float64 {
	if total == 0 || free > total {
		return nil
	}
	n := 100 * float64(total-free) / float64(total)
	return &n
}

// Per-panel cache prevents concurrent tabs from shortening the CPU interval.
type hostSampler struct {
	dir    string
	mu     sync.Mutex
	at     time.Time
	ticks  cpuTicks
	cached hostResources
}

func (s *hostSampler) read(_ context.Context, _ *http.Request) (any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.at) >= time.Second {
		sample, current := readHostResources(s.dir)
		sample.CPU = current.usageSince(s.ticks)
		s.ticks = current
		s.at = time.Now()
		s.cached = sample
	}
	return s.cached, nil
}

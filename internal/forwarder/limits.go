package forwarder

import (
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// ErrQuotaExceeded is returned when a per-port mapping hits its configured traffic cap.
var ErrQuotaExceeded = errors.New("mapping traffic quota exceeded")

// mappingLimiter enforces an optional per-mapping byte quota and Mbps rate cap.
type mappingLimiter struct {
	done       <-chan struct{}
	quotaBytes atomic.Int64
	bytesUsed  *atomic.Int64 // points to IngressListener total counter or standalone counter
	exceeded   atomic.Bool

	rateMu       sync.Mutex
	bytesPerSec  float64
	tokens       float64
	burstMax     float64
	lastRefillAt time.Time
}

func newMappingLimiter(quotaBytes int64, rateMbps float64) *mappingLimiter {
	l := &mappingLimiter{
		bytesUsed:    &atomic.Int64{},
		lastRefillAt: time.Now(),
	}
	l.Configure(quotaBytes, rateMbps)
	return l
}

// Configure updates quota and rate limits live without restarting listeners.
func (l *mappingLimiter) Configure(quotaBytes int64, rateMbps float64) {
	if quotaBytes < 0 {
		quotaBytes = 0
	}
	l.quotaBytes.Store(quotaBytes)
	if quotaBytes == 0 || l.bytesUsed.Load() < quotaBytes {
		l.exceeded.Store(false)
	} else {
		l.exceeded.Store(true)
	}

	l.rateMu.Lock()
	if rateMbps <= 0 {
		l.bytesPerSec = 0
		l.tokens = 0
		l.burstMax = 0
	} else {
		bps := rateMbps * 125_000.0 // decimal megabits/sec -> bytes/sec
		l.bytesPerSec = bps
		burst := bps * 0.25
		if burst < 32*1024 {
			burst = 32 * 1024
		}
		l.burstMax = burst
		l.tokens = burst
		l.lastRefillAt = time.Now()
	}
	l.rateMu.Unlock()
}

func (l *mappingLimiter) QuotaExceeded() bool {
	q := l.quotaBytes.Load()
	if q <= 0 {
		return false
	}
	if l.bytesUsed.Load() >= q {
		l.exceeded.Store(true)
		return true
	}
	return l.exceeded.Load()
}

func (l *mappingLimiter) RecordBytes(n int64) bool {
	if n <= 0 {
		return true
	}
	total := l.bytesUsed.Add(n)
	q := l.quotaBytes.Load()
	if q > 0 && total >= q {
		l.exceeded.Store(true)
		return false
	}
	return true
}

func (l *mappingLimiter) ResetUsage() {
	l.bytesUsed.Store(0)
	l.exceeded.Store(false)
}

func (l *mappingLimiter) WaitTokens(n int) {
	if n <= 0 {
		return
	}
	for {
		select {
		case <-l.done:
			return
		default:
		}
		l.rateMu.Lock()
		bps := l.bytesPerSec
		if bps <= 0 {
			l.rateMu.Unlock()
			return
		}
		now := time.Now()
		elapsed := now.Sub(l.lastRefillAt).Seconds()
		if elapsed > 0 {
			l.tokens += elapsed * bps
			if l.tokens > l.burstMax {
				l.tokens = l.burstMax
			}
			l.lastRefillAt = now
		}
		need := float64(n)
		if l.tokens >= need || l.tokens >= l.burstMax*0.5 {
			l.tokens -= need
			l.rateMu.Unlock()
			return
		}
		deficit := need - l.tokens
		sleepDur := time.Duration((deficit / bps) * float64(time.Second))
		if sleepDur < 2*time.Millisecond {
			sleepDur = 2 * time.Millisecond
		}
		if sleepDur > 100*time.Millisecond {
			sleepDur = 100 * time.Millisecond
		}
		l.rateMu.Unlock()
		time.Sleep(sleepDur)
	}
}

type meteredWriter struct {
	w       io.Writer
	counter *int64
	limiter *mappingLimiter
	onBytes func(n int64)
}

func (mw *meteredWriter) Write(p []byte) (int, error) {
	if mw.limiter != nil {
		if mw.limiter.QuotaExceeded() {
			return 0, ErrQuotaExceeded
		}
		mw.limiter.WaitTokens(len(p))
	}
	n, err := mw.w.Write(p)
	if n > 0 {
		if mw.counter != nil {
			atomic.AddInt64(mw.counter, int64(n))
		}
		if mw.onBytes != nil {
			mw.onBytes(int64(n))
		}
		if mw.limiter != nil && !mw.limiter.RecordBytes(int64(n)) && err == nil {
			return n, ErrQuotaExceeded
		}
	}
	return n, err
}

func relayConnWriteCloser(c net.Conn) {
	closeWriteSide(c)
}

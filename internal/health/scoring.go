package health

import (
	"fmt"
	"math"
	"time"
)

// ClassifyInput captures current link liveness and fault signals for path state classification.
type ClassifyInput struct {
	Connected     bool
	KeepaliveDead bool
	TimeSinceSeen time.Duration
	DegradedAfter time.Duration
	ProgressStall bool
	OneWayDir     OneWayDirection
	OneWayReason  string
	EWMARTT       time.Duration
	LossRate      float64
	RecentHealthy bool
	Thresholds    Thresholds
}

// ClassifyState determines the canonical Phase 2 PathState from live signals.
// Precedence: DOWN -> STALLED -> ONE_WAY -> DEGRADED -> UP.
func ClassifyState(in ClassifyInput) (State, OneWayDirection, string) {
	t := in.Thresholds
	if t.DegradedRTT <= 0 {
		t = DefaultThresholds()
	}

	if !in.Connected || in.KeepaliveDead {
		return StateDown, OneWayNone, "connection closed or keepalive timeout"
	}

	if in.OneWayDir != OneWayNone {
		reason := in.OneWayReason
		if reason == "" {
			reason = fmt.Sprintf("unidirectional traffic failure (%s)", in.OneWayDir)
		}
		return StateOneWay, in.OneWayDir, reason
	}

	if in.ProgressStall {
		return StateStalled, OneWayNone, "queued outbound data stalled while keepalive remained responsive"
	}

	if in.LossRate >= t.DownLoss && t.DownLoss > 0 {
		if in.RecentHealthy {
			return StateDegraded, OneWayNone, fmt.Sprintf("recovering from prior packet loss %.1f%%", in.LossRate*100)
		}
		return StateDown, OneWayNone, fmt.Sprintf("packet loss %.1f%% exceeded failure threshold", in.LossRate*100)
	}

	if in.DegradedAfter > 0 && in.TimeSinceSeen >= in.DegradedAfter {
		return StateDegraded, OneWayNone, fmt.Sprintf("keepalive silent for %v", in.TimeSinceSeen.Round(time.Millisecond))
	}

	if in.LossRate >= t.DegradedLoss && t.DegradedLoss > 0 {
		return StateDegraded, OneWayNone, fmt.Sprintf("elevated packet loss %.1f%%", in.LossRate*100)
	}

	if in.EWMARTT >= t.DegradedRTT && t.DegradedRTT > 0 {
		return StateDegraded, OneWayNone, fmt.Sprintf("high latency ewma=%v", in.EWMARTT.Round(time.Millisecond))
	}

	return StateUp, OneWayNone, ""
}

// AdaptiveTimers derives ping, degraded, and dead timeouts dynamically from measured RTT and RTT variance.
func AdaptiveTimers(ewmaRTT, rttVar time.Duration, t Thresholds) (heartbeat, degraded, dead time.Duration) {
	if t.MinHeartbeat <= 0 {
		t = DefaultThresholds()
	}
	if ewmaRTT <= 0 {
		// Safe baseline before RTT samples converge
		hb := 3 * time.Second
		if hb < t.MinHeartbeat {
			hb = t.MinHeartbeat
		}
		if hb > t.MaxHeartbeat {
			hb = t.MaxHeartbeat
		}
		return hb, hb * 2, clampDuration(hb*4, t.MinDeadTimeout, t.MaxDeadTimeout)
	}

	// SRTT + 4*RTTVAR with multiplier headroom so normal international links never false-alarm
	rtoEstimate := ewmaRTT + 4*rttVar
	hb := clampDuration(rtoEstimate*8, t.MinHeartbeat, t.MaxHeartbeat)
	dead = clampDuration(hb*4, t.MinDeadTimeout, t.MaxDeadTimeout)
	degraded = dead / 2
	if degraded < hb*2 {
		degraded = hb * 2
	}
	if degraded >= dead {
		degraded = (dead * 2) / 3
	}
	// Peers estimate RTT independently. One side can still be using the
	// minimum dead timer while this side sees high jitter. Never let the
	// outgoing cadence grow beyond a quarter of that minimum. Keep the
	// wider local receive window for jitter and delayed acknowledgements.
	if budget := t.MinDeadTimeout / 4; budget > 0 {
		hb = min(hb, max(t.MinHeartbeat, budget))
	}
	return hb, degraded, dead
}

func clampDuration(d, minD, maxD time.Duration) time.Duration {
	if minD > 0 && d < minD {
		return minD
	}
	if maxD > 0 && d > maxD {
		return maxD
	}
	return d
}

// ScorePath computes a normalized composite score [0..100] combining latency, jitter,
// packet loss, burst loss, goodput, retransmissions, and stability.
func ScorePath(m Metrics, w Weights, t Thresholds) float64 {
	if m.State == StateDown {
		return 0
	}
	if t.RefGoodputBps <= 0 {
		t = DefaultThresholds()
	}

	totalWeight := w.RTT + w.Jitter + w.Loss + w.Burst + w.Goodput + w.Retrans + w.Stability
	if totalWeight <= 0 {
		w = DefaultWeights()
		totalWeight = 1.0
	}

	rttMs := float64(m.EWMARTT) / float64(time.Millisecond)
	if rttMs <= 0 {
		rttMs = float64(m.RTT) / float64(time.Millisecond)
	}
	if rttMs <= 0 {
		rttMs = 1
	}

	// Normalized sub-scores in [0.0 .. 1.0] (1.0 = ideal)
	rttScore := 1.0 / (1.0 + math.Pow(rttMs/150.0, 1.5))

	jitterMs := float64(m.Jitter) / float64(time.Millisecond)
	jitterScore := 1.0 / (1.0 + (jitterMs / 30.0))

	effLoss := math.Max(m.LossRate, math.Max(m.TxLossRate, m.RxLossRate))
	effLoss = clamp01(effLoss)
	// Loss decays score steeply: 0% -> 1.0, 0.2% -> ~0.95, 8% -> ~0.14, 20% -> ~0.007
	lossScore := math.Exp(-25.0 * effLoss)

	burst := clamp01(m.BurstLoss)
	burstScore := math.Exp(-12.0 * burst)

	retrans := clamp01(m.RetransRate)
	retransScore := math.Exp(-20.0 * retrans)

	goodputScore := 0.5 // neutral baseline when idle without throughput samples
	if m.GoodputBps > 0 {
		ratio := m.GoodputBps / t.RefGoodputBps
		if ratio > 1 {
			ratio = 1
		}
		// Logarithmic curve avoids starving low-traffic healthy links while strongly rewarding fast clean links
		goodputScore = math.Log1p(9.0*ratio) / math.Log1p(9.0)
	}

	stabilityScore := clamp01(m.Stability)
	if m.StreamResets > 0 {
		stabilityScore *= math.Exp(-0.15 * float64(m.StreamResets))
	}

	raw := (w.RTT*rttScore +
		w.Jitter*jitterScore +
		w.Loss*lossScore +
		w.Burst*burstScore +
		w.Goodput*goodputScore +
		w.Retrans*retransScore +
		w.Stability*stabilityScore) / totalWeight

	score := raw * 100.0

	switch m.State {
	case StateStalled, StateOneWay:
		// Severely penalize unusable paths so any healthy backup wins failover immediately
		if score > 5.0 {
			score = 5.0
		}
	case StateDegraded:
		score *= 0.60
	}

	if score < 0 {
		return 0
	}
	if score > 100 {
		return 100
	}
	return math.Round(score*100) / 100
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

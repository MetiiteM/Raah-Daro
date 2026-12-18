package health

import (
	"math"
	"math/bits"
	"time"
)

// ProbeHeader carries clock-independent sequence numbers and rolling ACK bitmaps
// so peers can measure bidirectional loss and detect ONE_WAY links without NTP sync.
type ProbeHeader struct {
	Seq         uint64  `json:"seq"`
	AckedSeq    uint64  `json:"acked_seq"`
	AckedBitmap uint64  `json:"acked_bitmap"`
	PeerTxLoss  float64 `json:"peer_tx_loss,omitempty"`
}

// ProbeTracker maintains directional sequence, loss, RTT variance, and jitter state.
type ProbeTracker struct {
	txSeq       uint64
	lastSentAt  time.Time
	txSentTimes map[uint64]time.Time // bounded recent history for accurate RTT & flight checks

	rxHighest uint64
	rxBitmap  uint64 // bit i corresponds to (rxHighest - i)
	rxCount   uint64
	lastRxAt  time.Time

	peerAckHighest uint64
	peerAckBitmap  uint64
	lastPeerAckAt  time.Time

	awaitingRecovery bool
	recoveryStarted  time.Time

	rtt       time.Duration
	ewmaRTT   time.Duration
	rttVar    time.Duration
	jitter    time.Duration
	burstLoss float64
}

// NewProbeTracker constructs a bidirectional sequence-based probe tracker.
func NewProbeTracker() *ProbeTracker {
	return &ProbeTracker{
		txSentTimes: make(map[uint64]time.Time, 64),
	}
}

// NextOutgoing allocates the next outbound sequence number and builds a ProbeHeader
// embedding our rolling ACK state for the remote peer's probes.
func (pt *ProbeTracker) NextOutgoing(now time.Time) ProbeHeader {
	pt.txSeq++
	pt.lastSentAt = now
	pt.txSentTimes[pt.txSeq] = now
	if len(pt.txSentTimes) > 128 && pt.txSeq > 128 {
		delete(pt.txSentTimes, pt.txSeq-128)
	}
	return ProbeHeader{
		Seq:         pt.txSeq,
		AckedSeq:    pt.rxHighest,
		AckedBitmap: pt.rxBitmap,
	}
}

// AckHeader returns an ACK-only ProbeHeader (Seq=0) suitable for immediate Pong replies
// without advancing this tracker's own outbound probe sequence counter.
func (pt *ProbeTracker) AckHeader() ProbeHeader {
	return ProbeHeader{
		Seq:         0,
		AckedSeq:    pt.rxHighest,
		AckedBitmap: pt.rxBitmap,
	}
}

// noteOutage requires a probe sent after traffic resumes before an ACK can
// confirm recovery. Keep the sequence and ACK history for loss accounting.
func (pt *ProbeTracker) noteOutage() {
	pt.awaitingRecovery = true
	pt.lastPeerAckAt = time.Time{}
}

// RecordIncoming processes an incoming probe header from the remote peer.
// If sampleRTT > 0 (e.g., measured from an echoed Pong timestamp), it updates EWMA RTT, variance, and jitter.
func (pt *ProbeTracker) RecordIncoming(hdr ProbeHeader, sampleRTT time.Duration, now time.Time) {
	if pt.awaitingRecovery {
		pt.awaitingRecovery = false
		pt.recoveryStarted = now
	}
	pt.lastRxAt = now

	// 1. Update inbound sequence bitmap (for RxLossRate)
	if hdr.Seq > 0 {
		pt.rxCount++
		if pt.rxHighest == 0 {
			pt.rxHighest = hdr.Seq
			pt.rxBitmap = 1
		} else if hdr.Seq > pt.rxHighest {
			shift := hdr.Seq - pt.rxHighest
			if shift >= 64 {
				pt.rxBitmap = 1
			} else {
				pt.rxBitmap = (pt.rxBitmap << shift) | 1
			}
			pt.rxHighest = hdr.Seq
		} else {
			diff := pt.rxHighest - hdr.Seq
			if diff < 64 {
				pt.rxBitmap |= (uint64(1) << diff)
			}
		}
	}

	// 2. Update remote peer's ACK bitmap of our outbound probes (for TxLossRate)
	prevPeerAckHighest := pt.peerAckHighest
	sentAt, tracked := pt.txSentTimes[hdr.AckedSeq]
	freshAck := pt.recoveryStarted.IsZero() || (tracked && !sentAt.Before(pt.recoveryStarted))
	if hdr.AckedSeq > 0 {
		if hdr.AckedSeq > pt.peerAckHighest {
			pt.peerAckHighest = hdr.AckedSeq
			pt.peerAckBitmap = hdr.AckedBitmap
			if freshAck {
				pt.lastPeerAckAt = now
			}
		} else if hdr.AckedSeq == pt.peerAckHighest {
			pt.peerAckBitmap |= hdr.AckedBitmap
		} else if diff := pt.peerAckHighest - hdr.AckedSeq; diff < 64 {
			pt.peerAckBitmap |= (hdr.AckedBitmap << diff)
		}
	}

	// 3. Update RTT, RTT variance, and RFC 3550 smoothed jitter.
	// A backlog can arrive together when a blocked direction reopens. Its ACKs
	// account for delivered probes, but their outage-inflated RTTs and timestamps
	// do not describe the recovered path.
	if sampleRTT > 0 {
		if pt.recoveryStarted.IsZero() || !now.Add(-sampleRTT).Before(pt.recoveryStarted) {
			pt.RecordRTT(sampleRTT)
		}
		if hdr.AckedSeq > 0 {
			delete(pt.txSentTimes, hdr.AckedSeq)
		}
	} else if hdr.AckedSeq > prevPeerAckHighest && tracked {
		if d := now.Sub(sentAt); freshAck && d > 0 && d < 30*time.Second {
			pt.RecordRTT(d)
		}
		delete(pt.txSentTimes, hdr.AckedSeq)
	}

	// Update short-window burst loss tracker from worst directional burst
	recentRxBurst := pt.recentWindowLoss(pt.rxHighest, pt.rxBitmap, 8)
	recentTxBurst := pt.recentWindowLoss(pt.peerAckHighest, pt.peerAckBitmap, 8)
	burst := recentRxBurst
	if recentTxBurst > burst {
		burst = recentTxBurst
	}
	if burst > pt.burstLoss {
		pt.burstLoss = burst
	} else {
		pt.burstLoss = pt.burstLoss*0.8 + burst*0.2
	}
}

// RecordRTT incorporates an RTT measurement into EWMA RTT, RTT variance, and RFC3550 jitter.
func (pt *ProbeTracker) RecordRTT(sample time.Duration) {
	if sample < 0 {
		sample = 0
	}
	prev := pt.rtt
	pt.rtt = sample

	if pt.ewmaRTT == 0 {
		pt.ewmaRTT = sample
		pt.rttVar = sample / 2
		return
	}

	delta := sample - pt.ewmaRTT
	if delta < 0 {
		delta = -delta
	}
	// Jacobson/Karels style smoothing: var = 0.75*var + 0.25*|sample - ewma|
	pt.rttVar = time.Duration((int64(pt.rttVar)*3 + int64(delta)) / 4)
	pt.ewmaRTT = time.Duration((int64(pt.ewmaRTT)*7 + int64(sample)*3) / 10)

	if prev > 0 {
		d := sample - prev
		if d < 0 {
			d = -d
		}
		// RFC 3550 interarrival jitter estimator
		pt.jitter += (d - pt.jitter) / 16
	}
}

func (pt *ProbeTracker) recentWindowLoss(highest, bitmap uint64, width uint64) float64 {
	if highest == 0 {
		return 0
	}
	span := highest
	if span > width {
		span = width
	}
	var mask uint64
	if span == 64 {
		mask = ^uint64(0)
	} else {
		mask = (uint64(1) << span) - 1
	}
	acked := uint64(bits.OnesCount64(bitmap & mask))
	if acked >= span {
		return 0
	}
	return float64(span-acked) / float64(span)
}

// RxLossRate returns the estimated inbound packet/probe loss fraction [0..1] over up to 64 probes.
func (pt *ProbeTracker) RxLossRate() float64 {
	return pt.recentWindowLoss(pt.rxHighest, pt.rxBitmap, 64)
}

// TxLossRate returns the estimated outbound probe loss fraction [0..1] based on peer ACK bitmaps
// and stalled unacked trailing probes (excluding single in-flight probe).
func (pt *ProbeTracker) TxLossRate() float64 {
	return pt.TxLossRateAt(time.Time{})
}

// TxLossRateAt returns the estimated outbound probe loss fraction [0..1] at timestamp now.
// Trailing unacknowledged probes are only counted as lost once they exceed the RTT-aware
// in-flight grace period, preventing brief mux/TLS queue delays (e.g. during intentional stream
// aborts) from falsely triggering DEGRADED while real bitmap gaps and stalled tails are caught.
func (pt *ProbeTracker) TxLossRateAt(now time.Time) float64 {
	if pt.txSeq <= 1 || (pt.peerAckHighest == 0 && pt.txSeq < 3) {
		return 0
	}

	inWin := uint64(64)
	if pt.txSeq < 64 {
		inWin = pt.txSeq
	}

	var tailUnacked uint64
	if pt.txSeq > pt.peerAckHighest {
		if now.IsZero() {
			// Legacy timeless fallback: exclude at most 1 just-sent probe.
			if pt.txSeq > pt.peerAckHighest+1 {
				tailUnacked = pt.txSeq - pt.peerAckHighest - 1
			}
		} else {
			flightGrace := 3*pt.ewmaRTT + 4*pt.rttVar
			if flightGrace < 200*time.Millisecond {
				flightGrace = 200 * time.Millisecond
			}
			if flightGrace > 2*time.Second {
				flightGrace = 2 * time.Second
			}
			startSeq := pt.peerAckHighest + 1
			if pt.txSeq > 64 && startSeq < pt.txSeq-63 {
				startSeq = pt.txSeq - 63
			}
			for seq := startSeq; seq <= pt.txSeq; seq++ {
				sentAt, ok := pt.txSentTimes[seq]
				if !ok || now.Sub(sentAt) >= flightGrace {
					tailUnacked++
				}
			}
		}
	}
	if tailUnacked >= inWin {
		return 1.0
	}

	ackedSlots := inWin - tailUnacked
	if ackedSlots > pt.peerAckHighest {
		ackedSlots = pt.peerAckHighest
	}

	var acked uint64
	if ackedSlots > 0 {
		var mask uint64
		if ackedSlots == 64 {
			mask = ^uint64(0)
		} else {
			mask = (uint64(1) << ackedSlots) - 1
		}
		acked = uint64(bits.OnesCount64(pt.peerAckBitmap & mask))
	}

	denom := ackedSlots + tailUnacked
	if denom == 0 || acked >= denom {
		return 0
	}
	rate := float64(denom-acked) / float64(denom)
	return math.Max(0, math.Min(1, rate))
}

// DetectOneWay checks for directional blockage cleanly.
// Case 1 (outbound blocked): peer probes continue arriving locally while our recent outbound probes stay unacked.
// Case 2 (inbound blocked): inbound probes timed out while outbound transport ACKs confirm peer connectivity.
func (pt *ProbeTracker) DetectOneWay(now time.Time, missThreshold int, rxSilentWindow time.Duration, recentKernelTXProgress bool) (OneWayDirection, string) {
	if missThreshold <= 0 {
		missThreshold = 3
	}

	rxRecent := !pt.lastRxAt.IsZero() && (rxSilentWindow <= 0 || now.Sub(pt.lastRxAt) <= rxSilentWindow)

	// Case 1: Peer traffic arrives cleanly, yet peer has not ACKed our last >= missThreshold outbound probes
	if rxRecent && pt.rxCount >= uint64(missThreshold) && pt.txSeq >= uint64(missThreshold) {
		oldestMiss := pt.txSeq - uint64(missThreshold) + 1
		sentAt, tracked := pt.txSentTimes[oldestMiss]
		// A recent packet from before the outage proves nothing about the
		// surviving direction. Require inbound traffic during the missing probes.
		if pt.peerAckHighest < oldestMiss && tracked && !pt.lastRxAt.Before(sentAt) {
			return OneWayOutbound, "peer probes arriving while outbound probes remain unacknowledged"
		}
	}

	// Case 2: Incoming peer probes stalled despite ongoing confirmed outbound ACK progress
	if !pt.lastRxAt.IsZero() && rxSilentWindow > 0 && now.Sub(pt.lastRxAt) > rxSilentWindow {
		if recentKernelTXProgress && pt.txSeq >= uint64(missThreshold) {
			return OneWayInbound, "outbound socket ACKs advancing while incoming peer probes ceased"
		}
	}

	return OneWayNone, ""
}

// RecentHealthy reports whether the most recent short probe window shows healthy
// bidirectional continuity (so a recovered link does not remain stuck in DOWN
// while an older outage slowly drains out of the 64-probe sliding window).
func (pt *ProbeTracker) RecentHealthy() bool {
	if pt.txSeq < 4 || pt.rxHighest < 4 || pt.peerAckHighest < 4 {
		return false
	}
	if pt.txSeq > pt.peerAckHighest+1 {
		return false
	}
	return pt.recentWindowLoss(pt.rxHighest, pt.rxBitmap, 8) <= 0.25 &&
		pt.recentWindowLoss(pt.peerAckHighest, pt.peerAckBitmap, 8) <= 0.25
}

// Stats returns current directional probe and jitter telemetry.
func (pt *ProbeTracker) Stats() (rtt, ewma, rttVar, jitter time.Duration, txLoss, rxLoss, burstLoss float64) {
	return pt.StatsAt(time.Time{})
}

// StatsAt returns directional probe and jitter telemetry evaluated at timestamp now.
func (pt *ProbeTracker) StatsAt(now time.Time) (rtt, ewma, rttVar, jitter time.Duration, txLoss, rxLoss, burstLoss float64) {
	return pt.rtt, pt.ewmaRTT, pt.rttVar, pt.jitter, pt.TxLossRateAt(now), pt.RxLossRate(), pt.burstLoss
}

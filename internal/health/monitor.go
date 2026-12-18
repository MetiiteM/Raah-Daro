package health

import (
	"math"
	"net"
	"sync"
	"time"
)

// Monitor aggregates passive socket metrics, directional probes, stream events,
// and stall detection for a single live path session.
type Monitor struct {
	mu sync.Mutex

	weights     Weights
	thresholds  Thresholds
	probes      *ProbeTracker
	appWatchdog *ProgressWatchdog
	tcpWatchdog *ProgressWatchdog

	connected       bool
	keepaliveDead   bool
	createdAt       time.Time
	lastSeenAt      time.Time
	streamOpenDelay time.Duration
	streamResets    uint64

	// Goodput & kernel TCP_INFO delta tracking
	lastSampleAt       time.Time
	prevTCP            TCPInfoSnapshot
	hasPrevTCP         bool
	lastKernelAckAt    time.Time
	lastRetransAt      time.Time
	tcpHistory         []tcpHistSample
	retransRate        float64
	peerReportedTxLoss float64
	goodputBps         float64
	appBytesConfirmed  uint64
	appBytesPending    uint64

	lastMetrics Metrics
}

type tcpHistSample struct {
	at           time.Time
	segsOut      uint32
	totalRetrans uint32
}

const (
	tcpRetransWindow = 1200 * time.Millisecond
	// tcpRetransMinSegs prevents 1-2 isolated TCP TLP / spurious retransmissions on
	// low-segment or large-MTU (TSO/loopback) windows from aliasing above the 3%
	// DegradedLoss threshold (1/32 = 3.125% would falsely trip DEGRADED on a single TLP).
	tcpRetransMinSegs = 100.0
)

// NewMonitor initializes a Phase 2 path health monitor.
func NewMonitor(w Weights, t Thresholds) *Monitor {
	if w.RTT+w.Loss == 0 {
		w = DefaultWeights()
	}
	if t.MinHeartbeat == 0 {
		t = DefaultThresholds()
	}
	now := time.Now().UTC()
	return &Monitor{
		weights:     w,
		thresholds:  t,
		probes:      NewProbeTracker(),
		appWatchdog: NewProgressWatchdog(t.StallTimeout, t.MinStallPending),
		tcpWatchdog: NewProgressWatchdog(t.StallTimeout, t.MinStallPending),
		connected:   true,
		createdAt:   now,
		lastSeenAt:  now,
	}
}

// NextProbe returns the next outgoing sequence + ACK bitmap header.
func (m *Monitor) NextProbe(now time.Time) ProbeHeader {
	m.mu.Lock()
	defer m.mu.Unlock()
	hdr := m.probes.NextOutgoing(now)
	if m.retransRate > 0.0001 {
		hdr.PeerTxLoss = math.Round(m.retransRate*10000) / 10000
	}
	return hdr
}

// AckProbe returns an ACK-only header echoing the peer's latest inbound probe sequence/bitmap
// and our observed outbound kernel retransmission rate.
func (m *Monitor) AckProbe() ProbeHeader {
	m.mu.Lock()
	defer m.mu.Unlock()
	hdr := m.probes.AckHeader()
	if m.retransRate > 0.0001 {
		hdr.PeerTxLoss = math.Round(m.retransRate*10000) / 10000
	}
	return hdr
}

// RecordProbeAck ingests a remote peer's probe/heartbeat header and RTT sample.
func (m *Monitor) RecordProbeAck(hdr ProbeHeader, sampleRTT time.Duration, now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lastSeenAt = now
	if hdr.Seq > 0 || hdr.AckedSeq > 0 {
		m.peerReportedTxLoss = clamp01(hdr.PeerTxLoss)
	}
	m.probes.RecordIncoming(hdr, sampleRTT, now)
}

// RecordActivity records that control or data frames arrived cleanly from the peer.
func (m *Monitor) RecordActivity(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lastSeenAt = now
}

// RecordStreamOpen tracks stream open latency and failures/resets.
func (m *Monitor) RecordStreamOpen(latency time.Duration, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		m.streamResets++
		return
	}
	if m.streamOpenDelay == 0 {
		m.streamOpenDelay = latency
	} else {
		m.streamOpenDelay = time.Duration((int64(m.streamOpenDelay)*7 + int64(latency)*3) / 10)
	}
}

// RecordStreamProgress feeds application-level confirmed bytes and pending bytes
// (helpful on non-Linux hosts or mocked streams without kernel TCP_INFO).
func (m *Monitor) RecordStreamProgress(pendingBytes, confirmedDelta uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.appBytesPending = pendingBytes
	m.appBytesConfirmed += confirmedDelta
}

// MarkDisconnected marks the underlying path terminated.
func (m *Monitor) MarkDisconnected(deadKeepalive bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.connected = false
	m.keepaliveDead = deadKeepalive
}

// Sample polls kernel TCP_INFO (when conn is non-nil on Linux) and evaluates the full health Metrics.
func (m *Monitor) Sample(conn net.Conn, degradedAfter, deadTimeout time.Duration, now time.Time) Metrics {
	var tcpSnap TCPInfoSnapshot
	if conn != nil {
		if snap, err := ReadTCPInfo(conn); err == nil {
			tcpSnap = snap
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if tcpSnap.Available {
		if tcpSnap.RTT > 0 {
			// Feed kernel smoothed RTT when probe RTT has not yet populated
			_, ewma, _, _, _, _, _ := m.probes.Stats()
			if ewma == 0 {
				m.probes.RecordRTT(tcpSnap.RTT)
			}
		}

		if m.hasPrevTCP && !m.lastSampleAt.IsZero() {
			dt := now.Sub(m.lastSampleAt).Seconds()
			if tcpSnap.TotalRetrans > m.prevTCP.TotalRetrans {
				m.lastRetransAt = now
			}

			// Evaluate kernel retransmissions over a rolling >=1.2s sliding window so brief
			// 200ms SACK/fast-recovery bursts do not alias into fake ~40% spikes, while true
			// steady packet loss (1%-20%+) converges cleanly.
			m.updateRollingRetransRate(tcpSnap, now)

			// Delta confirmed ACKed bytes -> Goodput Bps + recent TX ack activity
			if dt > 0.05 && tcpSnap.BytesAcked >= m.prevTCP.BytesAcked {
				dBytes := float64(tcpSnap.BytesAcked - m.prevTCP.BytesAcked)
				if dBytes > 0 {
					m.lastKernelAckAt = now
				}
				instBps := (dBytes * 8.0) / dt
				if m.goodputBps == 0 {
					m.goodputBps = instBps
				} else if instBps > 0 {
					m.goodputBps = m.goodputBps*0.6 + instBps*0.4
				}
			}
		} else {
			m.tcpHistory = append(m.tcpHistory, tcpHistSample{
				at:           now,
				segsOut:      tcpSnap.SegsOut,
				totalRetrans: tcpSnap.TotalRetrans,
			})
		}

		m.prevTCP = tcpSnap
		m.hasPrevTCP = true
		m.lastSampleAt = now
	}

	rtt, ewmaRTT, rttVar, jitter, txLoss, rxLoss, burstLoss := m.probes.StatsAt(now)
	if tcpSnap.Available && tcpSnap.RTTVar > rttVar {
		rttVar = tcpSnap.RTTVar
	}
	if rtt == 0 && tcpSnap.RTT > 0 {
		rtt = tcpSnap.RTT
	}
	if ewmaRTT == 0 && tcpSnap.RTT > 0 {
		ewmaRTT = tcpSnap.RTT
	}

	// Effective loss merges directional probe loss with local & peer kernel TCP retransmission ratios
	effTxLoss := math.Max(txLoss, m.retransRate)
	effRxLoss := math.Max(rxLoss, m.peerReportedTxLoss)
	effLoss := math.Max(effTxLoss, effRxLoss)

	sinceSeen := now.Sub(m.lastSeenAt)
	if sinceSeen < 0 {
		sinceSeen = 0
	}
	keepaliveOK := m.connected && !m.keepaliveDead && (deadTimeout <= 0 || sinceSeen < deadTimeout)

	// App data-plane stall watch: catches stream/payload stalls even while keepalives keep ACKing
	appStalled := m.appWatchdog.Observe(m.appBytesPending, m.appBytesConfirmed, keepaliveOK, now)
	// Kernel TCP socket queue stall watch
	var tcpStalled bool
	if tcpSnap.Available {
		kernelPending := uint64(tcpSnap.Unacked) + uint64(tcpSnap.NotsentBytes)
		tcpStalled = m.tcpWatchdog.Observe(kernelPending, tcpSnap.BytesAcked, keepaliveOK, now)
	}
	stalled := appStalled || tcpStalled

	// Evaluate ONE_WAY detection
	rxSilentWin := deadTimeout / 2
	if rxSilentWin <= 0 {
		rxSilentWin = 4 * time.Second
	}
	recentKernelTX := sinceSeen > rxSilentWin && !m.lastKernelAckAt.IsZero() && now.Sub(m.lastKernelAckAt) <= rxSilentWin
	oneWayDir, oneWayReason := m.probes.DetectOneWay(now, m.thresholds.OneWayMisses, rxSilentWin, recentKernelTX)

	recentHealthy := m.probes.RecentHealthy() && (m.thresholds.DownLoss <= 0 ||
		(m.retransRate < m.thresholds.DownLoss && m.peerReportedTxLoss < m.thresholds.DownLoss))

	state, owDir, reason := ClassifyState(ClassifyInput{
		Connected:     m.connected,
		KeepaliveDead: m.keepaliveDead,
		TimeSinceSeen: sinceSeen,
		DegradedAfter: degradedAfter,
		ProgressStall: stalled,
		OneWayDir:     oneWayDir,
		OneWayReason:  oneWayReason,
		EWMARTT:       ewmaRTT,
		LossRate:      effLoss,
		RecentHealthy: recentHealthy,
		Thresholds:    m.thresholds,
	})
	if m.connected && m.probes.peerAckHighest > 0 && (state == StateDown || state == StateOneWay) &&
		m.lastMetrics.State != StateDown && m.lastMetrics.State != StateOneWay {
		m.probes.noteOutage()
	}
	if state == StateStalled && !tcpStalled {
		reason = "stream flow-control backpressure stalled while transport remained responsive"
	}

	// Stability starts at 0.6 and climbs toward 1.0 over continuous healthy seconds
	uptimeSec := now.Sub(m.createdAt).Seconds()
	stability := 0.6 + 0.4*(1.0-math.Exp(-uptimeSec/30.0))

	adapHB, adapDeg, adapDead := AdaptiveTimers(ewmaRTT, rttVar, m.thresholds)

	metrics := Metrics{
		State:               state,
		Reason:              reason,
		OneWayDir:           owDir,
		RTT:                 rtt,
		EWMARTT:             ewmaRTT,
		RTTVar:              rttVar,
		Jitter:              jitter,
		MinRTT:              tcpSnap.MinRTT,
		LossRate:            effLoss,
		TxLossRate:          effTxLoss,
		RxLossRate:          effRxLoss,
		BurstLoss:           burstLoss,
		GoodputBps:          m.goodputBps,
		StreamOpenDelay:     m.streamOpenDelay,
		StreamResets:        m.streamResets,
		TransportStalled:    tcpStalled,
		RetransRate:         m.retransRate,
		TotalRetrans:        tcpSnap.TotalRetrans,
		Unacked:             tcpSnap.Unacked,
		NotsentBytes:        tcpSnap.NotsentBytes,
		Stability:           stability,
		AdaptiveHeartbeat:   adapHB,
		AdaptiveDegraded:    adapDeg,
		AdaptiveDeadTimeout: adapDead,
		SampledAt:           now,
		LastProbeReceivedAt: m.probes.lastRxAt,
		LastProbeAckedAt:    m.probes.lastPeerAckAt,
	}
	metrics.Score = ScorePath(metrics, m.weights, m.thresholds)

	m.lastMetrics = metrics
	return metrics
}

// Snapshot returns the last evaluated health Metrics.
func (m *Monitor) Snapshot() Metrics {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastMetrics
}

func (m *Monitor) updateRollingRetransRate(tcpSnap TCPInfoSnapshot, now time.Time) {
	m.tcpHistory = append(m.tcpHistory, tcpHistSample{
		at:           now,
		segsOut:      tcpSnap.SegsOut,
		totalRetrans: tcpSnap.TotalRetrans,
	})

	anchorIdx := 0
	for i := len(m.tcpHistory) - 1; i >= 0; i-- {
		if now.Sub(m.tcpHistory[i].at) >= tcpRetransWindow {
			anchorIdx = i
			break
		}
	}
	anchor := m.tcpHistory[anchorIdx]
	if anchorIdx > 0 {
		copy(m.tcpHistory, m.tcpHistory[anchorIdx:])
		m.tcpHistory = m.tcpHistory[:len(m.tcpHistory)-anchorIdx]
	}

	var winSegs, winRetrans uint32
	if tcpSnap.SegsOut >= anchor.segsOut {
		winSegs = tcpSnap.SegsOut - anchor.segsOut
	}
	if tcpSnap.TotalRetrans >= anchor.totalRetrans {
		winRetrans = tcpSnap.TotalRetrans - anchor.totalRetrans
	}

	var instRetrans uint32
	if tcpSnap.TotalRetrans >= m.prevTCP.TotalRetrans {
		instRetrans = tcpSnap.TotalRetrans - m.prevTCP.TotalRetrans
	}

	switch {
	case winSegs > 0 && winRetrans > 0:
		denom := math.Max(float64(winSegs), tcpRetransMinSegs)
		winRate := clamp01(float64(winRetrans) / denom)
		if instRetrans == 0 && m.retransRate > winRate {
			m.retransRate = m.retransRate*0.5 + winRate*0.5
		} else {
			m.retransRate = m.retransRate*0.35 + winRate*0.65
		}
	case winRetrans == 0 && m.retransRate > 0 && (winSegs >= uint32(tcpRetransMinSegs) || (now.Sub(anchor.at) >= tcpRetransWindow && tcpSnap.Unacked == 0)):
		if winSegs >= uint32(tcpRetransMinSegs) {
			m.retransRate *= 0.35
		} else {
			m.retransRate *= 0.65
		}
	}

	if m.retransRate < 0.0001 {
		m.retransRate = 0
	}
}

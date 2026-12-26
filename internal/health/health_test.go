package health

import (
	"errors"
	"math"
	"testing"
	"time"
)

func TestScoreMasterPlanExample(t *testing.T) {
	w := DefaultWeights()
	th := DefaultThresholds()

	// Exact Master Plan Section 6 benchmark:
	// Path A: 40ms RTT, 8% packet loss, 5 Mbps goodput
	// Path B: 65ms RTT, 0.2% packet loss, 80 Mbps goodput
	// Path B MUST strictly outscore Path A despite 25ms higher latency.
	pathA := Metrics{
		State:       StateDegraded,
		EWMARTT:     40 * time.Millisecond,
		Jitter:      5 * time.Millisecond,
		LossRate:    0.08,
		BurstLoss:   0.10,
		RetransRate: 0.08,
		GoodputBps:  5 * 1000 * 1000,
		Stability:   0.90,
	}
	pathB := Metrics{
		State:       StateUp,
		EWMARTT:     65 * time.Millisecond,
		Jitter:      2 * time.Millisecond,
		LossRate:    0.002,
		BurstLoss:   0.002,
		RetransRate: 0.002,
		GoodputBps:  80 * 1000 * 1000,
		Stability:   0.98,
	}

	scoreA := ScorePath(pathA, w, th)
	scoreB := ScorePath(pathB, w, th)

	if scoreB <= scoreA {
		t.Fatalf("expected clean Path B (65ms/0.2%%/80Mbps) to outscore lossy Path A (40ms/8%%/5Mbps); got scoreB=%.2f <= scoreA=%.2f",
			scoreB, scoreA)
	}
	// Also test pure subscore comparison even before state downgrade penalty
	pathAUp := pathA
	pathAUp.State = StateUp
	scoreAUp := ScorePath(pathAUp, w, th)
	if scoreB <= scoreAUp {
		t.Fatalf("expected clean Path B to beat Path A even under equal StateUp; got scoreB=%.2f <= scoreAUp=%.2f",
			scoreB, scoreAUp)
	}
}

func TestDirectionalProbeLossPercentagesAndOneWay(t *testing.T) {
	cases := []struct {
		name     string
		dropMod  int // drop every k-th probe (e.g. 20=5%, 10=10%, 5=20%)
		wantLoss float64
		tol      float64
	}{
		{name: "loss_5pct", dropMod: 20, wantLoss: 0.05, tol: 0.02},
		{name: "loss_10pct", dropMod: 10, wantLoss: 0.10, tol: 0.025},
		{name: "loss_20pct", dropMod: 5, wantLoss: 0.20, tol: 0.03},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := NewProbeTracker()
			b := NewProbeTracker()
			now := time.Now().UTC()

			for i := 1; i <= 64; i++ {
				now = now.Add(100 * time.Millisecond)
				hdrA := a.NextOutgoing(now)
				// Simulate packet loss on A -> B direction without clock synchronization
				if i%tc.dropMod != 0 {
					b.RecordIncoming(hdrA, 25*time.Millisecond, now)
				}
				hdrB := b.NextOutgoing(now)
				a.RecordIncoming(hdrB, 25*time.Millisecond, now)
			}

			rxLossOnB := b.RxLossRate()
			txLossOnA := a.TxLossRate()
			if math.Abs(rxLossOnB-tc.wantLoss) > tc.tol {
				t.Fatalf("RxLossRate=%.4f outside expected %.4f +- %.4f", rxLossOnB, tc.wantLoss, tc.tol)
			}
			if math.Abs(txLossOnA-tc.wantLoss) > tc.tol {
				t.Fatalf("TxLossRate=%.4f outside expected %.4f +- %.4f", txLossOnA, tc.wantLoss, tc.tol)
			}
		})
	}

	// Test asymmetric ONE_WAY_OUTBOUND + recovery via Monitor
	th := DefaultThresholds()
	th.OneWayMisses = 3
	mon := NewMonitor(DefaultWeights(), th)
	base := time.Now().UTC()

	// Healthy warm-up (3 bidirectional probes)
	for i := 1; i <= 3; i++ {
		ts := base.Add(time.Duration(i) * time.Second)
		_ = mon.NextProbe(ts)
		mon.RecordProbeAck(ProbeHeader{
			Seq:         uint64(i),
			AckedSeq:    uint64(i),
			AckedBitmap: (uint64(1) << i) - 1,
		}, 20*time.Millisecond, ts)
	}
	snapHealthy := mon.Sample(nil, 4*time.Second, 8*time.Second, base.Add(3500*time.Millisecond))
	if snapHealthy.State != StateUp {
		t.Fatalf("expected UP after warm-up, got %s (%s)", snapHealthy.State, snapHealthy.Reason)
	}

	// Asymmetric failure: B keeps reaching A (Seq advances 4..7), while A's probes stop reaching B (AckedSeq stuck at 3)
	for i := 4; i <= 7; i++ {
		ts := base.Add(time.Duration(i) * time.Second)
		_ = mon.NextProbe(ts)
		mon.RecordProbeAck(ProbeHeader{
			Seq:         uint64(i),
			AckedSeq:    3,
			AckedBitmap: 0b111,
		}, 20*time.Millisecond, ts)
	}
	snapOneWay := mon.Sample(nil, 4*time.Second, 8*time.Second, base.Add(7100*time.Millisecond))
	if snapOneWay.State != StateOneWay || snapOneWay.OneWayDir != OneWayOutbound {
		t.Fatalf("expected StateOneWay(outbound), got state=%s dir=%s reason=%q",
			snapOneWay.State, snapOneWay.OneWayDir, snapOneWay.Reason)
	}

	// Recovery once peer begins acking again
	tsRec := base.Add(8 * time.Second)
	_ = mon.NextProbe(tsRec)
	mon.RecordProbeAck(ProbeHeader{
		Seq:         8,
		AckedSeq:    8,
		AckedBitmap: 0b11111111,
	}, 22*time.Millisecond, tsRec)
	snapRecovered := mon.Sample(nil, 4*time.Second, 8*time.Second, base.Add(8100*time.Millisecond))
	if snapRecovered.State != StateUp {
		t.Fatalf("expected recovery to UP, got %s (%s)", snapRecovered.State, snapRecovered.Reason)
	}
}

func TestDelayedProbeBacklogDoesNotDelayRecovery(t *testing.T) {
	monitor := NewMonitor(DefaultWeights(), DefaultThresholds())
	base := time.Now().UTC()
	const healthyRTT = 70 * time.Millisecond
	ack := func(seq uint64, rtt time.Duration, at time.Time) {
		monitor.RecordProbeAck(ProbeHeader{
			Seq: seq, AckedSeq: seq, AckedBitmap: (uint64(1) << seq) - 1,
		}, rtt, at)
	}
	for i := 1; i <= 4; i++ {
		sent := base.Add(time.Duration(i) * time.Second)
		monitor.NextProbe(sent)
		ack(uint64(i), healthyRTT, sent.Add(healthyRTT))
	}

	for _, second := range []int{6, 9, 12, 15, 18} {
		monitor.NextProbe(base.Add(time.Duration(second) * time.Second))
	}
	if got := monitor.Sample(nil, 20*time.Second, 40*time.Second, base.Add(21*time.Second)); got.State != StateDown {
		t.Fatalf("expected outage before delayed ACKs, got %s (%s)", got.State, got.Reason)
	}

	resumed := base.Add(26 * time.Second)
	ack(5, 20*time.Second, resumed)
	ack(6, 0, resumed.Add(time.Millisecond))
	ack(7, 14*time.Second+2*time.Millisecond, resumed.Add(2*time.Millisecond))
	ack(8, 0, resumed.Add(3*time.Millisecond))
	ack(9, 8*time.Second+4*time.Millisecond, resumed.Add(4*time.Millisecond))
	buffered := monitor.Sample(nil, 20*time.Second, 40*time.Second, resumed.Add(5*time.Millisecond))
	if buffered.LossRate != 0 || buffered.EWMARTT != healthyRTT || buffered.AdaptiveHeartbeat == 10*time.Second {
		t.Fatalf("buffered ACKs should clear loss without inflating RTT or heartbeat: %+v", buffered)
	}
	if !buffered.LastProbeAckedAt.IsZero() {
		t.Fatalf("buffered ACKs must not confirm recovery: %v", buffered.LastProbeAckedAt)
	}

	fresh := resumed.Add(20 * time.Millisecond)
	monitor.NextProbe(fresh)
	ackedAt := fresh.Add(80 * time.Millisecond)
	ack(10, 80*time.Millisecond, ackedAt)
	recovered := monitor.Sample(nil, 20*time.Second, 40*time.Second, ackedAt)
	if recovered.State != StateUp || !recovered.LastProbeAckedAt.Equal(ackedAt) || recovered.RTT != 80*time.Millisecond {
		t.Fatalf("expected a fresh round trip to confirm recovery: %+v", recovered)
	}

	fresh = ackedAt.Add(time.Second)
	monitor.NextProbe(fresh)
	ack(11, 2*time.Second, fresh.Add(2*time.Second))
	slow := monitor.Sample(nil, 20*time.Second, 40*time.Second, fresh.Add(2*time.Second))
	if slow.State != StateDegraded || slow.RTT != 2*time.Second {
		t.Fatalf("expected genuinely slow probes after recovery to remain visible: %+v", slow)
	}
}

func TestProgressWatchdogStalledDetection(t *testing.T) {
	th := DefaultThresholds()
	th.StallTimeout = 2 * time.Second
	th.MinStallPending = 100

	mon := NewMonitor(DefaultWeights(), th)
	base := time.Now().UTC()

	// Feed healthy heartbeats + pending outbound data with zero confirmed progress
	var snap Metrics
	for sec := 0; sec <= 3; sec++ {
		ts := base.Add(time.Duration(sec) * time.Second)
		_ = mon.NextProbe(ts)
		mon.RecordProbeAck(ProbeHeader{
			Seq:         uint64(sec + 1),
			AckedSeq:    uint64(sec + 1),
			AckedBitmap: (uint64(1) << (sec + 1)) - 1,
		}, 15*time.Millisecond, ts)
		mon.RecordStreamProgress(64*1024, 0) // 64 KiB queued, 0 confirmed bytes!
		snap = mon.Sample(nil, 6*time.Second, 12*time.Second, ts)
	}

	if snap.State != StateStalled {
		t.Fatalf("expected StateStalled when queued data stalls despite healthy keepalive, got %s (%s)",
			snap.State, snap.Reason)
	}
	if snap.Score > 5.0 {
		t.Fatalf("expected heavily penalized score <= 5.0 for STALLED path, got %.2f", snap.Score)
	}
	if snap.TransportStalled {
		t.Fatalf("expected app-only stream stall to keep TransportStalled=false")
	}

	// Forward data progress resumes -> STALLED must clear immediately to UP
	mon.RecordStreamProgress(0, 64*1024)
	snapClear := mon.Sample(nil, 6*time.Second, 12*time.Second, base.Add(4*time.Second))
	if snapClear.State != StateUp {
		t.Fatalf("expected UP after forward data progress resumed, got %s", snapClear.State)
	}
}

func TestAdaptiveTimersAndJitter(t *testing.T) {
	th := DefaultThresholds()

	hbLow, degLow, deadLow := AdaptiveTimers(10*time.Millisecond, 2*time.Millisecond, th)
	hbHigh, degHigh, deadHigh := AdaptiveTimers(400*time.Millisecond, 80*time.Millisecond, th)

	if hbLow < th.MinHeartbeat || deadLow < th.MinDeadTimeout {
		t.Fatalf("low RTT adaptive timers below floor: hb=%v dead=%v", hbLow, deadLow)
	}
	if hbHigh <= hbLow || deadHigh <= deadLow {
		t.Fatalf("expected higher RTT+variance to widen adaptive timers: low=(%v,%v) high=(%v,%v)",
			hbLow, deadLow, hbHigh, deadHigh)
	}
	if degLow >= deadLow || degHigh >= deadHigh {
		t.Fatalf("expected degraded < dead: low=(%v,%v) high=(%v,%v)", degLow, deadLow, degHigh, deadHigh)
	}

	// Verify RFC3550 jitter grows smoothly under oscillating RTTs
	pt := NewProbeTracker()
	now := time.Now().UTC()
	rtts := []time.Duration{
		20 * time.Millisecond, 90 * time.Millisecond,
		25 * time.Millisecond, 110 * time.Millisecond,
		20 * time.Millisecond, 100 * time.Millisecond,
	}
	for i, rtt := range rtts {
		hdr := pt.NextOutgoing(now)
		pt.RecordIncoming(ProbeHeader{Seq: uint64(i + 1), AckedSeq: hdr.Seq, AckedBitmap: 1}, rtt, now)
		now = now.Add(100 * time.Millisecond)
	}
	_, _, rttVar, jitter, _, _, _ := pt.Stats()
	if jitter <= 0 || rttVar <= 0 {
		t.Fatalf("expected positive jitter & rttVar under oscillating RTTs, got jitter=%v rttVar=%v", jitter, rttVar)
	}
}

func TestOneWayInboundAndStreamResets(t *testing.T) {
	th := DefaultThresholds()
	th.OneWayMisses = 3
	mon := NewMonitor(DefaultWeights(), th)
	base := time.Now().UTC()

	// Warm up 3 bidirectional probes
	for i := 1; i <= 3; i++ {
		ts := base.Add(time.Duration(i) * time.Second)
		_ = mon.NextProbe(ts)
		mon.RecordProbeAck(ProbeHeader{
			Seq:         uint64(i),
			AckedSeq:    uint64(i),
			AckedBitmap: (uint64(1) << i) - 1,
		}, 20*time.Millisecond, ts)
	}

	// Silence inbound probes past rxSilentWin (5s = deadTimeout/2) while kernel TX ACKs advance
	silenceTS := base.Add(9 * time.Second)
	mon.mu.Lock()
	mon.lastKernelAckAt = base.Add(8500 * time.Millisecond)
	mon.mu.Unlock()

	snapInbound := mon.Sample(nil, 4*time.Second, 10*time.Second, silenceTS)
	if snapInbound.State != StateOneWay || snapInbound.OneWayDir != OneWayInbound {
		t.Fatalf("expected StateOneWay(inbound) when inbound silent and kernel TX active, got state=%s dir=%s reason=%q",
			snapInbound.State, snapInbound.OneWayDir, snapInbound.Reason)
	}
	if snapInbound.Score > 5.0 {
		t.Fatalf("expected ONE_WAY score <= 5.0, got %.2f", snapInbound.Score)
	}

	// Verify total blackout without kernel TX progress does NOT falsely trigger OneWayInbound
	monBlackhole := NewMonitor(DefaultWeights(), th)
	for i := 1; i <= 3; i++ {
		ts := base.Add(time.Duration(i) * time.Second)
		_ = monBlackhole.NextProbe(ts)
		monBlackhole.RecordProbeAck(ProbeHeader{
			Seq:         uint64(i),
			AckedSeq:    uint64(i),
			AckedBitmap: (uint64(1) << i) - 1,
		}, 20*time.Millisecond, ts)
	}
	snapBlackhole := monBlackhole.Sample(nil, 4*time.Second, 10*time.Second, silenceTS)
	if snapBlackhole.State != StateDegraded {
		t.Fatalf("expected DEGRADED (not ONE_WAY) during total blackhole without TX ACKs, got %s (%s)",
			snapBlackhole.State, snapBlackhole.Reason)
	}

	// Verify link recovers promptly from prior high loss once recent probes turn clean
	monRec := NewMonitor(DefaultWeights(), th)
	for i := 1; i <= 12; i++ {
		ts := base.Add(time.Duration(i) * time.Second)
		_ = monRec.NextProbe(ts)
		// Drop probes 1..6 (50% historical outage), then cleanly ACK 7..12 (last 6 of 8 clean)
		if i >= 7 {
			monRec.RecordProbeAck(ProbeHeader{
				Seq:         uint64(i),
				AckedSeq:    uint64(i),
				AckedBitmap: (uint64(1) << (i - 6)) - 1,
			}, 20*time.Millisecond, ts)
		}
	}
	snapRec := monRec.Sample(nil, 4*time.Second, 10*time.Second, base.Add(12*time.Second))
	if snapRec.State != StateDegraded {
		t.Fatalf("expected rapid upgrade to DEGRADED (not stuck DOWN) after 6 clean probes post-outage, got %s (%s)",
			snapRec.State, snapRec.Reason)
	}

	// Verify stream resets lower score and MarkDisconnected yields StateDown with score 0
	monScore := NewMonitor(DefaultWeights(), th)
	baseSnap := monScore.Sample(nil, 4*time.Second, 10*time.Second, base.Add(5*time.Second))
	for i := 0; i < 4; i++ {
		monScore.RecordStreamOpen(10*time.Millisecond, errors.New("stream reset"))
	}
	resetSnap := monScore.Sample(nil, 4*time.Second, 10*time.Second, base.Add(6*time.Second))
	if resetSnap.Score >= baseSnap.Score {
		t.Fatalf("expected stream resets to reduce path score: before=%.2f after=%.2f", baseSnap.Score, resetSnap.Score)
	}

	// Verify PeerTxLoss propagates into RxLossRate/LossRate and clears cleanly
	monPeerLoss := NewMonitor(DefaultWeights(), th)
	_ = monPeerLoss.NextProbe(base)
	monPeerLoss.RecordProbeAck(ProbeHeader{Seq: 1, AckedSeq: 1, AckedBitmap: 1, PeerTxLoss: 0.12}, 25*time.Millisecond, base)
	ackHdr := monPeerLoss.AckProbe()
	if ackHdr.Seq != 0 || ackHdr.AckedSeq != 1 || ackHdr.AckedBitmap != 1 {
		t.Fatalf("unexpected AckProbe header: %+v", ackHdr)
	}
	peerLossSnap := monPeerLoss.Sample(nil, 4*time.Second, 10*time.Second, base.Add(time.Second))
	if peerLossSnap.RxLossRate < 0.11 || peerLossSnap.State != StateDegraded {
		t.Fatalf("expected DEGRADED with RxLossRate>=0.12 from PeerTxLoss, got state=%s rx=%.3f",
			peerLossSnap.State, peerLossSnap.RxLossRate)
	}
	monPeerLoss.RecordProbeAck(ProbeHeader{Seq: 2, AckedSeq: 1, AckedBitmap: 1, PeerTxLoss: 0}, 25*time.Millisecond, base.Add(2*time.Second))
	clearedSnap := monPeerLoss.Sample(nil, 4*time.Second, 10*time.Second, base.Add(2*time.Second))
	if clearedSnap.State != StateUp {
		t.Fatalf("expected UP after PeerTxLoss cleared, got %s (%s)", clearedSnap.State, clearedSnap.Reason)
	}

	monScore.MarkDisconnected(true)
	downSnap := monScore.Sample(nil, 4*time.Second, 10*time.Second, base.Add(7*time.Second))
	if downSnap.State != StateDown || downSnap.Score != 0 {
		t.Fatalf("expected DOWN score=0, got state=%s score=%.2f", downSnap.State, downSnap.Score)
	}
}

func TestProbeTrackerIgnoresRepeatedStaleAckForRTT(t *testing.T) {
	pt := NewProbeTracker()
	t0 := time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC)

	p1 := pt.NextOutgoing(t0)
	if p1.Seq != 1 {
		t.Fatalf("expected seq 1, got %d", p1.Seq)
	}

	// Initial Pong ACKs seq 1 with real 15ms RTT
	pt.RecordIncoming(ProbeHeader{Seq: 1, AckedSeq: 1, AckedBitmap: 1}, 15*time.Millisecond, t0.Add(15*time.Millisecond))
	_, ewmaBefore, _, _, _, _, _ := pt.Stats()
	if ewmaBefore != 15*time.Millisecond {
		t.Fatalf("expected initial ewma 15ms, got %v", ewmaBefore)
	}

	// Outbound breaks while peer keeps sending Pings (sampleRTT=0) still echoing stale AckedSeq=1 two seconds later
	_ = pt.NextOutgoing(t0.Add(2 * time.Second))
	_ = pt.NextOutgoing(t0.Add(2500 * time.Millisecond))
	_ = pt.NextOutgoing(t0.Add(3 * time.Second))
	pt.RecordIncoming(ProbeHeader{Seq: 2, AckedSeq: 1, AckedBitmap: 1}, 0, t0.Add(2*time.Second))
	pt.RecordIncoming(ProbeHeader{Seq: 3, AckedSeq: 1, AckedBitmap: 1}, 0, t0.Add(3*time.Second))

	rttAfter, ewmaAfter, _, _, _, _, _ := pt.Stats()
	if rttAfter != 15*time.Millisecond || ewmaAfter != 15*time.Millisecond {
		t.Fatalf("repeated stale AckedSeq=1 polluted RTT/EWMA: rtt=%v ewma=%v", rttAfter, ewmaAfter)
	}

	dir, _ := pt.DetectOneWay(t0.Add(3*time.Second), 3, 4*time.Second, false)
	if dir != OneWayOutbound {
		t.Fatalf("expected OneWayOutbound, got %s", dir)
	}
}

func TestMonitorRollingRetransWindowAvoidsBurstSpikes(t *testing.T) {
	th := DefaultThresholds()
	mon := NewMonitor(DefaultWeights(), th)
	base := time.Date(2026, 11, 9, 12, 30, 0, 0, time.UTC)

	// Feed 1.0s of 5% steady traffic, then inject a 200ms SACK recovery burst (dSegs=12, dRetrans=10)
	// A raw 200ms delta would spike to 83% inst (~39% retransRate); the >=1.2s rolling window stays ~5%.
	segs := uint32(100)
	retrans := uint32(0)
	for tick := 0; tick <= 6; tick++ {
		now := base.Add(time.Duration(tick) * 200 * time.Millisecond)
		if tick == 6 {
			segs += 12
			retrans += 10
		} else if tick > 0 {
			segs += 100
			retrans += 4
		}
		mon.mu.Lock()
		snap := TCPInfoSnapshot{
			Available:    true,
			RTT:          15 * time.Millisecond,
			SegsOut:      segs,
			TotalRetrans: retrans,
			BytesAcked:   uint64(segs) * 1400,
		}
		if tick == 0 {
			mon.tcpHistory = append(mon.tcpHistory, tcpHistSample{at: now, segsOut: snap.SegsOut, totalRetrans: snap.TotalRetrans})
		} else {
			mon.updateRollingRetransRate(snap, now)
		}
		mon.prevTCP = snap
		mon.hasPrevTCP = true
		mon.lastSampleAt = now
		rate := mon.retransRate
		mon.mu.Unlock()

		if rate > 0.10 {
			t.Fatalf("tick %d spiked retransRate to %.2f%% despite 1.2s rolling window (~5%%)", tick, rate*100)
		}
	}
}

func TestMonitorRollingRetransWindowSmallSampleFloor(t *testing.T) {
	th := DefaultThresholds()
	if th.DegradedLoss != 0.03 {
		t.Fatalf("expected DegradedLoss threshold to remain 3%%, got %.4f", th.DegradedLoss)
	}

	mon := NewMonitor(DefaultWeights(), th)
	base := time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)

	// 1-2 isolated TLP / spurious retransmissions on a 60-segment window must NOT cross 3% DegradedLoss.
	mon.mu.Lock()
	mon.tcpHistory = append(mon.tcpHistory, tcpHistSample{at: base, segsOut: 10, totalRetrans: 0})
	mon.prevTCP = TCPInfoSnapshot{Available: true, SegsOut: 10, TotalRetrans: 0}
	mon.hasPrevTCP = true
	mon.lastSampleAt = base
	for i := 1; i <= 5; i++ {
		now := base.Add(time.Duration(i) * 100 * time.Millisecond)
		snap := TCPInfoSnapshot{
			Available:    true,
			RTT:          5 * time.Millisecond,
			SegsOut:      10 + uint32(i*12), // 60 segments total over 500ms
			TotalRetrans: 2,                 // 2 isolated retransmits at burst start
		}
		mon.updateRollingRetransRate(snap, now)
		mon.prevTCP = snap
		mon.lastSampleAt = now
	}
	lowSampleRate := mon.retransRate
	mon.mu.Unlock()

	if lowSampleRate >= th.DegradedLoss {
		t.Fatalf("expected 2 isolated retransmits over 60 segments to stay below 3%% DegradedLoss, got %.4f", lowSampleRate)
	}

	// Genuine >=3% loss (5 retransmits over 100 segments = 5%) MUST exceed DegradedLoss and trigger DEGRADED.
	monLoss := NewMonitor(DefaultWeights(), th)
	monLoss.mu.Lock()
	monLoss.tcpHistory = append(monLoss.tcpHistory, tcpHistSample{at: base, segsOut: 0, totalRetrans: 0})
	monLoss.prevTCP = TCPInfoSnapshot{Available: true, SegsOut: 0, TotalRetrans: 0}
	monLoss.hasPrevTCP = true
	monLoss.lastSampleAt = base
	for i := 1; i <= 5; i++ {
		now := base.Add(time.Duration(i) * 200 * time.Millisecond)
		snap := TCPInfoSnapshot{
			Available:    true,
			RTT:          15 * time.Millisecond,
			SegsOut:      uint32(i * 20),
			TotalRetrans: uint32(i), // 5% steady loss
		}
		monLoss.updateRollingRetransRate(snap, now)
		monLoss.prevTCP = snap
		monLoss.lastSampleAt = now
	}
	steadyLossRate := monLoss.retransRate
	monLoss.mu.Unlock()

	if steadyLossRate < th.DegradedLoss {
		t.Fatalf("expected 5%% steady retransmission loss to exceed 3%% DegradedLoss, got %.4f", steadyLossRate)
	}
}

func TestProbeTrackerInFlightTailVsRealLoss(t *testing.T) {
	th := DefaultThresholds()
	if th.DegradedLoss != 0.03 {
		t.Fatalf("expected DegradedLoss threshold to remain 3%%, got %.4f", th.DegradedLoss)
	}

	mon := NewMonitor(DefaultWeights(), th)
	base := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)

	// 31 healthy probes ACKed every 40ms
	for i := 1; i <= 31; i++ {
		ts := base.Add(time.Duration(i) * 40 * time.Millisecond)
		_ = mon.NextProbe(ts)
		mon.RecordProbeAck(ProbeHeader{
			Seq:         uint64(i),
			AckedSeq:    uint64(i),
			AckedBitmap: (uint64(1) << i) - 1,
		}, 10*time.Millisecond, ts)
	}

	// Simulate brief mux flush during an intentional client stream abort:
	// 2 consecutive 40ms probes (#32, #33) are still in flight (< 200ms old).
	ts32 := base.Add(32 * 40 * time.Millisecond)
	ts33 := base.Add(33 * 40 * time.Millisecond)
	_ = mon.NextProbe(ts32)
	_ = mon.NextProbe(ts33)

	// Sample 20ms after #33 (probe #32 is only 60ms old -> still in flight, NOT lost).
	snapInFlight := mon.Sample(nil, 400*time.Millisecond, 1200*time.Millisecond, ts33.Add(20*time.Millisecond))
	if snapInFlight.State != StateUp || snapInFlight.TxLossRate != 0 {
		t.Fatalf("in-flight probes during stream abort flush must not degrade path: state=%s txLoss=%.4f reason=%q",
			snapInFlight.State, snapInFlight.TxLossRate, snapInFlight.Reason)
	}

	// If those 2 probes genuinely stall beyond flight grace (300ms later, still unacked),
	// real tail loss (~6.1%) MUST exceed 3% DegradedLoss and move the path to DEGRADED.
	snapStalledTail := mon.Sample(nil, 400*time.Millisecond, 1200*time.Millisecond, ts33.Add(300*time.Millisecond))
	if snapStalledTail.State != StateDegraded || snapStalledTail.TxLossRate < th.DegradedLoss {
		t.Fatalf("genuinely unacked probes past flight grace must degrade path: state=%s txLoss=%.4f reason=%q",
			snapStalledTail.State, snapStalledTail.TxLossRate, snapStalledTail.Reason)
	}

	// Real mid-window packet loss (~4.9%: probes #20 and #40 dropped and confirmed by #41 ACK bitmap)
	// MUST immediately trigger DEGRADED.
	monDrop := NewMonitor(DefaultWeights(), th)
	var bm uint64
	for i := 1; i <= 41; i++ {
		ts := base.Add(time.Duration(i) * 40 * time.Millisecond)
		_ = monDrop.NextProbe(ts)
		if i%20 == 0 {
			bm <<= 1 // dropped probe (bit=0)
		} else {
			bm = (bm << 1) | 1
			monDrop.RecordProbeAck(ProbeHeader{
				Seq:         uint64(i),
				AckedSeq:    uint64(i),
				AckedBitmap: bm,
			}, 12*time.Millisecond, ts)
		}
	}
	snapRealLoss := monDrop.Sample(nil, 400*time.Millisecond, 1200*time.Millisecond, base.Add(42*40*time.Millisecond))
	if snapRealLoss.State != StateDegraded || snapRealLoss.TxLossRate < th.DegradedLoss {
		t.Fatalf("real 5%% probe loss must trigger DEGRADED: state=%s txLoss=%.4f reason=%q",
			snapRealLoss.State, snapRealLoss.TxLossRate, snapRealLoss.Reason)
	}
}

func TestOneWayRequiresInboundTrafficDuringMisses(t *testing.T) {
	tracker := NewProbeTracker()
	start := time.Now()
	for i := 1; i <= 3; i++ {
		now := start.Add(time.Duration(i) * time.Second)
		probe := tracker.NextOutgoing(now)
		tracker.RecordIncoming(ProbeHeader{Seq: probe.Seq, AckedSeq: probe.Seq, AckedBitmap: 7}, time.Millisecond, now.Add(time.Millisecond))
	}
	for i := 4; i <= 6; i++ {
		tracker.NextOutgoing(start.Add(time.Duration(i) * time.Second))
	}
	now := start.Add(6100 * time.Millisecond)
	if actual, _ := tracker.DetectOneWay(now, 3, 4*time.Second, false); actual != OneWayNone {
		t.Fatalf("both directions went silent: got %s", actual)
	}
	tracker.RecordIncoming(ProbeHeader{Seq: 4, AckedSeq: 3, AckedBitmap: 7}, 0, now)
	if actual, _ := tracker.DetectOneWay(now, 3, 4*time.Second, false); actual != OneWayOutbound {
		t.Fatalf("inbound probes survived: got %s", actual)
	}
}

func TestAsymmetricJitterKeepsHeartbeatInsidePeerBudget(t *testing.T) {
	th := DefaultThresholds()
	_, _, peerDead := AdaptiveTimers(10*time.Millisecond, time.Millisecond, th)
	for _, jitter := range []time.Duration{time.Millisecond, 200 * time.Millisecond, time.Second} {
		hb, _, localDead := AdaptiveTimers(250*time.Millisecond, jitter, th)
		if hb*4 > peerDead || hb < th.MinHeartbeat || localDead < peerDead {
			t.Fatalf("jitter %v led to heartbeat %v, local dead %v, peer dead %v", jitter, hb, localDead, peerDead)
		}
	}
}

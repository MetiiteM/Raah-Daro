package congestion

import (
	"time"

	"github.com/quic-go/quic-go/internal/monotime"
	"github.com/quic-go/quic-go/internal/protocol"
	"github.com/quic-go/quic-go/internal/utils"
)

const (
	brutalMinCWNDPackets = 8
	brutalMaxCWNDBytes   = protocol.ByteCount(16 * 1024 * 1024)
	brutalDefaultRTT     = 50 * time.Millisecond
	brutalMaxCompLoss    = 0.50
)

// BrutalSender implements an opt-in fixed-rate pacing congestion controller
// for high packet-loss filtered WAN paths where standard Cubic/Reno shrinks cwnd prematurely.
type BrutalSender struct {
	rttStats        *utils.RTTStats
	connStats       *utils.ConnectionStats
	pacer           *pacer
	maxDatagramSize protocol.ByteCount
	targetRate      Bandwidth

	clock  Clock
	window packetWindow
}

var (
	_ SendAlgorithm               = &BrutalSender{}
	_ SendAlgorithmWithDebugInfos = &BrutalSender{}
)

// NewBrutalSender creates a Brutal fixed-rate pacing controller targeting targetMbps (1..10000 Mbps).
func NewBrutalSender(
	rttStats *utils.RTTStats,
	connStats *utils.ConnectionStats,
	initialMaxDatagramSize protocol.ByteCount,
	targetMbps uint64,
) *BrutalSender {
	if initialMaxDatagramSize == 0 {
		initialMaxDatagramSize = protocol.InitialPacketSize
	}
	if targetMbps < 1 {
		targetMbps = 1
	} else if targetMbps > 10000 {
		targetMbps = 10000
	}
	rate := Bandwidth(targetMbps) * 1_000_000 * BitsPerSecond
	return &BrutalSender{
		rttStats:        rttStats,
		connStats:       connStats,
		pacer:           newPacer(),
		maxDatagramSize: initialMaxDatagramSize,
		targetRate:      rate,
		clock:           DefaultClock{},
	}
}

func (b *BrutalSender) effectiveRate() Bandwidth {
	loss := b.window.ratio(b.clock.Now())
	if loss <= 0 {
		return b.targetRate
	}
	if loss > brutalMaxCompLoss {
		loss = brutalMaxCompLoss
	}
	// Boost raw send rate up to 2x to absorb non-congestion loss while preserving steady goodput.
	scaled := uint64(float64(b.targetRate) / (1.0 - loss))
	maxRate := uint64(b.targetRate) * 2
	if scaled > maxRate {
		scaled = maxRate
	}
	if scaled < uint64(b.targetRate) {
		scaled = uint64(b.targetRate)
	}
	return Bandwidth(scaled)
}

func (b *BrutalSender) TimeUntilSend(_ protocol.ByteCount) monotime.Time {
	return b.pacer.TimeUntilSend(b.effectiveRate())
}

func (b *BrutalSender) HasPacingBudget(now monotime.Time) bool {
	return b.pacer.Budget(now, b.effectiveRate()) >= b.maxDatagramSize
}

func (b *BrutalSender) OnPacketSent(
	sentTime monotime.Time,
	_ protocol.ByteCount,
	_ protocol.PacketNumber,
	bytes protocol.ByteCount,
	_ bool,
) {
	b.pacer.SentPacket(sentTime, bytes, b.effectiveRate())
}

func (b *BrutalSender) CanSend(bytesInFlight protocol.ByteCount) bool {
	return bytesInFlight < b.GetCongestionWindow()
}

func (b *BrutalSender) MaybeExitSlowStart() {}

func (b *BrutalSender) OnPacketAcked(
	_ protocol.PacketNumber,
	_ protocol.ByteCount,
	_ protocol.ByteCount,
	_ monotime.Time,
) {
	b.window.record(b.clock.Now(), false)
	if b.connStats != nil {
		b.connStats.CongestionWindow.Store(uint64(b.GetCongestionWindow()))
	}
}

func (b *BrutalSender) OnCongestionEvent(_ protocol.PacketNumber, lostBytes, _ protocol.ByteCount) {
	if b.connStats != nil {
		b.connStats.PacketsLost.Add(1)
		b.connStats.BytesLost.Add(uint64(lostBytes))
	}
	b.window.record(b.clock.Now(), true)
	if b.connStats != nil {
		b.connStats.CongestionWindow.Store(uint64(b.GetCongestionWindow()))
	}
}

func (b *BrutalSender) OnSpuriousLoss(_ protocol.PacketNumber) {}

func (b *BrutalSender) OnRetransmissionTimeout(_ bool) {
	if b.connStats != nil {
		b.connStats.CongestionWindow.Store(uint64(b.GetCongestionWindow()))
	}
}

func (b *BrutalSender) SetMaxDatagramSize(s protocol.ByteCount) {
	if s > 0 {
		b.maxDatagramSize = s
		b.pacer.SetMaxDatagramSize(s)
	}
}

func (b *BrutalSender) InSlowStart() bool { return false }
func (b *BrutalSender) InRecovery() bool  { return false }

func (b *BrutalSender) GetCongestionWindow() protocol.ByteCount {
	var rtt time.Duration
	if b.rttStats != nil {
		rtt = b.rttStats.SmoothedRTT()
	}
	if rtt <= 0 {
		rtt = brutalDefaultRTT
	}
	bytesPerSec := uint64(b.effectiveRate() / BytesPerSecond)
	// Clamp before multiplying by nanoseconds, including RTTs near MaxInt64.
	if bytesPerSec > 0 && uint64(rtt) > uint64(brutalMaxCWNDBytes)*uint64(time.Second)/bytesPerSec {
		return brutalMaxCWNDBytes
	}
	bdp := protocol.ByteCount(bytesPerSec * uint64(rtt) / uint64(time.Second))
	cwnd := bdp * 3 / 2 // 1.5x BDP headroom for ACK jitter & FEC parity
	minCWND := b.maxDatagramSize * brutalMinCWNDPackets
	if cwnd < minCWND {
		cwnd = minCWND
	}
	if cwnd > brutalMaxCWNDBytes {
		cwnd = brutalMaxCWNDBytes
	}
	return cwnd
}

// One second of packet outcomes at 10 ms resolution, bounded independently
// of line rate. Both callback types use the same monotonic clock.
const windowTick = 10 * time.Millisecond

type outcomeCounts struct{ acked, lost uint64 }
type packetWindow struct {
	slots [time.Second / windowTick]outcomeCounts
	total outcomeCounts
	tick  int64
}

func (w *packetWindow) advance(now monotime.Time) {
	tick := int64(now) / int64(windowTick)
	if tick <= w.tick {
		return
	}
	if tick-w.tick >= int64(len(w.slots)) {
		*w = packetWindow{tick: tick}
		return
	}
	for w.tick < tick {
		w.tick++
		s := &w.slots[w.tick%int64(len(w.slots))]
		w.total.acked -= s.acked
		w.total.lost -= s.lost
		*s = outcomeCounts{}
	}
}
func (w *packetWindow) record(now monotime.Time, lost bool) {
	w.advance(now)
	s := &w.slots[w.tick%int64(len(w.slots))]
	if lost {
		s.lost++
		w.total.lost++
	} else {
		s.acked++
		w.total.acked++
	}
}
func (w *packetWindow) ratio(now monotime.Time) float64 {
	w.advance(now)
	if w.total.lost == 0 {
		return 0
	}
	return float64(w.total.lost) / float64(w.total.acked+w.total.lost)
}

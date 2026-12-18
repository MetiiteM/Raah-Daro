package health

import (
	"time"
)

// State represents the operational health classification of a tunnel path.
type State string

const (
	StateUp       State = "UP"
	StateDegraded State = "DEGRADED"
	StateOneWay   State = "ONE_WAY"
	StateStalled  State = "STALLED"
	StateDown     State = "DOWN"
)

// OneWayDirection identifies which traffic direction is failing when State is ONE_WAY.
type OneWayDirection string

const (
	OneWayNone     OneWayDirection = ""
	OneWayOutbound OneWayDirection = "outbound" // Peer probes arrive, local probes/data fail to reach peer
	OneWayInbound  OneWayDirection = "inbound"  // Local TX active/healthy, incoming peer traffic halted
)

// TCPInfoSnapshot holds passive kernel-level TCP socket telemetry (populated on Linux).
type TCPInfoSnapshot struct {
	Available    bool          `json:"available"`
	State        uint8         `json:"tcp_state,omitempty"`
	RTT          time.Duration `json:"rtt,omitempty"`
	RTTVar       time.Duration `json:"rtt_var,omitempty"`
	MinRTT       time.Duration `json:"min_rtt,omitempty"`
	Unacked      uint32        `json:"unacked,omitempty"`
	Lost         uint32        `json:"lost,omitempty"`
	Retrans      uint32        `json:"retrans,omitempty"`
	TotalRetrans uint32        `json:"total_retrans,omitempty"`
	SegsOut      uint32        `json:"segs_out,omitempty"`
	SegsIn       uint32        `json:"segs_in,omitempty"`
	NotsentBytes uint32        `json:"notsent_bytes,omitempty"`
	BytesAcked   uint64        `json:"bytes_acked,omitempty"`
	BytesSent    uint64        `json:"bytes_sent,omitempty"`
	BytesRetrans uint64        `json:"bytes_retrans,omitempty"`
}

// Metrics aggregates passive, active, and behavioral health signals for a path.
type Metrics struct {
	State               State           `json:"state"`
	Reason              string          `json:"reason,omitempty"`
	OneWayDir           OneWayDirection `json:"one_way_direction,omitempty"`
	RTT                 time.Duration   `json:"rtt"`
	EWMARTT             time.Duration   `json:"ewma_rtt"`
	RTTVar              time.Duration   `json:"rtt_var"`
	Jitter              time.Duration   `json:"jitter"`
	MinRTT              time.Duration   `json:"min_rtt,omitempty"`
	LossRate            float64         `json:"loss_rate"`    // Combined directional / kernel retransmit loss [0..1]
	TxLossRate          float64         `json:"tx_loss_rate"` // Outbound probe loss [0..1]
	RxLossRate          float64         `json:"rx_loss_rate"` // Inbound probe loss [0..1]
	BurstLoss           float64         `json:"burst_loss"`   // Max/recent burst loss [0..1]
	GoodputBps          float64         `json:"goodput_bps"`  // Estimated useful throughput in bits/sec
	StreamOpenDelay     time.Duration   `json:"stream_open_delay,omitempty"`
	StreamResets        uint64          `json:"stream_resets"`
	TransportStalled    bool            `json:"transport_stalled,omitempty"`
	RetransRate         float64         `json:"retrans_rate"` // Kernel TCP retransmission ratio [0..1]
	TotalRetrans        uint32          `json:"total_retrans"`
	Unacked             uint32          `json:"unacked"`
	NotsentBytes        uint32          `json:"notsent_bytes"`
	Stability           float64         `json:"stability"` // [0..1] continuity factor
	Score               float64         `json:"score"`     // Composite quality score [0..100]
	AdaptiveHeartbeat   time.Duration   `json:"adaptive_heartbeat"`
	AdaptiveDegraded    time.Duration   `json:"adaptive_degraded"`
	AdaptiveDeadTimeout time.Duration   `json:"adaptive_dead_timeout"`
	SampledAt           time.Time       `json:"sampled_at"`
	LastProbeReceivedAt time.Time       `json:"last_probe_received_at,omitzero"`
	LastProbeAckedAt    time.Time       `json:"last_probe_acked_at,omitzero"`
}

// Weights controls how normalized path metrics contribute to the composite health score.
type Weights struct {
	RTT       float64
	Jitter    float64
	Loss      float64
	Burst     float64
	Goodput   float64
	Retrans   float64
	Stability float64
}

// DefaultWeights balances reliability (loss/retrans/stability) ahead of raw latency,
// ensuring clean low-loss links beat slightly lower-RTT lossy links.
func DefaultWeights() Weights {
	return Weights{
		RTT:       0.14,
		Jitter:    0.08,
		Loss:      0.34,
		Burst:     0.10,
		Goodput:   0.16,
		Retrans:   0.10,
		Stability: 0.08,
	}
}

// Thresholds defines classification limits and adaptive timer bounds.
type Thresholds struct {
	DegradedRTT     time.Duration
	DegradedLoss    float64
	DownLoss        float64
	OneWayMisses    int
	StallTimeout    time.Duration
	MinStallPending uint64
	RefGoodputBps   float64
	MinHeartbeat    time.Duration
	MaxHeartbeat    time.Duration
	MinDeadTimeout  time.Duration
	MaxDeadTimeout  time.Duration
}

// DefaultThresholds returns balanced Phase 2 health thresholds and adaptive timer clamps.
func DefaultThresholds() Thresholds {
	return Thresholds{
		DegradedRTT:     350 * time.Millisecond,
		DegradedLoss:    0.03, // 3%
		DownLoss:        0.50, // 50%
		OneWayMisses:    3,
		StallTimeout:    6 * time.Second,
		MinStallPending: 1,
		RefGoodputBps:   100 * 1000 * 1000, // 100 Mbps normalization ceiling
		MinHeartbeat:    1 * time.Second,
		MaxHeartbeat:    10 * time.Second,
		MinDeadTimeout:  6 * time.Second,
		MaxDeadTimeout:  45 * time.Second,
	}
}

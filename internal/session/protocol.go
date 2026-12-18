package session

import (
	"raah-daro/internal/control"
	"time"

	"raah-daro/internal/health"
)

const (
	// SessionALPN is the TLS 1.3 ALPN identifier for persistent Raah-Daro sessions
	SessionALPN = "raah-sess/1"

	// ProtocolVersion is the current control protocol version
	ProtocolVersion = 1

	// CapMuxReset advertises support for cmdRFIN read-abort propagation on stream Close.
	CapMuxReset  = "mux-rst-v1"
	CapTCPResume = "tcp-resume-v1"

	// ControlMsgType defines the control message types
	MsgTypeHello    = "hello"
	MsgTypeHelloAck = "hello_ack"
	MsgTypePing     = "ping"
	MsgTypePong     = "pong"
	MsgTypeError    = "error"
)

// ControlMessage is exchanged over the dedicated control stream (Stream 0)
type ControlMessage struct {
	Sync     *control.Frame `json:"sync,omitempty"`
	Type     string         `json:"type"`
	Hello    *HelloPayload  `json:"hello,omitempty"`
	Ping     *PingPayload   `json:"ping,omitempty"`
	Pong     *PongPayload   `json:"pong,omitempty"`
	ErrorMsg string         `json:"error_msg,omitempty"`
}

// HelloPayload contains node identity and metadata for session handshake
type HelloPayload struct {
	Version      uint8     `json:"version"`
	Carrier      string    `json:"carrier,omitempty"`
	NodeID       string    `json:"node_id"`
	Role         string    `json:"role"`
	Fingerprint  string    `json:"fingerprint"`
	SessionID    string    `json:"session_id"`
	Timestamp    time.Time `json:"timestamp"`
	Capabilities []string  `json:"capabilities"`
}

// PingPayload is sent periodically to measure RTT, carry bidirectional probes, and ensure session liveness
type PingPayload struct {
	Seq       uint64              `json:"seq"`
	Timestamp time.Time           `json:"timestamp"`
	Probe     *health.ProbeHeader `json:"probe,omitempty"`
}

// PongPayload answers a ping with the original timestamp and rolling probe ACK state
type PongPayload struct {
	Seq       uint64              `json:"seq"`
	Timestamp time.Time           `json:"timestamp"`
	Probe     *health.ProbeHeader `json:"probe,omitempty"`
}

// PathState describes the current operational status of the path
type PathState string

const (
	PathStateUp       PathState = "UP"
	PathStateDegraded PathState = "DEGRADED"
	PathStateOneWay   PathState = "ONE_WAY"
	PathStateStalled  PathState = "STALLED"
	PathStateDown     PathState = "DOWN"
)

// PathInfo represents the status and health telemetry of a single established path
type PathInfo struct {
	PathID              string        `json:"path_id"`
	Carrier             string        `json:"carrier"` // "tcp-tls", etc.
	DialerNodeID        string        `json:"dialer_node_id"`
	RemoteNodeID        string        `json:"remote_node_id"`
	RemoteAddr          string        `json:"remote_addr"`
	State               PathState     `json:"state"`
	Reason              string        `json:"reason,omitempty"`
	OneWayDirection     string        `json:"one_way_direction,omitempty"`
	LastRTT             time.Duration `json:"last_rtt"`
	EWMARTT             time.Duration `json:"ewma_rtt"`
	RTTVar              time.Duration `json:"rtt_var,omitempty"`
	Jitter              time.Duration `json:"jitter,omitempty"`
	MinRTT              time.Duration `json:"min_rtt,omitempty"`
	LossRate            float64       `json:"loss_rate"`
	TxLossRate          float64       `json:"tx_loss_rate"`
	RxLossRate          float64       `json:"rx_loss_rate"`
	BurstLoss           float64       `json:"burst_loss"`
	GoodputBps          float64       `json:"goodput_bps"`
	RetransRate         float64       `json:"retrans_rate"`
	TotalRetrans        uint32        `json:"total_retrans,omitempty"`
	StreamResets        uint64        `json:"stream_resets,omitempty"`
	Score               float64       `json:"score"`
	AdaptiveHeartbeat   time.Duration `json:"adaptive_heartbeat,omitempty"`
	AdaptiveDeadAfter   time.Duration `json:"adaptive_dead_timeout,omitempty"`
	LastSeen            time.Time     `json:"last_seen"`
	HealthSampledAt     time.Time     `json:"health_sampled_at,omitzero"`
	ConfirmedUpSince    time.Time     `json:"confirmed_up_since,omitzero"`
	LastProbeReceivedAt time.Time     `json:"last_probe_received_at,omitzero"`
	LastProbeAckedAt    time.Time     `json:"last_probe_acked_at,omitzero"`
	CreatedAt           time.Time     `json:"created_at"`
	CloseReason         string        `json:"close_reason,omitempty"`
}

// BidirectionalEvidence reports whether there is a health sample and confirmed
// probe activity in both directions, and whether that evidence is still fresh.
func (p PathInfo) BidirectionalEvidence(now time.Time) (present, fresh bool) {
	window := max(time.Second, 3*p.AdaptiveHeartbeat)
	if p.AdaptiveHeartbeat <= 0 {
		window = 3 * DefaultConfig().HeartbeatInterval
	}
	if p.AdaptiveDeadAfter > 0 {
		window = min(window, p.AdaptiveDeadAfter)
	}
	allFresh := true
	for _, stamp := range [...]time.Time{p.HealthSampledAt, p.LastProbeReceivedAt, p.LastProbeAckedAt} {
		if stamp.IsZero() {
			return false, false
		}
		if stamp.After(now) || now.Sub(stamp) > window {
			allFresh = false
		}
	}
	return true, allFresh
}

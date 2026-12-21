package linktest

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"raah-daro/internal/control"
	"strings"
	"time"
)

// ProbeStatus classifies the outcome or live phase of testing one transport protocol.
type ProbeStatus string

const (
	StatusWaiting   ProbeStatus = "WAITING"
	StatusProbing   ProbeStatus = "TESTING"
	StatusQueued    ProbeStatus = "QUEUED"
	StatusSpeed     ProbeStatus = "SPEED"
	StatusPass      ProbeStatus = "PASS"
	StatusUnstable  ProbeStatus = "UNSTABLE"
	StatusLossy     ProbeStatus = "LOSSY"
	StatusBlocked   ProbeStatus = "BLOCKED"
	StatusSkipped   ProbeStatus = "SKIPPED"
	StatusCancelled ProbeStatus = "CANCELLED"
)

// TestMode is the shared simplified profile offered by the panel and terminal.
type TestMode string

const (
	ModeQuick TestMode = "quick"
	ModeFull  TestMode = "full"
)

func ParseTestMode(raw string) (TestMode, error) {
	mode := TestMode(strings.ToLower(strings.TrimSpace(raw)))
	switch mode {
	case "", ModeQuick, ModeFull:
		return mode, nil
	default:
		return "", fmt.Errorf("unknown link test mode %q (expected quick or full)", raw)
	}
}

func (m TestMode) maxDuration() time.Duration {
	if m == ModeQuick {
		return 45 * time.Second
	}
	return 15 * time.Minute
}

// Preset identifies the speed vs. depth profile of a bidirectional link test sweep.
type Preset string

const (
	PresetQuick      Preset = "quick"
	PresetBalance    Preset = "balance"
	PresetTurbo      Preset = "turbo"
	PresetAggressive Preset = "aggressive"
)

// PresetSpec defines ping cadence, payload size, stream concurrency, and adaptive saturation window for a Preset.
type PresetSpec struct {
	Name             Preset
	Label            string
	PingCount        int
	EchoInterval     time.Duration
	PayloadBytes     int
	StreamCount      int
	MinSpeedDuration time.Duration
	SpeedDuration    time.Duration
	DialTimeout      time.Duration
	SpeedTimeout     time.Duration
	StabilityNote    string
}

// PresetProfile returns concrete tuning settings for preset, defaulting unknown/empty to PresetQuick.
func PresetProfile(raw string) PresetSpec {
	switch Preset(strings.ToLower(strings.TrimSpace(raw))) {
	case PresetBalance:
		return PresetSpec{
			Name:             PresetBalance,
			Label:            "Balance (Smart Ceiling)",
			PingCount:        20,
			EchoInterval:     450 * time.Millisecond,
			PayloadBytes:     4_000_000,
			StreamCount:      4,
			MinSpeedDuration: 8 * time.Second,
			SpeedDuration:    15 * time.Second,
			DialTimeout:      8 * time.Second,
			SpeedTimeout:     35 * time.Second,
			StabilityNote:    "20 sustained echoes + adaptive 8-15s ceiling (4->8 streams)",
		}
	case PresetTurbo:
		return PresetSpec{
			Name:             PresetTurbo,
			Label:            "Turbo (Deep Ceiling)",
			PingCount:        30,
			EchoInterval:     500 * time.Millisecond,
			PayloadBytes:     6_000_000,
			StreamCount:      6,
			MinSpeedDuration: 10 * time.Second,
			SpeedDuration:    20 * time.Second,
			DialTimeout:      10 * time.Second,
			SpeedTimeout:     45 * time.Second,
			StabilityNote:    "30 sustained echoes + adaptive 10-20s ceiling (6->10 streams)",
		}
	case PresetAggressive:
		return PresetSpec{
			Name:             PresetAggressive,
			Label:            "Aggressive (Max Capacity Audit)",
			PingCount:        40,
			EchoInterval:     600 * time.Millisecond,
			PayloadBytes:     8_000_000,
			StreamCount:      6,
			MinSpeedDuration: 14 * time.Second,
			SpeedDuration:    25 * time.Second,
			DialTimeout:      12 * time.Second,
			SpeedTimeout:     55 * time.Second,
			StabilityNote:    "40 sustained echoes + adaptive 14-25s saturation (6->12 streams)",
		}
	default:
		return PresetSpec{
			Name:             PresetQuick,
			Label:            "Quick (Fast Sweep)",
			PingCount:        DefaultPingCount,
			EchoInterval:     0,
			PayloadBytes:     DefaultPayloadBytes,
			StreamCount:      1,
			MinSpeedDuration: 0,
			SpeedDuration:    0,
			DialTimeout:      DefaultTimeout,
			SpeedTimeout:     16 * time.Second,
			StabilityNote:    "5 fast echoes + 500 KB burst",
		}
	}
}

// Default settings for bidirectional link testing.
const (
	DefaultBasePort     = 9990
	DefaultPingCount    = 5
	DefaultPayloadBytes = 500_000 // 500 KB per direction for fast (<10s) multi-protocol sweep
	DefaultTimeout      = 8 * time.Second
)

// ServerConfig configures the temporary Kharej-side multi-protocol linktest coordinator.
type ServerConfig struct {
	EnableAsymmetric bool `json:"enable_asymmetric,omitempty"`
	EnableDNS        bool `json:"enable_dns,omitempty"`
	only             string
	Managed          bool           `json:"-"`
	BindAddr         string         `json:"bind_addr"`
	BasePort         int            `json:"base_port"`
	WSSPort          int            `json:"wss_port,omitempty"`
	AsymPort         int            `json:"asym_port,omitempty"`
	ObfsPort         int            `json:"obfs_port,omitempty"`
	ProtocolPorts    map[string]int `json:"protocol_ports,omitempty"`
	AsymReturnIP     string         `json:"asym_return_ip,omitempty"`
	SpoofSourceIPs   []string       `json:"spoof_source_ips,omitempty"`
	Token            string         `json:"token,omitempty"`
	ExtraTokens      []string       `json:"extra_tokens,omitempty"`
}

// RunConfig configures the Iran-side bidirectional multi-protocol linktest runner.
type RunConfig struct {
	skipMTU          bool
	echoOnly         bool                        // Coordinator Quick skips both throughput directions.
	Direction        string                      `json:"direction,omitempty"`
	ReverseBind      string                      `json:"reverse_bind,omitempty"`
	ReverseHost      string                      `json:"reverse_host,omitempty"`
	ReversePort      int                         `json:"reverse_port,omitempty"`
	Publish          func(string, *control.Test) `json:"-"`
	Mode             TestMode                    `json:"mode,omitempty"`
	TargetHost       string                      `json:"target_host"`
	BasePort         int                         `json:"base_port"`
	WSSPort          int                         `json:"wss_port,omitempty"`
	AsymPort         int                         `json:"asym_port,omitempty"`
	ObfsPort         int                         `json:"obfs_port,omitempty"`
	ProtocolPorts    map[string]int              `json:"protocol_ports,omitempty"`
	SpoofSourceIPs   []string                    `json:"spoof_source_ips,omitempty"`
	Token            string                      `json:"token"`
	SNI              string                      `json:"sni,omitempty"`
	Preset           string                      `json:"preset,omitempty"`
	Protocols        []string                    `json:"protocols,omitempty"`
	PingCount        int                         `json:"ping_count,omitempty"`
	EchoInterval     time.Duration               `json:"echo_interval,omitempty"`
	PayloadBytes     int                         `json:"payload_bytes,omitempty"`
	StreamCount      int                         `json:"stream_count,omitempty"`
	MinSpeedDuration time.Duration               `json:"min_speed_duration,omitempty"`
	SpeedDuration    time.Duration               `json:"speed_duration,omitempty"`
	Timeout          time.Duration               `json:"timeout,omitempty"`
}

// SpoofScanConfig configures an operator-initiated peer-bound asymmetric source-IP spoof scanner.
type SpoofScanConfig struct {
	TargetHost string        `json:"target_host"`
	BasePort   int           `json:"base_port"`
	AsymPort   int           `json:"asym_port,omitempty"`
	Token      string        `json:"token"`
	Candidates []string      `json:"candidates,omitempty"`
	ProbesPer  int           `json:"probes_per,omitempty"`
	Timeout    time.Duration `json:"timeout,omitempty"`
}

// SpoofScanCandidate reports what the peer recorded for one candidate.
type SpoofScanCandidate struct {
	IP       string `json:"ip"`
	Sent     int    `json:"sent"`
	Hits     int    `json:"hits"`
	Passed   bool   `json:"passed"`
	Evidence string `json:"evidence"`
	Note     string `json:"note,omitempty"`
}

// SpoofMatrixRow summarizes one transport-profile/port probe outcome during a spoof/asymmetric scan.
type SpoofMatrixRow struct {
	Profile string `json:"profile"`
	Port    int    `json:"port"`
	Sent    int    `json:"sent"`
	Hits    int    `json:"hits"`
	Passed  bool   `json:"passed"`
	Note    string `json:"note,omitempty"`
}

// SpoofScanReport summarizes peer-verified spoof source IP scan outcomes.
type SpoofScanReport struct {
	TargetHost     string               `json:"target_host"`
	AsymPort       int                  `json:"asym_port"`
	DurationMs     int64                `json:"duration_ms"`
	TotalTested    int                  `json:"total_tested"`
	PassedCount    int                  `json:"passed_count"`
	RecommendedCSV string               `json:"recommended_csv,omitempty"`
	KernelRSTCheck string               `json:"kernel_rst_check,omitempty"`
	KernelRSTHint  string               `json:"kernel_rst_hint,omitempty"`
	Matrix         []SpoofMatrixRow     `json:"matrix,omitempty"`
	Results        []SpoofScanCandidate `json:"results"`
	Coverage       SpoofCoverage        `json:"coverage"`
	Control        SpoofControlEvidence `json:"control"`
	CompletedAt    time.Time            `json:"completed_at"`
}

// SpoofControlEvidence describes authenticated control and bidirectional return-path verification.
type SpoofControlEvidence struct {
	BeforeMS   int64  `json:"before_ms"`
	AfterMS    int64  `json:"after_ms"`
	ReturnPath string `json:"return_path"`
	ReturnHits int    `json:"return_hits,omitempty"`
	ReturnNote string `json:"return_note,omitempty"`
}

// ProtocolResult captures bidirectional telemetry for a single tested transport carrier.
type DirectionStatus string

const (
	DirectionNotRun    DirectionStatus = "NOT_RUN"
	DirectionRunning   DirectionStatus = "RUNNING"
	DirectionPass      DirectionStatus = "PASS"
	DirectionPartial   DirectionStatus = "PARTIAL"
	DirectionFailed    DirectionStatus = "FAILED"
	DirectionCancelled DirectionStatus = "CANCELLED"
)

// DirectionResult describes a single payload transfer, independently of the other direction.
type DirectionResult struct {
	Status      DirectionStatus `json:"status"`
	Bytes       int64           `json:"bytes"`
	TargetBytes int64           `json:"target_bytes"`
	Mbps        float64         `json:"mbps,omitempty"`
	PeakMbps    float64         `json:"peak_mbps,omitempty"`
	Error       string          `json:"error,omitempty"`
}

type ProtocolResult struct {
	Direction        string          `json:"direction"`
	Upload           DirectionResult `json:"upload"`
	Download         DirectionResult `json:"download"`
	Protocol         string          `json:"protocol"`
	Kind             string          `json:"kind,omitempty"`
	Port             int             `json:"port"`
	PortProto        string          `json:"port_proto,omitempty"`
	Status           ProbeStatus     `json:"status"`
	Phase            string          `json:"phase,omitempty"`
	EchoesDone       int             `json:"echoes_done,omitempty"`
	EchoesTotal      int             `json:"echoes_total,omitempty"`
	ProgressPct      int             `json:"progress_pct"`
	HandshakeMs      float64         `json:"handshake_ms,omitempty"`
	AvgRTTMs         float64         `json:"avg_rtt_ms,omitempty"`
	MinRTTMs         float64         `json:"min_rtt_ms,omitempty"`
	MaxRTTMs         float64         `json:"max_rtt_ms,omitempty"`
	JitterMs         float64         `json:"jitter_ms,omitempty"`
	LossPct          float64         `json:"loss_pct"`
	UploadMbps       float64         `json:"upload_mbps,omitempty"`
	DownloadMbps     float64         `json:"download_mbps,omitempty"`
	PeakUploadMbps   float64         `json:"peak_upload_mbps,omitempty"`
	PeakDownloadMbps float64         `json:"peak_download_mbps,omitempty"`
	FirstLossAtSec   float64         `json:"first_loss_at_sec,omitempty"`
	Score            float64         `json:"score"`
	Recommended      bool            `json:"recommended,omitempty"`
	Error            string          `json:"error,omitempty"`
}

// BestSettings summarizes measured optimal tunnel tuning parameters for the winning path.
type BestSettings struct {
	Direction         string  `json:"direction"`
	Protocol          string  `json:"protocol"`
	Carrier           string  `json:"carrier"`
	Port              int     `json:"port"`
	PerfProfile       string  `json:"perf_profile"`
	SustainedDownMbps float64 `json:"sustained_down_mbps"`
	SustainedUpMbps   float64 `json:"sustained_up_mbps"`
	PeakDownMbps      float64 `json:"peak_down_mbps"`
	PeakUpMbps        float64 `json:"peak_up_mbps"`
	AvgRTTMs          float64 `json:"avg_rtt_ms"`
	MaxRTTMs          float64 `json:"max_rtt_ms"`
	JitterMs          float64 `json:"jitter_ms"`
	LossPct           float64 `json:"loss_pct"`
	PathMTU           int     `json:"path_mtu"`
	SuggestedMSSClamp int     `json:"suggested_mss_clamp"`
	KeepaliveSec      int     `json:"keepalive_sec"`
	HeartbeatSec      int     `json:"heartbeat_sec"`
	FECHint           string  `json:"fec_hint"`
}

// Report aggregates all tested protocols and highlights the highest-scoring carrier.
type Report struct {
	RecommendedDirection string           `json:"recommended_direction,omitempty"`
	Mode                 TestMode         `json:"mode,omitempty"`
	FinishedCount        int              `json:"finished_count"`
	JobID                string           `json:"job_id,omitempty"`
	Done                 bool             `json:"done"`
	Preset               string           `json:"preset,omitempty"`
	Phase                string           `json:"phase,omitempty"`
	ProgressPct          int              `json:"progress_pct"`
	StartedAt            time.Time        `json:"started_at"`
	DurationMs           int64            `json:"duration_ms"`
	TargetHost           string           `json:"target_host"`
	PathMTU              int              `json:"path_mtu"`
	RecommendedMSS       int              `json:"recommended_mss"`
	Recommended          string           `json:"recommended,omitempty"`
	RecommendedNote      string           `json:"recommended_note,omitempty"`
	BestSettings         *BestSettings    `json:"best_settings,omitempty"`
	Notes                []string         `json:"notes,omitempty"`
	Error                string           `json:"error,omitempty"`
	Results              []ProtocolResult `json:"results"`
}

// DefaultProtocols returns the default ordered protocol matrix swept by linktest.
func DefaultProtocols() []string {
	return []string{
		"tcp-tls",
		"tcp-tls-stealth",
		"tcp-tls-chrome",
		"h2-tls",
		"wss-tls",
		"split-http",
		"ws-plain",
		"quic",
		"udp-obfs", "wg-udp",
		"asymmetric-quic",
		"asymmetric-spoof",
	}
}

// GenerateToken creates a short one-time linktest authorization code (LT1-<16 hex>).
func GenerateToken() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "LT1-" + hex.EncodeToString(b[:])
}

// DerivePairedToken computes a symmetric deterministic linktest token from two already-paired
// node Ed25519 fingerprints so paired Iran and Kharej panels can run Link Test without copying tokens.
func DerivePairedToken(fpA, fpB string) string {
	a := strings.ToLower(strings.TrimSpace(fpA))
	b := strings.ToLower(strings.TrimSpace(fpB))
	if a == "" || b == "" {
		return ""
	}
	if a > b {
		a, b = b, a
	}
	sum := sha256.Sum256([]byte("raah-daro-lt1-paired|" + a + "|" + b))
	return "LT1-p" + hex.EncodeToString(sum[:7])
}

// ResolveProtocolPorts computes the dedicated port mapping for every linktest protocol from base and optional overrides.
func ResolveProtocolPorts(basePort, wssPort, asymPort, obfsPort int, overrides map[string]int) map[string]int {
	if basePort <= 0 {
		basePort = DefaultBasePort
	}
	if wssPort <= 0 {
		wssPort = basePort + 1
	}
	if asymPort <= 0 {
		asymPort = basePort + 2
	}
	if obfsPort <= 0 {
		obfsPort = basePort + 3
	}
	ports := map[string]int{
		"tcp-tls":          basePort,
		"wss-tls":          wssPort,
		"asymmetric-quic":  asymPort,
		"asymmetric-spoof": asymPort,
		"udp-obfs":         obfsPort,
		"tcp-tls-stealth":  basePort + 4,
		"tcp-tls-chrome":   basePort + 5,
		"h2-tls":           basePort + 6,
		"split-http":       basePort + 7,
		"ws-plain":         basePort + 8,
		"quic":             basePort + 9,
		"wg-udp":           basePort + 10, "dnstt": basePort + 11, "icmp": basePort + 12,
	}
	for k, v := range overrides {
		if v > 0 {
			ports[strings.ToLower(strings.TrimSpace(k))] = v
		}
	}
	return ports
}

func (c ServerConfig) withDefaults() ServerConfig {
	if c.BindAddr == "" {
		c.BindAddr = "0.0.0.0"
	}
	if c.BasePort <= 0 {
		c.BasePort = DefaultBasePort
	}
	if c.WSSPort <= 0 {
		c.WSSPort = c.BasePort + 1
	}
	if c.AsymPort <= 0 {
		c.AsymPort = c.BasePort + 2
	}
	if c.ObfsPort <= 0 {
		c.ObfsPort = c.BasePort + 3
	}
	c.ProtocolPorts = ResolveProtocolPorts(c.BasePort, c.WSSPort, c.AsymPort, c.ObfsPort, c.ProtocolPorts)
	if c.Token == "" {
		c.Token = GenerateToken()
	}
	return c
}

func (c RunConfig) withDefaults() RunConfig {
	if c.BasePort <= 0 {
		c.BasePort = DefaultBasePort
	}
	if c.WSSPort <= 0 {
		c.WSSPort = c.BasePort + 1
	}
	if c.AsymPort <= 0 {
		c.AsymPort = c.BasePort + 2
	}
	if c.ObfsPort <= 0 {
		c.ObfsPort = c.BasePort + 3
	}
	c.ProtocolPorts = ResolveProtocolPorts(c.BasePort, c.WSSPort, c.AsymPort, c.ObfsPort, c.ProtocolPorts)
	if len(c.Protocols) == 0 {
		c.Protocols = DefaultProtocols()
	}
	explicitPayloadOnly := c.PayloadBytes > 0 && c.SpeedDuration <= 0
	switch c.Mode {
	case ModeQuick:
		c.Preset, c.PingCount, c.PayloadBytes, c.StreamCount, c.MinSpeedDuration, c.SpeedDuration = string(PresetQuick), 3, 512*1024, 1, 0, 0
		c.EchoInterval, c.Timeout = 0, 3*time.Second
	case ModeFull:
		spec := PresetProfile(string(PresetBalance))
		c.Preset, c.PayloadBytes = string(spec.Name), spec.PayloadBytes
		if c.PingCount <= 0 {
			c.PingCount = spec.PingCount
		}
		if c.EchoInterval <= 0 {
			c.EchoInterval = spec.EchoInterval
		}
		if c.Timeout <= 0 {
			c.Timeout = spec.DialTimeout
		}
		if c.StreamCount <= 0 {
			c.StreamCount = spec.StreamCount
		}
		if c.SpeedDuration <= 0 {
			c.SpeedDuration = spec.SpeedDuration
		}
		if c.MinSpeedDuration <= 0 {
			c.MinSpeedDuration = spec.MinSpeedDuration
		}
	}
	spec := PresetProfile(c.Preset)
	c.Preset = string(spec.Name)
	if c.PingCount <= 0 {
		c.PingCount = spec.PingCount
	}
	if c.EchoInterval <= 0 {
		c.EchoInterval = spec.EchoInterval
	}
	if c.PayloadBytes <= 0 {
		c.PayloadBytes = spec.PayloadBytes
	}
	if c.StreamCount <= 0 {
		c.StreamCount = spec.StreamCount
	}
	if c.SpeedDuration <= 0 && !explicitPayloadOnly {
		c.SpeedDuration = spec.SpeedDuration
	}
	if c.MinSpeedDuration <= 0 && c.SpeedDuration > 0 {
		if spec.MinSpeedDuration > 0 && spec.MinSpeedDuration <= c.SpeedDuration {
			c.MinSpeedDuration = spec.MinSpeedDuration
		} else {
			c.MinSpeedDuration = max(c.SpeedDuration/2, 500*time.Millisecond)
		}
	}
	if c.Timeout <= 0 {
		c.Timeout = spec.DialTimeout
	}
	return c
}

package api

import (
	"path/filepath"
	"raah-daro/internal/tunnels"
	"time"

	"raah-daro/internal/core"
	"raah-daro/internal/forwarder"
	"raah-daro/internal/logs"
	"raah-daro/internal/peer"
	"raah-daro/internal/policy"
	"raah-daro/internal/quota"
	"raah-daro/internal/router"
	"raah-daro/internal/transport"
)

const (
	// DefaultSocketName is the Unix domain socket filename inside a node directory.
	DefaultSocketName = "raah-daro.sock"
)

// SocketPath returns the default local Unix socket path for a node data directory.
func SocketPath(dataDir string) string {
	return filepath.Join(dataDir, DefaultSocketName)
}

// ForwarderTotals aggregates live stream counts and byte/datagram counters across all active ingress listeners.
type ForwarderTotals struct {
	ActiveStreams   int64 `json:"active_streams"`
	TotalStreams    int64 `json:"total_streams"`
	BytesSent       int64 `json:"bytes_sent"`
	BytesReceived   int64 `json:"bytes_received"`
	PacketsSent     int64 `json:"packets_sent,omitempty"`
	PacketsReceived int64 `json:"packets_received,omitempty"`
	PacketsDropped  int64 `json:"packets_dropped,omitempty"`
}

// StatusResponse reports node identity, daemon runtime status, and aggregated tunnel metrics.
type StatusResponse struct {
	Profiles          []tunnels.Status `json:"profiles,omitempty"`
	DaemonRunning     bool             `json:"daemon_running"`
	Version           string           `json:"version"`
	NodeID            string           `json:"node_id"`
	Role              string           `json:"role"`
	Fingerprint       string           `json:"fingerprint"`
	StartedAt         time.Time        `json:"started_at,omitempty"`
	UptimeSeconds     float64          `json:"uptime_seconds"`
	MaxWarmPaths      int              `json:"max_warm_paths"`
	ActivePathsCount  int              `json:"active_paths_count"`
	ConnectorsCount   int              `json:"connectors_count"`
	PeersCount        int              `json:"peers_count"`
	MappingsCount     int              `json:"mappings_count"`
	BestPathID        string           `json:"best_path_id,omitempty"`
	BestPathScore     float64          `json:"best_path_score,omitempty"`
	RoutingMode       policy.Mode      `json:"routing_mode,omitempty"`
	LastSwitchReason  string           `json:"last_switch_reason,omitempty"`
	PathStates        map[string]int   `json:"path_states,omitempty"`
	PeerReachable     bool             `json:"peer_reachable"`
	LastPeerSeenAt    *time.Time       `json:"last_peer_seen_at,omitempty"`
	UnreachableSince  *time.Time       `json:"unreachable_since,omitempty"`
	LatestEventSeq    uint64           `json:"latest_event_seq,omitempty"`
	Totals            ForwarderTotals  `json:"forwarder_totals"`
	Quota             *quota.Snapshot  `json:"quota,omitempty"`
	FallbackState     string           `json:"fallback_state,omitempty"`
	BackupEndpoints   []string         `json:"backup_endpoints,omitempty"`
	StaleThresholdSec float64          `json:"stale_threshold_seconds"`
	ObservedAt        time.Time        `json:"observed_at"`
}

// PathEntry enriches core.PathSnapshot with freshness metadata for API clients.
type PathEntry struct {
	core.PathSnapshot
	Stale      bool      `json:"stale"`
	AgeSeconds float64   `json:"age_seconds"`
	ObservedAt time.Time `json:"observed_at"`
}

// PathsResponse reports active paths and outbound reconnect supervisors.
type PathsResponse struct {
	NodeID            string                 `json:"node_id"`
	Role              string                 `json:"role"`
	MaxWarmPaths      int                    `json:"max_warm_paths"`
	ActivePaths       []PathEntry            `json:"active_paths"`
	Connectors        []core.ConnectorStatus `json:"connectors"`
	StaleThresholdSec float64                `json:"stale_threshold_seconds"`
	ObservedAt        time.Time              `json:"observed_at"`
}

// MappingStatsEntry combines a configured mapping rule with live runtime forwarding counters.
type MappingStatsEntry struct {
	Rule            forwarder.MappingRule `json:"rule"`
	Bound           bool                  `json:"bound"`
	BoundAddr       string                `json:"bound_addr,omitempty"`
	ActiveStreams   int64                 `json:"active_streams"`
	TotalStreams    int64                 `json:"total_streams"`
	BytesSent       int64                 `json:"bytes_sent"`
	BytesReceived   int64                 `json:"bytes_received"`
	PacketsSent     int64                 `json:"packets_sent,omitempty"`
	PacketsReceived int64                 `json:"packets_received,omitempty"`
	PacketsDropped  int64                 `json:"packets_dropped,omitempty"`
	ResumedStreams  int64                 `json:"resumed_streams,omitempty"`
	MaxResumeMS     int64                 `json:"max_resume_ms,omitempty"`
	MaxResumeGapMS  int64                 `json:"max_resume_gap_ms,omitempty"`
	QuotaExceeded   bool                  `json:"quota_exceeded,omitempty"`
}

// MappingsResponse lists configured mappings and their runtime stats.
type MappingsResponse struct {
	Mappings   []MappingStatsEntry `json:"mappings"`
	ObservedAt time.Time           `json:"observed_at"`
}

// PeersResponse lists known paired peers.
type PeersResponse struct {
	Peers      []*peer.Peer `json:"peers"`
	ObservedAt time.Time    `json:"observed_at"`
}

// PeerRemoveRequest triggers peer deletion and immediate session revocation.
type PeerRemoveRequest struct {
	NodeID string `json:"node_id"`
}

// PeerRemoveResponse reports the outcome of peer removal and active session disconnection.
type PeerRemoveResponse struct {
	Removed              bool      `json:"removed"`
	NodeID               string    `json:"node_id"`
	DisconnectedSessions int       `json:"disconnected_sessions"`
	ObservedAt           time.Time `json:"observed_at"`
}

// ErrorResponse carries an API error payload.
type ErrorResponse struct {
	Error string `json:"error"`
}

// PolicyResponse reports current owner policy configuration and router state.
type PolicyResponse struct {
	FilePath    string               `json:"file_path,omitempty"`
	FileExists  bool                 `json:"file_exists"`
	Policy      policy.PolicyConfig  `json:"policy"`
	RouterState router.StateSnapshot `json:"router_state"`
	ObservedAt  time.Time            `json:"observed_at"`
}

// PolicyModeRequest sets the routing mode on behalf of the owner.
type PolicyModeRequest struct {
	Mode policy.Mode `json:"mode"`
}

// PolicyPinRequest pins or unpins routing traffic on behalf of the owner.
type PolicyPinRequest struct {
	PathID  string `json:"path_id,omitempty"`
	Carrier string `json:"carrier,omitempty"`
	Strict  bool   `json:"strict,omitempty"`
	Unpin   bool   `json:"unpin,omitempty"`
}

// PathDrainRequest marks or unmarks a path ID for graceful draining.
type PathDrainRequest struct {
	PathID string `json:"path_id"`
	Drain  bool   `json:"drain"`
}

// TransportsResponse reports configured transports and live runtime availability.
type TransportsResponse struct {
	Transports []transport.RegistryEntry `json:"transports"`
	ObservedAt time.Time                 `json:"observed_at"`
}

// TransportUpdateRequest modifies a carrier's owner-defined policy spec.
type TransportUpdateRequest struct {
	Name        string                    `json:"name"`
	Enabled     *bool                     `json:"enabled,omitempty"`
	EligibleFor *transport.EligibleScopes `json:"eligible_for,omitempty"`
	Role        *string                   `json:"role,omitempty"`
}

// EventsResponse returns bounded tunnel events along with peer reachability state.
type EventsResponse struct {
	NodeID           string           `json:"node_id"`
	Role             string           `json:"role"`
	Events           []core.PathEvent `json:"events"`
	LatestSeq        uint64           `json:"latest_seq"`
	PeerReachable    bool             `json:"peer_reachable"`
	LastPeerSeenAt   *time.Time       `json:"last_peer_seen_at,omitempty"`
	UnreachableSince *time.Time       `json:"unreachable_since,omitempty"`
	ObservedAt       time.Time        `json:"observed_at"`
}

// LogsResponse returns recent secret-redacted structured daemon logs.
type LogsResponse struct {
	LogFile    string          `json:"log_file"`
	Count      int             `json:"count"`
	Entries    []logs.LogEntry `json:"entries"`
	ObservedAt time.Time       `json:"observed_at"`
}

// DiagnosticCheck describes a single read-only diagnostic check result.
type DiagnosticCheck struct {
	Name         string `json:"name"`
	Status       string `json:"status"`
	Summary      string `json:"summary"`
	Suggestion   string `json:"suggestion,omitempty"`
	SuggestionFA string `json:"suggestion_fa,omitempty"`
}

// DoctorResponse mirrors diagnostic report payloads returned over the daemon API.
type DoctorResponse struct {
	ObservedAt    time.Time         `json:"observed_at"`
	DataDir       string            `json:"data_dir"`
	OS            string            `json:"os"`
	Arch          string            `json:"arch"`
	OverallStatus string            `json:"overall_status"`
	PassCount     int               `json:"pass_count"`
	WarnCount     int               `json:"warn_count"`
	FailCount     int               `json:"fail_count"`
	Checks        []DiagnosticCheck `json:"checks"`
}

// MappingAddRequest adds a new TCP/UDP port mapping rule (and hot-binds it when daemon is running).
type MappingAddRequest struct {
	ListenAddr    string  `json:"listen_addr"`
	TargetAddr    string  `json:"target_addr"`
	Protocol      string  `json:"protocol,omitempty"`
	ProxyProtocol string  `json:"proxy_protocol,omitempty"`
	QuotaBytes    int64   `json:"quota_bytes,omitempty"`
	RateLimitMbps float64 `json:"rate_limit_mbps,omitempty"`
}

// MappingLimitsRequest updates traffic quota / Mbps rate limit on an existing port mapping.
type MappingLimitsRequest struct {
	ID            string  `json:"id"`
	QuotaBytes    int64   `json:"quota_bytes"`
	RateLimitMbps float64 `json:"rate_limit_mbps"`
	ResetUsage    bool    `json:"reset_usage,omitempty"`
}

// MappingRemoveRequest removes a port mapping rule by ID (and stops live ingress if running).
type MappingRemoveRequest struct {
	ID string `json:"id"`
}

// MappingMutateResponse reports the outcome of adding or removing a port mapping rule.
type MappingMutateResponse struct {
	Rule          *forwarder.MappingRule `json:"rule,omitempty"`
	Removed       *forwarder.MappingRule `json:"removed,omitempty"`
	HotApplied    bool                   `json:"hot_applied"`
	Warning       string                 `json:"warning,omitempty"`
	MappingsCount int                    `json:"mappings_count"`
	ObservedAt    time.Time              `json:"observed_at"`
}

// MappingBatchAddRequest atomically validates, persists, and hot-binds multiple port mapping rules.
type MappingBatchAddRequest struct {
	Rules []MappingAddRequest `json:"rules"`
}

// MappingBatchMutateResponse reports the outcome of batch adding port mapping rules.
type MappingBatchMutateResponse struct {
	Added         []*forwarder.MappingRule `json:"added"`
	AddedCount    int                      `json:"added_count"`
	HotApplied    bool                     `json:"hot_applied"`
	Warning       string                   `json:"warning,omitempty"`
	MappingsCount int                      `json:"mappings_count"`
	ObservedAt    time.Time                `json:"observed_at"`
}

// Catalog returns a presentation copy even when an older daemon omitted labels.
func (r *TransportsResponse) Catalog() *TransportsResponse {
	if r == nil {
		return nil
	}
	out := *r
	out.Transports = append([]transport.RegistryEntry(nil), r.Transports...)
	for i := range out.Transports {
		e := &out.Transports[i]
		e.DisplayName = transport.DisplayName(e.Spec.Name)
	}
	return &out
}

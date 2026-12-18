package metrics

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// ContentType is the standard Prometheus text exposition format MIME type.
const ContentType = "text/plain; version=0.0.4; charset=utf-8"

// ForwarderTotals mirrors aggregate stream, byte, and UDP datagram counts.
type ForwarderTotals struct {
	ActiveStreams   int64
	TotalStreams    int64
	BytesSent       int64
	BytesReceived   int64
	PacketsSent     int64
	PacketsReceived int64
	PacketsDropped  int64
}

// PathMetric holds point-in-time Prometheus telemetry for an active tunnel path.
type PathMetric struct {
	PathID      string
	Carrier     string
	Direction   string
	State       string
	Score       float64
	EWMARTT     time.Duration
	Jitter      time.Duration
	LossRate    float64
	RetransRate float64
	GoodputBps  float64
}

// MappingMetric holds point-in-time Prometheus telemetry for a configured forwarding rule.
type MappingMetric struct {
	ID              string
	Protocol        string
	ListenAddr      string
	ProxyProtocol   string
	Bound           bool
	ActiveStreams   int64
	TotalStreams    int64
	BytesSent       int64
	BytesReceived   int64
	PacketsSent     int64
	PacketsReceived int64
	PacketsDropped  int64
}

// TransportMetric captures availability and owner enablement for one transport carrier.
type TransportMetric struct {
	Name                string
	Role                string
	Enabled             bool
	Available           bool
	ActivePaths         int
	ConsecutiveFailures int64
}

// Snapshot aggregates node-wide metrics for Prometheus text exposition.
type Snapshot struct {
	NodeID           string
	Role             string
	Version          string
	DaemonRunning    bool
	PeerReachable    bool
	UptimeSeconds    float64
	MaxWarmPaths     int
	ActivePathsCount int
	ConnectorsCount  int
	PeersCount       int
	MappingsCount    int
	BestPathScore    float64
	Totals           ForwarderTotals
	Paths            []PathMetric
	Mappings         []MappingMetric
	Transports       []TransportMetric
}

// FormatPrometheus renders s in standard Prometheus text format (version 0.0.4).
func FormatPrometheus(s Snapshot) string {
	var b strings.Builder

	baseLabels := fmt.Sprintf(`node_id="%s",role="%s"`, escapeLabel(s.NodeID), escapeLabel(s.Role))

	b.WriteString("# HELP raah_daro_up Whether the Raah-Daro daemon process is running (1) or not (0).\n")
	b.WriteString("# TYPE raah_daro_up gauge\n")
	fmt.Fprintf(&b, "raah_daro_up{%s,version=\"%s\"} %d\n", baseLabels, escapeLabel(s.Version), boolInt(s.DaemonRunning))

	b.WriteString("# HELP raah_daro_peer_reachable Whether at least one tunnel path to a paired peer is currently active (1) or not (0).\n")
	b.WriteString("# TYPE raah_daro_peer_reachable gauge\n")
	fmt.Fprintf(&b, "raah_daro_peer_reachable{%s} %d\n", baseLabels, boolInt(s.PeerReachable))

	b.WriteString("# HELP raah_daro_uptime_seconds Seconds since daemon startup.\n")
	b.WriteString("# TYPE raah_daro_uptime_seconds gauge\n")
	fmt.Fprintf(&b, "raah_daro_uptime_seconds{%s} %s\n", baseLabels, fmtFloat(s.UptimeSeconds))

	b.WriteString("# HELP raah_daro_active_paths Number of currently registered tunnel paths.\n")
	b.WriteString("# TYPE raah_daro_active_paths gauge\n")
	fmt.Fprintf(&b, "raah_daro_active_paths{%s} %d\n", baseLabels, s.ActivePathsCount)

	b.WriteString("# HELP raah_daro_max_warm_paths Configured maximum concurrent warm paths.\n")
	b.WriteString("# TYPE raah_daro_max_warm_paths gauge\n")
	fmt.Fprintf(&b, "raah_daro_max_warm_paths{%s} %d\n", baseLabels, s.MaxWarmPaths)

	b.WriteString("# HELP raah_daro_connectors Number of outbound reconnect supervisors.\n")
	b.WriteString("# TYPE raah_daro_connectors gauge\n")
	fmt.Fprintf(&b, "raah_daro_connectors{%s} %d\n", baseLabels, s.ConnectorsCount)

	b.WriteString("# HELP raah_daro_peers_paired Number of paired peer nodes.\n")
	b.WriteString("# TYPE raah_daro_peers_paired gauge\n")
	fmt.Fprintf(&b, "raah_daro_peers_paired{%s} %d\n", baseLabels, s.PeersCount)

	b.WriteString("# HELP raah_daro_mappings_configured Number of configured port forwarding rules.\n")
	b.WriteString("# TYPE raah_daro_mappings_configured gauge\n")
	fmt.Fprintf(&b, "raah_daro_mappings_configured{%s} %d\n", baseLabels, s.MappingsCount)

	b.WriteString("# HELP raah_daro_best_path_score Health score (0-100) of the currently selected best path.\n")
	b.WriteString("# TYPE raah_daro_best_path_score gauge\n")
	fmt.Fprintf(&b, "raah_daro_best_path_score{%s} %s\n", baseLabels, fmtFloat(s.BestPathScore))

	b.WriteString("# HELP raah_daro_forwarder_active_streams Active forwarded TCP streams and UDP NAT sessions.\n")
	b.WriteString("# TYPE raah_daro_forwarder_active_streams gauge\n")
	fmt.Fprintf(&b, "raah_daro_forwarder_active_streams{%s} %d\n", baseLabels, s.Totals.ActiveStreams)

	b.WriteString("# HELP raah_daro_forwarder_total_streams Cumulative forwarded TCP streams and UDP NAT sessions.\n")
	b.WriteString("# TYPE raah_daro_forwarder_total_streams counter\n")
	fmt.Fprintf(&b, "raah_daro_forwarder_total_streams{%s} %d\n", baseLabels, s.Totals.TotalStreams)

	b.WriteString("# HELP raah_daro_forwarder_bytes_sent_total Cumulative outbound forwarded bytes.\n")
	b.WriteString("# TYPE raah_daro_forwarder_bytes_sent_total counter\n")
	fmt.Fprintf(&b, "raah_daro_forwarder_bytes_sent_total{%s} %d\n", baseLabels, s.Totals.BytesSent)

	b.WriteString("# HELP raah_daro_forwarder_bytes_received_total Cumulative inbound forwarded bytes.\n")
	b.WriteString("# TYPE raah_daro_forwarder_bytes_received_total counter\n")
	fmt.Fprintf(&b, "raah_daro_forwarder_bytes_received_total{%s} %d\n", baseLabels, s.Totals.BytesReceived)

	b.WriteString("# HELP raah_daro_forwarder_packets_sent_total Cumulative outbound forwarded UDP datagrams.\n")
	b.WriteString("# TYPE raah_daro_forwarder_packets_sent_total counter\n")
	fmt.Fprintf(&b, "raah_daro_forwarder_packets_sent_total{%s} %d\n", baseLabels, s.Totals.PacketsSent)

	b.WriteString("# HELP raah_daro_forwarder_packets_received_total Cumulative inbound forwarded UDP datagrams.\n")
	b.WriteString("# TYPE raah_daro_forwarder_packets_received_total counter\n")
	fmt.Fprintf(&b, "raah_daro_forwarder_packets_received_total{%s} %d\n", baseLabels, s.Totals.PacketsReceived)

	b.WriteString("# HELP raah_daro_forwarder_packets_dropped_total Cumulative dropped UDP datagrams due to queue/session caps.\n")
	b.WriteString("# TYPE raah_daro_forwarder_packets_dropped_total counter\n")
	fmt.Fprintf(&b, "raah_daro_forwarder_packets_dropped_total{%s} %d\n", baseLabels, s.Totals.PacketsDropped)

	if len(s.Transports) > 0 {
		b.WriteString("# HELP raah_daro_transport_enabled Whether carrier is enabled by owner policy (1=yes, 0=no).\n")
		b.WriteString("# TYPE raah_daro_transport_enabled gauge\n")
		b.WriteString("# HELP raah_daro_transport_available Whether carrier is currently reachable (1=yes, 0=no).\n")
		b.WriteString("# TYPE raah_daro_transport_available gauge\n")
		b.WriteString("# HELP raah_daro_transport_failures_total Consecutive dial failures recorded for this carrier.\n")
		b.WriteString("# TYPE raah_daro_transport_failures_total gauge\n")
		for _, tr := range s.Transports {
			lbl := fmt.Sprintf(`carrier="%s",role="%s"`, escapeLabel(tr.Name), escapeLabel(tr.Role))
			fmt.Fprintf(&b, "raah_daro_transport_enabled{%s} %d\n", lbl, boolInt(tr.Enabled))
			fmt.Fprintf(&b, "raah_daro_transport_available{%s} %d\n", lbl, boolInt(tr.Available))
			fmt.Fprintf(&b, "raah_daro_transport_failures_total{%s} %d\n", lbl, tr.ConsecutiveFailures)
		}
	}

	if len(s.Paths) > 0 {
		b.WriteString("# HELP raah_daro_path_score Composite path health score (0-100).\n")
		b.WriteString("# TYPE raah_daro_path_score gauge\n")
		b.WriteString("# HELP raah_daro_path_ewma_rtt_seconds Smoothed path round-trip time in seconds.\n")
		b.WriteString("# TYPE raah_daro_path_ewma_rtt_seconds gauge\n")
		b.WriteString("# HELP raah_daro_path_jitter_seconds Measured path RTT jitter in seconds.\n")
		b.WriteString("# TYPE raah_daro_path_jitter_seconds gauge\n")
		b.WriteString("# HELP raah_daro_path_loss_ratio Measured packet loss ratio (0.0-1.0).\n")
		b.WriteString("# TYPE raah_daro_path_loss_ratio gauge\n")
		b.WriteString("# HELP raah_daro_path_goodput_bps Measured path goodput in bits per second.\n")
		b.WriteString("# TYPE raah_daro_path_goodput_bps gauge\n")
		for _, p := range s.Paths {
			lbl := fmt.Sprintf(`path_id="%s",carrier="%s",direction="%s",state="%s"`,
				escapeLabel(p.PathID), escapeLabel(p.Carrier), escapeLabel(p.Direction), escapeLabel(p.State))
			fmt.Fprintf(&b, "raah_daro_path_score{%s} %s\n", lbl, fmtFloat(p.Score))
			fmt.Fprintf(&b, "raah_daro_path_ewma_rtt_seconds{%s} %s\n", lbl, fmtFloat(p.EWMARTT.Seconds()))
			fmt.Fprintf(&b, "raah_daro_path_jitter_seconds{%s} %s\n", lbl, fmtFloat(p.Jitter.Seconds()))
			fmt.Fprintf(&b, "raah_daro_path_loss_ratio{%s} %s\n", lbl, fmtFloat(p.LossRate))
			fmt.Fprintf(&b, "raah_daro_path_goodput_bps{%s} %s\n", lbl, fmtFloat(p.GoodputBps))
		}
	}

	if len(s.Mappings) > 0 {
		b.WriteString("# HELP raah_daro_mapping_bound Whether port forwarding rule is bound locally (1=yes, 0=no).\n")
		b.WriteString("# TYPE raah_daro_mapping_bound gauge\n")
		b.WriteString("# HELP raah_daro_mapping_active_streams Active streams or UDP NAT sessions per rule.\n")
		b.WriteString("# TYPE raah_daro_mapping_active_streams gauge\n")
		b.WriteString("# HELP raah_daro_mapping_bytes_sent_total Bytes sent per mapping rule.\n")
		b.WriteString("# TYPE raah_daro_mapping_bytes_sent_total counter\n")
		b.WriteString("# HELP raah_daro_mapping_bytes_received_total Bytes received per mapping rule.\n")
		b.WriteString("# TYPE raah_daro_mapping_bytes_received_total counter\n")
		for _, m := range s.Mappings {
			lbl := fmt.Sprintf(`id="%s",protocol="%s",listen="%s",proxy_protocol="%s"`,
				escapeLabel(m.ID), escapeLabel(m.Protocol), escapeLabel(m.ListenAddr), escapeLabel(m.ProxyProtocol))
			fmt.Fprintf(&b, "raah_daro_mapping_bound{%s} %d\n", lbl, boolInt(m.Bound))
			fmt.Fprintf(&b, "raah_daro_mapping_active_streams{%s} %d\n", lbl, m.ActiveStreams)
			fmt.Fprintf(&b, "raah_daro_mapping_bytes_sent_total{%s} %d\n", lbl, m.BytesSent)
			fmt.Fprintf(&b, "raah_daro_mapping_bytes_received_total{%s} %d\n", lbl, m.BytesReceived)
		}
	}

	return b.String()
}

func escapeLabel(v string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)
	return r.Replace(v)
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func fmtFloat(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "0"
	}
	return fmt.Sprintf("%.6g", v)
}

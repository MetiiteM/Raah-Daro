package metrics

import (
	"strings"
	"testing"
	"time"
)

func TestFormatPrometheus(t *testing.T) {
	out := FormatPrometheus(Snapshot{
		NodeID:           "node-iran-1",
		Role:             "primary",
		Version:          "v0.5.0-dev",
		DaemonRunning:    true,
		PeerReachable:    true,
		UptimeSeconds:    42.5,
		MaxWarmPaths:     4,
		ActivePathsCount: 1,
		ConnectorsCount:  1,
		PeersCount:       1,
		MappingsCount:    2,
		BestPathScore:    91.5,
		Totals: ForwarderTotals{
			ActiveStreams:   3,
			TotalStreams:    19,
			BytesSent:       4096,
			BytesReceived:   8192,
			PacketsSent:     25,
			PacketsReceived: 24,
			PacketsDropped:  1,
		},
		Transports: []TransportMetric{
			{Name: "tcp-tls", Role: "primary", Enabled: true, Available: true, ActivePaths: 1},
		},
		Paths: []PathMetric{
			{
				PathID:     `tcp-tls:node"quoted`,
				Carrier:    "tcp-tls",
				Direction:  "outbound",
				State:      "UP",
				Score:      91.5,
				EWMARTT:    25 * time.Millisecond,
				Jitter:     2 * time.Millisecond,
				LossRate:   0.005,
				GoodputBps: 5e7,
			},
		},
		Mappings: []MappingMetric{
			{ID: "m1", Protocol: "udp", ListenAddr: "[::1]:28082", Bound: true, ActiveStreams: 2, BytesSent: 1024},
		},
	})

	required := []string{
		`raah_daro_up{node_id="node-iran-1",role="primary",version="v0.5.0-dev"} 1`,
		`raah_daro_peer_reachable{node_id="node-iran-1",role="primary"} 1`,
		`raah_daro_forwarder_packets_dropped_total{node_id="node-iran-1",role="primary"} 1`,
		`raah_daro_transport_enabled{carrier="tcp-tls",role="primary"} 1`,
		`path_id="tcp-tls:node\"quoted"`,
		`raah_daro_mapping_bound{id="m1",protocol="udp",listen="[::1]:28082",proxy_protocol=""} 1`,
	}
	for _, needle := range required {
		if !strings.Contains(out, needle) {
			t.Fatalf("missing Prometheus line %q in:\n%s", needle, out)
		}
	}
}

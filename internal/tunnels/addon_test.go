package tunnels

import "testing"

func TestCatalogProfiles(t *testing.T) {
	for _, d := range []string{"direct", "reverse"} {
		for _, p := range []string{"tcp-tls", "wss-tls", "quic", "h2-tls", "split-http", "udp-obfs", "wg-udp", "dnstt", "asymmetric-quic"} {
			profile := Profile{Name: "lab", Peer: "peer", Direction: d, Endpoint: p + "://127.0.0.1:27118"}
			_, ep, e := profile.config()
			if e != nil || ep.Carrier != p {
				t.Errorf("%s %s %v", p, d, e)
			}
		}
	}
	for _, e := range []string{"dnstt://127.0.0.1:9000/a..b", "wg-udp://127.0.0.1:50/path", "asymmetric-quic://0.0.0.0:9000", "asymmetric-quic://user@127.0.0.1:8000", "asymmetric-quic://127.0.0.1:0", "asymmetric-quic://127.0.0.1:9000?x=y"} {
		if _, _, err := (Profile{Peer: "peer", Direction: "reverse", Endpoint: e}).config(); err == nil {
			t.Error("accepted", e)
		}
	}
}

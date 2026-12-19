package tunnels

import (
	"raah-daro/internal/transport/asymmetric"
	"strings"
	"testing"
)

func TestL3Profiles(t *testing.T) {
	const base = "tunnels:\n  - name: local\n    peer_id: paired\n    direction: direct\n    endpoint: tcp-tls://127.0.0.1:4567\n"
	const l3 = "    mode: l3\n    tun_name: rd0\n    tun_cidr: 10.42.0.1/30\n    peer_cidr: 10.42.0.2/30\n    mtu: 1400\n"
	for _, ok := range []string{base, base + l3, strings.Replace(base+l3, ": direct", ": reverse", 1), base + "    mode: l4\n"} {
		if _, e := Parse([]byte(ok)); e != nil {
			t.Fatal(e)
		}
	}
	for _, bad := range []string{base + "    mode: l3\n", base + "    tun_name: rd0\n", base + l3 + "    carry_udp: true\n", base + l3 + "    mappings: ['8080=127.0.0.1:80']\n", strings.Replace(base+l3, "tcp-tls", "quic", 1), base + l3 + strings.Replace((base + l3)[9:], "name: local", "name: second", 1)} {
		if _, e := Parse([]byte(bad)); e == nil {
			t.Fatal(bad)
		}
	}
}
func TestExplicitUDPProfile(t *testing.T) {
	for _, d := range []string{"direct", "reverse"} {
		p := Profile{Peer: "paired", Direction: d, Endpoint: "asymmetric-quic://192.0.2.20:4567", WireProfile: "udp", MTU: 1400, FECGroup: 4, BrutalMbps: 25}
		c, _, e := p.config()
		if e != nil || c.Asymmetric.WireProfile != asymmetric.WireProfileUDP || c.Asymmetric.MTU != 1400 || c.Asymmetric.FECGroup != 4 || c.QUICBrutalMbps != 25 || len(c.Asymmetric.SourceIPs) != 0 {
			t.Fatal(c, e)
		}
		ft := p
		ft.WireProfile = "fake-tcp"
		if fc, _, fe := ft.config(); fe != nil || fc.Asymmetric.WireProfile != asymmetric.WireProfileFakeTCP {
			t.Fatal(fc, fe)
		}
		for _, bad := range []func(*Profile){func(v *Profile) { v.FECGroup = 1 }, func(v *Profile) { v.FECGroup = 17 }, func(v *Profile) { v.MTU = 100 }, func(v *Profile) { v.WireProfile = "invalid" }, func(v *Profile) { v.WireProfile = "" }, func(v *Profile) { v.BrutalMbps = 1000001 }, func(v *Profile) { v.Endpoint = "quic://192.0.2.20:4567" }} {
			v := p
			bad(&v)
			if _, _, e = v.config(); e == nil {
				t.Fatal(v)
			}
		}
	}
}

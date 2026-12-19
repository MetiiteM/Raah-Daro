package tunnels

import (
	"errors"
	"net"
	"raah-daro/internal/core"
	"raah-daro/internal/l3tun"
	"raah-daro/internal/transport"
	"raah-daro/internal/transport/asymmetric"
	"strings"
)

func (p Profile) l3Config() (l3tun.Config, error) {
	return l3tun.Parse(p.TunName, p.TunCIDR, p.PeerCIDR, p.MTU)
}
func (p Profile) configureMode(cfg *core.ManagerConfig, ep transport.Endpoint) error {
	if p.Mode != "" && p.Mode != "l4" && p.Mode != "l3" {
		return errors.New("mode must be l3 or l4")
	}
	if p.Mode == "l3" {
		if ep.Carrier != transport.CarrierTCPTLS || strings.ContainsAny(p.Endpoint, "?#@") || strings.Contains(strings.TrimPrefix(p.Endpoint, "tcp-tls://"), "/") {
			return errors.New("mode l3 requires a plain TCP-TLS endpoint")
		}
		if len(p.Mappings) > 0 || p.CarryUDP || p.MSS != 0 || p.MaxConns != 0 || p.MaxMbps != 0 || p.Fine != (Tune{}) || p.Preset != "" && p.Preset != "balance" || p.WireProfile != "" || p.BrutalMbps != 0 || p.FECGroup != 0 {
			return errors.New("mode l3 does not take L4 mappings or tuning")
		}
		c, e := p.l3Config()
		if e != nil {
			return e
		}
		host, _, _ := net.SplitHostPort(ep.Addr)
		if host == c.Peer.String() || host == c.Local.String() {
			return errors.New("L3 outer endpoint conflicts with inner addresses")
		}
		return nil
	}
	if p.TunName != "" || p.TunCIDR != "" || p.PeerCIDR != "" {
		return errors.New("TUN fields require mode l3")
	}
	if p.WireProfile == "" && p.MTU == 0 && p.BrutalMbps == 0 && p.FECGroup == 0 {
		return nil
	}
	if ep.Carrier != transport.CarrierAsymmetricQUIC || (p.WireProfile != "udp" && p.WireProfile != "fake-tcp") {
		return errors.New("extended L4 fields require asymmetric-quic with wire_profile udp or fake-tcp")
	}
	if p.MTU != 0 && (p.MTU < 1350 || p.MTU > 9000) || p.BrutalMbps > 1000000 || p.FECGroup < 0 || p.FECGroup == 1 || p.FECGroup > 16 {
		return errors.New("invalid UDP mtu, brutal_mbps or fec_group")
	}
	if p.Fine.Brutal != 0 || p.Fine.FEC != 0 {
		return errors.New("do not mix UDP profile settings with fine_tune pacing or FEC")
	}
	if p.WireProfile == "fake-tcp" {
		cfg.Asymmetric.WireProfile = asymmetric.WireProfileFakeTCP
	} else {
		cfg.Asymmetric.WireProfile = asymmetric.WireProfileUDP
	}
	cfg.Asymmetric.MTU = p.MTU
	cfg.Asymmetric.FECGroup = p.FECGroup
	cfg.QUICBrutalMbps = p.BrutalMbps
	return nil
}

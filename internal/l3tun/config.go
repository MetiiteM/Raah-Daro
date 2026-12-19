// Package l3tun implements an optional point-to-point IPv4 interface.
package l3tun

import (
	"errors"
	"net/netip"
	"regexp"
)

var deviceName = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,14}$")

type Config struct {
	Name        string
	Local, Peer netip.Addr
	MTU         int
}

func Parse(name, local, remote string, mtu int) (Config, error) {
	if !deviceName.MatchString(name) || name == "lo" {
		return Config{}, errors.New("tun_name must be a unique 1..15 character interface name")
	}
	if mtu == 0 {
		mtu = 1400
	}
	if mtu < 576 || mtu > 9000 {
		return Config{}, errors.New("L3 mtu must be 576..9000")
	}
	a, ea := netip.ParsePrefix(local)
	b, eb := netip.ParsePrefix(remote)
	if ea != nil || eb != nil || !a.Addr().Is4() || !b.Addr().Is4() || !a.Addr().IsPrivate() || !b.Addr().IsPrivate() || a.Addr() == b.Addr() || a.Bits() == 0 || b.Bits() == 0 {
		return Config{}, errors.New("tun_cidr and peer_cidr must identify distinct private IPv4 hosts")
	}
	for _, p := range []netip.Prefix{a, b} {
		if p.Bits() < 31 {
			host := p.Addr().As4()
			value := uint32(host[0])<<24 | uint32(host[1])<<16 | uint32(host[2])<<8 | uint32(host[3])
			mask := uint32(1)<<(32-p.Bits()) - 1
			if value&mask == 0 || value&mask == mask {
				return Config{}, errors.New("expected a host address, not a network or broadcast address")
			}
		}
	}
	return Config{name, a.Addr(), b.Addr(), mtu}, nil
}

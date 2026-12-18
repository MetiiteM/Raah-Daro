//go:build !linux

package asymmetric

import (
	"errors"
	"net"
)

// ErrUnsupportedPlatform is returned when attempting to open raw L3 sockets on non-Linux hosts.
var ErrUnsupportedPlatform = errors.New("asymmetric L3 transport requires Linux with CAP_NET_RAW")

// PacketConn is a stub on non-Linux platforms so cross-platform builds and unit tests succeed.
type PacketConn struct{}

// NewPacketConn returns ErrUnsupportedPlatform on non-Linux operating systems.
func NewPacketConn(cfg Config) (net.PacketConn, error) {
	if _, err := cfg.Normalized(); err != nil {
		return nil, err
	}
	return nil, ErrUnsupportedPlatform
}

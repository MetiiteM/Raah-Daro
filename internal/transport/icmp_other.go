//go:build !linux

package transport

import "net"

func listenICMPPacketConn(_ string) (net.PacketConn, error) {
	return nil, ErrICMPUnsupportedPlatform
}

func dialICMPPacketConn() (net.PacketConn, error) {
	return nil, ErrICMPUnsupportedPlatform
}

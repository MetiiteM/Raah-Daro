//go:build linux

package transport

import (
	"fmt"
	"net"
)

func listenICMPPacketConn(bindIP string) (net.PacketConn, error) {
	pc, err := net.ListenPacket("ip4:icmp", bindIP)
	if err != nil {
		return nil, fmt.Errorf("failed to bind icmp listener on %s (requires CAP_NET_RAW): %w", bindIP, err)
	}
	return pc, nil
}

func dialICMPPacketConn() (net.PacketConn, error) {
	pc, err := net.ListenPacket("ip4:icmp", "0.0.0.0")
	if err != nil {
		return nil, fmt.Errorf("failed to open icmp socket (requires CAP_NET_RAW): %w", err)
	}
	return pc, nil
}

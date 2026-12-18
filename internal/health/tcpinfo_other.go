//go:build !linux

package health

import (
	"errors"
	"net"
)

// ReadTCPInfo is a no-op stub on non-Linux operating systems where Linux struct tcp_info is unavailable.
func ReadTCPInfo(conn net.Conn) (TCPInfoSnapshot, error) {
	if conn == nil {
		return TCPInfoSnapshot{}, errors.New("connection is nil")
	}
	return TCPInfoSnapshot{Available: false}, nil
}

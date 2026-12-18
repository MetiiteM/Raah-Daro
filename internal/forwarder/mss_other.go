//go:build !linux

package forwarder

import (
	"errors"
	"net"
)

func setMSS(*net.ListenConfig, int) error { return errors.New("tcp_mss_clamp requires Linux") }

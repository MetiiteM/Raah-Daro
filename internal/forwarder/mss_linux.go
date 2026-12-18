package forwarder

import (
	"golang.org/x/sys/unix"
	"net"
	"syscall"
)

func setMSS(l *net.ListenConfig, m int) error {
	l.Control = func(_, _ string, c syscall.RawConn) error {
		var opt error
		if err := c.Control(func(fd uintptr) { opt = unix.SetsockoptInt(int(fd), unix.IPPROTO_TCP, unix.TCP_MAXSEG, m) }); err != nil {
			return err
		}
		return opt
	}
	return nil
}

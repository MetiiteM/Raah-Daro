package l3tun

import (
	"fmt"
	"golang.org/x/sys/unix"
	"io"
	"os"
)

// Create an exclusive, nonpersistent point-to-point interface. Closing the
// last descriptor removes the interface and its kernel-managed host route.
func openDevice(c Config) (io.ReadWriteCloser, error) {
	fd, err := unix.Open("/dev/net/tun", unix.O_RDWR|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open /dev/net/tun: %w", err)
	}
	if err = configure(fd, c); err != nil {
		unix.Close(fd)
		return nil, fmt.Errorf("create exclusive TUN %s (requires CAP_NET_ADMIN): %w", c.Name, err)
	}
	return os.NewFile(uintptr(fd), "/dev/net/tun"), nil
}
func configure(fd int, c Config) error {
	req, err := unix.NewIfreq(c.Name)
	if err != nil {
		return err
	}
	req.SetUint16(unix.IFF_TUN | unix.IFF_NO_PI | unix.IFF_TUN_EXCL)
	if err = unix.IoctlIfreq(fd, unix.TUNSETIFF, req); err != nil {
		return err
	}
	sock, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(sock)
	call := func(op uint) error { return unix.IoctlIfreq(sock, op, req) }
	req.SetUint32(uint32(c.MTU))
	if err = call(unix.SIOCSIFMTU); err != nil {
		return err
	}
	for _, v := range []struct {
		op uint
		ip []byte
	}{
		{unix.SIOCSIFADDR, c.Local.AsSlice()},
		{unix.SIOCSIFNETMASK, []byte{255, 255, 255, 255}},
		{unix.SIOCSIFDSTADDR, c.Peer.AsSlice()},
	} {
		if err = req.SetInet4Addr(v.ip); err != nil {
			return err
		}
		if err = call(v.op); err != nil {
			return err
		}
	}
	if err = call(unix.SIOCGIFFLAGS); err != nil {
		return err
	}
	req.SetUint16(req.Uint16() | unix.IFF_UP)
	return call(unix.SIOCSIFFLAGS)
}

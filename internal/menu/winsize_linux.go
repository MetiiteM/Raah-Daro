//go:build linux

package menu

import (
	"syscall"
	"unsafe"
)

type kernelWinsize struct {
	Row    uint16
	Col    uint16
	Xpixel uint16
	Ypixel uint16
}

func fdTermCols(fd uintptr) (int, error) {
	c, _, err := fdTermSize(fd)
	return c, err
}

func fdTermSize(fd uintptr) (cols, rows int, err error) {
	var ws kernelWinsize
	const tiocgwinsz = 0x5413
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, uintptr(tiocgwinsz), uintptr(unsafe.Pointer(&ws)))
	if errno != 0 {
		return 0, 0, errno
	}
	if ws.Col == 0 {
		return 0, 0, syscall.EINVAL
	}
	r := int(ws.Row)
	if r == 0 {
		r = 24
	}
	return int(ws.Col), r, nil
}

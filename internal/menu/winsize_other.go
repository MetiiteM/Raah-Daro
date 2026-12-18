//go:build !linux

package menu

import "errors"

func fdTermCols(_ uintptr) (int, error) {
	return 0, errors.New("winsize ioctl not supported")
}

func fdTermSize(_ uintptr) (int, int, error) {
	return 0, 0, errors.New("winsize ioctl not supported")
}

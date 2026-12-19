//go:build !linux

package l3tun

import (
	"errors"
	"io"
)

func openDevice(Config) (io.ReadWriteCloser, error) {
	return nil, errors.New("mode l3 requires Linux TUN support")
}

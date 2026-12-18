//go:build linux

package health

import (
	"encoding/binary"
	"errors"
	"net"
	"syscall"
	"time"
	"unsafe"
)

const linuxTCPIInfoOptLen = 216

type netConnUnwrapper interface {
	NetConn() net.Conn
}

// ReadTCPInfo reads kernel-level TCP socket telemetry via getsockopt(SOL_TCP, TCP_INFO).
// It unwraps *tls.Conn or carrier wrappers (e.g. WebSocket over TLS) implementing NetConn()
// cleanly and returns Available=false if the underlying connection is not a Linux TCP socket.
func ReadTCPInfo(conn net.Conn) (TCPInfoSnapshot, error) {
	if conn == nil {
		return TCPInfoSnapshot{}, errors.New("connection is nil")
	}
	for i := 0; i < 4; i++ {
		if _, ok := conn.(*net.TCPConn); ok {
			break
		}
		if u, ok := conn.(netConnUnwrapper); ok {
			next := u.NetConn()
			if next == nil || next == conn {
				break
			}
			conn = next
			continue
		}
		break
	}
	tcpConn, ok := conn.(*net.TCPConn)
	if !ok {
		return TCPInfoSnapshot{Available: false}, nil
	}

	rawConn, err := tcpConn.SyscallConn()
	if err != nil {
		return TCPInfoSnapshot{}, err
	}

	var raw [256]byte
	optLen := uint32(len(raw))
	var sockErr error

	ctrlErr := rawConn.Control(func(fd uintptr) {
		_, _, errno := syscall.Syscall6(
			syscall.SYS_GETSOCKOPT,
			fd,
			uintptr(syscall.IPPROTO_TCP),
			uintptr(syscall.TCP_INFO),
			uintptr(unsafe.Pointer(&raw[0])),
			uintptr(unsafe.Pointer(&optLen)),
			0,
		)
		if errno != 0 {
			sockErr = errno
		}
	})
	if ctrlErr != nil {
		return TCPInfoSnapshot{}, ctrlErr
	}
	if sockErr != nil {
		return TCPInfoSnapshot{}, sockErr
	}
	if optLen < 104 {
		return TCPInfoSnapshot{Available: false}, nil
	}

	ne := binary.NativeEndian
	snap := TCPInfoSnapshot{
		Available:    true,
		State:        raw[0],
		Unacked:      ne.Uint32(raw[24:28]),
		Lost:         ne.Uint32(raw[32:36]),
		Retrans:      ne.Uint32(raw[36:40]),
		RTT:          time.Duration(ne.Uint32(raw[68:72])) * time.Microsecond,
		RTTVar:       time.Duration(ne.Uint32(raw[72:76])) * time.Microsecond,
		TotalRetrans: ne.Uint32(raw[100:104]),
	}

	if optLen >= 160 {
		snap.BytesAcked = ne.Uint64(raw[120:128])
		snap.SegsOut = ne.Uint32(raw[136:140])
		snap.SegsIn = ne.Uint32(raw[140:144])
		snap.NotsentBytes = ne.Uint32(raw[144:148])
		minRTTUs := ne.Uint32(raw[148:152])
		if minRTTUs > 0 {
			snap.MinRTT = time.Duration(minRTTUs) * time.Microsecond
		}
	}
	if optLen >= linuxTCPIInfoOptLen {
		snap.BytesSent = ne.Uint64(raw[200:208])
		snap.BytesRetrans = ne.Uint64(raw[208:216])
	}

	return snap, nil
}

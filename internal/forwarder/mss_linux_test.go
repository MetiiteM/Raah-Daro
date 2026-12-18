package forwarder

import (
	"context"
	"golang.org/x/sys/unix"
	"net"
	"testing"
)

func TestProfileMSS(t *testing.T) {
	l, e := listenTCP(context.Background(), "127.0.0.1:0", 1250)
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	raw, e := l.(*net.TCPListener).SyscallConn()
	if e != nil {
		t.Fatal(e)
	}
	var got int
	if err := raw.Control(func(fd uintptr) { got, e = unix.GetsockoptInt(int(fd), unix.IPPROTO_TCP, unix.TCP_MAXSEG) }); err != nil || e != nil || got != 1250 {
		t.Fatalf("MSS %d %v %v", got, e, err)
	}
}

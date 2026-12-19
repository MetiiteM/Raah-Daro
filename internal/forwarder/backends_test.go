package forwarder

import (
	"context"
	"net"
	"testing"
)

func TestBackendRotation(t *testing.T) {
	var pool backendPool
	open := func() net.Listener {
		l, e := net.Listen("tcp", "127.0.0.1:0")
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { l.Close() })
		return l
	}
	a, b := open(), open()
	raw := a.Addr().String() + "|" + b.Addr().String()
	for _, l := range []net.Listener{a, b, b} {
		if l == b {
			defer a.Close()
		}
		c, e := pool.dial(context.Background(), raw)
		if e != nil {
			t.Fatal(e)
		}
		if c.RemoteAddr().String() != l.Addr().String() {
			t.Fatal(c.RemoteAddr())
		}
		c.Close()
		if l == b {
			a.Close()
		}
	}
}

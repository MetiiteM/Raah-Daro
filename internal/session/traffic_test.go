package session

import (
	"errors"
	"io"
	"net"
	"testing"
)

func TestDuplexQuota(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	m := NewTraffic(0)
	m.SetLimit(6)
	c := trackedDataConn{Conn: a, sess: &Session{cfg: Config{Traffic: m}}}
	go func() { io.Copy(b, b) }()
	if n, e := c.Write([]byte("abc")); n != 3 || e != nil {
		t.Fatal(n, e)
	}
	if _, e := io.ReadFull(&c, make([]byte, 3)); e != nil {
		t.Fatal(e)
	}
	if _, e := c.Write([]byte("d")); !errors.Is(e, errLimit) || m.Used() != 6 {
		t.Fatal(e, m.Used())
	}
}

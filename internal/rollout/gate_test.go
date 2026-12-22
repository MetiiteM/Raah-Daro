package rollout

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The marker on every reply identifies which worker owns the connection.
func TestPinnedConnections(t *testing.T) {
	g := &gate{}
	for i := range g.slots {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		g.slots[i] = &slot{addr: l.Addr().String()}
		go func() {
			for {
				c, e := l.Accept()
				if e != nil {
					return
				}
				go func() {
					defer c.Close()
					b := make([]byte, 1)
					for {
						if _, e := io.ReadFull(c, b); e != nil {
							return
						}
						if _, e := c.Write([]byte{byte('a' + i)}); e != nil {
							return
						}
					}
				}()
			}
		}()
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go g.accept(l)
	connect := func() net.Conn {
		c, e := net.DialTimeout("tcp", l.Addr().String(), 2*time.Second)
		if e != nil {
			t.Fatal(e)
		}
		c.SetDeadline(time.Now().Add(5 * time.Second))
		t.Cleanup(func() { c.Close() })
		return c
	}
	check := func(c net.Conn, want byte) {
		t.Helper()
		if _, e := c.Write([]byte("x")); e != nil {
			t.Fatal(e)
		}
		var b [1]byte
		if _, e := io.ReadFull(c, b[:]); e != nil || b[0] != want {
			t.Fatalf("reply %v: %v", b, e)
		}
	}
	a := connect()
	check(a, 'a')
	g.mu.Lock()
	g.active = 1
	g.mu.Unlock()
	b := connect()
	check(b, 'b')
	check(a, 'a')
	g.mu.Lock()
	g.active = 0
	g.mu.Unlock()
	check(connect(), 'a')
	check(b, 'b')
	check(a, 'a')
}

func TestRejectUnsafeWorker(t *testing.T) {
	d := t.TempDir()
	c := Config{Listen: "127.0.0.1:9000", DrainSeconds: 10, Check: "echo"}
	for _, name := range []string{"blue", "green"} {
		path := filepath.Join(d, name)
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "tunnels.yaml"), []byte("tunnels: []\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, e := prepare(d, "worker", c); e == nil {
		t.Fatal("accepted empty slot")
	}
}

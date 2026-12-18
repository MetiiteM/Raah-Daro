package mux

import (
	"io"
	"net"
	"testing"
	"time"
)

// Delay completion of the local SYN write until the remote side has already
// delivered both its greeting and FIN. The read loop must retain that greeting.
type delayedWriteConn struct {
	net.Conn
	done chan struct{}
}

func (c *delayedWriteConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	select {
	case <-c.done:
	case <-time.After(2 * time.Second):
		return n, io.ErrClosedPipe
	}
	return n, err
}

func TestImmediatePeerReplyDuringOpen(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	gate := &delayedWriteConn{a, make(chan struct{})}
	server, err := Server(b, DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	client, err := Client(gate, DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	go func() {
		defer close(gate.done)
		stream, err := server.AcceptStream()
		if err != nil {
			return
		}
		_, _ = stream.Write([]byte("hello"))
		_ = stream.CloseWrite()
	}()
	st, err := client.OpenStream()
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	_ = st.SetReadDeadline(time.Now().Add(time.Second))
	var buf [5]byte
	if _, err = io.ReadFull(st, buf[:]); err != nil || string(buf[:]) != "hello" {
		t.Fatalf("first payload %q: %v", buf, err)
	}
}

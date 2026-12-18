package forwarder

import (
	"bytes"
	"errors"
	"io"
	"net"
	"os"
	"testing"
	"time"
)

// Lose an acknowledgement after the receiving side has already queued
// the payload, as can happen when the carrier goes away just after delivery.
type loseFirstResumeACK struct {
	net.Conn
	lost chan struct{}
}

func (c *loseFirstResumeACK) Write(p []byte) (int, error) {
	if len(p) == 13 && p[0] == resumeAck {
		close(c.lost)
		_ = c.Conn.Close()
		return 0, io.ErrClosedPipe
	}
	return c.Conn.Write(p)
}

func TestResumeReplaysLostAcknowledgementWithoutDuplicateDelivery(t *testing.T) {
	left, right := newResumeConn(nil), newResumeConn(nil)
	defer left.stop()
	defer right.stop()
	limit := time.Now().Add(5 * time.Second)
	_ = left.SetDeadline(limit)
	_ = right.SetDeadline(limit)
	firstA, firstB := net.Pipe()
	lost := make(chan struct{})
	left.attach(firstA)
	right.attach(&loseFirstResumeACK{Conn: firstB, lost: lost})

	writeDone := make(chan error, 1)
	content := bytes.Repeat([]byte("old stream payload"), 240)
	go func() { _, err := left.Write(content); writeDone <- err }()
	got := make([]byte, len(content))
	if _, err := io.ReadFull(right, got); err != nil || !bytes.Equal(content, got) {
		t.Fatalf("first delivery differs, err=%v", err)
	}
	select {
	case <-lost:
	case <-time.After(time.Second):
		t.Fatal("did not interrupt first acknowledgement")
	}

	backupA, backupB := net.Pipe()
	right.attach(backupB)
	left.attach(backupA)
	select {
	case err := <-writeDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("replayed delivery was not acknowledged")
	}

	_ = right.SetReadDeadline(time.Now().Add(75 * time.Millisecond))
	if n, err := right.Read(make([]byte, 1)); n != 0 || !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("already delivered data leaked through replay: n=%d err=%v", n, err)
	}
	_ = right.SetReadDeadline(limit)

	go func() {
		_, err := right.Write([]byte("reply on the same logical stream"))
		writeDone <- err
	}()
	reply := make([]byte, len("reply on the same logical stream"))
	if _, err := io.ReadFull(left, reply); err != nil || string(reply) != "reply on the same logical stream" {
		t.Fatalf("reverse direction after resume: %q err=%v", reply, err)
	}
	if err := <-writeDone; err != nil {
		t.Fatal(err)
	}
	go func() { writeDone <- left.CloseWrite() }()
	if n, err := right.Read(make([]byte, 1)); n != 0 || err != io.EOF {
		t.Fatalf("half close did not traverse the resumed stream: n=%d err=%v", n, err)
	}
	if err := <-writeDone; err != nil {
		t.Fatal(err)
	}
}

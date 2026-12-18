package forwarder

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type delayedBackupOpen struct {
	ready <-chan struct{}
	wire  net.Conn
}

func (o delayedBackupOpen) OpenReadyResumeBackup(_, _ string) (net.Conn, error) {
	<-o.ready
	return o.wire, nil
}

func TestResumeBackupClosesStreamOpenedAfterDeadline(t *testing.T) {
	wire, remote := net.Pipe()
	defer wire.Close()
	defer remote.Close()
	release := make(chan struct{})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	got := openResumeBackup(ctx, delayedBackupOpen{ready: release, wire: wire}, "peer", "tcp")
	close(release)
	if got != nil {
		t.Fatal("a blocked backup stream was returned")
	}
	_ = remote.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := remote.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("late backup stream was not closed: %v", err)
	}
}

type healthTestWire struct {
	net.Conn
	failed atomic.Bool
	seen   chan struct{}
	once   sync.Once
}

func (w *healthTestWire) ResumeTransportFailed() bool {
	failed := w.failed.Load()
	if failed {
		w.once.Do(func() { close(w.seen) })
	}
	return failed
}

func readHealthTestFrame(conn net.Conn, want []byte) error {
	var header [13]byte
	if _, err := io.ReadFull(conn, header[:]); err != nil {
		return err
	}
	if header[0] != resumeData || binary.BigEndian.Uint64(header[1:9]) != 1 ||
		binary.BigEndian.Uint32(header[9:13]) != uint32(len(want)) {
		return io.ErrUnexpectedEOF
	}
	got := make([]byte, len(want))
	if _, err := io.ReadFull(conn, got); err != nil {
		return err
	}
	if !bytes.Equal(got, want) {
		return io.ErrUnexpectedEOF
	}
	return nil
}

func TestResumeHealthHandoffResendsPendingData(t *testing.T) {
	c := newResumeConn(nil)
	defer c.stop()
	a, old := net.Pipe()
	defer old.Close()
	b, backup := net.Pipe()
	defer backup.Close()
	defer b.Close()
	original := &healthTestWire{Conn: a, seen: make(chan struct{})}
	original.failed.Store(true)
	payload := []byte("unacknowledged data survives handoff")
	handoff := make(chan struct{})
	c.earlyResume = func(_ *resumeLink, _ time.Time) {
		c.attachWithHandoff(b, time.Now())
		close(handoff)
	}
	c.attach(original)
	write := make(chan error, 1)
	go func() { _, err := c.Write(payload); write <- err }()

	_ = old.SetDeadline(time.Now().Add(time.Second))
	if err := readHealthTestFrame(old, payload); err != nil {
		t.Fatal(err)
	}
	select {
	case <-handoff:
	case <-time.After(2 * time.Second):
		t.Fatal("stable fault did not trigger handoff before hard ACK timeout")
	}
	_ = backup.SetDeadline(time.Now().Add(time.Second))
	if err := readHealthTestFrame(backup, payload); err != nil {
		t.Fatal(err)
	}
	if err := (&resumeLink{Conn: backup}).send(resumeAck, 1, nil); err != nil {
		t.Fatal(err)
	}
	if err := <-write; err != nil {
		t.Fatal(err)
	}
}

func TestResumeHealthHandoffIgnoresTransientFault(t *testing.T) {
	c := newResumeConn(nil)
	defer c.stop()
	a, peer := net.Pipe()
	defer peer.Close()
	original := &healthTestWire{Conn: a, seen: make(chan struct{})}
	original.failed.Store(true)
	handoff := make(chan struct{}, 1)
	c.earlyResume = func(_ *resumeLink, _ time.Time) { handoff <- struct{}{} }
	c.attach(original)

	payload := []byte("old path recovers")
	write := make(chan error, 1)
	go func() { _, err := c.Write(payload); write <- err }()
	_ = peer.SetDeadline(time.Now().Add(3 * time.Second))
	if err := readHealthTestFrame(peer, payload); err != nil {
		t.Fatal(err)
	}
	select {
	case <-original.seen:
		original.failed.Store(false)
	case <-time.After(time.Second):
		t.Fatal("fault observation did not start")
	}
	select {
	case <-handoff:
		t.Fatal("transient fault triggered handoff")
	case <-time.After(resumeHealthHold + resumeHealthCheck):
	}
	if err := (&resumeLink{Conn: peer}).send(resumeAck, 1, nil); err != nil {
		t.Fatal(err)
	}
	if err := <-write; err != nil {
		t.Fatal(err)
	}
}
